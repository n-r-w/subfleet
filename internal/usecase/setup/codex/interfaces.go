// Package codex implements Subfleet host setup orchestration for Codex CLI.
package codex

import (
	"context"

	"github.com/samber/mo"
)

// HookCommandSpec describes one shell command hook handler in Codex's hooks.json.
type HookCommandSpec struct {
	BinaryPath             string         // BinaryPath is the executable invoked by the hook command.
	Args                   []string       // Args are command-line arguments passed to BinaryPath.
	Timeout                int            // Timeout bounds hook execution in seconds.
	AdditionalContextLimit mo.Option[int] // AdditionalContextLimit caps additional context bytes when set.
}

// HookGroupSpec describes one matcher group for a Codex hooks.json event.
type HookGroupSpec struct {
	Matcher string            // Matcher is the regex selecting which tool calls trigger Hooks.
	Hooks   []HookCommandSpec // Hooks are the command handlers in this matcher group.
}

// HookEventSpec describes the desired Subfleet hook group and matching subcommand for one Codex event.
type HookEventSpec struct {
	EventKey    string        // EventKey is the Codex hooks.json event key.
	MatchSubcmd string        // MatchSubcmd is the subcommand fragment identifying existing Subfleet hooks.
	Group       HookGroupSpec // Group holds the desired matcher group for install operations.
}

// HooksSpec describes all Subfleet-managed hook events in Codex's hooks.json.
type HooksSpec struct {
	Events []HookEventSpec // Events lists the managed hook events.
}

// Settings holds decoded Codex-specific orchestrator profile settings.
type Settings struct {
	SandboxMode    mo.Option[string] // SandboxMode overrides Codex's sandbox mode when set.
	ApprovalPolicy mo.Option[string] // ApprovalPolicy overrides Codex's approval policy when set.
	WebSearch      mo.Option[string] // WebSearch configures Codex's web search mode when set.
	ShellTool      mo.Option[bool]   // ShellTool enables or disables Codex's shell tool when set.
}

// MCPServerSpec describes the desired [mcp_servers.subfleet] entry in Codex's config.toml.
type MCPServerSpec struct {
	Command        string   // Command is the executable path invoked for the MCP bridge.
	Args           []string // Args are command-line arguments passed to Command.
	EnvVars        []string // EnvVars lists host environment variables forwarded to the MCP server.
	ToolTimeoutSec int      // ToolTimeoutSec configures the MCP tool timeout in seconds.
}

// ProfileSpec describes a Subfleet-managed Codex profile file to render.
type ProfileSpec struct {
	OwnershipMarker string   // OwnershipMarker marks the rendered profile as managed by Subfleet.
	Settings        Settings // Settings holds the decoded Codex profile settings to emit.
}

// FileState describes the lstat and content inspection result for one target path.
type FileState struct {
	Exists  bool   // Exists reports whether the target path is present on disk.
	Regular bool   // Regular reports whether the existing path is a regular file.
	Content []byte // Content holds file bytes when Exists and Regular are true.
}

// ProfileFile represents one regular *.config.toml candidate discovered in CODEX_HOME.
type ProfileFile struct {
	Path    string // Path is the filesystem path of the discovered profile file.
	Content []byte // Content holds the raw bytes read from Path.
}

// HooksPlan holds pre-computed original and desired Codex hooks.json bytes.
type HooksPlan struct {
	Path     string // Path is the target hooks.json path.
	Original []byte // Original holds the file bytes read before planning.
	Updated  []byte // Updated holds the serialized hooks.json bytes to write.
	Existed  bool   // Existed reports whether Path existed before planning.
	Changed  bool   // Changed reports whether Updated differs from the existing file state.
}

// HookStateEntry holds one parsed [hooks.state."<key>"] entry from local config.toml.
type HookStateEntry struct {
	Enabled     bool           // Enabled reports whether the hook is enabled in config.toml.
	TrustedHash string         // TrustedHash is the trusted command hash recorded for the hook.
	Raw         map[string]any // Raw preserves unrecognized fields for third-party entries during re-keying.
}

// ConfigSnapshot holds read-only state parsed from $CODEX_HOME/config.toml.
type ConfigSnapshot struct {
	Existed           bool                      // Existed reports whether config.toml was present on disk.
	HasMCP            bool                      // HasMCP reports whether [mcp_servers.subfleet] is present.
	MatchesDesiredMCP bool                      // MatchesDesiredMCP reports whether the MCP entry matches desired state.
	HooksState        map[string]HookStateEntry // HooksState maps hook keys to persisted [hooks.state] entries.
}

// IsHookTrusted reports whether config.toml trusts key with currentHash and has it enabled.
func (s ConfigSnapshot) IsHookTrusted(key, currentHash string) bool {
	entry, ok := s.HooksState[key]
	return ok && entry.Enabled && entry.TrustedHash == currentHash
}

// HookEntry represents one user-scoped hook entry returned by codex app-server hooks/list.
type HookEntry struct {
	Key         string // Key is Codex's unique hooks.state identifier for this entry.
	EventName   string // EventName is the hook lifecycle event name reported by Codex.
	HandlerType string // HandlerType is the hook handler kind (for example, command).
	Command     string // Command is the full shell command registered for the hook.
	SourcePath  string // SourcePath is the hooks.json path that defined the hook.
	Enabled     bool   // Enabled reports whether Codex currently treats the hook as enabled.
	CurrentHash string // CurrentHash is the current content hash computed by Codex.
	Trusted     bool   // Trusted reports whether Codex currently trusts CurrentHash.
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
	Kind        ConfigEditKind           // Kind selects which mutation config/batchWrite applies.
	HookKey     string                   // HookKey identifies the [hooks.state] entry for hook edits.
	MCP         mo.Option[MCPServerSpec] // MCP holds the server spec for ConfigEditSetMCP.
	TrustedHash string                   // TrustedHash is the hash written for ConfigEditSetHookTrust.
	HookState   HookStateEntry           // HookState is the preserved entry for ConfigEditSetHookState.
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
