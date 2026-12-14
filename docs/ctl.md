# ym ctl

`ym ctl` is a command that talks to the running ym over a Unix socket. Every agent ym starts can
run it, because it inherits `YM_SOCKET`, so sessions start, brief and stop each other through it.
You can use it too, from any terminal:

```sh
ym ctl list                                # every worktree, its agents and their status
ym ctl summary myrepo/fix-login            # commits, diffstat, queued messages, last agent message
ym ctl spawn myrepo fix-login --prompt "Fix the redirect loop after login"
ym ctl send myrepo/fix-login "Add a test for the expired-token case"
ym ctl interrupt myrepo/fix-login          # press Escape in that agent
ym ctl stop myrepo/fix-login               # close its sessions, keep the worktree
ym ctl open myrepo/fix-login               # start them again, resuming its agents
ym ctl reopen myrepo/fix-login             # stop and open: restart its agents on the same conversations
ym ctl remove myrepo/fix-login             # asks you to confirm, on any screen
ym ctl stage "step 2"                      # from an agent: say what this session is at
ym ctl stage "in review" --worktree myrepo/fix-login  # the same for a worktree's active session
ym ctl describe "Redirect loop after login" # from an agent: say what this session is about
```

- Messages sent with `send` are queued and delivered when the worktree's agent is idle, so they
  never land in the middle of a turn or on a permission prompt. A `send` to a worktree that is not
  open opens it in the background with the message as the first prompt.
- Messages that wait together arrive as one, except slash commands. A message that starts with
  `/name` is delivered alone and in order (a first word with a second `/`, such as `/tmp/x`, is
  a file path and doesn't count; a bare `/tmp` does), so an
  agent can queue `/clear` and then a prompt, also to itself. For Claude, ym types the name and
  pastes the text after it, because Claude doesn't run a command inside a paste of more than a few
  lines. After `/clear` the next message follows within a few seconds. A command that starts
  neither a turn nor a new conversation (`/rename`) holds the next message for about 20 seconds.
- They also wait while you are typing in that agent, so they never land in your own half-written
  message. ym can't read the input box, so it goes by your keys: any key marks a draft, and the
  mark goes when the agent starts the turn after your Enter, after `/clear` or `/resume`, or on
  ctrl+c or Esc twice. It also goes a minute after your last key or paste in that agent: ym can't
  tell that you deleted your text with Backspace, so it doesn't wait for ever. Text you leave
  unsent for longer than that gets the queued message added to it, and both are sent. The agent
  pane's top border shows `1 queued · waiting for your draft` in yellow, and `ym ctl list` shows
  `held`. Commands that run without a turn (`/model`, `/help`) also hold the queue for that
  minute.
- The `send` reply and `list` say why a queue waits: `held` (your draft), `busy` (a turn),
  `prompt` (a permission prompt or a question), `sending` (the last message went out and the
  agent has not started on it yet; the next one waits for that, or 20 s at most), `no-status`
  (ym has not seen the agent's status yet) or `no-agent`. In `--json` it is `wait`. After a
  `/clear` that you send, the next message goes a few seconds after the clear is done, so
  `ym ctl send x "/clear"` followed by a handoff works.
- `list` shows a worktree's PR the way the session list does: `pr=#142`, `pr=#142 draft` or
  `pr=#142 merged`. When it shows none because ym couldn't ask GitHub, it says why:
  `pr=?loading` (just started), `pr=?offline`, `pr=?auth` (`gh` not logged in), `pr=?nogh` (`gh`
  not installed) or `pr=?error` (anything else, such as a rate limit). No `pr=` field means no PR.
- `list` shows `context=210k(warm)` or `context=210k(cold)` on an idle Claude session whose context
  has grown past `usage.context_hint_tokens`: a good moment for /clear or /compact. `cold` means
  the prompt cache expired, so the next message re-sends the whole context at full price anyway.
  In `--json` these are `context_hint` and `context_tokens`. A coordinator can watch its own.
- `session-started` is not for you to run: ym starts claude with a SessionStart hook that calls it
  after `/clear` (a new conversation under a new id) and after `/resume` of another conversation. ym
  then follows the new id, so the session list reads the right transcript and a restore resumes the
  conversation you are in now.
  The hook comes through `--settings` and runs next to your own hooks.
- `spawn` creates the worktree and starts an agent on the prompt without switching your view.
  The reply says the agent's name (`… started a claude agent named Squirtle`), picked from
  `agent_names` (see [config.md](config.md)). It always starts a new conversation, also when a
  removed worktree had the same name. It waits until the worktree is ready, which can take
  minutes on a big repo. If `git worktree add` takes over 10 minutes, ym stops it, removes the
  unfinished worktree and `spawn` fails with `create worktree: creating <name> timed out after
  10m; ym removed the unfinished worktree`. `ym ctl` waits up to 15 minutes for an answer.
- `spawn --model <name>` starts the agent on that model: the name goes to the CLI as `--model`
  (for Claude an alias such as `opus`, `sonnet` or `haiku`, or a full model id). ym does not check
  that the model exists. With a wrong name Claude still starts, `spawn` reports success, and the
  agent's first request fails in its pane. ym doesn't save the model: Claude keeps a resumed
  conversation's model itself, but a `model` setting of `haiku` or `opusplan` can override it. If
  ym has to start a new conversation because the old transcript is gone, it uses the default
  model. With Codex the flag is untested.
- `remove` never deletes on its own: it raises ym's usual remove panel on whatever screen you are
  on, once you have stopped typing for a moment (1.5 s), so it doesn't take a key meant for an
  agent. That panel starts on "cancel" and ignores keys for half a second after it opens. Several
  requests wait in line and come one after another. When run from an agent session, ym later sends
  that session a message with your answer. It is refused while ym is still creating that
  worktree.
- `ym ctl` cannot answer an agent's permission prompt or question. The `!` badge and the attention
  key show which worktree is waiting; you answer there.
- A repo's main checkout is `<repo>/main` (`ym ctl open <repo>/main`). `ym ctl` refuses to spawn
  or remove it.
- `stage` sets a short word for what a session is at (`plan`, `step 2`, `review`), at most 16
  characters, shown in the session list's box and in `ym ctl list`. In the box, the stage is coloured by
  its phase: planning (`plan`, `design grill`, `plan review`), building (`step N`, `fixes`),
  checking (`review`, `ready`, `grill`) and `manual flows`. `done` is gray, and any other
  word is white, so it stands out. Run from an agent, it is for
  that agent's own session: ym gives each agent it starts a `YM_AGENT` token. With `--worktree`,
  it is for that worktree's active session. `--clear` removes it. ym keeps it with the session, so it
  is back after a restart.
- `describe` sets one line on what a session is about ("Redirect loop after login"), at most 60
  characters. It shows in the session's pane border after its name (`╭─Golbat · Redirect loop
  after login──╮`, with `pane_boxes` on), cut with `…` when the pane is narrow, and in
  `ym ctl list`. It picks its session, clears and is kept like `stage`.

Each ym instance has its own socket under `~/.local/state/ym/` (or a short per-user directory under
`/tmp` when that path is too long for a socket). Programs started by ym get its path in
`YM_SOCKET`; from elsewhere, `ym ctl` finds the one running instance and asks you to set
`YM_SOCKET` when there are several.

## Feature managers

A feature split into several sessions can have its own manager: an ordinary worktree session that
plans the feature, starts the other sessions with `ym ctl` and tracks what blocks what. A manager
needs no special support. Start one with a skill as its first prompt:

```sh
ym ctl spawn <repo> <name> --prompt "/feature-coordinator <ticket>"
```

ym can also record the feature, so the manager and anyone else can see which worktrees belong to
it. A feature lives in one repo and has one manager; a worktree belongs to one feature at most.

```sh
ym ctl feature new myrepo abc-100 --manager myrepo/abc-100-coordinator --notes ~/notes/abc-100
ym ctl spawn myrepo abc-101-api --base abc-100 --feature abc-100 --prompt -   # joins the feature
ym ctl feature add myrepo/abc-100 myrepo/some-older-worktree
ym ctl feature list                   # manager, worktrees and gh stacks of every feature
ym ctl list --feature myrepo/abc-100
ym ctl feature show myrepo/abc-100    # its sessions, issues, PRs and the open questions in its notes
ym ctl feature drop myrepo/abc-100    # forget it; the worktrees stay
ym ctl feature set myrepo/abc-100 --linear-project TOIL   # where its issues are tracked
ym ctl feature set myrepo/abc-100 --github-issue 12       # or: issue #12's sub-issues
ym ctl feature set myrepo/abc-100 --notes ~/notes/abc-100 --timeline ~/notes/abc-100/plan.md
ym ctl feature rename myrepo/abc-100 abc-v1                # keeps its sessions, notes and links
```

A feature has one tracker: a Linear project (by name, needs `[repos.<repo>.linear]` in the config,
see [config.md](config.md)) or a GitHub parent issue, whose sub-issues are its issues. Setting one
clears the other; `feature new` takes the same flags. ym fetches the issues, and the PRs they link
to, only for the feature on the overview, and never asks for people (authors, assignees).

```sh
ym ctl pr read allgravy 3083               # you have read #3083 up to its head
ym ctl pr read allgravy 3083 --sha 7025653 # … up to that commit
ym ctl pr unread allgravy 3083
```

A read mark keeps the commit, its authored date and when it was marked, in ym's state on this
machine. The overview and `feature show` then say what came into the PR since: "read 11 Dec · 2
commits +14/−3 since". A rebase or a re-sign gives every commit a new SHA but keeps its authored
date, so after one ym counts the commits authored after the mark. A coordinator marks a PR read
after the user's tour and grill.

`ym ctl list` marks each member with `feature=abc-100`, and the manager with
`feature=abc-100 manager`. A removed worktree drops out of its feature's list. Features are kept in
ym's state file, on this machine only.

`feature show` lists the feature's sessions, with `!` before those waiting for you: an agent on a
prompt or a question, a finished turn you haven't read (`✓`), or the stage `ready`, `waiting` or
`manual flows`. Those come first, then the manager, then the members. Below them come the open
questions from `decisions.md` in the notes folder, one line each with the line it starts on: every
bullet under `## Open questions for the user` (up to the next heading), and every bullet that starts
with `- **Open (` elsewhere. Bullets that start with `(Closed` or with struck-out text (`~~R22~~`)
are closed and left out. Without a notes folder or a `decisions.md`, it says so instead. ym shows
the same as a view, the feature overview (`ctrl+space 4`, see [usage.md](usage.md)).

To stack a new session's branch with `gh stack`, spawn it on the top branch, then run
`gh stack add <branch>` from the top branch's worktree. `gh stack` refuses from any other worktree.
