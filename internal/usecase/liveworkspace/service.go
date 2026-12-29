package liveworkspace

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// hiddenGrace is the maximum time an existing hidden page keeps native coverage.
const hiddenGrace = time.Minute

// Service reconciles live stream interests and fans out native observations.
type Service struct {
	watcher      NativeWatcher
	clock        Clock
	browser      BrowserOwnerResolver
	grants       FileGrantResolver
	review       ReviewOwnerResolver
	rows         CheckoutRowResolver
	git          GitMetadataResolver
	hints        GitHintSource
	removals     RemovalSource
	grantChanges GrantInvalidationSource
	scheduler    *gitScheduler

	// mu serializes stream demand, registration ownership, and pending events.
	mu sync.Mutex
	// feeds indexes admitted connections by their opaque identifiers.
	feeds map[string]*feed
	// watches indexes generation-fenced native registrations by their IDs.
	watches map[string]*interestState
	// gitBatches owns the shared coalescing cadence of active Git checkouts.
	gitBatches map[string]*gitBatch
	// nextID allocates never-reused native IDs.
	nextID uint64
	// stopped fences new work and stops the signal reader.
	stopped chan struct{}
	// capacityWake coalesces released native claims so failed frontiers can try admission early.
	capacityWake chan struct{}
	// done closes when the native signal reader exits.
	done chan struct{}
	// workers tracks resolution still using injected dependencies.
	workers sync.WaitGroup
	// closed fences new connection and demand admission.
	closed bool
}

var (
	_ web.MonitorDemandUsecase      = (*Service)(nil)
	_ webmonitor.MonitorFeedFactory = (*Service)(nil)
)

// New starts draining the watcher before accepting workspace demand.
func New(watcher NativeWatcher, clock Clock, browser BrowserOwnerResolver, grants FileGrantResolver,
	review ReviewOwnerResolver, rows CheckoutRowResolver, git GitMetadataResolver,
	hints GitHintSource, removals RemovalSource, grantChanges GrantInvalidationSource,
) *Service {
	s := &Service{
		watcher:      watcher,
		clock:        clock,
		browser:      browser,
		grants:       grants,
		review:       review,
		rows:         rows,
		git:          git,
		hints:        hints,
		removals:     removals,
		grantChanges: grantChanges,
		scheduler:    newGitScheduler(),
		mu:           sync.Mutex{},
		feeds:        make(map[string]*feed),
		watches:      make(map[string]*interestState),
		gitBatches:   make(map[string]*gitBatch),
		nextID:       0,
		stopped:      make(chan struct{}),
		capacityWake: make(chan struct{}, 1),
		done:         make(chan struct{}),
		workers:      sync.WaitGroup{},
		closed:       false,
	}
	go s.readSignals()
	return s
}

// OpenFeed admits an independent stream without acquiring physical coverage.
func (s *Service) OpenFeed(ctx context.Context) (webmonitor.MonitorFeed, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, context.Canceled
	}
	f := &feed{
		service:   s,
		id:        id.String(),
		wake:      make(chan struct{}, 1),
		ready:     true,
		closed:    false,
		revision:  0,
		visible:   false,
		requested: nil,
		interests: make(map[string]*interestState),
		hidden:    nil,
		hiddenAt:  0,
		cancel:    nil,
		removed:   make(map[web.MonitorRemoved]struct{}),
	}
	s.feeds[f.id] = f
	f.notify()
	return f, nil
}

// ReplaceMonitorDemand updates logical demand atomically and schedules new target resolution.
func (s *Service) ReplaceMonitorDemand(ctx context.Context, demand web.MonitorDemand) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.feeds[demand.ConnectionID]
	if f == nil {
		return web.ErrUnknownMonitorConnection
	}
	if demand.Revision <= f.revision {
		if demand.Revision == f.revision && demand.Visible == f.visible && slices.Equal(demand.Interests, f.requested) {
			return nil
		}
		return web.ErrMonitorRevisionConflict
	}
	previouslyVisible := f.visible
	f.revision, f.visible = demand.Revision, demand.Visible
	f.requested = slices.Clone(demand.Interests)
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
	if f.hidden != nil && f.visible {
		f.hidden.Stop()
		f.hidden = nil
	}
	if previouslyVisible && !f.visible {
		f.hiddenAt = demand.Revision
		f.hidden = s.clock.AfterFunc(hiddenGrace, func() { s.expireHidden(f, demand.Revision) })
	}
	setup := s.reconcileInterests(f, demand.Interests, previouslyVisible)
	if len(setup) != 0 {
		// An accepted replacement outlives the HTTP request but not the owning stream or revision.
		job, cancel := context.WithCancel(context.WithoutCancel(ctx))
		f.cancel = cancel
		s.workers.Go(func() { s.install(job, setup) })
	}
	return nil
}

// reconcileInterests retains unchanged bindings and reports unknown states at the new revision.
func (s *Service) reconcileInterests(
	f *feed,
	interests []web.MonitorInterest,
	previouslyVisible bool,
) []*interestState {
	old, current := f.interests, make(map[string]*interestState, len(interests))
	var setup []*interestState
	for i := range interests {
		v := interests[i]
		state := old[v.Key]
		if state != nil && state.interest == v && (len(state.native) != 0 || !f.visible) {
			delete(old, v.Key)
			state.pending = true
			state.item.Dirty = state.item.Dirty || (!previouslyVisible && f.visible)
			current[v.Key] = state
			if !previouslyVisible && f.visible && state.recheck {
				s.queueDirty(state)
			}
			continue
		}
		if f.visible {
			state = newInterest(f, v)
			current[v.Key] = state
			setup = append(setup, state)
		}
	}
	for _, state := range old {
		s.release(state)
	}
	f.interests = current
	f.notify()
	return setup
}

// expireHidden releases coverage without allowing a hidden replacement to restart the grace period.
func (s *Service) expireHidden(f *feed, hiddenAt int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f.closed || f.visible || f.hiddenAt != hiddenAt {
		return
	}
	f.hidden = nil
	for _, state := range f.interests {
		s.release(state)
	}
	clear(f.interests)
}

// Close stops monitor feeds, cancels resolution, and joins the native watcher before database shutdown.
func (s *Service) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		for _, f := range s.feeds {
			f.closeLocked()
		}
		close(s.stopped)
	}
	s.mu.Unlock()
	<-s.done
	s.workers.Wait()
	s.scheduler.close()
	return s.watcher.Close()
}

// resolve delegates authorization and physical path discovery to the authoritative read owner.
func (s *Service) resolve(ctx context.Context, v web.MonitorInterest) ([]WatchBinding, error) {
	var binding WatchBinding
	var root string
	var err error
	switch {
	case v.Token != "" && s.grants != nil:
		binding, err = s.grants.ResolveGrantWatch(ctx, v.Token)
	case v.Kind == web.MonitorGit && s.review != nil:
		root, err = s.review.ResolveReviewWatch(ctx, v)
	case v.Kind == web.MonitorRow && s.rows != nil:
		root, err = s.rows.ResolveCheckoutWatch(ctx, v)
	case v.Token == "" && v.Kind != web.MonitorGit && v.Kind != web.MonitorRow && s.browser != nil:
		binding, err = s.browser.ResolveBrowserWatch(ctx, v)
	default:
		err = errors.New("workspace observation is unavailable for this selector")
	}
	if err != nil {
		return nil, err
	}
	if root != "" && s.git != nil {
		return s.git.ResolveGitWatch(ctx, root)
	}
	if binding.Path == "" {
		return nil, errors.New("no observable workspace path")
	}
	return []WatchBinding{binding}, nil
}
