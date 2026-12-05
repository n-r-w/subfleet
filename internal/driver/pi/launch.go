package pi

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/n-r-w/subfleet-go/internal/domain/driver"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/driver/pi/launch"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// PrepareLaunch resolves the configured executable and captures structured settings without spawning RPC.
func (s *Service) PrepareLaunch(
	ctx context.Context,
	settings session.LaunchSettings,
	physicalCWD string,
) (session.PreparedLaunch, error) {
	snapshot, err := captureLaunch(settings)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	binding, ops := common.ProbeExecutable(ctx, snapshot.Executable, physicalCWD, snapshot.Env, s.compatibility)
	if binding.Failure != nil {
		return session.PreparedLaunch{}, binding.Failure
	}
	if argErr := ops.validateExtraArgs(snapshot.ExtraArgs); argErr != nil {
		return session.PreparedLaunch{}, argErr
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return session.PreparedLaunch{}, fmt.Errorf("encode Pi launch: %w", err)
	}
	return session.PreparedLaunch{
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
	saved session.PreparedLaunch,
	physicalCWD string,
) (session.PreparedLaunch, error) {
	snapshot, err := launch.DecodeSnapshot(saved.Snapshot)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	binding, ops := common.ProbeExecutable(ctx, snapshot.Executable, physicalCWD, snapshot.Env, s.compatibility)
	if binding.Failure != nil {
		return session.PreparedLaunch{}, binding.Failure
	}
	if argErr := ops.validateExtraArgs(snapshot.ExtraArgs); argErr != nil {
		return session.PreparedLaunch{}, argErr
	}
	saved.HandlerID, saved.InstalledVersion = binding.HandlerID, binding.Version
	return saved, nil
}

// ValidateSaved checks the persisted Pi launch without probing or starting the executable.
func (s *Service) ValidateSaved(saved session.PreparedLaunch) error {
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
	prepared session.PreparedLaunch,
	req session.LaunchRequest,
	events chan<- session.DriverEvent,
) (session.AgentHandle, error) {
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
func captureLaunch(settings session.LaunchSettings) (launch.Snapshot, error) {
	var backend backendSettings
	if err := json.Unmarshal(settings.Backend.Settings, &backend); err != nil {
		return launch.Snapshot{}, fmt.Errorf("decode Pi installation settings: %w", err)
	}
	var options agentSettings
	role := settings.Role
	if err := json.Unmarshal(role.Settings, &options); err != nil {
		return launch.Snapshot{}, fmt.Errorf("decode Pi role settings: %w", err)
	}
	path, err := common.LookPath(settings.Backend.Bin, settings.Backend.Env)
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
