// Package antigravity interprets Antigravity's terminal and native state.
package antigravity

import (
	"context"

	"github.com/n-r-w/subfleet/internal/driver/tmux"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/agents"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/control"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/discovery"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/launch"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/observation"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/readiness"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/status"
)

const (
	profileLabel           = "Antigravity"                 // profileLabel names Antigravity in operator diagnostics.
	defaultBin             = "agy"                         // defaultBin names the Antigravity CLI executable.
	defaultDataDir         = "~/.gemini/antigravity-cli"   // defaultDataDir holds transcripts and presence locks.
	defaultAgentsDir       = "~/.gemini/config/agents"     // defaultAgentsDir holds managed agent definitions.
	disableAutoUpdateEnv   = "AGY_CLI_DISABLE_AUTO_UPDATE" // disableAutoUpdateEnv suppresses background CLI self-updates.
	disableAutoUpdateValue = "true"                        // disableAutoUpdateValue is the exact value Antigravity checks.
)

// Registration returns Antigravity's terminal profile defaults, label, and version-routing table.
func Registration() tmux.ProfileRegistration {
	return tmux.ProfileRegistration{
		Label:            profileLabel,
		DefaultBin:       defaultBin,
		DefaultDataDir:   defaultDataDir,
		DefaultAgentsDir: defaultAgentsDir,
		DefaultEnv: map[string]string{
			disableAutoUpdateEnv: disableAutoUpdateValue,
		},
		Compatibility: compatibility(),
	}
}

// profile implements tmux.Profile using composable per-version Antigravity operations.
type profile struct {
	validateExtraArgs   func(args []string, agentSelected bool) error
	arguments           func(tmux.LaunchContext) ([]string, error)
	selections          func(agent, model string, extraArgs []string) (string, string)
	agentNames          func(agent string, extraArgs []string) []string
	definitionExtension func() string
	renderDefinition    func(tmux.DefinitionInput) (string, error)
	ready               func(screen, logPath string) (tmux.Readiness, error)
	identity            func(ctx context.Context, dataDir string, pid int) (string, error)
	idle                func(ctx context.Context, dataDir, id string) (bool, error)
	begin               func(ctx context.Context, obs tmux.ObservationContext, previous string) (tmux.Observer, error)
	restore             func(
		ctx context.Context, obs tmux.ObservationContext, saved string, active bool,
	) (tmux.Observer, error)
	validatePrompt func(prompt string) error
	interruptKey   func() string
}

var _ tmux.Profile = profile{}

// defaultProfile returns the production Antigravity operation set.
func defaultProfile() profile {
	return profile{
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
		validatePrompt:      control.ValidatePrompt,
		interruptKey:        control.InterruptKey,
	}
}

// ValidateExtraArgs delegates extra-argument validation to the route's operation.
func (p profile) ValidateExtraArgs(args []string, agentSelected bool) error {
	return p.validateExtraArgs(args, agentSelected)
}

// Arguments delegates argv construction to the route's operation.
func (p profile) Arguments(ctx tmux.LaunchContext) ([]string, error) {
	return p.arguments(ctx)
}

// Selections delegates saved selection extraction to the route's operation.
func (p profile) Selections(agent, model string, extraArgs []string) (selectedAgent, selectedModel string) {
	return p.selections(agent, model, extraArgs)
}

// AgentNames delegates native agent name extraction to the route's operation.
func (p profile) AgentNames(agent string, extraArgs []string) []string {
	return p.agentNames(agent, extraArgs)
}

// DefinitionExtension delegates definition file suffix lookup to the route's operation.
func (p profile) DefinitionExtension() string {
	return p.definitionExtension()
}

// RenderDefinition delegates managed agent definition rendering to the route's operation.
func (p profile) RenderDefinition(input tmux.DefinitionInput) (string, error) {
	return p.renderDefinition(input)
}

// Ready delegates readiness inspection to the route's operation.
func (p profile) Ready(screen, logPath string) (tmux.Readiness, error) {
	return p.ready(screen, logPath)
}

// Identity delegates native conversation discovery to the route's operation.
func (p profile) Identity(ctx context.Context, dataDir string, pid int) (string, error) {
	return p.identity(ctx, dataDir, pid)
}

// Idle delegates native idle inspection to the route's operation.
func (p profile) Idle(ctx context.Context, dataDir, id string) (bool, error) {
	return p.idle(ctx, dataDir, id)
}

// Begin delegates observation start to the route's operation.
func (p profile) Begin(ctx context.Context, obs tmux.ObservationContext, previous string) (tmux.Observer, error) {
	return p.begin(ctx, obs, previous)
}

// Restore delegates observation restoration to the route's operation.
func (p profile) Restore(
	ctx context.Context,
	obs tmux.ObservationContext,
	saved string,
	active bool,
) (tmux.Observer, error) {
	return p.restore(ctx, obs, saved, active)
}

// ValidatePrompt delegates prompt validation to the route's operation.
func (p profile) ValidatePrompt(prompt string) error {
	return p.validatePrompt(prompt)
}

// InterruptKey delegates interrupt key selection to the route's operation.
func (p profile) InterruptKey() string {
	return p.interruptKey()
}
