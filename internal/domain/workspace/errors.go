package workspace

import (
	"errors"
	"fmt"
)

// ProjectAlreadyExistsError carries the registered project for a duplicate Add Project request.
type ProjectAlreadyExistsError struct {
	// Project is the existing registration.
	Project Project
}

// Error reports the conflicting registration.
func (e *ProjectAlreadyExistsError) Error() string {
	return fmt.Sprintf("%s: %q", e.Unwrap(), e.Project.Key)
}

// Unwrap classifies the duplicate registration.
func (*ProjectAlreadyExistsError) Unwrap() error { return ErrProjectAlreadyExists }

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
func (*ActiveWorkError) Unwrap() error { return ErrWorktreeActiveWork }

// DirtyWorktreeError carries the exact preview counts for the dirty-discard confirmation.
type DirtyWorktreeError struct {
	// Status is the checkout's observed working state.
	Status WorktreeGitStatus
}

// Error describes why removal requires explicit discard consent.
func (*DirtyWorktreeError) Error() string { return ErrWorktreeDirty.Error() }

// Unwrap classifies the dirty checkout.
func (*DirtyWorktreeError) Unwrap() error { return ErrWorktreeDirty }

// BranchOccupiedError describes which checkout already holds the selected branch.
type BranchOccupiedError struct {
	// Occupancy contains the raw path and any registry association.
	Occupancy BranchOccupancy
}

// Error reports the conflicting checkout path.
func (e *BranchOccupiedError) Error() string {
	return fmt.Sprintf("%s: %q", e.Unwrap(), e.Occupancy.Path)
}

// Unwrap classifies the occupied branch.
func (*BranchOccupiedError) Unwrap() error { return ErrBranchAlreadyCheckedOut }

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
func (*NestedCheckoutError) Unwrap() error { return ErrWorktreeContainsNestedCheckout }

// ProjectHasManagedWorktreesError reports how many managed worktrees prevent deletion.
type ProjectHasManagedWorktreesError struct {
	// ManagedWorktreesCount counts managed worktrees that still need cleanup.
	ManagedWorktreesCount int
}

// Error reports the deletion conflict.
func (ProjectHasManagedWorktreesError) Error() string { return ErrProjectHasManagedWorktrees.Error() }

// Unwrap classifies the conflict as a project with managed worktrees.
func (ProjectHasManagedWorktreesError) Unwrap() error { return ErrProjectHasManagedWorktrees }

// Workspace errors classify project, checkout, and provisioning outcomes.
var (
	// ErrWorkingDirectoryProtected means the host path policy rejected a directory.
	ErrWorkingDirectoryProtected = errors.New("protected working directory")
	// ErrNoWorkingDirectory means there is no recorded directory.
	ErrNoWorkingDirectory = errors.New("no registered working directory")
	// ErrMissingWorkingDirectory means the recorded directory is unavailable.
	ErrMissingWorkingDirectory = errors.New("working directory is unavailable")
	// ErrStaleCheckout means the live directory or Git identity differs from the recorded checkout.
	ErrStaleCheckout = errors.New("working directory has changed")
	// ErrInvalidRequest indicates that a workspace selection is malformed.
	ErrInvalidRequest = errors.New("invalid workspace request")
	// ErrOperationConflict indicates mismatched reuse of a provisioning operation ID.
	ErrOperationConflict = errors.New("operation identifier already used for a different request")
	// ErrProjectNotFound indicates that project not found.
	ErrProjectNotFound = errors.New("project not found")
	// ErrProjectNotRegistered indicates that an operation requires an explicitly registered project.
	ErrProjectNotRegistered = errors.New("project is not explicitly registered")
	// ErrProjectAlreadyExists indicates that project already exists.
	ErrProjectAlreadyExists = errors.New("project already exists")
	// ErrProjectHasManagedWorktrees indicates that project still has managed worktrees.
	ErrProjectHasManagedWorktrees = errors.New("project still has managed worktrees")
	// ErrProjectDeleting indicates that project deletion is in progress.
	ErrProjectDeleting = errors.New("project deletion is in progress")
	// ErrProjectMembershipChanged means project deletion found roots not covered by the caller's consent.
	ErrProjectMembershipChanged = errors.New("project membership changed during deletion")
	// ErrBareRepositoryUnsupported indicates that bare repositories are unsupported.
	ErrBareRepositoryUnsupported = errors.New("bare repositories are unsupported")
	// ErrMainCheckoutUnknown means Git found the repository but could not locate its main checkout.
	ErrMainCheckoutUnknown = errors.New(
		"cannot determine the main checkout of a separate-git-dir repository from a linked worktree",
	)
	// ErrNotGitProject indicates that project is not a Git repository.
	ErrNotGitProject = errors.New("project is not a Git repository")
	// ErrWorktreeNotFound indicates that worktree not found.
	ErrWorktreeNotFound = errors.New("worktree not found")
	// ErrWorktreeNotManaged indicates that worktree is not managed.
	ErrWorktreeNotManaged = errors.New("worktree is not managed")
	// ErrWorktreeNotExternal indicates that worktree is not external.
	ErrWorktreeNotExternal = errors.New("worktree is not external")
	// ErrWorktreeBusy indicates that worktree has an operation in progress.
	ErrWorktreeBusy = errors.New("worktree has an operation in progress")
	// ErrWorktreeLocked indicates that worktree is locked by Git.
	ErrWorktreeLocked = errors.New("worktree is locked by Git")
	// ErrWorktreeActiveWork indicates that worktree has active work.
	ErrWorktreeActiveWork = errors.New("worktree has active work")
	// ErrWorktreeDirty indicates that worktree has uncommitted changes.
	ErrWorktreeDirty = errors.New("worktree has uncommitted changes")
	// ErrWorktreeContainsNestedCheckout indicates that worktree contains a nested checkout.
	ErrWorktreeContainsNestedCheckout = errors.New("worktree contains a nested checkout")
	// ErrWorktreeStatusRestricted indicates that worktree status prevents removal.
	ErrWorktreeStatusRestricted = errors.New("worktree status prevents removal")
	// ErrWorktreeBranchChanged indicates that worktree branch or head changed.
	ErrWorktreeBranchChanged = errors.New("worktree branch or head changed")
	// ErrWorktreeBranchUnmerged indicates that worktree branch is not merged.
	ErrWorktreeBranchUnmerged = errors.New("worktree branch is not merged")
	// ErrWorktreeBranchProtected indicates that worktree branch is protected.
	ErrWorktreeBranchProtected = errors.New("worktree branch is protected")
	// ErrWorktreeOutsideStorageRoot indicates that worktree is outside the configured storage root.
	ErrWorktreeOutsideStorageRoot = errors.New("worktree is outside the configured storage root")
	// ErrWorktreeRemoved indicates that worktree was removed.
	ErrWorktreeRemoved = errors.New("worktree was removed")
	// ErrBranchTrackingCleanup means the branch ref was deleted but its upstream config still needs attention.
	ErrBranchTrackingCleanup = errors.New("branch tracking cleanup failed")
	// ErrBranchAlreadyCheckedOut indicates that branch is already checked out.
	ErrBranchAlreadyCheckedOut = errors.New("branch is already checked out")
	// ErrBranchAlreadyExists indicates that branch already exists.
	ErrBranchAlreadyExists = errors.New("branch already exists")
	// ErrLocalBranchExists indicates that a local branch of the same name already exists.
	ErrLocalBranchExists = errors.New("a local branch of the same name already exists")
	// ErrImportNotEligible indicates that checkout is not eligible for import.
	ErrImportNotEligible = errors.New("checkout is not eligible for import")
	// ErrOperationNotFound indicates that worktree operation not found.
	ErrOperationNotFound = errors.New("worktree operation not found")
	// ErrGitFetchFailed identifies a failed provisioning fetch whose diagnostics are in the operation output.
	ErrGitFetchFailed = errors.New("git fetch failed; see operation output")
	// ErrDaemonShuttingDown indicates that daemon is shutting down.
	ErrDaemonShuttingDown = errors.New("daemon is shutting down")
)
