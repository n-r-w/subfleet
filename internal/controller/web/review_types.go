package web

import (
	"github.com/samber/mo"

	checkout "github.com/n-r-w/subfleet/internal/domain/review"
)

// ReviewTarget selects a task root or a global session ID inside that task.
type ReviewTarget struct {
	TaskID    string
	SessionID mo.Option[string]
}

// Mentions contains paths relative to the selected physical directory.
type Mentions struct {
	Paths     []string
	Truncated bool
}

// ReviewWorkspace identifies a review location even when discovery failed.
type ReviewWorkspace struct {
	SessionID   mo.Option[string]
	PhysicalCWD string
	Root        mo.Option[string]
	Shared      bool
	Err         error
}

// Changes includes navigation to other sessions even when the selected checkout is unavailable.
type Changes struct {
	checkout.Status
	Workspaces      []ReviewWorkspace
	InitialGitError mo.Option[string]
}
