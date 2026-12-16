package antigravity

const (
	// ClientName identifies the Antigravity host client on the CLI and in orchestrator config.
	ClientName = "antigravity"

	// SubfleetServerKey is Subfleet's owned key in Antigravity's mcp_config.json, hooks.json, and lazy MCP calls.
	SubfleetServerKey = "subfleet"

	// EventSessionStart initializes Subfleet context when an Antigravity conversation starts.
	EventSessionStart = "session-start"

	// EventPostTool captures orchestrator_token from manual Subfleet MCP tool calls as a fallback.
	EventPostTool = "post-tool"

	// EventPreInvocation re-injects Subfleet state after Antigravity compacts a transcript.
	EventPreInvocation = "pre-invocation"
)
