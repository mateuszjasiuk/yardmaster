// Package ctl is the control channel between a running ym and programs that
// want to act on it: the `ym ctl` command, and through it the agents ym
// started. The TUI serves one Unix socket per ym process; a client sends one
// JSON request per connection and reads one JSON response.
package ctl

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mateuszjasiuk/yardmaster/internal/questions"
	"github.com/mateuszjasiuk/yardmaster/internal/review"
	"github.com/mateuszjasiuk/yardmaster/internal/state"
	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

// Op names a request. Each maps to one `ym ctl` subcommand.
type Op string

const (
	OpList      Op = "list"
	OpSummary   Op = "summary"
	OpSpawn     Op = "spawn"
	OpSend      Op = "send"
	OpInterrupt Op = "interrupt"
	OpStop      Op = "stop"
	OpOpen      Op = "open"
	OpReopen    Op = "reopen"
	OpRemove    Op = "remove"
	OpStage     Op = "stage"
	OpDescribe  Op = "describe"
	// OpSessionStarted comes from the SessionStart hook ym gives claude: the
	// agent's conversation now runs under a new id, after /clear.
	OpSessionStarted Op = "session-started"

	OpFeatureNew  Op = "feature-new"
	OpFeatureAdd  Op = "feature-add"
	OpFeatureList Op = "feature-list"
	OpFeatureDrop Op = "feature-drop"
	OpFeatureShow Op = "feature-show"
	OpFeatureSet  Op = "feature-set"
	// OpFeatureRename moves Feature to NewName.
	OpFeatureRename Op = "feature-rename"
	// OpPRRead marks PR Number in Repo read at SHA (its head when empty);
	// OpPRUnread forgets the mark.
	OpPRRead   Op = "pr-read"
	OpPRUnread Op = "pr-unread"
)

// Request is one command for the running ym. Worktree is the "repo/name" key
// ym uses everywhere; Repo and Name are only for spawn, which creates the
// worktree the key would point at.
type Request struct {
	Op Op `json:"op"`

	Worktree string `json:"worktree,omitempty"`

	Repo     string `json:"repo,omitempty"`
	Name     string `json:"name,omitempty"`
	Base     string `json:"base,omitempty"`
	Provider string `json:"provider,omitempty"`
	// Model is passed to the new agent's CLI as --model; empty keeps its default.
	Model string `json:"model,omitempty"`

	// Text is the prompt for spawn, the message for send, the stage for stage
	// and the description for describe.
	Text string `json:"text,omitempty"`
	// AgentToken is the token of the agent session a stage or describe request
	// comes from (its YM_AGENT); set instead of Worktree when a session sets its
	// own stage or description.
	AgentToken string `json:"agent_token,omitempty"`
	// SessionID is the agent's new conversation id, for session-started.
	SessionID string `json:"session_id,omitempty"`
	// Clear removes the stage or description instead of setting it.
	Clear bool `json:"clear,omitempty"`
	// Lines caps how many commits a summary lists (0 = default).
	Lines int `json:"lines,omitempty"`
	// Force lets stop and reopen close a workspace whose agent is still busy.
	Force bool `json:"force,omitempty"`

	// Feature is a feature's "repo/name". Spawn may give the name alone, since
	// the feature is in the repo it spawns in.
	Feature string `json:"feature,omitempty"`
	// Manager and Notes are for feature-new.
	Manager string `json:"manager,omitempty"`
	Notes   string `json:"notes,omitempty"`
	// Change is what feature-set changes, and the tracker feature-new links.
	Change *state.FeatureChange `json:"change,omitempty"`
	// NewName is feature-rename's new name, without the repo.
	NewName string `json:"new_name,omitempty"`
	// Number and SHA are for pr-read and pr-unread.
	Number int    `json:"number,omitempty"`
	SHA    string `json:"sha,omitempty"`
}

// Response is the reply to a Request. OK is false when Error is set.
type Response struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	// Message is a one-line human outcome for the mutating ops.
	Message string `json:"message,omitempty"`

	Worktrees []WorktreeInfo `json:"worktrees,omitempty"`
	Summary   *Summary       `json:"summary,omitempty"`
	Features  []FeatureInfo  `json:"features,omitempty"`
	// Overview is the answer to feature-show.
	Overview *FeatureOverview `json:"overview,omitempty"`
}

// FeatureOverview is one feature at a glance: its sessions, those waiting for
// the user first, and what its notes leave open for the user.
type FeatureOverview struct {
	FeatureInfo
	// Sessions are the manager's and the members' worktrees, those with an
	// agent waiting for the user first, then the manager, then the members.
	Sessions []WorktreeInfo `json:"sessions,omitempty"`
	// Questions come from decisions.md in the notes folder. NotesProblem says
	// why there are none to read: no notes folder, no decisions.md, or the
	// error reading it. Empty with no questions means nothing is open.
	Questions    []questions.Question `json:"questions,omitempty"`
	NotesProblem string               `json:"notes_problem,omitempty"`
	// ReadsProblem says why some session has no count of what is left to read
	// in nvim's review view.
	ReadsProblem string `json:"reads_problem,omitempty"`
	// Issues are the feature's tracked issues and PRs from ym's last fetch.
	Issues FeatureIssues `json:"issues"`
}

// FeatureIssues is what ym last fetched for a feature: its issues by milestone
// and its PRs. Tracker is `Linear "TOIL"` or "GitHub #12", "" without one.
// OtherPRs are the PRs of the feature's branches that no issue links to.
// The problems say why a fetch failed; the data is then the last good one.
type FeatureIssues struct {
	Tracker string `json:"tracker,omitempty"`
	// Repo is the feature's repo on GitHub ("owner/name"), whose PRs are
	// fetched; an issue's PR in another repo shows its number only.
	Repo          string          `json:"repo,omitempty"`
	Groups        []tracker.Group `json:"groups,omitempty"`
	PRs           []tracker.PR    `json:"prs,omitempty"`
	OtherPRs      []int           `json:"other_prs,omitempty"`
	IssuesAt      time.Time       `json:"issues_at"`
	PRsAt         time.Time       `json:"prs_at"`
	IssuesProblem string          `json:"issues_problem,omitempty"`
	PRsProblem    string          `json:"prs_problem,omitempty"`
	Loading       bool            `json:"loading,omitempty"`
	// Reads are the user's read marks on these PRs.
	Reads []PRRead `json:"reads,omitempty"`
}

// ToReadText is what is left to read of a session's branch in nvim's review
// view: "3 to read (1 changed)", "all read", or "" when the branch changes
// nothing.
func ToReadText(counts review.Counts) string {
	if counts.Files == 0 {
		return ""
	}
	if counts.Unread() == 0 {
		return "all read"
	}
	text := fmt.Sprintf("%d to read", counts.Unread())
	if counts.Changed > 0 {
		text += fmt.Sprintf(" (%d changed)", counts.Changed)
	}

	return text
}

// PRRead is the user's read mark on one PR: the commit read up to, when it
// was marked, and what came into the PR after it.
type PRRead struct {
	Number int           `json:"number"`
	SHA    string        `json:"sha"`
	At     time.Time     `json:"at"`
	Since  tracker.Since `json:"since"`
}

// InOtherRepo reports whether ref is a PR outside the feature's repo, which
// ym doesn't fetch. Before the first fetch the repo isn't known: no.
func (issues FeatureIssues) InOtherRepo(ref tracker.PRRef) bool {
	return issues.Repo != "" && ref.Repo != issues.Repo
}

// ReadText is the mark in a few words: "read 11 Dec · 2 commits +14/−3
// since", "read 11 Dec · nothing new", or "not read" without a mark.
func ReadText(read *PRRead) string {
	if read == nil {
		return "not read"
	}
	text := "read " + read.At.Local().Format("2 Jan")
	since := read.Since
	if since.Commits == 0 && !since.AtLeast {
		return text + " · nothing new"
	}
	count := pluralCommits(since.Commits)
	if since.AtLeast {
		count = "at least " + count
	}

	return fmt.Sprintf("%s · %s +%d/−%d since", text, count, since.Additions, since.Deletions)
}

func pluralCommits(count int) string {
	if count == 1 {
		return "1 commit"
	}

	return fmt.Sprintf("%d commits", count)
}

// WorktreeInfo is one worktree as the deck sees it, plus its hosted agents.
type WorktreeInfo struct {
	Key    string `json:"key"`
	Repo   string `json:"repo"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Branch string `json:"branch,omitempty"`
	Base   string `json:"base,omitempty"`

	// Feature is the "repo/name" of the feature this worktree belongs to;
	// Manager is set when it leads that feature.
	Feature string `json:"feature,omitempty"`
	Manager bool   `json:"manager,omitempty"`

	// Open reports that ym hosts sessions for this worktree right now.
	Open   bool        `json:"open"`
	Agents []AgentInfo `json:"agents,omitempty"`
	// Queued counts messages waiting for the active agent to go idle.
	Queued int `json:"queued,omitempty"`
	// Held reports that the queue waits for text the user is typing in the
	// active agent's input box.
	Held bool `json:"held,omitempty"`
	// Wait names why a queue waits: held (the user's draft), busy, prompt,
	// sending (the last delivery has not started a turn yet), no-status or
	// no-agent. Empty when nothing holds it.
	Wait string `json:"wait,omitempty"`

	// StackTotal is above zero for a branch in a gh stack: it sits at StackIndex
	// of StackTotal, counted from the bottom. Stack (the number on GitHub) stays
	// zero until submitted.
	Stack      int `json:"stack,omitempty"`
	StackIndex int `json:"stack_index,omitempty"`
	StackTotal int `json:"stack_total,omitempty"`

	// PR is the branch's pull request, as the side panel shows it: open, or
	// PRState "draft" or "merged". When the branch shows none, PRUnknown says
	// why ym can't tell: "loading", "offline", "auth", "error" or "nogh".
	PR        int    `json:"pr,omitempty"`
	PRState   string `json:"pr_state,omitempty"`
	PRUnknown string `json:"pr_unknown,omitempty"`

	Ahead   int    `json:"ahead"`
	Behind  int    `json:"behind"`
	Dirty   bool   `json:"dirty"`
	Added   int    `json:"added,omitempty"`
	Deleted int    `json:"deleted,omitempty"`
	Subject string `json:"subject,omitempty"`
	// ToRead is how much of the branch the user has read in nvim's review
	// view; set on a feature's sessions once counted.
	ToRead *review.Counts `json:"to_read,omitempty"`
}

// FeatureInfo is one feature: its manager, the member worktrees that still
// exist, and the gh stacks they are in.
type FeatureInfo struct {
	Key  string `json:"key"`
	Repo string `json:"repo"`
	Name string `json:"name"`
	// Manager is "" when the manager's worktree no longer exists.
	Manager   string   `json:"manager,omitempty"`
	Notes     string   `json:"notes,omitempty"`
	Worktrees []string `json:"worktrees,omitempty"`
	// LinearProject or GitHubIssue is where the feature's issues are tracked.
	LinearProject string `json:"linear_project,omitempty"`
	GitHubIssue   int    `json:"github_issue,omitempty"`
	// Timeline is the Gantt file set with feature set; "" means timeline.md in
	// the notes.
	Timeline string `json:"timeline,omitempty"`
	// Stacks are the gh stacks of the manager and the members, as the bar
	// names them ("#1369", or the first branch before the stack is submitted).
	Stacks []string `json:"stacks,omitempty"`
}

// AgentInfo is one hosted agent and its live status.
type AgentInfo struct {
	Provider  string `json:"provider"`
	Label     string `json:"label"`
	SessionID string `json:"session_id,omitempty"`
	Pid       int    `json:"pid,omitempty"`
	// Status is "busy", "idle", "waiting", or "" when ym has no reading yet.
	Status     string `json:"status,omitempty"`
	WaitingFor string `json:"waiting_for,omitempty"`
	// Unread reports a turn that finished while the user wasn't looking (the
	// session list's ✓).
	Unread bool `json:"unread,omitempty"`
	Active bool `json:"active"`
	// Stage is what the session says it is at, set with `ym ctl stage`.
	Stage string `json:"stage,omitempty"`
	// Description says what the session is about, set with `ym ctl describe`.
	Description string `json:"description,omitempty"`
	// ContextHint is "warm" or "cold" when the idle session's context has grown
	// past usage.context_hint_tokens, a good moment for /clear or /compact;
	// "cold" means the prompt cache expired, so clearing costs nothing extra.
	// ContextTokens is that context's size, set only with a hint.
	ContextHint   string `json:"context_hint,omitempty"`
	ContextTokens int    `json:"context_tokens,omitempty"`
}

// WaitsForUser reports a worktree with an agent waiting for the user.
func (w WorktreeInfo) WaitsForUser() bool {
	return slices.ContainsFunc(w.Agents, AgentInfo.WaitsForUser)
}

// WaitsForUser reports a session the user should look at: a prompt or
// question, a finished turn not yet read, or a stage that hands over to the
// user ("ready", "waiting", "manual flows").
func (a AgentInfo) WaitsForUser() bool {
	if a.Status == "waiting" || a.Unread {
		return true
	}
	switch strings.ToLower(a.Stage) {
	case "ready", "waiting", "manual flows":
		return true
	}

	return false
}

// Summary is the cheap view of one worktree's work: what git knows, plus the
// agent's last words, so another session can follow progress without reading
// whole transcripts.
type Summary struct {
	WorktreeInfo
	Commits     []string   `json:"commits,omitempty"`
	Files       []FileStat `json:"files,omitempty"`
	Uncommitted []FileStat `json:"uncommitted,omitempty"`
	LastMessage string     `json:"last_message,omitempty"`
	Queue       []string   `json:"queue,omitempty"`
}

// FileStat is one file's line counts in a diff.
type FileStat struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
}

// Ago is how long ago at was, for the age of fetched data: "never", "just
// now", "3 min ago", "2 h ago".
func Ago(at, now time.Time) string {
	if at.IsZero() {
		return "never"
	}
	age := now.Sub(at)
	switch {
	case age < time.Minute:
		return "just now"
	case age < time.Hour:
		return fmt.Sprintf("%d min ago", int(age.Minutes()))
	}

	return fmt.Sprintf("%d h ago", int(age.Hours()))
}
