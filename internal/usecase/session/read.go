package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// Status reads the authenticated owner's committed view, overlaid with any live fault.
func (s *Service) Status(ctx context.Context, credentials mcp.Credentials, localID string) ([]state.View, error) {
	owner, _, err := s.owner(ctx, credentials)
	if err != nil {
		return nil, err
	}
	views, err := s.read(ctx, owner, localID, true)
	if err == nil && localID != "" && len(views) == 0 {
		err = unknownSession(localID)
	}
	return views, err
}

// Wait subscribes before each read so a commit cannot be lost between reading and sleeping.
func (s *Service) Wait(
	ctx context.Context,
	req mcp.WaitRequest,
	onProgress func(context.Context, mcp.WaitProgress),
) (mcp.WaitResult, error) {
	owner, _, ownerErr := s.owner(ctx, req.Credentials)
	if ownerErr != nil {
		return mcp.WaitResult{}, ownerErr
	}
	ids := lo.Uniq(req.LocalIDs)
	previous := make(map[string]state.View, len(ids))
	observation, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()
	last := mcp.WaitResult{
		TimedOut: true,
		Results:  make([]state.View, 0, len(ids)),
	}
	for canObserve(observation) {
		wake := s.subscribe()
		batch, timely, readErr := s.readWaitBatch(ctx, observation, owner, ids)
		if readErr != nil {
			return mcp.WaitResult{}, readErr
		}
		if !timely {
			break
		}
		results, changed := observeBatch(batch, previous)
		last.Results = results
		if changed && onProgress != nil {
			onProgress(observation, mcp.WaitProgress{
				Settled: len(results),
				Total:   len(ids),
			})
		}
		if parentErr := ctx.Err(); parentErr != nil {
			return mcp.WaitResult{}, parentErr
		}
		if len(results) == len(ids) || (req.Any && len(results) > 0) {
			return mcp.WaitResult{
				TimedOut: false,
				Results:  results,
			}, nil
		}
		select {
		case <-observation.Done():
		case <-s.shutdown:
			return mcp.WaitResult{}, errClosing
		case <-wake:
		}
	}
	if parentErr := ctx.Err(); parentErr != nil {
		return mcp.WaitResult{}, parentErr
	}
	return last, nil
}

// readWaitBatch classifies one read without accepting data first observed after the cutoff.
func (s *Service) readWaitBatch(
	parent, observation context.Context,
	owner string,
	ids []string,
) ([]state.View, bool, error) {
	batch, err := s.readBatch(observation, owner, ids)
	if parentErr := parent.Err(); parentErr != nil {
		return nil, false, parentErr
	}
	if err != nil {
		if observation.Err() == context.DeadlineExceeded && errors.Is(err, context.DeadlineExceeded) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return batch, canObserve(observation), nil
}

// canObserve checks the clock as well as context cancellation, which can be scheduled later.
func canObserve(ctx context.Context) bool {
	deadline, _ := ctx.Deadline()
	return ctx.Err() == nil && time.Now().Before(deadline)
}

// readBatch resolves the requested batch against one owned snapshot.
func (s *Service) readBatch(ctx context.Context, owner string, ids []string) ([]state.View, error) {
	views, err := s.read(ctx, owner, "", false)
	if err != nil {
		return nil, err
	}
	return selectBatch(views, ids)
}

// observeBatch returns settled views and records whether the batch has new committed progress or a live fault.
func observeBatch(batch []state.View, previous map[string]state.View) ([]state.View, bool) {
	results := make([]state.View, 0, len(batch))
	changed := false
	for i := range batch {
		view := &batch[i]
		// Reads rebuild failure causes, and a live fault can settle a turn without advancing LastSeq.
		prior, seen := previous[view.LocalID]
		if !seen || prior.LastSeq != view.LastSeq || prior.Status != view.Status || prior.Outcome != view.Outcome {
			changed = true
			previous[view.LocalID] = *view
		}
		if view.Outcome.IsSome() {
			results = append(results, *view)
		}
	}
	return results, changed
}

// selectBatch resolves every requested local ID before exposing progress or results.
func selectBatch(views []state.View, ids []string) ([]state.View, error) {
	owned := make(map[string]state.View, len(views))
	for i := range views {
		owned[views[i].LocalID] = views[i]
	}
	batch := make([]state.View, 0, len(ids))
	for _, id := range ids {
		view, ok := owned[id]
		if !ok {
			return nil, unknownSession(id)
		}
		batch = append(batch, view)
	}
	return batch, nil
}

// unknownSession does not distinguish an absent ID from an ID owned by someone else.
func unknownSession(id string) error {
	return mcp.UnknownSession.WithCause(fmt.Errorf("unknown owned session %q", id))
}

// read applies owner-scoped live faults, leaving settled turns authoritative for wait.
func (s *Service) read(ctx context.Context, owner, localID string, includeSettledFaults bool) ([]state.View, error) {
	views, err := s.repo.ReadSessions(ctx, owner, localID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range views {
		view := &views[i]
		fault, ok := s.faults[view.ID]
		// A later fault cannot settle an older snapshot; the subscribed wake lets wait reread it.
		if ok && (includeSettledFaults || (view.Outcome.IsNone() && view.LastSeq == fault.LastSeq)) {
			*view = fault
		}
	}
	return views, nil
}

// subscribe registers a read against the next committed-state change.
func (s *Service) subscribe() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wake
}

// notify broadcasts a committed-state change without blocking the actor.
func (s *Service) notify(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.faults, id)
	s.broadcastLocked()
	s.signalHistoryLocked(id)
}

// publishFault broadcasts an active write fault at its last committed history boundary.
func (s *Service) publishFault(view state.View) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults[view.ID] = view
	s.broadcastLocked()
}

// broadcastLocked wakes all current subscribers while holding the manager lock.
func (s *Service) broadcastLocked() {
	close(s.wake)
	s.wake = make(chan struct{})
}
