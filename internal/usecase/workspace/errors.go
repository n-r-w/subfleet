package workspace

import "github.com/n-r-w/subfleet/internal/controller/web"

// ProjectAlreadyExistsError is the workspace failure exposed to Workbench.
type ProjectAlreadyExistsError = web.ProjectAlreadyExistsError

// ActiveWorkError is the workspace failure exposed to Workbench.
type ActiveWorkError = web.ActiveWorkError

// DirtyWorktreeError is the workspace failure exposed to Workbench.
type DirtyWorktreeError = web.DirtyWorktreeError

// BranchOccupiedError is the workspace failure exposed to Workbench.
type BranchOccupiedError = web.BranchOccupiedError

// GitFetchError preserves original Git stderr and choices still available from cached refs.
type GitFetchError struct {
	// Cause is the untruncated Git fetch failure.
	Cause error
	// CachedRefs contains the choices available despite the fetch failure.
	CachedRefs ProjectGitRefs
}

// Error preserves the fetch diagnostic.
func (e *GitFetchError) Error() string { return e.Cause.Error() }

// Unwrap exposes the original Git error.
func (e *GitFetchError) Unwrap() error { return e.Cause }

// NestedCheckoutError is the workspace failure exposed to Workbench.
type NestedCheckoutError = web.NestedCheckoutError
