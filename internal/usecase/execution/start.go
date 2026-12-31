package execution

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// errClosing reports that no new work can be admitted.
var errClosing = errors.New("session service is shutting down")

// Start reserves durable identity and returns when the actor commits native acknowledgment.
func (s *Service) Start(
	ctx context.Context, call mcp.SessionCall, actor delegation.Identity, req mcp.StartRequest,
) (string, error) {
	if strings.TrimSpace(req.Description) == "" {
		const blankDescription = "description must not be blank"
		return "", delegation.BlankDescription.WithDiagnostic(blankDescription)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		const blankPrompt = "prompt must not be blank"
		return "", delegation.BlankPrompt.WithDiagnostic(blankPrompt)
	}
	started := newCommand(startCommand, req.Prompt)
	localID, err := s.reserveStart(ctx, req, call, actor, started)
	if err != nil {
		return "", err
	}
	if _, startErr := started.wait(ctx); startErr != nil {
		return "", startErr
	}
	return localID, nil
}

// reserveStart tracks preparation through the handoff to a single durable reservation.
// Failed eligibility probes must not consume an owner-local ID or create an incomplete launch.
func (s *Service) reserveStart(
	ctx context.Context, req mcp.StartRequest, call mcp.SessionCall, actor delegation.Identity, started command,
) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return "", errClosing
	}
	// SelectLaunch reads only the published in-memory policy. Register that selection
	// before a reload can snapshot the launches that still need protection.
	settings, initial, err := s.catalog.SelectLaunch(actor, req.Agent)
	if err != nil {
		s.mu.Unlock()
		return "", err
	}
	pending := &pendingStart{
		id:     rand.Text(),
		done:   make(chan struct{}),
		kind:   settings.Backend.Driver,
		cancel: cancel,
		ready:  make(chan struct{}),
		ref:    mo.None[driver.AgentReference](),
	}
	s.inFlight[pending] = struct{}{}
	s.actors.Add(1)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		close(pending.done)
		delete(s.inFlight, pending)
		s.signalRegistryLocked()
		s.mu.Unlock()
		s.actors.Done()
	}()

	physical, err := s.dirs.ResolveWorkingDirectory(req.CWD)
	if err != nil {
		close(pending.ready)
		return "", delegation.InvalidWorkingDirectory.WithCause(err)
	}
	if store := s.managed.services.Stops; store != nil {
		if reserveErr := store.ReserveLaunch(
			ctx,
			pending.id,
			call.Owner,
			req.Description,
			physical,
		); reserveErr != nil {
			close(pending.ready)
			return "", reserveErr
		}
		defer func() {
			if cleanupErr := store.ForgetLaunch(context.WithoutCancel(ctx), pending.id); cleanupErr != nil {
				slog.ErrorContext(ctx, "release launch reservation", "error", cleanupErr)
			}
		}()
	}
	reservation, err := s.prepareStart(ctx, req, call, settings, initial, pending, physical)
	if err != nil {
		return "", err
	}
	gitCommonDir, gitErr := s.dirs.ResolveGitCommonDir(ctx, reservation.PhysicalCWD)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	if gitErr != nil {
		slog.WarnContext(ctx, "Git project not recorded for session", "cwd", reservation.PhysicalCWD, "error", gitErr)
	} else {
		reservation.GitCommonDir = gitCommonDir
	}
	return s.installActor(ctx, reservation, started)
}

// installActor hands the complete launch and the already reserved first attempt to its mailbox.
func (s *Service) installActor(ctx context.Context, reservation NewSession, started command) (string, error) {
	view, err := s.repo.CreateSession(ctx, reservation)
	run, assigned := reservation.Assignment.Get()
	if err != nil {
		if assigned {
			const reserve = "reserve assignment"
			s.workflows.ReportWorkflowFailure(ctx, reserve, reservation.Origin(), mo.None[string](), run.ID, err)
		}
		return "", fmt.Errorf("reserve session: %w", err)
	}
	launch := SavedLaunch{
		GitCommonDir: reservation.GitCommonDir,
		Accepted:     false,
		Request: LaunchRequest{
			ID:           view.ID,
			PhysicalCWD:  reservation.PhysicalCWD,
			Agent:        reservation.Settings.Agent,
			Depth:        reservation.Settings.Depth,
			Epoch:        0,
			AttemptID:    0,
			BackendID:    "",
			Observation:  "",
			SessionUsage: mo.None[execution.SessionUsage](),
		},
		Prepared:       reservation.Prepared,
		Backend:        reservation.Settings.Role.Backend,
		Initiator:      reservation.Settings.Initiator,
		Model:          reservation.Settings.Role.Model,
		Thinking:       reservation.Settings.Role.Thinking,
		IdleTTLSeconds: reservation.Settings.IdleTTLSeconds,
		PromptNumber:   1,
		CleanupBlocked: false,
	}
	a := newActor(s, view)
	a.saved, a.adapter = launch, s.drivers[reservation.Settings.Backend.Driver]
	started.assignment = reservation.Assignment
	a.pendingRunID = mo.TupleToOption(run.ID, assigned)
	a.pending = append(a.pending, started)
	s.mu.Lock()
	s.actors.Add(1)
	s.resident[view.ID] = a
	s.mu.Unlock()
	s.live.ExecutionCommitted(view.ID)
	if reservation.CallID.IsSome() {
		s.managedNotify(reservation.Owner)
	}
	go a.run(context.WithoutCancel(ctx))
	return view.LocalID, nil
}

// managedNotify wakes subscribers when a managed chat call commits state.
func (s *Service) managedNotify(id string) {
	if s.managed.services.Signals != nil {
		s.managed.services.Signals.CallCommitted(id)
	}
}

// prepareStart resolves the opaque binding without blocking unrelated admissions.
func (s *Service) prepareStart(
	ctx context.Context, req mcp.StartRequest, call mcp.SessionCall, settings LaunchSettings,
	initial mo.Option[workflow.Definition], pending *pendingStart, physical string,
) (NewSession, error) {
	defer close(pending.ready)
	adapter, ok := s.drivers[settings.Backend.Driver]
	if !ok {
		return NewSession{}, fmt.Errorf(
			"start is not implemented for driver %q",
			settings.Backend.Driver,
		)
	}
	prepared, err := adapter.PrepareLaunch(ctx, settings, physical)
	if err != nil {
		return NewSession{}, fmt.Errorf("prepare backend %q: %w", settings.Role.Backend, err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return NewSession{}, ctxErr
	}
	pending.ref = mo.Some(prepared.agentReference())
	assignment := mo.None[workflow.Run]()
	if definition, assigned := initial.Get(); assigned {
		assignment = mo.Some(definition.Start())
	}
	return NewSession{
		Reservation:  pending.id,
		Assignment:   assignment,
		Owner:        call.Owner,
		CallID:       call.ID,
		CWD:          req.CWD,
		PhysicalCWD:  physical,
		GitCommonDir: mo.None[string](),
		Description:  req.Description,
		Settings:     settings,
		Prepared:     prepared,
		CreatedAt:    time.Now(),
	}, nil
}

// BeginShutdown prevents new actors and asks resident actors to release their handles.
func (s *Service) BeginShutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closing {
		s.closing = true
		close(s.shutdown)
		for pending := range s.inFlight {
			pending.cancel()
		}
		for _, a := range s.resident {
			if a.cancelLoad != nil {
				a.cancelLoad()
			}
		}
	}
}

// Close drains actors and retries verified cold releases before storage closes.
func (s *Service) Close(ctx context.Context) error {
	s.BeginShutdown()
	s.actors.Wait()
	return errors.Join(s.cleanupErr, s.releaseColdResources(context.WithoutCancel(ctx)))
}
