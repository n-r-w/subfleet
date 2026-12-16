// Package client defines orchestrator client and lifecycle hook identifiers shared across layers.
package client

const (
	// Claude identifies the Claude Code orchestrator client on the CLI and in configuration.
	Claude = "claude"

	// EventSessionStart initializes or restores Subfleet context when a client session starts.
	EventSessionStart = "session-start"

	// EventPostTool captures orchestrator_token from Subfleet MCP tool calls as a fallback.
	EventPostTool = "post-tool"
)
