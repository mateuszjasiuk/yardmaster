package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mateuszjasiuk/yardmaster/internal/agent"
	"github.com/mateuszjasiuk/yardmaster/internal/session"
	"github.com/mateuszjasiuk/yardmaster/internal/state"
)

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

// queueModel is draftModel with an active agent of provider that takes
// bracketed paste, as Claude does. received waits until the agent has read
// exactly want since it started.
func queueModel(t *testing.T, provider agent.Provider) (m Model, s *session.Session, received func(want string)) {
	t.Helper()
	m, _ = draftModel(t)
	out := filepath.Join(t.TempDir(), "received")
	script := `stty raw -echo; printf '\033[?2004h'; printf READY; exec cat > '` + out + `'`
	s, err := m.mgr.SpawnAgent("repo/wt", t.TempDir(), session.Spec{
		Kind: session.Agent, Provider: provider, SessionID: "old", Argv: []string{"sh", "-c", script},
	}, 80, 20)
	if err != nil {
		t.Fatal(err)
	}
	m.current.ws.ActiveAgent = len(m.current.ws.Agents) - 1
	m.agentStatus = map[int]AgentStatus{s.Pid(): {Status: "idle"}}
	waitUntil(t, "the agent is ready", func() bool { return strings.Contains(s.Render(), "READY") })

	received = func(want string) {
		t.Helper()
		var got []byte
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			got, _ = os.ReadFile(out)
			if string(got) == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("the agent received %q, want %q", got, want)
	}

	return m, s, received
}

func waitUntil(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func pasted(text string) string { return pasteStart + text + pasteEnd }

func TestDeliverQueuedSendsACommandAloneAndKeepsTheOrder(t *testing.T) {
	m, _, received := queueModel(t, agent.Claude)
	const key = "repo/wt"
	for _, text := range []string{"note 1", "note 2", "/clear", "/compact", "prompt", "note 3"} {
		m.state.Enqueue(key, text)
	}

	sent := ""
	for _, step := range []struct {
		delivery string
		left     []string
	}{
		{"note 1\n\nnote 2", []string{"/clear", "/compact", "prompt", "note 3"}},
		{"/clear", []string{"/compact", "prompt", "note 3"}},
		{"/compact", []string{"prompt", "note 3"}},
		{"prompt\n\nnote 3", nil},
	} {
		delete(m.queueSent, key) // the agent is ready for the next one
		m.deliverQueued()
		sent += pasted(step.delivery)
		received(sent)
		if got := m.state.Queue(key); !slices.Equal(got, step.left) {
			t.Fatalf("after %q the queue is %q, want %q", step.delivery, got, step.left)
		}
	}
}

func TestHeldQueueIsStillSplitInOrder(t *testing.T) {
	m, s, received := queueModel(t, agent.Claude)
	const key = "repo/wt"
	m.drafts[s] = draft{}
	m.state.Enqueue(key, "/clear")
	m.state.Enqueue(key, "prompt")

	m.deliverQueued()
	if got := m.state.Queue(key); !slices.Equal(got, []string{"/clear", "prompt"}) {
		t.Fatalf("a held queue should keep both messages, got %q", got)
	}

	delete(m.drafts, s)
	m.deliverQueued()
	received(pasted("/clear"))
	if got := m.state.Queue(key); !slices.Equal(got, []string{"prompt"}) {
		t.Fatalf("the prompt should wait for its own delivery, got %q", got)
	}
}

func TestDeliverQueuedEntersACommandWithText(t *testing.T) {
	tests := []struct {
		name     string
		provider agent.Provider
		message  string
		want     string
	}{
		{"claude gets the name typed", agent.Claude, "/feature-coordinator #16\nline 1\nline 2",
			"/feature-coordinator " + pasted("#16\nline 1\nline 2")},
		{"a line break after the name", agent.Claude, "/handoff\n\ngoal", "/handoff " + pasted("goal")},
		{"a file path is plain text", agent.Claude, "/tmp/x.go is broken\nfix it", pasted("/tmp/x.go is broken\nfix it")},
		{"codex gets one paste", agent.Codex, "/review the diff", pasted("/review the diff")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _, received := queueModel(t, tt.provider)
			m.state.Enqueue("repo/wt", tt.message)
			m.deliverQueued()
			received(tt.want)
		})
	}
}

func TestSplitCommand(t *testing.T) {
	tests := []struct {
		message, name, rest string
		ok                  bool
	}{
		{"/clear", "/clear", "", true},
		{"/feature-coordinator #16", "/feature-coordinator", "#16", true},
		{"/plugin:skill\targs", "/plugin:skill", "args", true},
		{"/home/mj/x.go is broken", "", "", false},
		{"see /clear", "", "", false},
		{"/ not a command", "", "", false},
		{"// a comment", "", "", false},
		{"/2 of the tests fail", "", "", false},
	}
	for _, tt := range tests {
		name, rest, ok := splitCommand(tt.message)
		if name != tt.name || rest != tt.rest || ok != tt.ok {
			t.Errorf("splitCommand(%q) = %q, %q, %v; want %q, %q, %v", tt.message, name, rest, ok, tt.name, tt.rest, tt.ok)
		}
	}
}

func TestNewClaudeSessionIDIsSavedAndReleasesTheQueue(t *testing.T) {
	m, s, received := queueModel(t, agent.Claude)
	const key = "repo/wt"
	m.state.Enqueue(key, "/clear")
	m.state.Enqueue(key, "prompt")
	m.deliverQueued()
	received(pasted("/clear"))

	// /clear starts no turn the poll can see: the same id releases nothing.
	poll := func(sessionID string) {
		mm, _ := m.update(statusMsg{byPid: map[int]AgentStatus{s.Pid(): {Status: "idle", SessionID: sessionID}}})
		m = mm.(Model)
	}
	poll("old")
	poll("")
	if got := m.state.Queue(key); !slices.Equal(got, []string{"prompt"}) {
		t.Fatalf("the prompt should still wait, queue %q", got)
	}
	if s.SessionID != "old" {
		t.Fatalf("a poll without an id should keep the old one, got %q", s.SessionID)
	}

	poll("new")
	received(pasted("/clear") + pasted("prompt"))
	saved, _ := m.state.Agents(key)
	if !slices.ContainsFunc(saved, func(a state.AgentState) bool { return a.SessionID == "new" }) {
		t.Fatalf("a restore should open the new conversation, saved %+v", saved)
	}
}

func TestABackgroundAgentsNewSessionIDDoesNotReleaseTheQueue(t *testing.T) {
	m, s, received := queueModel(t, agent.Claude)
	const key = "repo/wt"
	other := m.current.ws.Agents[m.current.ws.ActiveAgent-1]
	other.SessionID = "other"
	m.state.Enqueue(key, "/clear")
	m.state.Enqueue(key, "prompt")
	m.deliverQueued()
	received(pasted("/clear"))

	mm, _ := m.update(statusMsg{byPid: map[int]AgentStatus{
		s.Pid():     {Status: "idle", SessionID: "old"},
		other.Pid(): {Status: "idle", SessionID: "other-new"},
	}})
	m = mm.(Model)

	if got := m.state.Queue(key); !slices.Equal(got, []string{"prompt"}) {
		t.Fatalf("another agent's new id says nothing about this delivery, queue %q", got)
	}
}
