package acp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/manageddef"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// protocolName identifies ACP in subprocess diagnostics.
const protocolName = "ACP"

// PrepareLaunch captures immutable ACP launch settings and binds the configured executable.
func (s *Service) PrepareLaunch(
	ctx context.Context,
	settings executionuc.LaunchSettings,
	physicalCWD string,
) (executionuc.PreparedLaunch, error) {
	instructions, err := common.ReadInstructions(settings.Role.Instructions, settings.Role.InstructionsFile)
	if err != nil {
		return executionuc.PreparedLaunch{}, fmt.Errorf("read role instructions: %w", err)
	}
	var roleOpts agentSettings
	if len(settings.Role.Settings) != 0 {
		if err = json.Unmarshal(settings.Role.Settings, &roleOpts); err != nil {
			return executionuc.PreparedLaunch{}, fmt.Errorf("decode ACP role settings: %w", err)
		}
	}
	managedName := ""
	if settings.ManagedAgent != "" {
		def, defErr := manageddef.DecodeManagedDefinition(managedDefinitionPrefix, settings.ManagedAgent)
		if defErr != nil {
			return executionuc.PreparedLaunch{}, fmt.Errorf("decode ACP managed agent: %w", defErr)
		}
		managedName = def.Name
	}
	return s.prepare(ctx, physicalCWD, settings.ManagedAgent, LaunchSnapshot{
		Profile:         settings.Backend.Profile,
		Executable:      settings.Backend.Bin,
		ExtraArgs:       slices.Clone(settings.Backend.ExtraArgs),
		Env:             settings.Backend.Env,
		Model:           settings.Role.Model,
		Thinking:        settings.Role.Thinking,
		Mode:            roleOpts.Mode,
		Instructions:    instructions,
		ManagedAgent:    managedName,
		BackendSettings: slices.Clone(settings.Backend.Settings),
		RoleSettings:    slices.Clone(roleOpts.ProfileSettings),
	})
}

// PrepareManaged captures backend and root defaults without delegated role or bridge material.
func (s *Service) PrepareManaged(
	ctx context.Context, settings executionuc.ManagedSettings, cwd string,
) (executionuc.PreparedLaunch, error) {
	return s.prepare(ctx, cwd, "", LaunchSnapshot{
		Profile:         settings.Backend.Profile,
		Executable:      settings.Backend.Bin,
		ExtraArgs:       slices.Clone(settings.Backend.ExtraArgs),
		Env:             settings.Backend.Env,
		Model:           settings.Choice.Model,
		Thinking:        settings.Choice.Thinking,
		Instructions:    settings.Choice.Instructions,
		BackendSettings: slices.Clone(settings.Backend.Settings),
		Mode:            "",
		ManagedAgent:    "",
		RoleSettings:    nil,
	})
}

// prepare merges profile environment defaults, binds the executable, and marshals the launch snapshot.
func (s *Service) prepare(
	ctx context.Context, cwd, definition string, snapshot LaunchSnapshot,
) (executionuc.PreparedLaunch, error) {
	reg, err := s.lookupProfile(snapshot.Profile)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	snapshot.Env = mergeProfileEnv(reg.DefaultEnv, snapshot.Env)
	binding, err := reg.Profile.BindLaunch(ctx, snapshot.Executable, cwd, snapshot.Env, snapshot.ExtraArgs)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return executionuc.PreparedLaunch{}, fmt.Errorf("encode ACP launch snapshot: %w", err)
	}
	return executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        binding.HandlerID,
		InstalledVersion: binding.InstalledVersion,
		Snapshot:         data,
		ManagedAgent:     definition,
	}, nil
}

// PrepareResume re-binds the saved ACP executable without adopting current role configuration.
func (s *Service) PrepareResume(
	ctx context.Context,
	saved executionuc.PreparedLaunch,
	physicalCWD string,
) (executionuc.PreparedLaunch, error) {
	snapshot, err := decodeLaunchSnapshot(saved.Snapshot)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	reg, err := s.lookupProfile(snapshot.Profile)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	binding, err := reg.Profile.BindLaunch(ctx, snapshot.Executable, physicalCWD, snapshot.Env, snapshot.ExtraArgs)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	saved.HandlerID = binding.HandlerID
	saved.InstalledVersion = binding.InstalledVersion
	return saved, nil
}

// ValidateSaved validates a persisted ACP launch snapshot and handler binding without spawning.
func (s *Service) ValidateSaved(saved executionuc.PreparedLaunch) error {
	snapshot, err := decodeLaunchSnapshot(saved.Snapshot)
	if err != nil {
		return err
	}
	reg, err := s.lookupProfile(snapshot.Profile)
	if err != nil {
		return err
	}
	return reg.Profile.ValidateBinding(saved.HandlerID, saved.InstalledVersion, snapshot.ExtraArgs)
}

// authorizePreparation checks the acquiring attempt before each launch or session setup effect.
func authorizePreparation(
	ctx context.Context, req executionuc.LaunchRequest, events chan<- executionuc.DriverEvent,
) error {
	ev := executionuc.NewBarrierEvent(executionuc.PrepareEffect, req.Epoch).ForAttempt(req.AttemptID)
	if err := ev.Publish(ctx, events); err != nil {
		return err
	}
	return ctx.Err()
}

// Launch spawns the ACP stdio subprocess with launch-marker teardown and starts its protocol loop.
func (s *Service) Launch(
	ctx context.Context,
	prepared executionuc.PreparedLaunch,
	req executionuc.LaunchRequest,
	events chan<- executionuc.DriverEvent,
) (executionuc.AgentHandle, error) {
	snapshot, reg, err := s.resolveLaunch(prepared)
	if err != nil {
		return nil, err
	}
	h, err := s.startResolved(ctx, ctx, snapshot, reg, prepared, req, events, mo.None[string]())
	if h == nil {
		return nil, err
	}
	if err != nil {
		return h, err
	}
	if retrier, ok := reg.Profile.(StartupRetrier); ok {
		return newRetryHandle(h, snapshot, retrier, func(opCtx context.Context) (*handle, error) {
			return s.startResolved(ctx, opCtx, snapshot, reg, prepared, req, events, mo.None[string]())
		}), nil
	}
	return h, nil
}

// resolveLaunch decodes the saved ACP launch snapshot and locates its registered profile.
func (s *Service) resolveLaunch(prepared executionuc.PreparedLaunch) (LaunchSnapshot, ProfileRegistration, error) {
	snapshot, err := decodeLaunchSnapshot(prepared.Snapshot)
	if err != nil {
		return LaunchSnapshot{}, ProfileRegistration{}, err
	}
	reg, err := s.lookupProfile(snapshot.Profile)
	if err != nil {
		return LaunchSnapshot{}, ProfileRegistration{}, err
	}
	return snapshot, reg, nil
}

// startResolved validates the resolved launch configuration, restores managed definitions if needed,
// spawns the subprocess, and starts its handle. handleCtx bounds the spawned handle's lifetime,
// while opCtx bounds pre-spawn authorization and setup checks.
func (s *Service) startResolved(
	handleCtx, opCtx context.Context,
	snapshot LaunchSnapshot,
	reg ProfileRegistration,
	prepared executionuc.PreparedLaunch,
	req executionuc.LaunchRequest,
	events chan<- executionuc.DriverEvent,
	proof mo.Option[string],
) (*handle, error) {
	if valErr := reg.Profile.ValidateBinding(
		prepared.HandlerID, prepared.InstalledVersion, snapshot.ExtraArgs,
	); valErr != nil {
		return nil, valErr
	}
	resolvedBin, err := proc.LookPath(snapshot.Executable, snapshot.Env)
	if err != nil {
		return nil, err
	}
	if prepared.ManagedAgent != "" {
		if authErr := authorizePreparation(opCtx, req, events); authErr != nil {
			return nil, authErr
		}
		if defErr := s.ensureManagedDefinition(prepared.ManagedAgent, snapshot.ManagedAgent); defErr != nil {
			return nil, defErr
		}
	}
	if authErr := authorizePreparation(opCtx, req, events); authErr != nil {
		return nil, authErr
	}
	launchCtx := LaunchContext{
		Snapshot:  snapshot,
		SessionID: req.ID,
		CWD:       req.PhysicalCWD,
	}
	sess, err := reg.Profile.PrepareSession(launchCtx)
	if err != nil {
		return nil, err
	}
	args, binding, err := launchProcessArgs(req, sess, proof.IsSome())
	if err != nil {
		return nil, errors.Join(err, sess.Close())
	}
	label := reg.Label
	if label == "" {
		label = string(snapshot.Profile)
	}
	if err = authorizePreparation(opCtx, req, events); err != nil {
		return nil, errors.Join(err, sess.Close())
	}
	process, spawnErr := proc.StartProcess(
		opCtx,
		label,
		protocolName,
		resolvedBin,
		req.PhysicalCWD,
		args,
		snapshot.Env,
		binding,
		proc.WithLaunchMarkerTeardown(),
	)
	if process == nil {
		return nil, errors.Join(spawnErr, sess.Close())
	}
	return startHandle(
		handleCtx, process, snapshot, req, events, reg.Profile, sess, s.thinking, s.timeouts, s.clientVersion, proof,
	), spawnErr
}

// launchProcessArgs selects CLI arguments and inherited bridge env for delegated or managed launches.
func launchProcessArgs(req executionuc.LaunchRequest, sess Session, managed bool) (args, binding []string, err error) {
	if !managed {
		args, err = sess.LaunchArgs()
		return args, proc.AgentEnv(req.Agent, req.ID, req.Depth), err
	}
	profile, ok := sess.(ManagedSession)
	if !ok {
		return nil, nil, errors.New("ACP profile does not provide non-interactive managed sessions")
	}
	args, err = profile.ManagedLaunchArgs()
	return args, proc.ManagedEnv(""), err
}

// ensureManagedDefinition verifies or atomically recreates a captured managed definition before launch.
func (s *Service) ensureManagedDefinition(encoded, expectedName string) error {
	def, err := manageddef.DecodeManagedDefinition(managedDefinitionPrefix, encoded)
	if err != nil {
		return fmt.Errorf("decode ACP managed definition: %w", err)
	}
	if expectedName != "" && def.Name != expectedName {
		return fmt.Errorf("ACP managed definition name %q does not match saved launch %q", def.Name, expectedName)
	}
	installed, writeErr := def.Materialize()
	if info, created := installed.Get(); created {
		s.installed.Record(def, info)
	}
	if writeErr != nil {
		return fmt.Errorf("restore ACP managed definition %q: %w", def.Name, writeErr)
	}
	return nil
}

// decodeLaunchSnapshot unmarshals the persisted ACP launch snapshot bytes.
func decodeLaunchSnapshot(raw []byte) (LaunchSnapshot, error) {
	var snapshot LaunchSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return LaunchSnapshot{}, fmt.Errorf("decode ACP launch snapshot: %w", err)
	}
	if snapshot.Executable == "" {
		return LaunchSnapshot{}, errors.New("ACP launch snapshot has empty executable")
	}
	return snapshot, nil
}

// closeSession closes a per-launch profile session safely.
func closeSession(sess Session) error {
	if sess == nil {
		return nil
	}
	return sess.Close()
}
