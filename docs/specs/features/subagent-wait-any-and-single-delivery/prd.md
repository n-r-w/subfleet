# Idea: Any-Only Subagent Wait and Single-Delivery Result Semantics

## Definitions

See the [Subfleet glossary](../../../terms.md) for `orchestrator`, `subagent`, `session`, `turn`, and `settlement`.

- **Active session (for wait)**: A delegated session that is either currently running a turn or has a settled turn whose result has not yet been delivered to its caller.
- **Inactive session (for wait)**: A delegated session with no running turn and no undelivered settled result (for example, its latest turn result was already returned by an earlier `subagent_wait`, or its turn was stopped via `subagent_stop` with no unread response).

## Context and Problem

`subagent_wait` currently accepts an optional `mode` parameter (`"all"` or `"any"`) that defaults to `"all"`, and it treats observation as stateless: every settled session immediately returns its full latest turn result on every subsequent `subagent_wait` call.

This design creates two practical problems for orchestrators:

1. **Avoidable idle time and delayed failure reaction (`mode: "all"`):** When multiple subagents run in parallel, one subagent frequently finishes or fails much earlier than the slowest sibling. Waiting for all requested sessions forces the orchestrator to stay idle until the longest task finishes instead of processing completed output, starting dependent work, or reacting to an early failure. Blocking for the slowest session also increases the likelihood of hitting finite host per-call MCP timeouts before returning already-finished results, and increases prompt-cache expiration risk when total batch wall time exceeds cache TTL even though individual subagents finish at shorter intervals.
2. **Repeated re-delivery of already-consumed results:** Because `subagent_wait` does not track whether a turn result was already delivered, passing a previously completed session ID again (either alone or alongside still-running sessions) immediately returns the same full turn response again instead of waiting for remaining active sessions or informing the caller that the session is no longer active.

## Goal

1. Simplify `subagent_wait` so it always returns as soon as at least one requested active session settles, removing the `mode` parameter.
2. Enforce single-delivery semantics per settled turn so a delivered result is never returned a second time, and repeated waits for inactive sessions produce a clear, concise, non-error inactive notice while still waiting for any active sessions in the same call.

## Affected Scenarios

- An orchestrator runs multiple subagents in parallel and processes each result as soon as it becomes available.
- A fast subagent completes or fails before the orchestrator calls `subagent_wait` for the first time, or finishes much earlier than slower siblings.
- An orchestrator calls `subagent_wait` with a session ID whose latest turn result was already returned earlier (alone or mixed with still-running sessions).
- An orchestrator sends a follow-up task via `subagent_send` to a previously inactive session and waits for the new turn's result.
- An orchestrator stops a subagent via `subagent_stop` and later passes that session ID to `subagent_wait`.
- A daemon restarts between a delivered `subagent_wait` and a subsequent `subagent_wait` referencing the same session.
- An operator inspects `subagent_wait` calls in Web Workbench or `watch`.

## Scope and Non-Scope

### In Scope

- Removing the `mode` input argument from `subagent_wait` across the MCP schema, tool handler, internal wait request/storage structures, operator monitoring views (Web UI and `watch`), and `docs/mcp-contract.md`.
- Persisting per-turn delivery state so each settled turn result is delivered at most once through `subagent_wait`.
- Returning a concise, normal (non-error) inactive-session notice when `subagent_wait` receives inactive session IDs, including mixed active/inactive batches, all-inactive batches, and timeout responses.
- Defining and enforcing the interaction between `subagent_stop` and turn delivery state.
- Updating unit, integration, and end-to-end tests covering the updated MCP contract and durable delivery behavior.

### Out of Scope

- Adding a separate MCP tool to re-read previously delivered turn responses (context management after receiving a result belongs to the calling agent).
- Changing `subagent_status` to include response text.
- Maintaining backwards compatibility for callers passing the removed `mode` argument.
- Retroactively altering historical `subagent_wait` activity records from before the change.

## Requirements

### Functional Requirements

- [ ] **FRQ.01 (Remove `mode`; always return on first settled active session):**
  - Remove `mode` from the `subagent_wait` MCP input schema and handler.
  - `subagent_wait` always returns as soon as at least one requested active session settles, including all requested active sessions that have settled by that moment.
  - Remove wait-mode metadata fields from operator-facing monitoring displays (Web Workbench and `watch`) where they reflected the removed `mode` parameter.
- [ ] **FRQ.02 (Single-delivery result semantics per turn):**
  - A settled turn's result (`outcome`, optional `stopped_by`, and `response` when `completed`) is returned by `subagent_wait` at most once for that turn.
  - A turn that settles before the first `subagent_wait` remains undelivered (active for wait) until its result is returned once.
  - Starting a subsequent turn on the session via `subagent_send` makes the session active again for the new turn without affecting earlier turns.
  - A `subagent_wait` call that is canceled before returning results or times out without returning a session's result does not mark that session's turn as delivered.
- [ ] **FRQ.03 (Non-error inactive-session response in `subagent_wait`):**
  - Passing one or more inactive `session_ids` to `subagent_wait` is normal operation and MUST NOT return an MCP tool error.
  - **Mixed batch** (at least one active session and one or more inactive sessions): `subagent_wait` waits until at least one active session settles (or returns immediately if an active session already has an undelivered settled result) and returns the settled active result(s) together with a concise, clear notice identifying the inactive session IDs and stating that no response will arrive for them because those agents are currently not active.
  - **All-inactive batch** (every requested session ID is inactive): `subagent_wait` returns immediately without blocking and without setting `timed_out`, with an empty `results` array and the concise inactive notice for those session IDs.
  - **Timeout on a mixed batch**: when the deadline expires before any active session settles, `subagent_wait` returns `timed_out: true`, an empty `results` array, and the concise inactive notice for the inactive session IDs.
- [ ] **FRQ.04 (Interaction with `subagent_stop`):**
  - When `subagent_stop` stops an active turn (`outcome: "stopped"`) or observes a terminal `failed` turn with no unread response text, that turn has no unread result left and the session is inactive for subsequent `subagent_wait` calls.
  - When `subagent_stop` observes a turn that had already `completed` before stopping (because `subagent_stop` does not include `response`), that turn's response remains undelivered so one subsequent `subagent_wait` still returns the `completed` result and `response`, after which the session becomes inactive.
- [ ] **FRQ.05 (Contract and tool description updates):**
  - Update [docs/mcp-contract.md](../../../mcp-contract.md) and the `subagent_wait` tool description/schema to reflect the removal of `mode`, single-delivery semantics, and the inactive-session output contract.

### Non-Functional Requirements

- [ ] **NRQ.01 (Durable delivery state across restarts):**
  - Turn delivery state is persisted so that restarting the daemon does not cause a previously delivered turn result to be returned again.
- [ ] **NRQ.02 (Verification and clean contract removal):**
  - All new and changed behaviors (any-only waiting, single delivery, mixed/all-inactive/timeout responses, `subagent_send` reactivation, `subagent_stop` interaction, restart persistence) are verified through unit, integration, and end-to-end tests in `tests/`.
  - No compatibility shim or silent acceptance for the removed `mode` parameter is kept.

## Justification of Requirements

- `FRQ.01` eliminates idle blocking on slow siblings, speeds up error detection, keeps prompt caches warmer across staggered completions, and removes an unnecessary MCP parameter and UI field.
- `FRQ.02` and `NRQ.01` ensure each delegated task result behaves like a delivered message rather than a replayed snapshot, preventing repeated re-delivery even across daemon restarts.
- `FRQ.03` prevents repeated waits on inactive sessions from returning duplicate payloads or failing as tool errors, while still letting mixed calls complete cleanly for active sessions.
- `FRQ.04` preserves access to an unread `completed` answer when `subagent_stop` races with completion, while avoiding redundant waits on already-stopped turns.
- `FRQ.05` and `NRQ.02` keep the public contract, agent guidance, and end-to-end test suite aligned with no legacy leftovers.

## Critical Scenarios

- **SCN.01 (Parallel subagents return incrementally without `mode`):**
  - Actor: Orchestrator with two running sessions `sf-1` (fast) and `sf-2` (slow).
  - Trigger: Orchestrator calls `subagent_wait` with `session_ids: ["sf-1", "sf-2"]` (no `mode` parameter).
  - Expected: As soon as `sf-1` finishes, `subagent_wait` returns `results: [{"session_id":"sf-1","outcome":"completed","response":"..."}]` while `sf-2` continues running. When `sf-2` later finishes and the orchestrator calls `subagent_wait` with `["sf-2"]`, `sf-2`'s result is returned.
- **SCN.02 (Session finishes before first `subagent_wait`):**
  - Actor: Orchestrator starts `sf-1` and `sf-2`; `sf-1` completes before `subagent_wait` is invoked.
  - Trigger: Orchestrator calls `subagent_wait` with `session_ids: ["sf-1", "sf-2"]`.
  - Expected: `subagent_wait` returns immediately with `sf-1`'s `completed` result and `response`, marking `sf-1`'s turn as delivered.
- **SCN.03 (Mixed batch with one active session and one inactive session):**
  - Actor: Orchestrator has already received `sf-1`'s result from an earlier `subagent_wait`; `sf-2` is still running.
  - Trigger: Orchestrator calls `subagent_wait` with `session_ids: ["sf-1", "sf-2"]`.
  - Expected: `subagent_wait` does not return a tool error and does not return immediately with `sf-1`'s old response. It waits until `sf-2` finishes, then returns `sf-2`'s result in `results` plus the concise inactive notice stating that `sf-1` is currently not active and no response will arrive for it.
- **SCN.04 (All-inactive batch):**
  - Actor: Orchestrator has already received `sf-1`'s result and has not sent a follow-up turn.
  - Trigger: Orchestrator calls `subagent_wait` with `session_ids: ["sf-1"]`.
  - Expected: `subagent_wait` returns immediately without a tool error and without `timed_out`, with `results: []` and the concise inactive notice for `sf-1`.
- **SCN.05 (Timeout on a mixed batch):**
  - Actor: `sf-1` is inactive (result already delivered); `sf-2` is still running past `timeout_seconds`.
  - Trigger: Orchestrator calls `subagent_wait` with `session_ids: ["sf-1", "sf-2"]` and a short timeout.
  - Expected: On timeout, `subagent_wait` returns `timed_out: true`, `results: []`, and the concise inactive notice for `sf-1`; `sf-2` remains active and undelivered.
- **SCN.06 (Follow-up turn reactivates an inactive session):**
  - Actor: `sf-1` is inactive after turn 1 was delivered via `subagent_wait`.
  - Trigger: Orchestrator calls `subagent_send` on `sf-1` for turn 2, then calls `subagent_wait` with `["sf-1"]`.
  - Expected: `subagent_wait` waits for turn 2 and returns turn 2's result once; a subsequent `subagent_wait` for `["sf-1"]` reports `sf-1` inactive again.
- **SCN.07 (`subagent_stop` interaction with unread completed response vs stopped turn):**
  - Actor: Orchestrator calls `subagent_stop` on `sf-1` (stops running turn -> `{"outcome":"stopped"}`) and on `sf-2` (races with completion -> `{"outcome":"completed"}`).
  - Trigger: Orchestrator subsequently calls `subagent_wait` with `["sf-1"]` and with `["sf-2"]`.
  - Expected: Waiting on `sf-1` immediately reports `sf-1` inactive without a tool error. Waiting on `sf-2` returns `sf-2`'s `completed` result with `response` once, and a second wait on `sf-2` reports `sf-2` inactive.
- **SCN.08 (Restart preserves delivered state):**
  - Actor: `sf-1`'s turn 1 result was delivered via `subagent_wait`; the daemon restarts.
  - Trigger: Orchestrator reconnects and calls `subagent_wait` with `["sf-1"]`.
  - Expected: `subagent_wait` does not replay turn 1's response and instead returns the normal inactive notice for `sf-1`.
- **SCN.09 (Removed `mode` parameter rejected by schema):**
  - Actor: Caller invokes `subagent_wait` with `"mode": "all"` or `"mode": "any"`.
  - Trigger: Tool call reaches MCP schema validation (`additionalProperties: false`).
  - Expected: Request is rejected by schema validation as an unexpected property.

## Open Questions

### QST.01: Exact JSON wire format for the inactive-session notice in `subagent_wait` output
- Purpose: Choose the minimal, unambiguous JSON representation (for example, `inactive_session_ids` plus a concise notice field, or a structured `inactive` field) that communicates inactive IDs clearly without breaking the clean `results` array of settled turns. Missing this decision blocks finalizing the MCP schema and E2E assertions during solution design.
- Impact: MEDIUM
- Expected answer: Agreed JSON payload shape for mixed, all-inactive, and timed-out responses in `docs/mcp-contract.md`.
- Investigation status: Behavioral semantics are settled; wire representation is deferred to the technical solution phase.

### QST.02: Whether `subagent_stop` observing an already-`failed` turn consumes delivery
- Purpose: Confirm whether `subagent_stop` returning `{"outcome":"failed"}` immediately makes the session inactive (since `subagent_wait` returns no `response` for `failed` either), or whether only `outcome: "stopped"` is consumed by `subagent_stop`.
- Impact: LOW
- Expected answer: Confirmation of `FRQ.04` during technical solution review.
- Investigation status: Current draft proposes consuming both `stopped` and `failed` in `subagent_stop` because neither has an unread `response`.

## Technical Supplement

- **Scheduling note:** Implement after the in-progress `workbench-headers-and-wait-handling` feature lands, as both changes touch `subagent_wait` handling (`internal/controller/mcp/turns.go`, `internal/usecase/mcp/delegation.go`, and `docs/mcp-contract.md`).
- **Expected touchpoints:** `internal/controller/mcp/turns.go`, `internal/usecase/mcp/delegation.go`, `internal/usecase/status/read.go`, SQLite schema/repository for turn delivery tracking and `managed_calls.wait_any` cleanup, `internal/usecase/transcript`, `internal/usecase/webmonitor`, `internal/controller/watch`, `web/src/components/SubagentCallBody.tsx`, `docs/mcp-contract.md`, and `tests/`.

## References

- [MCP tool contract](../../../mcp-contract.md)
- [Subfleet glossary](../../../terms.md)
- [Roadmap](../../../roadmap.md)
- [Workbench headers and wait handling](../workbench-headers-and-wait-handling/prd.md)
