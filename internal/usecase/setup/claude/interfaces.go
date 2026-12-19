// Package claude implements Subfleet host setup orchestration for Claude Code.
package claude

import "github.com/samber/mo"

// ResolvedPaths holds the resolved filesystem locations managed by Claude Code setup.
type ResolvedPaths struct {
	ConfigDir     string // ConfigDir is the resolved Claude configuration directory.
	MCPConfigPath string // MCPConfigPath is the path to Claude Code's .claude.json file.
	SettingsPath  string // SettingsPath is the path to Claude Code's settings.json file.
	AgentsDir     string // AgentsDir is the directory containing custom agent Markdown files.
}

// AgentSettings holds decoded Claude Code orchestrator agent settings.
type AgentSettings struct {
	Description     string              // Description is the agent description frontmatter value.
	Tools           mo.Option[[]string] // Tools holds an explicit allowlist of agent tools when set.
	DisallowedTools mo.Option[[]string] // DisallowedTools holds an explicit denylist of agent tools when set.
	Model           mo.Option[string]   // Model overrides the default Claude model for the agent when set.
	Effort          mo.Option[string]   // Effort overrides the reasoning effort level when set.
	PermissionMode  mo.Option[string]   // PermissionMode overrides Claude Code's permission mode when set.
}

// AgentRenderSpec describes the managed Claude Code orchestrator agent definition to render.
type AgentRenderSpec struct {
	Name            string              // Name is the agent identifier written to frontmatter.
	Description     string              // Description is the agent description frontmatter value.
	Tools           mo.Option[[]string] // Tools holds an explicit allowlist of agent tools when set.
	DisallowedTools mo.Option[[]string] // DisallowedTools holds an explicit denylist of agent tools when set.
	Model           mo.Option[string]   // Model overrides the default Claude model for the agent when set.
	Effort          mo.Option[string]   // Effort overrides the reasoning effort level when set.
	PermissionMode  mo.Option[string]   // PermissionMode overrides Claude Code's permission mode when set.
	OwnershipMarker string              // OwnershipMarker marks the rendered file as managed by Subfleet.
	Body            string              // Body is the trimmed Markdown instruction body.
}

// MCPServerSpec describes the desired Subfleet MCP server registration in Claude Code's .claude.json.
type MCPServerSpec struct {
	Transport  string   // Transport selects the MCP transport type (for example, stdio).
	Command    string   // Command is the executable path invoked for the MCP bridge.
	Args       []string // Args are command-line arguments passed to Command.
	TimeoutMs  int      // TimeoutMs configures the MCP call timeout in milliseconds.
	AlwaysLoad bool     // AlwaysLoad exempts Subfleet tools from deferred tool search.
}

// HookSpec describes one Subfleet lifecycle hook to register in Claude Code's settings.json.
type HookSpec struct {
	EventKey    string   // EventKey is the Claude Code hook event key in settings.json.
	Matcher     string   // Matcher is the regex selecting which tool calls trigger the hook.
	BinaryPath  string   // BinaryPath is the executable invoked by the hook command.
	Args        []string // Args are command-line arguments passed to BinaryPath.
	Timeout     int      // Timeout bounds hook execution in seconds.
	MatchSubcmd string   // MatchSubcmd is the subcommand fragment identifying existing Subfleet hooks.
}

// HooksInstallSpec describes all Subfleet hooks to upsert in Claude Code's settings.json.
type HooksInstallSpec struct {
	Hooks []HookSpec // Hooks lists the lifecycle hooks to upsert.
}

// HookEventMatch identifies Subfleet command hooks to remove for one hook event.
type HookEventMatch struct {
	EventKey    string // EventKey is the Claude Code hook event key in settings.json.
	MatchSubcmd string // MatchSubcmd is the subcommand fragment identifying hooks to remove.
}

// HooksUninstallSpec describes all Subfleet hook events to strip from Claude Code's settings.json.
type HooksUninstallSpec struct {
	Events []HookEventMatch // Events lists the event and subcommand matchers to strip.
}

// FilePlan holds the pre-computed install or uninstall mutation plan for a JSON config file.
type FilePlan struct {
	Path    string // Path is the target configuration or agent file path.
	Existed bool   // Existed reports whether Path existed before planning.
	Changed bool   // Changed reports whether Updated differs from the existing file state.
	Updated []byte // Updated holds the serialized file bytes to write.
}

// FileInspection describes the lstat and content inspection result for one target path.
type FileInspection struct {
	Exists  bool   // Exists reports whether the target path is present on disk.
	Regular bool   // Regular reports whether the existing path is a regular file.
	Content []byte // Content holds file bytes when Exists and Regular are true.
}

// ManagedAgentFile represents one regular Markdown file discovered in the Claude agents directory.
type ManagedAgentFile struct {
	Path    string // Path is the filesystem path of the discovered agent file.
	Content []byte // Content holds the raw bytes read from Path.
}

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=claude -build_constraint=!integration github.com/n-r-w/subfleet/internal/usecase/setup/claude Store

// Store provides filesystem, settings decoding, JSON planning, and agent rendering I/O for Claude Code setup.
type Store interface {
	ResolvePaths(configDir string) (ResolvedPaths, error)
	DecodeSettings(raw mo.Option[[]byte]) (AgentSettings, error)
	RenderAgent(spec AgentRenderSpec) ([]byte, error)
	PlanMCPInstall(path string, spec MCPServerSpec) (FilePlan, error)
	PlanMCPUninstall(path string) (FilePlan, error)
	PlanHooksInstall(path string, spec HooksInstallSpec) (FilePlan, error)
	PlanHooksUninstall(path string, spec HooksUninstallSpec) (FilePlan, error)
	InspectFile(path string) (FileInspection, error)
	ListAgentFiles(agentsDir string) ([]ManagedAgentFile, error)
	WriteFile(path string, data []byte) error
	RemoveFile(path string) error
}
