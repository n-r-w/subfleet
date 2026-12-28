package workspace

import (
	"context"
	"slices"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
	"github.com/n-r-w/subfleet/internal/usecase/terminal"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// defaultOperationTTL is the retention period for completed provisioning operations and output.
const defaultOperationTTL = 15 * time.Minute

// Options configures workspace directories and operation retention.
type Options struct {
	// StorageRoot is the already canonical managed-worktree storage directory.
	StorageRoot string
	// AgentScratchPatterns excludes known temporary agent checkout locations from import.
	AgentScratchPatterns []string
	// Now optionally supplies provision timestamps.
	Now func() time.Time
	// OperationTTL optionally overrides terminal operation retention.
	OperationTTL time.Duration
}

// Service coordinates the project registry, local checkout changes, and provisioning lifetime.
type Service struct {
	repo      Repository
	git       GitAdapter
	dirs      DirResolver
	outputs   OperationOutputs
	config    CatalogConfig
	execution ExecutionReleaser
	live      LiveNotifier
	memory    MemoryProjectSync
	// options holds immutable paths and retention settings.
	options Options
	// fetches coalesces remote fetches, independently of other workspace activity.
	fetches singleflight.Group
	// mu serializes shutdown, admission, and provisioning state.
	mu sync.Mutex
	// operations indexes in-flight and retained terminal provisions by client identity.
	operations map[string]*provision
	// closing rejects new provisions and removals after shutdown begins.
	closing bool
	// wg owns provisions and detached removals through their storage settlement.
	wg sync.WaitGroup
	// stopping asks shared fetches to cancel independently of their callers.
	stopping chan struct{}
	// closed is closed once startup-bound workspace operations have drained.
	closed chan struct{}
}

// Service supplies the workspace operations needed by Workbench.
var (
	_ terminal.DirectoryResolver      = (*Service)(nil)
	_ workbench.Workspaces            = (*Service)(nil)
	_ workbench.WorkspaceCheckouts    = (*Service)(nil)
	_ web.ProjectUsecase              = (*Service)(nil)
	_ filebrowser.TaskWorkspaces      = (*Service)(nil)
	_ workbench.TaskDirectoryVerifier = (*Service)(nil)
)

// New supplies the workspace ports and immutable daemon settings.
func New(
	options Options,
	repo Repository,
	git GitAdapter,
	dirs DirResolver,
	outputs OperationOutputs,
	config CatalogConfig,
	execution ExecutionReleaser,
	live LiveNotifier,
	memory MemoryProjectSync,
) *Service {
	options.AgentScratchPatterns = slices.Clone(options.AgentScratchPatterns)
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.OperationTTL <= 0 {
		options.OperationTTL = defaultOperationTTL
	}
	return &Service{
		repo:       repo,
		git:        git,
		dirs:       dirs,
		outputs:    outputs,
		config:     config,
		execution:  execution,
		live:       live,
		memory:     memory,
		options:    options,
		fetches:    singleflight.Group{},
		mu:         sync.Mutex{},
		operations: make(map[string]*provision),
		closing:    false,
		wg:         sync.WaitGroup{},
		stopping:   make(chan struct{}),
		closed:     make(chan struct{}),
	}
}

// BeginShutdown rejects further admission and cancels in-progress provisions, but not admitted removals.
func (s *Service) BeginShutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	s.closing = true
	close(s.stopping)
	for _, op := range s.operations {
		if op.cancel != nil {
			op.cancel()
		}
	}
	go func() {
		s.wg.Wait()
		close(s.closed)
	}()
}

// Close waits for asynchronous operations and detached removals before backing stores may close.
func (s *Service) Close(ctx context.Context) error {
	s.BeginShutdown()
	select {
	case <-s.closed:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// checkClosing rejects fast admissions before they obtain registry state.
func (s *Service) checkClosing() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return workspace.ErrDaemonShuttingDown
	}
	return nil
}

// admitTeardown tracks a guarded removal once fallible Git preflight has completed.
func (s *Service) admitTeardown() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return workspace.ErrDaemonShuttingDown
	}
	s.wg.Add(1)
	return nil
}
