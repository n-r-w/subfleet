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

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/driver/common"
	"github.com/n-r-w/subfleet/internal/usecase/session"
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
	physicalCWD string,
) (session.PreparedLaunch, error) {
	reg, ok := s.profiles[settings.Backend.Profile]
	if !ok {
		return session.PreparedLaunch{}, fmt.Errorf("unknown terminal profile %q", settings.Backend.Profile)
	}
	snapshot, err := captureLaunch(settings, reg.DefaultEnv, physicalCWD)
	if err != nil {
		return session.PreparedLaunch{}, err
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return session.PreparedLaunch{}, fmt.Errorf("encode terminal launch: %w", err)
	}
	prepared := session.PreparedLaunch{
		Driver:           driver.TmuxSession,
		HandlerID:        "",
		InstalledVersion: "",
		Snapshot:         data,
		ManagedAgent:     settings.ManagedAgent,
	}
	return s.bind(ctx, prepared, snapshot)
}

// captureLaunch freezes the selected server, installation and role settings.
func captureLaunch(
	settings session.LaunchSettings,
	defaults map[string]string,
	physical string,
) (launchSnapshot, error) {
	server, err := decodeServer(settings.ServerSettings)
	if err != nil {
		return launchSnapshot{}, fmt.Errorf("decode selected terminal server: %w", err)
	}
	backend, role := settings.Backend, settings.Role
	var options backendSettings
	var selection agentSettings
	if decodeErr := json.Unmarshal(backend.Settings, &options); decodeErr != nil {
		return launchSnapshot{}, fmt.Errorf("decode terminal backend: %w", decodeErr)
	}
	if decodeErr := json.Unmarshal(role.Settings, &selection); decodeErr != nil {
		return launchSnapshot{}, fmt.Errorf("decode terminal role: %w", decodeErr)
	}
	env := terminalEnv(defaults, backend.Env)
	terminalPath, err := common.LookPath(executable, env)
	if err != nil {
		return launchSnapshot{}, err
	}
	cli, err := common.LookPath(backend.Bin, env)
	if err != nil {
		return launchSnapshot{}, err
	}
	cli, err = filepath.Abs(cli)
	if err != nil {
		return launchSnapshot{}, fmt.Errorf("resolve terminal CLI: %w", err)
	}
	terminalPath, err = filepath.Abs(terminalPath)
	if err != nil {
		return launchSnapshot{}, fmt.Errorf("resolve tmux executable: %w", err)
	}
	agent := selection.UseAgent
	if settings.ManagedAgent != "" {
		managed, decodeErr := decodeDefinition(settings.ManagedAgent)
		if decodeErr != nil {
			return launchSnapshot{}, decodeErr
		}
		agent = managed.Name
	}
	return launchSnapshot{
		Profile:    backend.Profile,
		Terminal:   terminalPath,
		Socket:     server.Socket,
		Executable: cli,
		Backend:    options,
		Env:        env,
		ExtraArgs:  backend.ExtraArgs,
		Model:      role.Model,
		Effort:     role.Thinking,
		Mode:       selection.Mode,
		Agent:      agent,
		CWD:        physical,
	}, nil
}

// terminalEnv merges profile defaults beneath operator entries and falls back to the host PATH.
func terminalEnv(defaults, authored map[string]string) map[string]string {
	env := make(map[string]string, len(defaults)+len(authored)+1)
	maps.Copy(env, defaults)
	maps.Copy(env, authored)
	if _, ok := env[pathEnv]; !ok {
		env[pathEnv] = os.Getenv(pathEnv)
	}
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

// bind verifies tmux, probes the terminal CLI, and validates arguments with the selected profile route.
func (s *Service) bind(
	ctx context.Context,
	saved session.PreparedLaunch,
	snapshot launchSnapshot,
) (session.PreparedLaunch, error) {
	reg, ok := s.profiles[snapshot.Profile]
	if !ok {
		return session.PreparedLaunch{}, fmt.Errorf("unknown terminal profile %q", snapshot.Profile)
	}
	if _, err := common.LookPath(snapshot.Terminal, snapshot.Env); err != nil {
		return session.PreparedLaunch{}, err
	}
	binding, profile := common.ProbeExecutable(ctx, snapshot.Executable, snapshot.CWD, snapshot.Env, reg.Compatibility)
	if binding.Failure != nil {
		return session.PreparedLaunch{}, binding.Failure
	}
	if err := profile.ValidateExtraArgs(snapshot.ExtraArgs, snapshot.Agent != ""); err != nil {
		return session.PreparedLaunch{}, err
	}
	if _, err := profile.Arguments(snapshot.nativeContext("", "")); err != nil {
		return session.PreparedLaunch{}, err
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
		var err error
		managed, err = decodeDefinition(saved)
		if err != nil {
			return launchSnapshot{}, definition{}, err
		}
		if managed.Name != snapshot.Agent || managed.Dir != snapshot.Backend.AgentsDir {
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
	reg, ok := s.profiles[snapshot.Profile]
	if !ok {
		return nil, fmt.Errorf("unknown terminal profile %q", snapshot.Profile)
	}
	profile, err := reg.Compatibility.ResolveBinding(prepared.HandlerID, prepared.InstalledVersion)
	if err != nil {
		return nil, err
	}
	if argErr := profile.ValidateExtraArgs(snapshot.ExtraArgs, snapshot.Agent != ""); argErr != nil {
		return nil, argErr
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
	if _, writeErr := managed.materialize(); writeErr != nil {
		return nil, writeErr
	}
	h := newHandle(snapshot, s.profileLabel(snapshot.Profile), profile, name, path, req, events)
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
