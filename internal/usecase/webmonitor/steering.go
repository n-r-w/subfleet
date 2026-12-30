package webmonitor

import (
	"context"
	"fmt"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// taskOutgoingCut holds the outgoing metadata included in a task snapshot but not in the live digest.
type taskOutgoingCut struct {
	pendingOrigins   map[int64]PendingOrigin // Immutable Queue creation coordinates.
	steering         SteeringFacts           // Bounded pending-correction projection.
	steeringRevision int64                   // Revision committed with the pending list.
	returned         mo.Option[int64]        // Safe-return proof, if present at the requested anchor.
}

// readTaskOutgoing enriches a history snapshot without changing the metadata path used by the live digest.
func readTaskOutgoing(ctx context.Context, read SessionReadSnapshot, query web.TaskQuery,
	state mo.Option[chat.State],
) (taskOutgoingCut, error) {
	var cut taskOutgoingCut
	if before, ok := query.Page.Before.Get(); ok {
		var err error
		cut.returned, err = read.ReadReturnedAttempt(ctx, query.ID, before)
		if err != nil {
			return taskOutgoingCut{}, err
		}
	}
	current, ok := state.Get()
	if !ok {
		return cut, nil
	}
	cut.steeringRevision = current.Controls.SteeringRevision
	var err error
	cut.steering, err = readSteering(ctx, read, current, 0, web.MaxSteeringPageSize)
	if err == nil && len(current.Queue) != 0 {
		cut.pendingOrigins, err = read.ReadPendingOrigins(ctx, query.ID)
	}
	return cut, err
}

// GetSteering reads the continuation from the same commit as its revision.
func (s *Service) GetSteering(ctx context.Context, query web.SteeringQuery) (web.SteeringPage, error) {
	faults := buildFaultOverrides(s.source.InspectLiveFaults())
	var record TaskRecord
	var page SteeringFacts
	err := s.repo.WithReadSnapshot(ctx, func(read SessionReadSnapshot) error {
		var found bool
		var err error
		record, found, err = read.ReadTask(ctx, TaskRead{
			ID:     query.ID,
			Faults: faults,
		})
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("%w: %q", web.ErrUnknownTask, query.ID)
		}
		page, err = readSteering(ctx, read, record.Task.Chat.OrEmpty(), query.AfterCursor, query.Limit)
		return err
	})
	if err != nil {
		return web.SteeringPage{}, err
	}
	revision := record.Task.Chat.OrEmpty().Controls.SteeringRevision
	applyChatFault(&record.Task, s.source.ChatFaults())
	return projectSteering(record.Task.Chat.OrEmpty(), revision, page), nil
}

// readSteering addresses only the current ordinary attempt and bounds hydrated content independently of callers.
func readSteering(
	ctx context.Context,
	read SessionReadSnapshot,
	state chat.State,
	after int64,
	limit int,
) (SteeringFacts, error) {
	if state.Version.AttemptID == 0 {
		return SteeringFacts{}, nil
	}
	if limit <= 0 {
		limit = web.MaxSteeringPageSize
	}
	return read.ReadSteering(ctx, state.ID, state.Version.AttemptID, after, min(limit, web.MaxSteeringPageSize))
}

// projectSteering uses the same eligibility rules as correction mutations.
func projectSteering(state chat.State, revision int64, page SteeringFacts) web.SteeringPage {
	return web.SteeringPage{
		Items: lo.Map(page.Items, func(fact SteeringFact, _ int) web.SteeringItem {
			return web.SteeringItem{
				Correction:      fact.Correction,
				AdmissionCursor: fact.AdmissionCursor,
				AcceptedAt:      fact.AcceptedAt,
				CanEdit:         fact.Correction.CanEdit(state),
				CanWithdraw:     fact.Correction.CanWithdraw(state),
				Exception:       correctionException(fact.Correction.Disposition, fact.Correction.Diagnostic),
			}
		}),
		Total:    page.Total,
		Revision: revision,
		HasMore:  page.HasMore,
	}
}

// projectPendingOrigins preserves original Queue metadata while leaving current content in chat controls.
func projectPendingOrigins(origins map[int64]PendingOrigin) map[int64]web.PendingOrigin {
	return lo.MapValues(origins, func(v PendingOrigin, _ int64) web.PendingOrigin { return web.PendingOrigin(v) })
}
