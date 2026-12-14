# Configuration

`ym` reads `~/.yardmaster/config.toml`, or the path in `YM_CONFIG`. Only a repo root (`root` or
`roots`) is required. Below is every key with its default or an example.

```toml
# Parent directory containing your repos (each immediate child with a .git).
root = "~/code"

# Additional trees to discover repos in, for work split across several
# directories. `root` is simply the first of them, and either key satisfies the
# requirement — set only `roots` if you have no single primary tree. Every entry
# must exist at startup. When two trees hold a repo with the same directory name,
# both are shown with enough of their path to tell them apart ("work/api" and
# "personal/api"); repos with a unique name keep the bare name.
roots = ["~/work", "~/personal"]

# Optional program defaults:
editor = "nvim"
shell  = "/bin/zsh" # defaults to the current $SHELL when omitted

# Where new worktrees and their branches are created ({name} is the worktree name).
worktree_path = ".worktrees/{name}"
branch_name   = "{name}"

# Reopen the worktrees that were open when ym last quit. They start in the
# background while the deck is shown.
restore_sessions = false

# Names for new agent sessions. Each new session gets a random name from the
# list that no open session, and no saved session of an existing worktree,
# uses. When all are taken, a number is added ("Pikachu 2"). Leave it out for
# the 151 first-generation Pokémon; set it to [] for random adjective-noun names
# ("amber-fox").
agent_names = ["Ada", "Grace", "Linus"]

# Run a command in the background whenever a session's folder gains focus
# (switching to it, or ym's window getting focus back). The folder is added as
# the last argument. Empty is off.
focus_command = ""

# Files to bring from the repo's main checkout into every new worktree, usually
# ones git ignores. Entries are glob patterns relative to the repo root (`*`,
# `?`, `[...]`; no `**`). `copy` gives each worktree its own version; on macOS
# it is an APFS clone, so even node_modules copies near-instantly and uses no
# extra disk space until a file changes. `link` makes a symlink to the main
# checkout instead, shared by every worktree. A path that already exists in the
# new worktree is never overwritten, and a pattern that matches nothing is
# skipped. If something cannot be copied, ym says so and opens the worktree
# anyway.
[worktree_files]
copy = [".env", ".env.local"]

# Per-repo rules, keyed by the repo name ym shows (quote names like "work/api").
# Each list replaces the default one only when set, so this repo keeps the
# default `link`; set a list to [] to turn it off for one repo.
[repos.api.worktree_files]
copy = [".env*", "apps/*/.env", "node_modules"]

# Turns on Linear for this repo's features (the feature overview's Issues view
# and `ym ctl feature show`). The command prints a Linear personal API key; ym
# runs it through sh the first time it needs the key and keeps the key in
# memory only. Repos without this section never call Linear.
[repos.api.linear]
key_command = "op read op://Work/Linear/credential"

# Both providers are enabled by default, with Claude initially selected, so
# this whole section may be omitted. `default` must also appear in `enabled`.
[agents]
default = "claude"
enabled = ["claude", "codex"]

[agents.claude]
command = "claude"
args = []

[agents.codex]
command = "codex"
args = []

# Ambient plasma panel on the right of the deck (defaults shown). It only
# animates while the deck is on screen, and hides itself on terminals too
# narrow to split.
[plasma]
pattern = "classic" # classic | waves | interference | lava | ripple
palette = "aurora"  # aurora (blue/purple) | ember (yellow/red) | mono (grayscale)
charset = "dots"    # dots (braille) | shade | blocks
speed   = 0.3       # animation rate; 0 freezes the pattern
width   = 40        # percent of the terminal width; 0 disables the panel

# The plan usage gauge shows in the bar from this percent used (0 always).
# An idle Claude session whose context has grown to context_hint_tokens gets a
# ⌫ mark in the session list: a good moment for /clear or /compact. 0 is off.
# The command palette can hide the marks without changing this setting.
[usage]
threshold           = 50
context_hint_tokens = 150000

# Stack merges require a confirmation by default. This setting bypasses ym's
# confirmation; it is not GitHub's "auto-merge when checks pass" feature.
[stack]
auto_merge = false

# Persistent navigation and pane symbols. `nerd` preserves the default icon
# set; `text` uses labels; `ascii` uses stable single-cell characters.
[display]
icons = "nerd" # nerd | text | ascii
# List every open worktree on its own row under the bar, coloured by its agents.
agent_strip = true
# How the side without focus looks while nvim and the agent are side by side:
# faint keeps its colours darker, gray draws it in plain gray (for terminals
# that don't show faint text).
side_by_side_dim = "faint" # faint | gray
# A rounded box around nvim and the agent, named in its top border. Off brings
# back the line under the bar and the divider between them side by side.
pane_boxes = true
# The colours the flag key (ctrl+space f) gives flagged worktrees in the bar, in order ("#RRGGBB").
highlight_colors = ["#BB80B3", "#B2CCD6", "#FF9CAC", "#80CBC4"]

# The diff viewer (deck `v` and the stack `d` preview). All optional.
[diff]
# Extra flags handed to every diff git runs, before the revision range. A later
# flag wins over ym's own, so `--color=always` here feeds a pager that wants
# coloured input. Good ones to try: --histogram, -C, --color-moved=zebra, -W,
# --ignore-blank-lines.
args    = ["--histogram", "-C"]
# Pathspecs dropped from the diff — the body, the file index, and the +/−
# totals all agree. Lockfiles and snapshots are the usual culprits.
exclude = ["*.lock", "go.sum"]

# An external formatter each file's patch is piped through, rendered verbatim
# inside ym's viewer (which keeps scrolling, file jumps, and the scope toggle).
# Omit the whole subtable to keep ym's built-in styling. The program must not
# page itself, and `{width}` is replaced with the viewer's column count.
[diff.pager]
command = "delta"
args    = ["--paging=never", "--width={width}"]
```

## Agent commands

`command` is the executable and `args` is a list of base arguments inserted right after it, so
wrappers work too:

```toml
[agents]
default = "codex"
enabled = ["codex"]

[agents.codex]
command = "mise"
args = ["exec", "--", "codex"]
```

The old top-level `agent = "claude"` setting is still accepted as a Claude command override. New
configurations should use `[agents.claude]` instead.

## Keys

ym has two ways to run an action: a direct chord from `[keys]`, and a letter after the leader
key from `[leader]` (ym mode, see [usage.md](usage.md#ym-mode)). An action may have both.

Reserved chords are not forwarded to the programs inside the panes. Defaults use alt
(option-as-meta) and F-key chords so they don't collide with LazyVim, zsh, Claude Code or Codex.
The actions whose usual chord takes a key those programs use (the deck, next / previous worktree,
stacks, the stack popup, the flag, the session list) have no chord by default; set one here to
get it back. Every key can be changed, and an empty string (`""`) turns one off. What each one
does is in [usage.md](usage.md#keys).

```toml
[keys]
cycle      = "alt+]"   # next session view (wraps)
cycle_back = "alt+["   # previous session view (wraps)
goto_editor = "alt+1"  # jump to the editor view
goto_agent  = "alt+2"  # jump to the agent view
goto_term   = "alt+3"  # jump to the terminal view
goto_overview = "ctrl+4" # jump to the feature overview
picker      = ""       # return to the deck (ctrl+space 1)
palette     = "alt+a"  # agent board: find, focus, create, restart, or remove agents
board_new     = "ctrl+e" # in the board: new agent
board_restart = "ctrl+r" # in the board: restart the selected agent
board_remove  = "ctrl+d" # in the board: remove the selected agent (asks first)
board_dismiss = "ctrl+x" # in the board: dismiss the selected agent's "your turn"
board_up      = "ctrl+k" # in the board: move the selection up (like ↑)
board_down    = "ctrl+j" # in the board: move the selection down (like ↓)
next_agent  = "f4"     # next agent in the active worktree
prev_agent  = "f3"     # previous agent in the active worktree
next_worktree = ""     # next worktree in the bar, like tabs (wraps; ctrl+space ])
prev_worktree = ""     # previous worktree in the bar (wraps; ctrl+space [)
toggle_stacks = ""     # collapse or expand gh stacks in the bar (ctrl+space S)
side_panel  = ""       # open or close the session list on the left (ctrl+space w)
side_by_side = "ctrl+shift+\\" # nvim and the agent next to each other (ctrl+|)
stack_popup = ""       # the current gh stack's PRs, reviews and checks (ctrl+space s)
global_config = "alt+g" # open the home-directory workspace
attention   = "alt+n"  # jump to the agent needing attention (cycles on repeat)
highlight   = ""       # flag the current worktree with a colour in the bar (toggle; ctrl+space f)
back        = "alt+b"  # return to the previous work location (toggles on repeat)
usage       = "alt+u"  # plan usage for enabled agent providers
help        = "f1"     # toggle the key/legend overlay (also "?" in the deck)
command_palette = "alt+p" # fuzzy-searchable list of every action + its key
quit        = ""       # ask to quit ym (ctrl+space q; ctrl+c on the deck still quits)

# Pane keys on the terminal screen; focus left / right also moves between nvim
# and the agent while they are side by side.
term_split_v    = "alt+v"  # new pane to the right
term_split_h    = "alt+s"  # new pane below
term_zoom       = "alt+z"  # zoom / restore the focused pane
term_close      = "alt+x"  # close the focused pane
term_focus_left = "alt+h"  # directional pane focus (h/j/k/l)
term_focus_down = "alt+j"
term_focus_up   = "alt+k"
term_focus_right = "alt+l"
# Walk the focused pane's scrollback a screenful at a time; the mouse wheel
# scrolls it by three lines. Typing returns the pane to live output, and the bar
# says so while it is parked. Full-screen programs (nvim, the agent TUIs) keep
# their own scrolling instead.
term_scroll_up   = "shift+pgup"
term_scroll_down = "shift+pgdown"
```

### Leader

`key` enters ym mode; each other entry gives an action, by its `[keys]` name, the letter that
runs it in ym mode. Setting one letter keeps the other defaults; `""` turns a letter off, and
`key = ""` turns ym mode off. A letter is one character (`S` and `|` count). ym refuses to start
when two actions share a letter, or when the leader key is also a `[keys]` chord (the board keys
excepted: they only work inside the board). Which letters keep ym mode open is fixed: the views,
worktrees, agents, pane focus and `n`; every other letter runs and leaves. `sticky = true` keeps
ym mode on after every letter, until `i`: a letter that opens an overlay (the palette, the board,
help, a popup) hands it the keys, and ym mode comes back when it closes. `space` also opens the
command palette, and pressing the leader twice sends it to the program. `type_in_pane` is the
letter that leaves ym mode; `esc` only points to it, and leaves only when it is `""`. `letter_box = false`
stops the box of letters that opens after a second in ym mode.

```toml
[leader]
key = "ctrl+space"
sticky = false # true: every letter keeps ym mode on, until i
letter_box = true # false: no box of letters after a second in ym mode
type_in_pane = "i" # leave ym mode and type in the pane
# Keep ym mode open, so you can press them again:
goto_editor = "2"
goto_agent  = "3"
goto_overview = "4"
goto_term   = "5"
next_worktree = "]"
prev_worktree = "["
next_agent  = "."
prev_agent  = ","
term_focus_left  = "h" # side by side: nvim
term_focus_down  = "j" # terminal view only
term_focus_up    = "k" # terminal view only
term_focus_right = "l" # side by side: the agent
attention   = "n"
# Run and leave ym mode:
back        = "b"
palette     = "a"   # the agent board
command_palette = "p"
stack_popup = "s"
toggle_stacks = "S"
highlight   = "f"   # flag the worktree
side_panel  = "w"   # the session list
side_by_side = "|"
picker      = "1"   # the deck (leaves ym mode, unlike 2 3 4)
global_config = "~"
usage       = "u"
help        = "?"
quit        = "q"   # asks first, even with no busy agent
term_split_v = "v"  # these four switch to the terminal view first
term_split_h = "-"
term_zoom    = "z"
term_close   = "x"
```

## Several Claude accounts

Claude Code keeps each login in its own config folder, chosen with `CLAUDE_CONFIG_DIR`. To use,
say, a work and a private account side by side, log in to the second one once
(`CLAUDE_CONFIG_DIR=~/.claude-private claude`) and name the folders whose repos should use it:

```toml
[claude_accounts.private]
config_dir = "~/.claude-private"
folders = ["~/Projects"]
```

Claude agents in repos under one of `folders` start with that account's `CLAUDE_CONFIG_DIR`;
every other repo, and the `~` home workspace, uses the default account (`~/.claude`, or whatever
`CLAUDE_CONFIG_DIR` was when ym started). When folders nest, the longer one wins. ym checks at
startup that `config_dir` and every folder exist, and that no two accounts share one.

Status polling covers every account with an open agent, and the bar's agent strip shows an extra
account's worktrees as one block on a darker background, after the default account's. The usage
gauge shows the account of the worktree in front of you, and the usage overlay lists every
account that is signed in.
