package state

import (
	"strconv"
	"time"
)

// PRRead is how far the user has read a PR: up to commit SHA, authored at
// Authored, marked at At. A rebase or a re-sign changes the SHA but keeps the
// authored date, so commits after the mark can still be told apart.
type PRRead struct {
	SHA      string    `json:"sha"`
	Authored time.Time `json:"authored"`
	At       time.Time `json:"at"`
}

// PRReadKey is the key of a PR's read mark: "allgravy#3083", by ym's repo name.
func PRReadKey(repo string, number int) string {
	return repo + "#" + strconv.Itoa(number)
}

// MarkPRRead keeps mark as the read mark of PR number in repo, replacing any
// older one.
func (s *State) MarkPRRead(repo string, number int, mark PRRead) {
	if s.PRReads == nil {
		s.PRReads = map[string]PRRead{}
	}
	s.PRReads[PRReadKey(repo, number)] = mark
}

// UnmarkPRRead forgets the read mark of PR number in repo, and reports whether
// there was one.
func (s *State) UnmarkPRRead(repo string, number int) bool {
	key := PRReadKey(repo, number)
	_, had := s.PRReads[key]
	delete(s.PRReads, key)

	return had
}

// PRReadOf is the read mark of PR number in repo, if the user marked one.
func (s *State) PRReadOf(repo string, number int) (PRRead, bool) {
	mark, ok := s.PRReads[PRReadKey(repo, number)]

	return mark, ok
}
