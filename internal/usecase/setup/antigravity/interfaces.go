// Package antigravity implements Subfleet host setup orchestration for Antigravity.
package antigravity

import "github.com/samber/mo"

// ClientSpec carries host-client identifiers injected at application composition time.
type ClientSpec struct {
	ClientName         string
	ServerKey          string
	EventSessionStart  string
	EventPostTool      string
	EventPreInvocation string
}

// ToolSpec describes Antigravity's eager and background settings for one exposed MCP tool.
type ToolSpec struct {
	Name       string
	Eager      bool
	Background string
}

// MCPServerSpec describes the desired Subfleet MCP server registration in Antigravity's mcp_config.json.
type MCPServerSpec struct {
	ServerKey      string
	Command        string
	Args           []string
	TimeoutSeconds int
	Tools          []ToolSpec
}

// CommandHookSpec describes one shell command hook in Antigravity's hooks.json.
type CommandHookSpec struct {
	BinaryPath string
	Args       []string
	Timeout    int
}

// MatcherHookSpec binds a tool matcher to one or more command hooks.
type MatcherHookSpec struct {
	Matcher string
	Hooks   []CommandHookSpec
}

// HooksSpec describes the desired Subfleet hook group in Antigravity's hooks.json.
type HooksSpec struct {
	GroupKey      string
	SessionStart  []CommandHookSpec
	PostToolUse   []MatcherHookSpec
	PreInvocation []CommandHookSpec
}

// Settings holds decoded Antigravity orchestrator agent settings.
type Settings struct {
	Description string
	Tools       mo.Option[[]string]
}

// AgentSpec describes the managed Antigravity orchestrator agent definition to render.
type AgentSpec struct {
	Name            string
	Description     string
	Tools           mo.Option[[]string]
	OwnershipMarker string
	Body            string
}

// FileState describes the lstat and content inspection result for one target path.
type FileState struct {
	Exists  bool
	Regular bool
	Content []byte
}

// AgentFile represents one regular agent Markdown file discovered in the agents directory.
type AgentFile struct {
	Path    string
	Content []byte
}

// ConfigPlan holds the pre-computed install or uninstall mutation plan for a JSON config file.
type ConfigPlan struct {
	Path    string
	Existed bool
	Changed bool
	Updated []byte
}

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=antigravity -build_constraint=!integration

// Store provides filesystem, settings decoding, JSON planning, and agent rendering I/O for Antigravity setup.
type Store interface {
	ResolveConfigDir(override string) (string, error)
	DecodeSettings(raw mo.Option[[]byte]) (Settings, error)
	RenderAgent(spec AgentSpec) ([]byte, error)
	PlanMCPInstall(path string, spec MCPServerSpec) (ConfigPlan, error)
	PlanMCPUninstall(path, serverKey string) (ConfigPlan, error)
	PlanHooksInstall(path string, spec HooksSpec) (ConfigPlan, error)
	PlanHooksUninstall(path, groupKey string) (ConfigPlan, error)
	InspectFile(path string) (FileState, error)
	ListAgentFiles(agentsDir string) ([]AgentFile, error)
	WriteFile(path string, data []byte) error
	RemoveFile(path string) error
}
