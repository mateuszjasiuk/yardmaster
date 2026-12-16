package tui

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/repo"
)

// ctlList answers `ym ctl list`, all worktrees or only one feature's.
func (m Model) ctlList(p *ctl.Pending) {
	worktrees := m.ctlWorktrees()
	if p.Req.Feature == "" {
		p.Reply(ctl.Response{OK: true, Worktrees: worktrees})
		return
	}

	if _, ok := m.state.Features[p.Req.Feature]; !ok {
		p.Fail(fmt.Errorf("no feature %s (run `ym ctl feature list`)", p.Req.Feature))
		return
	}
	var out []ctl.WorktreeInfo
	for _, w := range worktrees {
		if w.Feature == p.Req.Feature {
			out = append(out, w)
		}
	}
	p.Reply(ctl.Response{OK: true, Worktrees: out})
}

func (m Model) ctlFeatureNew(p *ctl.Pending) (tea.Model, tea.Cmd) {
	req := p.Req
	repoName, name, err := m.ctlFeatureKey(req.Feature)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	if err := repo.ValidateWorktreeName(name); err != nil {
		p.Fail(fmt.Errorf("invalid feature name: %w", err))
		return m, nil
	}
	manager, err := m.ctlLookup(m.ctlKey(req.Manager))
	if err != nil {
		p.Fail(fmt.Errorf("manager: %w", err))
		return m, nil
	}
	if manager.repo.Name != repoName {
		p.Fail(fmt.Errorf("manager %s is not in repo %s; a feature lives in one repo", req.Manager, repoName))
		return m, nil
	}

	if err := m.state.NewFeature(req.Feature, wsKey(manager.repo.Name, manager.view.WT.Name), req.Notes); err != nil {
		p.Fail(err)
		return m, nil
	}
	if req.Change != nil {
		if err := m.state.SetFeature(req.Feature, *req.Change); err != nil {
			_ = m.state.DropFeature(req.Feature)
			p.Fail(err)
			return m, nil
		}
	}
	p.Reply(ctl.Response{OK: true, Message: fmt.Sprintf("created feature %s, managed by %s", req.Feature, m.ctlShownKey(manager))})
	return m, m.writeStateCmd()
}

func (m Model) ctlFeatureAdd(p *ctl.Pending) (tea.Model, tea.Cmd) {
	req := p.Req
	repoName, _, err := m.ctlFeatureKey(req.Feature)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	it, err := m.ctlLookup(req.Worktree)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	if it.repo.Name != repoName {
		p.Fail(fmt.Errorf("%s is not in repo %s; a feature lives in one repo", m.ctlShownKey(it), repoName))
		return m, nil
	}

	if err := m.state.AddToFeature(req.Feature, req.Worktree); err != nil {
		p.Fail(err)
		return m, nil
	}
	p.Reply(ctl.Response{OK: true, Message: fmt.Sprintf("added %s to feature %s", m.ctlShownKey(it), req.Feature)})
	return m, m.writeStateCmd()
}

func (m Model) ctlFeatureDrop(p *ctl.Pending) (tea.Model, tea.Cmd) {
	if err := m.state.DropFeature(p.Req.Feature); err != nil {
		p.Fail(err)
		return m, nil
	}
	// A fetch still running is dropped when it answers, so its loading entry
	// goes now; a feature made again under this name starts clean.
	delete(m.featureBoards, p.Req.Feature)
	p.Reply(ctl.Response{OK: true, Message: "dropped feature " + p.Req.Feature + "; its worktrees are unchanged"})
	return m, m.writeStateCmd()
}

// ctlFeatureSet changes a feature's notes folder, tracker or timeline. A new
// tracker forgets what was fetched for the old one.
func (m Model) ctlFeatureSet(p *ctl.Pending) (tea.Model, tea.Cmd) {
	if p.Req.Change == nil {
		p.Fail(fmt.Errorf("feature set needs something to change (--notes, --linear-project, --github-issue, --timeline)"))
		return m, nil
	}
	before := trackerName(m.state.Features[p.Req.Feature])
	if err := m.state.SetFeature(p.Req.Feature, *p.Req.Change); err != nil {
		p.Fail(err)
		return m, nil
	}
	after := trackerName(m.state.Features[p.Req.Feature])
	if after != before {
		delete(m.featureBoards, p.Req.Feature)
	}

	p.Reply(ctl.Response{OK: true, Message: "updated feature " + p.Req.Feature})
	return m, m.writeStateCmd()
}

// ctlFeatureRename gives a feature a new name in the same repo. The overview
// keeps showing it when it was picked from the list.
func (m Model) ctlFeatureRename(p *ctl.Pending) (tea.Model, tea.Cmd) {
	req := p.Req
	repoName, _, err := m.ctlFeatureKey(req.Feature)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	if err := repo.ValidateWorktreeName(req.NewName); err != nil {
		p.Fail(fmt.Errorf("invalid feature name: %w", err))
		return m, nil
	}
	newKey := repoName + "/" + req.NewName

	if err := m.state.RenameFeature(req.Feature, newKey); err != nil {
		p.Fail(err)
		return m, nil
	}
	if m.overviewPick == req.Feature {
		m.overviewPick = newKey
	}
	delete(m.featureBoards, req.Feature)

	p.Reply(ctl.Response{OK: true, Message: fmt.Sprintf("renamed feature %s to %s", req.Feature, newKey)})
	return m, m.writeStateCmd()
}

// ctlFeatures lists every feature. Members whose worktree was removed are left
// out, and a removed manager shows as none.
func (m Model) ctlFeatures() []ctl.FeatureInfo {
	keys := make([]string, 0, len(m.state.Features))
	for key := range m.state.Features {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	out := make([]ctl.FeatureInfo, 0, len(keys))
	for _, key := range keys {
		out = append(out, m.ctlFeature(key))
	}

	return out
}

// ctlFeature describes the feature key, which must exist. A member whose
// worktree was removed is left out, and a removed manager shows as none.
func (m Model) ctlFeature(key string) ctl.FeatureInfo {
	f := m.state.Features[key]
	repoName, name, _ := strings.Cut(key, "/")
	info := ctl.FeatureInfo{
		Key: key, Repo: repoName, Name: name, Notes: f.Notes,
		LinearProject: f.LinearProject, GitHubIssue: f.GitHubIssue, Timeline: f.Timeline,
	}

	var items []activeItem
	if it, err := m.ctlLookup(f.Manager); err == nil {
		info.Manager = m.ctlShownKey(it)
		items = append(items, it)
	}
	for _, w := range f.Worktrees {
		if it, err := m.ctlLookup(w); err == nil {
			info.Worktrees = append(info.Worktrees, m.ctlShownKey(it))
			items = append(items, it)
		}
	}
	for _, it := range items {
		pos, ok := m.ghStackPosition(it.repo.Name, it.view.WT.Branch)
		if ok && !slices.Contains(info.Stacks, pos.Name()) {
			info.Stacks = append(info.Stacks, pos.Name())
		}
	}

	return info
}

// ctlSpawnFeature checks spawn's --feature before the worktree is made, and
// returns the feature's "repo/name". The name alone means repoName's feature.
func (m Model) ctlSpawnFeature(repoName, feature string) (string, error) {
	if feature == "" {
		return "", nil
	}
	if !strings.Contains(feature, "/") {
		feature = repoName + "/" + feature
	}

	if r, _, _ := strings.Cut(feature, "/"); r != repoName {
		return "", fmt.Errorf("feature %s is not in repo %s; a feature lives in one repo", feature, repoName)
	}
	if _, ok := m.state.Features[feature]; !ok {
		return "", fmt.Errorf("no feature %s (run `ym ctl feature list`)", feature)
	}
	return feature, nil
}

// ctlFeatureKey splits a feature's "repo/name" and checks that the repo exists.
func (m Model) ctlFeatureKey(key string) (repoName, name string, err error) {
	repoName, name, ok := strings.Cut(key, "/")
	if !ok || repoName == "" || name == "" {
		return "", "", fmt.Errorf("feature %q should be written as repo/name", key)
	}
	if !slices.ContainsFunc(m.groups, func(g Group) bool { return g.Repo.Name == repoName }) {
		return "", "", fmt.Errorf("no repo %q (run `ym ctl list`)", repoName)
	}
	return repoName, name, nil
}

// featureShowWait is how long `feature show` waits for a first fetch.
const featureShowWait = 15 * time.Second

// ctlFeatureShow answers `ym ctl feature show`: the feature's sessions now,
// its open questions read from the notes off the UI loop, and its issues and
// PRs from the last fetch. When nothing was fetched yet, it fetches first and
// waits up to featureShowWait; a slower fetch is reported as still fetching.
func (m Model) ctlFeatureShow(p *ctl.Pending) (tea.Model, tea.Cmd) {
	key := p.Req.Feature
	overview, err := m.featureOverview(key)
	if err != nil {
		p.Fail(err)
		return m, nil
	}

	entry := m.featureBoards[key]
	if !entry.prsTried.IsZero() || entry.loading {
		overview.Issues = m.featureIssues(key)
		return m, func() tea.Msg {
			readFeatureQuestions(&overview)
			p.Reply(ctl.Response{OK: true, Overview: &overview})
			return nil
		}
	}

	fetch, fetchErr := m.startFeatureFetch(key, true)
	name, reads := trackerName(m.state.Features[key]), m.featureReads(key)
	overview.Issues = m.featureIssues(key)
	return m, func() tea.Msg {
		readFeatureQuestions(&overview)
		if fetchErr != nil {
			p.Reply(ctl.Response{OK: true, Overview: &overview})
			return nil
		}

		done := make(chan featureFetchedMsg, 1)
		go func() { done <- runFeatureFetch(context.Background(), fetch) }()
		select {
		case msg := <-done:
			overview.Issues = issuesReport(name, entry.with(msg, time.Now()), reads)
			p.Reply(ctl.Response{OK: true, Overview: &overview})
			return msg
		case <-time.After(featureShowWait):
			overview.Issues.Loading = true
			p.Reply(ctl.Response{OK: true, Overview: &overview})
			return <-done
		}
	}
}

// featureOverview returns the feature's sessions without its questions: the
// worktrees waiting for the user first, then the manager, then the members in
// the order they joined. Removed worktrees are left out.
func (m Model) featureOverview(key string) (ctl.FeatureOverview, error) {
	f, ok := m.state.Features[key]
	if !ok {
		return ctl.FeatureOverview{}, fmt.Errorf("no feature %s (run `ym ctl feature list`)", key)
	}
	info := m.ctlFeature(key)

	var sessions []ctl.WorktreeInfo
	readsProblem := ""
	for _, worktree := range append([]string{f.Manager}, f.Worktrees...) {
		it, err := m.ctlLookup(worktree)
		if err != nil {
			continue
		}
		session := m.ctlInfo(it)
		session.Key = m.ctlShownKey(it)
		if counts, counted := m.sessionReads[session.Path]; counted {
			session.ToRead = &counts
		}
		if problem := m.sessionReadsProblems[session.Path]; problem != "" && readsProblem == "" {
			readsProblem = problem
		}
		sessions = append(sessions, session)
	}
	sortWaitingFirst(sessions)

	return ctl.FeatureOverview{FeatureInfo: info, Sessions: sessions, ReadsProblem: readsProblem}, nil
}

// readFeatureQuestions fills the overview's open questions from its notes, or
// says why there are none to read. It reads a file, so it runs off the UI loop.
func readFeatureQuestions(overview *ctl.FeatureOverview) {
	reading := readNotes(overview.Notes, notesReading{})
	overview.Questions, overview.NotesProblem = reading.questions, reading.problem
}

// sortWaitingFirst moves the sessions waiting for the user to the front and
// keeps the order within each group: [manager, a, b waiting] gives
// [b, manager, a].
func sortWaitingFirst(sessions []ctl.WorktreeInfo) {
	slices.SortStableFunc(sessions, func(first, second ctl.WorktreeInfo) int {
		return compareWaiting(first.WaitsForUser(), second.WaitsForUser())
	})
}

// compareWaiting sorts a session waiting for the user before one that isn't.
func compareWaiting(firstWaits, secondWaits bool) int {
	switch {
	case firstWaits == secondWaits:
		return 0
	case firstWaits:
		return -1
	}

	return 1
}
