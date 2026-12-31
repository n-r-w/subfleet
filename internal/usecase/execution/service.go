// Package execution owns delegated session execution and actors.
package execution

import (
	"sync"
	"sync/atomic"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	"github.com/n-r-w/subfleet/internal/usecase/fleet"
	"github.com/n-r-w/subfleet/internal/usecase/lifecycle"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
	"github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// Service owns active actors and admission.
type Service struct {
	managed           managedRuntime // State and ports for managed chat actors.
	workflows         WorkflowSupport
	repo              SessionRepository
	views             ViewReader
	dirs              ProjectDirResolver
	checkouts         CheckoutInspector
	quotaNotifier     QuotaTurnNotifier
	catalog           CatalogPolicy
	drivers           map[driver.Kind]Driver
	inFlight          map[*pendingStart]struct{} // Selected delegated launches not yet handed to resident actors.
	managedCreateDone chan struct{}              // Closed when the single in-flight managed CreateChat exits.
	managedCreateKind driver.Kind                // Driver kind of the in-flight managed CreateChat, if any.
	mu                sync.Mutex                 // Guards registry, inFlight, managedCreate*, closing, and cleanupErr.
	registryChanged   chan struct{}              // Replaced and closed whenever actor membership changes.
	live              LivePublisher
	shutdown          chan struct{}     // Closed once BeginShutdown starts draining actors.
	closing           bool              // Rejects new admissions once shutdown begins.
	actors            sync.WaitGroup    // Tracks live actors, managed chats, and in-flight starts.
	resident          map[string]*actor // Active delegated session actors keyed by session ID.
	epochs            atomic.Uint64     // Monotonic fence counter for driver handle generations.
	cleanupErr        error             // Joined non-stop cleanup errors reported by Close.
}

// Service provides session execution and lifecycle ports.
var (
	_ fleet.Execution              = (*Service)(nil)
	_ lifecycle.Execution          = (*Service)(nil)
	_ workbench.Execution          = (*Service)(nil)
	_ workspace.ExecutionReleaser  = (*Service)(nil)
	_ mcp.Sessions                 = (*Service)(nil)
	_ daemon.SessionLifecycle      = (*Service)(nil)
	_ webmonitor.RefreshCapability = (*Service)(nil)
)

// ConfigureCheckoutInspector supplies the live Git observations needed for bound execution.
func (s *Service) ConfigureCheckoutInspector(checkouts CheckoutInspector) {
	s.checkouts = checkouts
}

// ConfigureQuotaNotifier supplies the quota coordinator notified after durable turn settlement.
func (s *Service) ConfigureQuotaNotifier(notifier QuotaTurnNotifier) {
	s.quotaNotifier = notifier
}

// notifyQuotaTurnSettled forwards a durably settled turn's frozen launch identity when configured.
func (s *Service) notifyQuotaTurnSettled(prepared PreparedLaunch) {
	if s.quotaNotifier != nil {
		s.quotaNotifier.NotifyTurnSettled(prepared.Driver, prepared.Snapshot)
	}
}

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
		managed:           managedRuntime{},
		workflows:         workflows,
		repo:              repo,
		views:             views,
		dirs:              dirs,
		checkouts:         nil,
		quotaNotifier:     nil,
		catalog:           catalog,
		drivers:           drivers,
		inFlight:          make(map[*pendingStart]struct{}),
		managedCreateDone: nil,
		managedCreateKind: "",
		mu:                sync.Mutex{},
		registryChanged:   make(chan struct{}),
		live:              live,
		shutdown:          make(chan struct{}),
		closing:           false,
		actors:            sync.WaitGroup{},
		resident:          make(map[string]*actor),
		epochs:            atomic.Uint64{},
		cleanupErr:        nil,
	}
}
