package tui

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mateuszjasiuk/yardmaster/internal/repo"
	"github.com/mateuszjasiuk/yardmaster/internal/review"
	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

// prFilesAtHead is a PR's files as they were at head, its newest commit.
type prFilesAtHead struct {
	head  string
	files []tracker.PRFile
}

// nvimReadsFetched is what a fetch learned of the user's reading in nvim:
// counts per PR, the files it compared with, and why some PR has no count.
type nvimReadsFetched struct {
	counts  map[int]review.Counts
	files   map[int]prFilesAtHead
	problem string
}

// fetchNvimReads counts, for each PR whose branch was opened in nvim's review
// view, the files read there. A PR whose head hasn't moved since the last
// fetch reuses its files; others ask GitHub. One PR that fails leaves only
// its own count out, and the first failure is kept to show. It runs git and
// gh, so it stays off the UI loop.
func fetchNvimReads(fetch featureFetch, prs map[int]tracker.PR) nvimReadsFetched {
	fetched := nvimReadsFetched{counts: map[int]review.Counts{}, files: map[int]prFilesAtHead{}}
	stateDir, err := review.StateDir()
	if err != nil {
		fetched.problem = "nvim reads: " + err.Error()
		return fetched
	}
	commonDir, err := gitCommonDir(fetch.dir)
	if err != nil {
		fetched.problem = "nvim reads: " + err.Error()
		return fetched
	}

	filesOf := func(number int) ([]tracker.PRFile, error) { return tracker.PRFiles(fetch.dir, number) }
	// In number order, so the problem shown is the same PR's on every fetch.
	for _, number := range slices.Sorted(maps.Keys(prs)) {
		pr := prs[number]
		// The PR's own branch, or the branch the plugin reviews someone
		// else's PR on.
		ticksPaths := []string{
			review.TicksFile(stateDir, commonDir, pr.Branch),
			review.TicksFile(stateDir, commonDir, fmt.Sprintf("review-pr-%d", number)),
		}
		counts, files, err := nvimReadsOf(pr, ticksPaths, fetch.prFiles[number], filesOf)
		if err != nil && fetched.problem == "" {
			fetched.problem = fmt.Sprintf("nvim reads of #%d: %s", number, err)
		}
		if err != nil || files.head == "" {
			continue
		}
		fetched.counts[number], fetched.files[number] = counts, files
	}

	return fetched
}

// nvimReadsOf counts what the user read of pr in nvim, from the first of
// ticksPaths that exists. known is the PR's files from the last fetch; filesOf asks GitHub
// for them when the head moved. A PR without a ticks file, or whose head isn't
// known, gives an empty files.head: nothing to count.
func nvimReadsOf(pr tracker.PR, ticksPaths []string, known prFilesAtHead, filesOf func(int) ([]tracker.PRFile, error)) (review.Counts, prFilesAtHead, error) {
	if pr.Head == "" {
		return review.Counts{}, prFilesAtHead{}, nil
	}
	ticks, found, err := firstTicks(ticksPaths)
	if err != nil || !found {
		return review.Counts{}, prFilesAtHead{}, err
	}

	files := known
	if files.head != pr.Head {
		fetched, err := filesOf(pr.Number)
		if err != nil {
			return review.Counts{}, prFilesAtHead{}, err
		}
		files = prFilesAtHead{head: pr.Head, files: fetched}
	}

	return review.Count(files.files, ticks), files, nil
}

// gitCommonDir is the repo's shared git folder as an absolute path, the
// same for every worktree. The plugin hashes it without git's newline.
func gitCommonDir(dir string) (string, error) {
	out, err := repo.Git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(out), nil
}

// firstTicks reads the first of paths that exists; found is false when none
// does.
func firstTicks(paths []string) (map[string]review.Tick, bool, error) {
	for _, path := range paths {
		ticks, found, err := review.ReadTicks(path)
		if err != nil || found {
			return ticks, found, err
		}
	}

	return nil, false, nil
}
