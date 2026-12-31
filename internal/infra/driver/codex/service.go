// Package codex owns the Codex app-server protocol and subprocess.
package codex

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/catalog"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/requests"
	codexsession "github.com/n-r-w/subfleet/internal/infra/driver/codex/session"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	discovery "github.com/n-r-w/subfleet/internal/usecase/catalog"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// operations groups the independent Codex app-server lifecycle stages for one version route.
type operations struct {
	// validateExtraArgs rejects operator extra_args that conflict with driver-owned flags or policy.
	validateExtraArgs func(args []string) error
	// launch spawns the Codex app-server subprocess and starts its protocol loop.
	launch func(
		ctx context.Context,
		snapshot launch.Plan,
		req executionuc.LaunchRequest,
		events chan<- executionuc.DriverEvent,
		ops operations,
	) (*handle, error)
	// acquire negotiates JSON-RPC and starts or resumes the native thread.
	acquire func(s *protocol, ctx context.Context, saved string) error
	// submit sends a managed or unmanaged input on the active protocol state.
	submit func(s *protocol, handleCtx, ctx context.Context, input executionuc.Input) error
	// observe handles incoming notifications for guidance delivery and turn settlement.
	observe func(s *protocol, ctx context.Context) func(framing.Envelope) error
	// answerRequest builds the non-interactive reply payload for a server-initiated request.
	answerRequest func(method string) map[string]any
	// interrupt cancels the active native turn and drains its terminal events.
	interrupt func(s *protocol, ctx context.Context) error
	// quotaPush receives passive rate-limit updates from active sessions when configured.
	quotaPush func(quotauc.PushObservation)
}

// Service prepares, launches and continues Codex conversations.
type Service struct {
	// compatibility selects version-specific operations for installed Codex CLIs.
	compatibility compat.Compatibility[operations]
	// clientVersion identifies Subfleet during Codex app-server handshakes.
	clientVersion string
	// quotaPush receives passive rate-limit updates from active handles; registered during assembly before launch.
	quotaPush func(quotauc.PushObservation)
}

var (
	_ discovery.AvailabilityChecker = (*Service)(nil)
	_ executionuc.Driver            = (*Service)(nil)
	_ executionuc.ManagedDriver     = (*Service)(nil)
	_ executionuc.CatalogProber     = (*Service)(nil)
	_ executionuc.LiveRefreshDriver = (*Service)(nil)
	_ executionuc.WaitLimitedDriver = (*Service)(nil)
	_ textgenuc.Generator           = (*Service)(nil)
	_ quotauc.Collector             = (*Service)(nil)
	_ quotauc.PushCollector         = (*Service)(nil)
)

// ManagedWaitLimit leaves one minute for overhead before the managed bridge deadline.
func (*Service) ManagedWaitLimit(executionuc.PreparedLaunch) mo.Option[time.Duration] {
	return mo.Some(launch.ManagedBridgeTimeout - time.Minute)
}

// New constructs the Codex adapter with its production CLI compatibility routes and client version.
func New(clientVersion string) *Service {
	svc := newWithCompatibility(defaultCompatibility(clientVersion))
	svc.clientVersion = clientVersion
	return svc
}

// newWithCompatibility constructs a Codex adapter with an explicit compatibility table.
func newWithCompatibility(compatibility compat.Compatibility[operations]) *Service {
	return &Service{
		compatibility: compatibility,
		clientVersion: "",
		quotaPush:     nil,
	}
}

// CheckAvailability identifies the local CLI and selects its app-server handler.
func (s *Service) CheckAvailability(ctx context.Context, backend config.Backend) catalog.Availability {
	env, err := launch.Env(backend)
	if err != nil {
		return catalog.Availability{
			Failure:   err,
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}
	}
	backend.Env = env
	status := compat.ProbeVersion(ctx, backend, s.compatibility)
	if warning := forwardingWarning(env); warning != "" {
		if status.Warning != "" {
			status.Warning += " "
		}
		status.Warning += warning
	}
	return status
}

// defaultCompatibility returns the production Codex CLI version-routing table.
func defaultCompatibility(clientVersion string) compat.Compatibility[operations] {
	const (
		minimum  = "0.179.0"
		handler  = "app-server-rpc"
		verified = "0.179.0"
	)
	return compat.MustNewCompatibility(
		minimum,
		[]string{"codex-cli", "codex"},
		[]compat.Route[operations]{{
			Since:      minimum,
			HandlerID:  handler,
			Verified:   []string{verified},
			Operations: defaultOperations(clientVersion),
		}},
	)
}

// defaultOperations returns the production Codex app-server operation set.
func defaultOperations(clientVersion string) operations {
	return operations{
		validateExtraArgs: launch.ValidateExtraArgs,
		launch:            launchProcess,
		acquire: func(s *protocol, ctx context.Context, saved string) error {
			id, err := codexsession.Acquire(
				ctx, &s.transport, s.plan, s.handle.request, s.handle.events, saved, clientVersion,
			)
			if err != nil {
				return err
			}
			s.thread = id
			if s.plan.Bridge.IsSome() && saved == "" && s.plan.LaunchOverride.IsSome() {
				// Sync turn/start defaults to the confirmed thread selection so stale overrides are never replayed.
				if effective, ok := s.transport.EffectiveSelection(); ok {
					s.submission.Plan.Model = effective.Model
					s.submission.Plan.Effort = effective.Thinking
				} else {
					s.submission.Plan.Model = ""
					s.submission.Plan.Effort = ""
				}
			}
			return nil
		},
		submit: func(s *protocol, handleCtx, ctx context.Context, input executionuc.Input) error {
			if s.plan.Bridge.IsSome() {
				return s.submission.SubmitManaged(handleCtx, ctx, input)
			}
			return s.submission.Submit(handleCtx, ctx, input)
		},
		observe: func(s *protocol, ctx context.Context) func(framing.Envelope) error {
			return func(frame framing.Envelope) error {
				if err := s.submission.ObserveGuidance(ctx, frame, s.emit); err != nil {
					return err
				}
				return s.active.Observe(ctx, s.thread, s.handle.request.Epoch, frame, s.emit)
			}
		},
		answerRequest: requests.ServerReply,
		interrupt: func(s *protocol, ctx context.Context) error {
			return s.submission.Interrupt(ctx)
		},
		quotaPush: nil,
	}
}
