package tui

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/state"
	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

// issueRow is one line of the Issues box. A row with a key can be selected:
// an issue ("issue:SCH-1106") or a PR. A PR's key names the issue it is under
// ("pr:SCH-1106:3083", "pr:other:3090"), since one PR can sit under two
// issues. url is what o opens, branches are where enter looks for a session,
// and pr is the PR's number in the feature's repo, for m (0 on other rows).
type issueRow struct {
	key      string
	text     string
	url      string
	branches []string
	pr       int
}

// featureIssues is the shown feature's issues and PRs as `feature show`
// reports them, from the last fetch. It never fetches.
func (m Model) featureIssues(key string) ctl.FeatureIssues {
	return issuesReport(trackerName(m.state.Features[key]), m.featureBoards[key], m.featureReads(key))
}

// featureReads are the read marks of every PR in feature key's repo, by
// number. A copy, so a fetch running off the UI loop may read it.
func (m Model) featureReads(key string) map[int]state.PRRead {
	repoName, _, _ := strings.Cut(key, "/")
	reads := map[int]state.PRRead{}
	for readKey, mark := range m.state.PRReads {
		repoOf, number, ok := strings.Cut(readKey, "#")
		if !ok || repoOf != repoName {
			continue
		}
		if prNumber, err := strconv.Atoi(number); err == nil {
			reads[prNumber] = mark
		}
	}

	return reads
}

// trackerName is `Linear "TOIL"`, "GitHub #12", or "" without a tracker.
func trackerName(feature *state.Feature) string {
	switch {
	case feature.LinearProject != "":
		return "Linear " + strconv.Quote(feature.LinearProject)
	case feature.GitHubIssue != 0:
		return "GitHub #" + strconv.Itoa(feature.GitHubIssue)
	}

	return ""
}

// issuesReport is one fetch entry as `feature show` reports it, with the
// read marks on its PRs.
func issuesReport(trackerName string, entry featureBoard, reads map[int]state.PRRead) ctl.FeatureIssues {
	out := ctl.FeatureIssues{
		Tracker:       trackerName,
		Repo:          entry.repo,
		Groups:        entry.board.Groups(),
		IssuesAt:      entry.issuesAt,
		PRsAt:         entry.prsAt,
		IssuesProblem: entry.issuesErr,
		PRsProblem:    entry.prsErr,
		Loading:       entry.loading,
		NvimReads:     entry.nvimReads,
		NvimProblem:   entry.nvimErr,
	}

	numbers := make([]int, 0, len(entry.prs))
	for number := range entry.prs {
		numbers = append(numbers, number)
	}
	slices.Sort(numbers)
	for _, number := range numbers {
		out.PRs = append(out.PRs, entry.prs[number])
	}
	linked := linkedPRs(entry.board, entry.repo)
	for _, pr := range out.PRs {
		if !slices.Contains(linked, pr.Number) {
			out.OtherPRs = append(out.OtherPRs, pr.Number)
		}
		if mark, ok := reads[pr.Number]; ok {
			out.Reads = append(out.Reads, ctl.PRRead{Number: pr.Number, SHA: mark.SHA, At: mark.At, Since: pr.Since(mark.SHA, mark.Authored)})
		}
	}

	return out
}

// linkedPRs are the numbers of the PRs in repo that an issue links to.
func linkedPRs(board tracker.Board, repo string) []int {
	var numbers []int
	for _, issue := range board.Issues {
		for _, pr := range issue.PRs {
			if pr.Repo == repo {
				numbers = append(numbers, pr.Number)
			}
		}
	}

	return numbers
}

// overviewIssueRows are the Issues view's lines for feature key in w columns:
// a status line, then per milestone its issues, each followed by its PRs, then
// the feature's other PRs.
func (m Model) overviewIssueRows(key string, w int) []issueRow {
	issues := m.featureIssues(key)
	prs := map[int]tracker.PR{}
	for _, pr := range issues.PRs {
		prs[pr.Number] = pr
	}
	reads := map[int]string{}
	for number := range prs {
		reads[number] = ctl.ReadText(nil)
	}
	for _, read := range issues.Reads {
		reads[read.Number] = ctl.ReadText(&read)
	}
	rows := m.issuesStatusRows(key, issues, w)

	var sessions []ctl.WorktreeInfo
	if overview, err := m.featureOverview(key); err == nil {
		sessions = overview.Sessions
	}

	idWidth := 0
	for _, group := range issues.Groups {
		for _, issue := range group.Issues {
			idWidth = max(idWidth, len(issue.ID))
		}
	}
	for _, group := range issues.Groups {
		rows = append(rows, issueRow{}, issueRow{text: "  " + milestoneHeader(group)})
		for _, issue := range group.Issues {
			unread := codeToRead(issue, issues)
			rows = append(rows, issueLine(issue, prs, sessions, unread, idWidth, w))
			for _, ref := range issue.PRs {
				if issues.InOtherRepo(ref) {
					rows = append(rows, otherRepoPRLine(issue.ID, ref))
					continue
				}
				rows = append(rows, prLine("pr:"+issue.ID, ref.Number, prs, reads[ref.Number], nvimMark(issues, prs, ref.Number), "", w))
			}
		}
	}
	if len(issues.OtherPRs) > 0 {
		rows = append(rows, issueRow{}, issueRow{text: "  " + headerStyle.Render("Other PRs") + countStyle.Render(" · the feature's branches, on no issue")})
		for _, number := range issues.OtherPRs {
			rows = append(rows, prLine("pr:other", number, prs, reads[number], nvimMark(issues, prs, number), prs[number].Title, w))
		}
	}

	return rows
}

// issuesStatusRows say where the issues come from, how old the data is, and
// what failed. Without a tracker they say how to set one.
func (m Model) issuesStatusRows(key string, issues ctl.FeatureIssues, w int) []issueRow {
	now := time.Now()
	var parts []string
	if issues.Tracker != "" {
		parts = append(parts, issues.Tracker, "issues "+ctl.Ago(issues.IssuesAt, now))
	}
	parts = append(parts, "PRs "+ctl.Ago(issues.PRsAt, now))
	if issues.Loading {
		parts = append(parts, "fetching…")
	}
	rows := []issueRow{{text: "  " + countStyle.Render(truncateTo(strings.Join(parts, " · "), w-2))}}

	if issues.Tracker == "" {
		hint := fmt.Sprintf("No tracker: ym ctl feature set %s --linear-project <name>, or --github-issue <number>", key)
		rows = append(rows, issueRow{text: "  " + dimStyle.Render(truncateTo(hint, w-2))})
	}
	for _, problem := range []string{issues.IssuesProblem, issues.PRsProblem, issues.NvimProblem} {
		if problem != "" {
			rows = append(rows, issueRow{text: "  " + errStyle.Render(truncateTo(problem, w-2))})
		}
	}

	return rows
}

// milestoneHeader is "V1 · 5 of 12 done", or "No milestone".
func milestoneHeader(group tracker.Group) string {
	done := 0
	for _, issue := range group.Issues {
		if issue.Kind == tracker.KindDone {
			done++
		}
	}

	return headerStyle.Render(group.Name()) + countStyle.Render(fmt.Sprintf(" · %d of %d done", done, len(group.Issues)))
}

// The Issues view's status column width.
const issueStatusW = 12

// issueLine is "SCH-1106  In Review    api TOIL module", the status coloured
// by its kind, and at the right end the session working on it with its stage
// ("Graveler · review"), so work without a PR shows too. A yellow dot after
// the id says one of its PRs has code left to read in nvim.
func issueLine(issue tracker.Issue, prs map[int]tracker.PR, sessions []ctl.WorktreeInfo, unread bool, idWidth, w int) issueRow {
	var branches []string
	for _, ref := range issue.PRs {
		if pr, ok := prs[ref.Number]; ok {
			branches = append(branches, pr.Branch)
		}
	}
	session, found := issueSession(issue, branches, sessions)
	mark := ""
	if found {
		mark = issueSessionMark(session)
		branches = append([]string{session.Branch}, branches...)
	}

	status := truncateTo(issue.Status, issueStatusW)
	titleRoom := max(0, w-3-idWidth-3-issueStatusW-1)
	if mark != "" {
		titleRoom = max(0, titleRoom-lipgloss.Width(mark)-2)
	}
	title := nameStyle.Render(truncateTo(issue.Title, titleRoom))
	if issue.Kind == tracker.KindCanceled {
		title = dimStyle.Render(truncateTo(issue.Title, titleRoom))
	}
	gap := "   "
	if unread {
		gap = " " + dirtyStyle.Render("●") + " "
	}
	text := padLine(nameStyle.Render(issue.ID), idWidth) + gap +
		padLine(kindStyle(issue.Kind).Render(status), issueStatusW) + " " + title
	text += overviewRight(mark, w-3, lipgloss.Width(text))

	return issueRow{key: "issue:" + issue.ID, text: text, url: issue.URL, branches: branches}
}

// issueSession is the feature's session working on issue: the one on the
// issue's suggested branch, else on one of its PRs' branches, else on a
// branch named after the issue.
func issueSession(issue tracker.Issue, prBranches []string, sessions []ctl.WorktreeInfo) (ctl.WorktreeInfo, bool) {
	for _, session := range sessions {
		if session.Branch != "" && session.Branch == issue.Branch {
			return session, true
		}
	}
	for _, session := range sessions {
		onPR := slices.Contains(prBranches, session.Branch)
		if session.Branch != "" && onPR {
			return session, true
		}
	}
	for _, session := range sessions {
		if branchNamedAfter(session.Branch, issue.ID) {
			return session, true
		}
	}

	return ctl.WorktreeInfo{}, false
}

// branchNamedAfter reports whether branch starts with the issue's id, the
// way branches are usually named: "sch-1102-core-toil" for SCH-1102,
// "12-oauth-login" for GitHub's #12. A prefix such as "user/" is skipped.
func branchNamedAfter(branch, issueID string) bool {
	if branch == "" {
		return false
	}
	name := strings.ToLower(path.Base(branch))
	id := strings.ToLower(strings.TrimPrefix(issueID, "#"))

	return name == id || strings.HasPrefix(name, id+"-")
}

// issueSessionMark is the session on an issue's row: its agent's name and
// stage ("Graveler · review"), or the worktree's name, dim, when no agent
// runs there.
func issueSessionMark(session ctl.WorktreeInfo) string {
	if len(session.Agents) == 0 {
		return dimStyle.Render(session.Name + " · closed")
	}
	agent := activeAgent(session)
	if agent.Stage == "" {
		return identityStyle.Render(agent.Label)
	}

	return identityStyle.Render(agent.Label) + countStyle.Render(" · ") + stageStyle(agent.Stage).Render(agent.Stage)
}

// nvimMark is what the user read of PR number in nvim, yellow while code is
// left to read and green once all is read; gray for a merged or closed PR,
// which needs no more reading; "" for a PR never opened there.
func nvimMark(issues ctl.FeatureIssues, prs map[int]tracker.PR, number int) string {
	counts, opened := issues.NvimReads[number]
	text := ctl.NvimReadText(counts, opened)
	if text == "" {
		return ""
	}
	if prs[number].State != "OPEN" {
		return countStyle.Render(text)
	}
	if counts.Unread() > 0 {
		return dirtyStyle.Render(text)
	}

	return liveStyle.Render(text)
}

// codeToRead reports whether one of issue's open PRs, opened in nvim, has
// files not read there yet. A merged or closed PR needs no more reading.
func codeToRead(issue tracker.Issue, issues ctl.FeatureIssues) bool {
	open := map[int]bool{}
	for _, pr := range issues.PRs {
		open[pr.Number] = pr.State == "OPEN"
	}
	for _, ref := range issue.PRs {
		if issues.InOtherRepo(ref) || !open[ref.Number] {
			continue
		}
		counts, opened := issues.NvimReads[ref.Number]
		if opened && counts.Unread() > 0 {
			return true
		}
	}

	return false
}

// prLine is one PR under its issue (keyPrefix "pr:SCH-1106"): "#3083  draft ·
// +410/−22 · 2/5 files viewed · read 11 Dec · nothing new", and title after it
// for the other PRs.
// A PR not fetched yet shows its number only; another repo's PR goes through
// otherRepoPRLine instead.
func prLine(keyPrefix string, number int, prs map[int]tracker.PR, read, nvim, title string, w int) issueRow {
	key := keyPrefix + ":" + strconv.Itoa(number)
	label := fmt.Sprintf("    #%d", number)
	pr, fetched := prs[number]
	if !fetched {
		return issueRow{key: key, text: dimStyle.Render(label), pr: number}
	}

	summary := countStyle.Render(pr.Summary() + " · " + read)
	if nvim != "" {
		summary += countStyle.Render(" · ") + nvim
	}
	text := prStateStyle(pr).Render(label) + "  " + summary
	if title != "" {
		room := max(0, w-3-lipgloss.Width(label)-2-lipgloss.Width(summary)-2)
		text += "  " + nameStyle.Render(truncateTo(title, room))
	}

	return issueRow{key: key, text: text, url: pr.URL, branches: []string{pr.Branch}, pr: number}
}

// otherRepoPRLine is a PR in a repo other than the feature's, under issue
// issueID: ym doesn't fetch it, so it shows the number and the repo only.
func otherRepoPRLine(issueID string, ref tracker.PRRef) issueRow {
	label := fmt.Sprintf("    #%d", ref.Number)
	url := fmt.Sprintf("https://github.com/%s/pull/%d", ref.Repo, ref.Number)

	key := fmt.Sprintf("pr:%s:%s#%d", issueID, ref.Repo, ref.Number)

	return issueRow{key: key, text: dimStyle.Render(label + "  in " + ref.Repo), url: url}
}

// kindStyle colours an issue's status: green done, purple in review, blue in
// progress, plain todo, faint canceled.
func kindStyle(kind tracker.Kind) lipgloss.Style {
	switch kind {
	case tracker.KindDone:
		return liveStyle
	case tracker.KindReview:
		return identityStyle
	case tracker.KindProgress:
		return accentStyle
	case tracker.KindCanceled:
		return boldFaint
	}

	return nameStyle
}

// prStateStyle colours a PR's number: purple merged, dim draft or closed,
// green open.
func prStateStyle(pr tracker.PR) lipgloss.Style {
	switch pr.StateWord() {
	case "merged":
		return mergedStyle
	case "open":
		return liveStyle
	}

	return dimStyle
}

// overviewIssuesBox is the feature's issues and PRs, the selected row in
// view.
func (m Model) overviewIssuesBox(key string, w int) overviewBox {
	rows := m.overviewIssueRows(key, w)
	selected := selectedIssueRow(rows, m.overviewIssueSelected)

	focused := m.overviewFocus == overviewIssues
	box := overviewBox{selected: max(0, selected)}
	for i, row := range rows {
		if row.key == "" {
			box.lines = append(box.lines, row.text)
			continue
		}
		box.lines = append(box.lines, overviewSelectable(focused && i == selected, row.text))
	}

	return box
}

// selectedIssueRow is the index of the row whose key is selected, else the
// first selectable row, else -1.
func selectedIssueRow(rows []issueRow, selected string) int {
	first := -1
	for i, row := range rows {
		if row.key == "" {
			continue
		}
		if row.key == selected {
			return i
		}
		if first < 0 {
			first = i
		}
	}

	return first
}

// handleIssuesKey moves over the Issues view's selectable rows, opens the
// selected one in the browser (o), goes to the session on its branch (enter),
// or marks the selected PR read at its head (m).
func (m Model) handleIssuesKey(feature, pressed string) (tea.Model, tea.Cmd) {
	// The width changes only the rows' text, not their keys or links.
	rows := m.overviewIssueRows(feature, 200)
	selected := selectedIssueRow(rows, m.overviewIssueSelected)
	if selected < 0 {
		return m, nil
	}

	switch pressed {
	case "up", "k":
		m.overviewIssueSelected = rows[nextIssueRow(rows, selected, -1)].key
	case "down", "j":
		m.overviewIssueSelected = rows[nextIssueRow(rows, selected, +1)].key
	case "o":
		if rows[selected].url == "" {
			return m, m.flashCmd("nothing to open: the PR wasn't fetched")
		}
		return m, openURLCmd(rows[selected].url)
	case "enter":
		return m.openIssueSession(feature, rows[selected])
	case "m":
		return m.markIssueRowRead(feature, rows[selected])
	}

	return m, nil
}

// nextIssueRow is the next selectable row from index in direction step, or
// index itself at the end.
func nextIssueRow(rows []issueRow, index, step int) int {
	for i := index + step; i >= 0 && i < len(rows); i += step {
		if rows[i].key != "" {
			return i
		}
	}

	return index
}

// openIssueSession goes to the feature's session on the row's first branch
// that has one. An issue row lists the session it names first, so enter opens
// that one.
func (m Model) openIssueSession(key string, row issueRow) (tea.Model, tea.Cmd) {
	overview, err := m.featureOverview(key)
	if err != nil {
		return m, m.flashCmd(err.Error())
	}
	session, found := sessionOnBranches(overview.Sessions, row.branches)
	if !found {
		return m, m.flashCmd("no session of this feature works on that branch")
	}

	return m.openOverviewRow(overviewRow{key: m.ctlKey(session.Key)})
}

// sessionOnBranches is the session on the first of branches that has one.
func sessionOnBranches(sessions []ctl.WorktreeInfo, branches []string) (ctl.WorktreeInfo, bool) {
	for _, branch := range branches {
		index := slices.IndexFunc(sessions, func(session ctl.WorktreeInfo) bool {
			return branch != "" && session.Branch == branch
		})
		if index >= 0 {
			return sessions[index], true
		}
	}

	return ctl.WorktreeInfo{}, false
}
