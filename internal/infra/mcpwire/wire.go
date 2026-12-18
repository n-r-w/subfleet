// Package mcpwire defines shared HTTP wire constants for the private bridge-to-daemon MCP transport.
package mcpwire

const (
	// Path is the daemon's Streamable HTTP endpoint.
	Path = "/mcp"

	// AuthorizationHeader carries the public bridge marker on every request.
	AuthorizationHeader = "Authorization"

	// BridgeMarker prevents accidental use of the internal HTTP transport.
	BridgeMarker = "Bearer subfleet-bridge"

	// DelegatedSessionHeader carries the global session ID for delegated clients.
	DelegatedSessionHeader = "X-Subfleet-Session-Id"

	// ManagedProofHeader authenticates one managed handle, never a delegated session.
	ManagedProofHeader = "X-Subfleet-Managed-Proof"

	// ManagedByHooksHeader marks bridge connections whose client manages discovery via lifecycle hooks.
	ManagedByHooksHeader = "X-Subfleet-Managed-By-Hooks"

	// ManagedByHooksValue is the sole accepted value for ManagedByHooksHeader.
	ManagedByHooksValue = "true"

	// ProtocolAdvice marks a caller-facing protocol message on the private daemon-to-bridge hop.
	ProtocolAdvice = `"agent-advice"`
)
