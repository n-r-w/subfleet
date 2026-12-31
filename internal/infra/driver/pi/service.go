// Package pi implements Pi's version detection and RPC stdio protocol.
package pi

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/catalog"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/settlement"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/submission"
	discovery "github.com/n-r-w/subfleet/internal/usecase/catalog"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// operations groups the independent Pi CLI lifecycle operations for one version route.
type operations struct {
	// managedSteering requires queue snapshots, dispositions, user content and clear_queue.
	managedSteering bool
	// validateExtraArgs validates user-supplied extra CLI flags.
	validateExtraArgs func(args []string) error
	// buildArgs renders child argv for initial launch or cold resume.
	buildArgs func(snapshot launch.Snapshot, id string, cold bool) []string
	// launch spawns the Pi process and returns its protocol handle.
	launch func(
		ctx context.Context,
		snapshot launch.Snapshot,
		req executionuc.LaunchRequest,
		events chan<- executionuc.DriverEvent,
		ops operations,
	) (*handle, error)
	// confirmResume verifies cold-resumed native conversation state.
	confirmResume func(ctx context.Context, t *submission.Transport, req executionuc.LaunchRequest) error
	// submit sends a prompt or steering follow-up.
	submit func(ctx context.Context, t *submission.Transport, input executionuc.Input, followUp bool) error
	// interrupt aborts and drains the active run.
	interrupt func(ctx context.Context, t *submission.Transport) ([]executionuc.DriverEvent, error)
	// observeRecord processes one record during an active turn.
	observeRecord func(
		ctx context.Context,
		s *submission.Stream,
		t *submission.Transport,
		record framing.Envelope,
	) error
	// newSettlement allocates per-handle settlement state callbacks.
	newSettlement func() submission.SettlementCallbacks
}

// Service prepares and launches configured Pi installations.
type Service struct {
	compatibility compat.Compatibility[operations]
}

// Service supplies Pi prerequisite checks to the catalog.
var (
	_ discovery.AvailabilityChecker       = (*Service)(nil)
	_ executionuc.Driver                  = (*Service)(nil)
	_ executionuc.ManagedDriver           = (*Service)(nil)
	_ executionuc.WaitLimitedDriver       = (*Service)(nil)
	_ executionuc.AutomaticDeliveryDriver = (*Service)(nil)
	_ textgenuc.Generator                 = (*Service)(nil)
	_ executionuc.CatalogProber           = (*Service)(nil)
	_ executionuc.LiveRefreshDriver       = (*Service)(nil)
)

// ManagedWaitLimit leaves one minute for overhead before the managed bridge deadline.
func (*Service) ManagedWaitLimit(executionuc.PreparedLaunch) mo.Option[time.Duration] {
	return mo.Some(launch.ManagedBridgeTimeout - time.Minute)
}

// AutomaticManagedDelivery reports whether managed launches deliver answers automatically.
func (*Service) AutomaticManagedDelivery(executionuc.PreparedLaunch) bool { return true }

// New constructs the Pi adapter with its production CLI compatibility routes.
func New() *Service { return newWithCompatibility(defaultCompatibility()) }

// newWithCompatibility constructs a Pi adapter with an explicit compatibility table.
func newWithCompatibility(compatibility compat.Compatibility[operations]) *Service {
	return &Service{compatibility: compatibility}
}

// CheckAvailability identifies the local Pi CLI and selects its RPC handler.
func (s *Service) CheckAvailability(ctx context.Context, backend config.Backend) catalog.Availability {
	return compat.ProbeVersion(ctx, backend, s.compatibility)
}

// defaultCompatibility returns the production Pi CLI version-routing table.
func defaultCompatibility() compat.Compatibility[operations] {
	const (
		handler  = "agent-settled-rpc"
		verified = "1.7.0"
	)
	return compat.MustNewCompatibility("", nil, []compat.Route[operations]{{
		Since:      verified,
		HandlerID:  handler,
		Verified:   []string{verified},
		Operations: defaultOperations(),
	}})
}

// defaultOperations returns the production Pi 1.7.0 operation set.
func defaultOperations() operations {
	return operations{
		managedSteering:   true,
		validateExtraArgs: launch.ValidateExtraArgs,
		buildArgs:         launch.BuildArgs,
		launch:            launchHandle,
		confirmResume:     submission.ConfirmResume,
		submit:            submission.SubmitPrompt,
		interrupt:         submission.InterruptTurn,
		observeRecord: func(
			ctx context.Context,
			s *submission.Stream,
			t *submission.Transport,
			record framing.Envelope,
		) error {
			return s.ObserveRecord(ctx, t, record)
		},
		newSettlement: func() submission.SettlementCallbacks {
			var turn settlement.Observation
			return submission.SettlementCallbacks{
				Reset:       turn.Reset,
				AdvanceTurn: turn.AdvanceTurn,
				Observe:     turn.Observe,
				Settle: func(aborted *bool) submission.SettlementResult {
					res := turn.Settle(aborted)
					return submission.SettlementResult{
						Settlement: res.Settlement,
						Aborted:    res.Aborted,
						HasFailure: res.HasFailure,
					}
				},
			}
		},
	}
}
