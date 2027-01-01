package suggestions

import (
	"context"
	"sync"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// Limits for the lifetime of cached drafts and backend work.
const (
	idleTTL           = 15 * time.Minute
	failureCooldown   = time.Minute
	generationTimeout = time.Minute
)

// entry belongs to a single chat until replaced under the service lock.
type entry struct {
	project string                          // Project whose override governs this session.
	prefix  epoch                           // Filtered main chat prefix held between requests.
	result  mo.Option[web.PromptSuggestion] // No result after a turn boundary until the next request.
	cancel  context.CancelFunc              // Cancels the pending worker, nil once complete.
	retryAt time.Time                       // Earliest poll allowed to resume deferred work.
	expiry  *time.Timer                     // Evicts idle state, nil during generation.
}

// Service coordinates asynchronous demand and shadow-session ownership.
type Service struct {
	history   HistorySource
	settings  SettingsReader
	runner    Runner
	mu        sync.Mutex        // Guards admission, entries and session ownership transfers.
	chats     map[string]*entry // Current generation per chat.
	workers   sync.WaitGroup    // Joins admitted work and backend cleanup.
	lastStart time.Time         // Most recent generator invocation across all chats, including failures.
	closed    bool              // Prevents new admissions during shutdown.
}

// The same coordinator serves the composer and committed turn notifications.
var (
	_ web.PromptSuggestionUsecase     = (*Service)(nil)
	_ execution.SuggestionInvalidator = (*Service)(nil)
	_ lifecycle.MemoryPurger          = (*Service)(nil)
)

// New creates a lazy coordinator with no active sessions.
func New(history HistorySource, settings SettingsReader, runner Runner) *Service {
	return &Service{
		history:   history,
		settings:  settings,
		runner:    runner,
		mu:        sync.Mutex{},
		chats:     make(map[string]*entry),
		workers:   sync.WaitGroup{},
		lastStart: time.Time{},
		closed:    false,
	}
}

// Request starts at most one worker per chat and never waits on history or the backend.
func (s *Service) Request(ctx context.Context, id string) web.PromptSuggestion {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return web.PromptSuggestion{}
	}
	var prior epoch
	var project string
	if old := s.chats[id]; old != nil {
		if result, ok := old.result.Get(); ok &&
			(old.cancel != nil || old.retryAt.IsZero() || time.Now().Before(old.retryAt)) {
			return result
		}
		old.expiry.Stop()
		prior = old.prefix
		project = old.project
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), generationTimeout)
	pending := web.PromptSuggestion{
		Pending:    true,
		TurnID:     "",
		Suggestion: "",
	}
	current := &entry{
		project: project,
		prefix:  epoch{},
		result:  mo.Some(pending),
		cancel:  cancel,
		retryAt: time.Time{},
		expiry:  nil,
	}
	s.chats[id] = current
	s.workers.Go(func() {
		defer cancel()
		s.generate(work, id, current, prior)
	})
	return pending
}

// Invalidate supersedes a draft but retains the main chat prefix for the next request.
func (s *Service) Invalidate(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.chats[id]; e != nil {
		if e.prefix.session.Close != nil {
			e.result = mo.None[web.PromptSuggestion]()
		} else {
			s.remove(id, e)
		}
	}
}

// remove retires one entry under the lock. Pending workers release their own sessions.
func (s *Service) remove(id string, e *entry) {
	delete(s.chats, id)
	if e.cancel != nil {
		e.cancel()
	}
	if e.expiry != nil {
		e.expiry.Stop()
	}
	if e.prefix.session.Close != nil {
		s.workers.Go(e.prefix.session.Close)
	}
}

// PurgeTasks retires all cached or pending state for deleted managed roots.
func (s *Service) PurgeTasks(_ context.Context, ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if e := s.chats[id]; e != nil {
			s.remove(id, e)
		}
	}
}

// Reset discards prefixes and results after suggestion preferences change.
func (s *Service) Reset(projectKey mo.Option[string]) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, e := range s.chats {
		if key, scoped := projectKey.Get(); !scoped || key == e.project {
			s.remove(id, e)
		}
	}
}

// BeginShutdown closes admission and cancels work before HTTP drains.
func (s *Service) BeginShutdown() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.Reset(mo.None[string]())
}

// Close waits for session cleanup before database shutdown.
func (s *Service) Close() {
	s.BeginShutdown()
	s.workers.Wait()
}
