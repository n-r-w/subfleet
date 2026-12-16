// Package client defines orchestrator client identifiers and lifecycle hook event names.
package client

const (
	// Pi is the orchestrator client identifier for Pi CLI.
	Pi = "pi"

	// EventSessionStart is the Pi lifecycle hook event fired when a session starts or resumes.
	EventSessionStart = "session-start"

	// EventCompact is the Pi lifecycle hook event fired after session compaction.
	EventCompact = "compact"

	// EventPostTool is the Pi lifecycle hook event fired after a Subfleet MCP tool call completes.
	EventPostTool = "post-tool"
)
