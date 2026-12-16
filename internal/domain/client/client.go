// Package client defines orchestrator client, MCP server key, and lifecycle hook identifiers shared across layers.
package client

const (
	// Antigravity identifies the Antigravity orchestrator client on the CLI and in configuration.
	Antigravity = "antigravity"

	// Claude identifies the Claude Code orchestrator client on the CLI and in configuration.
	Claude = "claude"

	// Codex identifies the Codex CLI orchestrator client on the CLI and in configuration.
	Codex = "codex"

	// SubfleetServerKey is Subfleet's owned key in host client MCP server maps.
	SubfleetServerKey = "subfleet"

	// EventSessionStart initializes or restores Subfleet context when a client session starts.
	EventSessionStart = "session-start"

	// EventPostTool captures orchestrator_token from Subfleet MCP tool calls as a fallback.
	EventPostTool = "post-tool"

	// EventPreInvocation restores Subfleet context after conversation checkpoints.
	EventPreInvocation = "pre-invocation"
)
