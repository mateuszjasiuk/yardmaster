# End-to-end tests

The tests in `e2e/` run the real `ym` binary in a pseudo-terminal, type keys, run `ym ctl`, and
check what ym draws. The agent is a fake `claude` (`e2e/fakeclaude`), so the tests check ym, not
Claude.

```sh
go test -count=1 -tags e2e -timeout 3m ./e2e/
go test -count=1 -tags e2e -timeout 3m -run TestSendWhileTypingIsHeld -v ./e2e/
```

- The `e2e` build tag keeps them out of a plain `go test ./...`. CI runs them on every PR to
  `main`.
- Always pass `-count=1`. `TestMain` builds ym and the fake itself, so Go's test cache can't see
  a change in ym and would report an old result.
- A failing wait prints the screen, and each fake agent's log and input box.

## What a test gets

`Start(t)` runs ym in a 120×40 terminal with everything in a temporary folder under `/tmp`: its
home, config, state, control socket, and a git repo named `repo`. ym gets a clean environment, so
it never sees your Claude config, your real ym, your nvim or shell config, or your git signing.
The editor and the shell are `/bin/sh`. `security`, `gh` and `codex` are stubs that fail, so the
usage gauge can't read your Claude token from the keychain.

`YM_STATUS_POLL=100ms` makes ym poll the agents' status every 100 ms instead of every 2–30 s. It
exists for these tests; users have no reason to set it.

| Call | What it does |
|------|--------------|
| `term.Spawn("e2e")` | `ym ctl spawn repo e2e`; returns its agent, Alpha, once ym has polled it |
| `term.OpenAgent(a)` | opens the worktree from the deck and goes to the agent pane |
| `term.NewAgent("repo/e2e")` | starts a second agent, Alpha 2, from the agents board |
| `term.Type("fix the")`, `term.Press("ctrl+c", "enter")` | keys, in the legacy encoding |
| `term.Type("\x1b\x1b")`, `term.Paste("…")` | bytes in one write (a fast double Esc); a bracketed paste |
| `term.Ctl("send", "repo/e2e", "hi")` | `ym ctl` against this ym; returns its output |
| `term.WaitFor(text)`, `term.WaitGone(text)` | wait for text on the screen, or for it to go |
| `term.WaitForColor(text, "yellow")` | text drawn in a palette role (`tui.PaletteColor`) |
| `term.Worktree("repo/e2e")`, `term.WaitWorktree(…)` | the entry in `ym ctl list --json` |
| `term.WaitPolls(2)` | wait until ym has run the fake's `agents --json` twice more |
| `a.Idle()`, `a.Waiting()` | end the agent's turn; show a permission prompt (waits until ym sees it) |
| `a.WaitStatus("busy")` | wait until ym itself sees the status |
| `a.Box()`, `a.WaitBox(text)` | the agent's input box, exactly |
| `a.Log()`, `a.WaitLog(lines…)` | what the agent received: `got: "…"` per message, `answered: …` per prompt |

## The fake claude

It copies the parts of Claude that ym depends on:
- Typed keys go into the input box. Enter submits it: it logs `got: "<text>"` and turns busy.
  The turn lasts until the test calls `a.Idle()`. An Enter while busy logs the message at once.
- While the last word starts with `@`, Enter picks a file (adds a space) and sends nothing.
- ctrl+c, and two Esc within 1 s, empty the box.
- On a prompt (`a.Waiting()`), a key answers it and the turn goes on; Esc stops the turn.
- It turns on bracketed paste, so a pasted newline is text, not Enter.
- `agents --json` prints every running fake's status and counts the call in `polls.log`.

## Writing a test

Wait for something ym does; never sleep and hope. Three rules keep tests stable:
- **Before a key that depends on ym's view of the agent, wait until ym sees it.** `a.Idle()` and
  `a.Waiting()` already wait. After an Enter that starts a turn, call `a.WaitStatus("busy")`.
- **To check that something did not happen, give ym the chance first, then check a positive
  fact.** `term.WaitPolls(2)`, then for example "ym still lists the message as queued".
- **Check exact values:** `a.WaitBox("fix the")`, `a.WaitLog(...)` with every line in order.

Keys sent one by one can reach the fake in one read. It reads Esc followed by any byte as alt+key
and ignores both, so after `Press("esc")` wait for something (or ~100 ms) before the next key.
It also handles ASCII typing only, and pastes of a few KB at most.

```go
func TestSendWhileTypingIsHeld(t *testing.T) {
	term, alpha := openAgent(t)

	term.Type("fix the")
	alpha.WaitBox("fix the")
	reply := send(term, "hi")

	assertReply(t, reply, "held: the user is typing")
	term.WaitForColor(heldSign, "yellow")
	assertHeld(t, term, alpha, 1, "fix the")
}
```

The test config sets `agent_names = ["Alpha"]`. ym picks names at random from that list, so with
one name the first agent is always Alpha and the second Alpha 2.

## What stays manual

The fake encodes what we believe Claude does. If Claude changes, these tests still pass. Check
these by hand with real Claude:
- ctrl+c and a fast double Esc really empty Claude's box.
- Claude's `@file` menu, slash commands and rewind menu, and Enter picking from them.
- A message typed while Claude is busy: Claude queues it, and at the end of the turn it and ym's
  delivery don't land in each other.
- Claude's permission prompt: answering it with a number or Esc.
- A large paste that Claude shows as `[Pasted text #1]`.
- The kitty keyboard encoding (the tests send legacy keys; the terminal library has no kitty
  support). The hold rules are the same in both, but key decoding differs.
- Short turns and local commands (`/clear`, `/model`) that `claude agents --json` never reports
  as busy.
