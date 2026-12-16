# Using ym

Keys below are the defaults; all of them can be changed in [config.md](config.md#keys).

## The status bar

A pinned status bar sits at the top at all times. It is a row of spaced **Nerd Font** glyphs (a
Nerd Font is required). The yardmaster is a seedling, lit cyan while you tend the deck and dim
once you drop into a session; the nvim (code) and term (terminal) icons glow blue and the agent
(robot) purple when active, and dim otherwise (faint until a workspace exists). When an agent is
waiting on your input, the `! N` badge on the right signals it. The active repo / worktree shows
on the right. You can **click** any of the four icons to jump to that view (the session icons do
nothing until a workspace is active).

At startup the deck shows `⠹ scanning repos…` until git has looked at every worktree. ym then
reopens the worktrees you had open: the ones you opened last first, three at a time, so the
machine stays responsive while the agents start. Meanwhile the agent board is open with
`⠹ restoring 3 of 14…` at the top. Every worktree being restored has its rows from the start,
with a spinner until it is up, so you can search for one and open it with `enter` at once; `esc`
goes to the deck. The bar shows the same count on every screen until each worktree's nvim and
agents have drawn; then it says `restored 14 workspaces`, or `restored 12 of 14 workspaces` when
some failed to start. A worktree that hangs gives its place up after 30 s. The board closes by
itself when the restore ends, unless you have used it.

## The deck

![The ym deck showing repositories, active worktrees, branch divergence, and the ambient plasma panel](screenshots/worktree-deck.png)

The deck (seedling) has a `NEW` repo fuzzy-finder and an `ACTIVE` list of your worktrees grouped
by repo (`●` running · `○` stopped · `✷` uncommitted changes). ym starts with the focus on
`ACTIVE`; when you have no worktrees yet, it moves to `NEW` once the scan is done.

- Within each repo, worktrees are ordered by when you last opened them in ym (most recent first),
  falling back to git commit time for ones you haven't opened yet. The three most recently opened
  worktrees overall get a `1`/`2`/`3` rank in the left column.
- Before the worktree name, each row shows its session name: the active agent, and `+N` when the
  worktree has more agents (`Abra +1`). Stopped worktrees show the agents they will resume. The
  column is left out when the deck is too narrow.
- Each row shows how far its branch is ahead/behind the repo's main branch (`↑N ↓M`,
  right-aligned). The selected row expands a `└` detail line with new context only: every agent's
  name (when there is more than one), uncommitted diffstat, last commit subject, age, and (when
  available) pull-request state.
- Last-opened times are saved in `$XDG_STATE_HOME/ym/state.json` (default
  `~/.local/state/ym/state.json`).
- A repo's main checkout, the `(main)` row, is an ordinary worktree: open it to get a plain agent
  on the main branch. The row is first in its repo. A repo with no other worktree shows it only
  once it has been opened: type `main` as the name of a new session, or use "open main of <repo>"
  in the command palette.

Deck keys: `tab` switch section · `enter` open · `d` stop · `v` view diff · `x` remove · `r`
refresh · `?` help · `ctrl+c` quit. You can also **click** a row to select it and click it again
to open it (or, in `NEW`, to start naming a worktree).

**Remove.** `x` opens a centered panel with the worktree's divergence and uncommitted diffstat (a
red warning when the tree is dirty) above a list of options: `remove worktree, keep branch` (the
safe default the cursor starts on), `remove worktree and delete branch` (red), `view diff first`,
and `cancel`. Arrow keys (or `j`/`k`) move and `enter` fires the option; the mnemonics also work
directly (`x` `b` keeps the branch, `x` `y` deletes it). The quit and stop guards use the same
panel, starting on `cancel`.

**Locked worktrees.** git locks a new worktree while `git worktree add` checks its files out. A
worktree this ym is still creating can't be removed yet: `x` says it is still being created. If
the lock was left by a create that never finished (an older ym's timeout, or git killed or the
machine shut down mid-create), the remove panel adds a line that removing also unlocks it. A
worktree locked for any other reason (`git worktree lock`) is refused; run `git worktree unlock`
first.

**Slow creates.** Creating a worktree can take minutes on a big repo or one with Git LFS; the deck
shows a `setting up worktree… Ns` row meanwhile. ym gives `git worktree add` 10 minutes. Past that
it stops git and removes the unfinished worktree, and its branch when the create made it, so you
can try again.

**Diff.** `v` opens a read-only diff of everything the branch carries beyond main (committed and
uncommitted; `u` narrows it to the uncommitted changes). It is also offered from the remove panel,
and `x` from the diff goes back to the panel. See `[diff]` in [config.md](config.md) for git flags,
exclusions and an external pager such as `delta`.

## The workspace

![A workspace with three terminal panes running tests, a development server, and a process monitor](screenshots/split-terminal-workspace.png)

Pressing **enter** on a worktree starts nvim, an agent from `agents.default` and a terminal in
that worktree, and drops you into the nvim view. Sessions keep running: switching never relaunches
them, and they last for ym's lifetime.

An agent or nvim pane that is still starting shows `⠹ starting claude…` in its middle (after 150 ms,
so a fast start shows nothing). It counts as started once it has drawn something and then
stayed quiet for 200 ms (at most 3 s after its first text), so Claude's screen appears in one
piece. The seconds appear after 5 s, and after 30 s it says `still starting` and how to
restart the agent. Keys you type into a starting agent wait and are sent once it has started
(`3 keys waiting`); `esc` or `ctrl+c` drops them and goes through at once. A
program that exits before it draws anything leaves a red `claude exited before it started`.

- `alt+]` / `alt+[` cycle the views (nvim → agent → feature overview → terminal → nvim), and
  `alt+1` / `alt+2` / `ctrl+4` / `alt+3` jump straight to one.
- **Feature overview:** `ctrl+space 4` (or `ctrl+4`) shows the current worktree's feature (see
  [ctl.md](ctl.md#feature-managers)) across the whole width: one row per session with its sign,
  name (the manager marked `★`), stage, description and PR. Sessions waiting for you come first,
  their names in bold: `!` a prompt or a question, `✓` a finished turn you haven't read, and `›` a
  stage that hands over to you (`ready`, `waiting`, `manual flows`). Below them are the open
  questions from `decisions.md` in the feature's notes folder, with the line each starts on; they
  are read again within 2 s of a change to the file. `↑` / `↓` (or `k` / `j`) select a session
  and `enter` opens its agent. In a worktree that belongs to no feature, the overview lists the
  features and `enter` shows one; ym remembers the pick for that worktree only, and `esc` goes
  back to the list. `ctrl+4` needs a terminal that reports it as its own key (the
  kitty keyboard protocol); without it, use `ctrl+space 4`.

  A feature's overview is one screen of four boxes in a 2×2 grid: **Sessions** (above) and
  **Open questions** on top, **Issues** and **Timeline** below. Each column shares its height
  between its two boxes; under 120 columns the four boxes stack. `tab` / `shift+tab`, `1`–`4`
  or `h` / `j` / `k` / `l` in ym mode move the focus; the focused box has the lit border, takes
  the rows the other box in its column doesn't need, and gets the arrow keys.
  A box that doesn't fit says which lines it shows in its bottom border. Long open questions wrap.
  Issues lists the feature's tracked issues by milestone (in progress first, canceled last), each
  with its status and, under it, its PRs: state, size, files you ticked "Viewed" on GitHub, and a
  review decision, and your read mark ("read 11 Dec · 2 commits +14/−3 since", see
  [ctl.md](ctl.md)). At the right end of an issue's row is the feature's session working on it, with its stage
  ("Graveler · review"), also before it has a PR: the session on the branch Linear suggests for
  the issue, else on one of its PRs' branches, else on a branch named after the issue
  (`sch-1102-…`, `12-…`). Each session in Sessions says how much of its branch you have still to
  read in nvim's review view (the `:Review` command of the git-review config): "3 to read (1
  changed)" in yellow, "all read" in green. A file counts as read once you ticked it there and
  it hasn't changed since; a branch you never opened there has all its files to read. ym compares
  with the base your last `:Review` of the branch used, else its open PR's base, else origin's
  default branch, and counts only committed changes, as `:Review` does. It recounts every 15
  seconds while the overview is on screen (local git only), and at once on `r`. An issue whose
  session has code to read gets a yellow `●` after its id. PRs of the feature's branches that no issue links to come last. `↑` / `↓`
  select an issue or a PR, `o` opens it in the browser, `enter` goes to the session working on
  its branch, and `m` marks the selected PR read at its head. ym fetches the issues every 5 minutes and the PRs every 2 minutes, only while the
  overview is on screen (and at once when you open it after more than a minute); `r` fetches now.
  Set where the issues come from with `ym ctl feature set` (see [ctl.md](ctl.md#feature-managers)).

  The timeline draws the plan from a Mermaid Gantt chart: `timeline.md` in the feature's notes folder,
  or the file set with `ym ctl feature set … --timeline`. One row per task, one column per day
  (weekends left out when the chart says `excludes weekends`), sections as in the chart, a `◆` for
  a milestone and a line `│` down the chart for today. A bar whose label starts with a ticket id takes its colour from
  that issue's live status (done, in review, in progress); other bars use the chart's own `done`
  and `active` tags. Work not started on the critical path (`crit`) is red. For an issue Linear says has started, the row shows the plan
  in white in the top half of each cell and what really happened in the bottom half, in the
  issue's status colour: from the day it went In Progress to the day it was done or canceled, or
  to today while it runs. So a bar whose coloured half sits to the right of the white one ran
  late. `↑` / `↓` scroll. The
  file is read again within 2 s of a change. ym understands `dateFormat YYYY-MM-DD` and tasks with
  a start date and an end date or a length (`3d`); a task it can't read is named at the top.
- `ctrl+space 1` returns to the deck. From the deck, `ctrl+space 1` jumps to your most recently
  opened worktree, so it toggles between the deck and your latest work.
- **Terminal panes:** `alt+v` / `alt+s` split right / below, `alt+z` zooms, `alt+x` closes,
  `alt+h/j/k/l` move focus. `shift+pgup` / `shift+pgdown` walk a pane's scrollback.
- **Side by side:** `ctrl+|` (`ctrl+shift+\`) shows nvim on the left and the focused agent on the
  right, half the width each. `alt+1` / `alt+2`, `alt+h` / `alt+l` or a click move the keyboard
  between them; the side without focus dims (`display.side_by_side_dim`), and the bar lights both
  icons. Cycling treats the two as one stop (side by side → terminal → side by side). Side by side
  needs 121 columns; without an agent nvim fills the width. ym remembers the choice. Your terminal
  has to report `ctrl+|` as its own key (the kitty keyboard protocol); without it the key arrives
  as `ctrl+\`, so use `ctrl+space |` or pick another `side_by_side` key.
- **Session list:** `ctrl+space w` opens the bar's open worktrees on the left, in the same order, under
  their repo, and under their feature (`⚑ name`, see [ctl.md](ctl.md)) or gh stack. A feature's
  manager comes first, marked `★`. Each agent session is a box: its sign (`!` waiting, `✓` done, `●`
  working, `…` starting) and name in the top border, its worktree inside, with a blank row after each box (a line under its left corner joins the
  boxes of one feature or gh stack). A box with a sign has its border in
  the sign's colour. The session you'd come back to (the current worktree's active agent) has a
  heavy border and an accent bar on its left, in the accent colour when it has no sign. A stage the
  session set with `ym ctl stage` (`step 2`, `review`) sits in the box's bottom border. An idle
  Claude session whose context has grown past `usage.context_hint_tokens` (150k by default) shows
  `⌫ 210k` at the left of that border: a good moment for `/clear` or `/compact`, as every message
  sends the whole context again. It is yellow while the prompt cache is warm and bold red once the
  cache has expired, when the next message re-sends everything at full price anyway. To leave the
  marks out, pick `hide context size on the session list` in the command palette (`show …` brings
  them back); ym remembers the choice, and `ym ctl list` still reports the context size. When the
  worktree's branch has a PR, its number sits at the end of the top border: `#142` in the accent
  colour when open, gray when a draft, and `m#142` in green when merged (only while the branch has
  nothing past the merged commit). A closed PR shows nothing. A long name keeps its room and the
  number goes. Click the number to open the PR in the browser (or pick `open PR #142: repo/wt` in
  the command palette); click elsewhere on a box to open that session. ym asks GitHub through
  `gh` once a minute and soon after an agent finishes a turn, in one light query per repo; it only
  counts PRs from your own repo's remotes, not other forks. When GitHub can't be reached it keeps
  the last numbers. Without `gh`, only a gh stack branch shows a number, the one gh stack keeps
  locally; without a GitHub remote, none shows. When the boxes don't fit, the
  list scrolls with the mouse wheel and
  always moves to show the active session when it changes. `↑ N more` and `↓ N more` count the
  boxes out of view, with how many of them wait for you (`!`) or are done (`✓`); a click on one
  scrolls a page. The list pushes the session to the right (28 columns) instead of covering it, and the bar
  hides its strip while it shows. It hides in terminals under 89 columns (under 150 while side by
  side is on) and on the deck. ym remembers whether it is open. When the bar's strip runs out of
  room, its `+N` opens the list too.
- `alt+g` opens the home-directory workspace (`~`).

## The agent strip

The bar lists every open worktree after its icons, in a fixed order, coloured by what its agents
are doing: yellow while working, green `✓` when done and unread, red `!` when waiting for you (or
exited before it started), `…` while starting, and dim when idle. White means "look at this": a finished agent you have looked at turns white ("your
turn" in the board) until it works again. The current worktree is underlined.

In each repo, the main checkout comes first, unless it belongs to a feature. Then come the
worktrees of a feature (the manager, then the members, a gh stack's members in stack order), then
the repo's other worktrees by name. Inside a feature, a gh stack is neither grouped nor folded.

- Click a name to jump there, or press `ctrl+space [` / `ctrl+space ]` to move left / right like
  tabs (wrapping). ym mode stays on, so `]` again moves on.
- With more than one repo open, each repo's worktrees follow its name
  (`front: beta · zeta │ back: alpha`); the repo names are hidden first when space is short.
- **Flags:** `ctrl+space f` flags the current worktree with a colour, so you can mark the ones you want
  to come back to. Each flag takes the next free colour from `display.highlight_colors` (purple,
  cyan, pink, teal by default) and starts again from the first when all are taken. Press it
  again to remove the flag. While an agent is working, done or waiting, its status colour shows
  instead; the board always shows the flag colour. On a white worktree it dismisses its "your
  turn" and makes it dim.
- **Attention:** `alt+n` (from anywhere) jumps into the agent that most needs you: waiting on input
  first, then unread completions. Pressing it again cycles to the next one. Clicking the `! N`
  badge does the same. `alt+b` returns to where you were before the last jump, restoring its screen
  and focused pane; press it again to toggle back.
- Branches in a `gh stack` are grouped; see [stacks.md](stacks.md#gh-stack-in-the-bar).

## The agent board

![The agent board showing Claude and Codex agents across multiple worktrees](screenshots/agent-board.png)

`alt+a` opens the board for every active worktree. It opens on a search: type part of a repo,
worktree or agent name (`885` finds `sch-885-…`), and the best match moves to the top, selected.
Worktrees without a running agent match too, listed after the agents: `enter` opens them like the
deck does. `enter` on an agent focuses it, and `esc` closes the board.

`ctrl+e` creates an agent, `ctrl+r` restarts the selected one in place, `ctrl+d` removes it, and
`ctrl+x` dismisses its "your turn". These four are chords because the search takes every letter;
change them with the `board_*` keys. `ctrl+j` / `ctrl+k` move the selection down / up like the
arrows (`board_down` / `board_up`). `f3` / `f4` move between the agents of the current worktree.

The new-agent form passes its prompt as the CLI's first prompt; agents run interactively. The
prompt supports several lines: `ctrl+enter` launches, `enter` adds a line. When more than one
provider is enabled, the form adds a Claude/Codex selector, starting on `agents.default`. Board
and bar labels include the provider.

Every new agent gets a name no other session uses, by default a first-generation Pokémon
(`agent_names` in [config.md](config.md)). Claude gets it as its session name (`claude -n`).

## ym mode

`ctrl+space` (the leader) turns on ym mode: the next key is a letter for ym instead of input for
the program in the pane. A cyan `YM` sign shows on the bar next to the view icons and on the
focused pane's bottom border, and the pane hides its cursor. After a
second without a key, a box over the bottom of the pane lists the letters
(`[leader] letter_box = false` turns it off; `?` help lists them too).

- **Move letters keep ym mode on**, so you can press them again: `2` / `3` / `4` / `5` views, `]` / `[`
  worktrees, `.` / `,` agents, `h/j/k/l` pane focus (side by side, `h` / `l` move between nvim and
  the agent), `n` the agent that needs you.
- **Open letters run and leave ym mode:** `b` back, `a` agent board, `p` or `space` command palette,
  `s` stack popup, `S` collapse stacks, `f` flag, `w` session list, `|` side by side, `1` deck,
  `~` home workspace, `u` usage, `?` help, `q` quit (asks first, even with no agent busy); `v` / `-` split the terminal right / below, `z` zoom,
  `x` close (these four switch to the terminal view first).
- `i` leaves, so you type in the pane again (as `i` in nvim). `esc` does not leave: in nvim it
  means "stop typing", so ym only points to `i` (with `type_in_pane = ""`, `esc` leaves).
  `ctrl+space` again leaves and sends `ctrl+space` to the program (nvim's completion,
  say). A letter with no action leaves, is not sent to the program, and the bar says so. A click
  or a paste leaves too.
- With `[leader] sticky = true`, every letter keeps ym mode on until `i`, and an unknown letter
  is only dropped. A letter that opens an overlay hands it the keys; ym mode comes back when the
  overlay closes.
- The leader works on session screens and on the deck. In a text field, a confirm prompt or an
  overlay (board, palette, popups) it goes where keys go today; with help open it closes help.

Every letter, and the leader itself, can be changed in `[leader]` ([config.md](config.md#leader)).

## Command palette, help and usage

![The searchable ym command palette with live keyboard shortcuts](screenshots/command-palette.png)

- `alt+p` (anywhere) opens the **command palette**: a fuzzy-searchable list of every ym action
  with its current key (its chord, or its ym mode letter as `ctrl+space s`), so you can run any
  action and learn its key. `enter` runs, `esc` closes.
  Like the agent board, it keeps one height while you type: up to 20 rows; a longer list scrolls.
- `f1` (anywhere) or `?` (in the deck) shows the key and legend overlay, with each action's chord
  and its ym mode letter; any key closes it.
- `alt+u` shows plan usage for every enabled provider, and for every signed-in
  [Claude account](config.md#several-claude-accounts). The gauge in the bar follows the focused agent and
  its worktree's account, so it never shows another provider's or account's usage.

## How agents are tracked

- Claude status comes from `claude agents --json`. A Claude agent shows its session name from
  Claude, so a `/rename` there shows on the board within one status poll and is saved as the label.
- Each Codex pane owns a private `codex app-server` on a local Unix socket. The stock Codex TUI
  connects to it with `--remote` and still handles approvals and input; ym's passive connection
  watches thread, turn, waiting, completion, failure and disconnect events. This interface is
  experimental, which is why the Codex version matters. Codex events feed the same busy, waiting,
  attention and bell system as Claude, and a failing Claude poll does not erase Codex status.
- Agent state (provider, conversation id, label, pool order, focused agent) is saved in
  `$XDG_STATE_HOME/ym/state.json`. Fresh Claude sessions get a ym-made id right away; Codex thread
  ids are taken from the App Server when the thread starts. On the next open, ym resumes those
  conversations (`codex resume <thread-id>` for Codex). Older state without a provider counts as
  Claude.
- Restart keeps the provider, conversation, label, position and focus. ym starts the replacement
  before swapping it in, so a bad command leaves the current process running.

## Keys

`ctrl+space` then a letter is ym mode (see [above](#ym-mode)); the letters are in the second
column. An empty first column means the action has no chord by default.

| Key | ym mode | What it does |
|---|---|---|
| | `1` | deck (from the deck: latest worktree) |
| `alt+1` / `alt+2` / `ctrl+4` / `alt+3` | `2` / `3` / `4` / `5` | nvim / agent / feature overview / terminal view |
| `alt+]` / `alt+[` | | next / previous view |
| `ctrl+shift+\` | `\|` | nvim and the agent side by side |
| | `w` | session list |
| | `[` / `]` | previous / next worktree |
| | `S` | collapse or expand gh stacks in the bar |
| | `s` | current gh stack's PRs, reviews and checks |
| | `f` | flag the worktree with a colour |
| `alt+n` | `n` | agent that needs you (repeat to cycle) |
| `alt+b` | `b` | back to the previous place |
| `alt+a` | `a` | agent board |
| `ctrl+e` / `ctrl+r` / `ctrl+d` / `ctrl+x` | | in the board: new / restart / remove / dismiss |
| `f3` / `f4` | `,` / `.` | previous / next agent in the worktree |
| `alt+v` / `alt+s` | `v` / `-` | split the terminal right / below |
| `alt+z` / `alt+x` | `z` / `x` | zoom / close the terminal pane |
| `alt+h/j/k/l` | `h/j/k/l` | move focus between panes |
| `shift+pgup` / `shift+pgdown` | | scroll a pane |
| `alt+g` | `~` | home-directory workspace |
| `alt+u` | `u` | plan usage |
| `alt+p` | `p` or `space` | command palette |
| `f1` | `?` | key overlay |
| | `q` | quit ym (asks first) |
