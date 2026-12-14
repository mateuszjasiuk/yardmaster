package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/state"
	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

// prMarkedMsg carries a fetched PR for `ym ctl pr read`, to mark on the UI loop.
type prMarkedMsg struct {
	pending *ctl.Pending
	repo    string
	number  int
	mark    state.PRRead
	err     error
}

// markIssueRowRead marks the selected PR row of feature key read at the PR's
// head, from the last fetch.
func (m Model) markIssueRowRead(key string, row issueRow) (tea.Model, tea.Cmd) {
	numberText, isPR := strings.CutPrefix(row.key, "pr:")
	number, err := strconv.Atoi(numberText)
	if !isPR || err != nil {
		return m, m.flashCmd("m marks a PR read: select a PR line")
	}
	pr, fetched := m.featureBoards[key].prs[number]
	if !fetched {
		return m, m.flashCmd(fmt.Sprintf("#%d wasn't fetched, so its head isn't known", number))
	}

	repoName, _, _ := strings.Cut(key, "/")
	m.state.MarkPRRead(repoName, pr.Number, state.PRRead{SHA: pr.Head, Authored: pr.HeadAuthored(), At: time.Now()})

	return m, tea.Batch(m.writeStateCmd(), m.flashCmd(fmt.Sprintf("#%d read at %s", pr.Number, shortSHA(pr.Head))))
}

// ctlPRRead answers `ym ctl pr read`: it fetches the PR off the UI loop and
// marks it read at SHA, or at its head without one.
func (m Model) ctlPRRead(p *ctl.Pending) (tea.Model, tea.Cmd) {
	req := p.Req
	dir, err := m.repoDir(req.Repo)
	if err != nil {
		p.Fail(err)
		return m, nil
	}

	return m, func() tea.Msg {
		prs, err := tracker.PRDetails(dir, []int{req.Number})
		if err != nil {
			return prMarkedMsg{pending: p, err: err}
		}
		pr, ok := prs[req.Number]
		if !ok {
			return prMarkedMsg{pending: p, err: fmt.Errorf("no PR #%d in %s", req.Number, req.Repo)}
		}
		mark, err := readMarkAt(pr, req.SHA)

		return prMarkedMsg{pending: p, repo: req.Repo, number: req.Number, mark: mark, err: err}
	}
}

// readMarkAt is a read mark at the PR's commit whose SHA starts with sha, or
// at its head when sha is "".
func readMarkAt(pr tracker.PR, sha string) (state.PRRead, error) {
	if sha == "" {
		return state.PRRead{SHA: pr.Head, Authored: pr.HeadAuthored(), At: time.Now()}, nil
	}
	for _, commit := range pr.Commits {
		if strings.HasPrefix(commit.SHA, sha) {
			return state.PRRead{SHA: commit.SHA, Authored: commit.Authored, At: time.Now()}, nil
		}
	}

	return state.PRRead{}, fmt.Errorf("%s is not among #%d's newest %d commits", sha, pr.Number, len(pr.Commits))
}

// handlePRMarked keeps the mark `ym ctl pr read` asked for, and answers it.
func (m Model) handlePRMarked(msg prMarkedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		msg.pending.Fail(msg.err)
		return m, nil
	}
	m.state.MarkPRRead(msg.repo, msg.number, msg.mark)

	msg.pending.Reply(ctl.Response{OK: true, Message: fmt.Sprintf("#%d read at %s", msg.number, shortSHA(msg.mark.SHA))})
	return m, m.writeStateCmd()
}

// ctlPRUnread answers `ym ctl pr unread`.
func (m Model) ctlPRUnread(p *ctl.Pending) (tea.Model, tea.Cmd) {
	req := p.Req
	if !m.state.UnmarkPRRead(req.Repo, req.Number) {
		p.Fail(fmt.Errorf("#%d in %s has no read mark", req.Number, req.Repo))
		return m, nil
	}

	p.Reply(ctl.Response{OK: true, Message: fmt.Sprintf("#%d is not read any more", req.Number)})
	return m, m.writeStateCmd()
}

// repoDir is the main checkout of ym's repo repoName.
func (m Model) repoDir(repoName string) (string, error) {
	for _, group := range m.groups {
		if group.Repo.Name == repoName {
			return group.Repo.Path, nil
		}
	}

	return "", fmt.Errorf("no repo %q (run `ym ctl list`)", repoName)
}

// shortSHA is a commit's first 10 characters.
func shortSHA(sha string) string {
	return sha[:min(10, len(sha))]
}
