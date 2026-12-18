package tmux

import (
	"context"

	"github.com/samber/mo"

	configfields "github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
)

//go:generate go tool mockgen -destination=profile_mock_test.go -package=tmux github.com/n-r-w/subfleet/internal/infra/driver/tmux Profile,ManagedDefinitionProfile,Session,Observer,ProtectedPathsProfile

// ProtectedPathsProfile is a registered profile that reports protected installation roots.
type ProtectedPathsProfile interface {
	Profile
	ProtectedRoots(profileSettings []byte, env map[string]string, extraArgs []string) []string
}

// ProfileRegistration binds a terminal profile's diagnostic label, default env, and compatibility routes.
type ProfileRegistration struct {
	Label         string
	DefaultEnv    map[string]string
	Compatibility compat.Compatibility[Profile]
}

// BackendConfig carries profile-decoded backend executable and opaque backend settings.
type BackendConfig struct {
	Bin      string
	Settings []byte
}

// Profile adapts one terminal CLI's configuration, launch validation, selections, and runtime sessions.
type Profile interface {
	DecodeBackend(fields configfields.Fields, backend policy.Backend) (BackendConfig, error)
	DecodeAgent(fields configfields.Fields, agent policy.Agent, backend policy.Backend) ([]byte, error)
	ValidateLaunch(ctx LaunchContext) error
	SavedSelections(ctx LaunchContext) driver.LaunchSelection
	ValidateRuntime(target string, runtimeState []byte) error
	ReleaseRuntime(target string, runtimeState []byte) error
	PrepareSession(target string, ctx LaunchContext) (Session, error)
	RestoreSession(target string, ctx LaunchContext, runtimeState []byte) (Session, error)
}

// ManagedDefinitionProfile is an optional capability implemented by terminal profiles that
// materialize managed agent definition files on disk.
type ManagedDefinitionProfile interface {
	NeedsManagedDefinition(agent policy.Agent) bool
	AgentsDir(backendSettings []byte) (string, error)
	DefinitionExtension() string
	RenderDefinition(DefinitionInput) (string, error)
	AgentNames(roleSettings []byte, extraArgs []string) []string
}

// Session owns per-launch profile runtime state, argv construction, readiness, observation, and cleanup.
type Session interface {
	State() ([]byte, error)
	Arguments() ([]string, error)
	Ready(screen string, initial bool) (Readiness, error)
	Identity(ctx context.Context, pid int) (string, error)
	Idle(ctx context.Context, id string) (bool, error)
	Begin(ctx context.Context, conversationID, previous string) (Observer, error)
	Restore(ctx context.Context, conversationID, saved string, active bool) (Observer, error)
	ClassifyPrompt(prompt string) (bool, error)
	InterruptKey() string
	Close() error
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

// LaunchContext contains immutable launch selections and opaque profile settings for a terminal launch.
type LaunchContext struct {
	CWD             string
	BackendID       string
	Model           string
	Effort          string
	ManagedAgent    string
	ExtraArgs       []string
	BackendSettings []byte
	RoleSettings    []byte
}

// Observer tracks native evidence for one submission, from baseline through settlement.
type Observer interface {
	Acknowledge(ctx context.Context, id string) (checkpoint string, err error)
	Observe(ctx context.Context, interrupted bool) (Observation, error)
}

// Observation carries attributable native progress and an optional result with its checkpoint.
type Observation struct {
	Progress   []execution.Progress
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
	Progress     []execution.Progress // Progress carries settlement-only entries committed once settlement is confirmed.
}
