package tmux

import (
	"context"

	"github.com/samber/mo"

	configfields "github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

//go:generate go tool mockgen -destination=profile_mock_test.go -package=tmux github.com/n-r-w/subfleet/internal/infra/driver/tmux Profile,ManagedDefinitionProfile,Session,Observer,ProtectedPathsProfile,QuotaProfile

// ProtectedPathsProfile is a registered profile that reports protected installation roots.
type ProtectedPathsProfile interface {
	Profile
	ProtectedRoots(profileSettings []byte, env map[string]string, extraArgs []string) []string
}

// ProfileRegistration binds a terminal profile's diagnostic label, default env, and compatibility routes.
type ProfileRegistration struct {
	Label         string                        // Label names the profile in user-facing diagnostics.
	DefaultEnv    map[string]string             // DefaultEnv supplies baseline env vars merged under operator config.
	Compatibility compat.Compatibility[Profile] // Compatibility maps CLI versions to profile handlers.
}

// BackendConfig carries profile-decoded backend executable and opaque backend settings.
type BackendConfig struct {
	Bin      string // Bin names the resolved profile CLI executable.
	Settings []byte // Settings holds opaque profile-specific backend JSON.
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
	Name         string   // Name is the agent identifier written into the definition.
	Description  string   // Description summarizes the role purpose for the native CLI.
	Body         string   // Body holds the resolved instruction text.
	Tools        []string // Tools lists explicitly allowed tool names.
	ExcludeTools []string // ExcludeTools lists tool names removed from the role.
}

// Readiness describes whether the editor can accept input and why it may still be waiting.
type Readiness struct {
	Ready      bool   // Ready reports whether the terminal editor can accept input.
	WaitingFor string // WaitingFor explains the pending startup or UI state when not ready.
}

// LaunchContext contains immutable launch selections and opaque profile settings for a terminal launch.
type LaunchContext struct {
	CWD             string   // CWD is the absolute working directory for the CLI process.
	BackendID       string   // BackendID identifies the native conversation when resuming.
	Model           string   // Model selects the configured model identifier.
	Effort          string   // Effort selects the configured thinking or effort level.
	ManagedAgent    string   // ManagedAgent names the materialized managed definition, if any.
	ExtraArgs       []string // ExtraArgs carries additional operator-configured CLI arguments.
	BackendSettings []byte   // BackendSettings holds opaque profile backend JSON.
	RoleSettings    []byte   // RoleSettings holds opaque profile agent-role JSON.
}

// Observer tracks native evidence for one submission, from baseline through settlement.
type Observer interface {
	Acknowledge(ctx context.Context, id string) (checkpoint string, err error)
	Observe(ctx context.Context, interrupted bool) (Observation, error)
}

// Observation carries attributable native progress and an optional result with its checkpoint.
type Observation struct {
	Progress   []execution.Progress // Progress holds incremental events observed since the previous checkpoint.
	Result     mo.Option[Result]    // Result is present once the active turn reaches a terminal state.
	Checkpoint string               // Checkpoint is the updated opaque observation cursor.
	Idle       bool                 // Idle reports whether the native conversation is no longer running a turn.
}

// Result is the profile's interpretation of native terminal evidence.
type Result struct {
	Response     string               // Response contains the final assistant output text.
	Failure      error                // Failure holds the native error when the turn failed.
	Stopped      bool                 // Stopped reports whether the turn ended due to interruption.
	NonResumable bool                 // NonResumable marks conversations that cannot be resumed later.
	Progress     []execution.Progress // Progress carries settlement-only entries committed once settlement is confirmed.
}

// QuotaSelectors carries the effective CLI invocation inputs used by a terminal quota profile.
type QuotaSelectors struct {
	// Executable names or locates the profile's CLI binary.
	Executable string
	// Env holds effective environment overrides layered over profile defaults.
	Env map[string]string
	// ExtraArgs holds operator-configured CLI arguments.
	ExtraArgs []string
}

// QuotaProfile is an optional capability implemented by terminal profiles that collect subscription quota.
type QuotaProfile interface {
	// ResolveQuota derives a subscription descriptor without invoking external processes.
	ResolveQuota(selectors QuotaSelectors) (quotauc.SubscriptionDescriptor, bool)
	// ProbeQuota reads subscription quota for the effective CLI selectors.
	ProbeQuota(ctx context.Context, selectors QuotaSelectors) (quotauc.ProbeResult, error)
}
