// Package acp implements the reusable stdio JSON-RPC 2.0 ACP driver and its profile contract.
package acp

import (
	"context"
	"encoding/json/jsontext"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config/fields"
	"github.com/n-r-w/subfleet/internal/domain/catalog"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/requests"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

//go:generate go tool mockgen -destination=profile_mock_test.go -package=acp github.com/n-r-w/subfleet/internal/infra/driver/acp Profile,ManagedDefinitionProfile,Session,StartupCleaner,ProtectedPathsProfile,ModelThinkingProfile,QuotaProfile,TextGenProfile,CatalogProbeProfile

// ProtectedPathsProfile is a registered profile that reports protected installation roots.
type ProtectedPathsProfile interface {
	Profile
	ProtectedRoots(profileSettings []byte, env map[string]string, extraArgs []string) []string
}

// ProfileRegistration binds an ACP profile's metadata, default environment, and strategy implementation.
type ProfileRegistration struct {
	// Label is the human-readable profile name used in subprocess diagnostics.
	Label string
	// DefaultEnv supplies default environment variables layered beneath backend.Env.
	DefaultEnv map[string]string
	// Profile is the registered strategy implementation.
	Profile Profile
}

// BackendConfig carries profile-decoded backend executable and opaque backend settings.
type BackendConfig struct {
	// Bin is the resolved or configured executable name/path.
	Bin string
	// Settings holds opaque profile-encoded backend configuration bytes.
	Settings []byte
}

// Binding carries the resolved handler identity and installed version for one ACP executable.
type Binding struct {
	// HandlerID identifies the continuation handler compatible with the bound executable.
	HandlerID string
	// InstalledVersion records the detected CLI version string when applicable.
	InstalledVersion string
}

// LaunchSnapshot is the immutable ACP launch configuration persisted in session history.
type LaunchSnapshot struct {
	// Profile identifies which registered ACP profile owns this launch.
	Profile driver.ProfileKind `json:"profile"`
	// Executable is the configured CLI executable name or path.
	Executable string `json:"executable"`
	// ExtraArgs holds additional command-line flags appended on launch.
	ExtraArgs []string `json:"extra_args,omitempty"`
	// Env holds the merged environment overrides for the subprocess.
	Env map[string]string `json:"env,omitempty"`
	// Model is the saved model selection.
	Model string `json:"model,omitempty"`
	// Thinking is the saved thinking/reasoning tier selection.
	Thinking string `json:"thinking,omitempty"`
	// Mode is the optional opaque ACP session mode.
	Mode string `json:"mode,omitempty"`
	// Instructions holds the resolved standing instructions text.
	Instructions string `json:"instructions,omitempty"`
	// ManagedAgent records the materialized managed definition name when used.
	ManagedAgent string `json:"managed_agent,omitempty"`
	// BackendSettings holds opaque profile-encoded backend configuration bytes.
	BackendSettings []byte `json:"backend_settings,omitempty"`
	// RoleSettings holds opaque profile-encoded role configuration bytes.
	RoleSettings []byte `json:"role_settings,omitempty"`
}

// LaunchContext provides immutable launch parameters to a profile during launch preparation.
type LaunchContext struct {
	// Snapshot is the persisted launch configuration being started.
	Snapshot LaunchSnapshot
	// SessionID is the Subfleet session identifier.
	SessionID string
	// CWD is the physical working directory for the subprocess.
	CWD string
}

// DefinitionInput carries role metadata for profiles that render managed agent definition files.
type DefinitionInput struct {
	// Name is the role or hashed managed definition name.
	Name string
	// Description is the role description written into the definition.
	Description string
	// Body is the resolved instructions text body.
	Body string
	// Tools lists allowed tool names when restricted.
	Tools []string
	// ExcludeTools lists excluded tool names when restricted.
	ExcludeTools []string
}

// timeouts bounds ACP handshake, session open/resume, and cancellation waits.
type timeouts struct {
	// Handshake bounds the initialize RPC exchange.
	Handshake time.Duration
	// Session bounds session open, resume, option selection, and prompt writes.
	Session time.Duration
	// Cancel bounds session/cancel notification and drain waits.
	Cancel time.Duration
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
	// ValidateManaged checks a managed orchestrator entry against its resolved backend.
	ValidateManaged(choice policy.ManagedOrchestrator, backend policy.Backend) error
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
	// NormalizeToolResult interprets raw output in the context of its tracked invocation.
	NormalizeToolResult(payload updates.ToolResultPayload) updates.NormalizedToolResult
}

// CompactionProfile optionally declares native context compaction support for an ACP profile.
type CompactionProfile interface {
	// CompactionCommand returns the exact native command text sent over session/prompt.
	CompactionCommand() string
	// SuppressCompactionUsage reports whether usage_update notifications emitted during compaction are stale.
	SuppressCompactionUsage() bool
}

// CompactionSession optionally specializes compaction turn classification on the bound ACP session.
type CompactionSession interface {
	// ClassifyCompaction classifies the outcome of a native compaction exchange.
	ClassifyCompaction(in submission.TurnInput) submission.TurnOutcome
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

// RetryableStartupError wraps a startup validation failure that warrants retrying in a fresh subprocess.
type RetryableStartupError struct {
	// Cause is the underlying startup failure reported when retries are exhausted.
	Cause error
	// DiscardedSessionID is the native session ID discarded by the failed attempt, if any.
	DiscardedSessionID string
}

// Error returns the underlying startup failure text.
func (e *RetryableStartupError) Error() string {
	if e == nil || e.Cause == nil {
		return ""
	}
	return e.Cause.Error()
}

// Unwrap exposes the underlying startup failure for errors.Is and errors.As checks.
func (e *RetryableStartupError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// StartupRetryEvent reports one startup retry transition for logging or ephemeral live status display.
type StartupRetryEvent struct {
	// Attempt is the 1-based index of the failed attempt.
	Attempt int
	// NextAttempt is the 1-based index of the upcoming retry attempt.
	NextAttempt int
	// MaxAttempts is the configured total startup attempt cap.
	MaxAttempts int
	// Delay is the backoff wait before NextAttempt, or zero once NextAttempt has started.
	Delay time.Duration
	// Cause is the failure that triggered this retry.
	Cause error
	// DiscardedSessionID is the native session ID discarded by the failed attempt, if any.
	DiscardedSessionID string
}

// StartupRetrier is an optional capability on Profile that bounds and retries retryable startup attempts
// across fresh subprocesses before any prompt is submitted.
type StartupRetrier interface {
	// RetryStartup executes attempt sequentially inside the profile's startup retry budget before any prompt
	// is dispatched, stopping on nil, cancellation, budget expiry, or any non-retryable error, and invoking
	// onEvent synchronously on each retry wait and active replacement attempt when non-nil.
	RetryStartup(
		ctx context.Context,
		snapshot LaunchSnapshot,
		sessionID string,
		attempt func(context.Context) error,
		onEvent func(context.Context, StartupRetryEvent),
	) error
}

// SessionValidator is an optional capability on Session that validates an opened or resumed session
// before options are applied or any prompt is submitted.
type SessionValidator interface {
	// BeforeOpenSession snapshots per-process diagnostic state immediately before session/new or session/resume.
	BeforeOpenSession()
	// ValidateOpenedSession inspects the newly opened or resumed session before options are applied and
	// returns a RetryableStartupError when startup should restart in a fresh subprocess.
	ValidateOpenedSession(res handshake.SessionResult) error
}

// TurnRetrier is an optional capability on Session that decides whether a failed turn should retry in place.
type TurnRetrier interface {
	PlanTurnRetry(req submission.TurnRetryRequest) submission.TurnRetryDecision
}

// WaitLimitedProfile optionally declares a safe timeout for waits on the injected bridge.
type WaitLimitedProfile interface {
	ManagedWaitLimit() mo.Option[time.Duration]
}

// ManagedDefinitionProfile is an optional capability implemented by ACP profiles that
// materialize managed agent definition files on disk.
type ManagedDefinitionProfile interface {
	// NeedsManagedDefinition reports whether the configured tool filters require a materialized definition file.
	NeedsManagedDefinition(tools, excludeTools []string) bool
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

// CatalogProbeProfile optionally discovers selectable models and thinking levels
// without creating a persistent ACP session.
type CatalogProbeProfile interface {
	// ProbeModelCatalog queries available models and thinking levels for the resolved executable.
	ProbeModelCatalog(ctx context.Context, executable string, env map[string]string) (chat.CatalogSnapshot, error)
}

// StartupCleaner removes stale profile-owned runtime artifacts on daemon startup.
type StartupCleaner interface {
	CleanupStale(ctx context.Context) error
}

// PromptBoundCommandsProfile optionally marks ACP availableCommands as prompt-bound
// conversational skills or workflows rather than silent standalone native commands.
type PromptBoundCommandsProfile interface {
	PromptBoundCommands() bool
}

// TurnUsageMetaProfile optionally extracts a live per-turn ACP token usage object
// from a usage_update notification's _meta payload.
type TurnUsageMetaProfile interface {
	// ExtractTurnUsageMeta returns the raw JSON object holding live per-turn token counts,
	// or nil when the notification _meta omits or does not contain a valid turn-usage object.
	ExtractTurnUsageMeta(meta jsontext.Value) jsontext.Value
}

// QuotaSelectors carries the effective CLI invocation inputs used by an ACP quota profile.
type QuotaSelectors struct {
	// Executable names or locates the profile's CLI binary.
	Executable string
	// Env holds effective environment overrides layered over profile defaults.
	Env map[string]string
	// ExtraArgs holds operator-configured CLI arguments.
	ExtraArgs []string
}

// QuotaProfile is an optional capability implemented by ACP profiles that collect subscription quota.
type QuotaProfile interface {
	// ResolveQuota derives a subscription descriptor without invoking external processes.
	ResolveQuota(selectors QuotaSelectors) (quotauc.SubscriptionDescriptor, bool)
	// ProbeQuota reads subscription quota for the effective CLI selectors.
	ProbeQuota(ctx context.Context, selectors QuotaSelectors) (quotauc.ProbeResult, error)
}

// TextGenProfile is an optional capability for ACP profiles that enforce launch eligibility
// or supply custom isolated launch sessions for stateless one-shot text generation.
type TextGenProfile interface {
	// ValidateTextGen validates whether backend is eligible for isolated one-shot text generation.
	ValidateTextGen(backend policy.Backend) error
	// PrepareTextGen allocates an isolated per-run session for one-shot text generation.
	PrepareTextGen(ctx LaunchContext) (Session, error)
}
