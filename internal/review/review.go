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

	"github.com/mateuszjasiuk/yardmaster/internal/repo"
)

// Tick is one file the user ticked as read: the id of its content then.
type Tick struct {
	Blob   string `json:"blob"`
	Commit string `json:"commit"`
	ReadAt string `json:"read_at"`
}

// File is one file a branch changes: its path from the repo root (the new
// path of a renamed file) and the id of its content at HEAD (a blob id; 40
// zeros for a removed file), as nvim's review view lists it.
type File struct {
	Path string
	Blob string
}

// Counts is how much of a branch's files the user has read in nvim: Read files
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

// Ticks is what the review view saved for a branch: the base it was last
// reviewed against (a branch like "origin/main", or a commit; "" when an older
// plugin didn't save it), and each ticked file by its path from the repo root.
type Ticks struct {
	Base  string          `json:"base"`
	Files map[string]Tick `json:"files"`
}

// ReadTicks reads a ticks file. found is false when there is no such file, as
// for a branch never opened in the review view.
func ReadTicks(path string) (ticks Ticks, found bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Ticks{}, false, nil
	}
	if err != nil {
		return Ticks{}, false, err
	}

	if err := json.Unmarshal(data, &ticks); err != nil {
		return Ticks{}, false, fmt.Errorf("nvim review ticks %s: %w", path, err)
	}

	return ticks, true, nil
}

// Count compares a branch's files with the ticks; no ticks count every file
// as unread. For example, three files, one
// ticked with its content now and one ticked before a later commit changed
// it, is {Files: 3, Read: 1, Changed: 1}: two still to read.
func Count(files []File, ticks map[string]Tick) Counts {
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

// DefaultBase is the branch origin's HEAD points at, e.g. "origin/main": what
// the review view compares with when the branch has no PR.
func DefaultBase(worktree string) (string, error) {
	out, err := repo.Git(worktree, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(out), nil
}

// ChangedFiles lists the files the branch checked out in worktree changes
// since its merge-base with base (e.g. "origin/main"), as the review view
// lists them. Changes not committed yet are not in it, as in the review view.
func ChangedFiles(worktree, base string) ([]File, error) {
	out, err := repo.Git(worktree, "merge-base", base, "HEAD")
	if err != nil {
		return nil, err
	}
	from := strings.TrimSpace(out)

	raw, err := repo.Git(worktree, "-c", "core.quotePath=false", "diff", "--raw", "--no-abbrev", "-M", from, "HEAD")
	if err != nil {
		return nil, err
	}

	return parseRaw(raw), nil
}

// parseRaw reads `git diff --raw` lines: ":<modes> <old id> <new id>
// M<tab>path", or "… R100<tab>old<tab>new" for a rename.
func parseRaw(out string) []File {
	var files []File
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		parts := strings.Split(line, "\t")
		fields := strings.Fields(parts[0])
		if len(parts) < 2 || len(fields) < 4 {
			continue
		}
		files = append(files, File{Path: parts[len(parts)-1], Blob: fields[3]})
	}

	return files
}
