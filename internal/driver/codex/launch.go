package codex

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/n-r-w/subfleet-go/internal/domain/config"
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
	cwd string,
) (session.PreparedLaunch, error) {
	snapshot, err := captureLaunch(settings)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return session.PreparedLaunch{}, fmt.Errorf("encode Codex launch: %w", err)
	}
	saved := session.PreparedLaunch{Driver: driver.CodexAppServer, HandlerID: "", InstalledVersion: "", Snapshot: data}
	return snapshot.bind(ctx, saved, cwd)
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
	instructions, err := developerInstructions(role)
	if err != nil {
		return launchSnapshot{}, err
	}
	return launchSnapshot{
		Executable: executable, ExtraArgs: settings.Backend.ExtraArgs, Env: env, Mode: options.Mode,
		Model: role.Model, Effort: role.Thinking, Instructions: instructions,
	}, nil
}

// developerInstructions combines the configured inline text and file contents in that order.
func developerInstructions(role config.Agent) (string, error) {
	var parts []string
	if role.Instructions != "" {
		parts = append(parts, role.Instructions)
	}
	if role.InstructionsFile != "" {
		data, err := os.ReadFile(role.InstructionsFile)
		if err != nil {
			return "", fmt.Errorf("read Codex instructions: %w", err)
		}
		if len(data) > 0 {
			parts = append(parts, string(data))
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

// PrepareResume reprobes the saved executable without selecting current role options.
func (*Service) PrepareResume(
	ctx context.Context,
	saved session.PreparedLaunch,
	cwd string,
) (session.PreparedLaunch, error) {
	snapshot, err := decodeLaunch(saved)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	return snapshot.bind(ctx, saved, cwd)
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
	process, spawnErr := common.StartProcess(ctx, name, appServer, snapshot.Executable, req.CWD, args, snapshot.Env,
		common.AgentEnv(req.Agent, req.ID, req.Depth))
	if process == nil {
		return nil, spawnErr
	}
	return startHandle(ctx, process, snapshot, req, events), spawnErr
}
