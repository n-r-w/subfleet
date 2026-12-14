// Package session owns durable orchestrator identity and delegated turns.
package session

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
	"github.com/n-r-w/subfleet/internal/usecase/operator"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
)

// Service owns active actors, write-fault snapshots and committed-state notifications.
type Service struct {
	workflows  WorkflowSupport
	repo       SessionRepository
	dirs       ProjectDirResolver
	catalog    CatalogPolicy
	drivers    map[driver.Kind]Driver
	selection  chan struct{}
	inFlight   map[driver.AgentReference]int // Protected by mu until the corresponding durable reference is visible.
	mu         sync.Mutex
	wake       chan struct{}
	faults     map[string]state.View
	hints      map[string]state.AttachHint
	history    map[string]map[chan struct{}]struct{}
	shutdown   chan struct{}
	closing    bool
	actors     sync.WaitGroup
	resident   map[string]*actor
	reserving  int
	epochs     atomic.Uint64
	cleanupErr error
}

// Service provides durable initialization to the MCP controller.
var (
	_ mcp.DelegationUsecase   = (*Service)(nil)
	_ operator.SessionSource  = (*Service)(nil)
	_ daemon.SessionLifecycle = (*Service)(nil)
	_ hook.Sessions           = (*Service)(nil)
)

// New constructs the service for owner-scoped delegation.
func New(
	repo SessionRepository,
	dirs ProjectDirResolver,
	catalog CatalogPolicy,
	workflows WorkflowSupport,
	drivers map[driver.Kind]Driver,
) *Service {
	return &Service{
		workflows:  workflows,
		repo:       repo,
		dirs:       dirs,
		catalog:    catalog,
		drivers:    drivers,
		selection:  make(chan struct{}, 1),
		inFlight:   make(map[driver.AgentReference]int),
		mu:         sync.Mutex{},
		wake:       make(chan struct{}),
		faults:     make(map[string]state.View),
		hints:      make(map[string]state.AttachHint),
		history:    make(map[string]map[chan struct{}]struct{}),
		shutdown:   make(chan struct{}),
		closing:    false,
		actors:     sync.WaitGroup{},
		resident:   make(map[string]*actor),
		reserving:  0,
		epochs:     atomic.Uint64{},
		cleanupErr: nil,
	}
}

// Initialize issues a credential only after its verifier has been committed.
func (s *Service) Initialize(ctx context.Context, sessionID mo.Option[string]) (mcp.Initialization, error) {
	actor, err := s.Identify(ctx, sessionID)
	if err != nil {
		return mcp.Initialization{}, err
	}
	return s.createOrchestrator(ctx, actor)
}

// InitializeForStartup issues a credential during startup hooks, including starting delegated sessions.
func (s *Service) InitializeForStartup(ctx context.Context, sessionID mo.Option[string]) (mcp.Initialization, error) {
	actor, err := s.IdentifyForDiscovery(ctx, sessionID)
	if err != nil {
		return mcp.Initialization{}, err
	}
	return s.createOrchestrator(ctx, actor)
}

// createOrchestrator commits a fresh bearer verifier for the resolved actor.
func (s *Service) createOrchestrator(ctx context.Context, actor state.Identity) (mcp.Initialization, error) {
	token := newBearer()
	if err := s.repo.CreateOrchestrator(ctx, NewOrchestrator{
		ParentSessionID: actor.SessionID,
		TokenHash:       tokenVerifier(token),
		InitializedAt:   time.Now(),
	}); err != nil {
		return mcp.Initialization{}, fmt.Errorf("initialize orchestrator: %w", err)
	}
	return mcp.Initialization{
		Token: token,
		Actor: actor,
	}, nil
}
