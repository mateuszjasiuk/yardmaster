package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mateuszjasiuk/yardmaster/internal/review"
	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

// The first read finds the ticks on the second path, as for a colleague's PR
// reviewed on a review-pr-<n> branch.
func TestNvimReadsAskGitHubOnlyWhenTheHeadMoved(t *testing.T) {
	ticksPath := filepath.Join(t.TempDir(), "a.json")
	saved := `{"version":1,"files":{"api/a.ts":{"blob":"a1"}}}`
	if err := os.WriteFile(ticksPath, []byte(saved), 0o644); err != nil {
		t.Fatal(err)
	}
	asked := 0
	filesOf := func(int) ([]tracker.PRFile, error) {
		asked++
		return []tracker.PRFile{{Path: "api/a.ts", Blob: "a2"}, {Path: "api/b.ts", Blob: "b1"}}, nil
	}
	known := prFilesAtHead{head: "h1", files: []tracker.PRFile{{Path: "api/a.ts", Blob: "a1"}}}

	counts, _, err := nvimReadsOf(tracker.PR{Number: 7, Head: "h1"}, []string{filepath.Join(t.TempDir(), "own-branch.json"), ticksPath}, known, filesOf)
	if err != nil || asked != 0 || counts != (review.Counts{Files: 1, Read: 1}) {
		t.Fatalf("same head: counts %+v, asked %d, err %v; want the known files reused", counts, asked, err)
	}
	counts, files, err := nvimReadsOf(tracker.PR{Number: 7, Head: "h2"}, []string{ticksPath}, known, filesOf)
	if err != nil || asked != 1 || files.head != "h2" || counts != (review.Counts{Files: 2, Changed: 1}) {
		t.Fatalf("new head: counts %+v, asked %d, err %v; want a fresh list, a.ts changed since its read", counts, asked, err)
	}
	_, files, _ = nvimReadsOf(tracker.PR{Number: 7, Head: "h2"}, []string{filepath.Join(t.TempDir(), "none.json")}, known, filesOf)
	if files.head != "" || asked != 1 {
		t.Error("a branch never opened in nvim needs no files")
	}
}

func TestPRsWithCodeToReadAreMarked(t *testing.T) {
	m := issuesModel(t)
	entry := m.featureBoards["r/f"]
	entry.nvimReads = map[int]review.Counts{11: {Files: 4, Read: 1, Changed: 1}, 12: {Files: 2, Read: 2}}
	m.featureBoards["r/f"] = entry

	got := plainOverview(m)
	for _, want := range []string{"nvim 1/4 read · 1 changed", "all read in nvim", "SCH-1 ● In Review"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}
