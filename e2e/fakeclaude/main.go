//go:build e2e

// Command fakeclaude stands in for Claude Code in ym's end-to-end tests. It
// copies the parts of Claude that ym depends on: an input box that echoes
// keys, Enter that starts a turn, ctrl+c and a double Esc that empty the box,
// a bracketed paste, and `agents --json` for the status poll.
//
// The test and the fake share a folder, FAKECLAUDE_DIR:
//   - <pid>.json is the agent's status. The fake writes "busy" when a turn
//     starts; the test writes "idle" or "waiting" (Agent.Idle, Agent.Waiting).
//   - <pid>.log gets one line per submitted message ("got: …") and per prompt
//     answer ("answered: …"), in order.
//   - <pid>.box holds the input box's text after each key, so a test can
//     check a draft exactly.
//   - polls.log gets one line per `agents --json` call.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
)

// Status is one agent's entry in `agents --json`, and the content of
// <pid>.json.
type Status struct {
	Pid        int    `json:"pid"`
	Cwd        string `json:"cwd"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	WaitingFor string `json:"waitingFor,omitempty"`
	StartedAt  int64  `json:"startedAt"`
}

// escWindow is how close two Esc presses must be to empty the box. ym assumes
// the same window for Claude.
const escWindow = time.Second

// The markers around a bracketed paste.
var (
	pasteStart = []byte("\x1b[200~")
	pasteEnd   = []byte("\x1b[201~")
)

func main() {
	dir := os.Getenv("FAKECLAUDE_DIR")
	if dir == "" {
		fmt.Fprintln(os.Stderr, "fakeclaude: FAKECLAUDE_DIR is not set")
		os.Exit(2)
	}

	if len(os.Args) >= 3 && os.Args[1] == "agents" && os.Args[2] == "--json" {
		if err := listAgents(dir); err != nil {
			fmt.Fprintln(os.Stderr, "fakeclaude:", err)
			os.Exit(1)
		}
		return
	}

	if err := runAgent(dir, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "fakeclaude:", err)
		os.Exit(1)
	}
}

// listAgents prints every live agent's status file as one JSON array and
// counts the call in polls.log.
func listAgents(dir string) error {
	if err := appendLine(filepath.Join(dir, "polls.log"), "poll"); err != nil {
		return err
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return err
	}

	statuses := []Status{}
	for _, p := range paths {
		st, err := readStatus(p)
		if err != nil {
			continue // a file being replaced; the next poll reads it
		}
		statuses = append(statuses, st)
	}

	out, err := json.Marshal(statuses)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(out)

	return err
}

// agent is the interactive fake: the input box and its key rules.
type agent struct {
	dir     string
	pid     int
	name    string
	box     string
	lines   []string // what the fake printed above the box
	lastEsc time.Time
}

// runAgent is the fake's interactive mode, the one ym starts in a pane. It
// reports itself idle, draws its box, and runs a prompt given as an argument.
func runAgent(dir string, args []string) error {
	a := &agent{dir: dir, pid: os.Getpid(), name: flagValue(args, "-n")}
	cwd, _ := os.Getwd()
	start := Status{Cwd: cwd, Name: a.name, Status: "idle", StartedAt: time.Now().UnixMilli()}
	if err := a.writeStatus(start); err != nil {
		return err
	}
	defer os.Remove(a.statusPath())

	state, err := term.MakeRaw(os.Stdin.Fd())
	if err != nil {
		return err
	}
	defer term.Restore(os.Stdin.Fd(), state) //nolint:errcheck
	// Bracketed paste, so ym's paste of a queued message arrives marked and its
	// newlines don't read as Enter.
	fmt.Print("\x1b[?2004h")
	a.draw()

	if prompt := positionalPrompt(args); prompt != "" {
		a.submit(prompt)
		a.draw()
	}

	return a.readKeys(os.Stdin)
}

// readKeys decodes the legacy key bytes ym forwards and applies Claude's
// rules to them.
func (a *agent) readKeys(r io.Reader) error {
	buf := make([]byte, 4096)
	var pending []byte
	inPaste := false

	for {
		n, err := r.Read(buf)
		if err != nil {
			return nil // ym closed the pane
		}
		pending = append(pending, buf[:n]...)
		for len(pending) > 0 {
			pending, inPaste = a.consume(pending, inPaste)
		}
		a.draw()
		a.saveBox()
	}
}

// consume handles the start of pending: a paste marker, pasted text, or one
// key. It returns the bytes left and whether a paste is still open.
func (a *agent) consume(pending []byte, inPaste bool) ([]byte, bool) {
	if inPaste {
		text, rest, closed := bytes.Cut(pending, pasteEnd)
		a.box += string(text)
		return rest, !closed
	}
	if rest, ok := bytes.CutPrefix(pending, pasteStart); ok {
		return rest, true
	}

	return pending[a.handleKey(pending):], false
}

// handleKey handles the key at the start of b and returns how many bytes it
// used.
func (a *agent) handleKey(b []byte) int {
	waiting := a.status().Status == "waiting"
	switch {
	case b[0] == 0x1b && len(b) > 1 && b[1] == 0x1b:
		// Two Esc in one read: a fast double Esc. On a prompt the first
		// one already stops it.
		a.esc(waiting)
		if !waiting {
			a.esc(waiting)
		}
		return 2
	case b[0] == 0x1b && len(b) > 1 && (b[1] == '[' || b[1] == 'O'):
		return csiLength(b) // arrows and other keys: ignored
	case b[0] == 0x1b && len(b) > 1:
		return 2 // alt+<key>: ignored
	case b[0] == 0x1b:
		a.esc(waiting)
	case waiting:
		a.answer(string(b[0]))
	case b[0] == '\r' || b[0] == '\n':
		a.enter()
	case b[0] == 0x03: // ctrl+c
		a.box = ""
	case b[0] == 0x7f: // backspace
		if r := []rune(a.box); len(r) > 0 {
			a.box = string(r[:len(r)-1])
		}
	case b[0] < 0x20:
		// other control keys: ignored
	default:
		a.box += string(b[0])
	}

	return 1
}

// esc stops a prompt (Claude rejects it and ends the turn), or empties the
// box on the second Esc within escWindow.
func (a *agent) esc(waiting bool) {
	if waiting {
		a.log("answered: esc")
		a.setStatus("idle", "")
		return
	}
	if time.Since(a.lastEsc) <= escWindow {
		a.box = ""
		a.lastEsc = time.Time{}
		return
	}
	a.lastEsc = time.Now()
}

// enter submits the box. While the last word starts with "@", Claude's file
// menu is open: Enter picks a file and nothing is sent.
func (a *agent) enter() {
	if a.box == "" {
		return
	}
	lastWord := a.box[strings.LastIndex(a.box, " ")+1:]
	fileMenuOpen := strings.HasPrefix(lastWord, "@")
	if fileMenuOpen {
		a.box += " "
		return
	}
	a.submit(a.box)
	a.box = ""
}

// submit starts a turn on text. Claude queues a message sent while busy;
// the fake logs it at once and stays busy.
func (a *agent) submit(text string) {
	line := "got: " + strconv.Quote(text)
	a.lines = append(a.lines, line)
	a.log(line)
	a.setStatus("busy", "")
}

// answer answers a permission prompt; the turn goes on.
func (a *agent) answer(key string) {
	a.log("answered: " + key)
	a.setStatus("busy", "")
}

// draw repaints the fake's screen: its name, what it printed, and the box.
func (a *agent) draw() {
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2J")
	b.WriteString("fake claude " + a.name + "\r\n")
	for _, l := range a.lines {
		b.WriteString(l + "\r\n")
	}
	b.WriteString("> " + strings.ReplaceAll(a.box, "\n", "⏎"))
	fmt.Print(b.String())
}

// saveBox writes the box to <pid>.box for the test.
func (a *agent) saveBox() {
	_ = os.WriteFile(filepath.Join(a.dir, strconv.Itoa(a.pid)+".box"), []byte(a.box), 0o644)
}

func (a *agent) statusPath() string {
	return filepath.Join(a.dir, strconv.Itoa(a.pid)+".json")
}

func (a *agent) status() Status {
	st, _ := readStatus(a.statusPath())

	return st
}

func (a *agent) setStatus(status, waitingFor string) {
	st := a.status()
	st.Status, st.WaitingFor = status, waitingFor
	_ = a.writeStatus(st)
}

func (a *agent) writeStatus(st Status) error {
	st.Pid = a.pid

	return writeStatusFile(a.statusPath(), st)
}

func (a *agent) log(line string) {
	_ = appendLine(filepath.Join(a.dir, strconv.Itoa(a.pid)+".log"), line)
}

// writeStatusFile replaces a status file in one rename, so a poll never reads half
// of it.
func writeStatusFile(path string, st Status) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}

	return os.Rename(tmp, path)
}

func readStatus(path string) (Status, error) {
	var st Status
	data, err := os.ReadFile(path)
	if err != nil {
		return st, err
	}
	err = json.Unmarshal(data, &st)

	return st, err
}

func appendLine(path, line string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(line + "\n")

	return err
}

// csiLength is the length of the escape sequence at the start of b: ESC, then
// '[' or 'O', parameters, and one final byte in 0x40–0x7E.
func csiLength(b []byte) int {
	for i := 2; i < len(b); i++ {
		if b[i] >= 0x40 && b[i] <= 0x7e {
			return i + 1
		}
	}

	return len(b)
}

// flagValue returns the value after flag in args, or "".
func flagValue(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}

	return ""
}

// positionalPrompt is the first prompt argument, after the flags ym passes
// (--session-id, --resume, --settings, --teammate-mode and -n take a value).
func positionalPrompt(args []string) string {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--session-id", "--resume", "--settings", "--teammate-mode", "-n":
			i++
		default:
			if !strings.HasPrefix(args[i], "-") {
				return args[i]
			}
		}
	}

	return ""
}
