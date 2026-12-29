package web

import (
	"errors"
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
	WorktreeID mo.Option[string]
}

// projectReviewTarget validates the project path and optional linked checkout selector.
func projectReviewTarget(key string, worktree *string) (ReviewTarget, error) {
	if strings.TrimSpace(key) == "" {
		return ReviewTarget{}, errors.New("project key must not be blank")
	}
	if worktree != nil && strings.TrimSpace(*worktree) == "" {
		return ReviewTarget{}, errors.New("worktree ID must not be blank")
	}
	return ReviewTarget{
		Kind:       TargetKindProject,
		TaskID:     "",
		SessionID:  mo.None[string](),
		ProjectKey: key,
		WorktreeID: mo.PointerToOption(worktree),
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
	// SessionID identifies the session owning this workspace, if not the task root.
	SessionID mo.Option[string]
	// PhysicalCWD is the resolved absolute directory on the host.
	PhysicalCWD string
	// Root is the detected Git repository root when available.
	Root mo.Option[string]
	// Shared reports whether multiple task members share this workspace.
	Shared bool
	// Branch is the observed branch when the checkout is live and not detached.
	Branch mo.Option[string]
	// SessionCount counts member sessions represented by this row.
	SessionCount int
	// Removed marks a missing physical directory.
	Removed bool
	// Err records any failure encountered while discovering this workspace.
	Err error
}

// Changes includes navigation to other sessions even when the selected checkout is unavailable.
type Changes struct {
	// HostUser is the daemon's OS username when known.
	HostUser        mo.Option[string]
	checkout.Status                                    // Local uncommitted changes.
	ProjectKey      mo.Option[string]                  // Live project associated with the selected checkout.
	GitState        mo.Option[gitops.CheckoutState]    // Branch, index, and comparison state.
	Committed       mo.Option[gitops.CommittedChanges] // Committed changes against the selected base.
	RecentCommits   mo.Option[[]gitops.CommitSummary]  // Bounded recent history when available.
	SelectedCommit  mo.Option[gitops.CommitDetail]     // Details for an explicitly selected commit.
	// Workspaces lists all member workspaces available for review switching.
	Workspaces []ReviewWorkspace
	// RootBranch identifies the task root checkout's current branch when available.
	RootBranch mo.Option[string]
	// RootPath locates the task root checkout, independent of the selected origin.
	RootPath string
	// InitialGitError records an error encountered while reading the initial repository state.
	InitialGitError mo.Option[string]
}

// ReviewDiff preserves both local layers and optionally includes a historical file patch.
type ReviewDiff struct {
	// Version identifies the exact bounded patch projection returned to the caller.
	Version        string
	checkout.Diff                            // Existing local file metadata and patches.
	Committed      mo.Option[string]         // Historical patch, present even when no text preview is possible.
	CommittedLayer mo.Option[checkout.Layer] // Historical change status and line counts.
}
