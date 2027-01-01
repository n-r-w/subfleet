// Package lifecycle coordinates Workbench archive, restore, and deletion.
package lifecycle

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
)

// Service coordinates archive, restore, deletion, and periodic background auto-archiving.
type Service struct {
	store     Store
	execution Execution
	live      Live
	files     Files
	workflows Workflows
	purgers   []MemoryPurger
	terminals Terminals
	// autoArchive owns background inactivity-archiving state and worker coordination.
	autoArchive autoArchiveState
}

var (
	_ web.LifecycleUsecase         = (*Service)(nil)
	_ daemon.AutoArchiveConfigSync = (*Service)(nil)
)

// New constructs the lifecycle use case with background auto-archiving disabled until configured.
func New(
	store Store,
	execution Execution,
	live Live,
	files Files,
	workflows Workflows,
	purgers []MemoryPurger,
	terminals Terminals,
) *Service {
	return &Service{
		store:       store,
		execution:   execution,
		live:        live,
		files:       files,
		workflows:   workflows,
		purgers:     purgers,
		terminals:   terminals,
		autoArchive: newAutoArchiveState(),
	}
}

// ArchiveTask archives a single root, stopping active work only when confirmed.
func (s *Service) ArchiveTask(ctx context.Context, id string, stop bool) ([]string, error) {
	return s.archive(ctx, Selection{
		Task:             id,
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}, stop)
}

// ArchiveProject archives every active root in the project.
func (s *Service) ArchiveProject(ctx context.Context, project string, stop bool) ([]string, error) {
	return s.archive(ctx, Selection{
		Task:             "",
		Project:          project,
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}, stop)
}

// archive separates admission and conditional commit from unrestricted process teardown.
func (s *Service) archive(ctx context.Context, selection Selection, stop bool) ([]string, error) {
	admitted, err := AdmitArchive(ctx, s.store, selection, stop)
	if err != nil {
		return nil, webLifecycleError(err)
	}
	ids, err := drainAndFinalize(ctx, s, admitted, FinalizeArchive)
	if err != nil {
		return nil, webLifecycleError(err)
	}
	if len(ids) != 0 {
		s.live.NotifyTasksChanged(ids)
	}
	return ids, nil
}

// drainAndFinalize keeps the admission guard through unlocked teardown and conditional commit.
func drainAndFinalize[T any](
	ctx context.Context, s *Service, admitted Admission, finalize func(context.Context, Store, Admission) (T, error),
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
	return finalize(ctx, s.store, admitted)
}

// RestoreTask reactivates a single archived root.
func (s *Service) RestoreTask(ctx context.Context, id string) ([]string, error) {
	return s.restore(ctx, Selection{
		Task:             id,
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	})
}

// RestoreProject reactivates every archived root, or only an exact earlier batch.
func (s *Service) RestoreProject(ctx context.Context, key string, ids mo.Option[[]string]) ([]string, error) {
	return s.restore(ctx, Selection{
		Task:             "",
		Project:          key,
		RestoringIDs:     ids,
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	})
}

// restore publishes only committed changes.
func (s *Service) restore(ctx context.Context, selection Selection) ([]string, error) {
	ids, err := s.store.Restore(ctx, selection)
	if err == nil && len(ids) != 0 {
		s.live.NotifyTasksChanged(ids)
	}
	return ids, webLifecycleError(err)
}

// lifecycleRejectionError adds a Web classification without replacing the store diagnostic.
type lifecycleRejectionError struct {
	// source preserves the store rejection and any accompanying failures.
	source error
	// classification tells the Web controller which response to send.
	classification error
}

// Error exposes the complete source diagnostic to the operator.
func (e lifecycleRejectionError) Error() string { return e.source.Error() }

// Unwrap exposes both the original cause and the Web response classification.
func (e lifecycleRejectionError) Unwrap() []error { return []error{e.source, e.classification} }

// webLifecycleError classifies storage rejections for the Web lifecycle contract.
func webLifecycleError(err error) error {
	var classification error
	switch {
	case errors.Is(err, ErrUnknownTask):
		classification = web.ErrUnknownTask
	case errors.Is(err, ErrUnknownProject):
		classification = web.ErrUnknownProject
	case errors.Is(err, ErrArchiveScopeChanged):
		classification = web.ErrArchiveScopeChanged
	default:
		work, ok := errors.AsType[ActiveWorkError](err)
		if !ok {
			return err
		}
		classification = web.ActiveWorkConflictError(work)
	}
	return lifecycleRejectionError{
		source:         err,
		classification: classification,
	}
}

// ReadSummary counts active work and archive membership on one consistent snapshot.
func ReadSummary(ctx context.Context, store Store, key string) (ProjectSummary, error) {
	snap, err := store.ReadProjectSummary(ctx, key)
	if err != nil {
		return ProjectSummary{}, err
	}
	result := ProjectSummary{
		Project:                snap.Project,
		Registered:             snap.Registered,
		ManagedWorktreesCount:  snap.ManagedWorktreesCount,
		ExternalWorktreesCount: snap.ExternalWorktreesCount,
		ActiveCount:            0,
		ArchivedCount:          0,
		Work:                   WorkCounts{},
	}
	for i := range snap.Roots {
		r := &snap.Roots[i]
		if r.Archived {
			result.ArchivedCount++
			continue
		}
		result.ActiveCount++
		work, workErr := classifyRootWork(r)
		if workErr != nil {
			return ProjectSummary{}, workErr
		}
		result.Work.add(work.counts)
	}
	return result, nil
}

// ProjectSummary returns authoritative project counts independent of sidebar filters.
func (s *Service) ProjectSummary(ctx context.Context, key string) (web.LifecycleSummary, error) {
	summary, err := ReadSummary(ctx, s.store, key)
	if err != nil {
		return web.LifecycleSummary{}, webLifecycleError(err)
	}
	return web.LifecycleSummary{
		Project: web.TaskProject{
			Key:            summary.Project.Key,
			Name:           summary.Project.Name,
			Path:           summary.Project.Path,
			IsGit:          summary.Project.IsGit,
			Registered:     summary.Registered,
			MemoryExcluded: summary.Project.MemoryExcluded,
		},
		ActiveCount:            summary.ActiveCount,
		ArchivedCount:          summary.ArchivedCount,
		ActiveWork:             web.ActiveWork(summary.Work),
		Registered:             summary.Registered,
		ManagedWorktreesCount:  summary.ManagedWorktreesCount,
		ExternalWorktreesCount: summary.ExternalWorktreesCount,
	}, nil
}
