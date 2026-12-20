// Package lifecycle coordinates Workbench archive, restore, and deletion.
package lifecycle

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// Service coordinates archive, restore, and read-only project summaries.
type Service struct {
	store     Store
	execution Execution
	live      Live
	files     Files
	workflows Workflows
}

var _ web.LifecycleUsecase = (*Service)(nil)

// New constructs the lifecycle use case.
func New(store Store, execution Execution, live Live, files Files, workflows Workflows) *Service {
	return &Service{
		store:     store,
		execution: execution,
		live:      live,
		files:     files,
		workflows: workflows,
	}
}

// ArchiveTask archives a single root, stopping active work only when confirmed.
func (s *Service) ArchiveTask(ctx context.Context, id string, stop bool) ([]string, error) {
	return s.archive(ctx, Selection{
		Task:         id,
		Project:      "",
		RestoringIDs: mo.None[[]string](),
	}, stop)
}

// ArchiveProject archives every active root in the project.
func (s *Service) ArchiveProject(ctx context.Context, project string, stop bool) ([]string, error) {
	return s.archive(ctx, Selection{
		Task:         "",
		Project:      project,
		RestoringIDs: mo.None[[]string](),
	}, stop)
}

// archive separates admission and conditional commit from unrestricted process teardown.
func (s *Service) archive(ctx context.Context, selection Selection, stop bool) ([]string, error) {
	admitted, err := s.store.AdmitArchive(ctx, selection, stop)
	if err != nil {
		return nil, err
	}
	ids, err := drainAndFinalize(ctx, s, admitted, s.store.FinalizeArchive)
	if err != nil {
		return nil, err
	}
	if len(ids) != 0 {
		s.live.NotifyTasksChanged(ids)
	}
	return ids, nil
}

// drainAndFinalize keeps the admission guard through unlocked teardown and conditional commit.
func drainAndFinalize[T any](
	ctx context.Context, s *Service, admitted Admission, finalize func(context.Context, Admission) (T, error),
) (_ T, err error) {
	// After admission, settle stops and release guards even if the requester disconnects.
	ctx = context.WithoutCancel(ctx)
	defer func() {
		if err != nil {
			err = errors.Join(err, s.store.Abort(ctx, admitted))
		}
	}()
	if releaseErr := s.execution.ReleaseTasks(ctx, admitted.Members); releaseErr != nil {
		var zero T
		return zero, releaseErr
	}
	return finalize(ctx, admitted)
}

// RestoreTask reactivates a single archived root.
func (s *Service) RestoreTask(ctx context.Context, id string) ([]string, error) {
	return s.restore(ctx, Selection{
		Task:         id,
		Project:      "",
		RestoringIDs: mo.None[[]string](),
	})
}

// RestoreProject reactivates every archived root, or only an exact earlier batch.
func (s *Service) RestoreProject(ctx context.Context, key string, ids mo.Option[[]string]) ([]string, error) {
	return s.restore(ctx, Selection{
		Task:         "",
		Project:      key,
		RestoringIDs: ids,
	})
}

// restore publishes only committed changes.
func (s *Service) restore(ctx context.Context, selection Selection) ([]string, error) {
	ids, err := s.store.Restore(ctx, selection)
	if err == nil && len(ids) != 0 {
		s.live.NotifyTasksChanged(ids)
	}
	return ids, err
}

// ProjectSummary returns authoritative project counts independent of sidebar filters.
func (s *Service) ProjectSummary(ctx context.Context, key string) (web.LifecycleSummary, error) {
	return s.store.ProjectSummary(ctx, key)
}
