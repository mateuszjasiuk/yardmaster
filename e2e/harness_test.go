//go:build e2e

// Package e2e runs the real ym binary in a pseudo-terminal, with a fake
// claude as its agent, and checks what ym draws. See docs/e2e.md.
package e2e

import (
	"bufio"
	"encoding/json"
	"fmt"
	"image/color"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"

	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/tui"
)

// The terminal size every test runs at.
const (
	cols = 120
	rows = 40
)

// waitTimeout bounds every wait. It is generous because CI machines are slow
// and shared; a passing wait returns as soon as its condition holds.
const waitTimeout = 5 * time.Second

// bins holds the ym and fake claude binaries TestMain builds once.
var bins struct{ ym, fake string }

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "yme2e-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	bins.ym = filepath.Join(dir, "ym")
	bins.fake = filepath.Join(dir, "fakeclaude")
	builds := [][]string{
		{"go", "build", "-o", bins.ym, "./cmd/ym"},
		{"go", "build", "-tags", "e2e", "-o", bins.fake, "./e2e/fakeclaude"},
	}
	for _, argv := range builds {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = ".."
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n%s", strings.Join(argv, " "), err, out)
			os.Exit(1)
		}
	}

	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// Term is one ym running in a pseudo-terminal, with its own home, config,
// state, socket and repo. Everything it starts stays inside a temp folder.
type Term struct {
	t       *testing.T
	cmd     *exec.Cmd
	pty     *os.File
	emu     *vt.SafeEmulator
	env     []string
	socket  string
	fakeDir string
	exited  chan struct{}
}

// Start runs ym on a fresh git repo named "repo" and waits until its control
// socket answers.
func Start(t *testing.T) *Term {
	t.Helper()

	// A short folder under /tmp: the socket path must stay under ~100 bytes,
	// and macOS temp folders are long.
	root, err := os.MkdirTemp("/tmp", "yme2e-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	dirs := map[string]string{}
	for _, name := range []string{"home", "state", "config", "fake", "stubs", "repos/repo"} {
		dirs[name] = filepath.Join(root, name)
		if err := os.MkdirAll(dirs[name], 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Programs ym may run that must not reach the real machine: the macOS
	// keychain holds the real Claude token (the usage gauge reads it), gh and
	// codex talk to real accounts.
	for _, name := range []string{"security", "gh", "codex"} {
		writeFile(t, filepath.Join(dirs["stubs"], name), "#!/bin/sh\nexit 1\n", 0o755)
	}

	term := &Term{t: t, fakeDir: dirs["fake"], exited: make(chan struct{})}
	term.env = []string{
		"PATH=" + dirs["stubs"] + ":/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:/usr/local/bin",
		"HOME=" + dirs["home"],
		"XDG_CONFIG_HOME=" + dirs["config"],
		"XDG_STATE_HOME=" + dirs["state"],
		"YM_CONFIG=" + filepath.Join(root, "config.toml"),
		"YM_STATUS_POLL=100ms",
		"FAKECLAUDE_DIR=" + dirs["fake"],
		"SHELL=/bin/sh",
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"LANG=en_US.UTF-8",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=e2e", "GIT_AUTHOR_EMAIL=e2e@example.com",
		"GIT_COMMITTER_NAME=e2e", "GIT_COMMITTER_EMAIL=e2e@example.com",
	}
	term.git(dirs["repos/repo"], "init", "-q", "-b", "main")
	term.git(dirs["repos/repo"], "commit", "-q", "--allow-empty", "-m", "start")
	writeFile(t, filepath.Join(root, "config.toml"), fmt.Sprintf(`root = %q
editor = "/bin/sh"
shell = "/bin/sh"
agent_names = ["Alpha", "Beta"]

[agents]
enabled = ["claude"]
default = "claude"

[agents.claude]
command = %q

[display]
pane_boxes = true

[plasma]
width = 0
`, filepath.Join(root, "repos"), bins.fake), 0o644)

	term.cmd = exec.Command(bins.ym)
	term.cmd.Env = term.env
	term.cmd.Dir = dirs["home"]
	term.pty, err = pty.StartWithSize(term.cmd, &pty.Winsize{Rows: rows, Cols: cols})
	if err != nil {
		t.Fatal(err)
	}
	term.socket = filepath.Join(dirs["state"], "ym", fmt.Sprintf("ym-%d.sock", term.cmd.Process.Pid))
	term.emu = vt.NewSafeEmulator(cols, rows)
	go term.pumpOutput()
	// ym asks the terminal questions at start (its version, colours); vt
	// writes the answers here, and they must reach ym or the pipe fills up.
	go func() { _, _ = io.Copy(term.pty, term.emu) }()
	t.Cleanup(term.stop)

	term.WaitUntil("ym's socket answers", func() bool {
		_, err := term.ctl("list")
		return err == nil
	})

	return term
}

// Spawn creates the worktree repo/name with an agent, as `ym ctl spawn`
// does, and returns that agent once ym has polled its status. It retries
// while ym is still scanning the repos at start.
func (term *Term) Spawn(name string) *Agent {
	term.t.Helper()
	term.WaitUntil("ym ctl spawn repo "+name, func() bool {
		out, err := term.ctl("spawn", "repo", name)
		if err != nil && !strings.Contains(out, "no repo") {
			term.t.Fatalf("ym ctl spawn repo %s: %v\n%s", name, err, out)
		}
		return err == nil
	})

	return term.newAgent("repo/" + name)
}

// OpenAgent opens the only worktree from the deck and goes to the agent
// pane, the way a user does: Tab to the active list, its number, then the
// agent key.
func (term *Term) OpenAgent(a *Agent) {
	term.t.Helper()
	term.Press("tab", "1")
	term.WaitFor("nvim")
	term.Press("alt+2")
	term.WaitFor("fake claude " + a.Label)
}

// NewAgent starts another agent in the open worktree from the agents board
// (the "where" field launches on Enter; the prompt field wants ctrl+enter,
// which the legacy key encoding can't send) and returns it once it shows.
func (term *Term) NewAgent(worktree string, known ...*Agent) *Agent {
	term.t.Helper()
	term.Press("alt+a")
	term.WaitFor("AGENTS")
	term.Press("ctrl+e")
	term.WaitFor("NEW AGENT")
	term.Press("tab", "enter")
	a := term.newAgent(worktree, known...)
	term.WaitFor("fake claude " + a.Label)

	return a
}

// WaitGone waits until text is no longer on the screen.
func (term *Term) WaitGone(text string) {
	term.t.Helper()
	term.WaitUntil(fmt.Sprintf("%q gone from screen", text), func() bool {
		return !strings.Contains(term.Screen(), text)
	})
}

// Type sends text as typed keys.
func (term *Term) Type(text string) {
	term.emu.SendText(text)
}

// Press sends keys by name: "enter", "esc", "ctrl+c", "alt+2", "backspace",
// "tab", "up", or a single character with modifiers.
func (term *Term) Press(keys ...string) {
	term.t.Helper()
	for _, k := range keys {
		term.emu.SendKey(parseKey(term.t, k))
	}
}

// SendRaw writes bytes to ym as one write, for key sequences a terminal
// sends in one go (a fast double Esc).
func (term *Term) SendRaw(data string) {
	term.emu.SendText(data)
}

// Paste pastes text the way a terminal does: bracketed when ym asked for it.
func (term *Term) Paste(text string) {
	term.emu.Paste(text)
}

// Screen returns the visible screen as text, one line per row, with trailing
// spaces trimmed.
func (term *Term) Screen() string {
	lines := make([]string, rows)
	for y := range rows {
		lines[y] = strings.TrimRight(term.row(y), " ")
	}

	return strings.Join(lines, "\n")
}

// WaitFor waits until text is on the screen.
func (term *Term) WaitFor(text string) {
	term.t.Helper()
	term.WaitUntil(fmt.Sprintf("%q on screen", text), func() bool {
		return strings.Contains(term.Screen(), text)
	})
}

// WaitForColor waits until text is on the screen with every one of its cells
// drawn in the palette role's colour (see tui.PaletteColor).
func (term *Term) WaitForColor(text, role string) {
	term.t.Helper()
	want, ok := tui.PaletteColor(role)
	if !ok {
		term.t.Fatalf("unknown palette role %q", role)
	}

	term.WaitUntil(fmt.Sprintf("%q on screen in %s", text, role), func() bool {
		for y := range rows {
			x := strings.Index(term.row(y), text)
			if x < 0 {
				continue
			}
			if term.cellsColored(x, y, len([]rune(text)), want) {
				return true
			}
		}
		return false
	})
}

// WaitUntil polls cond until it holds; after waitTimeout the test fails with
// the screen and the fake agents' logs.
func (term *Term) WaitUntil(what string, cond func() bool) {
	term.t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		select {
		case <-term.exited:
			term.t.Fatalf("ym exited while waiting for %s\n%s", what, term.report())
		case <-time.After(20 * time.Millisecond):
		}
	}
	term.t.Fatalf("waited %v for %s\n%s", waitTimeout, what, term.report())
}

// WaitPolls waits until ym has run the agents' status command n more times.
// A check that something did not happen runs after it, so ym had the chance.
func (term *Term) WaitPolls(n int) {
	term.t.Helper()
	start := term.polls()
	term.WaitUntil(fmt.Sprintf("%d status polls", n), func() bool {
		return term.polls() >= start+n
	})
}

// Ctl runs `ym ctl args…` against this ym and returns its output; an error
// fails the test.
func (term *Term) Ctl(args ...string) string {
	term.t.Helper()
	out, err := term.ctl(args...)
	if err != nil {
		term.t.Fatalf("ym ctl %s: %v\n%s", strings.Join(args, " "), err, out)
	}

	return out
}

// Worktree returns the worktree "repo/name" from `ym ctl list --json`; the
// test fails when ym doesn't list it.
func (term *Term) Worktree(key string) ctl.WorktreeInfo {
	term.t.Helper()
	wt, ok := term.findWorktree(key)
	if !ok {
		term.t.Fatalf("no worktree %s in ym ctl list\n%s", key, term.report())
	}

	return wt
}

// WaitWorktree waits until the worktree is listed in `ym ctl list --json`
// and its entry matches.
func (term *Term) WaitWorktree(key, what string, match func(ctl.WorktreeInfo) bool) {
	term.t.Helper()
	term.WaitUntil(key+": "+what, func() bool {
		wt, ok := term.findWorktree(key)
		return ok && match(wt)
	})
}

// Agent is one fake claude that ym hosts.
type Agent struct {
	term     *Term
	worktree string
	Label    string
	Pid      int
}

// newAgent waits until ym lists an agent in the worktree that is none of
// known, with a status ym has polled, and returns it. ym picks agent names at
// random from agent_names, so tests find agents by order, not by name.
func (term *Term) newAgent(worktree string, known ...*Agent) *Agent {
	term.t.Helper()
	isKnown := func(pid int) bool {
		return slices.ContainsFunc(known, func(a *Agent) bool { return a.Pid == pid })
	}
	a := &Agent{term: term, worktree: worktree}
	term.WaitWorktree(worktree, "a new agent polled", func(wt ctl.WorktreeInfo) bool {
		for _, info := range wt.Agents {
			if info.Pid != 0 && info.Status != "" && !isKnown(info.Pid) {
				a.Pid, a.Label = info.Pid, info.Label
				return true
			}
		}
		return false
	})

	return a
}

// Idle ends the agent's turn, and waits until ym sees it.
func (a *Agent) Idle() {
	a.term.t.Helper()
	a.setStatus("idle", "")
}

// Waiting puts up a permission prompt, and waits until ym sees it.
func (a *Agent) Waiting() {
	a.term.t.Helper()
	a.setStatus("waiting", "permission prompt")
}

// WaitStatus waits until ym's own view of the agent (ym ctl list) has status.
func (a *Agent) WaitStatus(status string) {
	a.term.t.Helper()
	a.term.WaitWorktree(a.worktree, a.Label+" "+status, func(wt ctl.WorktreeInfo) bool {
		return slices.ContainsFunc(wt.Agents, func(info ctl.AgentInfo) bool {
			return info.Pid == a.Pid && info.Status == status
		})
	})
}

// Box returns the text in the agent's input box.
func (a *Agent) Box() string {
	data, _ := os.ReadFile(a.path(".box"))

	return string(data)
}

// Log returns what the agent received, in order: "got: …" per submitted
// message (quoted), "answered: …" per prompt answer.
func (a *Agent) Log() []string {
	data, err := os.ReadFile(a.path(".log"))
	if err != nil {
		return nil
	}

	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// WaitLog waits until the agent's log is exactly lines.
func (a *Agent) WaitLog(lines ...string) {
	a.term.t.Helper()
	a.term.WaitUntil(fmt.Sprintf("%s's log = %q", a.Label, lines), func() bool {
		return slices.Equal(a.Log(), lines)
	})
}

// WaitBox waits until the agent's input box holds exactly text.
func (a *Agent) WaitBox(text string) {
	a.term.t.Helper()
	a.term.WaitUntil(fmt.Sprintf("%s's box = %q", a.Label, text), func() bool {
		return a.Box() == text
	})
}

func (a *Agent) setStatus(status, waitingFor string) {
	a.term.t.Helper()
	path := a.path(".json")
	var st map[string]any
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &st)
	}
	if err != nil {
		a.term.t.Fatalf("read %s's status: %v", a.Label, err)
	}
	st["status"] = status
	st["waitingFor"] = waitingFor
	data, _ = json.Marshal(st)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		a.term.t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		a.term.t.Fatal(err)
	}

	a.WaitStatus(status)
}

func (a *Agent) path(ext string) string {
	return filepath.Join(a.term.fakeDir, strconv.Itoa(a.Pid)+ext)
}

func (term *Term) findWorktree(key string) (ctl.WorktreeInfo, bool) {
	term.t.Helper()
	var resp ctl.Response
	if err := json.Unmarshal([]byte(term.Ctl("list", "--json")), &resp); err != nil {
		term.t.Fatal(err)
	}
	i := slices.IndexFunc(resp.Worktrees, func(wt ctl.WorktreeInfo) bool { return wt.Key == key })
	if i < 0 {
		return ctl.WorktreeInfo{}, false
	}

	return resp.Worktrees[i], true
}

func (term *Term) ctl(args ...string) (string, error) {
	cmd := exec.Command(bins.ym, append([]string{"ctl"}, args...)...)
	cmd.Env = append(slices.Clone(term.env), ctl.SocketEnv+"="+term.socket)
	out, err := cmd.CombinedOutput()

	return string(out), err
}

func (term *Term) git(dir string, args ...string) {
	term.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = term.env
	if out, err := cmd.CombinedOutput(); err != nil {
		term.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func (term *Term) pumpOutput() {
	defer close(term.exited)
	r := bufio.NewReader(term.pty)
	buf := make([]byte, 32*1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			_, _ = term.emu.Write(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

// stop ends ym and waits for it; ym closes its sessions on the way out.
func (term *Term) stop() {
	_ = term.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		_ = term.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		_ = term.cmd.Process.Kill()
		<-done
	}
	term.pty.Close()
}

func (term *Term) polls() int {
	data, _ := os.ReadFile(filepath.Join(term.fakeDir, "polls.log"))

	return strings.Count(string(data), "\n")
}

// report is what a failed wait prints: the screen and each fake agent's log
// and box.
func (term *Term) report() string {
	var b strings.Builder
	b.WriteString("--- screen ---\n" + term.Screen() + "\n")
	logs, _ := filepath.Glob(filepath.Join(term.fakeDir, "*.log"))
	for _, p := range logs {
		if filepath.Base(p) == "polls.log" {
			continue
		}
		data, _ := os.ReadFile(p)
		box, _ := os.ReadFile(strings.TrimSuffix(p, ".log") + ".box")
		fmt.Fprintf(&b, "--- fake %s ---\n%sbox: %q\n", filepath.Base(p), data, box)
	}

	return b.String()
}

func (term *Term) row(y int) string {
	var b strings.Builder
	for x := 0; x < cols; x++ {
		cell := term.emu.CellAt(x, y)
		if cell == nil || cell.Content == "" {
			if cell == nil || cell.Width != 0 {
				b.WriteByte(' ')
			}
			continue
		}
		b.WriteString(cell.Content)
	}

	return b.String()
}

// cellsColored reports whether the n characters from byte offset x of row y
// are drawn in want.
func (term *Term) cellsColored(byteX, y, n int, want color.Color) bool {
	// Turn the byte offset in the row's text into a cell column.
	col := utf8.RuneCountInString(term.row(y)[:byteX])
	for i := range n {
		cell := term.emu.CellAt(col+i, y)
		if cell == nil || !sameColor(cell.Style.Fg, want) {
			return false
		}
	}

	return true
}

func sameColor(a, b color.Color) bool {
	if a == nil || b == nil {
		return false
	}
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()

	return ar>>8 == br>>8 && ag>>8 == bg>>8 && ab>>8 == bb>>8
}

// parseKey turns "ctrl+c", "alt+2", "enter" into a key event vt can encode.
func parseKey(t *testing.T, name string) uv.KeyPressEvent {
	t.Helper()
	var key uv.KeyPressEvent
	parts := strings.Split(name, "+")
	for _, mod := range parts[:len(parts)-1] {
		switch mod {
		case "ctrl":
			key.Mod |= uv.ModCtrl
		case "alt":
			key.Mod |= uv.ModAlt
		case "shift":
			key.Mod |= uv.ModShift
		default:
			t.Fatalf("unknown modifier in key %q", name)
		}
	}

	base := parts[len(parts)-1]
	named := map[string]rune{
		"enter": uv.KeyEnter, "esc": uv.KeyEscape, "tab": uv.KeyTab,
		"backspace": uv.KeyBackspace, "space": uv.KeySpace,
		"up": uv.KeyUp, "down": uv.KeyDown, "left": uv.KeyLeft, "right": uv.KeyRight,
	}
	if code, ok := named[base]; ok {
		key.Code = code
	} else if r := []rune(base); len(r) == 1 {
		key.Code = r[0]
	} else {
		t.Fatalf("unknown key %q", name)
	}

	return key
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}
