package tmux

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/n-r-w/subfleet-go/internal/domain/driver"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// privateDirectory limits runtime logs and managed definitions to the daemon user.
const privateDirectory = 0o700

// launchSnapshot freezes the terminal and native options selected for a conversation.
type launchSnapshot struct {
	Profile    driver.ProfileKind `json:"profile"`
	Terminal   string             `json:"tmux_executable"`
	Socket     string             `json:"socket"`
	Executable string             `json:"executable"`
	Backend    backendSettings    `json:"backend"`
	Env        map[string]string  `json:"env"`
	ExtraArgs  []string           `json:"extra_args"`
	Model      string             `json:"model"`
	Effort     string             `json:"effort"`
	Mode       string             `json:"mode"`
	Agent      string             `json:"agent"`
	CWD        string             `json:"cwd"`
}

// PrepareLaunch binds the CLI handler and captures its immutable role and terminal configuration.
func (s *Service) PrepareLaunch(
	ctx context.Context,
	settings session.LaunchSettings,
	directory session.ProjectDirectory,
) (session.PreparedLaunch, error) {
	snapshot, managed, err := s.captureLaunch(settings, directory.Physical)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return session.PreparedLaunch{}, fmt.Errorf("encode terminal launch: %w", err)
	}
	prepared := session.PreparedLaunch{
		Driver: driver.TmuxSession, HandlerID: "", InstalledVersion: "", Snapshot: data, ManagedAgent: managed,
	}
	return s.bind(ctx, prepared, snapshot)
}

// captureLaunch freezes the verified project path and definition without writing native files.
func (s *Service) captureLaunch(settings session.LaunchSettings, physical string) (launchSnapshot, string, error) {
	backend, role := settings.Backend, settings.Role
	var options backendSettings
	var selection agentSettings
	if err := json.Unmarshal(backend.Settings, &options); err != nil {
		return launchSnapshot{}, "", fmt.Errorf("decode terminal backend: %w", err)
	}
	if err := json.Unmarshal(role.Settings, &selection); err != nil {
		return launchSnapshot{}, "", fmt.Errorf("decode terminal role: %w", err)
	}
	env := terminalEnv(backend.Env)
	terminalPath, err := common.LookPath(executable, env)
	if err != nil {
		return launchSnapshot{}, "", err
	}
	cli, err := common.LookPath(backend.Bin, env)
	if err != nil {
		return launchSnapshot{}, "", err
	}
	cli, err = filepath.Abs(cli)
	if err != nil {
		return launchSnapshot{}, "", fmt.Errorf("resolve terminal CLI: %w", err)
	}
	terminalPath, err = filepath.Abs(terminalPath)
	if err != nil {
		return launchSnapshot{}, "", fmt.Errorf("resolve tmux executable: %w", err)
	}
	managed, err := captureDefinition(settings.Agent, options.AgentsDir, role)
	if err != nil {
		return launchSnapshot{}, "", err
	}
	var definitionJSON string
	agent := selection.UseAgent
	if managed.Name != "" {
		data, encodeErr := json.Marshal(managed)
		if encodeErr != nil {
			return launchSnapshot{}, "", fmt.Errorf("encode managed definition: %w", encodeErr)
		}
		agent, definitionJSON = managed.Name, string(data)
	}
	return launchSnapshot{
		Profile: backend.Profile, Terminal: terminalPath, Socket: s.socket, Executable: cli, Backend: options,
		Env: env, ExtraArgs: backend.ExtraArgs, Model: role.Model, Effort: role.Thinking,
		Mode: selection.Mode, Agent: agent, CWD: physical,
	}, definitionJSON, nil
}

// terminalEnv captures the effective PATH separately from the tmux server's inherited environment.
func terminalEnv(authored map[string]string) map[string]string {
	if _, ok := authored[pathEnv]; ok {
		return authored
	}
	env := make(map[string]string, len(authored)+1)
	maps.Copy(env, authored)
	env[pathEnv] = os.Getenv(pathEnv)
	return env
}

// PrepareResume probes the saved installation without reading updated configuration or definition sources.
func (s *Service) PrepareResume(
	ctx context.Context,
	saved session.PreparedLaunch,
	_ string,
) (session.PreparedLaunch, error) {
	snapshot, _, err := decodeLaunch(saved)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	return s.bind(ctx, saved, snapshot)
}

// bind checks the native argument selections and binds the profile to the observed release.
func (s *Service) bind(
	ctx context.Context,
	saved session.PreparedLaunch,
	snapshot launchSnapshot,
) (session.PreparedLaunch, error) {
	profile := s.profiles[snapshot.Profile]
	if profile == nil {
		return session.PreparedLaunch{}, fmt.Errorf("unknown terminal profile %q", snapshot.Profile)
	}
	if _, err := profile.Arguments(snapshot.nativeContext("", "")); err != nil {
		return session.PreparedLaunch{}, err
	}
	if _, err := common.LookPath(snapshot.Terminal, snapshot.Env); err != nil {
		return session.PreparedLaunch{}, err
	}
	binding := common.ProbeExecutable(ctx, snapshot.Executable, snapshot.CWD, snapshot.Env, profile.Compatibility())
	if binding.Failure != nil {
		return session.PreparedLaunch{}, binding.Failure
	}
	saved.HandlerID, saved.InstalledVersion = binding.HandlerID, binding.Version
	return saved, nil
}

// decodeLaunch checks saved runtime selections without applying YAML defaults.
func decodeLaunch(prepared session.PreparedLaunch) (launchSnapshot, definition, error) {
	var snapshot launchSnapshot
	if err := json.Unmarshal(prepared.Snapshot, &snapshot); err != nil {
		return launchSnapshot{}, definition{}, fmt.Errorf("decode terminal launch snapshot: %w", err)
	}
	if !filepath.IsAbs(snapshot.Terminal) || !filepath.IsAbs(snapshot.Executable) ||
		!filepath.IsAbs(
			snapshot.Backend.DataDir,
		) || !filepath.IsAbs(snapshot.Backend.AgentsDir) || !filepath.IsAbs(snapshot.CWD) {
		return launchSnapshot{}, definition{}, errors.New(
			"saved terminal launch contains a nonabsolute installation path",
		)
	}
	if _, exists := snapshot.Env["HOME"]; exists {
		return launchSnapshot{}, definition{}, errors.New("saved terminal launch must not override HOME")
	}
	if err := (serverSettings{Socket: snapshot.Socket}).validate(); err != nil {
		return launchSnapshot{}, definition{}, err
	}
	if err := snapshot.Backend.validate(); err != nil {
		return launchSnapshot{}, definition{}, err
	}
	var managed definition
	if saved := prepared.ManagedAgent; saved != "" {
		if err := json.Unmarshal([]byte(saved), &managed); err != nil {
			return launchSnapshot{}, definition{}, fmt.Errorf("decode saved managed definition: %w", err)
		}
		if !managedName.MatchString(managed.Name) || managed.Name != snapshot.Agent ||
			managed.Dir != snapshot.Backend.AgentsDir {
			return launchSnapshot{}, definition{}, fmt.Errorf(
				"saved terminal launch has an invalid managed definition %q", managed.Name,
			)
		}
	}
	return snapshot, managed, nil
}

// nativeContext gives the profile only the options it needs to build argv.
func (s launchSnapshot) nativeContext(log, id string) LaunchContext {
	return LaunchContext{
		CWD:       s.CWD,
		LogPath:   log,
		BackendID: id,
		Model:     s.Model,
		Effort:    s.Effort,
		Mode:      s.Mode,
		Agent:     s.Agent,
		ExtraArgs: s.ExtraArgs,
	}
}

// Launch records the exact owned target before it can create a pane.
func (s *Service) Launch(
	ctx context.Context, prepared session.PreparedLaunch, req session.LaunchRequest, events chan<- session.DriverEvent,
) (session.AgentHandle, error) {
	snapshot, managed, err := decodeLaunch(prepared)
	if err != nil {
		return nil, err
	}
	profile := s.profiles[snapshot.Profile]
	if profile == nil || prepared.HandlerID != profile.Compatibility().HandlerID {
		return nil, fmt.Errorf("unsupported terminal profile %q handler %q", snapshot.Profile, prepared.HandlerID)
	}
	name := "sf-" + strings.ToLower(rand.Text())
	path := filepath.Join(s.logsDir, name+".log")
	args, err := profile.Arguments(snapshot.nativeContext(path, req.BackendID))
	if err != nil {
		return nil, err
	}
	if mkdirErr := os.MkdirAll(s.logsDir, privateDirectory); mkdirErr != nil {
		return nil, fmt.Errorf("prepare terminal logs: %w", mkdirErr)
	}
	if writeErr := managed.materialize(); writeErr != nil {
		return nil, writeErr
	}
	h := newHandle(snapshot, profile, name, path, req, events)
	if bindErr := h.publishRuntime(ctx, session.RuntimeBound, false); bindErr != nil {
		return nil, bindErr
	}
	if spawnErr := h.terminal.create(ctx, snapshot, req, args); spawnErr != nil {
		return h, spawnErr
	}
	if identifyErr := h.publishRuntime(ctx, session.RuntimeBound, false); identifyErr != nil {
		return h, identifyErr
	}
	h.startWatcher(ctx)
	return h, nil
}
