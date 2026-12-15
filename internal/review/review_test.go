package review

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

func TestTicksFileFollowsThePluginsPath(t *testing.T) {
	// 70295d91 is the start of sha256("/p/app/.git"), as nvim's sha256() gives it.
	got := TicksFile("/state/nvim", "/p/app/.git", "lane/sch-1107")
	want := "/state/nvim/review/app-70295d91/lane%sch-1107.json"
	if got != want {
		t.Errorf("TicksFile = %q, want %q", got, want)
	}
}

func TestReadTicks(t *testing.T) {
	dir := t.TempDir()
	if _, found, err := ReadTicks(filepath.Join(dir, "none.json")); found || err != nil {
		t.Fatalf("a branch never opened in nvim has no ticks: found %v, err %v", found, err)
	}

	path := filepath.Join(dir, "b.json")
	saved := `{"version":1,"files":{"api/a.ts":{"blob":"aaa","commit":"c1","read_at":"2026-12-14T10:00:00Z"}}}`
	if err := os.WriteFile(path, []byte(saved), 0o644); err != nil {
		t.Fatal(err)
	}
	ticks, found, err := ReadTicks(path)
	if err != nil || !found || ticks["api/a.ts"].Blob != "aaa" {
		t.Fatalf("ticks = %v, found %v, err %v", ticks, found, err)
	}

	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadTicks(path); err == nil {
		t.Error("a broken ticks file should be an error, not an empty read")
	}
}

func TestCountReadChangedAndUnread(t *testing.T) {
	files := []tracker.PRFile{{Path: "a", Blob: "a2"}, {Path: "b", Blob: "b2"}, {Path: "c", Blob: "c1"}}
	ticks := map[string]Tick{"a": {Blob: "a2"}, "b": {Blob: "b1"}, "gone": {Blob: "x"}}

	got := Count(files, ticks)
	if got != (Counts{Files: 3, Read: 1, Changed: 1}) || got.Unread() != 2 {
		t.Errorf("Count = %+v, unread %d; want a read, b changed since, c never read", got, got.Unread())
	}
}
