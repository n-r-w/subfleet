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
	"slices"
	"strings"

	configenv "github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// launchSnapshot freezes the terminal and opaque profile options selected for a conversation.
type launchSnapshot struct {
	Profile    driver.ProfileKind `json:"profile"`         // Profile selects the registered terminal profile.
	Terminal   string             `json:"tmux_executable"` // Terminal is the absolute tmux binary path.
	Socket     string             `json:"socket"`          // Socket names the tmux server socket.
	Executable string             `json:"executable"`      // Executable is the absolute CLI binary path.
	// Backend stores frozen tmux and profile backend options.
	Backend      backendSettings   `json:"backend"`
	Env          map[string]string `json:"env"`                     // Env stores the merged launch env vars.
	ExtraArgs    []string          `json:"extra_args"`              // ExtraArgs stores cloned CLI arguments.
	Model        string            `json:"model"`                   // Model stores the selected model ID.
	Effort       string            `json:"effort"`                  // Effort stores the thinking/effort level.
	ManagedAgent string            `json:"managed_agent,omitempty"` // ManagedAgent names the generated agent.
	RoleSettings []byte            `json:"role_settings,omitempty"` // RoleSettings holds opaque role JSON.
	CWD          string            `json:"cwd"`                     // CWD is the absolute working directory.
}

// PrepareLaunch binds the CLI handler and captures its immutable role and terminal configuration.
func (s *Service) PrepareLaunch(
	ctx context.Context,
	settings executionuc.LaunchSettings,
	physicalCWD string,
) (executionuc.PreparedLaunch, error) {
	reg, ok := s.profiles[settings.Backend.Profile]
	if !ok {
		return executionuc.PreparedLaunch{}, fmt.Errorf("unknown terminal profile %q", settings.Backend.Profile)
	}
	snapshot, err := captureLaunch(settings, reg.DefaultEnv, physicalCWD)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return executionuc.PreparedLaunch{}, fmt.Errorf("encode terminal launch: %w", err)
	}
	prepared := executionuc.PreparedLaunch{
		Driver:           driver.TmuxSession,
		HandlerID:        "",
		InstalledVersion: "",
		Snapshot:         data,
		ManagedAgent:     settings.ManagedAgent,
	}
	return s.bind(ctx, prepared, snapshot)
}

// captureLaunch freezes the selected server, installation, and opaque profile settings.
func captureLaunch(
	settings executionuc.LaunchSettings,
	defaults map[string]string,
	physical string,
) (launchSnapshot, error) {
	server, err := decodeServer(settings.ServerSettings)
	if err != nil {
		return launchSnapshot{}, fmt.Errorf("decode selected terminal server: %w", err)
	}
	backend, role := settings.Backend, settings.Role
	var options backendSettings
	if decodeErr := json.Unmarshal(backend.Settings, &options); decodeErr != nil {
		return launchSnapshot{}, fmt.Errorf("decode terminal backend: %w", decodeErr)
	}
	env := terminalEnv(defaults, backend.Env)
	terminalPath, err := proc.LookPath(executable, env)
	if err != nil {
		return launchSnapshot{}, err
	}
	cli, err := proc.LookPath(backend.Bin, env)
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
	managedAgent := ""
	if settings.ManagedAgent != "" {
		managed, decodeErr := decodeDefinition(settings.ManagedAgent)
		if decodeErr != nil {
			return launchSnapshot{}, decodeErr
		}
		managedAgent = managed.Name
	}
	return launchSnapshot{
		Profile:      backend.Profile,
		Terminal:     terminalPath,
		Socket:       server.Socket,
		Executable:   cli,
		Backend:      options,
		Env:          env,
		ExtraArgs:    slices.Clone(backend.ExtraArgs),
		Model:        role.Model,
		Effort:       role.Thinking,
		ManagedAgent: managedAgent,
		RoleSettings: slices.Clone(role.Settings),
		CWD:          physical,
	}, nil
}

// terminalEnv merges profile defaults beneath operator entries and falls back to the host PATH.
func terminalEnv(defaults, authored map[string]string) map[string]string {
	env := make(map[string]string, len(defaults)+len(authored)+1)
	maps.Copy(env, defaults)
	maps.Copy(env, authored)
	delete(env, configenv.ManagedProofEnv)
	delete(env, configenv.SessionIDEnv)
	if _, ok := env[pathEnv]; !ok {
		env[pathEnv] = os.Getenv(pathEnv)
	}
	return env
}

// PrepareResume probes the saved installation without reading updated configuration or definition sources.
func (s *Service) PrepareResume(
	ctx context.Context,
	saved executionuc.PreparedLaunch,
	_ string,
) (executionuc.PreparedLaunch, error) {
	snapshot, _, err := decodeLaunch(saved)
	if err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	return s.bind(ctx, saved, snapshot)
}

// bind verifies tmux, probes the terminal CLI, and validates launch selections with the selected profile route.
func (s *Service) bind(
	ctx context.Context,
	saved executionuc.PreparedLaunch,
	snapshot launchSnapshot,
) (executionuc.PreparedLaunch, error) {
	reg, ok := s.profiles[snapshot.Profile]
	if !ok {
		return executionuc.PreparedLaunch{}, fmt.Errorf("unknown terminal profile %q", snapshot.Profile)
	}
	if _, err := proc.LookPath(snapshot.Terminal, snapshot.Env); err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	binding, profile := compat.ProbeExecutable(ctx, snapshot.Executable, snapshot.CWD, snapshot.Env, reg.Compatibility)
	if binding.Failure != nil {
		return executionuc.PreparedLaunch{}, binding.Failure
	}
	if saved.ManagedAgent != "" {
		managed, decodeErr := decodeDefinition(saved.ManagedAgent)
		if decodeErr != nil {
			return executionuc.PreparedLaunch{}, decodeErr
		}
		if dirErr := validateManagedDir(profile, snapshot, managed); dirErr != nil {
			return executionuc.PreparedLaunch{}, dirErr
		}
	}
	if err := profile.ValidateLaunch(snapshot.launchContext("")); err != nil {
		return executionuc.PreparedLaunch{}, err
	}
	saved.HandlerID, saved.InstalledVersion = binding.HandlerID, binding.Version
	return saved, nil
}

// decodeLaunch checks saved terminal selections without applying YAML defaults.
func decodeLaunch(prepared executionuc.PreparedLaunch) (launchSnapshot, definition, error) {
	var snapshot launchSnapshot
	if err := json.Unmarshal(prepared.Snapshot, &snapshot); err != nil {
		return launchSnapshot{}, definition{}, fmt.Errorf("decode terminal launch snapshot: %w", err)
	}
	if !filepath.IsAbs(snapshot.Terminal) || !filepath.IsAbs(snapshot.Executable) || !filepath.IsAbs(snapshot.CWD) {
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
		if managed.Name != snapshot.ManagedAgent {
			return launchSnapshot{}, definition{}, fmt.Errorf(
				"saved terminal launch has an invalid managed definition %q", managed.Name,
			)
		}
	}
	return snapshot, managed, nil
}

// validateManagedDir checks a saved managed definition directory against the profile's configured agents directory.
func validateManagedDir(profile Profile, snapshot launchSnapshot, managed definition) error {
	if managed.Name == "" {
		return nil
	}
	mdp, ok := profile.(ManagedDefinitionProfile)
	if !ok {
		return fmt.Errorf("terminal profile %q does not support managed definitions", snapshot.Profile)
	}
	dir, err := mdp.AgentsDir(snapshot.Backend.ProfileSettings)
	if err != nil {
		return err
	}
	if managed.Dir != dir {
		return fmt.Errorf("saved terminal launch has an invalid managed definition %q", managed.Name)
	}
	return nil
}

// launchContext builds the immutable launch context passed to profile operations.
func (s launchSnapshot) launchContext(backendID string) LaunchContext {
	return LaunchContext{
		CWD:             s.CWD,
		BackendID:       backendID,
		Model:           s.Model,
		Effort:          s.Effort,
		ManagedAgent:    s.ManagedAgent,
		ExtraArgs:       slices.Clone(s.ExtraArgs),
		BackendSettings: slices.Clone(s.Backend.ProfileSettings),
		RoleSettings:    slices.Clone(s.RoleSettings),
	}
}

// Launch records the exact owned target before it can create a pane.
func (s *Service) Launch(
	ctx context.Context,
	prepared executionuc.PreparedLaunch,
	req executionuc.LaunchRequest,
	events chan<- executionuc.DriverEvent,
) (executionuc.AgentHandle, error) {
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
	if dirErr := validateManagedDir(profile, snapshot, managed); dirErr != nil {
		return nil, dirErr
	}
	launchCtx := snapshot.launchContext(req.BackendID)
	if valErr := profile.ValidateLaunch(launchCtx); valErr != nil {
		return nil, valErr
	}
	name := "sf-" + strings.ToLower(rand.Text())
	h := newHandle(snapshot, s.profileLabel(snapshot.Profile), nil, name, req, events)
	if authErr := h.authorizeEffect(ctx, executionuc.PrepareEffect, req.AttemptID); authErr != nil {
		return nil, authErr
	}
	sess, err := profile.PrepareSession(name, launchCtx)
	if err != nil {
		return nil, err
	}
	args, err := sess.Arguments()
	if err != nil {
		return nil, errors.Join(err, sess.Close())
	}
	if managed.Name != "" {
		if authErr := h.authorizeEffect(ctx, executionuc.PrepareEffect, req.AttemptID); authErr != nil {
			return nil, errors.Join(authErr, sess.Close())
		}
		if _, writeErr := managed.Materialize(); writeErr != nil {
			return nil, errors.Join(writeErr, sess.Close())
		}
	}
	h.session = sess
	if createErr := h.createPane(ctx, snapshot, req, args); createErr != nil {
		return h, createErr
	}
	h.startWatcher(ctx)
	return h, nil
}

// createPane commits the reservation before spawn and the creation receipt before observation.
func (h *handle) createPane(
	ctx context.Context, snapshot launchSnapshot, req executionuc.LaunchRequest, args []string,
) error {
	// Stop can deny the ACK after the reservation committed. Return cleanup
	// ownership even though no client has attempted creation yet.
	h.terminal.reservationOnly = true
	if bindErr := h.publishRuntime(ctx, executionuc.RuntimeBound, req.AttemptID); bindErr != nil {
		return bindErr
	}
	if spawnErr := h.terminal.create(ctx, snapshot, req, args); spawnErr != nil {
		return spawnErr
	}
	return h.publishRuntime(ctx, executionuc.RuntimeBound, req.AttemptID)
}
