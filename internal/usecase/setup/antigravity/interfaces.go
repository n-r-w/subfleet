// Package antigravity implements Subfleet host setup orchestration for Antigravity.
package antigravity

import "github.com/samber/mo"

// ToolSpec describes Antigravity's eager and background settings for one exposed MCP tool.
type ToolSpec struct {
	Name       string // Name is the exposed MCP tool identifier.
	Eager      bool   // Eager requests direct registration in Antigravity's tool list.
	Background string // Background sets Antigravity's background execution mode when non-empty.
}

// MCPServerSpec describes the desired Subfleet MCP server registration in Antigravity's mcp_config.json.
type MCPServerSpec struct {
	ServerKey      string     // ServerKey is the map key under mcpServers.
	Command        string     // Command is the executable path invoked for the MCP bridge.
	Args           []string   // Args are command-line arguments passed to Command.
	TimeoutSeconds int        // TimeoutSeconds configures Antigravity's MCP call timeout.
	Tools          []ToolSpec // Tools lists per-tool eager and background overrides.
}

// CommandHookSpec describes one shell command hook in Antigravity's hooks.json.
type CommandHookSpec struct {
	BinaryPath string   // BinaryPath is the executable invoked by the hook command.
	Args       []string // Args are command-line arguments passed to BinaryPath.
	Timeout    int      // Timeout bounds hook execution in seconds.
}

// MatcherHookSpec binds a tool matcher to one or more command hooks.
type MatcherHookSpec struct {
	Matcher string            // Matcher is the regex selecting which tool calls trigger Hooks.
	Hooks   []CommandHookSpec // Hooks are the command hooks executed on matching calls.
}

// HooksSpec describes the desired Subfleet hook group in Antigravity's hooks.json.
type HooksSpec struct {
	GroupKey      string            // GroupKey identifies the Subfleet-managed hook group.
	SessionStart  []CommandHookSpec // SessionStart holds hooks executed when a session starts.
	PostToolUse   []MatcherHookSpec // PostToolUse holds matcher-scoped hooks run after tool calls.
	PreInvocation []CommandHookSpec // PreInvocation holds hooks run before each model invocation.
}

// Settings holds decoded Antigravity orchestrator agent settings.
type Settings struct {
	Description string              // Description is the agent description frontmatter value.
	Tools       mo.Option[[]string] // Tools holds an explicit allowlist of agent tools when set.
}

// AgentSpec describes the managed Antigravity orchestrator agent definition to render.
type AgentSpec struct {
	Name            string              // Name is the agent identifier written to frontmatter.
	Description     string              // Description is the agent description frontmatter value.
	Tools           mo.Option[[]string] // Tools holds an explicit allowlist of agent tools when set.
	OwnershipMarker string              // OwnershipMarker marks the rendered file as managed by Subfleet.
	Body            string              // Body is the trimmed Markdown instruction body.
}

// FileState describes the lstat and content inspection result for one target path.
type FileState struct {
	Exists  bool   // Exists reports whether the target path is present on disk.
	Regular bool   // Regular reports whether the existing path is a regular file.
	Content []byte // Content holds file bytes when Exists and Regular are true.
}

// AgentFile represents one regular agent Markdown file discovered in the agents directory.
type AgentFile struct {
	Path    string // Path is the filesystem path of the discovered agent file.
	Content []byte // Content holds the raw bytes read from Path.
}

// ConfigPlan holds the pre-computed install or uninstall mutation plan for a JSON config file.
type ConfigPlan struct {
	Path    string // Path is the target configuration file path.
	Existed bool   // Existed reports whether Path existed before planning.
	Changed bool   // Changed reports whether Updated differs from the existing file state.
	Updated []byte // Updated holds the serialized configuration bytes to write.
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
