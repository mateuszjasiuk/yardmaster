package state

import (
	"fmt"
	"slices"
)

// Feature is one piece of work split over several worktrees: a manager session
// plans it and starts the other worktrees. Keys are "repo/worktree", and the
// feature's own key is "repo/name", so a feature lives in one repo.
type Feature struct {
	Manager string `json:"manager"`
	Notes   string `json:"notes,omitempty"`
	// Worktrees are the members other than the manager.
	Worktrees []string `json:"worktrees,omitempty"`
	// LinearProject is the name of the Linear project whose issues the
	// overview shows. A feature has one tracker: this or GitHubIssue.
	LinearProject string `json:"linear_project,omitempty"`
	// GitHubIssue is the parent issue whose sub-issues the overview shows,
	// for a repo without Linear.
	GitHubIssue int `json:"github_issue,omitempty"`
	// Timeline is the Mermaid Gantt file the overview draws; "" means
	// timeline.md in Notes.
	Timeline string `json:"timeline,omitempty"`
}

// FeatureChange is what `ym ctl feature set` changes; nil fields stay as they
// are. Setting one tracker clears the other.
type FeatureChange struct {
	Notes         *string `json:"notes,omitempty"`
	LinearProject *string `json:"linear_project,omitempty"`
	GitHubIssue   *int    `json:"github_issue,omitempty"`
	Timeline      *string `json:"timeline,omitempty"`
}

// NewFeature records a feature led by manager. It refuses a name already in use
// and a manager that already belongs to another feature.
func (s *State) NewFeature(key, manager, notes string) error {
	if _, ok := s.Features[key]; ok {
		return fmt.Errorf("feature %s already exists", key)
	}
	if other, ok := s.FeatureOf(manager); ok {
		return fmt.Errorf("%s already belongs to feature %s", manager, other)
	}

	if s.Features == nil {
		s.Features = map[string]*Feature{}
	}
	s.Features[key] = &Feature{Manager: manager, Notes: notes}
	return nil
}

// AddToFeature makes worktree a member of the feature. Adding a member again
// changes nothing; a worktree in another feature is refused.
func (s *State) AddToFeature(key, worktree string) error {
	f, ok := s.Features[key]
	if !ok {
		return fmt.Errorf("no feature %s", key)
	}
	if other, ok := s.FeatureOf(worktree); ok {
		if other == key {
			return nil
		}
		return fmt.Errorf("%s already belongs to feature %s", worktree, other)
	}

	f.Worktrees = append(f.Worktrees, worktree)
	return nil
}

// DropFeature forgets a feature. Its worktrees stay as they are.
func (s *State) DropFeature(key string) error {
	if _, ok := s.Features[key]; !ok {
		return fmt.Errorf("no feature %s", key)
	}
	delete(s.Features, key)
	return nil
}

// SetFeature applies change to the feature key. A negative issue number is
// refused; 0 clears it.
func (s *State) SetFeature(key string, change FeatureChange) error {
	f, ok := s.Features[key]
	if !ok {
		return fmt.Errorf("no feature %s", key)
	}
	if change.LinearProject != nil && change.GitHubIssue != nil && *change.LinearProject != "" && *change.GitHubIssue != 0 {
		return fmt.Errorf("a feature has one tracker: a Linear project or a GitHub issue, not both")
	}
	if change.GitHubIssue != nil && *change.GitHubIssue < 0 {
		return fmt.Errorf("issue number %d is not valid", *change.GitHubIssue)
	}

	if change.Notes != nil {
		f.Notes = *change.Notes
	}
	if change.Timeline != nil {
		f.Timeline = *change.Timeline
	}
	if change.LinearProject != nil {
		f.LinearProject = *change.LinearProject
		if f.LinearProject != "" {
			f.GitHubIssue = 0
		}
	}
	if change.GitHubIssue != nil {
		f.GitHubIssue = *change.GitHubIssue
		if f.GitHubIssue != 0 {
			f.LinearProject = ""
		}
	}

	return nil
}

// RenameFeature moves the feature at oldKey to newKey, with its manager,
// members, notes and links. Both keys are "repo/name" in the same repo.
func (s *State) RenameFeature(oldKey, newKey string) error {
	f, ok := s.Features[oldKey]
	if !ok {
		return fmt.Errorf("no feature %s", oldKey)
	}
	if _, taken := s.Features[newKey]; taken {
		return fmt.Errorf("feature %s already exists", newKey)
	}

	delete(s.Features, oldKey)
	s.Features[newKey] = f

	return nil
}

// FeatureOf returns the key of the feature worktree belongs to, as its manager
// or as a member.
func (s *State) FeatureOf(worktree string) (string, bool) {
	for key, f := range s.Features {
		if f.Manager == worktree || slices.Contains(f.Worktrees, worktree) {
			return key, true
		}
	}
	return "", false
}
