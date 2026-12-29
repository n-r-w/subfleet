package webmonitor

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

var _ web.CheckoutObservationUsecase = (*Service)(nil)

// CheckoutObservation validates the selected member association, then inspects just its working directory.
func (s *Service) CheckoutObservation(
	ctx context.Context,
	id string,
	member mo.Option[string],
) (web.TaskWorktree, error) {
	var row TaskRow
	var registry CheckoutRegistry
	var origin CheckoutOrigin
	err := s.repo.WithReadSnapshot(ctx, func(read SessionReadSnapshot) error {
		task, found, err := read.ReadTask(ctx, TaskRead{
			ID:     id,
			Faults: nil,
		})
		if err != nil {
			return err
		}
		if !found {
			return web.ErrUnknownTask
		}
		row = task.Task
		origin = CheckoutOrigin{
			PhysicalCWD: row.PhysicalCWD,
			WorktreeID:  row.WorktreeID,
		}
		if sessionID, ok := member.Get(); ok {
			selected, memberFound, memberErr := read.ReadSessionWindow(ctx, sessionID)
			if memberErr != nil {
				return memberErr
			}
			if !memberFound || selected.Record.RootOrchestratorID != id {
				return web.ErrUnknownSession
			}
			origin.PhysicalCWD = selected.Record.PhysicalCWD
			if row.PhysicalCWD != origin.PhysicalCWD {
				origin.WorktreeID = mo.None[string]()
			}
		}
		registry, err = read.ReadCheckoutRegistry(ctx, projectid.Key(row.GitCommonDir, row.PhysicalCWD))
		return err
	})
	if err != nil {
		return web.TaskWorktree{}, err
	}
	projection := checkoutProjection{
		projects: make(map[string]workspace.Project),
		observed: make(map[string]workspace.CheckoutInfo),
		index:    workspace.NewCheckoutIndex(registry.Worktrees),
		visible:  nil,
	}
	for i := range registry.Projects {
		project := &registry.Projects[i]
		projection.projects[project.Key] = *project
	}
	observed := workspace.UnavailableCheckout()
	if origin.PhysicalCWD != "" {
		info, inspectErr := s.checkouts.InspectCheckouts(ctx, []string{origin.PhysicalCWD})
		if inspectErr != nil {
			return web.TaskWorktree{}, inspectErr
		}
		observed = info[0]
	}
	projection.observed[origin.PhysicalCWD] = observed
	project, _ := projection.project(&row)
	result, _, _ := projection.taskCheckout(project, origin)
	// A member can review a linked checkout outside the task's original project grouping.
	if member.IsSome() && !result.Removed {
		result.IsLinked = observed.IsLinked
	}
	return result, nil
}
