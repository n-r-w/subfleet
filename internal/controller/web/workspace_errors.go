package web

import (
	"errors"
	"io/fs"
	"net/http"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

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
	case errors.Is(err, workspace.ErrWorktreeActiveWork):
		if e, ok := errors.AsType[*workspace.ActiveWorkError](err); ok {
			result.RunningChats, result.ActiveSubagents = new(
				apiCount(e.RunningChats),
			), new(
				apiCount(e.ActiveSubagents),
			)
		}
	case errors.Is(err, workspace.ErrWorktreeDirty):
		if e, ok := errors.AsType[*workspace.DirtyWorktreeError](err); ok {
			result.ModifiedCount, result.UntrackedCount = new(
				apiCount(e.Status.ModifiedCount),
			), new(
				apiCount(e.Status.UntrackedCount),
			)
			result.DirtySubmodules, result.IgnoredPresent = new(e.Status.DirtySubmodules), new(e.Status.IgnoredPresent)
		}
	case errors.Is(err, workspace.ErrBranchAlreadyCheckedOut):
		if e, ok := errors.AsType[*workspace.BranchOccupiedError](err); ok {
			result.Occupancy = new(mapOccupancy(e.Occupancy))
		}
	case errors.Is(err, workspace.ErrWorktreeContainsNestedCheckout):
		if e, ok := errors.AsType[*workspace.NestedCheckoutError](err); ok {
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

// Workspace wire codes classify Operator API errors independently of their messages.
const (
	workspaceCodeProjectNotFound                = "project_not_found"
	workspaceCodeProjectNotRegistered           = "project_not_registered"
	workspaceCodeProjectGroupNotFound           = "project_group_not_found"
	workspaceCodeProjectAlreadyExists           = "project_already_exists"
	workspaceCodeManagedWorktreesRemaining      = "managed_worktrees_remaining"
	workspaceCodeProjectDeleting                = "project_deleting"
	workspaceCodeProjectMembershipChanged       = "project_membership_changed"
	workspaceCodeBareRepositoryUnsupported      = "bare_repository_unsupported"
	workspaceCodeNotGitProject                  = "not_git_project"
	workspaceCodeWorktreeNotFound               = "worktree_not_found"
	workspaceCodeWorktreeNotManaged             = "worktree_not_managed"
	workspaceCodeWorktreeNotExternal            = "worktree_not_external"
	workspaceCodeWorktreeBusy                   = "worktree_busy"
	workspaceCodeWorktreeLocked                 = "worktree_locked"
	workspaceCodeWorktreeActiveWork             = "worktree_active_work"
	workspaceCodeWorktreeDirty                  = "worktree_dirty"
	workspaceCodeWorktreeContainsNestedCheckout = "worktree_contains_nested_checkout"
	workspaceCodeWorktreeStatusRestricted       = "worktree_status_restricted"
	workspaceCodeWorktreeBranchChanged          = "worktree_branch_changed"
	workspaceCodeBranchNotMerged                = "branch_not_merged"
	workspaceCodeBranchProtected                = "branch_protected"
	workspaceCodeWorktreeOutsideStorageRoot     = "worktree_outside_storage_root"
	workspaceCodeWorktreeRemoved                = "worktree_removed"
	workspaceCodeBranchAlreadyCheckedOut        = "branch_already_checked_out"
	workspaceCodeBranchAlreadyExists            = "branch_already_exists"
	workspaceCodeLocalBranchExists              = "local_branch_exists"
	workspaceCodeProtectedPath                  = "protected_path"
	workspaceCodeMissingDirectory               = "missing_directory"
	workspaceCodeStaleCheckout                  = "stale_checkout"
	workspaceCodeImportNotEligible              = "import_not_eligible"
	workspaceCodeOperationNotFound              = "operation_not_found"
	workspaceCodeDaemonShuttingDown             = "daemon_shutting_down"
	workspaceCodeOperationConflict              = "operation_conflict"
	workspaceCodeInvalidRequest                 = "invalid_request"
	workspaceCodePermissionDenied               = "permission_denied"
	workspaceCodeInvalidPath                    = "invalid_path"
	workspaceCodeInternalError                  = "internal_error"
)

// workspaceCode classifies wrapped errors independently of their diagnostic text.
func workspaceCode(err error) (code string, status int) {
	for _, fault := range [...]workspaceFault{
		{workspace.ErrProjectNotFound, workspaceCodeProjectNotFound, http.StatusNotFound},
		{workspace.ErrProjectNotRegistered, workspaceCodeProjectNotRegistered, http.StatusConflict},
		{projectgroup.ErrNotFound, workspaceCodeProjectGroupNotFound, http.StatusBadRequest},
		{projectgroup.ErrInvalidGroupID, workspaceCodeInvalidRequest, http.StatusBadRequest},
		{workspace.ErrProjectAlreadyExists, workspaceCodeProjectAlreadyExists, http.StatusConflict},
		{workspace.ErrProjectHasManagedWorktrees, workspaceCodeManagedWorktreesRemaining, http.StatusConflict},
		{workspace.ErrProjectDeleting, workspaceCodeProjectDeleting, http.StatusConflict},
		{workspace.ErrProjectMembershipChanged, workspaceCodeProjectMembershipChanged, http.StatusConflict},
		{workspace.ErrGitFetchFailed, string(webapi.GitFetchFailed), http.StatusBadGateway},
		{workspace.ErrBareRepositoryUnsupported, workspaceCodeBareRepositoryUnsupported, http.StatusUnprocessableEntity},
		{workspace.ErrNotGitProject, workspaceCodeNotGitProject, http.StatusUnprocessableEntity},
		{workspace.ErrWorktreeNotFound, workspaceCodeWorktreeNotFound, http.StatusNotFound},
		{workspace.ErrWorktreeNotManaged, workspaceCodeWorktreeNotManaged, http.StatusConflict},
		{workspace.ErrWorktreeNotExternal, workspaceCodeWorktreeNotExternal, http.StatusConflict},
		{workspace.ErrWorktreeBusy, workspaceCodeWorktreeBusy, http.StatusConflict},
		{workspace.ErrWorktreeLocked, workspaceCodeWorktreeLocked, http.StatusConflict},
		{workspace.ErrWorktreeActiveWork, workspaceCodeWorktreeActiveWork, http.StatusConflict},
		{workspace.ErrWorktreeDirty, workspaceCodeWorktreeDirty, http.StatusConflict},
		{workspace.ErrWorktreeContainsNestedCheckout, workspaceCodeWorktreeContainsNestedCheckout, http.StatusConflict},
		{workspace.ErrWorktreeStatusRestricted, workspaceCodeWorktreeStatusRestricted, http.StatusConflict},
		{workspace.ErrWorktreeBranchChanged, workspaceCodeWorktreeBranchChanged, http.StatusConflict},
		{workspace.ErrWorktreeBranchUnmerged, workspaceCodeBranchNotMerged, http.StatusConflict},
		{workspace.ErrWorktreeBranchProtected, workspaceCodeBranchProtected, http.StatusConflict},
		{workspace.ErrWorktreeOutsideStorageRoot, workspaceCodeWorktreeOutsideStorageRoot, http.StatusForbidden},
		{workspace.ErrWorktreeRemoved, workspaceCodeWorktreeRemoved, http.StatusConflict},
		{workspace.ErrBranchAlreadyCheckedOut, workspaceCodeBranchAlreadyCheckedOut, http.StatusConflict},
		{workspace.ErrBranchAlreadyExists, workspaceCodeBranchAlreadyExists, http.StatusConflict},
		{workspace.ErrLocalBranchExists, workspaceCodeLocalBranchExists, http.StatusConflict},
		{workspace.ErrImportNotEligible, workspaceCodeImportNotEligible, http.StatusUnprocessableEntity},
		{workspace.ErrOperationNotFound, workspaceCodeOperationNotFound, http.StatusNotFound},
		{workspace.ErrDaemonShuttingDown, workspaceCodeDaemonShuttingDown, http.StatusServiceUnavailable},
		{workspace.ErrOperationConflict, workspaceCodeOperationConflict, http.StatusConflict},
		{workspace.ErrInvalidRequest, workspaceCodeInvalidRequest, http.StatusBadRequest},
		{workspace.ErrWorkingDirectoryProtected, workspaceCodeProtectedPath, http.StatusForbidden},
		{workspace.ErrMissingWorkingDirectory, workspaceCodeMissingDirectory, http.StatusUnprocessableEntity},
		{workspace.ErrStaleCheckout, workspaceCodeStaleCheckout, http.StatusConflict},
		{fs.ErrPermission, workspaceCodePermissionDenied, http.StatusForbidden},
		{fs.ErrNotExist, workspaceCodeInvalidPath, http.StatusBadRequest},
	} {
		if errors.Is(err, fault.cause) {
			return fault.code, fault.status
		}
	}
	return workspaceCodeInternalError, http.StatusInternalServerError
}
