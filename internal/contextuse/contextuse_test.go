package contextuse

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func assistant(ts string, in, read, write, out, fiveMin, oneHour int) string {
	return fmt.Sprintf(`{"type":"assistant","isSidechain":false,"timestamp":%q,"message":{"id":"m","model":"claude-opus-5-5","usage":{"input_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d,"output_tokens":%d,"cache_creation":{"ephemeral_5m_input_tokens":%d,"ephemeral_1h_input_tokens":%d}}}}`,
		ts, in, read, write, out, fiveMin, oneHour)
}

func writeTranscript(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadFileTakesTheLastMainTurn(t *testing.T) {
	path := writeTranscript(t,
		`{"type":"user","message":{"content":"hi"}}`,
		assistant("2026-11-30T10:00:00Z", 2, 1000, 500, 10, 0, 500),
		`{"type":"assistant","isSidechain":true,"timestamp":"2026-11-30T10:01:00Z","message":{"model":"claude-haiku-5-5","usage":{"input_tokens":99999}}}`,
		assistant("2026-11-30T10:02:00Z", 2, 150000, 300, 40, 0, 300),
		`{"type":"assistant","timestamp":"2026-11-30T10:03:00Z","message":{"model":"<synthetic>","usage":{"input_tokens":0}}}`,
		`{"type":"cost-state","modelUsage":{"claude-opus-5-5":{"inputTokens":5}}}`,
	)

	r, ok, err := ReadFile(path)
	if err != nil || !ok {
		t.Fatalf("ReadFile = %v, %v", ok, err)
	}
	if r.Tokens != 150342 {
		t.Errorf("Tokens = %d, want 150342", r.Tokens)
	}
	if want := time.Date(2026, 11, 30, 10, 2, 0, 0, time.UTC); !r.At.Equal(want) {
		t.Errorf("At = %v, want %v", r.At, want)
	}
	if r.TTL != time.Hour {
		t.Errorf("TTL = %v, want 1h", r.TTL)
	}
}

func TestReadFileCompactAfterTheLastTurn(t *testing.T) {
	path := writeTranscript(t,
		assistant("2026-11-30T10:00:00Z", 2, 260000, 300, 40, 0, 300),
		`{"type":"system","subtype":"compact_boundary","timestamp":"2026-11-30T10:05:00Z","compactMetadata":{"trigger":"manual","preTokens":260342,"postTokens":31000}}`,
	)

	r, ok, _ := ReadFile(path)
	if !ok || r.Tokens != 31000 {
		t.Fatalf("Tokens = %d (ok %v), want 31000", r.Tokens, ok)
	}
	if r.TTL != time.Hour {
		t.Errorf("TTL = %v, want the 1h the earlier turn wrote", r.TTL)
	}
}

func TestReadFileNoTurnYet(t *testing.T) {
	path := writeTranscript(t, `{"type":"user","message":{"content":"hi"}}`, `{"type":"assistant","message":{"usage":`)

	if _, ok, err := ReadFile(path); ok || err != nil {
		t.Fatalf("ReadFile = %v, %v; want no reading and no error", ok, err)
	}
}

func TestReadFileDefaultTTLWhenNothingWasWritten(t *testing.T) {
	path := writeTranscript(t, assistant("2026-11-30T10:00:00Z", 2, 1000, 0, 10, 0, 0))

	r, _, _ := ReadFile(path)
	if r.TTL != 5*time.Minute {
		t.Errorf("TTL = %v, want 5m", r.TTL)
	}
}

func TestReadFileFallsBackToTheWholeFile(t *testing.T) {
	// The only turn sits before the tail, behind more than tailBytes of other lines.
	filler := `{"type":"user","message":{"content":"` + strings.Repeat("x", 1000) + `"}}`
	lines := []string{assistant("2026-11-30T10:00:00Z", 2, 180000, 0, 10, 0, 0)}
	for range tailBytes/len(filler) + 2 {
		lines = append(lines, filler)
	}
	path := writeTranscript(t, lines...)

	r, ok, _ := ReadFile(path)
	if !ok || r.Tokens != 180012 {
		t.Fatalf("Tokens = %d (ok %v), want 180012", r.Tokens, ok)
	}
}

func TestReadFileMissing(t *testing.T) {
	if _, _, err := ReadFile(filepath.Join(t.TempDir(), "none.jsonl")); err == nil {
		t.Fatal("want an error for a missing file")
	}
}

func TestReadFileLineTooLong(t *testing.T) {
	huge := `{"type":"user","usage":"` + strings.Repeat("x", 33<<20) + `"}`
	path := writeTranscript(t, assistant("2026-11-30T10:00:00Z", 2, 180000, 0, 10, 0, 0), huge)

	if _, ok, err := ReadFile(path); ok || err == nil {
		t.Fatalf("ReadFile = %v, %v; want an error rather than the turn before the long line", ok, err)
	}
}

func TestHintFor(t *testing.T) {
	at := time.Date(2026, 11, 30, 23, 30, 0, 0, time.UTC)
	big := Reading{Tokens: 200000, At: at, TTL: time.Hour}

	tests := []struct {
		name      string
		r         Reading
		threshold int
		now       time.Time
		want      Hint
	}{
		{"under the threshold", Reading{Tokens: 149999, At: at, TTL: time.Hour}, 150000, at, HintNone},
		{"off", big, 0, at, HintNone},
		{"warm", big, 150000, at.Add(59 * time.Minute), HintWarm},
		{"cold past midnight", big, 150000, at.Add(time.Hour), HintCold},
	}
	for _, tt := range tests {
		if got := HintFor(tt.r, tt.threshold, tt.now); got != tt.want {
			t.Errorf("%s: HintFor = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestCacheRereadsOnlyAChangedFile(t *testing.T) {
	path := writeTranscript(t, assistant("2026-11-30T10:00:00Z", 2, 1000, 0, 10, 0, 0))
	var c Cache

	r, _, _ := c.Read(path)
	if r.Tokens != 1012 {
		t.Fatalf("Tokens = %d, want 1012", r.Tokens)
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(f, assistant("2026-11-30T10:01:00Z", 2, 5000, 0, 10, 0, 0))
	f.Close()

	r, _, _ = c.Read(path)
	if r.Tokens != 5012 {
		t.Fatalf("after append Tokens = %d, want 5012", r.Tokens)
	}
}

func TestShortTokens(t *testing.T) {
	for n, want := range map[int]string{850: "850", 150000: "150k", 999999: "999k", 1_250_000: "1.2M"} {
		if got := ShortTokens(n); got != want {
			t.Errorf("ShortTokens(%d) = %q, want %q", n, got, want)
		}
	}
}
