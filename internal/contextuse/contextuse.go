// Package contextuse reads how big a Claude Code session's context is from its
// transcript, so ym can say when the session has become expensive to talk to:
// every turn sends the whole context again, and a turn after the prompt cache
// expired writes all of it to the cache again.
package contextuse

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// Reading is the session's context as of its last turn.
type Reading struct {
	// Tokens is the context the next turn sends: the last turn's input, cache
	// reads and cache writes, plus its output.
	Tokens int
	// At is when the last turn ended; the prompt cache expires TTL after it.
	At  time.Time
	TTL time.Duration
}

// Hint is what the side panel's mark says about a session.
type Hint int

const (
	// HintNone: the context is under the threshold, or ym can't tell.
	HintNone Hint = iota
	// HintWarm: the context is big and the cache is still warm.
	HintWarm
	// HintCold: the context is big and the cache has expired, so the next turn
	// writes all of it again; clearing now costs nothing extra.
	HintCold
)

// String is the hint's word in `ym ctl list --json`.
func (h Hint) String() string {
	switch h {
	case HintWarm:
		return "warm"
	case HintCold:
		return "cold"
	default:
		return ""
	}
}

// ShortTokens writes a token count short: "850", "210k", "1.2M".
func ShortTokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1000:
		return fmt.Sprintf("%dk", n/1000)
	default:
		return fmt.Sprint(n)
	}
}

// HintFor is the mark for r at now. threshold 0 turns the mark off.
func HintFor(r Reading, threshold int, now time.Time) Hint {
	if threshold <= 0 || r.Tokens < threshold {
		return HintNone
	}
	if now.Sub(r.At) >= r.TTL {
		return HintCold
	}

	return HintWarm
}

const (
	// tailBytes is how much of the transcript's end is read first. The last
	// turn is nearly always in it; when it isn't, the whole file is read.
	tailBytes = 256 << 10
	// defaultTTL is the prompt cache's lifetime when no turn in the part read
	// says which one it wrote: Claude Code's default.
	defaultTTL = 5 * time.Minute
)

// ReadFile reads the context of the transcript at path. ok is false when the
// transcript has no turn yet.
func ReadFile(path string) (r Reading, ok bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return Reading{}, false, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return Reading{}, false, err
	}
	size := info.Size()

	if size > tailBytes {
		r, ok, err = scan(io.NewSectionReader(f, size-tailBytes, tailBytes), true)
		if ok || err != nil {
			return r, ok, err
		}
	}

	return scan(io.NewSectionReader(f, 0, size), false)
}

// line is the part of one transcript line ym reads.
type line struct {
	Type        string    `json:"type"`
	Subtype     string    `json:"subtype"`
	IsSidechain bool      `json:"isSidechain"`
	Timestamp   time.Time `json:"timestamp"`
	Message     struct {
		Model string `json:"model"`
		Usage *struct {
			Input         int `json:"input_tokens"`
			CacheRead     int `json:"cache_read_input_tokens"`
			CacheWrite    int `json:"cache_creation_input_tokens"`
			Output        int `json:"output_tokens"`
			CacheCreation struct {
				FiveMin int `json:"ephemeral_5m_input_tokens"`
				OneHour int `json:"ephemeral_1h_input_tokens"`
			} `json:"cache_creation"`
		} `json:"usage"`
	} `json:"message"`
	CompactMetadata struct {
		PostTokens int `json:"postTokens"`
	} `json:"compactMetadata"`
}

// scan finds the last turn of the main conversation in r. A compact after it
// leaves only the summary in the context. midFile drops the first line, which
// the cut may have split. A line too long to scan is an error rather than an
// old reading.
func scan(r io.Reader, midFile bool) (Reading, bool, error) {
	var (
		last  Reading
		found bool
		ttl   time.Duration
	)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 32<<20)
	if midFile {
		sc.Scan()
	}
	for sc.Scan() {
		b := sc.Bytes()
		// Most lines are neither; skip them before decoding.
		if !bytes.Contains(b, []byte(`"usage"`)) && !bytes.Contains(b, []byte(`"compact_boundary"`)) {
			continue
		}
		var l line
		if json.Unmarshal(b, &l) != nil {
			continue
		}

		switch {
		case l.Type == "system" && l.Subtype == "compact_boundary":
			last, found = Reading{Tokens: l.CompactMetadata.PostTokens, At: l.Timestamp}, true
		case l.Type == "assistant" && !l.IsSidechain && l.Message.Usage != nil && l.Message.Model != "<synthetic>":
			u := l.Message.Usage
			last = Reading{Tokens: u.Input + u.CacheRead + u.CacheWrite + u.Output, At: l.Timestamp}
			found = true
			switch {
			case u.CacheCreation.OneHour > 0:
				ttl = time.Hour
			case u.CacheCreation.FiveMin > 0:
				ttl = 5 * time.Minute
			}
		}
	}
	if err := sc.Err(); err != nil {
		return Reading{}, false, err
	}
	if !found {
		return Reading{}, false, nil
	}

	last.TTL = ttl
	if last.TTL == 0 {
		last.TTL = defaultTTL
	}

	return last, true, nil
}

// Cache keeps the last reading of each transcript and reads a file again only
// when its size or modification time changed. It is safe for concurrent use.
type Cache struct {
	mu      sync.Mutex
	entries map[string]cacheEntry
}

type cacheEntry struct {
	size    int64
	modTime time.Time
	reading Reading
	ok      bool
}

// Read is ReadFile through the cache.
func (c *Cache) Read(path string) (Reading, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Reading{}, false, err
	}

	c.mu.Lock()
	e, hit := c.entries[path]
	c.mu.Unlock()
	if hit && e.size == info.Size() && e.modTime.Equal(info.ModTime()) {
		return e.reading, e.ok, nil
	}

	r, ok, err := ReadFile(path)
	if err != nil {
		return Reading{}, false, err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]cacheEntry{}
	}
	c.entries[path] = cacheEntry{size: info.Size(), modTime: info.ModTime(), reading: r, ok: ok}
	c.mu.Unlock()

	return r, ok, nil
}
