package web

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"

	"github.com/n-r-w/subfleet/api/operator/webapi"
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

// GitFetchError preserves the failed invocation and refs still available from the cache.
type GitFetchError struct {
	// Cause is the original Git error including its diagnostics.
	Cause error
	// Cached contains the choices the operator can still use.
	Cached ProjectRefs
}

// Error reports the original Git diagnostic.
func (e *GitFetchError) Error() string { return e.Cause.Error() }

// Unwrap retains the underlying Git error.
func (e *GitFetchError) Unwrap() error { return e.Cause }

// workspaceProblem maps a workspace failure to a structured status and preserves the original message.
func workspaceProblem(err error) (detail webapi.WebWorkspaceError, status int) {
	code, status := workspaceCode(err)
	result := webapi.WebWorkspaceError{
		Code:                  code,
		Error:                 err.Error(),
		ManagedWorktreesCount: nil,
		RunningChats:          nil,
		ActiveSubagents:       nil,
		ModifiedCount:         nil,
		UntrackedCount:        nil,
		DirtySubmodules:       nil,
		IgnoredPresent:        nil,
		NestedCheckoutPath:    nil,
		Occupancy:             nil,
		ExistingProject:       nil,
	}
	switch {
	case errors.Is(err, workspace.ErrProjectHasManagedWorktrees):
		if e, ok := errors.AsType[workspace.ProjectHasManagedWorktreesError](err); ok {
			result.ManagedWorktreesCount = new(apiCount(e.ManagedWorktreesCount))
		}
	case errors.Is(err, workspace.ErrProjectAlreadyExists):
		if e, ok := errors.AsType[*ProjectAlreadyExistsError](err); ok {
			result.ExistingProject = new(mapProject(ProjectSummary{
				Project:        e.Project,
				Registered:     true,
				ActiveChats:    0,
				ArchivedChats:  0,
				ReadyWorktrees: 0,
			}))
		}
	case errors.Is(err, workspace.ErrWorktreeActiveWork):
		if e, ok := errors.AsType[*ActiveWorkError](err); ok {
			result.RunningChats, result.ActiveSubagents = new(
				apiCount(e.RunningChats),
			), new(
				apiCount(e.ActiveSubagents),
			)
		}
	case errors.Is(err, workspace.ErrWorktreeDirty):
		if e, ok := errors.AsType[*DirtyWorktreeError](err); ok {
			result.ModifiedCount, result.UntrackedCount = new(
				apiCount(e.Status.ModifiedCount),
			), new(
				apiCount(e.Status.UntrackedCount),
			)
			result.DirtySubmodules, result.IgnoredPresent = new(e.Status.DirtySubmodules), new(e.Status.IgnoredPresent)
		}
	case errors.Is(err, workspace.ErrBranchAlreadyCheckedOut):
		if e, ok := errors.AsType[*BranchOccupiedError](err); ok {
			result.Occupancy = new(mapOccupancy(e.Occupancy))
		}
	case errors.Is(err, workspace.ErrWorktreeContainsNestedCheckout):
		if e, ok := errors.AsType[*NestedCheckoutError](err); ok {
			result.NestedCheckoutPath = new(e.Path)
		}
	}
	return result, status
}

// workspaceFault defines the wire classification for a workspace rejection.
type workspaceFault struct {
	// cause identifies the underlying classification.
	cause error
	// code is the machine-readable Operator API value.
	code string
	// status is the HTTP status for this error.
	status int
}

// workspaceCode classifies wrapped errors independently of their diagnostic text.
func workspaceCode(err error) (code string, status int) {
	for _, fault := range [...]workspaceFault{
		{workspace.ErrProjectNotFound, "project_not_found", http.StatusNotFound},
		{workspace.ErrProjectAlreadyExists, "project_already_exists", http.StatusConflict},
		{workspace.ErrProjectHasManagedWorktrees, "managed_worktrees_remaining", http.StatusConflict},
		{workspace.ErrProjectDeleting, "project_deleting", http.StatusConflict},
		{workspace.ErrBareRepositoryUnsupported, "bare_repository_unsupported", http.StatusUnprocessableEntity},
		{workspace.ErrNotGitProject, "not_git_project", http.StatusUnprocessableEntity},
		{workspace.ErrWorktreeNotFound, "worktree_not_found", http.StatusNotFound},
		{workspace.ErrWorktreeNotManaged, "worktree_not_managed", http.StatusConflict},
		{workspace.ErrWorktreeNotExternal, "worktree_not_external", http.StatusConflict},
		{workspace.ErrWorktreeBusy, "worktree_busy", http.StatusConflict},
		{workspace.ErrWorktreeLocked, "worktree_locked", http.StatusConflict},
		{workspace.ErrWorktreeActiveWork, "worktree_active_work", http.StatusConflict},
		{workspace.ErrWorktreeDirty, "worktree_dirty", http.StatusConflict},
		{workspace.ErrWorktreeContainsNestedCheckout, "worktree_contains_nested_checkout", http.StatusConflict},
		{workspace.ErrWorktreeStatusRestricted, "worktree_status_restricted", http.StatusConflict},
		{workspace.ErrWorktreeBranchChanged, "worktree_branch_changed", http.StatusConflict},
		{workspace.ErrWorktreeBranchUnmerged, "branch_not_merged", http.StatusConflict},
		{workspace.ErrWorktreeBranchProtected, "branch_protected", http.StatusConflict},
		{workspace.ErrWorktreeOutsideStorageRoot, "worktree_outside_storage_root", http.StatusForbidden},
		{workspace.ErrWorktreeRemoved, "worktree_removed", http.StatusConflict},
		{workspace.ErrBranchAlreadyCheckedOut, "branch_already_checked_out", http.StatusConflict},
		{workspace.ErrBranchAlreadyExists, "branch_already_exists", http.StatusConflict},
		{workspace.ErrLocalBranchExists, "local_branch_exists", http.StatusConflict},
		{workspace.ErrImportNotEligible, "import_not_eligible", http.StatusUnprocessableEntity},
		{workspace.ErrOperationNotFound, "operation_not_found", http.StatusNotFound},
		{workspace.ErrDaemonShuttingDown, "daemon_shutting_down", http.StatusServiceUnavailable},
		{workspace.ErrOperationConflict, "operation_conflict", http.StatusConflict},
		{workspace.ErrInvalidRequest, "invalid_request", http.StatusBadRequest},
		{fs.ErrPermission, "permission_denied", http.StatusForbidden},
		{fs.ErrNotExist, "invalid_path", http.StatusBadRequest},
	} {
		if errors.Is(err, fault.cause) {
			return fault.code, fault.status
		}
	}
	const internal = "internal_error"
	return internal, http.StatusInternalServerError
}
