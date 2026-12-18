// Package session owns delegated session execution and actors.
package session

import (
	"sync"
	"sync/atomic"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// Service owns active actors and admission.
type Service struct {
	workflows       WorkflowSupport
	repo            SessionRepository
	views           ViewReader
	dirs            ProjectDirResolver
	catalog         CatalogPolicy
	drivers         map[driver.Kind]Driver
	selection       chan struct{}
	inFlight        map[driver.AgentReference]int // Protected by mu until the corresponding durable reference is visible.
	mu              sync.Mutex
	registryChanged chan struct{}
	live            LivePublisher
	shutdown        chan struct{}
	closing         bool
	actors          sync.WaitGroup
	resident        map[string]*actor
	reserving       int
	epochs          atomic.Uint64
	cleanupErr      error
}

// Service provides session execution and lifecycle ports.
var (
	_ mcp.Sessions            = (*Service)(nil)
	_ daemon.SessionLifecycle = (*Service)(nil)
)

// New constructs the service for owner-scoped delegation.
func New(
	repo SessionRepository,
	views ViewReader,
	dirs ProjectDirResolver,
	catalog CatalogPolicy,
	workflows WorkflowSupport,
	live LivePublisher,
	drivers map[driver.Kind]Driver,
) *Service {
	return &Service{
		workflows:       workflows,
		repo:            repo,
		views:           views,
		dirs:            dirs,
		catalog:         catalog,
		drivers:         drivers,
		selection:       make(chan struct{}, 1),
		inFlight:        make(map[driver.AgentReference]int),
		mu:              sync.Mutex{},
		registryChanged: make(chan struct{}),
		live:            live,
		shutdown:        make(chan struct{}),
		closing:         false,
		actors:          sync.WaitGroup{},
		resident:        make(map[string]*actor),
		reserving:       0,
		epochs:          atomic.Uint64{},
		cleanupErr:      nil,
	}
}
