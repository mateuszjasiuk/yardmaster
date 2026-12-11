package tui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/mateuszjasiuk/yardmaster/internal/agent"
	"github.com/mateuszjasiuk/yardmaster/internal/contextuse"
	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/repo"
	"github.com/mateuszjasiuk/yardmaster/internal/session"
)

// The control socket lets `ym ctl` (and through it any agent ym started) act
// on the running ym. Every request arrives on the UI goroutine as a
// ctlRequestMsg, so handlers read and change the model like a keypress would;
// slow work (git, transcript reads) runs in a command and replies from there.

// ctlRequestMsg carries one request taken from the socket server.
type ctlRequestMsg struct{ p *ctl.Pending }

// ctlSpawnedMsg reports that spawn's `git worktree add` finished.
type ctlSpawnedMsg struct {
	p        *ctl.Pending
	repo     repo.Repo
	name     string
	wt       repo.Worktree
	warn     string // worktree files that could not be copied or linked
	err      error
	provider agent.Provider
	model    string
	prompt   string
	feature  string // "repo/name" of the feature the new worktree joins, or ""
}

// ctlEnterMsg presses Enter in s a moment after a queued message was pasted,
// giving the agent's input time to take the paste as one block.
type ctlEnterMsg struct{ s *session.Session }

// queueRetry is how long the queue waits for a sign that a delivery was taken
// before it tries the next one. The status poll normally sees the agent go busy,
// or on a new session id after /clear, well within it. The limit matters when a
// paste was lost, or for a command that shows neither.
const queueRetry = 20 * time.Second

// enterDelay separates the paste from the Enter that submits it.
const enterDelay = 250 * time.Millisecond

// commandName matches a slash command's name. A second slash makes the word a
// file path instead.
var commandName = regexp.MustCompile(`^/[A-Za-z][A-Za-z0-9_:.-]*$`)

// WithCtl attaches the control socket server. Init starts reading from it.
func (m Model) WithCtl(srv *ctl.Server) Model {
	m.ctlSrv = srv
	return m
}

// watchCtl waits for the next request. It re-arms itself from handleCtl.
func (m Model) watchCtl() tea.Cmd {
	if m.ctlSrv == nil {
		return nil
	}
	ch := m.ctlSrv.Requests()
	return func() tea.Msg {
		p, ok := <-ch
		if !ok {
			return nil
		}
		return ctlRequestMsg{p: p}
	}
}

func (m Model) handleCtl(p *ctl.Pending) (tea.Model, tea.Cmd) {
	rearm := m.watchCtl()
	var (
		mm  tea.Model = m
		cmd tea.Cmd
	)
	p.Req.Worktree = m.ctlKey(p.Req.Worktree)
	switch p.Req.Op {
	case ctl.OpList:
		m.ctlList(p)
	case ctl.OpSummary:
		mm, cmd = m.ctlSummary(p)
	case ctl.OpSpawn:
		mm, cmd = m.ctlSpawn(p)
	case ctl.OpSend:
		mm, cmd = m.ctlSend(p)
	case ctl.OpInterrupt:
		mm, cmd = m.ctlInterrupt(p)
	case ctl.OpStop:
		mm, cmd = m.ctlStop(p)
	case ctl.OpOpen:
		mm, cmd = m.ctlOpen(p)
	case ctl.OpReopen:
		mm, cmd = m.ctlReopen(p)
	case ctl.OpRemove:
		mm, cmd = m.ctlRemove(p)
	case ctl.OpStage:
		mm, cmd = m.ctlStage(p)
	case ctl.OpDescribe:
		mm, cmd = m.ctlDescribe(p)
	case ctl.OpSessionStarted:
		mm, cmd = m.ctlSessionStarted(p)
	case ctl.OpFeatureNew:
		mm, cmd = m.ctlFeatureNew(p)
	case ctl.OpFeatureAdd:
		mm, cmd = m.ctlFeatureAdd(p)
	case ctl.OpFeatureList:
		p.Reply(ctl.Response{OK: true, Features: m.ctlFeatures()})
	case ctl.OpFeatureDrop:
		mm, cmd = m.ctlFeatureDrop(p)
	case ctl.OpFeatureShow:
		mm, cmd = m.ctlFeatureShow(p)
	default:
		p.Fail(fmt.Errorf("unknown operation %q", p.Req.Op))
	}
	return mm, tea.Batch(rearm, cmd)
}

// ctlWorktrees lists every worktree the deck lists, open or not.
func (m Model) ctlWorktrees() []ctl.WorktreeInfo {
	out := make([]ctl.WorktreeInfo, 0, len(m.active))
	for _, it := range m.active {
		info := m.ctlInfo(it)
		info.Key = m.ctlShownKey(it)
		out = append(out, info)
	}
	return out
}

// ctlShownKey is the key ctl prints for a worktree: "<repo>/main" for the main
// checkout, unless a real worktree is named main.
func (m Model) ctlShownKey(it activeItem) string {
	if _, ok := m.mainNamed(it.repo.Name, mainAlias); ok && it.view.WT.IsMain {
		return wsKey(it.repo.Name, mainAlias)
	}
	return wsKey(it.repo.Name, it.view.WT.Name)
}

// ctlKey turns "<repo>/main" into the main checkout's workspace key.
func (m Model) ctlKey(key string) string {
	repoName, name, _ := strings.Cut(key, "/")
	if it, ok := m.mainNamed(repoName, name); ok {
		return wsKey(it.repo.Name, it.view.WT.Name)
	}
	return key
}

// ctlInfo describes one worktree: the deck's git columns plus the agents ym
// hosts for it and their live status.
func (m Model) ctlInfo(it activeItem) ctl.WorktreeInfo {
	key := wsKey(it.repo.Name, it.view.WT.Name)
	info := ctl.WorktreeInfo{
		Key: key, Repo: it.repo.Name, Name: it.view.WT.Name, Path: it.view.WT.Path,
		Branch: it.view.WT.Branch, Dirty: it.view.Dirty,
		Added: it.view.Add, Deleted: it.view.Del, Subject: it.view.Subject,
	}
	if it.view.HasBase {
		info.Base, info.Ahead, info.Behind = it.view.BaseBranch, it.view.Ahead, it.view.Behind
	}
	if pos, ok := m.ghStackPosition(it.repo.Name, it.view.WT.Branch); ok {
		info.Stack, info.StackIndex, info.StackTotal = pos.Stack, pos.Index, pos.Total
	}
	info.PR, info.PRState, info.PRUnknown = m.ctlPR(it.repo.Name, it.view.WT.Branch)
	info.Open, info.Agents = m.ctlAgents(key)
	if m.state != nil {
		info.Queued = len(m.state.Queue(key))
		wait := m.queueWait(key)
		info.Wait, info.Held = string(wait), wait == waitDraft
		if feature, ok := m.state.FeatureOf(key); ok {
			info.Feature, info.Manager = feature, m.state.Features[feature].Manager == key
		}
	}
	return info
}

// ctlAgents lists the hosted agents of key with their polled status.
func (m Model) ctlAgents(key string) (open bool, agents []ctl.AgentInfo) {
	ws, ok := m.mgr.Workspace(key)
	if !ok {
		return false, nil
	}
	for i, s := range ws.Agents {
		pid := s.Pid()
		st := m.agentStatus[pid]
		provider := normalizedProvider(s.Provider)
		reading, hint := m.contextHint(provider, s.SessionID, st.Status == "busy" || s.Starting())
		info := ctl.AgentInfo{
			Provider: providerName(provider), Label: s.Title,
			SessionID: s.SessionID, Pid: pid, Status: st.Status, WaitingFor: st.WaitingFor,
			Unread: m.agentAttn(pid) == attnDone,
			Active: i == ws.ActiveAgent, Stage: s.Stage, Description: s.Description,
			ContextHint: hint.String(),
		}
		if hint != contextuse.HintNone {
			info.ContextTokens = reading.Tokens
		}
		agents = append(agents, info)
	}
	return true, agents
}

// ctlLookup resolves a "repo/name" key to its deck item.
func (m Model) ctlLookup(key string) (activeItem, error) {
	if it, ok := m.activeByKey(key); ok {
		return it, nil
	}
	repoName, _, _ := strings.Cut(key, "/")
	if it, ok := m.mainItem(repoName); ok && wsKey(it.repo.Name, it.view.WT.Name) == key {
		return it, nil
	}
	if !m.groupsLoaded {
		return activeItem{}, fmt.Errorf("ym is still scanning repos; try again")
	}
	return activeItem{}, fmt.Errorf("no worktree %q (run `ym ctl list`)", key)
}

func (m Model) ctlSummary(p *ctl.Pending) (tea.Model, tea.Cmd) {
	it, err := m.ctlLookup(p.Req.Worktree)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	info := m.ctlInfo(it)
	var queue []string
	if m.state != nil {
		queue = append([]string(nil), m.state.Queue(info.Key)...)
	}
	// The active agent's transcript carries the "last message"; a worktree
	// with no open sessions falls back to the pool saved for its next open.
	cwd, sid := it.view.WT.Path, ""
	if ws, ok := m.mgr.Workspace(info.Key); ok {
		if s := ws.ActiveAgentSession(); s != nil {
			sid = s.SessionID
		}
	} else if saved, active := m.savedAgents(info.Key); active < len(saved) {
		sid = saved[active].SessionID
	}
	lines := p.Req.Lines
	if lines <= 0 {
		lines = 20
	}
	wt, base, opts, ctrl := it.view.WT, info.Base, m.diffOptions(), m.ctrl
	return m, func() tea.Msg {
		s := ctl.Summary{WorktreeInfo: info, Queue: queue}
		if base != "" {
			if out, err := repo.Git(wt.Path, "log", "--oneline", "--no-decorate",
				"-n", fmt.Sprint(lines), base+"..HEAD"); err == nil {
				s.Commits = gitLines(out)
			}
			if files, err := repo.NumstatAgainstBase(wt, base, opts); err == nil {
				s.Files = ctlFileStats(files)
			}
		}
		if files, err := repo.NumstatUncommitted(wt, opts); err == nil {
			s.Uncommitted = ctlFileStats(files)
		}
		if sid != "" {
			if msg, err := ctrl.LastAssistantMessage(cwd, sid); err == nil {
				s.LastMessage = msg
			}
		}
		p.Reply(ctl.Response{OK: true, Summary: &s})
		return nil
	}
}

func ctlFileStats(files []repo.FileStat) []ctl.FileStat {
	out := make([]ctl.FileStat, 0, len(files))
	for _, f := range files {
		out = append(out, ctl.FileStat{Path: f.Path, Added: f.Add, Deleted: f.Del})
	}
	return out
}

func gitLines(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// ctlProvider picks the provider a request asked for, or the default.
func (m Model) ctlProvider(name string) (agent.Provider, error) {
	if name == "" {
		return m.defaultAgentProvider, nil
	}
	provider := agent.Provider(name)
	if !providerIn(provider, m.agentProviders) {
		return "", fmt.Errorf("agent provider %q is not enabled", name)
	}
	return provider, nil
}

// validateModelName refuses only values that can't be a model name. Whether
// the model exists is the CLI's call: new names must work without a ym change.
func validateModelName(model string) error {
	if strings.HasPrefix(model, "-") || strings.ContainsFunc(model, unicode.IsSpace) {
		return fmt.Errorf("invalid model name %q", model)
	}

	return nil
}

func (m Model) ctlSpawn(p *ctl.Pending) (tea.Model, tea.Cmd) {
	req := p.Req
	var r *repo.Repo
	for i := range m.groups {
		if m.groups[i].Repo.Name == req.Repo {
			r = &m.groups[i].Repo
			for _, wv := range m.groups[i].Worktrees {
				if wv.WT.Name == req.Name {
					p.Fail(fmt.Errorf("worktree %s/%s already exists; use send", req.Repo, req.Name))
					return m, nil
				}
			}
		}
	}
	if r == nil {
		p.Fail(fmt.Errorf("no repo %q (run `ym ctl list`)", req.Repo))
		return m, nil
	}
	if _, ok := m.mainNamed(req.Repo, req.Name); ok {
		p.Fail(fmt.Errorf("%s/%s is the main checkout; use open or send", req.Repo, req.Name))
		return m, nil
	}
	if err := repo.ValidateWorktreeName(req.Name); err != nil {
		p.Fail(fmt.Errorf("invalid name: %w", err))
		return m, nil
	}
	provider, err := m.ctlProvider(req.Provider)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	if err := validateModelName(req.Model); err != nil {
		p.Fail(err)
		return m, nil
	}
	feature, err := m.ctlSpawnFeature(req.Repo, req.Feature)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	m.beginCreating(r.Name, req.Name, m.ctrl.BranchFor(req.Name))
	rr, name, base, model, prompt := *r, req.Name, req.Base, req.Model, req.Text
	create := func() tea.Msg {
		wt, warn, err := m.ctrl.Create(rr, name, base)
		return ctlSpawnedMsg{p: p, repo: rr, name: name, wt: wt, warn: warn, err: err, provider: provider, model: model, prompt: prompt, feature: feature}
	}
	return m, tea.Batch(create, m.flashCmd("creating "+name+"…"))
}

func (m Model) handleCtlSpawned(msg ctlSpawnedMsg) (tea.Model, tea.Cmd) {
	m.endCreating(msg.repo.Name, msg.name)
	if msg.err != nil {
		msg.p.Fail(fmt.Errorf("create worktree: %w", msg.err))
		return m, m.loadCmd()
	}
	key := wsKey(msg.wt.Repo, msg.wt.Name)
	var joinErr error
	if msg.feature != "" {
		joinErr = m.state.AddToFeature(msg.feature, key)
	}
	if m.state != nil {
		// A removed worktree leaves its agents saved. Restoring them for a new one
		// of the same name would ignore the provider and model asked for.
		m.state.SetAgents(key, nil, 0)
	}
	mm, cmd, err := m.openBackground(key, msg.wt.Path, msg.provider, msg.model, msg.prompt)
	if err != nil {
		msg.p.Fail(fmt.Errorf("worktree created at %s but its sessions failed to start: %w", msg.wt.Path, err))
		return mm, tea.Batch(cmd, mm.loadCmd())
	}
	reply := fmt.Sprintf("created %s at %s and started a %s agent named %s", key, msg.wt.Path, providerName(msg.provider), mm.promptedAgentName(key))
	if msg.model != "" {
		reply += " on model " + msg.model
	}
	if msg.warn != "" {
		reply += "; some worktree files were not copied: " + msg.warn
	}
	switch {
	case joinErr != nil:
		reply += "; not added to the feature: " + joinErr.Error()
	case msg.feature != "":
		reply += "; it is part of feature " + msg.feature
	}
	msg.p.Reply(ctl.Response{OK: true, Message: reply})
	return mm, tea.Batch(cmd, mm.writeStateCmd(), mm.loadCmd(), mm.flashCmd("ym ctl opened "+key))
}

// openBackground starts sessions for key without switching the user's view,
// the way activate would. An open workspace gets one more agent on prompt; a
// closed one is opened with its saved pool, the prompt going to the agent
// that was focused (or to a fresh one when nothing is saved).
func (m Model) openBackground(key, dir string, provider agent.Provider, model, prompt string) (Model, tea.Cmd, error) {
	if m.mgr.Has(key) {
		spec, err := m.ctrl.NewProviderAgentSpec(provider, m.newAgentName(), model, prompt)
		if err != nil {
			return m, nil, err
		}
		if spec, err = m.prepareAgentSpec(dir, spec); err != nil {
			return m, nil, err
		}
		sz := m.sizesFor(key).Agent
		spawned, err := m.mgr.SpawnAgent(key, dir, spec, sz.W, sz.H)
		if err != nil {
			return m, nil, err
		}
		m.resizeSessions() // nvim makes room when this is the current worktree's first agent
		return m, tea.Batch(m.saveAgents(key), m.watchAgentEvents(spawned)), nil
	}
	specs, err := m.workspaceSpecsWithPrompt(key, provider, model, prompt)
	if err != nil {
		return m, nil, err
	}
	return m.activateBackground(key, dir, specs, true)
}

// activateBackground opens workspace key from specs without making it
// current, recording it as a first activation would. recordOpened=false keeps
// its last-opened time, for the startup restore: the user did not open it.
func (m Model) activateBackground(key, dir string, specs []session.Spec, recordOpened bool) (Model, tea.Cmd, error) {
	specs, err := m.prepareWorkspaceSpecs(dir, specs)
	if err != nil {
		return m, nil, err
	}
	ws, err := m.mgr.Activate(key, dir, specs, m.sizesFor(key))
	if err != nil {
		return m, nil, err
	}
	if saved := m.savedActiveAgent(key); saved < len(ws.Agents) {
		ws.ActiveAgent = saved
	}
	var save tea.Cmd
	if m.state != nil {
		if recordOpened {
			m.state.Touch(key)
		}
		m.persistAgents(key)
		save = m.writeStateCmd()
	}
	return m, tea.Batch(save, m.watchWorkspaceAgents(ws)), nil
}

// workspaceSpecsWithPrompt is workspaceSpecs for a background open that
// carries a first prompt: the saved pool is restored with the prompt handed
// to its focused agent, or one fresh agent of provider is started on it.
func (m Model) workspaceSpecsWithPrompt(key string, provider agent.Provider, model, prompt string) ([]session.Spec, error) {
	specs := []session.Spec{m.ctrl.EditorSpec()}
	saved, active := m.savedAgents(key)
	if len(saved) == 0 {
		spec, err := m.ctrl.NewProviderAgentSpec(provider, m.newAgentName(), model, prompt)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	} else {
		for i, a := range saved {
			first := ""
			if i == active {
				first = prompt
			}
			spec, err := m.restoreAgentSpec(a, first)
			if err != nil {
				return nil, err
			}
			specs = append(specs, spec)
		}
	}
	return append(specs, m.ctrl.TermSpec()), nil
}

// ctlTarget resolves a key that may also name the home workspace to its
// directory.
func (m Model) ctlTarget(key string) (dir string, err error) {
	if key == m.homeWSKey && key != "" {
		return m.homeWSPath, nil
	}
	it, err := m.ctlLookup(key)
	if err != nil {
		return "", err
	}
	return it.view.WT.Path, nil
}

func (m Model) ctlSend(p *ctl.Pending) (tea.Model, tea.Cmd) {
	key, text := p.Req.Worktree, strings.TrimSpace(p.Req.Text)
	if text == "" {
		p.Fail(fmt.Errorf("nothing to send"))
		return m, nil
	}
	dir, err := m.ctlTarget(key)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	if !m.mgr.Has(key) {
		if key == m.homeWSKey {
			p.Fail(fmt.Errorf("%s is not open", key))
			return m, nil
		}
		provider, err := m.ctlProvider(p.Req.Provider)
		if err != nil {
			p.Fail(err)
			return m, nil
		}
		mm, cmd, err := m.openBackground(key, dir, provider, "", text)
		if err != nil {
			p.Fail(fmt.Errorf("open %s: %w", key, err))
			return mm, cmd
		}
		p.Reply(ctl.Response{OK: true, Message: "opened " + key + " and started its agent " + mm.promptedAgentName(key) + " on the message"})
		return mm, tea.Batch(cmd, mm.loadCmd(), mm.flashCmd("ym ctl opened "+key))
	}
	mm, cmd, now := m.enqueue(key, text)
	if now {
		p.Reply(ctl.Response{OK: true, Message: "sent to " + key})
		return mm, cmd
	}

	n := 0
	if mm.state != nil {
		n = len(mm.state.Queue(key))
	}
	wait := mm.queueWait(key)
	p.Reply(ctl.Response{OK: true, Message: fmt.Sprintf("queued for %s (%d waiting; %s)", key, n, queueWaitNote(wait))})
	if wait == waitDraft {
		return mm, tea.Batch(cmd, mm.flashCmd(fmt.Sprintf("%d queued for %s, waiting for your draft", n, key)))
	}

	return mm, cmd
}

// queueWaitNote says in the `ym ctl send` reply what a queue waits for.
func queueWaitNote(wait queueWaitReason) string {
	switch wait {
	case waitDraft:
		return "held: the user is typing in its agent, delivered after they send or clear it"
	case waitBusy:
		return "the agent is busy, delivered when its turn ends"
	case waitPrompt:
		return "the agent waits on a prompt, delivered once it is answered and the agent is idle"
	case waitSending:
		return fmt.Sprintf("the agent hasn't started on the last message yet; delivered once it starts, or within %s", queueRetry)
	case waitNoStatus:
		return "ym has no status for the agent yet, delivered when it reports idle"
	case waitNoAgent:
		return "the worktree's agent is not running, delivered once it runs and is idle"
	}

	return "delivered when the agent is idle"
}

// enqueue files text for key's active agent, delivering it at once when the
// agent is idle and nothing is in flight. now reports which happened.
func (m Model) enqueue(key, text string) (Model, tea.Cmd, bool) {
	if m.state == nil {
		return m, nil, false
	}
	m.state.Enqueue(key, text)
	cmd := m.deliverQueued()
	delivered := len(m.state.Queue(key)) == 0
	return m, tea.Batch(m.writeStateCmd(), cmd), delivered
}

// queueWaitReason is why a queue has not been delivered yet. Its value is the
// word `ym ctl list` prints.
type queueWaitReason string

const (
	waitNone     queueWaitReason = ""
	waitDraft    queueWaitReason = "held"
	waitBusy     queueWaitReason = "busy"
	waitPrompt   queueWaitReason = "prompt"
	waitSending  queueWaitReason = "sending"
	waitNoStatus queueWaitReason = "no-status"
	waitNoAgent  queueWaitReason = "no-agent"
)

// queueWait names why key's queue has not been delivered yet, or waitNone
// when nothing holds it and deliverQueued may deliver it.
func (m Model) queueWait(key string) queueWaitReason {
	if m.state == nil || len(m.state.Queue(key)) == 0 {
		return waitNone
	}
	ws, ok := m.mgr.Workspace(key)
	if !ok {
		return waitNone
	}
	s := ws.ActiveAgentSession()
	if s == nil || !s.Alive() {
		return waitNoAgent
	}

	if m.hasDraft(s) {
		return waitDraft
	}
	st, tracked := m.agentStatus[s.Pid()]
	switch {
	case !tracked:
		return waitNoStatus
	case st.Status == "waiting":
		return waitPrompt
	case st.Status != "idle":
		return waitBusy
	}
	if sentAt, sent := m.queueSent[key]; sent {
		inFlight := time.Since(sentAt) < queueRetry
		if inFlight {
			return waitSending
		}
	}

	return waitNone
}

// deliverQueued hands each workspace's next queued message to its active agent
// when that agent is idle. Called after every status change; the queue is
// otherwise left alone, so a message never lands mid-turn, on a permission
// prompt or in text the user is typing. m is a pointer receiver because
// delivery pops the queue.
func (m *Model) deliverQueued() tea.Cmd {
	if m.state == nil {
		return nil
	}
	m.settleDrafts()

	var cmds []tea.Cmd
	for key := range m.state.Queues {
		ws, ok := m.mgr.Workspace(key)
		if !ok {
			continue
		}
		s := ws.ActiveAgentSession()
		if s == nil {
			continue
		}
		if m.agentBusy(s) {
			// The last delivery took: ready for the next. A new session
			// id shows the same (syncClaudeSessions).
			delete(m.queueSent, key)
		}
		wait := m.queueWait(key)
		if wait != waitNone {
			continue
		}
		waiting := m.state.Queue(key)
		if len(waiting) == 0 {
			continue
		}
		delivery := m.state.Take(key, deliverySize(waiting))
		if m.queueSent == nil {
			m.queueSent = map[string]time.Time{}
		}
		m.queueSent[key] = time.Now()
		// Notes next to each other go as one message, so a burst of them costs
		// the agent one turn instead of one per note.
		fillInput(s, strings.Join(delivery, "\n\n"))
		cmds = append(cmds, tea.Tick(enterDelay, func(time.Time) tea.Msg { return ctlEnterMsg{s: s} }))
		cmds = append(cmds, m.flashCmd("delivered queued message to "+key))
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(append(cmds, m.writeStateCmd())...)
}

// deliverySize is how many of the waiting messages go in the next delivery: a
// command alone, as the agent reads whatever follows it as its arguments, else
// every message up to the next command.
func deliverySize(waiting []string) int {
	n := slices.IndexFunc(waiting, func(message string) bool {
		_, _, isCommand := splitCommand(message)
		return isCommand
	})
	switch n {
	case -1:
		return len(waiting)
	case 0:
		return 1
	}

	return n
}

// splitCommand splits a message that starts with a slash command into the
// command's name and the text after it.
func splitCommand(message string) (name, rest string, ok bool) {
	name = message
	if end := strings.IndexFunc(message, unicode.IsSpace); end >= 0 {
		name, rest = message[:end], strings.TrimLeftFunc(message[end:], unicode.IsSpace)
	}
	if !commandName.MatchString(name) {
		return "", "", false
	}

	return name, rest, true
}

// fillInput puts message into agent s's input box, ready for Enter.
func fillInput(s *session.Session, message string) {
	name, rest, isCommand := splitCommand(message)
	// Claude does not run a command inside a paste of more than a few lines, so
	// its name is typed. Codex has not been checked and gets one paste.
	if isCommand && rest != "" && normalizedProvider(s.Provider) == agent.Claude {
		s.Type(name + " ")
		s.Paste(rest)
		return
	}

	s.Paste(message)
}

func (m Model) handleCtlEnter(msg ctlEnterMsg) (tea.Model, tea.Cmd) {
	if msg.s != nil && msg.s.Alive() {
		msg.s.SendKey(uv.KeyPressEvent{Code: uv.KeyEnter})
	}
	return m, nil
}

// ctlStage sets or clears what an agent session says it is at: the session the
// request comes from (its token), or a worktree's active session. It saves the
// stage with the session, so it is back after a restart.
func (m Model) ctlStage(p *ctl.Pending) (tea.Model, tea.Cmd) {
	return m.ctlSessionText(p, "stage", checkStage, func(s *session.Session, stage string) { s.Stage = stage })
}

// ctlDescribe sets or clears what an agent session says it is about, for the
// same session and saved the same way as ctlStage.
func (m Model) ctlDescribe(p *ctl.Pending) (tea.Model, tea.Cmd) {
	return m.ctlSessionText(p, "description", checkDescription, func(s *session.Session, description string) { s.Description = description })
}

// ctlSessionText checks the request's text with check, gives it to the
// session ctlStageTarget picks with set, and saves the session. what names the
// text in the reply ("stage", "description").
func (m Model) ctlSessionText(p *ctl.Pending, what string, check func(text string, clear bool) (string, error), set func(*session.Session, string)) (tea.Model, tea.Cmd) {
	value, err := check(p.Req.Text, p.Req.Clear)
	if err != nil {
		p.Fail(err)
		return m, nil
	}

	key, s, err := m.ctlStageTarget(p.Req)
	if err != nil {
		p.Fail(err)
		return m, nil
	}

	set(s, value)
	save := m.saveAgents(key)

	msg := fmt.Sprintf("%s's %s is %q", key, what, value)
	if value == "" {
		msg = "cleared " + key + "'s " + what
	}
	p.Reply(ctl.Response{OK: true, Message: msg})

	return m, save
}

// ctlSessionStarted moves an agent session to the conversation id its
// SessionStart hook reports after /clear, and saves it, so a restore resumes
// the new conversation rather than the one before the clear. The agent's input
// box is empty then and no turn runs, so its queue is freed too.
func (m Model) ctlSessionStarted(p *ctl.Pending) (tea.Model, tea.Cmd) {
	id := p.Req.SessionID
	if !validSessionID(id) {
		p.Fail(fmt.Errorf("%q is not a session id", id))
		return m, nil
	}

	key, s, found := m.agentByToken(p.Req.AgentToken)
	if !found {
		p.Fail(fmt.Errorf("this ym hosts no agent session with that token (is YM_SOCKET another ym's?)"))
		return m, nil
	}
	if normalizedProvider(s.Provider) != agent.Claude {
		p.Fail(fmt.Errorf("%s's agent is not a Claude session", key))
		return m, nil
	}
	m.freeQueueAfterClear(key, s)
	if s.SessionID == id {
		p.Reply(ctl.Response{OK: true, Message: key + " keeps its session"})
		return m, nil
	}

	s.SessionID = id
	save := m.saveAgents(key)
	p.Reply(ctl.Response{OK: true, Message: key + " follows session " + id})

	return m, save
}

// freeQueueAfterClear drops what holds key's queue for agent s once s has
// cleared or resumed: a /clear typed in the pane leaves a draft mark that no
// busy turn ever removes, and a /clear ym delivered would make the next
// message wait queueRetry for a turn that never starts. It does not deliver:
// claude is still inside /clear, waiting for this hook to answer, and may not
// keep a paste sent then. The next status poll delivers.
func (m Model) freeQueueAfterClear(key string, s *session.Session) {
	delete(m.drafts, s)
	// The in-flight stamp belongs to the active agent; another agent's clear
	// says nothing about it.
	if ws, ok := m.mgr.Workspace(key); ok && ws.ActiveAgentSession() == s {
		delete(m.queueSent, key)
	}
}

// ctlStageTarget finds the agent session a stage or describe request is for:
// the one whose token it carries, else the active agent of the worktree it
// names.
func (m Model) ctlStageTarget(req ctl.Request) (key string, s *session.Session, err error) {
	if req.AgentToken == "" {
		s, err = m.ctlActiveAgent(req.Worktree)
		return req.Worktree, s, err
	}

	key, s, found := m.agentByToken(req.AgentToken)
	if !found {
		return "", nil, fmt.Errorf("this ym hosts no agent session %s (is YM_SOCKET another ym's?)", req.AgentToken)
	}

	return key, s, nil
}

// agentByToken finds the agent session ym gave token to, and its worktree.
func (m Model) agentByToken(token string) (key string, s *session.Session, found bool) {
	for _, key := range m.mgr.Keys() {
		ws, _ := m.mgr.Workspace(key)
		i := slices.IndexFunc(ws.Agents, func(a *session.Session) bool { return a.Token == token })
		if i >= 0 {
			return key, ws.Agents[i], true
		}
	}

	return "", nil, false
}

// ctlActiveAgent is the active agent session of the worktree key names, which
// must be known and open.
func (m Model) ctlActiveAgent(key string) (*session.Session, error) {
	if _, err := m.ctlTarget(key); err != nil {
		return nil, err
	}
	ws, ok := m.mgr.Workspace(key)
	if !ok {
		return nil, fmt.Errorf("%s is not open", key)
	}

	s := ws.ActiveAgentSession()
	if s == nil {
		return nil, fmt.Errorf("%s has no agent session", key)
	}

	return s, nil
}

// validSessionID reports whether id looks like a Claude conversation id: a
// short run of letters, digits and dashes, as it becomes a file name.
func validSessionID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}

	return true
}

// maxStageWidth is how wide a stage may be: it sits in a box's bottom border in
// the session list, which has room for this much.
const maxStageWidth = 16

// maxDescriptionWidth is how wide a description may be. The deck shows the
// first columns of it in a box and cuts the rest with "…"; `ym ctl list` shows
// it whole.
const maxDescriptionWidth = 60

// checkStage is the stage to keep for text: trimmed, one line and at most
// maxStageWidth columns wide. clear asks for no stage; text must then be empty.
func checkStage(text string, clear bool) (string, error) {
	return checkOneLine("stage", text, clear, maxStageWidth)
}

// checkDescription is the description to keep for text, like checkStage but
// up to maxDescriptionWidth columns wide.
func checkDescription(text string, clear bool) (string, error) {
	return checkOneLine("description", text, clear, maxDescriptionWidth)
}

// checkOneLine is text trimmed, when it is one line of at most maxWidth
// columns. clear asks for no text; text must then be empty. what names the
// value in the errors ("stage", "description").
func checkOneLine(what, text string, clear bool, maxWidth int) (string, error) {
	value := strings.TrimSpace(text)
	switch {
	case clear && value != "":
		return "", fmt.Errorf("a %s takes text or --clear, not both", what)
	case clear:
		return "", nil
	case value == "":
		return "", fmt.Errorf("a %s needs text, or --clear to remove it", what)
	case strings.ContainsFunc(value, unicode.IsControl):
		return "", fmt.Errorf("a %s is one line of text", what)
	case lipgloss.Width(value) > maxWidth:
		return "", fmt.Errorf("a %s is at most %d characters, %q has %d", what, maxWidth, value, lipgloss.Width(value))
	}

	return value, nil
}

func (m Model) ctlInterrupt(p *ctl.Pending) (tea.Model, tea.Cmd) {
	key := p.Req.Worktree
	s, err := m.ctlActiveAgent(key)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	if !s.Alive() {
		p.Fail(fmt.Errorf("%s has no running agent", key))
		return m, nil
	}
	s.SendKey(uv.KeyPressEvent{Code: uv.KeyEscape})
	p.Reply(ctl.Response{OK: true, Message: "sent Escape to " + key})
	return m, nil
}

func (m Model) ctlStop(p *ctl.Pending) (tea.Model, tea.Cmd) {
	key := p.Req.Worktree
	if _, err := m.ctlTarget(key); err != nil {
		p.Fail(err)
		return m, nil
	}
	if !m.mgr.Has(key) {
		p.Fail(fmt.Errorf("%s is not open", key))
		return m, nil
	}
	if n := m.busyHostedAgents(key); n > 0 && !p.Req.Force {
		p.Fail(fmt.Errorf("%s has %d busy agent(s); interrupt first, or stop with --force", key, n))
		return m, nil
	}
	m.stopWorkspace(key)
	if m.state != nil {
		m.state.ClearQueue(key)
	}
	p.Reply(ctl.Response{OK: true, Message: "stopped " + key + " (worktree and branch kept)"})
	return m, tea.Batch(m.loadCmd(), m.writeStateCmd(), m.flashCmd("ym ctl stopped "+key))
}

// ctlOpen starts a closed worktree's sessions in the background from its
// saved pool, so its agents resume their conversations. The user's view does
// not move. An open worktree is left as it is.
func (m Model) ctlOpen(p *ctl.Pending) (tea.Model, tea.Cmd) {
	key := p.Req.Worktree
	dir, err := m.ctlTarget(key)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	if m.mgr.Has(key) {
		p.Reply(ctl.Response{OK: true, Message: key + " is already open"})
		return m, nil
	}
	m, cmd, err := m.openWorkspaceBackground(key, dir, true)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	p.Reply(ctl.Response{OK: true, Message: "opened " + key})
	return m, tea.Batch(cmd, m.loadCmd(), m.flashCmd("ym ctl opened "+key))
}

// ctlReopen stops a worktree and opens it again: its agents restart on the
// same conversations. Like stop, it refuses while an agent is busy unless
// forced. When it is the worktree on screen, the view stays on it.
func (m Model) ctlReopen(p *ctl.Pending) (tea.Model, tea.Cmd) {
	key := p.Req.Worktree
	dir, err := m.ctlTarget(key)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	if !m.mgr.Has(key) {
		return m.ctlOpen(p)
	}
	if n := m.busyHostedAgents(key); n > 0 && !p.Req.Force {
		p.Fail(fmt.Errorf("%s has %d busy agent(s); interrupt first, or reopen with --force", key, n))
		return m, nil
	}
	var onScreen *workspaceRef
	view := m.screen
	if m.current != nil && m.current.key == key {
		ref := *m.current
		onScreen = &ref
	}
	m.stopWorkspace(key)
	m, cmd, err := m.openWorkspaceBackground(key, dir, true)
	if err != nil {
		p.Fail(err)
		return m, m.loadCmd()
	}
	if onScreen != nil {
		mm, activate := m.activateWithoutHistory(onScreen.repo, onScreen.worktree, onScreen.path)
		m = mm.(Model)
		m.screen = view
		cmd = tea.Batch(cmd, activate)
	}
	p.Reply(ctl.Response{OK: true, Message: "reopened " + key})
	return m, tea.Batch(cmd, m.loadCmd(), m.flashCmd("ym ctl reopened "+key))
}

// ctlRemove never deletes on its own: it parks the request and raises ym's
// usual remove-confirm panel in the deck, now or when the user next returns
// there. The reply says so, and the caller sees the result in a later list.
func (m Model) ctlRemove(p *ctl.Pending) (tea.Model, tea.Cmd) {
	it, err := m.ctlLookup(p.Req.Worktree)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	if it.view.WT.IsMain {
		p.Fail(fmt.Errorf("%s is the repo's main checkout and can't be removed", p.Req.Worktree))
		return m, nil
	}
	stillCreating := m.isCreating(it.repo.Name, it.view.WT.Branch)
	if stillCreating {
		p.Fail(fmt.Errorf("%s is still being created", p.Req.Worktree))
		return m, nil
	}
	if m.ctlRemoveKey != "" && m.ctlRemoveKey != p.Req.Worktree {
		p.Fail(fmt.Errorf("the user is still being asked about removing %s", m.ctlRemoveKey))
		return m, nil
	}
	key := wsKey(it.repo.Name, it.view.WT.Name)
	m.ctlRemoveKey = key
	p.Reply(ctl.Response{OK: true, Message: "asked the user to confirm removing " + key + " in the deck; check `ym ctl list` later to see whether it is gone"})
	if m.screen == screenPicker && m.mode == modeNormal && !m.overlayOpen() {
		return m.showCtlRemove(), nil
	}
	return m, m.flashCmd("ym ctl asks to remove " + key + " — confirm in the deck")
}

// showCtlRemove opens the remove-confirm panel for the parked request. It is
// called whenever the deck becomes idle again.
func (m Model) showCtlRemove() Model {
	key := m.ctlRemoveKey
	if key == "" || m.screen != screenPicker || m.mode != modeNormal || m.overlayOpen() {
		return m
	}
	m.ctlRemoveKey = ""
	if !m.selectActiveByKey(key) {
		return m
	}
	it, ok := m.selectedActive()
	if !ok {
		return m
	}
	m = m.beginRemove(it)
	m.confirm.context = append(m.confirm.context, "requested through ym ctl")
	return m
}

// openWorkspaceBackground opens workspace key from its saved pool without
// making it current. An empty pool gets one fresh default agent.
func (m Model) openWorkspaceBackground(key, dir string, recordOpened bool) (Model, tea.Cmd, error) {
	specs, err := m.workspaceSpecs(key, true)
	if err != nil {
		return m, nil, err
	}
	return m.activateBackground(key, dir, specs, recordOpened)
}

// promptedAgentName is the name of the agent openBackground gave the prompt
// to; openBackground leaves that agent focused.
func (m Model) promptedAgentName(key string) string {
	ws, ok := m.mgr.Workspace(key)
	if !ok {
		return ""
	}
	s := ws.ActiveAgentSession()
	if s == nil {
		return ""
	}

	return s.Title
}
