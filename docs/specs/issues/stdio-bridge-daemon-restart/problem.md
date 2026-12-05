# An open stdio bridge stops working after a daemon restart

**ISS.01 · Fixed.** Restarting `subfleet serve` invalidates the HTTP transport session held by an already running `subfleet mcp` process. The host remains connected to the bridge, but subsequent tool calls consistently fail:

```text
calling "tools/call": MCP POST: HTTP 404 Not Found: session not found
```

## Reproduction

1. Start `subfleet serve`. Connect a host using `subfleet mcp --url http://127.0.0.1:7337` (or its configured address).
2. Call `init`, then `start` and `wait`. Retain the orchestrator token and session ID.
3. Restart only the daemon, using the same address and state directory. Leave the host and bridge running.
4. Once `GET /health` returns `{"ok":true}`, call `status` with the original token. Then call `init` on the same connection. Both return the transport error above; further calls keep failing.

In the reported run, `GET /api/v1/sessions` still listed the earlier sessions as `suspended`, with `has_runtime: false` and their saved `backend_session_id`. The lost HTTP session is not the stored conversation. The current workaround is to reconnect the host's MCP client so it starts a fresh bridge; restarting the daemon again does not repair the old bridge.

**Evidence:** Runtime observations above are from the incident report. The stale-ID path was verified in source; a separate restart reproduction was not run to file this issue. See [cause and options](solution.md) and [acceptance criteria](prd.md).
