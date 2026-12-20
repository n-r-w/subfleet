// Package lifecycle coordinates reversible Workbench archive mutations.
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
}

var _ web.LifecycleUsecase = (*Service)(nil)

// New constructs the lifecycle use case.
func New(store Store, execution Execution, live Live) *Service {
	return &Service{
		store:     store,
		execution: execution,
		live:      live,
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
func (s *Service) archive(ctx context.Context, selection Selection, stop bool) (_ []string, err error) {
	admitted, err := s.store.AdmitArchive(ctx, selection, stop)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			err = errors.Join(err, s.store.AbortArchive(context.WithoutCancel(ctx), admitted))
		}
	}()
	// Once admitted, settle all stop records even if the HTTP caller disconnects.
	ctx = context.WithoutCancel(ctx)
	if releaseErr := s.execution.ReleaseTasks(ctx, admitted.Members); releaseErr != nil {
		return nil, releaseErr
	}
	ids, err := s.store.FinalizeArchive(ctx, admitted)
	if err != nil {
		return nil, err
	}
	committed = true
	if len(ids) != 0 {
		s.live.NotifyTasksChanged(ids)
	}
	return ids, nil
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
