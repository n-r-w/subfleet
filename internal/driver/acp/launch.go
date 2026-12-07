package acp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/driver/common"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// protocolName identifies ACP in subprocess diagnostics.
const protocolName = "ACP"

// PrepareLaunch captures immutable ACP launch settings and binds the configured executable.
func (s *Service) PrepareLaunch(
	ctx context.Context,
	settings session.LaunchSettings,
	physicalCWD string,
) (session.PreparedLaunch, error) {
	reg, err := s.lookupProfile(settings.Backend.Profile)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	instructions, err := common.ReadInstructions(settings.Role.Instructions, settings.Role.InstructionsFile)
	if err != nil {
		return session.PreparedLaunch{}, fmt.Errorf("read role instructions: %w", err)
	}
	var roleOpts agentSettings
	if len(settings.Role.Settings) != 0 {
		if err = json.Unmarshal(settings.Role.Settings, &roleOpts); err != nil {
			return session.PreparedLaunch{}, fmt.Errorf("decode ACP role settings: %w", err)
		}
	}
	managedName := ""
	if settings.ManagedAgent != "" {
		def, defErr := common.DecodeManagedDefinition(managedDefinitionPrefix, settings.ManagedAgent)
		if defErr != nil {
			return session.PreparedLaunch{}, fmt.Errorf("decode ACP managed agent: %w", defErr)
		}
		managedName = def.Name
	}
	env := mergeProfileEnv(reg.DefaultEnv, settings.Backend.Env)
	binding, err := reg.Profile.BindLaunch(ctx, settings.Backend.Bin, physicalCWD, env, settings.Backend.ExtraArgs)
	if err != nil {
		return session.PreparedLaunch{}, err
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
		return session.PreparedLaunch{}, fmt.Errorf("encode ACP launch snapshot: %w", err)
	}
	return session.PreparedLaunch{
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
	saved session.PreparedLaunch,
	physicalCWD string,
) (session.PreparedLaunch, error) {
	snapshot, err := decodeLaunchSnapshot(saved.Snapshot)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	reg, err := s.lookupProfile(snapshot.Profile)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	binding, err := reg.Profile.BindLaunch(ctx, snapshot.Executable, physicalCWD, snapshot.Env, snapshot.ExtraArgs)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	saved.HandlerID = binding.HandlerID
	saved.InstalledVersion = binding.InstalledVersion
	return saved, nil
}

// ValidateSaved validates a persisted ACP launch snapshot and handler binding without spawning.
func (s *Service) ValidateSaved(saved session.PreparedLaunch) error {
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

// Launch spawns the ACP stdio subprocess with launch-marker teardown and starts its protocol loop.
func (s *Service) Launch(
	ctx context.Context,
	prepared session.PreparedLaunch,
	req session.LaunchRequest,
	events chan<- session.DriverEvent,
) (session.AgentHandle, error) {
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
	resolvedBin, err := common.LookPath(snapshot.Executable, snapshot.Env)
	if err != nil {
		return nil, err
	}
	if restoreErr := s.ensureManagedDefinition(prepared.ManagedAgent, snapshot.ManagedAgent); restoreErr != nil {
		return nil, restoreErr
	}
	logPath, logCleanup, err := s.prepareDiagnosticLog(reg.Profile, req.ID)
	if err != nil {
		return nil, err
	}
	args, err := reg.Profile.LaunchArgs(LaunchContext{
		Snapshot: snapshot,
		CWD:      req.PhysicalCWD,
		LogPath:  logPath,
	})
	if err != nil {
		return nil, errors.Join(err, runCleanup(logCleanup))
	}
	label := reg.Label
	if label == "" {
		label = string(snapshot.Profile)
	}
	process, spawnErr := common.StartProcess(
		ctx,
		label,
		protocolName,
		resolvedBin,
		req.PhysicalCWD,
		args,
		snapshot.Env,
		common.AgentEnv(req.Agent, req.ID, req.Depth),
		common.WithLaunchMarkerTeardown(),
	)
	if process == nil {
		return nil, errors.Join(spawnErr, runCleanup(logCleanup))
	}
	return startHandle(ctx, process, snapshot, req, events, reg.Profile, s.timeouts, logPath, logCleanup), spawnErr
}

// ensureManagedDefinition verifies or atomically recreates a captured managed definition before launch.
func (s *Service) ensureManagedDefinition(encoded, expectedName string) error {
	if encoded == "" {
		return nil
	}
	def, err := common.DecodeManagedDefinition(managedDefinitionPrefix, encoded)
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

// prepareDiagnosticLog prepares an optional per-launch diagnostic log file when supported by the profile.
func (s *Service) prepareDiagnosticLog(
	profile Profile, sessionID string,
) (logPath string, cleanup func() error, err error) {
	dlp, ok := profile.(DiagnosticLogProfile)
	if !ok {
		return "", nil, nil
	}
	return dlp.PrepareLogFile(s.logsDir, sessionID)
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

// runCleanup executes an optional cleanup hook safely.
func runCleanup(fn func() error) error {
	if fn == nil {
		return nil
	}
	return fn()
}
