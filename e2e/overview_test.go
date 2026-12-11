//go:build e2e

package e2e

import (
	"path/filepath"
	"strings"
	"testing"
)

// The feature overview (ctrl+space 4) shows the feature's sessions, those
// waiting for the user first, and the open questions in its notes. It reads
// decisions.md again when the file changes. `ym ctl feature show` lists the
// same (docs/ctl.md).
func TestFeatureOverview(t *testing.T) {
	term, _ := openAgent(t)
	notes := t.TempDir()
	decisions := filepath.Join(notes, "decisions.md")
	writeFile(t, decisions, "## Open questions for the user\n- R14: ask Tali\n- (Closed by R83) done\n", 0o644)
	term.Ctl("feature", "new", "repo", "f", "--manager", "repo/e2e", "--notes", notes)
	term.Ctl("stage", "ready", "--worktree", "repo/e2e")

	show := term.Ctl("feature", "show", "repo/f")
	for _, want := range []string{"sessions (1 waiting for you):", "  ! repo/e2e", "  2: R14: ask Tali"} {
		if !strings.Contains(show, want) {
			t.Fatalf("feature show should contain %q:\n%s", want, show)
		}
	}

	term.Press("ctrl+space", "4")
	term.WaitFor("⚑ f · 1 session · 1 waiting for you · 1 open question")
	term.WaitFor("2 R14: ask Tali")

	writeFile(t, decisions, "## Open questions for the user\n- R14: ask Tali\n- G53: Leeds and York\n", 0o644)
	term.WaitFor("3 G53: Leeds and York")
}
