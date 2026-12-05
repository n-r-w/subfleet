// Package pi implements Pi's version detection and RPC stdio protocol.
package pi

import (
	"context"

	"github.com/n-r-w/subfleet-go/internal/domain/catalog"
	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/driver/pi/framing"
	"github.com/n-r-w/subfleet-go/internal/driver/pi/launch"
	"github.com/n-r-w/subfleet-go/internal/driver/pi/settlement"
	"github.com/n-r-w/subfleet-go/internal/driver/pi/submission"
	discovery "github.com/n-r-w/subfleet-go/internal/usecase/catalog"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// operations groups the independent Pi CLI lifecycle operations for one version route.
type operations struct {
	validateExtraArgs func(args []string) error
	buildArgs         func(snapshot launch.Snapshot, id string, cold bool) []string
	launch            func(
		ctx context.Context,
		snapshot launch.Snapshot,
		req session.LaunchRequest,
		events chan<- session.DriverEvent,
		ops operations,
	) (*handle, error)
	confirmResume func(ctx context.Context, t *submission.Transport, req session.LaunchRequest) error
	submit        func(ctx context.Context, t *submission.Transport, prompt string, followUp bool) error
	interrupt     func(ctx context.Context, t *submission.Transport) ([]session.DriverEvent, error)
	observeRecord func(
		ctx context.Context,
		s *submission.Stream,
		t *submission.Transport,
		record framing.Envelope,
	) error
	newSettlement func() submission.SettlementCallbacks
}

// Service prepares and launches configured Pi installations.
type Service struct {
	compatibility common.Compatibility[operations]
}

// Service supplies Pi prerequisite checks to the catalog.
var (
	_ discovery.AvailabilityChecker = (*Service)(nil)
	_ session.Driver                = (*Service)(nil)
)

// New constructs the Pi adapter with its production CLI compatibility routes.
func New() *Service { return newWithCompatibility(defaultCompatibility()) }

// newWithCompatibility constructs a Pi adapter with an explicit compatibility table.
func newWithCompatibility(compatibility common.Compatibility[operations]) *Service {
	return &Service{compatibility: compatibility}
}

// CheckAvailability identifies the local Pi CLI and selects its RPC handler.
func (s *Service) CheckAvailability(ctx context.Context, backend config.Backend) catalog.Availability {
	return common.ProbeVersion(ctx, backend, s.compatibility)
}

// defaultCompatibility returns the production Pi CLI version-routing table.
func defaultCompatibility() common.Compatibility[operations] {
	const (
		handler  = "agent-settled-rpc"
		verified = "1.7.0"
	)
	return common.MustNewCompatibility("", nil, []common.Route[operations]{{
		Since:      verified,
		HandlerID:  handler,
		Verified:   []string{verified},
		Operations: defaultOperations(),
	}})
}

// defaultOperations returns the production Pi 1.7.0 operation set.
func defaultOperations() operations {
	return operations{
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
				Reset:   turn.Reset,
				Observe: turn.Observe,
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
