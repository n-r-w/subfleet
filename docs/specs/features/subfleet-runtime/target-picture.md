# Subfleet runtime

Deliver the local `subfleet` Go binary for Linux and macOS described in [the architecture](../../../arch.md). A host agent delegates work to Pi over RPC stdio, to Codex over app-server stdio, or to Antigravity through tmux. A developer can follow that work from a terminal.

## Acceptance scenarios

1. Start `subfleet serve` with a YAML configuration. Connect over MCP HTTP or through `subfleet mcp`. Initialize an orchestrator, discover the configured agents available to its caller, and start a task on each supported backend. Wait for a result, send a follow-up in the same session, or stop a running turn and inspect its outcome. On failure, the orchestrator gets the outcome or an actionable tool error and the operator can inspect the original cause. Two orchestrators can use the same local session number without mixing their conversations.
2. Open `subfleet watch` in a project. See the project's sessions, recorded history, and new events as they arrive. Reload caller policies without restarting the daemon. A valid change takes effect; an invalid configuration returns an error and leaves the previous configuration active.
3. Interrupt the daemon during a turn and restart it. Read previously committed results and history. Observe a surviving backend without resending the prompt when the driver supports adoption. See an explicit failure for a turn that cannot be recovered.

## Boundaries

- Preserve the public contracts and caller policies in the architecture. `orchestrator_token` identifies the orchestrator making an MCP call and resolves its local session IDs. It is not a human login. Do not add user accounts, passwords, API sign-in, or remote access. Preserve session content and error text; do not introduce general-purpose sanitization.
- Keep implementation and verification self-contained. A Web UI and migration of pre-existing state are outside scope.
- Use the [MCP tool contract](../../../mcp-contract.md) for agent-facing descriptions and replies. The [architecture](../../../arch.md) defines the runtime boundaries.
- Give each runtime check its own loopback port, configuration, state, managed agent directories and tmux socket. Stop only processes started by the check. Report a live CLI check as unverified if it cannot be isolated.

## Verification

Check each implementation unit. Present one final acceptance review covering the three scenarios above, distinguishing real CLI runs from protocol simulations and naming any platform or integration not exercised.
