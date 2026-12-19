// Package acp implements the reusable stdio JSON-RPC 2.0 ACP driver and its profile contract.
package acp

import (
	"context"
	"encoding/json/jsontext"
	"time"

	"github.com/n-r-w/subfleet/internal/config/fields"
	"github.com/n-r-w/subfleet/internal/domain/catalog"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/requests"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
)

//go:generate go tool mockgen -destination=profile_mock_test.go -package=acp github.com/n-r-w/subfleet/internal/infra/driver/acp Profile,ManagedDefinitionProfile,Session,StartupCleaner,ProtectedPathsProfile,ModelThinkingProfile

// ProtectedPathsProfile is a registered profile that reports protected installation roots.
type ProtectedPathsProfile interface {
	Profile
	ProtectedRoots(profileSettings []byte, env map[string]string, extraArgs []string) []string
}

// ProfileRegistration binds an ACP profile's metadata, default environment, and strategy implementation.
type ProfileRegistration struct {
	Label      string
	DefaultEnv map[string]string
	Profile    Profile
}

// BackendConfig carries profile-decoded backend executable and opaque backend settings.
type BackendConfig struct {
	Bin      string
	Settings []byte
}

// Binding carries the resolved handler identity and installed version for one ACP executable.
type Binding struct {
	HandlerID        string
	InstalledVersion string
}

// LaunchSnapshot is the immutable ACP launch configuration persisted in session history.
type LaunchSnapshot struct {
	Profile         driver.ProfileKind `json:"profile"`
	Executable      string             `json:"executable"`
	ExtraArgs       []string           `json:"extra_args,omitempty"`
	Env             map[string]string  `json:"env,omitempty"`
	Model           string             `json:"model,omitempty"`
	Thinking        string             `json:"thinking,omitempty"`
	Mode            string             `json:"mode,omitempty"`
	Instructions    string             `json:"instructions,omitempty"`
	ManagedAgent    string             `json:"managed_agent,omitempty"`
	BackendSettings []byte             `json:"backend_settings,omitempty"`
	RoleSettings    []byte             `json:"role_settings,omitempty"`
}

// LaunchContext provides immutable launch parameters to a profile during launch preparation.
type LaunchContext struct {
	Snapshot  LaunchSnapshot
	SessionID string
	CWD       string
}

// DefinitionInput carries role metadata for profiles that render managed agent definition files.
type DefinitionInput struct {
	Name         string
	Description  string
	Body         string
	Tools        []string
	ExcludeTools []string
}

// timeouts bounds ACP handshake, session open/resume, and cancellation waits.
type timeouts struct {
	Handshake time.Duration
	Session   time.Duration
	Cancel    time.Duration
}

// defaultTimeouts returns the standard production deadlines for ACP operations.
func defaultTimeouts() timeouts {
	return timeouts{
		Handshake: framing.DefaultHandshakeLimit,
		Session:   framing.DefaultSessionLimit,
		Cancel:    framing.DefaultCancelLimit,
	}
}

// Profile adapts one ACP CLI's configuration, probing, launch session creation, and protocol policies.
type Profile interface {
	DecodeBackend(f fields.Fields, backend policy.Backend) (BackendConfig, error)
	DecodeAgent(
		f fields.Fields, agent policy.Agent, backend policy.Backend,
	) (mode string, settings []byte, err error)
	SavedSelections(snapshot LaunchSnapshot) driver.LaunchSelection
	CheckAvailability(ctx context.Context, bin string, env map[string]string) catalog.Availability
	BindLaunch(ctx context.Context, bin, cwd string, env map[string]string, extraArgs []string) (Binding, error)
	ValidateBinding(handlerID, installedVersion string, extraArgs []string) error
	PrepareSession(ctx LaunchContext) (Session, error)
	ClientCapabilities() handshake.ClientCapabilities
	SupportsNativeInstructions(caps handshake.AgentCapabilities, snapshot LaunchSnapshot) bool
	SessionMeta(caps handshake.AgentCapabilities, snapshot LaunchSnapshot, resuming bool) any
	SupportsSteering(caps handshake.AgentCapabilities) bool
	PreferResume() bool
	ReapplyOptionsOnResume() bool
	ResolvePermission(req requests.PermissionRequest) requests.PermissionDecision
	NormalizeToolCall(payload updates.ToolCallPayload) updates.ToolCallPayload
	NormalizeToolResult(raw jsontext.Value) string
}

// Session owns per-launch profile resources, CLI arguments, turn filtering, and turn classification.
type Session interface {
	LaunchArgs() ([]string, error)
	BeforeTurn()
	NewBlockFilter() updates.BlockFilter
	ClassifyTurn(in submission.TurnInput) submission.TurnOutcome
	Close() error
}

// ManagedSession opts a profile into unattended launches. The peer must still
// discover the injected bridge and operate without interactive requests.
type ManagedSession interface {
	ManagedLaunchArgs() ([]string, error)
}

// StreamFilter holds back potential in-band diagnostics until block classification.
type StreamFilter interface {
	StreamPrefix(text string) int
}

// CommandProfile identifies native commands that need no server advertisement.
type CommandProfile interface {
	IsCommand(text string) bool
}

// SessionOpener is an optional capability on Session that customizes opening a new session and applying options.
type SessionOpener interface {
	OpenSession(
		ctx context.Context,
		open func(context.Context) (handshake.SessionResult, error),
		apply func(context.Context, handshake.SessionResult) error,
	) (res handshake.SessionResult, handled bool, err error)
}

// TurnRetrier is an optional capability on Session that decides whether a failed turn should retry in place.
type TurnRetrier interface {
	PlanTurnRetry(req submission.TurnRetryRequest) submission.TurnRetryDecision
}

// ManagedDefinitionProfile is an optional capability implemented by ACP profiles that
// materialize managed agent definition files on disk.
type ManagedDefinitionProfile interface {
	NeedsManagedDefinition(agent policy.Agent) bool
	AgentsDir(backendSettings []byte) (string, error)
	DefinitionExtension() string
	RenderDefinition(input DefinitionInput) (string, error)
	AgentNames(roleSettings []byte, extraArgs []string) []string
}

// OptionFallbackProfile supplies vendor-specific configOption fallback IDs keyed by standard ACP category.
type OptionFallbackProfile interface {
	OptionFallbackIDs() map[string][]string
}

// ModelThinkingProfile optionally discovers per-model thinking choices for models
// other than the currently active ACP model.
type ModelThinkingProfile interface {
	ModelThinkingLevels(
		ctx context.Context,
		executable string,
		env map[string]string,
		models []string,
	) map[string][]string
}

// StartupCleaner removes stale profile-owned runtime artifacts on daemon startup.
type StartupCleaner interface {
	CleanupStale(ctx context.Context) error
}
