package lifecycle

import (
	"context"
	"errors"
	"fmt"

	"github.com/samber/mo"
)

const (
	// deleteAll covers both active and archived roots of a project.
	deleteAll = "all"
	// deleteArchived restricts deletion to roots still archived at commit.
	deleteArchived = "archived"
)

// DeleteTask permanently removes a root and its history, subject to stop confirmation.
func (s *Service) DeleteTask(ctx context.Context, id string, stopActive bool) ([]string, error) {
	if id == "" {
		return nil, errors.New("missing task ID")
	}
	return s.delete(ctx, Selection{
		Task:         id,
		Project:      "",
		RestoringIDs: mo.None[[]string](),
	}, false, stopActive)
}

// DeleteProject deletes all or only archived roots in the canonical project.
func (s *Service) DeleteProject(ctx context.Context, projectKey, scope string, stopActive bool) ([]string, error) {
	if projectKey == "" {
		return nil, errors.New("missing project key")
	}
	switch scope {
	case "", deleteAll:
		return s.delete(ctx, Selection{
			Task:         "",
			Project:      projectKey,
			RestoringIDs: mo.None[[]string](),
		}, false, stopActive)
	case deleteArchived:
		return s.delete(ctx, Selection{
			Task:         "",
			Project:      projectKey,
			RestoringIDs: mo.None[[]string](),
		}, true, stopActive)
	default:
		return nil, fmt.Errorf("invalid delete scope %q", scope)
	}
}

// EmptyArchive permanently deletes roots that are still archived at commit.
func (s *Service) EmptyArchive(ctx context.Context) ([]string, error) {
	return s.delete(ctx, Selection{}, true, false)
}

// delete drains the admitted closure, then clears process-local state only after commit.
func (s *Service) delete(ctx context.Context, selection Selection, archivedOnly, stopActive bool) ([]string, error) {
	admitted, err := s.store.AdmitDelete(ctx, selection, archivedOnly, stopActive)
	if err != nil {
		return nil, err
	}
	deleted, err := drainAndFinalize(ctx, s, admitted, func(ctx context.Context, admitted Admission) (Deleted, error) {
		return s.store.FinalizeDelete(ctx, admitted, archivedOnly)
	})
	if err != nil {
		return nil, err
	}
	if len(deleted.TaskIDs) != 0 {
		s.execution.EvictDeleted(deleted.SessionIDs)
		s.files.RevokeOrigins(deleted.TaskIDs, deleted.SessionIDs)
		s.workflows.ForgetDeleted(deleted.SessionIDs, deleted.RunIDs)
		// Publish last so listeners cannot observe a committed deletion with stale overlays.
		s.live.ForgetTasks(deleted.TaskIDs, deleted.SessionIDs)
	}
	return deleted.TaskIDs, nil
}
