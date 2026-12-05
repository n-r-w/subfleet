# Cause and candidate fixes

The [MCP server](../../../../internal/controller/mcp/service.go) uses the SDK's stateful Streamable HTTP handler. The SDK keeps negotiated HTTP sessions in process memory. A replacement daemon therefore rejects the old `Mcp-Session-Id` before dispatching the tool call.

The [bridge dispatcher](../../../../internal/controller/bridge/service.go) captures the upstream session during protocol initialization. Its [HTTP client](../../../../internal/controller/bridge/http.go) attaches that ID to subsequent POSTs. A failed POST is reported to the host; it does not clear the negotiated state or reopen the event stream. Even the Subfleet `init` tool is sent with the stale ID.

**No fix selected.** Two options to evaluate:

1. Reinitialize only the bridge's upstream connection on a confirmed *unknown transport session* response. Retain the original protocol initialization parameters, repeat `notifications/initialized` if previously sent, and reestablish event-stream admission. Coordinate concurrent calls so they share the replacement connection. Distinguish a request rejected before dispatch from one with an unknown outcome; a generic 404, timeout, or disconnect is not permission to replay `start` or `send`.
2. Evaluate stateless HTTP in the daemon. Before choosing it, verify connection-bound caller/depth, tool admission, progress delivery and cancellation for direct HTTP and bridged clients. Setting the SDK option alone is not evidence that these contracts still hold.

The [existing bridge decision](../../features/subfleet-runtime/decisions.md#stdio-bridge-connection-lifetime) excludes automatic reconnection and replay. This issue requests recovery after a confirmed lost transport session, not general replay.
