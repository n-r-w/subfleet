package codex

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/n-r-w/subfleet-go/internal/domain/driver"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// launchSnapshot keeps the executable and the immutable settings for native continuation.
type launchSnapshot struct {
	Executable   string            `json:"executable"`
	ExtraArgs    []string          `json:"extra_args"`
	Env          map[string]string `json:"env"`
	Mode         string            `json:"mode"`
	Model        string            `json:"model"`
	Effort       string            `json:"effort"`
	Instructions string            `json:"instructions"`
}

// PrepareLaunch resolves the configured executable and binds the protocol before spawn.
func (*Service) PrepareLaunch(
	ctx context.Context,
	settings session.LaunchSettings,
	physicalCWD string,
) (session.PreparedLaunch, error) {
	snapshot, err := captureLaunch(settings)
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
	return snapshot.bind(ctx, saved, physicalCWD)
}

// captureLaunch resolves the selected role and installation without speaking to the native thread.
func captureLaunch(settings session.LaunchSettings) (launchSnapshot, error) {
	env, err := launchEnv(settings.Backend)
	if err != nil {
		return launchSnapshot{}, err
	}
	executable, err := common.LookPath(settings.Backend.Bin, env)
	if err != nil {
		return launchSnapshot{}, err
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		return launchSnapshot{}, fmt.Errorf("resolve Codex executable: %w", err)
	}
	role := settings.Role
	var options agentSettings
	if decodeErr := json.Unmarshal(role.Settings, &options); decodeErr != nil {
		return launchSnapshot{}, fmt.Errorf("read Codex role settings: %w", decodeErr)
	}
	instructions, err := common.ReadInstructions(role.Instructions, role.InstructionsFile)
	if err != nil {
		return launchSnapshot{}, fmt.Errorf("read Codex instructions: %w", err)
	}
	return launchSnapshot{
		Executable:   executable,
		ExtraArgs:    settings.Backend.ExtraArgs,
		Env:          env,
		Mode:         options.Mode,
		Model:        role.Model,
		Effort:       role.Thinking,
		Instructions: instructions,
	}, nil
}

// PrepareResume reprobes the saved executable without selecting current role options.
func (*Service) PrepareResume(
	ctx context.Context,
	saved session.PreparedLaunch,
	physicalCWD string,
) (session.PreparedLaunch, error) {
	snapshot, err := decodeLaunch(saved)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	return snapshot.bind(ctx, saved, physicalCWD)
}

// bind selects the protocol handler for the resolved executable.
func (s launchSnapshot) bind(
	ctx context.Context,
	saved session.PreparedLaunch,
	cwd string,
) (session.PreparedLaunch, error) {
	binding := common.ProbeExecutable(ctx, s.Executable, cwd, s.Env, compatibility())
	if binding.Failure != nil {
		return session.PreparedLaunch{}, binding.Failure
	}
	saved.HandlerID, saved.InstalledVersion = binding.HandlerID, binding.Version
	return saved, nil
}

// ValidateSaved checks the persisted Codex launch without probing or starting the executable.
func (*Service) ValidateSaved(saved session.PreparedLaunch) error {
	_, err := decodeLaunch(saved)
	return errors.Join(err, compatibility().ValidateBinding(saved.HandlerID, saved.InstalledVersion))
}

// decodeLaunch validates saved runtime data without interpreting it as authored YAML.
func decodeLaunch(prepared session.PreparedLaunch) (launchSnapshot, error) {
	var snapshot launchSnapshot
	if err := json.Unmarshal(prepared.Snapshot, &snapshot); err != nil {
		return launchSnapshot{}, fmt.Errorf("decode Codex launch snapshot: %w", err)
	}
	if !filepath.IsAbs(snapshot.Executable) {
		return launchSnapshot{}, fmt.Errorf("invalid saved Codex executable %q", snapshot.Executable)
	}
	switch snapshot.Mode {
	case readOnly, workspaceWrite, fullAccess:
	default:
		return launchSnapshot{}, fmt.Errorf("invalid saved Codex sandbox mode %q", snapshot.Mode)
	}
	if err := validateExtraArgs(snapshot.ExtraArgs); err != nil {
		return launchSnapshot{}, err
	}
	return snapshot, nil
}

// Launch opens the owned app-server pipes; acquisition uses the worker's cancellable command context.
func (*Service) Launch(
	ctx context.Context, prepared session.PreparedLaunch, req session.LaunchRequest, events chan<- session.DriverEvent,
) (session.AgentHandle, error) {
	const name, appServer, stdio = "Codex", "app-server", "--stdio"
	if prepared.HandlerID != handler {
		return nil, fmt.Errorf("unsupported Codex handler %q", prepared.HandlerID)
	}
	snapshot, err := decodeLaunch(prepared)
	if err != nil {
		return nil, err
	}
	args := append(append([]string(nil), snapshot.ExtraArgs...), appServer, stdio)
	process, spawnErr := common.StartProcess(
		ctx,
		name,
		appServer,
		snapshot.Executable,
		req.PhysicalCWD,
		args,
		snapshot.Env,
		common.AgentEnv(req.Agent, req.ID, req.Depth),
	)
	if process == nil {
		return nil, spawnErr
	}
	return startHandle(ctx, process, snapshot, req, events), spawnErr
}
