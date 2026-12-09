// Package ctl is the control channel between a running ym and programs that
// want to act on it: the `ym ctl` command, and through it the agents ym
// started. The TUI serves one Unix socket per ym process; a client sends one
// JSON request per connection and reads one JSON response.
package ctl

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
	Active     bool   `json:"active"`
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
