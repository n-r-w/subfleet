# Acceptance criteria

With the daemon back on the same address and state directory, and with the host and bridge processes left running:

- A new `status` or `wait` using the previous orchestrator token can read the stored session. A `send` to an otherwise resumable suspended session continues that conversation exactly once.
- A new `init` tool call can create a new orchestrator on the same stdio connection. Other tools work under their normal permissions; recovery requires no manual host, client, or bridge restart.
- Recovery preserves caller and nesting-depth rules, correlates responses to the original request IDs, and leaves progress notifications and cancellation functional. It must not repeat a side-effecting call whose delivery before the restart is uncertain.

Verify through a host connected to the actual stdio bridge and a separately restarted daemon using private state and a test-owned address. An Operator HTTP read alone does not demonstrate recovery.
