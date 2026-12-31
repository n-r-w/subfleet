package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"sync"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	"github.com/n-r-w/subfleet/internal/usecase/lifecycle"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/suggestions"
	"github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// generation is the coherent provider configuration and write fence captured before work.
type generation struct {
	cfg         config.MemoryConfig // Configuration in effect when the work started.
	fingerprint string              // Identity of compatible document embeddings.
	epoch       uint64              // Invalidation fence for derived writes.
	revision    uint64              // Reload generation for provider diagnostics.
	ctx         context.Context     // Context canceled when the write fence advances.
}

// Service coordinates durable history and its disposable search index.
type Service struct {
	store    IndexStore
	history  HistorySource
	changes  ChangeSource
	embedder Embedder
	reranker Reranker

	fenceMu     sync.Mutex          // Protects configuration, generation, lifecycle, and diagnostics.
	current     generation          // Configuration and current generation.
	genCancel   context.CancelFunc  // Cancels the current generation.
	life        context.Context     // Worker lifetime, independent of request admission.
	lifeCancel  context.CancelFunc  // Stops all background work.
	started     bool                // Whether Start has launched workers.
	closed      bool                // Whether new background work is prohibited.
	workers     sync.WaitGroup      // Joins workers and admitted rebuilds.
	done        chan struct{}       // Closed when all background work has returned.
	writeMu     sync.Mutex          // Serializes index mutations.
	indexWake   chan struct{}       // Coalesces index maintenance requests.
	embedWake   chan struct{}       // Coalesces embedding work notifications.
	fullScan    bool                // Whether startup/reload reconciliation is pending.
	projects    map[string]struct{} // Projects awaiting their next index pass.
	diagnostics diagnostics         // Runtime provider, storage, and rebuild information.
}

// The memory service implements consumer-owned history, policy, and lifecycle ports.
var (
	_ mcp.Memory                  = (*Service)(nil)
	_ web.MemoryUsecase           = (*Service)(nil)
	_ lifecycle.MemoryPurger      = (*Service)(nil)
	_ workspace.MemoryProjectSync = (*Service)(nil)
	_ daemon.MemoryConfigSync     = (*Service)(nil)
	_ suggestions.HistorySource   = (*Service)(nil)
)

// New constructs a service without starting background work.
func New(
	store IndexStore,
	history HistorySource,
	changes ChangeSource,
	embedder Embedder,
	reranker Reranker,
	cfg config.MemoryConfig,
) *Service {
	life, stop := context.WithCancel(context.Background())
	ctx, cancel := context.WithCancel(life)
	return &Service{
		store:    store,
		history:  history,
		changes:  changes,
		embedder: embedder,
		reranker: reranker,
		fenceMu:  sync.Mutex{},
		current: generation{
			cfg:         cfg,
			fingerprint: documentFingerprint(cfg),
			epoch:       0,
			revision:    0,
			ctx:         ctx,
		},
		genCancel:   cancel,
		life:        life,
		lifeCancel:  stop,
		started:     false,
		closed:      false,
		workers:     sync.WaitGroup{},
		done:        make(chan struct{}),
		writeMu:     sync.Mutex{},
		indexWake:   make(chan struct{}, 1),
		embedWake:   make(chan struct{}, 1),
		fullScan:    true,
		projects:    make(map[string]struct{}),
		diagnostics: diagnostics{},
	}
}

// documentFingerprint identifies model-compatible document vectors independently of query configuration.
func documentFingerprint(cfg config.MemoryConfig) string {
	provider, ok := cfg.Embeddings.Get()
	if !ok || !cfg.Enabled {
		return ""
	}
	sum := sha256.Sum256([]byte(provider.Model + "\x00" + provider.DocumentPrefix))
	return hex.EncodeToString(sum[:])
}

// Start starts indexing and embedding independently of the admission context's cancellation.
func (s *Service) Start(ctx context.Context) {
	s.fenceMu.Lock()
	defer s.fenceMu.Unlock()
	if s.closed || s.started {
		return
	}
	s.started = true
	workerContext, cancel := context.WithCancel(context.WithoutCancel(ctx))
	const workerCount = 2
	s.workers.Add(workerCount)
	go func() {
		defer s.workers.Done()
		defer cancel()
		stop := context.AfterFunc(s.life, cancel)
		defer stop()
		s.indexLoop(workerContext)
	}()
	go func() {
		defer s.workers.Done()
		s.embedLoop(s.life)
	}()
	wake(s.indexWake)
}

// Close cancels background work and waits for workers and rebuilds until ctx expires.
func (s *Service) Close(ctx context.Context) error {
	s.fenceMu.Lock()
	if !s.closed {
		s.closed = true
		s.lifeCancel()
		go func() { s.workers.Wait(); close(s.done) }()
	}
	s.fenceMu.Unlock()
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Enabled reports whether session memory is enabled in the current configuration.
func (s *Service) Enabled() bool { return s.snapshot().cfg.Enabled }

// snapshot reads the active configuration and generation atomically.
func (s *Service) snapshot() generation {
	s.fenceMu.Lock()
	defer s.fenceMu.Unlock()
	return s.current
}

// advanceFence invalidates old work. The caller holds fenceMu.
func (s *Service) advanceFence() generation {
	s.genCancel()
	s.current.epoch++
	s.current.ctx, s.genCancel = context.WithCancel(s.life)
	return s.current
}

// ApplyConfig reports whether it published a new configuration and scheduled reconciliation.
func (s *Service) ApplyConfig(cfg config.MemoryConfig) bool {
	s.fenceMu.Lock()
	old := s.current
	if cfg == old.cfg {
		s.fenceMu.Unlock()
		return false
	}
	s.current.cfg = cfg
	s.current.revision++
	s.current.fingerprint = documentFingerprint(cfg)
	if old.cfg.Embeddings != cfg.Embeddings || !cfg.Enabled {
		s.diagnostics.embeddingErr = nil
	}
	if !cfg.Enabled || old.fingerprint != s.current.fingerprint ||
		old.cfg.Embeddings.OrEmpty().BaseURL != cfg.Embeddings.OrEmpty().BaseURL {
		s.diagnostics.resetEmbeddingThroughput()
	}
	if old.cfg.Reranker != cfg.Reranker || !cfg.Enabled {
		s.diagnostics.rerankerErr = nil
	}
	if (old.cfg.Enabled && !cfg.Enabled) || old.fingerprint != s.current.fingerprint {
		s.advanceFence()
	}
	s.fullScan = s.fullScan || !old.cfg.Enabled && cfg.Enabled || old.fingerprint != s.current.fingerprint
	s.fenceMu.Unlock()
	wake(s.indexWake)
	wake(s.embedWake)
	return true
}

// EnqueueProject schedules catch-up for a newly included project when indexing is enabled.
func (s *Service) EnqueueProject(ctx context.Context, projectKey string) bool {
	s.fenceMu.Lock()
	defer s.fenceMu.Unlock()
	if !s.current.cfg.Enabled {
		return false
	}
	s.projects[projectKey] = struct{}{}
	const queued = "memory project catch-up queued"
	slog.DebugContext(ctx, queued, "project", projectKey)
	wake(s.indexWake)
	return true
}

// PurgeTasks invalidates in-flight work and removes derived data for deleted roots.
func (s *Service) PurgeTasks(ctx context.Context, rootIDs []string) {
	s.purge(ctx, func(ctx context.Context) error { return s.store.DeleteByRoots(ctx, rootIDs) })
}

// PurgeProject invalidates in-flight work and removes derived data for the excluded project.
func (s *Service) PurgeProject(ctx context.Context, projectKey string) {
	s.purge(ctx, func(ctx context.Context) error { return s.store.DeleteByProject(ctx, projectKey) })
}

// purge applies the write fence before performing a non-failing post-commit deletion.
func (s *Service) purge(ctx context.Context, remove func(context.Context) error) {
	s.fenceMu.Lock()
	s.advanceFence()
	s.fenceMu.Unlock()
	s.writeMu.Lock()
	ctx = context.WithoutCancel(ctx)
	err := remove(ctx)
	s.writeMu.Unlock()
	s.recordStorage(ctx, err)
	wake(s.indexWake)
	wake(s.embedWake)
}

// wake requests work without blocking the caller or accumulating duplicate notifications.
func wake(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// generationContext combines caller cancellation with the captured generation and deadline.
func generationContext(ctx context.Context, g generation) (context.Context, context.CancelFunc) {
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(g.ctx, cancel)
	if g.ctx.Err() != nil {
		cancel()
	}
	return child, func() { stop(); cancel() }
}
