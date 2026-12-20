package execution

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
)

// ReleaseTasks drains a frozen lifecycle admission and waits for all known handles to close.
func (s *Service) ReleaseTasks(ctx context.Context, nodes []branch.Node) error {
	if err := s.enterChat(); err != nil {
		return err
	}
	defer s.actors.Done()
	var group sync.WaitGroup
	failures := make([]error, len(nodes))
	for i, n := range nodes {
		if n.Owner != "" && !n.Active && !s.hasResident(n.ID) {
			continue
		}
		group.Go(func() { failures[i] = s.releaseTaskMember(ctx, n) })
	}
	group.Wait()
	return errors.Join(failures...)
}

// EvictDeleted retires drained actors and settles their mailboxes before observations are cleared.
func (s *Service) EvictDeleted(sessionIDs []string) {
	if len(sessionIDs) == 0 {
		return
	}
	var retired []<-chan struct{}
	s.mu.Lock()
	// Make any in-flight registry lookup re-read storage before installing a cold actor.
	s.signalRegistryLocked()
	for _, id := range sessionIDs {
		if a := s.resident[id]; a != nil {
			a.deleted = true
			if a.cancelLoad != nil {
				a.cancelLoad()
			}
			select {
			case a.wake <- struct{}{}:
			default:
			}
			retired = append(retired, a.done)
		}
	}
	s.mu.Unlock()
	for _, done := range retired {
		<-done
	}
}

// hasResident checks for handles that may not be represented by a persisted runtime.
func (s *Service) hasResident(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resident[id] != nil
}

// releaseTaskMember uses ordinary stop settlement, forcing only managed handle retention off.
func (s *Service) releaseTaskMember(ctx context.Context, n branch.Node) error {
	var result branch.Result
	var err error
	switch {
	case n.Owner == "":
		err = s.stopManaged(ctx, n, &result, true)
	case n.Preparing:
		s.cancelPreparation(n.ID)
		result.Disposition = branch.Stopped
		result.StoppedBy = mo.Some(branch.User)
	default:
		err = s.stopDelegated(ctx, n, &result, lifecycleStopCommand)
		if err == nil && result.Retained {
			err = errors.New("delegated session retained its runtime")
		}
	}
	if err != nil {
		result.Disposition = branch.Failed
		result.Diagnostic = mo.Some(err.Error())
	}
	if finishErr := s.managed.services.Stops.FinishMember(ctx, n, result); finishErr != nil {
		err = errors.Join(err, finishErr)
	}
	s.managedNotify(n.ID)
	if err != nil {
		return fmt.Errorf("release %s: %w", n.ID, err)
	}
	return nil
}
