// Package session owns durable orchestrator identity and delegated turns.
package session

import (
	"context"
	"crypto/rand"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/n-r-w/subfleet-go/internal/domain/driver"
	state "github.com/n-r-w/subfleet-go/internal/domain/session"
	"github.com/n-r-w/subfleet-go/internal/usecase/daemon"
	"github.com/n-r-w/subfleet-go/internal/usecase/operator"

	"github.com/n-r-w/subfleet-go/internal/controller/mcp"
)

// Service owns active actors, write-fault snapshots and committed-state notifications.
type Service struct {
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
)

// New constructs the service for owner-scoped delegation.
func New(
	repo SessionRepository,
	dirs ProjectDirResolver,
	catalog CatalogPolicy,
	drivers map[driver.Kind]Driver,
) *Service {
	return &Service{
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
func (s *Service) Initialize(ctx context.Context) (mcp.Initialization, error) {
	token := rand.Text()
	if err := s.repo.CreateOrchestrator(ctx, NewOrchestrator{
		TokenHash:     tokenVerifier(token),
		InitializedAt: time.Now(),
	}); err != nil {
		return mcp.Initialization{}, fmt.Errorf("initialize orchestrator: %w", err)
	}
	return mcp.Initialization{Token: token}, nil
}
