package pi

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// PrepareLaunch resolves the configured executable and captures structured settings without spawning RPC.
func (s *Service) PrepareLaunch(
	ctx context.Context,
	settings executionuc.LaunchSettings,
	physicalCWD string,
) (executionuc.PreparedLaunch, error) {
	var options agentSettings
	if err := json.Unmarshal(settings.Role.Settings, &options); err != nil {
		return executionuc.PreparedLaunch{}, fmt.Errorf("decode Pi role settings: %w", err)
	}
	snapshot, err := captureBackend(settings.Backend, false)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	role := settings.Role
	snapshot.SessionDir = cmp.Or(options.SessionDir, snapshot.SessionDir)
	snapshot.Model, snapshot.Thinking = role.Model, role.Thinking
	snapshot.Tools, snapshot.ExcludeTools = slices.Clone(role.Tools), slices.Clone(role.ExcludeTools)
	snapshot.UseAgent = options.UseAgent
	snapshot.Instructions, snapshot.InstructionsFile = role.Instructions, role.InstructionsFile
	snapshot.ReplaceSystemPrompt = options.ReplaceSystemPrompt
	return s.prepare(ctx, snapshot, physicalCWD)
}

// PrepareManaged captures the installation and root choices without a delegated role or bridge proof.
func (s *Service) PrepareManaged(
	ctx context.Context, settings executionuc.ManagedSettings, cwd string,
) (executionuc.PreparedLaunch, error) {
	snapshot, err := captureBackend(settings.Backend, true)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	snapshot.Model, snapshot.Thinking = settings.Choice.Model, settings.Choice.Thinking
	if tools, ok := settings.Choice.Tools.Get(); ok {
		snapshot.HasTools = true
		snapshot.Tools = slices.Clone(tools)
	}
	if excludeTools, ok := settings.Choice.ExcludeTools.Get(); ok {
		snapshot.ExcludeTools = slices.Clone(excludeTools)
	}
	snapshot.Instructions = settings.Choice.Instructions
	return s.prepare(ctx, snapshot, cwd)
}

// prepare encodes the launch snapshot, probes the executable, and validates extra arguments.
func (s *Service) prepare(
	ctx context.Context, snapshot launch.Snapshot, physicalCWD string,
) (executionuc.PreparedLaunch, error) {
	data, err := json.Marshal(snapshot)
	if err != nil {
		return executionuc.PreparedLaunch{}, fmt.Errorf("encode Pi launch: %w", err)
	}
	binding, ops := compat.ProbeExecutable(ctx, snapshot.Executable, physicalCWD, snapshot.Env, s.compatibility)
	if binding.Failure != nil {
		return executionuc.PreparedLaunch{}, binding.Failure
	}
	if argErr := ops.validateExtraArgs(snapshot.ExtraArgs); argErr != nil {
		return executionuc.PreparedLaunch{}, argErr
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

// captureBackend freezes installation settings for the selected launch mode.
func captureBackend(settings config.Backend, managed bool) (launch.Snapshot, error) {
	var backend backendSettings
	if err := json.Unmarshal(settings.Settings, &backend); err != nil {
		return launch.Snapshot{}, fmt.Errorf("decode Pi installation settings: %w", err)
	}
	path, err := proc.LookPath(settings.Bin, settings.Env)
	if err != nil {
		return launch.Snapshot{}, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return launch.Snapshot{}, fmt.Errorf("resolve Pi executable: %w", err)
	}
	var extensions []string
	if managed {
		extensions = backend.ManagedExtensions
	}
	return launch.Snapshot{
		Executable:          path,
		ExtraArgs:           slices.Clone(settings.ExtraArgs),
		ManagedExtensions:   extensions,
		Env:                 settings.Env,
		SessionDir:          backend.SessionDir,
		Model:               "",
		Thinking:            "",
		HasTools:            false,
		Tools:               nil,
		ExcludeTools:        nil,
		UseAgent:            "",
		Instructions:        "",
		InstructionsFile:    "",
		ReplaceSystemPrompt: false,
	}, nil
}
