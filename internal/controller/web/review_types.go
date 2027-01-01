package web

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	checkout "github.com/n-r-w/subfleet/internal/domain/review"
)

// TargetKind identifies the owner of a Workbench directory.
type TargetKind string

// Workbench directory owner kinds.
const (
	TargetKindTask    TargetKind = "task"
	TargetKindProject TargetKind = "project"
)

// ReviewTarget selects a task or registered project checkout.
type ReviewTarget struct {
	// Kind distinguishes task and project checkouts.
	Kind TargetKind
	// TaskID identifies the root task.
	TaskID string
	// SessionID optionally selects a specific session within the task.
	SessionID mo.Option[string]
	// ProjectKey identifies a registered project.
	ProjectKey string
	// WorktreeID selects a registered linked checkout instead of the main directory.
	WorktreeID   mo.Option[string]
	WorktreePath mo.Option[string] // Canonical live checkout selector.
}

// reviewTarget builds a ReviewTarget from a task ID and optional session ID pointer.
func reviewTarget(id string, session *string) ReviewTarget {
	return ReviewTarget{
		Kind:         TargetKindTask,
		TaskID:       id,
		SessionID:    mo.PointerToOption(session),
		ProjectKey:   "",
		WorktreePath: mo.None[string](),
		WorktreeID:   mo.None[string](),
	}
}

// validateSelectors checks declared selectors before conversion.
func validateSelectors(id, path *string) error {
	switch {
	case id != nil && path != nil:
		return errors.New("checkout selectors are mutually exclusive")
	case id != nil && (strings.TrimSpace(*id) == "" || strings.ContainsRune(*id, 0)):
		return errors.New("invalid checkout ID")
	case path != nil && (!filepath.IsAbs(*path) || strings.ContainsRune(*path, 0)):
		return errors.New("invalid worktree path")
	}
	return nil
}

// taskReviewTarget validates the task path and optional session selector.
func taskReviewTarget(id string, session, path *string) (ReviewTarget, error) {
	if strings.TrimSpace(id) == "" {
		return ReviewTarget{}, errors.New("task ID must not be blank")
	}
	if err := validateSelectors(session, path); err != nil {
		return ReviewTarget{}, err
	}
	target := reviewTarget(id, session)
	target.WorktreePath = mo.PointerToOption(path)
	return target, nil
}

// projectReviewTarget validates the project path and optional linked checkout selector.
func projectReviewTarget(key string, worktree, path *string) (ReviewTarget, error) {
	if strings.TrimSpace(key) == "" {
		return ReviewTarget{}, errors.New("project key must not be blank")
	}
	if err := validateSelectors(worktree, path); err != nil {
		return ReviewTarget{}, err
	}
	return ReviewTarget{
		Kind:         TargetKindProject,
		TaskID:       "",
		SessionID:    mo.None[string](),
		ProjectKey:   key,
		WorktreeID:   mo.PointerToOption(worktree),
		WorktreePath: mo.PointerToOption(path),
	}, nil
}

// Mentions contains path suggestions and their reference base.
type Mentions struct {
	BasePath  string        // Verified physical directory for relative references.
	Items     []MentionItem // Matching files and directories.
	Truncated bool          // Results may be incomplete because of the scan budget or result cap.
}

// MentionItem separates the referenced target from the composer navigation prefix.
type MentionItem struct {
	AbsPath string            // Absolute path of the target.
	NavPath mo.Option[string] // Prefix for expanding a directory in the composer.
	Name    string            // Displayed basename.
	Parent  string            // Displayed parent directory, if any.
	Kind    FileEntryKind     // File or directory.
}

// ReviewWorkspace identifies a review location even when discovery failed.
type ReviewWorkspace struct {
	SessionIDs   []string          // Ordered members sharing this checkout.
	WorktreePath mo.Option[string] // Live alternate selector.
	IsMain       mo.Option[bool]   // Known only after successful observation.
	// PhysicalCWD is the resolved absolute directory on the host.
	PhysicalCWD string
	// Root is the detected Git repository root when available.
	Root mo.Option[string]
	// Branch is the observed branch when the checkout is live and not detached.
	Branch mo.Option[string]
	// Removed marks a missing physical directory.
	Removed bool
	// Err records any failure encountered while discovering this workspace.
	Err error
}

// TaskCheckouts contains ordered checkout navigation and root diagnostics.
type TaskCheckouts struct {
	// Workspaces lists all member workspaces available for review switching.
	Workspaces []ReviewWorkspace
	// RootBranch identifies the task root checkout's current branch when available.
	RootBranch mo.Option[string]
	// RootPath locates the task root checkout, independent of the selected origin.
	RootPath        string
	InitialGitError mo.Option[string] // Launch diagnostic.
}

// Changes contains the selected comparison.
type Changes struct {
	// HostUser is the daemon's OS username when known.
	HostUser        mo.Option[string]
	checkout.Status                                    // Local uncommitted changes.
	ProjectKey      mo.Option[string]                  // Live project associated with the selected checkout.
	GitState        mo.Option[gitops.CheckoutState]    // Branch, index, and comparison state.
	Committed       mo.Option[gitops.CommittedChanges] // Committed changes against the selected base.
	RecentCommits   mo.Option[[]gitops.CommitSummary]  // Bounded recent history when available.
	SelectedCommit  mo.Option[gitops.CommitDetail]     // Details for an explicitly selected commit.
	// InitialGitError records an error encountered while reading the initial repository state.
	InitialGitError mo.Option[string]
}

// ReviewDiffSection pairs one neutral comparison section with Web editability eligibility and its save precondition.
type ReviewDiffSection struct {
	// Section holds the neutral comparison facts produced by the Git/review domain.
	Section checkout.ComparisonSection
	// Editable reports whether the working-tree side can be edited and saved via PUT .../diff/file.
	Editable bool
	// ContentHash holds the lowercase hex SHA-256 of the raw working-tree NewContent bytes when Editable is true.
	ContentHash mo.Option[string]
}

// ReviewDiff holds file metadata, layer-exact bounded sections, and optional historical layer stats.
type ReviewDiff struct {
	// File describes the entry metadata and preview classification.
	File checkout.Change
	// Sections holds the bounded comparison sections for the requested layer(s).
	Sections []ReviewDiffSection
	// CommittedLayer holds historical status and line counts for committed or single-commit diffs.
	CommittedLayer mo.Option[checkout.Layer]
}

// SaveDiffFileCommand carries a conditional atomic working-tree save request from DiffView.
type SaveDiffFileCommand struct {
	// Target selects the task/session or project/worktree checkout.
	Target ReviewTarget
	// ExpectedRoot is the checkout root observed by Changes, verified against the live checkout.
	ExpectedRoot string
	// Path is the checkout-relative slash path of the existing regular working-tree file.
	Path string
	// Content holds the exact UTF-8 text to write atomically.
	Content string
	// ExpectedHash is the lowercase hex SHA-256 expected on disk before replacing the file.
	ExpectedHash string
}

// SavedDiffFile reports the verified hash and size written by a working-tree diff save.
type SavedDiffFile struct {
	// ContentHash is the lowercase hex SHA-256 of the exact bytes written to disk.
	ContentHash string
	// Size is the exact byte length written to disk.
	Size int64
}
