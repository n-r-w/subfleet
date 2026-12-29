package liveworkspace

import "time"

// gitBatch coalesces all visible projections of one physical checkout into a single reconciliation cycle.
type gitBatch struct {
	// members contains the independently owned interests sharing this Git root.
	members map[*interestState]struct{}
	// timer holds the pending coalescing deadline.
	timer Timer
	// first and last bound quiet delay and cadence for this checkout.
	first time.Time
	last  time.Time
	// serial fences callbacks that have already started when their timer is replaced.
	serial uint64
	// metadata shares verified discovery across independently authorized listeners for this cycle.
	metadata *metadataCycle
}

// attachGitBatch keeps the shared cadence across metadata rebinding of the same checkout.
func (s *Service) attachGitBatch(state *interestState, root string) {
	if state.checkout == root {
		return
	}
	s.detachGitBatch(state)
	batch := s.gitBatches[root]
	if batch == nil {
		batch = &gitBatch{
			members:  make(map[*interestState]struct{}),
			timer:    nil,
			first:    time.Time{},
			last:     time.Time{},
			serial:   0,
			metadata: s.newMetadataCycle(),
		}
		s.gitBatches[root] = batch
	}
	batch.members[state] = struct{}{}
	state.checkout = root
}

// detachGitBatch stops observing a checkout's cadence when its final monitor interest leaves.
func (s *Service) detachGitBatch(state *interestState) {
	root := state.checkout
	batch := s.gitBatches[root]
	if batch == nil {
		return
	}
	state.checkout = ""
	delete(batch.members, state)
	if len(batch.members) == 0 {
		if batch.timer != nil {
			batch.timer.Stop()
		}
		delete(s.gitBatches, root)
	}
}

// queueGitDirty coalesces all worktree hints, with one trailing cycle and no concurrent projection fan-out.
func (s *Service) queueGitDirty(root string) {
	batch := s.gitBatches[root]
	if batch == nil {
		return
	}
	now := s.clock.Now()
	if batch.timer == nil {
		batch.first = now
	} else {
		batch.timer.Stop()
	}
	delay := min(gitQuiet, batch.first.Add(gitMaximum).Sub(now))
	if !batch.last.IsZero() {
		delay = max(delay, batch.last.Add(gitMaximum).Sub(now))
	}
	batch.serial++
	serial := batch.serial
	batch.timer = s.clock.AfterFunc(delay, func() { s.flushGitBatch(root, batch, serial) })
}

// flushGitBatch advances the dirty generation once for every checkout, then wakes its current scopes.
func (s *Service) flushGitBatch(root string, batch *gitBatch, serial uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gitBatches[root] != batch || batch.serial != serial {
		return
	}
	batch.timer, batch.last = nil, s.clock.Now()
	s.scheduler.dirty(root)
	batch.metadata = s.newMetadataCycle()
	for state := range batch.members {
		if state.recheck && state.feed.visible {
			s.recheckBindings(state)
		} else {
			s.update(state, state.item.State, state.item.Reason, state.item.Message)
		}
	}
}
