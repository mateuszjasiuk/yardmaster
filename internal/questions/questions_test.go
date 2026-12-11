package questions

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const sample = `# Decisions

## Decisions
- **R1** something decided
- **Open (2026-12-11, Graveler)** Leeds and York
  both start 1 Oct.
- (Closed by R83: moved.) **Open (2026-12-10)** old question

## Open questions for the user
- ~~R22~~ closed 2026-12-08: no TOIL on Time Tracking.
- Tali batch: (1) payroll export
  (2) the balances CSV
- R14: ask Tali whether **pending** leave counts.

- (Closed: filed in SCH-1192.) **Idea** contracts get an end date

## After-merge check
- **G30 (medium)** not a question
`

func TestParse(t *testing.T) {
	got := Parse(sample)

	want := []Question{
		{Line: 11, Text: "Tali batch: (1) payroll export (2) the balances CSV"},
		{Line: 13, Text: "R14: ask Tali whether pending leave counts."},
		{Line: 5, Text: "Open (2026-12-11, Graveler) Leeds and York both start 1 Oct."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse:\n got %#v\nwant %#v", got, want)
	}
}

func TestParseNothingOpen(t *testing.T) {
	got := Parse("# Decisions\n\n## Open questions for the user\n- (Closed) done\n")

	if len(got) != 0 {
		t.Fatalf("Parse = %#v, want none", got)
	}
}

func TestReadMissingFile(t *testing.T) {
	_, err := Read(t.TempDir())

	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Read error = %v, want fs.ErrNotExist", err)
	}
}

func TestRead(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, File), []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := Read(dir)

	if err != nil || len(got) != 3 {
		t.Fatalf("Read = %#v, %v; want 3 questions", got, err)
	}
}
