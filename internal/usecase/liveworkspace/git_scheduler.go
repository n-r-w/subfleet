package liveworkspace

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// Automatic Git jobs have a daemon-wide budget and a bounded waiting room.
const (
	gitWorkers            = 2
	gitQueueLimit         = 512
	gitResolveProjection  = "resolve-checkout"
	gitMetadataProjection = "watch-metadata"
	gitAuthorizePrefix    = "watch-authorize:"
	gitOwnerPrefix        = "owner:"
)

var _ web.AutomaticGitUsecase = (*Service)(nil)

// ReadAutomaticGit resolves the physical budget key before admitting the projection.
func (s *Service) ReadAutomaticGit(ctx context.Context, target web.MonitorInterest, projection string,
	read func(context.Context) (any, error),
) (any, error) {
	root := s.knownCheckout(target)
	if root == "" {
		owner := gitOwnerKey(target)
		resolved, err := s.scheduler.runOwned(ctx, gitJobKey{
			root:       owner,
			projection: gitResolveProjection,
		}, target, func(job context.Context) (any, error) { return s.discoverAutomaticRoot(job, target, owner), job.Err() })
		if err != nil {
			return nil, err
		}
		root, _ = resolved.(string)
	}
	return s.scheduler.runOwned(ctx, gitJobKey{
		root:       root,
		projection: projection,
	}, target, read)
}

// gitOwnerKey groups discovery for the same unverified checkout selector.
func gitOwnerKey(target web.MonitorInterest) string {
	return gitOwnerPrefix + target.ProjectKey + ":" + target.WorktreeID + ":" +
		target.TaskID + ":" + target.SessionID + ":" + target.WorktreePath
}

// resolveReviewWatch projects only checkout ownership for scheduled and automatic reads.
func (s *Service) resolveReviewWatch(ctx context.Context, target web.MonitorInterest) (string, error) {
	return s.review.ResolveReviewWatch(ctx, monitorOwner(target))
}

// monitorOwner preserves all checkout selectors for authorization.
func monitorOwner(target web.MonitorInterest) ReviewOwner {
	return ReviewOwner{
		WorktreePath: mo.EmptyableToOption(target.WorktreePath),
		TaskID:       target.TaskID,
		SessionID:    mo.EmptyableToOption(target.SessionID),
		ProjectKey:   mo.EmptyableToOption(target.ProjectKey),
		WorktreeID:   mo.EmptyableToOption(target.WorktreeID),
	}
}

// authorizeWatch schedules each owner's authorization separately from shared physical metadata.
func (s *Service) authorizeWatch(ctx context.Context, target web.MonitorInterest,
	verify func(context.Context, web.MonitorInterest) (string, error),
) (string, error) {
	root := s.knownCheckout(target)
	if root == "" {
		root = gitOwnerKey(target)
	}
	key := gitJobKey{
		root:       root,
		projection: gitAuthorizePrefix + strconv.FormatUint(s.scheduler.sequence.Add(1), 10),
	}
	result, err := s.scheduler.run(ctx, key, func(job context.Context) (any, error) { return verify(job, target) })
	path, _ := result.(string)
	return path, err
}

// knownCheckout reuses demand's admitted physical binding as a scheduling key, never as read authorization.
func (s *Service) knownCheckout(target web.MonitorInterest) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.feeds {
		for _, state := range f.interests {
			v := state.interest
			if state.checkout != "" && v.ProjectKey == target.ProjectKey && v.WorktreeID == target.WorktreeID &&
				v.WorktreePath == target.WorktreePath && v.TaskID == target.TaskID && v.SessionID == target.SessionID {
				return state.checkout
			}
		}
	}
	return ""
}

// discoverAutomaticRoot admits fallback discovery under the same global budget when demand has no binding yet.
func (s *Service) discoverAutomaticRoot(ctx context.Context, target web.MonitorInterest, owner string) string {
	var root string
	var err error
	switch {
	case target.Kind == web.MonitorRow && s.rows != nil:
		root, err = s.rows.ResolveCheckoutWatch(ctx, target)
	case s.review != nil:
		root, err = s.resolveReviewWatch(ctx, target)
	}
	if err != nil || root == "" {
		// The authoritative read still decides whether to return a folder, degraded state, or an access error.
		return owner
	}
	return root
}

// gitJobKey identifies a checked root and exact response projection. Invalidation detaches its current generation.
type gitJobKey struct {
	// root owns the serial slot across every projection.
	root string
	// projection includes the operation, owner, and input selector.
	projection string
}

// gitJob shares one in-flight result among equivalent requests in the current dirty generation.
type gitJob struct {
	// key identifies the budget and sharing records for this job.
	key gitJobKey
	// owner identifies the logical HTTP selector, independent of the physical checkout slot.
	owner web.MonitorInterest
	// read runs the authoritative projection under the shared job context.
	read func() (any, error)
	// cancel ends obsolete work or work with no remaining listeners.
	cancel context.CancelFunc
	// done publishes the shared result.
	done chan struct{}
	// listeners counts active request contexts awaiting the result.
	listeners int
	// active distinguishes queued from executing projections.
	active bool
	// abandoned prevents canceled work from publishing even if the operation completed concurrently.
	abandoned bool
	// result and err are immutable once done is closed.
	result any
	err    error
}

// gitScheduler admits one projection per checkout and rotates among roots in arrival order.
type gitScheduler struct {
	// mu protects the queue and shared job state.
	mu sync.Mutex
	// sequence makes independently authorized requests non-joinable.
	sequence atomic.Uint64
	// active records occupied checkout slots and the global worker count.
	active map[string]*gitJob
	// jobs indexes joinable queued and active projections.
	jobs map[gitJobKey]*gitJob
	// queue is ordered by oldest waiting projection, skipping currently busy roots.
	queue []*gitJob
	// workers tracks active reads during shutdown.
	workers sync.WaitGroup
	// closed prohibits admitting new automatic requests during shutdown.
	closed bool
}

// newGitScheduler constructs an idle background read scheduler.
func newGitScheduler() *gitScheduler {
	return &gitScheduler{
		mu:       sync.Mutex{},
		sequence: atomic.Uint64{},
		active:   make(map[string]*gitJob),
		jobs:     make(map[gitJobKey]*gitJob),
		queue:    nil,
		workers:  sync.WaitGroup{},
		closed:   false,
	}
}

// run schedules physical work that does not own an HTTP selector.
func (s *gitScheduler) run(ctx context.Context, key gitJobKey, read func(context.Context) (any, error)) (any, error) {
	return s.runOwned(ctx, key, web.MonitorInterest{}, read)
}

// runOwned joins or queues the projection and leaves cancellation independent for each listener.
func (s *gitScheduler) runOwned(ctx context.Context, key gitJobKey, owner web.MonitorInterest,
	read func(context.Context) (any, error),
) (any, error) {
	s.mu.Lock()
	if s.closed || ctx.Err() != nil {
		s.mu.Unlock()
		return nil, context.Canceled
	}
	job := s.jobs[key]
	if job == nil {
		if len(s.queue) >= gitQueueLimit {
			s.mu.Unlock()
			return nil, errors.New("automatic Git read queue is full")
		}
		jobCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		job = &gitJob{
			key:       key,
			owner:     owner,
			cancel:    cancel,
			done:      make(chan struct{}),
			listeners: 0,
			active:    false,
			abandoned: false,
			result:    nil,
			err:       nil,
			read: func() (any, error) {
				value, err := read(jobCtx)
				if cancelErr := jobCtx.Err(); cancelErr != nil {
					return nil, cancelErr
				}
				return value, err
			},
		}
		s.jobs[key] = job
		s.queue = append(s.queue, job)
	}
	job.listeners++
	s.dispatchLocked()
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		s.mu.Lock()
		job.listeners--
		if job.listeners == 0 && (s.jobs[key] == job || s.active[key.root] == job) {
			s.cancelLocked(job)
		}
		s.mu.Unlock()
		return nil, ctx.Err()
	case <-job.done:
		return job.result, job.err
	}
}

// dispatchLocked starts the oldest eligible checkout without blocking admission for independent roots.
func (s *gitScheduler) dispatchLocked() {
	for !s.closed && len(s.active) < gitWorkers {
		i := slices.IndexFunc(s.queue, func(j *gitJob) bool {
			_, occupied := s.active[j.key.root]
			return !occupied
		})
		if i < 0 {
			return
		}
		job := s.queue[i]
		s.queue = slices.Delete(s.queue, i, i+1)
		job.active = true
		s.active[job.key.root] = job
		s.workers.Go(func() { s.execute(job) })
	}
}

// execute publishes the completed projection only to the generation that started it.
func (s *gitScheduler) execute(job *gitJob) {
	result, err := job.read()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.jobs[job.key] == job {
		delete(s.jobs, job.key)
	}
	if job.abandoned {
		job.err = context.Canceled
	} else {
		job.result, job.err = result, err
	}
	job.cancel()
	delete(s.active, job.key.root)
	close(job.done)
	s.dispatchLocked()
}

// dirty detaches the running snapshot from new callers; waiting work has not read yet and stays joinable.
func (s *gitScheduler) dirty(root string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if job := s.active[root]; job != nil && s.jobs[job.key] == job {
		delete(s.jobs, job.key)
	}
}

// cancelRemoved abandons obsolete HTTP ownership without disturbing other selectors sharing the same checkout.
func (s *gitScheduler) cancelRemoved(items []web.MonitorRemoved) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, job := range s.active {
		s.cancelIfRemoved(job, items)
	}
	for _, job := range s.jobs {
		if !job.active {
			s.cancelIfRemoved(job, items)
		}
	}
}

// cancelIfRemoved matches only the caller's logical ownership, not the shared physical slot.
func (s *gitScheduler) cancelIfRemoved(job *gitJob, items []web.MonitorRemoved) {
	if slices.ContainsFunc(items, func(item web.MonitorRemoved) bool { return coversInterest(item, job.owner) }) {
		s.cancelLocked(job)
	}
}

// cancelLocked detaches a generation and immediately retires jobs that have not started.
func (s *gitScheduler) cancelLocked(job *gitJob) {
	if s.jobs[job.key] == job {
		delete(s.jobs, job.key)
	}
	job.abandoned = true
	job.cancel()
	if !job.active {
		if i := slices.Index(s.queue, job); i >= 0 {
			s.queue = slices.Delete(s.queue, i, i+1)
		}
		job.err = context.Canceled
		close(job.done)
	}
}

// close cancels background requests and waits for work using daemon dependencies.
func (s *gitScheduler) close() {
	s.mu.Lock()
	s.closed = true
	for _, job := range s.active {
		s.cancelLocked(job)
	}
	for _, job := range s.jobs {
		s.cancelLocked(job)
	}
	s.mu.Unlock()
	s.workers.Wait()
}
