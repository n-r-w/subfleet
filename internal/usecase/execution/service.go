// Package execution owns delegated session execution and actors.
package execution

import (
	"sync"
	"sync/atomic"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	"github.com/n-r-w/subfleet/internal/usecase/fleet"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// Service owns active actors and admission.
type Service struct {
	managed         managedRuntime
	workflows       WorkflowSupport
	repo            SessionRepository
	views           ViewReader
	dirs            ProjectDirResolver
	catalog         CatalogPolicy
	drivers         map[driver.Kind]Driver
	inFlight        map[*pendingStart]struct{} // Selected launches not yet handed to resident actors.
	mu              sync.Mutex
	registryChanged chan struct{}
	live            LivePublisher
	shutdown        chan struct{}
	closing         bool
	actors          sync.WaitGroup
	resident        map[string]*actor
	epochs          atomic.Uint64
	cleanupErr      error
}

// Service provides session execution and lifecycle ports.
var (
	_ fleet.Execution         = (*Service)(nil)
	_ workbench.Execution     = (*Service)(nil)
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
		managed:         managedRuntime{},
		workflows:       workflows,
		repo:            repo,
		views:           views,
		dirs:            dirs,
		catalog:         catalog,
		drivers:         drivers,
		inFlight:        make(map[*pendingStart]struct{}),
		mu:              sync.Mutex{},
		registryChanged: make(chan struct{}),
		live:            live,
		shutdown:        make(chan struct{}),
		closing:         false,
		actors:          sync.WaitGroup{},
		resident:        make(map[string]*actor),
		epochs:          atomic.Uint64{},
		cleanupErr:      nil,
	}
}
