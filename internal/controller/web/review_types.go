package web

import (
	"github.com/samber/mo"

	checkout "github.com/n-r-w/subfleet/internal/domain/review"
)

// ReviewTarget selects a task root or a global session ID inside that task.
type ReviewTarget struct {
	// TaskID identifies the root task.
	TaskID string
	// SessionID optionally selects a specific session within the task.
	SessionID mo.Option[string]
}

// Mentions contains paths relative to the selected physical directory.
type Mentions struct {
	// Paths holds matching workspace-relative file paths.
	Paths []string
	// Truncated reports whether additional matches were omitted.
	Truncated bool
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
	// Err records any failure encountered while discovering this workspace.
	Err error
}

// Changes includes navigation to other sessions even when the selected checkout is unavailable.
type Changes struct {
	checkout.Status
	// Workspaces lists all member workspaces available for review switching.
	Workspaces []ReviewWorkspace
	// InitialGitError records an error encountered while reading the initial repository state.
	InitialGitError mo.Option[string]
}
