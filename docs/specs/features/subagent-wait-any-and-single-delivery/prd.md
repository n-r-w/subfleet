# Any-Only Subagent Wait and Single-Delivery Result Semantics

## Definitions

See the [Subfleet glossary](../../../terms.md) for `orchestrator`, `subagent`, `session`, `turn`, and `settlement`.

- **Active session (for wait)**: A delegated session that is either currently running/submitting a turn or has a settled turn whose result has not yet been delivered to its caller.
- **Inactive session (for wait)**: A delegated session with no running/pending turn and no undelivered settled result (for example, its latest turn result was already returned by an earlier `subagent_wait`, or its `stopped`/`failed` outcome was consumed via MCP `subagent_stop`).

## Context and Problem

`subagent_wait` currently accepts an optional `mode` parameter (`"all"` or `"any"`) that defaults to `"all"`, and treats observation as stateless: every settled session immediately returns its full latest turn result on every subsequent `subagent_wait` call.

This design creates two practical problems for orchestrators:

1. **Avoidable idle time and delayed failure reaction (`mode: "all"`):** When multiple subagents run in parallel, one subagent frequently finishes or fails much earlier than the slowest sibling. Waiting for all requested sessions forces the orchestrator to stay idle until the longest task finishes instead of processing completed output, starting dependent work, or reacting to an early failure. Blocking for the slowest session also increases the likelihood of hitting finite host per-call MCP timeouts before returning already-finished results, and increases prompt-cache expiration risk when total batch wall time exceeds cache TTL even though individual subagents finish at shorter intervals.
2. **Repeated re-delivery of already-consumed results:** Because `subagent_wait` does not track whether a turn result was already delivered, passing a previously completed session ID again (either alone or alongside still-running sessions) immediately returns the same full turn response again instead of waiting for remaining active sessions or informing the caller that the session is no longer active.

## Goal

1. Simplify `subagent_wait` so it always returns as soon as at least one requested active session settles, removing the `mode` parameter.
2. Enforce durable single-delivery semantics per settled turn so a delivered result is never returned a second time, unread settled results cannot be silently overwritten by `subagent_send`, and repeated waits for inactive sessions produce a clear, concise, non-error inactive notice while still waiting for any active sessions in the same call.

## Affected Scenarios

- An orchestrator runs multiple subagents in parallel and processes each result as soon as it becomes available.
- A fast subagent completes or fails before the orchestrator calls `subagent_wait` for the first time, or finishes much earlier than slower siblings.
- An orchestrator calls `subagent_wait` with a session ID whose latest turn result was already returned earlier (alone or mixed with still-running sessions).
- An orchestrator sends a follow-up task via `subagent_send` to a previously inactive session and waits for the new turn's result, or mistakenly calls `subagent_send` while a prior turn's settled result is still unread.
- An orchestrator stops a subagent via MCP `subagent_stop` (either before or concurrently with `subagent_wait`) and later or concurrently waits on that session.
- An operator stops a subagent from Web UI (`stopped_by: "user"`) and the orchestrator learns of the stop through `subagent_wait`.
- A daemon restarts between a delivered `subagent_wait` and a subsequent `subagent_wait` referencing the same session.
- An operator inspects `subagent_wait` calls in Web Workbench Timeline, Web Monitor Transcript, or TUI `watch`.

## Scope and Non-Scope

### In Scope

- Removing the `mode` input argument from `subagent_wait` across the MCP schema, tool handler, internal wait request/storage structures, Operator/Web API types (`WebAction.any`, `TranscriptSubagentCall.mode`), operator monitoring views (Web Workbench Timeline, Web Monitor Transcript, and TUI `watch`), and [docs/mcp-contract.md](../../../mcp-contract.md).
- Persisting per-attempt delivery state so each settled turn result (including stopped unaccepted follow-ups and live write-fault failures) is delivered at most once through `subagent_wait`.
- Rejecting `subagent_send` with an actionable tool error when a resumable session currently has an unread settled result, while preserving steering on running sessions.
- Returning flat optional `inactive_session_ids` and `notice` fields in `subagent_wait` JSON output when inactive session IDs are present, covering mixed active/inactive batches, all-inactive batches, and timeout responses.
- Enforcing delivery consumption rules for MCP `subagent_stop` (`stopped` and `failed` consumed, `completed` preserved) versus operator Web UI stop (`stopped_by: "user"` preserved until delivered once or explicitly stopped by parent), including concurrent `subagent_wait` + `subagent_stop`.
- Updating Web Workbench Timeline (`Delegation`), Web Monitor Transcript (`TranscriptView` verified wait actions and `SubagentCallBody`), and TUI `watch` per the approved [conceptual UI mockup](mockup.html): removing `Any`/`All` and `Mode`, displaying consistent `Inactive` status across all three surfaces, keeping single-line title-only headers when expanded on `subagent_wait` rows, removing duplicated `Operation`/`State` metadata in `subagent_wait` transcript bodies, and rendering `Wait results` responses in framed blocks with `Copy` and capped height (`Show all` toggle).
- Updating unit, integration, and end-to-end tests covering the updated MCP contract, UI/monitoring rendering, and durable delivery behavior.

### Out of Scope

- Adding a separate MCP tool to re-read previously delivered turn responses (context management after receiving a result belongs to the calling agent).
- Changing `subagent_status` to include response text.
- Maintaining backwards compatibility for callers passing the removed `mode` argument.
- Retroactively altering historical `subagent_wait` activity records from before the change.
- Refactoring generic non-wait tool call expansion (`execute`, `read`, `write`, etc.) in `History` and `TranscriptEntryBody` (tracked separately).

## Requirements

### Functional Requirements

- [X] **FRQ.01 (Remove `mode`; always return on first settled active session):**
  - Remove `mode` from the `subagent_wait` MCP input schema and handler.
  - `subagent_wait` always returns as soon as at least one requested active session settles, including all requested active sessions that have settled by that moment.
  - Keep `subagent_wait` MCP `ToolAnnotations` as read-only (`readOnlyHint: true`, `openWorldHint: false`) because the tool observes delegated results without modifying workspace files, processes, or subagent execution.
  - Remove wait-mode metadata fields (`any` / `mode`) from Operator/Web API models and operator-facing monitoring displays (Web Workbench Timeline, Web Monitor Transcript, and TUI `watch`).
- [X] **FRQ.02 (Single-delivery result semantics per turn and unread-result protection on `subagent_send`):**
  - A settled turn's result (`outcome`, optional `stopped_by`, and `response` when `completed`) is returned by `subagent_wait` at most once for that turn, including across concurrent `subagent_wait` calls referencing overlapping session IDs.
  - A turn that settles before the first `subagent_wait` remains undelivered (active for wait) until its result is returned once.
  - Calling `subagent_send` on a session that currently has an unread settled result (`completed`, `failed`, or operator-stopped `stopped_by: "user"`) MUST fail with an actionable MCP tool error instructing the caller to call `subagent_wait` before sending a follow-up, without admitting a new attempt or altering session state.
  - Calling `subagent_send` on an **inactive** resumable session makes the session active again for the new turn without affecting earlier turns; if a follow-up submission fails before acceptance without shadowing the prior turn, the prior turn's delivery state remains intact.
  - Calling `subagent_send` on a **running** session (steering) remains permitted; if queued steering fails together with the running turn (`SteeringFailed`), the latest visible `failed` outcome is delivered once.
  - A `subagent_wait` call that fails validation/authorization (for example, contains an unknown session ID), times out without returning a session's result, or is canceled before or during the durable claim commit does not mark any session's turn as delivered. Once the durable claim commits on the server, delivery is irreversible even if the caller disconnects while the response is being written over the transport.
- [X] **FRQ.03 (Non-error inactive-session response in `subagent_wait`):**
  - Passing one or more inactive `session_ids` to `subagent_wait` is normal operation and MUST NOT return an MCP tool error.
  - Wire format: include optional flat top-level fields `inactive_session_ids` (array of caller-local IDs in requested order) and `notice` (concise explanation that inactive sessions have no running task or unread result and no response will arrive) whenever at least one requested session is inactive; omit both fields when no requested session is inactive.
  - **Mixed batch** (at least one active session and one or more inactive sessions): `subagent_wait` waits until at least one active session settles (or returns immediately if an active session already has an undelivered settled result) and returns the settled active result(s) in `results` together with `inactive_session_ids` and `notice`.
  - **All-inactive batch** (every requested session ID is inactive): `subagent_wait` returns immediately without blocking and without setting `timed_out`, with `results: []`, `inactive_session_ids`, and `notice`.
  - **Timeout on a mixed batch**: when the deadline expires before any active session settles, `subagent_wait` returns `timed_out: true`, `results: []`, `inactive_session_ids`, and `notice`; still-running sessions remain active and undelivered.
- [X] **FRQ.04 (Interaction with MCP `subagent_stop` and operator Web UI stop):**
  - When MCP `subagent_stop` succeeds and stops an active turn (`outcome: "stopped"`) or observes a terminal `stopped` or `failed` turn (whether drained during stop or already settled), that turn is immediately marked delivered and the session is inactive for `subagent_wait` (and immediately eligible for follow-up `subagent_send` when resumable). If an interrupt or release error is already known before committing a turn settlement (for example, an unsuccessful interrupt without a terminal event), `subagent_stop` does not consume a failed turn's delivery; once a parent stop or drained failure commits delivery atomically to keep concurrent waits consistent (`SCN.10`), a subsequent cleanup or secondary storage fault does not retract that delivery marker.
  - When MCP `subagent_stop` runs concurrently with an already-blocking `subagent_wait` on the same session and consumes a `stopped`/`failed` outcome, the concurrent `subagent_wait` wakes up and treats that session as inactive (returning immediately with `results: []` and `inactive_session_ids` if no other active sessions remain, or continuing to wait for remaining active siblings and reporting it in `inactive_session_ids` on return).
  - When MCP `subagent_stop` observes a turn that had already `completed` before stopping (or completed during drain), that turn's response remains undelivered so one subsequent `subagent_wait` still returns the `completed` result and `response` (and `subagent_send` rejects until that response is read), after which the session becomes inactive.
  - When an operator stops a subagent from Web UI or Operator API (`stopped_by: "user"`), the stop outcome remains undelivered so one subsequent `subagent_wait` delivers `{"outcome":"stopped","stopped_by":"user"}` (unless the parent orchestrator explicitly invokes MCP `subagent_stop` first).
- [X] **FRQ.05 (Contract, monitoring UI, and tool description updates):**
  - Update [docs/mcp-contract.md](../../../mcp-contract.md) and the `subagent_wait` / `subagent_send` / `subagent_stop` tool descriptions/schemas to reflect removal of `mode`, single-delivery semantics, `inactive_session_ids` + `notice`, unread-result rejection on `subagent_send`, and `subagent_stop` interaction.
  - Update Web Workbench Timeline (`Delegation`), Web Monitor Transcript (verified `subagent_wait` actions in `TranscriptView` and `SubagentCallBody`), and TUI `watch` per [mockup.html](mockup.html): display `Inactive` status consistently across all three surfaces, keep expanded `subagent_wait` headers compact (title-only without repeating target previews), remove duplicated `Operation`/`State` metadata in `subagent_wait` transcript detail, render `Wait results` responses in framed blocks with `Copy` and capped height (`Show all` toggle), and display `stopped_by` attribution in Monitor/Transcript and `watch`.

### Non-Functional Requirements

- [X] **NRQ.01 (Durable delivery state across restarts):**
  - Turn delivery state is persisted in SQLite so that restarting the daemon does not cause a previously delivered turn result (including a delivered live write-fault failure on a writable attempts table) to be returned again. If a durable claim cannot be persisted to SQLite, `subagent_wait` fails with a storage error rather than emitting a non-durable delivery.
- [X] **NRQ.02 (Verification and clean contract removal):**
  - All new and changed behaviors (any-only waiting, single delivery, concurrent wait atomicity, unread-result rejection on `subagent_send`, mixed/all-inactive/timeout responses, `subagent_send` reactivation, MCP `subagent_stop` vs operator UI stop, concurrent wait + stop, restart persistence, and Workbench/Monitor/`watch` rendering) are verified through unit, integration, and end-to-end tests in `tests/`.
  - No compatibility shim or silent acceptance for the removed `mode` parameter is kept.

## Justification of Requirements

- `FRQ.01` eliminates idle blocking on slow siblings, speeds up error detection, keeps prompt caches warmer across staggered completions, and removes an unnecessary MCP parameter and UI field.
- `FRQ.02` and `NRQ.01` ensure each delegated task result behaves like a delivered message rather than a replayed snapshot, preventing repeated re-delivery even across concurrent calls and daemon restarts, and prevent callers from accidentally losing unread results or ignoring operator stops via premature `subagent_send`.
- `FRQ.03` prevents repeated waits on inactive sessions from returning duplicate payloads or failing as tool errors, while still letting mixed calls complete cleanly for active sessions.
- `FRQ.04` preserves access to an unread `completed` answer when `subagent_stop` races with completion and preserves operator-initiated `stopped_by: "user"` visibility for the orchestrator, while avoiding redundant waits on parent-stopped or already-reported failed turns.
- `FRQ.05` and `NRQ.02` keep the public contract, agent guidance, monitoring interfaces, and test suite aligned with no legacy leftovers.

## Critical Scenarios

- **SCN.01 (Parallel subagents return incrementally without `mode`):**
  - Actor: Orchestrator with two running sessions `sf-1` (fast) and `sf-2` (slow).
  - Trigger: Orchestrator calls `subagent_wait` with `session_ids: ["sf-1", "sf-2"]` (no `mode` parameter).
  - Expected: As soon as `sf-1` finishes, `subagent_wait` returns `results: [{"session_id":"sf-1","outcome":"completed","response":"..."}]` (with `inactive_session_ids` and `notice` omitted) while `sf-2` continues running. When `sf-2` later finishes and the orchestrator calls `subagent_wait` with `["sf-2"]`, `sf-2`'s result is returned.
- **SCN.02 (Session finishes before first `subagent_wait`):**
  - Actor: Orchestrator starts `sf-1` and `sf-2`; `sf-1` completes before `subagent_wait` is invoked.
  - Trigger: Orchestrator calls `subagent_wait` with `session_ids: ["sf-1", "sf-2"]`.
  - Expected: `subagent_wait` returns immediately with `sf-1`'s `completed` result and `response`, marking `sf-1`'s turn as delivered.
- **SCN.03 (Mixed batch with one active session and one inactive session):**
  - Actor: Orchestrator has already received `sf-1`'s result from an earlier `subagent_wait`; `sf-2` is still running.
  - Trigger: Orchestrator calls `subagent_wait` with `session_ids: ["sf-1", "sf-2"]`.
  - Expected: `subagent_wait` does not return a tool error and does not return immediately with `sf-1`'s old response. It waits until `sf-2` finishes, then returns `sf-2`'s result in `results` plus `inactive_session_ids: ["sf-1"]` and `notice`.
- **SCN.04 (All-inactive batch):**
  - Actor: Orchestrator has already received `sf-1`'s result and has not sent a follow-up turn.
  - Trigger: Orchestrator calls `subagent_wait` with `session_ids: ["sf-1"]`.
  - Expected: `subagent_wait` returns immediately without a tool error and without `timed_out`, with `results: []`, `inactive_session_ids: ["sf-1"]`, and `notice`.
- **SCN.05 (Timeout on a mixed batch):**
  - Actor: `sf-1` is inactive (result already delivered); `sf-2` is still running past `timeout_seconds`.
  - Trigger: Orchestrator calls `subagent_wait` with `session_ids: ["sf-1", "sf-2"]` and a short timeout.
  - Expected: On timeout, `subagent_wait` returns `timed_out: true`, `results: []`, `inactive_session_ids: ["sf-1"]`, and `notice`; `sf-2` remains active and undelivered.
- **SCN.06 (Follow-up turn reactivates an inactive session):**
  - Actor: `sf-1` is inactive after turn 1 was delivered via `subagent_wait`.
  - Trigger: Orchestrator calls `subagent_send` on `sf-1` for turn 2, then calls `subagent_wait` with `["sf-1"]`.
  - Expected: `subagent_wait` waits for turn 2 and returns turn 2's result once; a subsequent `subagent_wait` for `["sf-1"]` reports `sf-1` inactive again.
- **SCN.07 (MCP `subagent_stop` interaction with stopped/failed vs unread completed response):**
  - Actor: Orchestrator calls `subagent_stop` on `sf-1` (stops running turn -> `{"outcome":"stopped"}`), on `sf-2` (races with completion -> `{"outcome":"completed"}`), and on `sf-3` (observes already-failed turn -> `{"outcome":"failed"}`).
  - Trigger: Orchestrator subsequently calls `subagent_wait` with `["sf-1"]`, `["sf-2"]`, and `["sf-3"]`.
  - Expected: Waiting on `sf-1` or `sf-3` immediately reports them inactive without a tool error. Waiting on `sf-2` returns `sf-2`'s `completed` result with `response` once, and a second wait on `sf-2` reports `sf-2` inactive.
- **SCN.08 (Restart preserves delivered state):**
  - Actor: `sf-1`'s turn 1 result was delivered via `subagent_wait`; the daemon restarts.
  - Trigger: Orchestrator reconnects and calls `subagent_wait` with `["sf-1"]`.
  - Expected: `subagent_wait` does not replay turn 1's response and instead returns `results: []`, `inactive_session_ids: ["sf-1"]`, and `notice`.
- **SCN.09 (Removed `mode` parameter rejected by schema):**
  - Actor: Caller invokes `subagent_wait` with `"mode": "all"` or `"mode": "any"`.
  - Trigger: Tool call reaches MCP schema validation (`additionalProperties: false`).
  - Expected: Request is rejected by schema validation as an unexpected property.
- **SCN.10 (Concurrent `subagent_wait` and MCP `subagent_stop` on the same session):**
  - Actor: Orchestrator has a `subagent_wait` in flight on `["sf-1"]` (or `["sf-1", "sf-2"]` where `sf-2` is also running).
  - Trigger: Orchestrator concurrently calls `subagent_stop` on `sf-1`, stopping `sf-1` (`{"outcome":"stopped"}`).
  - Expected: `subagent_stop` marks `sf-1`'s stopped attempt delivered atomically; the in-flight `subagent_wait` wakes up and treats `sf-1` as inactive (returning `results: []`, `inactive_session_ids: ["sf-1"]` when alone, or continuing to wait for `sf-2` and reporting `sf-1` inactive alongside `sf-2`'s result or timeout).
- **SCN.11 (Operator Web UI stop remains undelivered until first `subagent_wait`):**
  - Actor: Operator stops running session `sf-1` (or pending follow-up on `sf-1`) via Web UI (`stopped_by: "user"`).
  - Trigger: Orchestrator calls `subagent_wait` with `["sf-1"]` twice.
  - Expected: The first `subagent_wait` returns `results: [{"session_id":"sf-1","outcome":"stopped","stopped_by":"user"}]`; the second `subagent_wait` returns `results: []`, `inactive_session_ids: ["sf-1"]`, and `notice`.
- **SCN.12 (`subagent_send` rejected while a settled result is unread):**
  - Actor: Session `sf-1` has an unread settled result (`completed`, resumable `failed`, or operator-stopped `stopped_by: "user"`).
  - Trigger: Orchestrator calls `subagent_send` on `sf-1` before calling `subagent_wait`.
  - Expected: `subagent_send` returns an MCP tool error instructing the caller to call `subagent_wait` first, without admitting a new attempt or altering the session handle; after `subagent_wait` delivers the unread result, `subagent_send` succeeds. Steering a still-running session (`status: "running"`) continues to succeed.

## Open Questions

No open questions.

## References

- [Technical solution](solution.md)
- [Conceptual UI mockup](mockup.html)
- [MCP tool contract](../../../mcp-contract.md)
- [Subfleet glossary](../../../terms.md)
- [Roadmap](../../../roadmap.md)
- [Workbench headers and wait handling](../workbench-headers-and-wait-handling/prd.md)
