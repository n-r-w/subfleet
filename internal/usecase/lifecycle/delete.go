package lifecycle

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
)

// DeleteTask permanently removes a root and its history, subject to stop confirmation.
func (s *Service) DeleteTask(ctx context.Context, id string, stopActive bool) ([]string, error) {
	if id == "" {
		return nil, errors.New("missing task ID")
	}
	deleted, err := s.delete(ctx, Selection{
		Task:             id,
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}, false, stopActive, false)
	return deleted.TaskIDs, err
}

// DeleteProject deletes all or only archived roots in the canonical project.
func (s *Service) DeleteProject(
	ctx context.Context,
	projectKey string,
	archivedOnly, stopActive, requireEmpty bool,
) (web.ProjectDeletion, error) {
	if projectKey == "" {
		return web.ProjectDeletion{}, errors.New("missing project key")
	}
	deleted, err := s.delete(ctx, Selection{
		Task:             "",
		Project:          projectKey,
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}, archivedOnly, stopActive, requireEmpty)
	return web.ProjectDeletion{
		TaskIDs: deleted.TaskIDs,
		Deleted: deleted.ProjectDeleted.IsSome(),
	}, err
}

// EmptyArchive permanently deletes roots that are still archived at commit.
func (s *Service) EmptyArchive(
	ctx context.Context,
	groups projectgroup.Filter,
	scopeFingerprint mo.Option[string],
) ([]string, error) {
	deleted, err := s.delete(ctx, Selection{
		Task:             "",
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           groups,
		ScopeFingerprint: scopeFingerprint,
	}, true, false, false)
	return deleted.TaskIDs, err
}

// delete drains the admitted closure, then clears process-local state only after commit.
func (s *Service) delete(
	ctx context.Context,
	selection Selection,
	archivedOnly, stopActive, requireEmpty bool,
) (Deleted, error) {
	admitted, err := AdmitDelete(ctx, s.store, selection, archivedOnly, stopActive, requireEmpty)
	if err != nil {
		return Deleted{}, webLifecycleError(err)
	}
	deleted, err := drainAndFinalize(
		ctx,
		s,
		admitted,
		func(ctx context.Context, store Store, admitted Admission) (Deleted, error) {
			return FinalizeDelete(ctx, store, admitted, archivedOnly)
		},
	)
	if err != nil {
		return Deleted{}, webLifecycleError(err)
	}
	if len(deleted.TaskIDs) != 0 {
		for _, purger := range s.purgers {
			purger.PurgeTasks(context.WithoutCancel(ctx), deleted.TaskIDs)
		}
		s.execution.EvictDeleted(deleted.SessionIDs)
		s.files.RevokeOrigins(deleted.TaskIDs, deleted.SessionIDs)
		s.workflows.ForgetDeleted(deleted.SessionIDs, deleted.RunIDs)
	}
	if projectKey, ok := deleted.ProjectDeleted.Get(); ok {
		s.files.RevokeProject(projectKey)
	}
	if s.terminals != nil && len(deleted.OrphanedDirectories) != 0 {
		s.terminals.CloseDirectories(context.WithoutCancel(ctx), deleted.OrphanedDirectories)
	}
	// Publish last so listeners cannot observe a committed deletion with stale overlays.
	if len(deleted.TaskIDs) != 0 {
		s.live.ForgetTasks(deleted.TaskIDs, deleted.SessionIDs)
	}
	for _, id := range deleted.TaskIDs {
		s.live.NotifyOwnerRemoved(web.MonitorRemoved{
			Kind:       web.MonitorRemovedTask,
			ProjectKey: "",
			WorktreeID: "",
			TaskID:     id,
			SessionID:  "",
		})
	}
	for _, id := range deleted.SessionIDs {
		s.live.NotifyOwnerRemoved(web.MonitorRemoved{
			Kind:       web.MonitorRemovedMember,
			ProjectKey: "",
			WorktreeID: "",
			TaskID:     "",
			SessionID:  id,
		})
	}
	if key, ok := deleted.ProjectDeleted.Get(); ok {
		s.live.NotifyOwnerRemoved(web.MonitorRemoved{
			Kind:       web.MonitorRemovedProject,
			ProjectKey: key,
			WorktreeID: "",
			TaskID:     "",
			SessionID:  "",
		})
		s.live.NotifyWorkspaceChanged()
	}
	return deleted, nil
}
