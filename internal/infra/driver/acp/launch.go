package acp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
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
	reg, err := s.lookupProfile(settings.Backend.Profile)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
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
	env := mergeProfileEnv(reg.DefaultEnv, settings.Backend.Env)
	binding, err := reg.Profile.BindLaunch(ctx, settings.Backend.Bin, physicalCWD, env, settings.Backend.ExtraArgs)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	snapshot := LaunchSnapshot{
		Profile:         settings.Backend.Profile,
		Executable:      settings.Backend.Bin,
		ExtraArgs:       slices.Clone(settings.Backend.ExtraArgs),
		Env:             maps.Clone(env),
		Model:           settings.Role.Model,
		Thinking:        settings.Role.Thinking,
		Mode:            roleOpts.Mode,
		Instructions:    instructions,
		ManagedAgent:    managedName,
		BackendSettings: slices.Clone(settings.Backend.Settings),
		RoleSettings:    slices.Clone(roleOpts.ProfileSettings),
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
		ManagedAgent:     settings.ManagedAgent,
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
	snapshot, err := decodeLaunchSnapshot(prepared.Snapshot)
	if err != nil {
		return nil, err
	}
	reg, err := s.lookupProfile(snapshot.Profile)
	if err != nil {
		return nil, err
	}
	if valErr := reg.Profile.ValidateBinding(
		prepared.HandlerID, prepared.InstalledVersion, snapshot.ExtraArgs,
	); valErr != nil {
		return nil, valErr
	}
	resolvedBin, err := compat.LookPath(snapshot.Executable, snapshot.Env)
	if err != nil {
		return nil, err
	}
	if prepared.ManagedAgent != "" {
		if authErr := authorizePreparation(ctx, req, events); authErr != nil {
			return nil, authErr
		}
		if defErr := s.ensureManagedDefinition(prepared.ManagedAgent, snapshot.ManagedAgent); defErr != nil {
			return nil, defErr
		}
	}
	if authErr := authorizePreparation(ctx, req, events); authErr != nil {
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
	args, err := sess.LaunchArgs()
	if err != nil {
		return nil, errors.Join(err, sess.Close())
	}
	label := reg.Label
	if label == "" {
		label = string(snapshot.Profile)
	}
	if err = authorizePreparation(ctx, req, events); err != nil {
		return nil, errors.Join(err, sess.Close())
	}
	process, spawnErr := proc.StartProcess(
		ctx,
		label,
		protocolName,
		resolvedBin,
		req.PhysicalCWD,
		args,
		snapshot.Env,
		proc.AgentEnv(req.Agent, req.ID, req.Depth),
		proc.WithLaunchMarkerTeardown(),
	)
	if process == nil {
		return nil, errors.Join(spawnErr, sess.Close())
	}
	return startHandle(
		ctx, process, snapshot, req, events, reg.Profile, sess, s.timeouts, s.clientVersion,
	), spawnErr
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
