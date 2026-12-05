package codex

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet-go/internal/domain/driver"
	"github.com/n-r-w/subfleet-go/internal/driver/codex/launch"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// PrepareLaunch resolves the configured executable and binds the protocol before spawn.
func (s *Service) PrepareLaunch(
	ctx context.Context,
	settings session.LaunchSettings,
	physicalCWD string,
) (session.PreparedLaunch, error) {
	snapshot, err := launch.Capture(settings)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return session.PreparedLaunch{}, fmt.Errorf("encode Codex launch: %w", err)
	}
	saved := session.PreparedLaunch{
		Driver:           driver.CodexAppServer,
		HandlerID:        "",
		InstalledVersion: "",
		Snapshot:         data,
		ManagedAgent:     "",
	}
	return s.bind(ctx, snapshot, saved, physicalCWD)
}

// PrepareResume reprobes the saved executable without selecting current role options.
func (s *Service) PrepareResume(
	ctx context.Context,
	saved session.PreparedLaunch,
	physicalCWD string,
) (session.PreparedLaunch, error) {
	snapshot, err := launch.Decode(saved)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	return s.bind(ctx, snapshot, saved, physicalCWD)
}

// bind selects the protocol handler for the resolved executable and validates extra_args under that route.
func (s *Service) bind(
	ctx context.Context,
	snapshot launch.Snapshot,
	saved session.PreparedLaunch,
	cwd string,
) (session.PreparedLaunch, error) {
	binding, ops := common.ProbeExecutable(ctx, snapshot.Executable, cwd, snapshot.Env, s.compatibility)
	if binding.Failure != nil {
		return session.PreparedLaunch{}, binding.Failure
	}
	if err := ops.validateExtraArgs(snapshot.ExtraArgs); err != nil {
		return session.PreparedLaunch{}, err
	}
	saved.HandlerID, saved.InstalledVersion = binding.HandlerID, binding.Version
	return saved, nil
}

// ValidateSaved checks the persisted Codex launch without probing or starting the executable.
func (s *Service) ValidateSaved(saved session.PreparedLaunch) error {
	snapshot, err := launch.Decode(saved)
	ops, bindErr := s.compatibility.ResolveBinding(saved.HandlerID, saved.InstalledVersion)
	if bindErr != nil {
		return errors.Join(err, bindErr)
	}
	return errors.Join(err, ops.validateExtraArgs(snapshot.ExtraArgs))
}

// Launch opens the owned app-server pipes; acquisition uses the worker's cancellable command context.
func (s *Service) Launch(
	ctx context.Context, prepared session.PreparedLaunch, req session.LaunchRequest, events chan<- session.DriverEvent,
) (session.AgentHandle, error) {
	ops, err := s.compatibility.ResolveBinding(prepared.HandlerID, prepared.InstalledVersion)
	if err != nil {
		return nil, err
	}
	snapshot, err := launch.Decode(prepared)
	if err != nil {
		return nil, err
	}
	if argErr := ops.validateExtraArgs(snapshot.ExtraArgs); argErr != nil {
		return nil, argErr
	}
	h, spawnErr := ops.launch(ctx, snapshot, req, events, ops)
	if h == nil {
		return nil, spawnErr
	}
	return h, spawnErr
}

// launchProcess starts the Codex stdio app-server subprocess and its protocol loop.
func launchProcess(
	ctx context.Context,
	snapshot launch.Snapshot,
	req session.LaunchRequest,
	events chan<- session.DriverEvent,
	ops operations,
) (*handle, error) {
	process, spawnErr := launch.StartAppServer(ctx, snapshot, req)
	if process == nil {
		return nil, spawnErr
	}
	return startHandle(ctx, process, snapshot, req, events, ops), spawnErr
}
