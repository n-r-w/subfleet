package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// errClosing reports that no new work can be admitted.
var errClosing = errors.New("session service is shutting down")

// Start reserves durable identity and returns when the actor commits native acknowledgment.
func (s *Service) Start(ctx context.Context, req mcp.StartRequest) (string, error) {
	owner, actor, err := s.owner(ctx, req.Credentials)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(req.Description) == "" {
		const blankDescription = "description must not be blank"
		return "", mcp.BlankDescription.WithDiagnostic(blankDescription)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		const blankPrompt = "prompt must not be blank"
		return "", mcp.BlankPrompt.WithDiagnostic(blankPrompt)
	}
	reservation, ref, err := s.prepareStart(ctx, req, owner, actor)
	if err != nil {
		return "", err
	}
	gitCommonDir, gitErr := s.dirs.ResolveGitCommonDir(ctx, reservation.PhysicalCWD)
	if ctxErr := ctx.Err(); ctxErr != nil {
		s.releaseSelection(ref)
		return "", ctxErr
	}
	if gitErr != nil {
		slog.WarnContext(ctx, "Git project not recorded for session", "cwd", reservation.PhysicalCWD, "error", gitErr)
	} else {
		reservation.GitCommonDir = gitCommonDir
	}
	if !s.admitActor() {
		s.releaseSelection(ref)
		return "", errClosing
	}
	view, err := s.repo.CreateSession(ctx, reservation)
	run, assigned := reservation.Assignment.Get()
	s.releaseSelection(ref)
	s.mu.Lock()
	s.reserving--
	if err != nil {
		s.broadcastLocked()
		s.mu.Unlock()
		s.actors.Done()
		if assigned {
			const reserve = "reserve assignment"
			s.workflows.ReportWorkflowFailure(ctx, reserve, reservation.Origin(), mo.None[string](), run.ID, err)
		}
		return "", fmt.Errorf("reserve session: %w", err)
	}
	launch := SavedLaunch{
		GitCommonDir: reservation.GitCommonDir,
		SessionToken: reservation.SessionToken,
		Request: LaunchRequest{
			ID:          view.ID,
			PhysicalCWD: reservation.PhysicalCWD,
			Agent:       req.Agent,
			Depth:       reservation.Settings.Depth,
			Epoch:       0,
			BackendID:   "",
			Observation: "",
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
	started := newCommand(startCommand, req.Prompt)
	started.assignment = reservation.Assignment
	a.pendingRunID = mo.TupleToOption(run.ID, assigned)
	a.pending = append(a.pending, started)
	s.resident[view.ID] = a
	s.broadcastLocked()
	s.signalHistoryLocked(view.ID)
	s.mu.Unlock()
	go a.run(context.WithoutCancel(ctx))
	if _, startErr := started.wait(ctx); startErr != nil {
		return "", startErr
	}
	return view.LocalID, nil
}

// Origin identifies the immediate initiator and workspace even when reservation fails.
func (n NewSession) Origin() state.Origin {
	return state.Origin{
		Initiator:    n.Settings.Initiator,
		CWD:          n.CWD,
		PhysicalCWD:  n.PhysicalCWD,
		GitCommonDir: n.GitCommonDir,
	}
}

// prepareStart registers the launch binding before releasing the selection gate.
func (s *Service) prepareStart(
	ctx context.Context, req mcp.StartRequest, owner string, actor state.Identity,
) (NewSession, driver.AgentReference, error) {
	if err := s.acquireSelection(ctx); err != nil {
		return NewSession{}, driver.AgentReference{}, err
	}
	defer func() { <-s.selection }()
	settings, initial, err := s.catalog.SelectLaunch(actor, req.Agent)
	if err != nil {
		return NewSession{}, driver.AgentReference{}, classifyLaunchRejection(err)
	}
	adapter, ok := s.drivers[settings.Backend.Driver]
	if !ok {
		return NewSession{}, driver.AgentReference{}, fmt.Errorf(
			"start is not implemented for driver %q",
			settings.Backend.Driver,
		)
	}
	physical, err := s.dirs.ResolveWorkingDirectory(req.CWD)
	if err != nil {
		return NewSession{}, driver.AgentReference{}, mcp.InvalidWorkingDirectory.WithCause(err)
	}
	prepared, err := adapter.PrepareLaunch(ctx, settings, physical)
	if err != nil {
		return NewSession{}, driver.AgentReference{}, fmt.Errorf("prepare backend %q: %w", settings.Role.Backend, err)
	}
	ref := prepared.agentReference()
	s.mu.Lock()
	s.inFlight[ref]++
	s.mu.Unlock()
	assignment := mo.None[workflow.Run]()
	if definition, assigned := initial.Get(); assigned {
		assignment = mo.Some(definition.Start())
	}
	return NewSession{
		Assignment:   assignment,
		SessionToken: newBearer(state.SessionPrefix),
		Owner:        owner,
		CWD:          req.CWD,
		PhysicalCWD:  physical,
		GitCommonDir: mo.None[string](),
		Description:  req.Description,
		Settings:     settings,
		Prepared:     prepared,
		CreatedAt:    time.Now(),
	}, ref, nil
}

// classifyLaunchRejection carries a catalog decision across the delegation port without replacing its diagnosis.
func classifyLaunchRejection(err error) error {
	if rejection, ok := errors.AsType[launchRejectionError](err); ok {
		switch rejection.reason {
		case LaunchRoleUnavailable:
			return mcp.UnavailableRole.WithCause(err)
		case LaunchDepthExceeded:
			return mcp.DelegationDepthExceeded.WithCause(err)
		}
	}
	return err
}

// admitActor reserves work before shutdown can begin draining actors.
func (s *Service) admitActor() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return false
	}
	s.actors.Add(1)
	s.reserving++
	return true
}

// BeginShutdown prevents new actors and asks resident actors to release their handles.
func (s *Service) BeginShutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closing {
		s.closing = true
		close(s.shutdown)
	}
}

// Close drains actors and retries verified cold releases before storage closes.
func (s *Service) Close(ctx context.Context) error {
	s.BeginShutdown()
	s.actors.Wait()
	return errors.Join(s.cleanupErr, s.releaseColdResources(context.WithoutCancel(ctx)))
}
