package tui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/mateuszjasiuk/yardmaster/internal/agent"
	"github.com/mateuszjasiuk/yardmaster/internal/contextuse"
)

// contextPollEvery is how often the open Claude sessions' transcripts are
// checked. A transcript is read again only when it changed, and the tick also
// turns a mark red once the prompt cache expires.
const contextPollEvery = 5 * time.Second

// contextTickMsg fires every contextPollEvery; contextReadingsMsg carries the
// readings of the open Claude sessions, by session id.
type (
	contextTickMsg     struct{}
	contextReadingsMsg struct{ readings map[string]contextuse.Reading }
)

// contextTarget is one open Claude session whose transcript is read.
type contextTarget struct{ sessionID, cwd string }

// contextHintsOn reports whether the session list marks big sessions.
func (m Model) contextHintsOn() bool {
	return m.claudeEnabled() && m.ctrl.ContextHintTokens() > 0
}

// scheduleContextTick arms the next transcript check.
func scheduleContextTick() tea.Cmd {
	return tea.Tick(contextPollEvery, func(time.Time) tea.Msg { return contextTickMsg{} })
}

// pollContextCmd reads the transcripts of the open Claude sessions off the UI
// goroutine. A session without a transcript yet has no reading.
func (m Model) pollContextCmd() tea.Cmd {
	targets := m.contextTargets()
	if len(targets) == 0 {
		return func() tea.Msg { return contextReadingsMsg{} }
	}

	ctrl, cache := m.ctrl, m.contextCache
	if cache == nil {
		cache = &contextuse.Cache{}
	}
	return func() tea.Msg {
		readings := make(map[string]contextuse.Reading, len(targets))
		for _, t := range targets {
			path, found := ctrl.projectTranscriptPath(t.cwd, t.sessionID)
			if !found {
				continue
			}
			if r, ok, err := cache.Read(path); err == nil && ok {
				readings[t.sessionID] = r
			}
		}

		return contextReadingsMsg{readings: readings}
	}
}

// contextHint is the mark for an agent session: none while it works or starts,
// as it can't be cleared mid-turn, and for sessions ym has no reading of.
func (m Model) contextHint(provider agent.Provider, sessionID string, working bool) (contextuse.Reading, contextuse.Hint) {
	if !m.contextHintsOn() || working || provider != agent.Claude {
		return contextuse.Reading{}, contextuse.HintNone
	}
	r, ok := m.contextReadings[sessionID]
	if !ok {
		return contextuse.Reading{}, contextuse.HintNone
	}

	return r, contextuse.HintFor(r, m.ctrl.ContextHintTokens(), time.Now())
}

// contextGlyph marks a session that is a good moment for /clear or /compact.
const contextGlyph = "⌫"

// contextMark is the mark at the left end of a box's bottom border: the glyph
// and the context size, yellow while the prompt cache is warm, bold red once it
// expired. text is "" for no mark.
type contextMark struct {
	text string
	st   lipgloss.Style
}

// newContextMark is the mark for a reading and its hint.
func newContextMark(r contextuse.Reading, hint contextuse.Hint) contextMark {
	switch hint {
	case contextuse.HintWarm:
		return contextMark{text: contextGlyph + " " + formatTokens(r.Tokens), st: dirtyStyle}
	case contextuse.HintCold:
		return contextMark{text: contextGlyph + " " + formatTokens(r.Tokens), st: boldRed}
	default:
		return contextMark{}
	}
}

// formatTokens writes a token count short: "210k", "1.2M".
func formatTokens(n int) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	}

	return fmt.Sprintf("%dk", n/1000)
}

// contextTargets lists the open Claude sessions that have a session id, with
// the worktree folder their transcript is filed under.
func (m Model) contextTargets() []contextTarget {
	var targets []contextTarget
	for _, key := range m.mgr.Keys() {
		it, ok := m.activeByKey(key)
		if !ok {
			continue
		}
		ws, _ := m.mgr.Workspace(key)
		for _, s := range ws.Agents {
			if normalizedProvider(s.Provider) != agent.Claude || s.SessionID == "" {
				continue
			}
			targets = append(targets, contextTarget{sessionID: s.SessionID, cwd: it.view.WT.Path})
		}
	}

	return targets
}
