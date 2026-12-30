// Package antigravity interprets Antigravity's terminal and native state.
package antigravity

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	infraag "github.com/n-r-w/subfleet/internal/infra/antigravity"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/agents"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/control"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/discovery"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/observation"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/readiness"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/status"
)

// Default Antigravity profile metadata, paths, and auto-update opt-out environment entry.
const (
	profileLabel           = "Antigravity"                 // profileLabel names Antigravity in operator diagnostics.
	defaultBin             = "agy"                         // defaultBin names the Antigravity CLI executable.
	defaultDataDir         = "~/.gemini/antigravity-cli"   // defaultDataDir holds transcripts and presence locks.
	defaultAgentsDir       = "~/.gemini/config/agents"     // defaultAgentsDir holds managed agent definitions.
	disableAutoUpdateEnv   = "AGY_CLI_DISABLE_AUTO_UPDATE" // disableAutoUpdateEnv suppresses background CLI self-updates.
	disableAutoUpdateValue = "true"                        // disableAutoUpdateValue is the exact value Antigravity checks.
)

// Registration returns Antigravity's terminal profile defaults, label, and version-routing table.
func Registration(logsDir string) tmux.ProfileRegistration {
	return tmux.ProfileRegistration{
		Label: profileLabel,
		DefaultEnv: map[string]string{
			disableAutoUpdateEnv: disableAutoUpdateValue,
		},
		Compatibility: compatibility(logsDir),
	}
}

// profile implements tmux.Profile using composable per-version Antigravity operations.
type profile struct {
	logsDir           string                                        // logsDir stores private per-launch logs.
	validateExtraArgs func(args []string, agentSelected bool) error // validateExtraArgs checks operator CLI flags.
	arguments         func(launch.ArgsInput) ([]string, error)      // arguments builds interactive CLI argv.
	// selections extracts saved launch selections from immutable inputs.
	selections func(string, string, string, []string) driver.LaunchSelection
	// agentNames extracts referenced native agent names.
	agentNames          func(agent string, extraArgs []string) []string
	definitionExtension func() string                              // definitionExtension returns agent file suffix.
	renderDefinition    func(tmux.DefinitionInput) (string, error) // renderDefinition formats a managed agent file.
	// ready checks screen readiness and optional startup log evidence.
	ready func(screen, logPath string) (tmux.Readiness, error)
	// identity discovers the active conversation ID for a pane PID.
	identity func(ctx context.Context, dataDir string, pid int) (string, error)
	// idle reports whether a conversation is idle in SQLite.
	idle func(ctx context.Context, dataDir, id string) (bool, error)
	// begin starts turn observation at a baseline before input.
	begin func(ctx context.Context, obs observation.Context, previous string) (tmux.Observer, error)
	// restore resumes turn observation from a saved checkpoint.
	restore func(
		ctx context.Context, obs observation.Context, saved string, active bool,
	) (tmux.Observer, error)
	classifyPrompt func(prompt string) (bool, error) // classifyPrompt checks built-in and reserved slash commands.
	interruptKey   func() string                     // interruptKey returns the tmux key name for interruption.
}

// profile implements base, protected-paths, and managed-definition tmux profile contracts.
var (
	_ tmux.Profile                  = profile{}
	_ tmux.ProtectedPathsProfile    = profile{}
	_ tmux.ManagedDefinitionProfile = profile{}
	_ tmux.QuotaProfile             = profile{}
)

// ProtectedRoots protects configured data in addition to environment and flag overrides.
func (profile) ProtectedRoots(settings []byte, env map[string]string, args []string) []string {
	roots := infraag.ProtectedEnvAndFlagRoots(env, args)
	if opts, err := decodeBackendSettings(settings); err == nil && opts.DataDir != "" {
		roots = append(roots, opts.DataDir)
	}
	return roots
}

// defaultProfile returns the production Antigravity operation set.
func defaultProfile(logsDir string) profile {
	return profile{
		logsDir:             logsDir,
		validateExtraArgs:   launch.ValidateExtraArgs,
		arguments:           launch.BuildArguments,
		selections:          launch.ExtractSelections,
		agentNames:          launch.ExtractAgentNames,
		definitionExtension: agents.DefinitionExtension,
		renderDefinition:    agents.RenderDefinition,
		ready:               readiness.CheckReady,
		identity:            discovery.DiscoverIdentity,
		idle:                status.CheckIdle,
		begin:               observation.Begin,
		restore:             observation.Restore,
		classifyPrompt:      control.ClassifyPrompt,
		interruptKey:        control.InterruptKey,
	}
}

// DefinitionExtension delegates definition file suffix lookup to the route's operation.
func (p profile) DefinitionExtension() string {
	return p.definitionExtension()
}

// RenderDefinition delegates managed agent definition rendering to the route's operation.
func (p profile) RenderDefinition(input tmux.DefinitionInput) (string, error) {
	return p.renderDefinition(input)
}

// ValidateRuntime checks that persisted Antigravity runtime state names the expected launch log path.
func (p profile) ValidateRuntime(target string, rawState []byte) error {
	_, err := p.parseRuntimeLogPath(target, rawState)
	return err
}

// ReleaseRuntime validates and deletes the persisted Antigravity launch log file.
func (p profile) ReleaseRuntime(target string, rawState []byte) error {
	logPath, err := p.parseRuntimeLogPath(target, rawState)
	if err != nil {
		return err
	}
	return removeLaunchLog(logPath)
}

// PrepareSession creates the private launch log directory and constructs a per-launch Antigravity session.
func (p profile) PrepareSession(target string, ctx tmux.LaunchContext) (tmux.Session, error) {
	bOpts, err := decodeBackendSettings(ctx.BackendSettings)
	if err != nil {
		return nil, err
	}
	rOpts, err := decodeRoleSettings(ctx.RoleSettings)
	if err != nil {
		return nil, err
	}
	if mkdirErr := os.MkdirAll(p.logsDir, privateDirectory); mkdirErr != nil {
		return nil, fmt.Errorf("prepare Antigravity terminal logs: %w", mkdirErr)
	}
	return &launchSession{
		profile: p,
		ctx:     ctx,
		dataDir: bOpts.DataDir,
		logPath: filepath.Join(p.logsDir, target+".log"),
		mode:    rOpts.Mode,
		agent:   resolveAgent(ctx.ManagedAgent, rOpts.UseAgent),
	}, nil
}

// RestoreSession validates saved Antigravity runtime state and constructs a recovered session.
func (p profile) RestoreSession(target string, ctx tmux.LaunchContext, rawState []byte) (tmux.Session, error) {
	logPath, err := p.parseRuntimeLogPath(target, rawState)
	if err != nil {
		return nil, err
	}
	bOpts, err := decodeBackendSettings(ctx.BackendSettings)
	if err != nil {
		return nil, err
	}
	rOpts, err := decodeRoleSettings(ctx.RoleSettings)
	if err != nil {
		return nil, err
	}
	return &launchSession{
		profile: p,
		ctx:     ctx,
		dataDir: bOpts.DataDir,
		logPath: logPath,
		mode:    rOpts.Mode,
		agent:   resolveAgent(ctx.ManagedAgent, rOpts.UseAgent),
	}, nil
}

// parseRuntimeLogPath decodes and validates the persisted launch log path against p.logsDir.
func (p profile) parseRuntimeLogPath(target string, rawState []byte) (string, error) {
	var st runtimeState
	if err := json.Unmarshal(rawState, &st); err != nil {
		return "", fmt.Errorf("decode saved Antigravity terminal runtime state: %w", err)
	}
	expected := filepath.Join(p.logsDir, target+".log")
	if st.LogPath != expected {
		return "", fmt.Errorf("invalid saved Antigravity terminal resource for target %q", target)
	}
	return st.LogPath, nil
}
