// Package session owns delegated session execution, actors, and committed-state notifications.
package session

import (
	"sync"
	"sync/atomic"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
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

// Service provides session execution, lifecycle, inspection, and live observation ports.
var (
	_ mcp.Sessions                  = (*Service)(nil)
	_ operator.SessionSource        = (*Service)(nil)
	_ daemon.SessionLifecycle       = (*Service)(nil)
	_ orchestrator.WriteFaultReader = (*Service)(nil)
	_ status.LiveObserver           = (*Service)(nil)
	_ webmonitor.SessionSource      = (*Service)(nil)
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
