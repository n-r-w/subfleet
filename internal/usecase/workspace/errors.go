package workspace

import (
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// ProjectAlreadyExistsError carries the registered project for a duplicate Add Project request.
type ProjectAlreadyExistsError struct {
	// Project is the existing registration.
	Project workspace.Project
}

// Error reports the conflicting registration.
func (e *ProjectAlreadyExistsError) Error() string {
	return fmt.Sprintf("%s: %q", e.Unwrap(), e.Project.Key)
}

// Unwrap classifies the duplicate registration.
func (*ProjectAlreadyExistsError) Unwrap() error { return workspace.ErrProjectAlreadyExists }

// ActiveWorkError gives checkout-local counts preventing a removal.
type ActiveWorkError struct {
	// RunningChats counts managed chats with active work.
	RunningChats int
	// ActiveSubagents counts sessions and reservations with active work.
	ActiveSubagents int
}

// Error reports the work preventing removal.
func (e *ActiveWorkError) Error() string {
	return fmt.Sprintf("%s: %d running chats, %d active subagents", e.Unwrap(), e.RunningChats, e.ActiveSubagents)
}

// Unwrap classifies an active-work conflict.
func (*ActiveWorkError) Unwrap() error { return workspace.ErrWorktreeActiveWork }

// DirtyWorktreeError carries the exact preview counts for the dirty-discard confirmation.
type DirtyWorktreeError struct {
	// Status is the checkout's observed working state.
	Status workspace.WorktreeGitStatus
}

// Error describes why removal requires explicit discard consent.
func (*DirtyWorktreeError) Error() string { return workspace.ErrWorktreeDirty.Error() }

// Unwrap classifies the dirty checkout.
func (*DirtyWorktreeError) Unwrap() error { return workspace.ErrWorktreeDirty }

// BranchOccupiedError describes which checkout already holds the selected branch.
type BranchOccupiedError struct {
	// Occupancy contains the raw path and any registry association.
	Occupancy workspace.BranchOccupancy
}

// Error reports the conflicting checkout path.
func (e *BranchOccupiedError) Error() string {
	return fmt.Sprintf("%s: %q", e.Unwrap(), e.Occupancy.Path)
}

// Unwrap classifies the occupied branch.
func (*BranchOccupiedError) Unwrap() error { return workspace.ErrBranchAlreadyCheckedOut }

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

// NestedCheckoutError identifies the checkout that would be affected by parent removal.
type NestedCheckoutError struct {
	// Path is the nested checkout's root directory.
	Path string
}

// Error reports the conflicting checkout path.
func (e *NestedCheckoutError) Error() string {
	return fmt.Sprintf("%s: %q", e.Unwrap(), e.Path)
}

// Unwrap classifies the removal conflict.
func (*NestedCheckoutError) Unwrap() error { return workspace.ErrWorktreeContainsNestedCheckout }
