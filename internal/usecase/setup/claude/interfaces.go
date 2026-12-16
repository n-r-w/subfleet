// Package claude implements Subfleet host setup orchestration for Claude Code.
package claude

import "github.com/samber/mo"

// ResolvedPaths holds the resolved filesystem locations managed by Claude Code setup.
type ResolvedPaths struct {
	ConfigDir     string
	MCPConfigPath string
	SettingsPath  string
	AgentsDir     string
}

// AgentSettings holds decoded Claude Code orchestrator agent settings.
type AgentSettings struct {
	Description     string
	Tools           mo.Option[[]string]
	DisallowedTools mo.Option[[]string]
	Model           mo.Option[string]
	Effort          mo.Option[string]
	PermissionMode  mo.Option[string]
}

// AgentRenderSpec describes the managed Claude Code orchestrator agent definition to render.
type AgentRenderSpec struct {
	Name            string
	Description     string
	Tools           mo.Option[[]string]
	DisallowedTools mo.Option[[]string]
	Model           mo.Option[string]
	Effort          mo.Option[string]
	PermissionMode  mo.Option[string]
	OwnershipMarker string
	Body            string
}

// MCPServerSpec describes the desired Subfleet MCP server registration in Claude Code's .claude.json.
type MCPServerSpec struct {
	Transport  string
	Command    string
	Args       []string
	TimeoutMs  int
	AlwaysLoad bool
}

// HookSpec describes one Subfleet lifecycle hook to register in Claude Code's settings.json.
type HookSpec struct {
	EventKey    string
	Matcher     string
	BinaryPath  string
	Args        []string
	Timeout     int
	MatchSubcmd string
}

// HooksInstallSpec describes all Subfleet hooks to upsert in Claude Code's settings.json.
type HooksInstallSpec struct {
	Hooks []HookSpec
}

// HookEventMatch identifies Subfleet command hooks to remove for one hook event.
type HookEventMatch struct {
	EventKey    string
	MatchSubcmd string
}

// HooksUninstallSpec describes all Subfleet hook events to strip from Claude Code's settings.json.
type HooksUninstallSpec struct {
	Events []HookEventMatch
}

// FilePlan holds the pre-computed install or uninstall mutation plan for a JSON config file.
type FilePlan struct {
	Path    string
	Existed bool
	Changed bool
	Updated []byte
}

// FileInspection describes the lstat and content inspection result for one target path.
type FileInspection struct {
	Exists  bool
	Regular bool
	Content []byte
}

// ManagedAgentFile represents one regular Markdown file discovered in the Claude agents directory.
type ManagedAgentFile struct {
	Path    string
	Content []byte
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
