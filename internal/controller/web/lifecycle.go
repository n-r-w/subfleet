package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// Validation messages for group-scoped archive deletion query pairing.
const (
	archiveFingerprintRequired   = "scope_fingerprint is required when group filter is set"
	archiveFingerprintUnexpected = "scope_fingerprint requires an active group filter"
)

// ArchiveTask archives a task after optional confirmation to stop active work.
func (s *Service) ArchiveTask(
	ctx context.Context,
	req webapi.ArchiveTaskRequestObject,
) (webapi.ArchiveTaskResponseObject, error) {
	ids, err := s.lifecycle.ArchiveTask(ctx, req.Id, lo.FromPtr(req.Body.StopActive))
	if err == nil {
		return webapi.ArchiveTask200JSONResponse(lifecycleResult(ids, true)), nil
	}
	detail, conflict, status := lifecycleProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.ArchiveTask404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.ArchiveTask409JSONResponse(conflict), nil
	default:
		return webapi.ArchiveTask500JSONResponse(detail), nil
	}
}

// ArchiveProject archives every active task in a canonical project group.
func (s *Service) ArchiveProject(
	ctx context.Context,
	req webapi.ArchiveProjectRequestObject,
) (webapi.ArchiveProjectResponseObject, error) {
	ids, err := s.lifecycle.ArchiveProject(ctx, req.ProjectKey, lo.FromPtr(req.Body.StopActive))
	if err == nil {
		return webapi.ArchiveProject200JSONResponse(lifecycleResult(ids, true)), nil
	}
	detail, conflict, status := lifecycleProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.ArchiveProject404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.ArchiveProject409JSONResponse(conflict), nil
	default:
		return webapi.ArchiveProject500JSONResponse(detail), nil
	}
}

// RestoreTask reactivates an archived task and returns the changed root ID.
func (s *Service) RestoreTask(
	ctx context.Context,
	req webapi.RestoreTaskRequestObject,
) (webapi.RestoreTaskResponseObject, error) {
	ids, err := s.lifecycle.RestoreTask(ctx, req.Id)
	if err == nil {
		return webapi.RestoreTask200JSONResponse(lifecycleResult(ids, false)), nil
	}
	detail, _, status := lifecycleProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.RestoreTask404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.RestoreTask409JSONResponse(detail), nil
	default:
		return webapi.RestoreTask500JSONResponse(detail), nil
	}
}

// RestoreProject reactivates all archived project members or an exact Undo batch.
func (s *Service) RestoreProject(
	ctx context.Context,
	req webapi.RestoreProjectRequestObject,
) (webapi.RestoreProjectResponseObject, error) {
	ids, err := s.lifecycle.RestoreProject(ctx, req.ProjectKey, mo.PointerToOption(req.Body.TaskIds))
	if err == nil {
		return webapi.RestoreProject200JSONResponse(lifecycleResult(ids, false)), nil
	}
	detail, _, status := lifecycleProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.RestoreProject404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.RestoreProject409JSONResponse(detail), nil
	default:
		return webapi.RestoreProject500JSONResponse(detail), nil
	}
}

// GetProjectSummary returns whole-project counts, including tasks outside the current sidebar page.
func (s *Service) GetProjectSummary(
	ctx context.Context,
	req webapi.GetProjectSummaryRequestObject,
) (webapi.GetProjectSummaryResponseObject, error) {
	summary, err := s.lifecycle.ProjectSummary(ctx, req.ProjectKey)
	if err == nil {
		return webapi.GetProjectSummary200JSONResponse{
			Project:                mapTaskProject(summary.Project),
			Registered:             summary.Registered,
			ManagedWorktreesCount:  apiCount(summary.ManagedWorktreesCount),
			ExternalWorktreesCount: apiCount(summary.ExternalWorktreesCount),
			ActiveCount:            summary.ActiveCount,
			ArchivedCount:          summary.ArchivedCount,
			RunningChats:           summary.RunningChats,
			ActiveSubagents:        summary.ActiveSubagents,
			ExternalActiveSessions: summary.ExternalActiveSessions,
		}, nil
	}
	detail, _, status := lifecycleProblem(err)
	if status == http.StatusNotFound {
		return webapi.GetProjectSummary404JSONResponse(detail), nil
	}
	return webapi.GetProjectSummary500JSONResponse(detail), nil
}

// DeleteTask permanently removes a task and its dependent data.
func (s *Service) DeleteTask(
	ctx context.Context,
	req webapi.DeleteTaskRequestObject,
) (webapi.DeleteTaskResponseObject, error) {
	ids, err := s.lifecycle.DeleteTask(ctx, req.Id, lo.FromPtr(req.Params.StopActive))
	if err == nil {
		return webapi.DeleteTask200JSONResponse(deleteResult(ids)), nil
	}
	detail, conflict, status := lifecycleProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.DeleteTask404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.DeleteTask409JSONResponse(conflict), nil
	default:
		return webapi.DeleteTask500JSONResponse(detail), nil
	}
}

// DeleteProject permanently removes tasks in the requested project and archive scope.
func (s *Service) DeleteProject(
	ctx context.Context,
	req webapi.DeleteProjectRequestObject,
) (webapi.DeleteProjectResponseObject, error) {
	scope := lo.FromPtrOr(req.Params.Scope, webapi.All)
	if !scope.Valid() {
		detail, _ := commandError(fmt.Errorf("invalid delete scope %q", scope))
		return webapi.DeleteProject400JSONResponse(detail), nil
	}
	deleted, err := s.lifecycle.DeleteProject(
		ctx,
		req.ProjectKey,
		scope == webapi.Archived,
		lo.FromPtr(req.Params.StopActive),
		lo.FromPtr(req.Params.RequireEmpty),
	)
	if err == nil {
		return webapi.DeleteProject200JSONResponse{
			DeletedIds:     lo.CoalesceSliceOrEmpty(deleted.TaskIDs),
			ProjectDeleted: mo.TupleToOption(true, deleted.Deleted).ToPointer(),
		}, nil
	}
	if errors.Is(err, workspace.ErrProjectHasManagedWorktrees) || errors.Is(err, workspace.ErrProjectDeleting) ||
		errors.Is(err, workspace.ErrProjectMembershipChanged) {
		var response webapi.DeleteProject409JSONResponse
		detail, _ := workspaceProblem(err)
		encodeErr := response.FromWebWorkspaceError(detail)
		return response, encodeErr
	}
	detail, conflict, status := lifecycleProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.DeleteProject404JSONResponse(detail), nil
	case http.StatusConflict:
		var response webapi.DeleteProject409JSONResponse
		encodeErr := response.FromWebActiveWorkConflict(conflict)
		return response, encodeErr
	default:
		return webapi.DeleteProject500JSONResponse(detail), nil
	}
}

// EmptyArchive permanently deletes roots still in the Archive, optionally scoped to project groups.
func (s *Service) EmptyArchive(
	ctx context.Context,
	req webapi.EmptyArchiveRequestObject,
) (webapi.EmptyArchiveResponseObject, error) {
	groups, groupErr := decodeGroupFilter(lo.FromPtr(req.Params.Group))
	if groupErr != nil {
		detail, _ := commandError(groupErr)
		return webapi.EmptyArchive400JSONResponse(detail), nil
	}
	fingerprint := mo.EmptyableToOption(strings.TrimSpace(lo.FromPtr(req.Params.ScopeFingerprint)))
	if groups.Active() && fingerprint.IsNone() {
		detail, _ := commandError(errors.New(archiveFingerprintRequired))
		return webapi.EmptyArchive400JSONResponse(detail), nil
	}
	if !groups.Active() && req.Params.ScopeFingerprint != nil {
		detail, _ := commandError(errors.New(archiveFingerprintUnexpected))
		return webapi.EmptyArchive400JSONResponse(detail), nil
	}
	ids, err := s.lifecycle.EmptyArchive(ctx, groups, fingerprint)
	if err == nil {
		return webapi.EmptyArchive200JSONResponse(deleteResult(ids)), nil
	}
	detail, _, status := lifecycleProblem(err)
	if status == http.StatusConflict {
		return webapi.EmptyArchive409JSONResponse(detail), nil
	}
	return webapi.EmptyArchive500JSONResponse(detail), nil
}

// deleteResult represents a successful no-op as an empty list rather than null.
func deleteResult(ids []string) webapi.WebTaskDeleteResult {
	return webapi.WebTaskDeleteResult{
		DeletedIds:     lo.CoalesceSliceOrEmpty(ids),
		ProjectDeleted: nil,
	}
}

// lifecycleResult keeps an empty changed set distinguishable from a null list on the wire.
func lifecycleResult(ids []string, archived bool) webapi.WebTaskLifecycleResult {
	if ids == nil {
		ids = []string{}
	}
	return webapi.WebTaskLifecycleResult{
		TaskIds:  ids,
		Archived: archived,
	}
}

// lifecycleProblem maps missing roots, ongoing lifecycle exclusion and active work to stable HTTP responses.
func lifecycleProblem(err error) (webapi.WebCommandError, webapi.WebActiveWorkConflict, int) {
	detail, status := commandError(err)
	if errors.Is(err, ErrUnknownTask) || errors.Is(err, ErrUnknownProject) {
		status = http.StatusNotFound
	}
	if errors.Is(err, ErrArchiveScopeChanged) {
		status = http.StatusConflict
	}
	var conflict webapi.WebActiveWorkConflict
	conflict.Error = err.Error()
	if work, ok := errors.AsType[ActiveWorkConflictError](err); ok {
		status = http.StatusConflict
		conflict.RunningChats = work.RunningChats
		conflict.ActiveSubagents = work.ActiveSubagents
		conflict.ExternalActiveSessions = work.ExternalActiveSessions
	}
	return detail, conflict, status
}
