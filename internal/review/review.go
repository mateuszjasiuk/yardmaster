// Package review reads what the user read of a branch in nvim's review view
// (the git-review plugin in the user's nvim config): each file ticked there,
// with the id of its content when it was ticked. A tick counts only while the
// file still has that content.
package review

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

// Tick is one file the user ticked as read: the id of its content then.
type Tick struct {
	Blob   string `json:"blob"`
	Commit string `json:"commit"`
	ReadAt string `json:"read_at"`
}

// Counts is how much of a PR's files the user has read in nvim: Read files
// still have the content they were ticked with, Changed ones were ticked but
// changed since. Files counts all of them.
type Counts struct {
	Files   int `json:"files"`
	Read    int `json:"read"`
	Changed int `json:"changed"`
}

// Unread is how many files still need reading: never ticked, or changed since.
func (counts Counts) Unread() int {
	return counts.Files - counts.Read
}

// StateDir is nvim's state folder, where the plugin keeps its ticks:
// $XDG_STATE_HOME/nvim, else ~/.local/state/nvim. NVIM_APPNAME replaces
// "nvim", as it does for nvim itself.
func StateDir() (string, error) {
	app := os.Getenv("NVIM_APPNAME")
	if app == "" {
		app = "nvim"
	}
	if xdg := os.Getenv("XDG_STATE_HOME"); xdg != "" {
		return filepath.Join(xdg, app), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, ".local", "state", app), nil
}

// TicksFile is where the plugin keeps the ticks of branch in the repo whose
// shared git folder is commonDir (`git rev-parse --path-format=absolute
// --git-common-dir`), the same for every worktree. For example
// "/p/allgravy/.git" and branch "lane/sch-1107" give
// <stateDir>/review/allgravy-<first 8 hex of sha256 of commonDir>/lane%sch-1107.json.
func TicksFile(stateDir, commonDir, branch string) string {
	repoName := filepath.Base(filepath.Dir(commonDir))
	sum := sha256.Sum256([]byte(commonDir))
	id := hex.EncodeToString(sum[:])[:8]
	name := strings.ReplaceAll(branch, "/", "%")

	return filepath.Join(stateDir, "review", repoName+"-"+id, name+".json")
}

// ReadTicks reads a ticks file: each ticked file by its path from the repo
// root. found is false when there is no such file, as for a branch never
// opened in the review view.
func ReadTicks(path string) (ticks map[string]Tick, found bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}

	var saved struct {
		Files map[string]Tick `json:"files"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, false, fmt.Errorf("nvim review ticks %s: %w", path, err)
	}

	return saved.Files, true, nil
}

// Count compares a PR's files with the ticks. For example, three files, one
// ticked with its content now and one ticked before a later commit changed
// it, is {Files: 3, Read: 1, Changed: 1}: two still to read.
func Count(files []tracker.PRFile, ticks map[string]Tick) Counts {
	counts := Counts{Files: len(files)}
	for _, file := range files {
		tick, ticked := ticks[file.Path]
		switch {
		case !ticked:
			// Never ticked: still to read, counted by Unread.
		case tick.Blob == file.Blob:
			counts.Read++
		default:
			counts.Changed++
		}
	}

	return counts
}
