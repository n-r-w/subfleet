package status

import (
	"context"
	"errors"
	"fmt"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// errClosing reports that observation ended because the session service is shutting down.
var errClosing = errors.New("session service is shutting down")

// Status reads the authenticated owner's committed view, overlaid with any live fault.
func (s *Service) Status(ctx context.Context, owner, localID string) ([]delegation.View, error) {
	views, err := s.read(ctx, owner, localID, true)
	if err == nil && localID != "" && len(views) == 0 {
		err = delegation.UnknownOwnedSession(localID)
	}
	return views, err
}

// Wait claims the first settled batch and reports inactive targets without waiting for them.
func (s *Service) Wait(
	ctx context.Context,
	owner string,
	req mcp.WaitRequest,
	onProgress func(context.Context, mcp.WaitProgress),
) (mcp.WaitResult, error) {
	ids := lo.Uniq(req.LocalIDs)
	previous := make(map[string]delegation.View, len(ids))
	observation, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()
	var lastInactive []string
	mandatory := true
	for mandatory || s.canObserve(observation) {
		// Subscribe before reading so no settlement between the read and sleep is missed.
		wake := s.live.SubscribeChanges()
		batch, timely, err := s.readWaitBatch(ctx, observation, owner, ids, mandatory)
		if err != nil {
			return mcp.WaitResult{}, err
		}
		if batch == nil {
			break
		}
		snapshot := observeBatch(batch, previous)
		lastInactive = snapshot.inactive
		if snapshot.allInactive() {
			return mcp.WaitResult{
				TimedOut:         false,
				Results:          []delegation.View{},
				InactiveLocalIDs: lastInactive,
			}, nil
		}
		if !timely {
			break
		}
		mandatory = false
		snapshot.reportProgress(observation, onProgress)
		if len(snapshot.candidates) > 0 {
			committed, claimErr := s.claimWaitBatch(ctx, observation, snapshot.candidates)
			switch {
			case errors.Is(claimErr, ErrClaimContended):
				// The batch rolled back; refresh even if the observation deadline passed.
				mandatory = true
				continue
			case claimErr != nil:
				return mcp.WaitResult{}, claimErr
			case committed:
				return mcp.WaitResult{
					TimedOut:         false,
					Results:          snapshot.candidates,
					InactiveLocalIDs: lastInactive,
				}, nil
			}
			break
		}
		select {
		case <-observation.Done():
		case <-s.shutdown:
			return mcp.WaitResult{}, errClosing
		case <-wake:
		}
	}
	if err := ctx.Err(); err != nil {
		return mcp.WaitResult{}, err
	}
	return mcp.WaitResult{
		TimedOut:         true,
		Results:          []delegation.View{},
		InactiveLocalIDs: lastInactive,
	}, nil
}

// readWaitBatch validates ownership even if a mandatory classification outlives the observation window.
func (s *Service) readWaitBatch(
	parent, observation context.Context, owner string, ids []string, mandatory bool,
) ([]delegation.View, bool, error) {
	ctx := observation
	if mandatory {
		ctx = parent
	}
	batch, err := s.readBatch(ctx, owner, ids)
	if parentErr := parent.Err(); parentErr != nil {
		return nil, false, parentErr
	}
	// Only the observation's own deadline is treated as an ordinary timeout.
	if !mandatory && observation.Err() != nil && errors.Is(err, observation.Err()) {
		err = nil
	}
	timely := s.canObserve(observation)
	if !timely && !mandatory {
		batch = nil
	}
	return batch, timely, err
}

// claimWaitBatch commits the batch only if the observation window is still open.
func (s *Service) claimWaitBatch(ctx, observation context.Context, views []delegation.View) (bool, error) {
	claims := make([]DeliveryClaim, 0, len(views))
	for i := range views {
		view := &views[i]
		attempt, ok := view.ResultAttempt.Get()
		if !ok {
			return false, fmt.Errorf("session %s has a result without an owning attempt", view.ID)
		}
		claims = append(claims, DeliveryClaim{
			SessionID: view.ID,
			AttemptID: attempt,
		})
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !s.canObserve(observation) {
		return false, nil
	}
	err := s.claimer.ClaimDeliveries(ctx, claims, s.now())
	return err == nil, err
}

// canObserve checks the clock as well as context cancellation, which can be scheduled later.
func (s *Service) canObserve(ctx context.Context) bool {
	deadline, _ := ctx.Deadline()
	return ctx.Err() == nil && s.now().Before(deadline)
}

// readBatch resolves the requested batch against one owned snapshot.
func (s *Service) readBatch(ctx context.Context, owner string, ids []string) ([]delegation.View, error) {
	views, err := s.read(ctx, owner, "", false)
	if err != nil {
		return nil, err
	}
	return selectBatch(views, ids)
}

// waitSnapshot partitions a batch in the caller's requested order.
type waitSnapshot struct {
	// candidates are settled outcomes that have not been delivered.
	candidates []delegation.View
	// inactive holds local IDs whose settled outcomes were already delivered.
	inactive []string
	// waiting counts targets with work still in progress.
	waiting int
	// changed indicates new committed progress or a live fault.
	changed bool
}

// allInactive reports whether every target already received its outcome.
func (b waitSnapshot) allInactive() bool { return len(b.candidates) == 0 && b.waiting == 0 }

// reportProgress publishes changes before the durable delivery boundary.
func (b waitSnapshot) reportProgress(ctx context.Context, report func(context.Context, mcp.WaitProgress)) {
	if b.changed && report != nil {
		report(ctx, mcp.WaitProgress{
			Settled: len(b.candidates),
			Total:   b.waiting + len(b.candidates),
		})
	}
}

// observeBatch partitions the current batch and tracks changes that affect progress.
func observeBatch(batch []delegation.View, previous map[string]delegation.View) waitSnapshot {
	var result waitSnapshot
	for i := range batch {
		view := &batch[i]
		prior, seen := previous[view.LocalID]
		if !seen || prior.LastSeq != view.LastSeq || prior.Status != view.Status ||
			prior.Outcome != view.Outcome || prior.Delivered != view.Delivered {
			result.changed = true
			previous[view.LocalID] = *view
		}
		switch {
		case view.DeliverableForWait():
			result.candidates = append(result.candidates, *view)
		case view.InactiveForWait():
			result.inactive = append(result.inactive, view.LocalID)
		default:
			result.waiting++
		}
	}
	return result
}

// selectBatch resolves every requested local ID before exposing progress or results.
func selectBatch(views []delegation.View, ids []string) ([]delegation.View, error) {
	owned := make(map[string]delegation.View, len(views))
	for i := range views {
		owned[views[i].LocalID] = views[i]
	}
	batch := make([]delegation.View, 0, len(ids))
	for _, id := range ids {
		view, ok := owned[id]
		if !ok {
			return nil, delegation.UnknownOwnedSession(id)
		}
		batch = append(batch, view)
	}
	return batch, nil
}

// read applies owner-scoped live faults, leaving settled turns authoritative for wait.
func (s *Service) read(
	ctx context.Context, owner, localID string, includeSettledFaults bool,
) ([]delegation.View, error) {
	views, err := s.repo.ReadSessions(ctx, owner, localID)
	if err != nil {
		return nil, err
	}
	for i := range views {
		fault, ok := s.live.WriteFault(views[i].ID)
		current, applied := views[i].CurrentWithFault(mo.TupleToOption(fault, ok), includeSettledFaults)
		if applied {
			current.Failure = fault.Failure
		}
		views[i] = current
	}
	return views, nil
}
