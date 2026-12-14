// Package config loads ym's configuration.
package config

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/mateuszjasiuk/yardmaster/internal/agent"
	"github.com/mateuszjasiuk/yardmaster/internal/plasma"
)

// Config holds ym's runtime configuration.
type Config struct {
	// Root is the parent directory that contains the user's repos. Required
	// unless Roots is set; first-run setup writes this one.
	Root string `toml:"root"`
	// Roots are additional parent directories to discover repos in, for people
	// whose work is split across several organised trees (~/work and ~/personal).
	// Root, when set, is the first of them. Every entry must exist at startup.
	Roots []string `toml:"roots"`
	// Editor is the command launched for the nvim session.
	Editor string `toml:"editor"`
	// Agent is the legacy command launched for a Claude session. Agents.Claude
	// is the canonical provider configuration; this field remains supported so
	// existing config files continue to work.
	Agent string `toml:"agent"`
	// Agents configures the available agent providers and their commands.
	Agents Agents `toml:"agents"`
	// AgentNames are the names ym gives new agent sessions, each one picked so
	// no other session uses it. Empty means random adjective-noun names.
	AgentNames []string `toml:"agent_names"`
	// Shell is the command launched for a terminal session.
	Shell string `toml:"shell"`
	// WorktreePath is the path template for new worktrees, relative to the repo.
	// Supports {name}, with any '/' in the name replaced by '-'.
	WorktreePath string `toml:"worktree_path"`
	// BranchName is the branch-name template for new worktrees. Supports {name}.
	BranchName string `toml:"branch_name"`
	// RestoreSessions reopens, at startup, the workspaces that were open when
	// ym last quit. They start in the background; the deck is shown as usual.
	RestoreSessions bool `toml:"restore_sessions"`
	// FocusCommand runs, in the background, whenever a session's folder gains
	// focus: on switching to it, or when ym's window gets focus back. The
	// folder is added as the last argument. Empty means off.
	FocusCommand string `toml:"focus_command"`
	// WorktreeFiles are the files copied or linked from a repo's main checkout
	// into every new worktree. Repos can replace these lists under Repos.
	WorktreeFiles WorktreeFiles `toml:"worktree_files"`
	// Repos holds per-repo settings, keyed by the repo name ym shows ("api",
	// or "work/api" when two roots hold a repo with the same name).
	Repos map[string]RepoConfig `toml:"repos"`
	// Keys configures the reserved navigation keystrokes.
	Keys Keys `toml:"keys"`
	// Leader configures ym mode: the leader key and one letter per action.
	Leader Leader `toml:"leader"`
	// Usage configures the plan usage-limit gauge.
	Usage Usage `toml:"usage"`
	// Plasma configures the deck's ambient plasma panel.
	Plasma Plasma `toml:"plasma"`
	// Stack configures stacked-PR workflow behavior.
	Stack Stack `toml:"stack"`
	// Display configures terminal rendering choices.
	Display Display `toml:"display"`
	// Diff configures the diff viewer's git invocations and optional external
	// formatter.
	Diff Diff `toml:"diff"`
	// ClaudeAccounts are extra Claude accounts, keyed by a short name shown in
	// the UI. Repos inside an account's folders run Claude with that account;
	// every other repo uses the default one.
	ClaudeAccounts map[string]ClaudeAccount `toml:"claude_accounts"`
}

// ClaudeAccount is one extra Claude login: its own config folder, the
// CLAUDE_CONFIG_DIR Claude Code reads, and the folders whose repos use it.
type ClaudeAccount struct {
	ConfigDir string   `toml:"config_dir"`
	Folders   []string `toml:"folders"`
}

const (
	IconsNerd  = "nerd"
	IconsText  = "text"
	IconsASCII = "ascii"
)

// How the side without focus looks while nvim and the agent are side by side.
const (
	DimFaint = "faint"
	DimGray  = "gray"
)

// Display configures terminal rendering choices.
type Display struct {
	// Icons selects persistent navigation and pane symbols: nerd, text, or ascii.
	Icons string `toml:"icons"`
	// AgentStrip lists every open worktree on its own row under the bar,
	// coloured by its agents' status. On by default.
	AgentStrip bool `toml:"agent_strip"`
	// SideBySideDim is how the side without focus looks side by side: faint
	// keeps its colours darker, gray draws it in plain gray.
	SideBySideDim string `toml:"side_by_side_dim"`
	// PaneBoxes draws a rounded box around nvim and the agent, in place of
	// the line under the bar and the divider between them side by side. On
	// by default.
	PaneBoxes bool `toml:"pane_boxes"`
	// HighlightColors are the colours the highlight key gives flagged
	// worktrees in the agent strip, in order, as "#RRGGBB".
	HighlightColors []string `toml:"highlight_colors"`
}

// DefaultHighlightColors stay apart from the strip's status colours (dim,
// yellow, green, red, white), from the hues the TUI gives a role (blue,
// purple, cyan, orange) and from each other on a dark background.
func DefaultHighlightColors() []string {
	return []string{"#BB80B3", "#B2CCD6", "#FF9CAC", "#80CBC4"}
}

var hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// Stack configures stacked-PR workflow behavior.
type Stack struct {
	// AutoMerge bypasses ym's merge confirmation panel. This is distinct from
	// GitHub auto-merge: an eligible merge runs immediately when requested.
	AutoMerge bool `toml:"auto_merge"`
}

// WorktreeFiles lists files to bring from a repo's main checkout into each
// new worktree, usually ones git ignores (.env, node_modules). Entries are
// filepath.Glob patterns relative to the repo root. A path that already exists
// in the new worktree is never overwritten.
type WorktreeFiles struct {
	// Copy entries are copied, so each worktree gets its own version. On
	// macOS the copy is an APFS clone: fast, and free on disk until changed.
	Copy []string `toml:"copy"`
	// Link entries become symlinks to the main checkout, shared by every
	// worktree.
	Link []string `toml:"link"`
}

// RepoConfig holds settings for one repo.
type RepoConfig struct {
	// WorktreeFiles replaces the top-level lists for this repo, one list at a
	// time: a repo that sets only `copy` keeps the default `link`.
	WorktreeFiles WorktreeFiles `toml:"worktree_files"`
	// Linear turns on Linear for this repo's features. Repos without it never
	// call Linear.
	Linear Linear `toml:"linear"`
}

// Linear is how ym reaches Linear's API for one repo.
type Linear struct {
	// KeyCommand prints a Linear personal API key, such as
	// `op read op://Work/Linear/credential`. It runs through sh the first time
	// a key is needed; the key is held in memory only.
	KeyCommand string `toml:"key_command"`
}

// Diff configures the diff viewer's git invocations and optional external
// formatter.
type Diff struct {
	// Args are extra flags inserted directly after ym's own pinned
	// `--no-ext-diff --no-color` on every patch- and numstat-producing git
	// call the diff viewers make, so a later flag wins: `--color=always` here
	// is how a user feeds a formatter that expects coloured input. Other
	// useful entries: --histogram, -C, --color-moved=zebra, -W,
	// --ignore-blank-lines.
	Args []string `toml:"args"`
	// Exclude are pathspec patterns dropped from every diff. Each entry
	// becomes a `:(exclude)<pattern>` appended after a `--` on the patch
	// call, the numstat call, and the untracked-file listing — all three, so
	// the file index, the +/− totals, and the body never disagree about what
	// is being shown. Typical use is lockfiles and snapshots.
	Exclude []string `toml:"exclude"`
	// Pager is an external formatter the patch body is piped through.
	Pager DiffPager `toml:"pager"`
}

// DiffPager names an external program the diff viewer pipes a file's patch
// through in place of ym's built-in prefix styling.
type DiffPager struct {
	// Command is the program to run. Empty (the default) keeps ym's own
	// built-in styling. When set, each file's patch is piped through Command
	// and its output rendered verbatim, ANSI preserved, inside ym's viewer —
	// ym still owns scrolling and keys, so the program must not page itself:
	// `delta --paging=never`, `diff-so-fancy`, `bat --color=always
	// --language=diff`.
	Command string `toml:"command"`
	// Args are flags passed to Command. A literal {width} is replaced with
	// the viewer's current column count.
	Args []string `toml:"args"`
}

// Agents configures which agent providers can be launched.
type Agents struct {
	// Default is selected when the new-agent form opens.
	Default agent.Provider `toml:"default"`
	// Enabled lists the providers offered for new agents.
	Enabled []agent.Provider `toml:"enabled"`
	Claude  AgentProvider    `toml:"claude"`
	Codex   AgentProvider    `toml:"codex"`
}

// AgentProvider configures one provider's executable and base arguments.
type AgentProvider struct {
	Command string   `toml:"command"`
	Args    []string `toml:"args"`
}

// Provider returns the configuration for p. The zero value is returned for an
// unknown provider.
func (a Agents) Provider(p agent.Provider) AgentProvider {
	switch p {
	case agent.Claude:
		return a.Claude
	case agent.Codex:
		return a.Codex
	default:
		return AgentProvider{}
	}
}

// Plasma configures the ambient animation panel on the right of the deck.
type Plasma struct {
	// Pattern picks the field shape: classic, waves, interference, lava,
	// or ripple.
	Pattern string `toml:"pattern"`
	// Palette picks the color ramp: aurora (blue/purple), ember
	// (yellow/red), or mono (grayscale).
	Palette string `toml:"palette"`
	// Charset picks the density ramp: dots (braille), shade, or blocks.
	Charset string `toml:"charset"`
	// Speed scales the animation rate (0 freezes the pattern; capped at 3).
	Speed float64 `toml:"speed"`
	// Width is the panel's share of the deck as a percent of the terminal
	// width (0 disables the panel; capped at 70).
	Width int `toml:"width"`
}

// Usage configures the plan usage-limit gauge.
type Usage struct {
	// Threshold is the utilization percent at/above which the status-bar
	// usage gauge appears (0 shows it always; values above 100 never show it).
	Threshold int `toml:"threshold"`
	// ContextHintTokens is the context size, in tokens, from which an idle
	// Claude session's box in the session list suggests /clear or /compact.
	// 0 turns the mark off.
	ContextHintTokens int `toml:"context_hint_tokens"`
}

// Keys are the reserved keystrokes ym handles instead of forwarding to an
// embedded session.
type Keys struct {
	// Cycle moves one session view to the right (nvim → claude → feature
	// overview → term → nvim).
	Cycle string `toml:"cycle"`
	// CycleBack moves one session view to the left (the reverse of Cycle).
	CycleBack string `toml:"cycle_back"`
	// GotoEditor / GotoAgent / GotoOverview / GotoTerm jump straight to that
	// session view.
	GotoEditor   string `toml:"goto_editor"`
	GotoAgent    string `toml:"goto_agent"`
	GotoOverview string `toml:"goto_overview"`
	GotoTerm     string `toml:"goto_term"`
	// Picker returns to the YM picker.
	Picker string `toml:"picker"`
	// Palette opens the agent board: a search over every agent across all open
	// worktrees, attention first, plus the new-agent launcher. Legacy-named: the
	// fuzzy-searchable command palette is CommandPalette (below), not this.
	Palette string `toml:"palette"`
	// BoardNew / BoardRestart / BoardRemove / BoardDismiss act on the board's
	// selected agent. They work only while the board is open, and are chords
	// because the board's search takes every plain letter and digit.
	BoardNew     string `toml:"board_new"`
	BoardRestart string `toml:"board_restart"`
	BoardRemove  string `toml:"board_remove"`
	BoardDismiss string `toml:"board_dismiss"`
	// BoardUp / BoardDown move the board's selection like the arrow keys, which
	// keep working too.
	BoardUp   string `toml:"board_up"`
	BoardDown string `toml:"board_down"`
	// NextAgent / PrevAgent cycle the focused agent within the worktree.
	NextAgent string `toml:"next_agent"`
	PrevAgent string `toml:"prev_agent"`
	// NextWorktree / PrevWorktree move through the open worktrees in the order
	// of the bar's agent strip, like tabs.
	NextWorktree string `toml:"next_worktree"`
	PrevWorktree string `toml:"prev_worktree"`
	// ToggleStacks switches the bar's agent strip between collapsing the gh
	// stacks you're not in and showing every stack in full.
	ToggleStacks string `toml:"toggle_stacks"`
	// SidePanel opens or closes the session list on the left of the screen.
	SidePanel string `toml:"side_panel"`
	// SideBySide shows nvim and the agent next to each other, or one at a time.
	SideBySide string `toml:"side_by_side"`
	// StackPopup opens the current gh stack's PRs, reviews and checks.
	StackPopup string `toml:"stack_popup"`
	// Help toggles the key/legend overlay (works in the deck and in sessions).
	Help string `toml:"help"`
	// GlobalConfig opens the home-directory workspace for editing global config.
	GlobalConfig string `toml:"global_config"`
	// Attention jumps straight into the session of the agent that most needs the
	// user — live-waiting agents first, then unread completions — and cycles to
	// the next such agent on each press, collapsing the open-board/scan/select
	// flow into one chord. An empty string disables it.
	Attention string `toml:"attention"`
	// Highlight flags the current worktree in the bar's agent strip with the
	// next free colour of display.highlight_colors; the next press clears it.
	// On a white worktree (an agent's finished output you have seen but not
	// answered) it turns it dim instead.
	Highlight string `toml:"highlight"`
	// Back returns to the work location captured before the last attention jump
	// or cross-worktree activation. Repeated presses toggle between the two.
	Back string `toml:"back"`
	// Terminal pane management (only intercepted on the terminal screen).
	TermSplitV string `toml:"term_split_v"` // new pane to the right
	TermSplitH string `toml:"term_split_h"` // new pane below
	TermZoom   string `toml:"term_zoom"`    // toggle full-size
	TermClose  string `toml:"term_close"`   // close active pane
	// Directional terminal-pane focus (only intercepted on the terminal screen).
	TermFocusLeft  string `toml:"term_focus_left"`
	TermFocusDown  string `toml:"term_focus_down"`
	TermFocusUp    string `toml:"term_focus_up"`
	TermFocusRight string `toml:"term_focus_right"`
	// Terminal scrollback (only intercepted on the terminal screen). These walk
	// the focused pane's history a screenful at a time; the mouse wheel scrolls it
	// too. Any other key returns the pane to live output.
	TermScrollUp   string `toml:"term_scroll_up"`
	TermScrollDown string `toml:"term_scroll_down"`
	// Usage opens the usage overlay on the agent screen.
	Usage string `toml:"usage"`
	// CommandPalette opens the command palette: a fuzzy-searchable list of every
	// ym action, each row showing its live keybinding. It teaches the chords the
	// help overlay documents by letting the user run any action without them.
	// Distinct from Palette, which is the (legacy-named) agent board.
	CommandPalette string `toml:"command_palette"`
	// Quit asks to quit ym (ctrl+c on the deck still quits at once when no
	// agent is busy). No chord by default: ym mode has a letter for it.
	Quit string `toml:"quit"`
}

// Leader is the `[leader]` table. Key enters ym mode; Letters maps an action's
// `[keys]` name to the letter that runs it in ym mode. An empty Key turns ym
// mode off, and an empty letter turns that letter off. Sticky keeps ym mode
// on after every letter, until Esc. LetterBox shows the box of letters after a
// second without a key.
type Leader struct {
	Key       string
	Sticky    bool
	LetterBox bool
	Letters   map[string]string
}

// UnmarshalTOML merges the table over the defaults already in l, so a config
// that sets one letter keeps every other default letter.
func (l *Leader) UnmarshalTOML(data any) error {
	table, ok := data.(map[string]any)
	if !ok {
		return fmt.Errorf("config `leader` must be a table")
	}

	letters := maps.Clone(l.Letters)
	if letters == nil {
		letters = map[string]string{}
	}
	for name, value := range table {
		if flag, isFlag := l.flag(name); isFlag {
			on, ok := value.(bool)
			if !ok {
				return fmt.Errorf("config `leader.%s` must be true or false", name)
			}
			*flag = on
			continue
		}
		s, ok := value.(string)
		if !ok {
			return fmt.Errorf("config `leader.%s` must be a string", name)
		}
		if name == "key" {
			l.Key = s
			continue
		}
		letters[name] = s
	}
	l.Letters = letters

	return nil
}

// flag returns the `[leader]` true/false setting called name, if there is one.
func (l *Leader) flag(name string) (*bool, bool) {
	switch name {
	case "sticky":
		return &l.Sticky, true
	case "letter_box":
		return &l.LetterBox, true
	}

	return nil, false
}

// KeyNames returns the toml names of every `[keys]` action, in field order.
func KeyNames() []string {
	t := reflect.TypeFor[Keys]()
	names := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		names = append(names, t.Field(i).Tag.Get("toml"))
	}
	return names
}

// IsBoardKey reports whether the `[keys]` action name works only inside the
// agent board, so it never clashes with keys used elsewhere.
func IsBoardKey(name string) bool {
	return strings.HasPrefix(name, "board_")
}

// KeyChord returns the `[keys]` chord for the action name, or "" when the name
// is unknown or the action has no chord.
func (k Keys) KeyChord(name string) string {
	v := reflect.ValueOf(k)
	t := v.Type()
	for i := range t.NumField() {
		if t.Field(i).Tag.Get("toml") == name {
			return v.Field(i).String()
		}
	}
	return ""
}

// TypeInPane is the `[leader]` letter that leaves ym mode, so keys go to the
// pane again. It has no `[keys]` chord: outside ym mode the keys already go to
// the pane.
const TypeInPane = "type_in_pane"

// DefaultLeaderLetters are the ym mode letters, by `[keys]` name.
func DefaultLeaderLetters() map[string]string {
	return map[string]string{
		"picker": "1", "goto_editor": "2", "goto_agent": "3", "goto_overview": "4", "goto_term": "5",
		"next_worktree": "]", "prev_worktree": "[",
		"next_agent": ".", "prev_agent": ",",
		"term_focus_left": "h", "term_focus_down": "j", "term_focus_up": "k", "term_focus_right": "l",
		"attention": "n", "back": "b", "palette": "a", "command_palette": "p",
		"stack_popup": "s", "toggle_stacks": "S", "highlight": "f",
		"side_panel": "w", "side_by_side": "|",
		"global_config": "~", "usage": "u", "help": "?", "quit": "q", TypeInPane: "i",
		"term_split_v": "v", "term_split_h": "-", "term_zoom": "z", "term_close": "x",
	}
}

// Default returns a Config populated with defaults (Root left empty).
func Default() Config {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	return Config{
		Editor: "nvim",
		Agent:  "claude",
		Agents: Agents{
			Default: agent.Claude,
			Enabled: []agent.Provider{agent.Claude, agent.Codex},
			Claude:  AgentProvider{Command: "claude"},
			Codex:   AgentProvider{Command: "codex"},
		},
		AgentNames:   DefaultAgentNames(),
		Shell:        shell,
		WorktreePath: ".worktrees/{name}",
		BranchName:   "{name}",
		Keys: Keys{
			Cycle: "alt+]", CycleBack: "alt+[",
			GotoEditor: "alt+1", GotoAgent: "alt+2", GotoTerm: "alt+3",
			// ctrl+4 matches the overview's ym mode letter; no program in a
			// pane uses it. Without the kitty keyboard protocol the terminal
			// sends it as ctrl+\, so then only the letter works.
			GotoOverview: "ctrl+4",
			// The chords that take keys programs use (deck, worktrees, stacks,
			// stack popup, flag, session list) are off: ym mode has a letter
			// for each of them.
			Palette: "alt+a", NextAgent: "f4", PrevAgent: "f3",
			BoardNew: "ctrl+e", BoardRestart: "ctrl+r", BoardRemove: "ctrl+d", BoardDismiss: "ctrl+x",
			BoardUp: "ctrl+k", BoardDown: "ctrl+j",
			SideBySide: "ctrl+shift+\\", Help: "f1", GlobalConfig: "alt+g", Attention: "alt+n", Back: "alt+b",
			TermSplitV: "alt+v", TermSplitH: "alt+s",
			TermZoom: "alt+z", TermClose: "alt+x",
			TermFocusLeft: "alt+h", TermFocusDown: "alt+j",
			TermFocusUp: "alt+k", TermFocusRight: "alt+l",
			// The conventional terminal scrollback chord, and free of the alt+
			// family the pane keys already occupy.
			TermScrollUp: "shift+pgup", TermScrollDown: "shift+pgdown",
			Usage: "alt+u", CommandPalette: "alt+p",
		},
		Leader: Leader{Key: "ctrl+space", LetterBox: true, Letters: DefaultLeaderLetters()},
		Usage:  Usage{Threshold: 50, ContextHintTokens: 150000},
		Display: Display{
			Icons: IconsNerd, AgentStrip: true, SideBySideDim: DimFaint, PaneBoxes: true,
			HighlightColors: DefaultHighlightColors(),
		},
		Plasma: Plasma{
			Pattern: "classic", Palette: "aurora", Charset: "dots",
			Speed: 0.3, Width: 40,
		},
	}
}

// Path returns the config file path. Checks YM_CONFIG env var first, then
// defaults to ~/.yardmaster/config.toml.
func Path() (string, error) {
	if p := os.Getenv("YM_CONFIG"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".yardmaster", "config.toml"), nil
}

// ErrNoConfig is returned by Load when the config file does not exist.
type ErrNoConfig struct {
	Path string
}

func (e *ErrNoConfig) Error() string {
	return fmt.Sprintf("no config file at %s", e.Path)
}

// Load reads the config file, applying defaults for any unset fields. Root must
// resolve to an existing directory.
func Load() (Config, error) {
	cfg := Default()

	path, err := Path()
	if err != nil {
		return cfg, err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, &ErrNoConfig{Path: path}
		}
		return cfg, fmt.Errorf("reading %s: %w", path, err)
	}

	// Decode over the defaults so unset fields keep their default values.
	metadata, err := toml.Decode(string(data), &cfg)
	if err != nil {
		return cfg, fmt.Errorf("parsing %s: %w", path, err)
	}
	// The top-level agent key predates provider configuration. Keep it working
	// as the Claude command unless the new provider-specific key is explicit.
	if metadata.IsDefined("agents", "claude", "command") {
		cfg.Agent = cfg.Agents.Claude.Command
	} else {
		cfg.Agents.Claude.Command = cfg.Agent
	}
	// A repo list that is not set falls back to the top-level one; a list set
	// to [] stays empty, so a repo can opt out.
	for name, rc := range cfg.Repos {
		if !metadata.IsDefined("repos", name, "worktree_files", "copy") {
			rc.WorktreeFiles.Copy = cfg.WorktreeFiles.Copy
		}
		if !metadata.IsDefined("repos", name, "worktree_files", "link") {
			rc.WorktreeFiles.Link = cfg.WorktreeFiles.Link
		}
		cfg.Repos[name] = rc
	}

	if err := cfg.validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// Save writes a minimal config containing just the root path, creating the
// config directory if needed.
func Save(path, root string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating config dir: %w", err)
	}
	content := fmt.Sprintf("root = %q\n", root)
	return os.WriteFile(path, []byte(content), 0o644)
}

// RepoRoots returns every directory to discover repos in, deduplicated and in
// declaration order: Root first (it is what first-run setup writes, and what
// SetRoot updates), then Roots. Callers use this rather than Root so support for
// several trees cannot be lost by a caller that only knows about the one.
func (c Config) RepoRoots() []string {
	var out []string
	seen := map[string]bool{}
	for _, root := range append([]string{c.Root}, c.Roots...) {
		if root == "" || seen[root] {
			continue
		}
		seen[root] = true
		out = append(out, root)
	}
	return out
}

// ClaudeAccountFor returns the extra Claude account for a repo whose main
// checkout is at path: the account with the longest folder that holds path.
// ok is false when path belongs to the default account.
func (c Config) ClaudeAccountFor(path string) (name string, account ClaudeAccount, ok bool) {
	best := -1
	for n, a := range c.ClaudeAccounts {
		for _, folder := range a.Folders {
			if len(folder) > best && pathWithin(path, folder) {
				name, account, ok, best = n, a, true, len(folder)
			}
		}
	}
	return name, account, ok
}

// WorktreeFilesFor returns the files to copy or link into a new worktree of
// the named repo: its own lists when it has a [repos] entry, else the defaults.
func (c Config) WorktreeFilesFor(repoName string) WorktreeFiles {
	if rc, ok := c.Repos[repoName]; ok {
		return rc.WorktreeFiles
	}
	return c.WorktreeFiles
}

// ResolveRoot expands ~ and makes root absolute, returning an error if it
// doesn't point to an existing directory.
func ResolveRoot(root string) (string, error) {
	expanded, err := ExpandTilde(root)
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", fmt.Errorf("resolving %q: %w", root, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("%q: %w", abs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", abs)
	}
	return abs, nil
}

func (c *Config) validate() error {
	if c.Root == "" && len(c.Roots) == 0 {
		return fmt.Errorf("config `root` is required (the directory containing your repos)")
	}
	// Resolve every root up front so a typo is a startup error naming the entry,
	// not a repo list that is quietly missing a whole tree.
	if c.Root != "" {
		abs, err := ResolveRoot(c.Root)
		if err != nil {
			return err
		}
		c.Root = abs
	}
	for i, root := range c.Roots {
		abs, err := ResolveRoot(root)
		if err != nil {
			return fmt.Errorf("config `roots[%d]`: %w", i, err)
		}
		c.Roots[i] = abs
	}
	switch c.Display.Icons {
	case IconsNerd, IconsText, IconsASCII:
	default:
		return fmt.Errorf("config `display.icons` must be %q, %q, or %q", IconsNerd, IconsText, IconsASCII)
	}
	switch c.Display.SideBySideDim {
	case DimFaint, DimGray:
	default:
		return fmt.Errorf("config `display.side_by_side_dim` must be %q or %q", DimFaint, DimGray)
	}
	if len(c.Display.HighlightColors) == 0 {
		return fmt.Errorf("config `display.highlight_colors` must list at least one colour")
	}
	for i, col := range c.Display.HighlightColors {
		if !hexColor.MatchString(col) {
			return fmt.Errorf("config `display.highlight_colors[%d]` must be a colour like \"#D3869B\", got %q", i, col)
		}
	}
	if !c.Agents.Default.Valid() {
		return fmt.Errorf("config `agents.default` must be %q or %q", agent.Claude, agent.Codex)
	}
	enabled := make(map[agent.Provider]bool, len(c.Agents.Enabled))
	for _, provider := range c.Agents.Enabled {
		if !provider.Valid() {
			return fmt.Errorf("unknown agent provider %q in `agents.enabled`", provider)
		}
		if enabled[provider] {
			return fmt.Errorf("duplicate agent provider %q in `agents.enabled`", provider)
		}
		enabled[provider] = true
		if c.Agents.Provider(provider).Command == "" {
			return fmt.Errorf("config `agents.%s.command` is required when %q is enabled", provider, provider)
		}
	}
	if !enabled[c.Agents.Default] {
		return fmt.Errorf("config `agents.default` %q must be present in `agents.enabled`", c.Agents.Default)
	}
	if err := c.validateClaudeAccounts(); err != nil {
		return err
	}
	if err := c.validateLeader(); err != nil {
		return err
	}
	if c.Usage.ContextHintTokens < 0 {
		return fmt.Errorf("config `usage.context_hint_tokens` must be 0 (off) or more, got %d", c.Usage.ContextHintTokens)
	}
	// A negative threshold is meaningless; treat it as "always show".
	if c.Usage.Threshold < 0 {
		c.Usage.Threshold = 0
	}
	// Numeric plasma fields clamp quietly; variant names must exist so a
	// typo fails at startup with the valid options instead of a silent
	// fallback. Width 0 disables the panel, in which case the names are
	// irrelevant and skipped.
	c.Plasma.Speed = min(max(c.Plasma.Speed, 0), 3)
	c.Plasma.Width = min(max(c.Plasma.Width, 0), 70)
	if c.Plasma.Width > 0 {
		if err := plasma.Validate(plasma.Options{
			Pattern: c.Plasma.Pattern,
			Palette: c.Plasma.Palette,
			Charset: c.Plasma.Charset,
		}); err != nil {
			return err
		}
	}
	if len(c.Diff.Pager.Args) > 0 && c.Diff.Pager.Command == "" {
		return fmt.Errorf("config `diff.pager.args` needs a `diff.pager.command` to run")
	}
	for _, arg := range c.Diff.Args {
		if arg == "" {
			return fmt.Errorf("config `diff.args` entries must not be empty")
		}
		// ym appends the revision range (e.g. main...HEAD) after these flags.
		// A bare -- terminates option parsing, so git would read the range as
		// a path and report a nonexistent file rather than diffing anything.
		if arg == "--" {
			return fmt.Errorf("config `diff.args` must not contain `--`; use `diff.exclude` to drop paths instead")
		}
	}
	for _, pattern := range c.Diff.Exclude {
		if pattern == "" {
			return fmt.Errorf("config `diff.exclude` entries must not be empty")
		}
	}
	for _, name := range c.AgentNames {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("config `agent_names` entries must not be empty")
		}
	}
	if err := validateWorktreeFiles("worktree_files", c.WorktreeFiles); err != nil {
		return err
	}
	for name, rc := range c.Repos {
		if err := validateWorktreeFiles("repos."+name+".worktree_files", rc.WorktreeFiles); err != nil {
			return err
		}
	}
	return nil
}

// validateWorktreeFiles checks that every pattern stays inside the repo, so a
// rule can never read from or write to somewhere outside the two checkouts.
func validateWorktreeFiles(key string, wf WorktreeFiles) error {
	lists := []struct {
		name     string
		patterns []string
	}{{"copy", wf.Copy}, {"link", wf.Link}}
	for _, list := range lists {
		for i, pattern := range list.patterns {
			if err := checkWorktreePattern(pattern); err != nil {
				return fmt.Errorf("config `%s.%s[%d]`: %w", key, list.name, i, err)
			}
		}
	}
	return nil
}

func checkWorktreePattern(pattern string) error {
	if pattern == "" {
		return fmt.Errorf("must not be empty")
	}
	if filepath.IsAbs(pattern) || strings.HasPrefix(pattern, "~") {
		return fmt.Errorf("%q must be relative to the repo root", pattern)
	}
	for _, part := range strings.Split(filepath.ToSlash(pattern), "/") {
		if part == ".." {
			return fmt.Errorf("%q must not contain `..`", pattern)
		}
	}
	if filepath.Clean(pattern) == "." {
		return fmt.Errorf("%q names the whole repo; list the files instead", pattern)
	}
	if _, err := filepath.Match(pattern, ""); err != nil {
		return fmt.Errorf("%q: %w", pattern, err)
	}
	return nil
}

// validateLeader refuses a ym mode that can't work: a leader key that is also
// a `[keys]` chord, a letter for an action that doesn't exist, a letter that
// is more than one key, or two actions on one letter.
func (c *Config) validateLeader() error {
	key := c.Leader.Key
	name, taken := c.Keys.chordNamed(key)
	if key != "" && taken {
		return fmt.Errorf("config `leader.key` %q is also `keys.%s`", key, name)
	}

	names := KeyNames()
	owners := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(c.Leader.Letters)) {
		letter := c.Leader.Letters[name]
		isAction := name == TypeInPane || slices.Contains(names, name) && !IsBoardKey(name)
		if !isAction {
			return fmt.Errorf("config `leader.%s` is not a ym action", name)
		}
		if letter == "" {
			continue
		}
		if !isOneKey(letter) {
			return fmt.Errorf("config `leader.%s` must be one key, like \"s\", got %q", name, letter)
		}
		if letter == key {
			return fmt.Errorf("config `leader.%s` %q is the leader key itself", name, letter)
		}
		if other, dup := owners[letter]; dup {
			return fmt.Errorf("config `leader.%s` and `leader.%s` both use %q; set one of them to \"\" to free the letter (it may be a default)", other, name, letter)
		}
		owners[letter] = name
	}

	return nil
}

// chordNamed returns the `[keys]` action, other than a board key, whose chord
// is key.
func (k Keys) chordNamed(key string) (string, bool) {
	for _, name := range KeyNames() {
		chord := k.KeyChord(name)
		if !IsBoardKey(name) && chord == key {
			return name, true
		}
	}

	return "", false
}

// isOneKey reports whether s is a single printable character other than a
// space: the keys ym mode reads as letters.
func isOneKey(s string) bool {
	r, size := utf8.DecodeRuneInString(s)
	return size == len(s) && r != utf8.RuneError && unicode.IsPrint(r) && !unicode.IsSpace(r)
}

// validateClaudeAccounts resolves each account's paths and rejects typos at
// startup: a mistyped folder would otherwise send its repos to the default
// account without a word.
func (c *Config) validateClaudeAccounts() error {
	dirs := map[string]string{}
	folders := map[string]string{}
	for name, a := range c.ClaudeAccounts {
		key := "claude_accounts." + name
		if a.ConfigDir == "" {
			return fmt.Errorf("config `%s.config_dir` is required", key)
		}
		dir, err := ResolveRoot(a.ConfigDir)
		if err != nil {
			return fmt.Errorf("config `%s.config_dir`: %w", key, err)
		}
		if other, dup := dirs[dir]; dup {
			return fmt.Errorf("config `%s.config_dir` is also used by `claude_accounts.%s`", key, other)
		}
		dirs[dir] = name
		a.ConfigDir = dir
		if len(a.Folders) == 0 {
			return fmt.Errorf("config `%s.folders` needs at least one folder", key)
		}
		for i, f := range a.Folders {
			abs, err := ResolveRoot(f)
			if err != nil {
				return fmt.Errorf("config `%s.folders[%d]`: %w", key, i, err)
			}
			if other, dup := folders[abs]; dup && other != name {
				return fmt.Errorf("config `%s.folders[%d]` is also listed by `claude_accounts.%s`", key, i, other)
			}
			folders[abs] = name
			a.Folders[i] = abs
		}
		c.ClaudeAccounts[name] = a
	}
	return nil
}

// pathWithin reports whether path is dir or inside it.
func pathWithin(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// ExpandTilde returns path with a leading "~" or "~/" replaced by the home
// directory: "~/notae/f" gives "/Users/me/notae/f". Other paths come back as
// they are.
func ExpandTilde(path string) (string, error) {
	if path == "~" || len(path) >= 2 && path[:2] == "~/" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if path == "~" {
			return home, nil
		}
		return filepath.Join(home, path[2:]), nil
	}
	return path, nil
}
