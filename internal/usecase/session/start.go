package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/n-r-w/subfleet-go/internal/controller/mcp"
)

// errClosing reports that no new work can be admitted.
var errClosing = errors.New("session service is shutting down")

// Start reserves durable identity and returns when the actor commits native acknowledgment.
func (s *Service) Start(ctx context.Context, req mcp.StartRequest) (string, error) {
	owner, err := s.owner(ctx, req.Token)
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
	settings, err := s.catalog.SelectLaunch(req.Caller, req.Agent, req.Depth)
	if err != nil {
		return "", classifyLaunchRejection(err)
	}
	adapter, ok := s.drivers[settings.Backend.Driver]
	if !ok {
		return "", fmt.Errorf("start is not implemented for driver %q", settings.Backend.Driver)
	}
	physical, err := s.dirs.ResolveWorkingDirectory(req.CWD)
	if err != nil {
		return "", mcp.InvalidWorkingDirectory.WithCause(err)
	}
	directory := ProjectDirectory{Authored: req.CWD, Physical: physical}
	prepared, err := adapter.PrepareLaunch(ctx, settings, directory)
	if err != nil {
		return "", fmt.Errorf("prepare backend %q: %w", settings.Role.Backend, err)
	}
	if !s.admitActor() {
		return "", errClosing
	}
	view, err := s.repo.CreateSession(
		ctx,
		NewSession{
			Owner:       owner,
			CWD:         directory.Authored,
			PhysicalCWD: directory.Physical,
			Description: req.Description,
			Settings:    settings,
			Prepared:    prepared,
			CreatedAt:   time.Now(),
		},
	)
	s.mu.Lock()
	s.reserving--
	if err != nil {
		s.broadcastLocked()
		s.mu.Unlock()
		s.actors.Done()
		return "", fmt.Errorf("reserve session: %w", err)
	}
	launch := SavedLaunch{
		Request: LaunchRequest{
			ID:          view.ID,
			CWD:         directory.Authored,
			Agent:       req.Agent,
			Depth:       settings.Depth,
			Epoch:       0,
			BackendID:   "",
			Observation: "",
		},
		Prepared:       prepared,
		IdleTTLSeconds: settings.IdleTTLSeconds,
		PromptNumber:   1,
		CleanupBlocked: false,
	}
	a := newActor(s, view)
	a.saved, a.adapter = launch, adapter
	started := newCommand(startCommand, req.Prompt)
	a.pending = append(a.pending, started)
	s.resident[view.ID] = a
	s.broadcastLocked()
	s.mu.Unlock()
	go a.run(context.WithoutCancel(ctx))
	if _, startErr := started.wait(ctx); startErr != nil {
		return "", startErr
	}
	return view.LocalID, nil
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
