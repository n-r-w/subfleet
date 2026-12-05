# Cause and implemented fix

The [MCP server](../../../../internal/controller/mcp/service.go) uses the SDK's stateful Streamable HTTP handler. The SDK keeps negotiated HTTP sessions in process memory. A replacement daemon therefore rejects the old `Mcp-Session-Id` before dispatching the tool call.

The [bridge dispatcher](../../../../internal/controller/bridge/service.go) previously captured the upstream session once during protocol initialization and attached that ID to every subsequent POST without clearing or replacing stale transport state.

**Selected fix: Option 1 (bridge upstream session recovery).** Stateless HTTP in the daemon (Option 2) was rejected because the daemon relies on stateful sessions for connection-bound caller and depth admission, SSE progress delivery alongside `JSONResponse: true`, and `notifications/cancelled` delivery.

The bridge now:

1. Recognizes a confirmed *unknown transport session* response (`HTTP 404 Not Found` with `text/plain` body `session not found`) when a negotiated `Mcp-Session-Id` was sent. Generic 404s, timeouts, disconnects, 503s, and other transport errors do not trigger recovery or replay.
2. Retains the original `initialize` request (and `notifications/initialized` once sent) in a shared mutex-protected session state.
3. Coordinates concurrent callers encountering the same stale session ID through a single-flight recovery so they share one replacement upstream session.
4. Replays `initialize` (with the bridge's bound `X-Subfleet-Caller` and `X-Subfleet-Depth` headers), repeats `notifications/initialized`, reestablishes the GET event stream, cancels any previous GET stream, and deletes any partially initialized session on failure.
5. Retries the rejected request once on the replacement session and uses the replacement session ID for later calls, cancellation, and disconnect `DELETE`.

The [existing bridge decision](../../features/subfleet-runtime/decisions.md#stdio-bridge-connection-lifetime) still excludes general replay on ambiguous transport failures.
