// Package codex implements Subfleet host setup orchestration for Codex CLI.
package codex

import (
	"context"

	"github.com/samber/mo"
)

// ClientSpec carries host-client identifiers injected at application composition time.
type ClientSpec struct {
	ClientName        string
	EventSessionStart string
	EventPostTool     string
	SessionIDEnv      string
}

// HookCommandSpec describes one shell command hook handler in Codex's hooks.json.
type HookCommandSpec struct {
	BinaryPath             string
	Args                   []string
	Timeout                int
	AdditionalContextLimit mo.Option[int]
}

// HookGroupSpec describes one matcher group for a Codex hooks.json event.
type HookGroupSpec struct {
	Matcher string
	Hooks   []HookCommandSpec
}

// HookEventSpec describes the desired Subfleet hook group and matching subcommand for one Codex event.
type HookEventSpec struct {
	EventKey    string
	MatchSubcmd string
	Group       HookGroupSpec
}

// HooksSpec describes all Subfleet-managed hook events in Codex's hooks.json.
type HooksSpec struct {
	Events []HookEventSpec
}

// Settings holds decoded Codex-specific orchestrator profile settings.
type Settings struct {
	SandboxMode    mo.Option[string]
	ApprovalPolicy mo.Option[string]
	WebSearch      mo.Option[string]
	ShellTool      mo.Option[bool]
}

// MCPServerSpec describes the desired [mcp_servers.subfleet] entry in Codex's config.toml.
type MCPServerSpec struct {
	Command        string
	Args           []string
	EnvVars        []string
	ToolTimeoutSec int
}

// ProfileSpec describes a Subfleet-managed Codex profile file to render.
type ProfileSpec struct {
	OwnershipMarker string
	Body            string
	Settings        Settings
}

// FileState describes the lstat and content inspection result for one target path.
type FileState struct {
	Exists  bool
	Regular bool
	Content []byte
}

// ProfileFile represents one regular *.config.toml candidate discovered in CODEX_HOME.
type ProfileFile struct {
	Path    string
	Content []byte
}

// HooksPlan holds pre-computed original and desired Codex hooks.json bytes.
type HooksPlan struct {
	Path     string
	Original []byte
	Updated  []byte
	Existed  bool
	Changed  bool
}

// HookStateEntry holds one parsed [hooks.state."<key>"] entry from local config.toml.
type HookStateEntry struct {
	Enabled     bool
	TrustedHash string
	Raw         map[string]any
}

// ConfigSnapshot holds read-only state parsed from $CODEX_HOME/config.toml.
type ConfigSnapshot struct {
	Existed           bool
	HasMCP            bool
	MatchesDesiredMCP bool
	HooksState        map[string]HookStateEntry
}

// IsHookTrusted reports whether config.toml trusts key with currentHash and has it enabled.
func (s ConfigSnapshot) IsHookTrusted(key, currentHash string) bool {
	entry, ok := s.HooksState[key]
	return ok && entry.Enabled && entry.TrustedHash == currentHash
}

// HookEntry represents one user-scoped hook entry returned by codex app-server hooks/list.
type HookEntry struct {
	Key         string
	EventName   string
	HandlerType string
	Command     string
	SourcePath  string
	Enabled     bool
	CurrentHash string
	Trusted     bool
}

// ConfigEditKind identifies one atomic mutation sent via codex app-server config/batchWrite.
type ConfigEditKind string

const (
	// ConfigEditSetMCP sets [mcp_servers.subfleet] to MCP.
	ConfigEditSetMCP ConfigEditKind = "set_mcp"

	// ConfigEditDeleteMCP removes [mcp_servers.subfleet].
	ConfigEditDeleteMCP ConfigEditKind = "delete_mcp"

	// ConfigEditSetHookTrust trusts and enables HookKey with TrustedHash.
	ConfigEditSetHookTrust ConfigEditKind = "set_hook_trust"

	// ConfigEditSetHookState writes a preserved third-party HookState under HookKey.
	ConfigEditSetHookState ConfigEditKind = "set_hook_state"

	// ConfigEditDeleteHookState removes HookKey from [hooks.state].
	ConfigEditDeleteHookState ConfigEditKind = "delete_hook_state"
)

// ConfigEdit describes one atomic config.toml edit sent via config/batchWrite.
type ConfigEdit struct {
	Kind        ConfigEditKind
	HookKey     string
	MCP         mo.Option[MCPServerSpec]
	TrustedHash string
	HookState   HookStateEntry
}

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=codex -build_constraint=!integration

// RPCSession represents an active codex app-server JSON-RPC session bound to one CODEX_HOME.
type RPCSession interface {
	HooksList(ctx context.Context, codexHome string) ([]HookEntry, error)
	ConfigBatchWrite(ctx context.Context, edits []ConfigEdit) error
	Close()
}

// AppServer starts short-lived codex app-server sessions isolated to a specific CODEX_HOME.
type AppServer interface {
	Start(ctx context.Context, codexHome string) (RPCSession, error)
}

// Store provides filesystem, config decoding, TOML/JSON codecs, and temp-dir I/O for Codex setup.
type Store interface {
	ResolveConfigDir(override string) (string, error)
	DirExists(path string) (bool, error)
	EnsureDir(path string) error
	DecodeSettings(raw mo.Option[[]byte]) (Settings, error)
	RenderProfile(spec ProfileSpec) ([]byte, error)
	ReadConfigSnapshot(path string, desiredMCP mo.Option[MCPServerSpec]) (ConfigSnapshot, error)
	PlanHooksInstall(path string, spec HooksSpec) (HooksPlan, error)
	PlanHooksUninstall(path string, spec HooksSpec) (HooksPlan, error)
	InspectFile(path string) (FileState, error)
	ListProfileFiles(configDir string) ([]ProfileFile, error)
	WriteFile(path string, data []byte) error
	RemoveFile(path string) error
	CreateDryRunTempDir() (tmpDir, canonTmpDir string, cleanup func(), err error)
	CanonicalHooksPath(hooksPath string) string
}
