// Package codex defines host-client wire constants for Codex CLI.
package codex

const (
	// ClientName identifies the Codex CLI host client on the CLI and in orchestrator config.
	ClientName = "codex"

	// EventSessionStart initializes or restores Subfleet context when a Codex session starts, compacts, or resumes.
	EventSessionStart = "session-start"

	// EventPostTool captures orchestrator_token from Subfleet MCP tool calls.
	EventPostTool = "post-tool"
)
