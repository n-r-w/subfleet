// Package acp implements the reusable stdio JSON-RPC 2.0 ACP driver and its profile contract.
package acp

import (
	"context"
	"encoding/json/jsontext"
	"time"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/domain/catalog"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/driver/acp/requests"
	"github.com/n-r-w/subfleet/internal/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
)

//go:generate go tool mockgen -destination=profile_mock_test.go -package=acp github.com/n-r-w/subfleet/internal/driver/acp Profile,ManagedDefinitionProfile,ModelCatalogStartupProfile,DiagnosticLogProfile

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

// LaunchContext provides immutable launch parameters to a profile's CLI argument builder.
type LaunchContext struct {
	Snapshot LaunchSnapshot
	CWD      string
	LogPath  string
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

// Profile adapts one ACP CLI's configuration, probing, launch arguments, and protocol nuances.
type Profile interface {
	DecodeBackend(fields config.Fields, backend policy.Backend) (BackendConfig, error)
	DecodeAgent(
		fields config.Fields, agent policy.Agent, backend policy.Backend,
	) (mode string, settings []byte, err error)
	SavedSelections(snapshot LaunchSnapshot) operator.LaunchSelection
	CheckAvailability(ctx context.Context, bin string, env map[string]string) catalog.Availability
	BindLaunch(ctx context.Context, bin, cwd string, env map[string]string, extraArgs []string) (Binding, error)
	ValidateBinding(handlerID, installedVersion string, extraArgs []string) error
	LaunchArgs(ctx LaunchContext) ([]string, error)
	ClientCapabilities() handshake.ClientCapabilities
	SupportsNativeInstructions(caps handshake.AgentCapabilities, snapshot LaunchSnapshot) bool
	SessionMeta(caps handshake.AgentCapabilities, snapshot LaunchSnapshot, resuming bool) any
	SupportsSteering(caps handshake.AgentCapabilities) bool
	PreferResume() bool
	ReapplyOptionsOnResume() bool
	ResolvePermission(req requests.PermissionRequest) requests.PermissionDecision
	NormalizeToolCall(payload updates.ToolCallPayload) updates.ToolCallPayload
	NormalizeToolResult(raw jsontext.Value) string
	NewBlockFilter() updates.BlockFilter
	IgnoreUpdate(sessionID, updateKind string, raw jsontext.Value) bool
	ClassifyTurn(in submission.TurnInput, logPath string, logOffset int64) submission.TurnOutcome
}

// ManagedDefinitionProfile is an optional capability implemented by ACP profiles that
// materialize tool-restricted managed agent definition files on disk.
type ManagedDefinitionProfile interface {
	NeedsManagedDefinition(agent policy.Agent) bool
	AgentsDir(backendSettings []byte) (string, error)
	DefinitionExtension() string
	RenderDefinition(input DefinitionInput) (string, error)
	AgentNames(roleSettings []byte, extraArgs []string) []string
}

// ModelCatalogStartupProfile identifies temporary model catalog failures during session creation.
type ModelCatalogStartupProfile interface {
	ModelCatalogStartupError(logPath string, logOffset int64) error
}

// DiagnosticLogProfile is an optional capability implemented by ACP profiles that
// attach a private per-launch diagnostic log file under logsDir.
type DiagnosticLogProfile interface {
	PrepareLogFile(logsDir, sessionID string) (logPath string, cleanup func() error, err error)
	LogOffset(logPath string) int64
}
