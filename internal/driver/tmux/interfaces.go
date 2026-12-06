package tmux

import (
	"context"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/driver/common"
)

//go:generate go tool mockgen -destination=profile_mock_test.go -package=tmux github.com/n-r-w/subfleet/internal/driver/tmux Profile,Observer

// ProfileRegistration binds a terminal profile's defaults, diagnostic label, and compatibility routes.
type ProfileRegistration struct {
	Label            string
	DefaultBin       string
	DefaultDataDir   string
	DefaultAgentsDir string
	DefaultEnv       map[string]string
	Compatibility    common.Compatibility[Profile]
}

// Profile interprets the native protocol exposed by one terminal CLI.
type Profile interface {
	ValidateExtraArgs(args []string, agentSelected bool) error
	Arguments(LaunchContext) ([]string, error)
	Selections(agent, model string, extraArgs []string) (selectedAgent, selectedModel string)
	AgentNames(agent string, extraArgs []string) []string
	DefinitionExtension() string
	RenderDefinition(DefinitionInput) (string, error)
	Ready(screen, logPath string) (Readiness, error)
	Identity(ctx context.Context, dataDir string, pid int) (string, error)
	Idle(ctx context.Context, dataDir, id string) (bool, error)
	Begin(ctx context.Context, obs ObservationContext, previous string) (Observer, error)
	Restore(ctx context.Context, obs ObservationContext, saved string, active bool) (Observer, error)
	ValidatePrompt(prompt string) error
	InterruptKey() string
}

// DefinitionInput carries profile-agnostic role fields for rendering a native managed agent file.
type DefinitionInput struct {
	Name         string
	Description  string
	Body         string
	Tools        []string
	ExcludeTools []string
}

// Readiness describes whether the editor can accept input and why it may still be waiting.
type Readiness struct {
	Ready      bool
	WaitingFor string
}

// LaunchContext contains immutable native selections and paths for this terminal launch.
type LaunchContext struct {
	CWD, LogPath, BackendID    string
	Model, Effort, Mode, Agent string
	ExtraArgs                  []string
}

// ObservationContext carries profile-agnostic paths and identity for starting or restoring observation.
type ObservationContext struct {
	DataDir        string
	ConversationID string
	LogPath        string
}

// Observer tracks native evidence for one submission, from baseline through settlement.
type Observer interface {
	Acknowledge(ctx context.Context, id string) (checkpoint string, err error)
	Observe(ctx context.Context, interrupted bool) (Observation, error)
}

// Observation carries attributable native progress and an optional result with its checkpoint.
type Observation struct {
	Progress   []state.Progress
	Result     mo.Option[Result]
	Checkpoint string
	Idle       bool
}

// Result is the profile's interpretation of native terminal evidence.
type Result struct {
	Response     string
	Failure      error
	Stopped      bool
	NonResumable bool
	Progress     []state.Progress // Progress carries settlement-only entries committed once settlement is confirmed.
}
