# Subfleet runtime

Deliver the local `subfleet` Go binary for Linux and macOS described in [the architecture](../../../arch.md). A host agent delegates work to Pi over RPC stdio, to Codex over app-server stdio, or to Antigravity through tmux. A developer can follow that work from a terminal.

## Acceptance scenarios

1. Start `subfleet serve` with a YAML configuration. Connect over MCP HTTP or through `subfleet mcp`. Initialize an orchestrator, discover the configured agents available to its caller, and start a task on each supported backend. Wait for a result, send a follow-up in the same session, or stop a running turn and inspect its outcome. On failure, the orchestrator gets the outcome or an actionable tool error and the operator can inspect the original cause. Two orchestrators can use the same local session number without mixing their conversations.
2. Open `subfleet watch` in a project. See the project's sessions, recorded history, and new events as they arrive. Reload caller policies without restarting the daemon. A valid change takes effect; an invalid configuration returns an error and leaves the previous configuration active.
3. Interrupt the daemon during a turn and restart it. Read previously committed results and history. Observe a surviving backend without resending the prompt when the driver supports adoption. See an explicit failure for a turn that cannot be recovered.

## Boundaries

- Preserve the public contracts and caller policies in the architecture. `orchestrator_token` identifies the orchestrator making an MCP call and resolves its local session IDs. It is not a human login. Do not add user accounts, passwords, API sign-in, or remote access. Preserve session content and error text; do not introduce general-purpose sanitization.
- Choose implementation details, project dependencies, tests, build changes, and documentation within this repository. Do not add a Web UI, migrate TypeScript data, install global programs, or push commits.
- Use the [MCP tool contract](../../../mcp-contract.md) for all agent-facing descriptions and replies. Use the TypeScript reference only to understand observable behavior and backend CLI protocols. The [Go architecture](../../../arch.md) defines the Go contract. Choose the simplest idiomatic Go design that meets it. Reuse a TypeScript design choice only when the Go implementation has its own reason for it.
- Keep the running TypeScript daemon and its resources untouched. Use a separate loopback port, configuration, state and managed agent directories, and tmux socket for runtime checks. Stop only processes started by the check. If a live CLI check cannot be isolated, report it as unverified rather than running it against the existing installation's resources.

## Decisions specific to the TypeScript reference

- **Driver events (DEC.01):** Do not port the seven-method `DriverEventSink`. Synchronous callbacks from driver I/O into session state would couple the driver to the session's locking and risk re-entering it. The Go session actor receives events on its channel instead.
- **Session storage (DEC.02):** Do not port the separate JSON metadata, turn result, and JSONL event files. That layout requires tracking the committed byte offset and reconciling three files after a crash. A SQLite transaction commits the Go session state, result, and events together.

## Verification

Check each implementation unit. Present one final acceptance review covering the three scenarios above, distinguishing real CLI runs from protocol simulations and naming any platform or integration not exercised.
