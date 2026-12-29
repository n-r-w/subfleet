package liveworkspace

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// Change batching windows differ for Files membership and more expensive Git projections.
const (
	fileQuiet       = 100 * time.Millisecond
	fileMaximum     = 400 * time.Millisecond
	gitQuiet        = 500 * time.Millisecond
	gitMaximum      = 2 * time.Second
	retryMultiplier = 2
	maxRetry        = time.Minute
)

// Scoped failure reasons distinguish policy failures, partial coverage and lost grants.
const (
	reasonTarget        = "target_unavailable"
	reasonCoverage      = "coverage_unavailable"
	reasonLoss          = "watch_loss"
	reasonGrant         = "grant_invalid"
	expiredGrantMessage = "file grant expired"
)

// interestState carries one owner's aggregate coverage and bounded pending update.
type interestState struct {
	feed *feed
	// interest is the unchanged selector for this logical key.
	interest web.MonitorInterest
	// item is the current public state of the key.
	item web.MonitorItem
	// pending reports whether the feed must deliver item.
	pending bool
	// native tracks independently reconciled physical bindings.
	native map[string]*registration
	// expires stops observation when the independent grant lifetime ends.
	expires Timer
	// batch is the active coalescing timer.
	batch Timer
	// batchStart bounds trailing-edge delay under sustained writes.
	batchStart time.Time
	// batchSerial fences callbacks from stopped timers.
	batchSerial uint64
	// checkout is the verified Git root for scheduler invalidation.
	checkout string
	// recheck remembers control changes until metadata can be safely rebuilt.
	recheck bool
	// recheckCancel ends obsolete metadata discovery.
	recheckCancel context.CancelFunc
	// resolveRetry and resolveDelay hold backoff for reauthorizing a failed target.
	resolveRetry Timer
	resolveDelay time.Duration
	// warning prevents recovered loss from being silently overwritten before feed delivery.
	warning mo.Option[web.MonitorItem]
	// grantOwner identifies linked checkout revocation for token-only demand.
	grantOwner mo.Option[GrantOwner]
}

// newInterest creates the state published while authorization and registration are pending.
func newInterest(f *feed, v web.MonitorInterest) *interestState {
	return &interestState{
		feed:     f,
		interest: v,
		item: web.MonitorItem{
			Key:     v.Key,
			State:   web.MonitorStarting,
			Dirty:   false,
			Reason:  "",
			Message: "",
		},
		pending:       true,
		native:        nil,
		expires:       nil,
		batch:         nil,
		batchStart:    time.Time{},
		batchSerial:   0,
		checkout:      "",
		recheck:       false,
		recheckCancel: nil,
		resolveRetry:  nil,
		resolveDelay:  0,
		warning:       mo.None[web.MonitorItem](),
		grantOwner:    mo.None[GrantOwner](),
	}
}

// registration retains the original target so failed branches can retry at the same generation.
type registration struct {
	// target is the immutable native observation request.
	target WatchTarget
	// status records the most recent registration state.
	status WatchSignalKind
	// hint applies the owning projection's pure path classification.
	hint func(string) BindingHint
	// cause preserves the error associated with failed coverage.
	cause error
	// partial reports an unresolved subtree rather than an unavailable root.
	partial bool
	// retry wakes failed coverage using bounded backoff.
	retry Timer
	// delay is the last scheduled backoff delay.
	delay time.Duration
}

// install admits targets outside the registration lock and drops superseded results.
func (s *Service) install(ctx context.Context, states []*interestState) {
	for _, state := range states {
		if ctx.Err() != nil {
			return
		}
		bindings, err := s.resolve(ctx, state.interest)
		s.mu.Lock()
		if ctx.Err() == nil && state.feed.interests[state.interest.Key] == state && !state.feed.closed &&
			state.feed.visible && state.item.Reason != reasonGrant {
			if err != nil {
				s.resolutionFailed(state, err)
			} else {
				s.register(state, bindings)
			}
		}
		s.mu.Unlock()
	}
}

// register submits authorized bindings without making native I/O part of demand admission.
func (s *Service) register(state *interestState, bindings []WatchBinding) {
	state.resolveDelay = 0
	old := state.native
	state.native = make(map[string]*registration, len(bindings))
	if len(bindings) != 0 && (state.interest.Kind == web.MonitorGit || state.interest.Kind == web.MonitorRow) {
		s.attachGitBatch(state, bindings[0].Path)
	}
	for _, binding := range bindings {
		previous := matchingRegistration(old, binding)
		if previous != nil {
			delete(old, previous.target.ID)
			if previous.target.SkipDir == nil && binding.SkipDir == nil {
				state.native[previous.target.ID] = previous
				continue
			}
			if previous.retry != nil {
				previous.retry.Stop()
			}
		}
		target := s.watchTarget(binding, previous)
		r := &registration{
			target:  target,
			status:  0,
			hint:    binding.Hint,
			cause:   nil,
			partial: false,
			retry:   nil,
			delay:   0,
		}
		state.native[target.ID], s.watches[target.ID] = r, state
		if err := s.watcher.Apply(target); err != nil {
			slog.DebugContext(context.Background(), "apply native workspace watch", "error", err)
			r.status, r.cause = WatchUnavailable, err
			s.scheduleRetry(r)
		}
		if !binding.Expires.IsZero() {
			state.grantOwner = binding.GrantOwner
			state.expires = s.clock.AfterFunc(binding.Expires.Sub(s.clock.Now()), func() { s.expireGrant(state) })
		}
	}
	for _, r := range old {
		s.retire(r)
	}
	s.refreshCoverage(state)
}

// matchingRegistration retains healthy controls while a Git pruning policy is being refreshed.
func matchingRegistration(old map[string]*registration, binding WatchBinding) *registration {
	for _, r := range old {
		if r.target.Path == binding.Path && r.target.Mode == binding.Mode {
			return r
		}
	}
	return nil
}

// watchTarget fences old deliveries when the scope or policy of a registration is replaced.
func (s *Service) watchTarget(binding WatchBinding, previous *registration) WatchTarget {
	if previous != nil {
		return WatchTarget{
			ID:         previous.target.ID,
			Generation: previous.target.Generation + 1,
			Mode:       binding.Mode,
			Path:       binding.Path,
			SkipDir:    binding.SkipDir,
		}
	}
	s.nextID++
	return WatchTarget{
		ID:         strconv.FormatUint(s.nextID, 10),
		Generation: 1,
		Mode:       binding.Mode,
		Path:       binding.Path,
		SkipDir:    binding.SkipDir,
	}
}

// release immediately retires all pending work and native bindings for the interest.
func (s *Service) release(state *interestState) {
	state.pauseResolution()
	if state.expires != nil {
		state.expires.Stop()
	}
	if state.batch != nil {
		state.batch.Stop()
		state.batchSerial++
		state.batch = nil
	}
	s.detachGitBatch(state)
	s.releaseRegistrations(state)
}

// releaseRegistrations retires native targets while permitting Git metadata to rebind at the same cadence.
func (s *Service) releaseRegistrations(state *interestState) {
	for _, r := range state.native {
		s.retire(r)
	}
	clear(state.native)
}

// retire removes one obsolete native claim without disturbing independent interest registrations.
func (s *Service) retire(r *registration) {
	if r.retry != nil {
		r.retry.Stop()
	}
	delete(s.watches, r.target.ID)
	s.watcher.Release(r.target.ID)
	select {
	case s.capacityWake <- struct{}{}:
	default:
	}
}

// expireGrant joins the monitored worker lifetime before checking whether the lease was extended by a user read.
func (s *Service) expireGrant(state *interestState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state.feed.closed || state.feed.interests[state.interest.Key] != state || state.item.Reason == reasonGrant {
		return
	}
	if !state.feed.visible {
		s.rememberGrantLease(state)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	state.recheckCancel = cancel
	s.workers.Go(func() {
		defer cancel()
		s.refreshGrantDeadline(ctx, state)
	})
}

// rememberGrantLease keeps only cache ownership and expiry for hidden token interests.
func (s *Service) rememberGrantLease(state *interestState) {
	if s.grants != nil {
		if lease, ok := s.grants.LookupGrantLease(state.interest.Token); ok {
			state.grantOwner = lease.Owner
			state.expires = s.clock.AfterFunc(lease.Expires.Sub(s.clock.Now()), func() { s.expireGrant(state) })
			return
		}
	}
	s.release(state)
	s.update(state, web.MonitorUnavailable, reasonGrant, expiredGrantMessage)
}

// refreshGrantDeadline retains renewed grants and signals true expiration without altering the underlying lease.
func (s *Service) refreshGrantDeadline(ctx context.Context, state *interestState) {
	binding, err := s.grants.ResolveGrantWatch(ctx, state.interest.Token)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	state.recheckCancel = nil
	if remaining := binding.Expires.Sub(s.clock.Now()); err == nil && remaining > 0 {
		state.expires = s.clock.AfterFunc(remaining, func() { s.expireGrant(state) })
		return
	}
	s.release(state)
	s.update(state, web.MonitorUnavailable, reasonGrant, expiredGrantMessage)
}

// readSignals routes watcher outcomes without tying native progress to a browser writer.
func (s *Service) readSignals() {
	defer close(s.done)
	var git, removed, grants <-chan struct{}
	if s.hints != nil {
		git = s.hints.GitHintWake()
	}
	if s.removals != nil {
		removed = s.removals.RemovalWake()
	}
	if s.grantChanges != nil {
		grants = s.grantChanges.GrantWake()
	}
	for {
		select {
		case <-s.stopped:
			return
		case <-s.capacityWake:
			s.retryFreedCapacity()
		case <-git:
			s.acceptGitHints()
		case <-removed:
			s.acceptRemovals()
		case <-grants:
			s.acceptGrantInvalidations()
		case signal, open := <-s.watcher.Signals():
			if !open {
				return
			}
			s.mu.Lock()
			s.handleSignal(signal)
			s.mu.Unlock()
		}
	}
}

// handleSignal ignores obsolete generations and reconciles the surviving registration.
func (s *Service) handleSignal(signal WatchSignal) {
	state := s.watches[signal.ID]
	if state == nil {
		return
	}
	r := state.native[signal.ID]
	if r.target.Generation != signal.Generation {
		return
	}
	switch signal.Kind {
	case WatchChanged:
		s.applyHints(state, r, signal.Paths)
	case WatchReady:
		if r.status == WatchReady {
			s.queueDirty(state)
			return
		}
		r.status, r.cause, r.partial, r.delay = WatchReady, nil, false, 0
		if r.retry != nil {
			r.retry.Stop()
			r.retry = nil
		}
		s.refreshCoverage(state)
		if state.recheck && state.feed.visible {
			s.queueDirty(state)
		}
	case WatchLoss, WatchUnavailable:
		slog.DebugContext(context.Background(), "native workspace coverage lost", "error", signal.Err)
		r.status, r.cause = signal.Kind, signal.Err
		r.partial = signal.Unresolved != "" && workspace.IsStrictlyInside(signal.Unresolved, r.target.Path)
		s.refreshCoverage(state)
		if signal.Kind == WatchLoss {
			state.warning = mo.Some(state.item)
			state.recheck = state.checkout != ""
		}
		if r.retry == nil {
			s.scheduleRetry(r)
		}
	}
}

// scheduleRetry retries the watcher's failed frontier rather than replacing its generation.
func (s *Service) scheduleRetry(r *registration) {
	r.delay = nextRetryDelay(r.delay)
	r.retry = s.clock.AfterFunc(r.delay, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		state := s.watches[r.target.ID]
		if state == nil || state.native[r.target.ID] != r || r.status == WatchReady {
			return
		}
		s.retryRegistration(state, r)
	})
}

// retryDemandCoverage wakes failed native registrations on an explicit visible replacement.
func (s *Service) retryDemandCoverage(f *feed) {
	if !f.visible {
		return
	}
	for _, state := range f.interests {
		for _, r := range state.native {
			if r.retry != nil && r.retry.Stop() {
				s.retryRegistration(state, r)
			}
		}
	}
}

// retryFreedCapacity resubmits failed bindings, leaving each adapter's healthy claims and frontier intact.
func (s *Service) retryFreedCapacity() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, state := range s.watches {
		r := state.native[id]
		if r.retry != nil && r.retry.Stop() {
			s.retryRegistration(state, r)
		}
	}
}

// retryRegistration keeps the current target generation so recovery revisits the failed frontier.
func (s *Service) retryRegistration(state *interestState, r *registration) {
	r.retry = nil
	if err := s.watcher.Apply(r.target); err != nil {
		slog.DebugContext(context.Background(), "retry native workspace watch", "error", err)
		r.cause = err
		s.refreshCoverage(state)
		s.scheduleRetry(r)
	}
}

// refreshCoverage emits one status for the current composite registration and asks the reader to reconcile.
func (s *Service) refreshCoverage(state *interestState) {
	var ready, starting, failed int
	var reason, message string
	partial := false
	for _, r := range state.native {
		switch r.status {
		case 0:
			starting++
		case WatchReady:
			ready++
		case WatchLoss, WatchUnavailable, WatchChanged:
			failed++
			partial = partial || r.partial
			if reason == "" {
				reason = reasonCoverage
				if r.status == WatchLoss {
					reason = reasonLoss
				}
				message = monitorCause(r.cause)
			}
		}
	}
	switch {
	case failed != 0 && (ready != 0 || partial):
		s.update(state, web.MonitorPartial, reason, message)
	case failed != 0:
		s.update(state, web.MonitorUnavailable, reason, message)
	case starting != 0:
		return
	case ready != 0:
		s.update(state, web.MonitorReady, "", "")
	default:
		s.update(state, web.MonitorUnavailable, reasonTarget, "no observable workspace path")
	}
}

// queueDirty coalesces native hints without retaining filenames.
func (s *Service) queueDirty(state *interestState) {
	if state.checkout != "" {
		s.queueGitDirty(state.checkout)
		return
	}
	now := s.clock.Now()
	if state.batch == nil {
		state.batchStart = now
	} else {
		state.batch.Stop()
	}
	state.batchSerial++
	serial := state.batchSerial
	delay := min(fileQuiet, state.batchStart.Add(fileMaximum).Sub(now))
	state.batch = s.clock.AfterFunc(delay, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if state.batchSerial != serial || state.feed.closed {
			return
		}
		state.batch = nil
		s.update(state, state.item.State, state.item.Reason, state.item.Message)
	})
}

// applyHints marks an interest only when its admitted projection depends on a changed path.
func (s *Service) applyHints(state *interestState, r *registration, paths []string) {
	if r.hint == nil {
		s.queueDirty(state)
		return
	}
	dirty := false
	for _, path := range paths {
		class := r.hint(path)
		dirty = dirty || class != IgnoreHint
		state.recheck = state.recheck || class == RecheckHint
	}
	if dirty {
		s.queueDirty(state)
	}
}

// recheckBindings reloads verified Git metadata after a control, ignore, or binding change.
func (s *Service) recheckBindings(state *interestState) {
	if state.recheckCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	state.recheckCancel, state.recheck = cancel, false
	s.workers.Go(func() {
		defer cancel()
		bindings, err := s.resolve(ctx, state.interest)
		s.mu.Lock()
		defer s.mu.Unlock()
		if ctx.Err() != nil || state.feed.closed {
			return
		}
		state.recheckCancel = nil
		if !state.feed.visible {
			state.recheck = true
			return
		}
		if err != nil {
			s.releaseRegistrations(state)
			s.detachGitBatch(state)
			s.resolutionFailed(state, err)
			return
		}
		s.register(state, bindings)
		if state.recheck {
			s.queueDirty(state)
		}
	})
}

// update records the latest coverage without throwing away an undelivered dirty bit.
func (s *Service) update(state *interestState, coverage web.MonitorState, reason, message string) {
	state.item.State, state.item.Reason, state.item.Message = coverage, reason, message
	state.item.Dirty = true
	state.pending = true
	state.feed.notify()
}
