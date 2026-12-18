package codex

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// PrepareLaunch resolves the configured executable and binds the protocol before spawn.
func (s *Service) PrepareLaunch(
	ctx context.Context,
	settings executionuc.LaunchSettings,
	physicalCWD string,
) (executionuc.PreparedLaunch, error) {
	snapshot, err := launch.Capture(settings)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return executionuc.PreparedLaunch{}, fmt.Errorf("encode Codex launch: %w", err)
	}
	saved := executionuc.PreparedLaunch{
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
	saved executionuc.PreparedLaunch,
	physicalCWD string,
) (executionuc.PreparedLaunch, error) {
	snapshot, err := launch.Decode(saved)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	return s.bind(ctx, snapshot, saved, physicalCWD)
}

// bind selects the protocol handler for the resolved executable and validates extra_args under that route.
func (s *Service) bind(
	ctx context.Context,
	snapshot launch.Snapshot,
	saved executionuc.PreparedLaunch,
	cwd string,
) (executionuc.PreparedLaunch, error) {
	binding, ops := compat.ProbeExecutable(ctx, snapshot.Executable, cwd, snapshot.Env, s.compatibility)
	if binding.Failure != nil {
		return executionuc.PreparedLaunch{}, binding.Failure
	}
	if err := ops.validateExtraArgs(snapshot.ExtraArgs); err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	saved.HandlerID, saved.InstalledVersion = binding.HandlerID, binding.Version
	return saved, nil
}

// ValidateSaved checks the persisted Codex launch without probing or starting the executable.
func (s *Service) ValidateSaved(saved executionuc.PreparedLaunch) error {
	snapshot, err := launch.Decode(saved)
	ops, bindErr := s.compatibility.ResolveBinding(saved.HandlerID, saved.InstalledVersion)
	if bindErr != nil {
		return errors.Join(err, bindErr)
	}
	return errors.Join(err, ops.validateExtraArgs(snapshot.ExtraArgs))
}

// Launch opens the owned app-server pipes; acquisition uses the worker's cancellable command context.
func (s *Service) Launch(
	ctx context.Context,
	prepared executionuc.PreparedLaunch,
	req executionuc.LaunchRequest,
	events chan<- executionuc.DriverEvent,
) (executionuc.AgentHandle, error) {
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
	req executionuc.LaunchRequest,
	events chan<- executionuc.DriverEvent,
	ops operations,
) (*handle, error) {
	spawn := executionuc.NewBarrierEvent(executionuc.PrepareEffect, req.Epoch).ForAttempt(req.AttemptID)
	if err := spawn.Publish(ctx, events); err != nil {
		return nil, err
	}
	process, spawnErr := launch.StartAppServer(ctx, snapshot, req)
	if process == nil {
		return nil, spawnErr
	}
	return startHandle(ctx, process, snapshot, req, events, ops), spawnErr
}
