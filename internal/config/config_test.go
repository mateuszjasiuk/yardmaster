package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mateuszjasiuk/yardmaster/internal/agent"
)

func TestPath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}

	t.Run("default", func(t *testing.T) {
		t.Setenv("YM_CONFIG", "")
		got, err := Path()
		if err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(home, ".yardmaster", "config.toml")
		if got != want {
			t.Fatalf("Path() = %q, want %q", got, want)
		}
	})

	t.Run("env override", func(t *testing.T) {
		t.Setenv("YM_CONFIG", "/custom/path/config.toml")
		got, err := Path()
		if err != nil {
			t.Fatal(err)
		}
		if got != "/custom/path/config.toml" {
			t.Fatalf("Path() = %q, want /custom/path/config.toml", got)
		}
	})
}

func TestDefault(t *testing.T) {
	t.Setenv("SHELL", "/bin/zsh")
	d := Default()
	if d.Editor != "nvim" || d.Agent != "claude" {
		t.Fatalf("unexpected defaults: %+v", d)
	}
	if d.Shell != "/bin/zsh" {
		t.Fatalf("shell = %q, want /bin/zsh", d.Shell)
	}
	if d.WorktreePath != ".worktrees/{name}" || d.BranchName != "{name}" {
		t.Fatalf("unexpected templates: %+v", d)
	}
	if d.Agents.Default != agent.Claude || len(d.Agents.Enabled) != 2 ||
		d.Agents.Enabled[0] != agent.Claude || d.Agents.Enabled[1] != agent.Codex {
		t.Fatalf("unexpected agent provider defaults: %+v", d.Agents)
	}
	if d.Agents.Claude.Command != "claude" || d.Agents.Codex.Command != "codex" {
		t.Fatalf("unexpected provider commands: %+v", d.Agents)
	}
	if d.Display.Icons != IconsNerd {
		t.Fatalf("display icons = %q, want %q", d.Display.Icons, IconsNerd)
	}
}

func TestLoadLegacyAgentConfiguresClaudeProvider(t *testing.T) {
	cfg := loadTOML(t, "agent = \"custom-claude\"\n")
	if cfg.Agent != "custom-claude" || cfg.Agents.Claude.Command != "custom-claude" {
		t.Fatalf("legacy agent was not applied to Claude: agent=%q claude=%q", cfg.Agent, cfg.Agents.Claude.Command)
	}
	if len(cfg.Agents.Enabled) != 2 || cfg.Agents.Enabled[0] != agent.Claude || cfg.Agents.Enabled[1] != agent.Codex {
		t.Fatalf("legacy config did not inherit both enabled providers: %v", cfg.Agents.Enabled)
	}
}

func TestLoadAgentProviders(t *testing.T) {
	cfg := loadTOML(t, `agent = "legacy-claude"
[agents]
default = "codex"
enabled = ["claude", "codex"]

[agents.claude]
command = "modern-claude"
args = ["--claude-flag"]

[agents.codex]
command = "custom-codex"
args = ["--codex-flag", "value"]
`)
	if cfg.Agents.Default != agent.Codex {
		t.Fatalf("default = %q, want codex", cfg.Agents.Default)
	}
	if len(cfg.Agents.Enabled) != 2 || cfg.Agents.Enabled[0] != agent.Claude || cfg.Agents.Enabled[1] != agent.Codex {
		t.Fatalf("enabled = %v, want [claude codex]", cfg.Agents.Enabled)
	}
	if cfg.Agent != "modern-claude" || cfg.Agents.Claude.Command != "modern-claude" {
		t.Fatalf("modern Claude command should win: agent=%q claude=%q", cfg.Agent, cfg.Agents.Claude.Command)
	}
	if got := cfg.Agents.Claude.Args; len(got) != 1 || got[0] != "--claude-flag" {
		t.Fatalf("Claude args = %v", got)
	}
	if got := cfg.Agents.Provider(agent.Codex); got.Command != "custom-codex" || len(got.Args) != 2 {
		t.Fatalf("Codex config = %+v", got)
	}
}

func TestValidateAgentProviders(t *testing.T) {
	t.Run("default must be enabled", func(t *testing.T) {
		c := Default()
		c.Root = t.TempDir()
		c.Agents.Default = agent.Codex
		c.Agents.Enabled = []agent.Provider{agent.Claude}
		if err := c.validate(); err == nil {
			t.Fatal("expected disabled default to be rejected")
		}
	})

	t.Run("unknown provider", func(t *testing.T) {
		c := Default()
		c.Root = t.TempDir()
		c.Agents.Enabled = []agent.Provider{"other"}
		if err := c.validate(); err == nil {
			t.Fatal("expected unknown provider to be rejected")
		}
	})

	t.Run("enabled provider needs command", func(t *testing.T) {
		c := Default()
		c.Root = t.TempDir()
		c.Agents.Default = agent.Codex
		c.Agents.Enabled = []agent.Provider{agent.Codex}
		c.Agents.Codex.Command = ""
		if err := c.validate(); err == nil {
			t.Fatal("expected empty provider command to be rejected")
		}
	})
}

func TestDefaultUsage(t *testing.T) {
	d := Default()
	if d.Usage.Threshold != 50 {
		t.Fatalf("usage threshold = %d, want 50", d.Usage.Threshold)
	}
	if d.Keys.Usage != "alt+u" {
		t.Fatalf("usage key = %q, want alt+u", d.Keys.Usage)
	}
}

func TestDefaultKeymap(t *testing.T) {
	d := Default()
	cases := map[string]string{
		"cycle":        d.Keys.Cycle,
		"cycle_back":   d.Keys.CycleBack,
		"goto_editor":  d.Keys.GotoEditor,
		"goto_agent":   d.Keys.GotoAgent,
		"goto_term":    d.Keys.GotoTerm,
		"goto_over":    d.Keys.GotoOverview,
		"palette":      d.Keys.Palette,
		"board_new":    d.Keys.BoardNew,
		"board_rst":    d.Keys.BoardRestart,
		"board_rm":     d.Keys.BoardRemove,
		"board_dis":    d.Keys.BoardDismiss,
		"board_up":     d.Keys.BoardUp,
		"board_down":   d.Keys.BoardDown,
		"global":       d.Keys.GlobalConfig,
		"back":         d.Keys.Back,
		"next_wt":      d.Keys.NextWorktree,
		"prev_wt":      d.Keys.PrevWorktree,
		"stacks":       d.Keys.ToggleStacks,
		"popup":        d.Keys.StackPopup,
		"side_panel":   d.Keys.SidePanel,
		"side_by_side": d.Keys.SideBySide,
		"split_v":      d.Keys.TermSplitV,
		"split_h":      d.Keys.TermSplitH,
		"zoom":         d.Keys.TermZoom,
		"close":        d.Keys.TermClose,
		"focus_left":   d.Keys.TermFocusLeft,
		"focus_down":   d.Keys.TermFocusDown,
		"focus_up":     d.Keys.TermFocusUp,
		"focus_right":  d.Keys.TermFocusRight,
	}
	want := map[string]string{
		"cycle": "alt+]", "cycle_back": "alt+[",
		"goto_editor": "alt+1", "goto_agent": "alt+2", "goto_term": "alt+3", "goto_over": "ctrl+4",
		"palette": "alt+a", "global": "alt+g",
		"board_new": "ctrl+e", "board_rst": "ctrl+r", "board_rm": "ctrl+d", "board_dis": "ctrl+x", "board_up": "ctrl+k", "board_down": "ctrl+j", "prompt": "alt+y", "back": "alt+b",
		"next_wt": "", "prev_wt": "", "stacks": "", "popup": "", "side_panel": "", "side_by_side": "ctrl+shift+\\",
		"split_v": "alt+v", "split_h": "alt+s", "zoom": "alt+z", "close": "alt+x",
		"focus_left": "alt+h", "focus_down": "alt+j", "focus_up": "alt+k", "focus_right": "alt+l",
	}
	for k, got := range cases {
		if got != want[k] {
			t.Errorf("default %s = %q, want %q", k, got, want[k])
		}
	}
}

func TestDefaultCommandPalette(t *testing.T) {
	if d := Default(); d.Keys.CommandPalette != "alt+p" {
		t.Fatalf("command_palette default = %q, want alt+p", d.Keys.CommandPalette)
	}
}

func TestLoadCommandPaletteOverride(t *testing.T) {
	cfg := loadTOML(t, "[keys]\ncommand_palette = \"ctrl+k\"\n")
	if cfg.Keys.CommandPalette != "ctrl+k" {
		t.Fatalf("command_palette = %q, want ctrl+k", cfg.Keys.CommandPalette)
	}
	// A field left unset keeps its default.
	if cfg.Keys.Cycle != "alt+]" {
		t.Fatalf("unset default clobbered: cycle = %q", cfg.Keys.Cycle)
	}
}

func TestLoadDecodesNewKeys(t *testing.T) {
	cfg := loadTOML(t, `[keys]
cycle_back = "alt+p"
back = "ctrl+o"
goto_editor = "alt+e"
goto_agent = "alt+c"
goto_term = "alt+t"
term_focus_left = "ctrl+h"
term_focus_right = "ctrl+l"
board_remove = "ctrl+w"
`)
	if cfg.Keys.CycleBack != "alt+p" {
		t.Errorf("cycle_back = %q", cfg.Keys.CycleBack)
	}
	if cfg.Keys.Back != "ctrl+o" {
		t.Errorf("back = %q", cfg.Keys.Back)
	}
	if cfg.Keys.GotoEditor != "alt+e" || cfg.Keys.GotoAgent != "alt+c" || cfg.Keys.GotoTerm != "alt+t" {
		t.Errorf("goto keys = %q/%q/%q", cfg.Keys.GotoEditor, cfg.Keys.GotoAgent, cfg.Keys.GotoTerm)
	}
	if cfg.Keys.TermFocusLeft != "ctrl+h" || cfg.Keys.TermFocusRight != "ctrl+l" {
		t.Errorf("focus keys = %q/%q", cfg.Keys.TermFocusLeft, cfg.Keys.TermFocusRight)
	}
	if cfg.Keys.BoardRemove != "ctrl+w" || cfg.Keys.BoardRestart != "ctrl+r" {
		t.Errorf("board keys = %q/%q", cfg.Keys.BoardRemove, cfg.Keys.BoardRestart)
	}
	// Fields left unset keep their defaults.
	if cfg.Keys.Cycle != "alt+]" || cfg.Keys.TermFocusDown != "alt+j" {
		t.Errorf("unset defaults not preserved: cycle=%q focus_down=%q", cfg.Keys.Cycle, cfg.Keys.TermFocusDown)
	}
}

// loadTOML writes body to a temp config file (with root pointed at a real dir)
// and loads it, so tests can assert how TOML decodes over the defaults.
func loadTOML(t *testing.T, body string) Config {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := "root = " + strconv.Quote(dir) + "\n" + body
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YM_CONFIG", path)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

func TestLoadUsageDefaultsWhenAbsent(t *testing.T) {
	cfg := loadTOML(t, "")
	if cfg.Usage.Threshold != 50 {
		t.Fatalf("threshold = %d, want default 50", cfg.Usage.Threshold)
	}
	if cfg.Keys.Usage != "alt+u" {
		t.Fatalf("usage key = %q, want default alt+u", cfg.Keys.Usage)
	}
}

func TestLoadUsageOverride(t *testing.T) {
	cfg := loadTOML(t, "[usage]\nthreshold = 80\n[keys]\nusage = \"ctrl+p\"\n")
	if cfg.Usage.Threshold != 80 {
		t.Fatalf("threshold = %d, want 80", cfg.Usage.Threshold)
	}
	if cfg.Keys.Usage != "ctrl+p" {
		t.Fatalf("usage key = %q, want ctrl+p", cfg.Keys.Usage)
	}
}

func TestLoadUsageNegativeClamped(t *testing.T) {
	cfg := loadTOML(t, "[usage]\nthreshold = -10\n")
	if cfg.Usage.Threshold != 0 {
		t.Fatalf("threshold = %d, want clamped to 0", cfg.Usage.Threshold)
	}
}

func TestLoadContextHintTokens(t *testing.T) {
	if got := loadTOML(t, "").Usage.ContextHintTokens; got != 150000 {
		t.Fatalf("default context_hint_tokens = %d, want 150000", got)
	}
	if got := loadTOML(t, "[usage]\ncontext_hint_tokens = 0\n").Usage.ContextHintTokens; got != 0 {
		t.Fatalf("context_hint_tokens = %d, want 0 (off)", got)
	}
}

func TestLoadContextHintTokensNegativeFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := "root = " + strconv.Quote(dir) + "\n[usage]\ncontext_hint_tokens = -1\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YM_CONFIG", path)

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "context_hint_tokens") {
		t.Fatalf("Load err = %v, want a context_hint_tokens error", err)
	}
}

func TestStackAutoMergeDefaultsSafeAndLoadsOptIn(t *testing.T) {
	if Default().Stack.AutoMerge {
		t.Fatal("stack.auto_merge must default to false")
	}
	cfg := loadTOML(t, "[stack]\nauto_merge = true\n")
	if !cfg.Stack.AutoMerge {
		t.Fatal("stack.auto_merge opt-in was not loaded")
	}
}

func TestDisplayIconModes(t *testing.T) {
	for _, mode := range []string{IconsNerd, IconsText, IconsASCII} {
		t.Run(mode, func(t *testing.T) {
			cfg := loadTOML(t, "[display]\nicons = "+strconv.Quote(mode)+"\n")
			if cfg.Display.Icons != mode {
				t.Fatalf("display.icons = %q, want %q", cfg.Display.Icons, mode)
			}
		})
	}
	c := Default()
	c.Root = t.TempDir()
	c.Display.Icons = "emoji"
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "nerd") ||
		!strings.Contains(err.Error(), "text") || !strings.Contains(err.Error(), "ascii") {
		t.Fatalf("invalid icon mode error = %v", err)
	}
}

func TestDisplaySideBySideDim(t *testing.T) {
	if d := Default(); d.Display.SideBySideDim != DimFaint {
		t.Fatalf("default side_by_side_dim = %q, want %q", d.Display.SideBySideDim, DimFaint)
	}
	if cfg := loadTOML(t, "[display]\nside_by_side_dim = \"gray\"\n"); cfg.Display.SideBySideDim != DimGray {
		t.Fatalf("side_by_side_dim = %q, want %q", cfg.Display.SideBySideDim, DimGray)
	}
	c := Default()
	c.Root = t.TempDir()
	c.Display.SideBySideDim = "blur"
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "faint") || !strings.Contains(err.Error(), "gray") {
		t.Fatalf("invalid side_by_side_dim error = %v", err)
	}
}

func TestDisplayPaneBoxes(t *testing.T) {
	if d := Default(); !d.Display.PaneBoxes {
		t.Fatal("pane_boxes should be on by default")
	}
	if cfg := loadTOML(t, "[display]\npane_boxes = false\n"); cfg.Display.PaneBoxes {
		t.Fatal("pane_boxes = false should turn the boxes off")
	}
}

func TestDisplayHighlightColors(t *testing.T) {
	if d := Default(); !slices.Equal(d.Display.HighlightColors, DefaultHighlightColors()) {
		t.Fatalf("default highlight_colors = %v", d.Display.HighlightColors)
	}
	cfg := loadTOML(t, "[display]\nhighlight_colors = [\"#112233\", \"#aabbcc\"]\n")
	if want := []string{"#112233", "#aabbcc"}; !slices.Equal(cfg.Display.HighlightColors, want) {
		t.Fatalf("highlight_colors = %v, want %v", cfg.Display.HighlightColors, want)
	}
	for _, bad := range [][]string{{}, {"#112233", "pink"}, {"#12345"}} {
		c := Default()
		c.Root = t.TempDir()
		c.Display.HighlightColors = bad
		if err := c.validate(); err == nil || !strings.Contains(err.Error(), "highlight_colors") {
			t.Errorf("highlight_colors %v: error = %v", bad, err)
		}
	}
}

func TestExpandTilde(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	got, err := ExpandTilde("~/repos")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "repos"); got != want {
		t.Fatalf("ExpandTilde = %q, want %q", got, want)
	}
	if got, _ := ExpandTilde("/abs/path"); got != "/abs/path" {
		t.Fatalf("ExpandTilde left absolute path alone: %q", got)
	}
}

func TestLoadDiffSection(t *testing.T) {
	cfg := loadTOML(t, `[diff]
args = ["--histogram", "--color=always"]
exclude = ["*.lock", "testdata/snapshots/**"]

[diff.pager]
command = "delta"
args = ["--paging=never", "--width={width}"]
`)
	if got := cfg.Diff.Args; len(got) != 2 || got[0] != "--histogram" || got[1] != "--color=always" {
		t.Fatalf("diff.args = %v", got)
	}
	if got := cfg.Diff.Exclude; len(got) != 2 || got[0] != "*.lock" || got[1] != "testdata/snapshots/**" {
		t.Fatalf("diff.exclude = %v", got)
	}
	if cfg.Diff.Pager.Command != "delta" {
		t.Fatalf("diff.pager.command = %q, want delta", cfg.Diff.Pager.Command)
	}
	if got := cfg.Diff.Pager.Args; len(got) != 2 || got[0] != "--paging=never" || got[1] != "--width={width}" {
		t.Fatalf("diff.pager.args = %v", got)
	}
}

func TestLoadDiffAbsentLeavesZeroValue(t *testing.T) {
	cfg := loadTOML(t, "")
	if len(cfg.Diff.Args) != 0 || len(cfg.Diff.Exclude) != 0 {
		t.Fatalf("diff = %+v, want zero value", cfg.Diff)
	}
	if cfg.Diff.Pager.Command != "" || len(cfg.Diff.Pager.Args) != 0 {
		t.Fatalf("diff.pager = %+v, want zero value", cfg.Diff.Pager)
	}
}

func TestValidateDiff(t *testing.T) {
	t.Run("pager args need a command", func(t *testing.T) {
		c := Default()
		c.Root = t.TempDir()
		c.Diff.Pager.Args = []string{"--paging=never"}
		err := c.validate()
		if err == nil || !strings.Contains(err.Error(), "diff.pager.args") || !strings.Contains(err.Error(), "diff.pager.command") {
			t.Fatalf("err = %v, want mention of diff.pager.args and diff.pager.command", err)
		}
	})

	t.Run("empty arg rejected", func(t *testing.T) {
		c := Default()
		c.Root = t.TempDir()
		c.Diff.Args = []string{"--histogram", ""}
		err := c.validate()
		if err == nil || !strings.Contains(err.Error(), "diff.args") {
			t.Fatalf("err = %v, want mention of diff.args", err)
		}
	})

	t.Run("bare -- rejected", func(t *testing.T) {
		c := Default()
		c.Root = t.TempDir()
		c.Diff.Args = []string{"--"}
		err := c.validate()
		if err == nil || !strings.Contains(err.Error(), "diff.args") || !strings.Contains(err.Error(), "diff.exclude") {
			t.Fatalf("err = %v, want mention of diff.args and diff.exclude", err)
		}
	})

	t.Run("empty exclude rejected", func(t *testing.T) {
		c := Default()
		c.Root = t.TempDir()
		c.Diff.Exclude = []string{""}
		err := c.validate()
		if err == nil || !strings.Contains(err.Error(), "diff.exclude") {
			t.Fatalf("err = %v, want mention of diff.exclude", err)
		}
	})

	t.Run("pager command alone is valid", func(t *testing.T) {
		c := Default()
		c.Root = t.TempDir()
		c.Diff.Pager.Command = "delta"
		if err := c.validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestValidateRequiresRoot(t *testing.T) {
	c := Default()
	if err := c.validate(); err == nil {
		t.Fatal("expected error when root is empty")
	}

	dir := t.TempDir()
	c.Root = dir
	if err := c.validate(); err != nil {
		t.Fatalf("unexpected error for valid root: %v", err)
	}
	if !filepath.IsAbs(c.Root) {
		t.Fatalf("root not made absolute: %q", c.Root)
	}
}

// TestRepoRoots covers issue #55's config surface: several trees, Root first,
// deduplicated, and unset entries skipped.
func TestRepoRoots(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want []string
	}{
		{"root only", Config{Root: "/a"}, []string{"/a"}},
		{"roots only", Config{Roots: []string{"/a", "/b"}}, []string{"/a", "/b"}},
		{"root leads roots", Config{Root: "/a", Roots: []string{"/b"}}, []string{"/a", "/b"}},
		{"duplicate collapses", Config{Root: "/a", Roots: []string{"/a", "/b"}}, []string{"/a", "/b"}},
		{"nothing set", Config{}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.cfg.RepoRoots(); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("RepoRoots() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestLoadRootsSection loads a config declaring several trees, and checks each
// one is resolved to an absolute path at startup.
func TestLoadRootsSection(t *testing.T) {
	base := t.TempDir()
	work := filepath.Join(base, "work")
	personal := filepath.Join(base, "personal")
	for _, d := range []string{work, personal} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(base, "config.toml")
	content := "roots = [" + strconv.Quote(work) + ", " + strconv.Quote(personal) + "]\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YM_CONFIG", path)

	// `roots` alone satisfies the requirement that used to fall on `root`.
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load with roots and no root: %v", err)
	}
	if got := cfg.RepoRoots(); !reflect.DeepEqual(got, []string{work, personal}) {
		t.Errorf("RepoRoots() = %v, want the two declared trees", got)
	}
}

// TestLoadRejectsMissingRoot names the offending entry rather than failing with a
// repo list quietly missing a whole tree.
func TestLoadRejectsMissingRoot(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "config.toml")
	content := "roots = [" + strconv.Quote(base) + ", " + strconv.Quote(filepath.Join(base, "nope")) + "]\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YM_CONFIG", path)

	_, err := Load()
	if err == nil {
		t.Fatal("expected a missing root to fail validation")
	}
	if !strings.Contains(err.Error(), "roots[1]") {
		t.Errorf("error should name the offending entry, got %v", err)
	}
}

// TestLoadWithNoRootAtAll keeps the original requirement in place.
func TestLoadWithNoRootAtAll(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "config.toml")
	if err := os.WriteFile(path, []byte("editor = \"vim\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YM_CONFIG", path)
	if _, err := Load(); err == nil {
		t.Fatal("a config with neither root nor roots should fail")
	}
}

func TestLoadWorktreeFiles(t *testing.T) {
	cfg := loadTOML(t, `
[worktree_files]
copy = [".env"]
link = ["node_modules"]

[repos.api.worktree_files]
copy = [".env*", "apps/*/.env"]

[repos."work/web".worktree_files]
link = []
`)
	if got := cfg.WorktreeFilesFor("api"); !reflect.DeepEqual(got.Copy, []string{".env*", "apps/*/.env"}) ||
		!reflect.DeepEqual(got.Link, []string{"node_modules"}) {
		t.Errorf("api should replace copy and keep the default link, got %+v", got)
	}
	if got := cfg.WorktreeFilesFor("work/web"); !reflect.DeepEqual(got.Copy, []string{".env"}) || len(got.Link) != 0 {
		t.Errorf("work/web should keep the default copy and opt out of link, got %+v", got)
	}
	if got := cfg.WorktreeFilesFor("other"); !reflect.DeepEqual(got, cfg.WorktreeFiles) {
		t.Errorf("a repo without an entry should get the defaults, got %+v", got)
	}
}

func TestLoadRejectsBadWorktreeFiles(t *testing.T) {
	cases := map[string]string{
		"[worktree_files]\ncopy = [\"\"]":                  "worktree_files.copy[0]",
		"[worktree_files]\nlink = [\"a\", \"/etc/hosts\"]": "worktree_files.link[1]",
		"[repos.api.worktree_files]\ncopy = [\"../x\"]":    "repos.api.worktree_files.copy[0]",
		"[worktree_files]\ncopy = [\"[\"]":                 "worktree_files.copy[0]",
		"[worktree_files]\ncopy = [\"./\"]":                "worktree_files.copy[0]",
	}
	for body, want := range cases {
		dir := t.TempDir()
		path := filepath.Join(dir, "config.toml")
		content := "root = " + strconv.Quote(dir) + "\n" + body + "\n"
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("YM_CONFIG", path)
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want an error naming %s, got %v", body, want, err)
		}
	}
}

func TestLoadClaudeAccounts(t *testing.T) {
	base := t.TempDir()
	for _, d := range []string{"private", "private/work", ".mjclaude", ".other"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := loadTOML(t, `
[claude_accounts.private]
config_dir = `+strconv.Quote(filepath.Join(base, ".mjclaude"))+`
folders = [`+strconv.Quote(filepath.Join(base, "private"))+`]

[claude_accounts.other]
config_dir = `+strconv.Quote(filepath.Join(base, ".other"))+`
folders = [`+strconv.Quote(filepath.Join(base, "private", "work"))+`]
`)
	cases := map[string]string{
		filepath.Join(base, "private", "yardmaster"):   "private",
		filepath.Join(base, "private"):                 "private",
		filepath.Join(base, "private", "work", "repo"): "other", // the longer folder wins
		filepath.Join(base, "private-not"):             "",
		filepath.Join(base, "elsewhere"):               "",
	}
	for path, want := range cases {
		name, a, ok := cfg.ClaudeAccountFor(path)
		if name != want || ok != (want != "") {
			t.Errorf("ClaudeAccountFor(%s) = %q %v, want %q", path, name, ok, want)
		}
		if want == "private" && a.ConfigDir != filepath.Join(base, ".mjclaude") {
			t.Errorf("config dir = %q", a.ConfigDir)
		}
	}
}

func TestLoadRejectsBadClaudeAccounts(t *testing.T) {
	base := t.TempDir()
	dir := strconv.Quote(base)
	cases := map[string]string{
		"[claude_accounts.a]\nfolders = [" + dir + "]":                         "claude_accounts.a.config_dir",
		"[claude_accounts.a]\nconfig_dir = " + dir:                             "claude_accounts.a.folders",
		"[claude_accounts.a]\nconfig_dir = \"/nope\"\nfolders = [" + dir + "]": "claude_accounts.a.config_dir",
		"[claude_accounts.a]\nconfig_dir = " + dir + "\nfolders = [\"/nope\"]": "claude_accounts.a.folders[0]",
		"[claude_accounts.a]\nconfig_dir = " + dir + "\nfolders = [" + dir + "]\n" +
			"[claude_accounts.b]\nconfig_dir = " + dir + "\nfolders = [\"/tmp\"]": "config_dir` is also used",
	}
	for body, want := range cases {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte("root = "+dir+"\n"+body), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("YM_CONFIG", path)
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want it to mention %q", body, err, want)
		}
	}
}

func TestLoadAgentNames(t *testing.T) {
	if got := loadTOML(t, ""); !reflect.DeepEqual(got.AgentNames, DefaultAgentNames()) {
		t.Errorf("no agent_names should give the Gen I list, got %d names", len(got.AgentNames))
	}
	if got := loadTOML(t, `agent_names = ["Ada", "Grace"]`); !reflect.DeepEqual(got.AgentNames, []string{"Ada", "Grace"}) {
		t.Errorf("a set list should replace the default, got %v", got.AgentNames)
	}
	if got := loadTOML(t, `agent_names = []`); len(got.AgentNames) != 0 {
		t.Errorf("an empty list should stay empty, got %d names", len(got.AgentNames))
	}
	if n := len(DefaultAgentNames()); n != 151 {
		t.Errorf("want 151 Gen I names, got %d", n)
	}
}

func TestLoadRejectsBlankAgentName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := "root = " + strconv.Quote(dir) + "\nagent_names = [\"Ada\", \" \"]\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YM_CONFIG", path)

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "agent_names") {
		t.Errorf("want an error naming agent_names, got %v", err)
	}
}

func TestDefaultLeader(t *testing.T) {
	d := Default()
	if d.Leader.Key != "ctrl+space" {
		t.Fatalf("leader key = %q, want ctrl+space", d.Leader.Key)
	}
	for name, want := range map[string]string{"stack_popup": "s", "toggle_stacks": "S", "next_worktree": "]", "picker": "1"} {
		if got := d.Leader.Letters[name]; got != want {
			t.Errorf("leader.%s = %q, want %q", name, got, want)
		}
	}
	if d.Keys.Picker != "" || d.Keys.Highlight != "" {
		t.Errorf("dropped chords still set: picker %q, highlight %q", d.Keys.Picker, d.Keys.Highlight)
	}
}

func TestLoadLeaderMergesOverDefaults(t *testing.T) {
	cfg := loadTOML(t, "[leader]\nkey = \"ctrl+o\"\nstack_popup = \"o\"\nhelp = \"\"\n")
	if cfg.Leader.Key != "ctrl+o" {
		t.Fatalf("leader key = %q, want ctrl+o", cfg.Leader.Key)
	}
	if got := cfg.Leader.Letters["stack_popup"]; got != "o" {
		t.Fatalf("stack_popup = %q, want o", got)
	}
	if got := cfg.Leader.Letters["help"]; got != "" {
		t.Fatalf("help = %q, want it turned off", got)
	}
	if got := cfg.Leader.Letters["picker"]; got != "1" {
		t.Fatalf("unset letter lost its default: picker = %q", got)
	}
	if Default().Leader.Letters["stack_popup"] != "s" {
		t.Fatal("loading changed the defaults")
	}
}

func TestLoadLeaderOff(t *testing.T) {
	cfg := loadTOML(t, "[leader]\nkey = \"\"\n[keys]\npicker = \"ctrl+g\"\n")
	if cfg.Leader.Key != "" {
		t.Fatalf("leader key = %q, want off", cfg.Leader.Key)
	}
}

func TestLoadLeaderMayShareABoardKey(t *testing.T) {
	cfg := loadTOML(t, "[leader]\nkey = \"ctrl+e\"\n")
	if cfg.Leader.Key != "ctrl+e" {
		t.Fatalf("leader key = %q, want ctrl+e", cfg.Leader.Key)
	}
}

func TestLoadRejectsBadLeader(t *testing.T) {
	cases := map[string]string{
		"[leader]\nkey = \"alt+a\"":                               "keys.palette",
		"[leader]\nkey = \"ctrl+g\"\n[keys]\npicker = \"ctrl+g\"": "keys.picker",
		"[leader]\nstack_popup = \"1\"":                           "leader.stack_popup",
		"[leader]\nstack_popup = \"ss\"":                          "leader.stack_popup",
		"[leader]\nstack_popup = \" \"":                           "leader.stack_popup",
		"[leader]\nstack_popp = \"o\"":                            "leader.stack_popp",
		"[leader]\nboard_new = \"o\"":                             "leader.board_new",
		"[leader]\nkey = \"s\"":                                   "leader.stack_popup",
		"[leader]\nsticky = \"yes\"":                              "leader.sticky",
		"[leader]\nstack_popup = 1":                               "leader.stack_popup",
	}
	for body, want := range cases {
		dir := t.TempDir()
		path := filepath.Join(dir, "config.toml")
		content := "root = " + strconv.Quote(dir) + "\n" + body + "\n"
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("YM_CONFIG", path)
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want an error naming %s, got %v", body, want, err)
		}
	}
}

func TestLoadLeaderLetterBox(t *testing.T) {
	if !Default().Leader.LetterBox {
		t.Fatal("the letter box should be on by default")
	}
	cfg := loadTOML(t, "[leader]\nletter_box = false\n")
	if cfg.Leader.LetterBox || cfg.Leader.Letters["stack_popup"] != "s" {
		t.Fatalf("letter_box = %v, letters kept: %q", cfg.Leader.LetterBox, cfg.Leader.Letters["stack_popup"])
	}
	if _, ok := cfg.Leader.Letters["letter_box"]; ok {
		t.Fatal("letter_box is not a letter")
	}
}

func TestLoadLeaderSticky(t *testing.T) {
	if Default().Leader.Sticky {
		t.Fatal("sticky should be off by default")
	}
	cfg := loadTOML(t, "[leader]\nsticky = true\n")
	if !cfg.Leader.Sticky || cfg.Leader.Letters["stack_popup"] != "s" {
		t.Fatalf("sticky = %v, letters kept: %q", cfg.Leader.Sticky, cfg.Leader.Letters["stack_popup"])
	}
	if _, ok := cfg.Leader.Letters["sticky"]; ok {
		t.Fatal("sticky is not a letter")
	}
}
