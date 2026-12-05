package tmux

import (
	"context"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
)

// Profile interprets the native protocol exposed by one terminal CLI.
type Profile interface {
	Compatibility() common.Compatibility
	Arguments(LaunchContext) ([]string, error)
	Selections(agent, model string, extraArgs []string) (selectedAgent, selectedModel string)
	AgentNames(agent string, extraArgs []string) []string
	Ready(screen, logPath string) (Readiness, error)
	Identity(ctx context.Context, dataDir string, pid int) (string, error)
	Idle(ctx context.Context, dataDir, id string) (bool, error)
	Begin(ctx context.Context, dataDir, id, previous string) (Observer, error)
	Restore(ctx context.Context, dataDir, id, saved string, active bool) (Observer, error)
	ValidatePrompt(prompt string) error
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
	Response string
	Failure  error
	Stopped  bool
}
