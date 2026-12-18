package pi

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// PrepareLaunch resolves the configured executable and captures structured settings without spawning RPC.
func (s *Service) PrepareLaunch(
	ctx context.Context,
	settings executionuc.LaunchSettings,
	physicalCWD string,
) (executionuc.PreparedLaunch, error) {
	snapshot, err := captureLaunch(settings)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	binding, ops := compat.ProbeExecutable(ctx, snapshot.Executable, physicalCWD, snapshot.Env, s.compatibility)
	if binding.Failure != nil {
		return executionuc.PreparedLaunch{}, binding.Failure
	}
	if argErr := ops.validateExtraArgs(snapshot.ExtraArgs); argErr != nil {
		return executionuc.PreparedLaunch{}, argErr
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return executionuc.PreparedLaunch{}, fmt.Errorf("encode Pi launch: %w", err)
	}
	return executionuc.PreparedLaunch{
		Driver:           driver.PiRPC,
		HandlerID:        binding.HandlerID,
		InstalledVersion: binding.Version,
		Snapshot:         data,
		ManagedAgent:     "",
	}, nil
}

// PrepareResume reprobes the saved executable and validates saved arguments under the newly selected route.
func (s *Service) PrepareResume(
	ctx context.Context,
	saved executionuc.PreparedLaunch,
	physicalCWD string,
) (executionuc.PreparedLaunch, error) {
	snapshot, err := launch.DecodeSnapshot(saved.Snapshot)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	binding, ops := compat.ProbeExecutable(ctx, snapshot.Executable, physicalCWD, snapshot.Env, s.compatibility)
	if binding.Failure != nil {
		return executionuc.PreparedLaunch{}, binding.Failure
	}
	if argErr := ops.validateExtraArgs(snapshot.ExtraArgs); argErr != nil {
		return executionuc.PreparedLaunch{}, argErr
	}
	saved.HandlerID, saved.InstalledVersion = binding.HandlerID, binding.Version
	return saved, nil
}

// ValidateSaved checks the persisted Pi launch without probing or starting the executable.
func (s *Service) ValidateSaved(saved executionuc.PreparedLaunch) error {
	snapshot, err := launch.DecodeSnapshot(saved.Snapshot)
	ops, bindErr := s.compatibility.ResolveBinding(saved.HandlerID, saved.InstalledVersion)
	if bindErr != nil {
		return errors.Join(err, bindErr)
	}
	return errors.Join(err, ops.validateExtraArgs(snapshot.ExtraArgs))
}

// Launch opens the saved conversation or commits a new native identity before spawning.
func (s *Service) Launch(
	ctx context.Context,
	prepared executionuc.PreparedLaunch,
	req executionuc.LaunchRequest,
	events chan<- executionuc.DriverEvent,
) (executionuc.AgentHandle, error) {
	snapshot, err := launch.DecodeSnapshot(prepared.Snapshot)
	if err != nil {
		return nil, err
	}
	ops, err := s.compatibility.ResolveBinding(prepared.HandlerID, prepared.InstalledVersion)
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

// captureLaunch resolves the executable and immutable structured role and backend settings.
func captureLaunch(settings executionuc.LaunchSettings) (launch.Snapshot, error) {
	var backend backendSettings
	if err := json.Unmarshal(settings.Backend.Settings, &backend); err != nil {
		return launch.Snapshot{}, fmt.Errorf("decode Pi installation settings: %w", err)
	}
	var options agentSettings
	role := settings.Role
	if err := json.Unmarshal(role.Settings, &options); err != nil {
		return launch.Snapshot{}, fmt.Errorf("decode Pi role settings: %w", err)
	}
	path, err := compat.LookPath(settings.Backend.Bin, settings.Backend.Env)
	if err != nil {
		return launch.Snapshot{}, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return launch.Snapshot{}, fmt.Errorf("resolve Pi executable: %w", err)
	}
	return launch.Snapshot{
		Executable:          path,
		ExtraArgs:           slices.Clone(settings.Backend.ExtraArgs),
		Env:                 settings.Backend.Env,
		SessionDir:          cmp.Or(options.SessionDir, backend.SessionDir),
		Model:               role.Model,
		Thinking:            role.Thinking,
		Tools:               slices.Clone(role.Tools),
		ExcludeTools:        slices.Clone(role.ExcludeTools),
		UseAgent:            options.UseAgent,
		Instructions:        role.Instructions,
		InstructionsFile:    role.InstructionsFile,
		ReplaceSystemPrompt: options.ReplaceSystemPrompt,
	}, nil
}
