# Technical Solution: Delegated Antigravity ACP Concurrent Steering

## Problem Statement

[Problem statement (`ISS.49`)](problem.md) · [Issue register](../issues.md) · [Managed chat steering solution (`ISS.51`)](../web-outgoing-messages/solution.md)

In delegated Antigravity ACP sessions (`subagent_send` while a turn is active), `agy acp` returns `stopReason: "end_turn"` on Turn 1's `session/prompt` RPC within milliseconds of receiving the concurrent Turn 2 prompt, without an intervening `usage_update` step boundary. Previously, only managed sessions promoted a queued steer on Turn 1's `end_turn`; delegated sessions immediately settled Turn 1, failed Turn 2 with `steering_delivery_unconfirmed`, and detached the subprocess, losing all in-progress work (`PRB.01`).

Scope boundary: this solution resolves delegated Antigravity ACP steering (`PRB.01`) within the existing `usecase/execution` `DriverEvent` contract and leaves managed Web Workbench chat steering (`PRB.02`) unchanged so it remains owned by the approved [ISS.51](../web-outgoing-messages/solution.md) solution without conflicts. It supersedes the earlier delegated `usage_update` step-boundary rule recorded in [ACP driver implementation decisions](../../features/acp-driver/decisions.md) (`DEC.11`, `DEC.13`).

## Proposed Solution

Track both concurrent `session/prompt` RPCs explicitly by JSON-RPC request ID in the delegated branch of `internal/infra/driver/acp/submission` instead of relying on `usage_update` as a step boundary. Transfer ownership or settle delegated steering strictly from correlated `session/prompt` responses while preserving cross-handoff tool call results, tool permission authorization, answer window isolation, non-resumable session-loss evidence, and two-RPC cancellation draining.

### Folder structure

Existing package layout is preserved; one new production file and one new unit-test file split delegated dual-RPC steering out of `submission.go` and `submission_test.go`:

```text
internal/infra/driver/acp/
├── protocol.go                       # Existing: mark cancel drain via sub.BeginCancel; forward updates PriorTurns
├── updates/
│   ├── title.go                      # Existing: add priorTurns counter to toolState
│   ├── updates.go                    # Existing: Event.PriorTurns/PriorTurn, Coalescer.ResetForSteer, AnswerCount, AccumulatedTextFrom
│   └── updates_test.go               # Existing: test ResetForSteer prior-turn tool correlation and answer window slicing
├── submission/
│   ├── submission.go                 # Existing: State fields, BeginCancel, InFlight (including supersededID), HandleResponse routing
│   ├── steering.go                   # New: delegated dual-RPC promotion, reverse-order tracking, poison and cancel-drain handling
│   ├── retry.go                      # Existing: reset dual-RPC fields in clearTurnState; skip retry while steer tracked
│   ├── submission_test.go            # Existing: core submission, managed steering, and basic delegated lifecycle tests
│   ├── steering_test.go              # New: unit tests for agy 1.6.4 timings, tool continuity, and post-handoff retry
│   └── steering_edge_test.go         # New: unit tests for reverse response order, poison handling, and cancel drain
└── antigravity/
    └── session_integration_test.go   # Existing: verify block-filter reset, poison preservation, and logOffset retention across steers
tests/
├── internal/fixtures/acp/
│   ├── antigravity_peer.go           # Existing: route new delegated steer scenarios to steerCh
│   └── antigravity_scenarios.go      # Existing: deterministic agy 1.6.4 steer, cross-handoff tool, and verified cancel-drain handlers
└── cases/drivers/acp/
    └── antigravity_delegated_steering.jsonc  # New: end-to-end MCP + SQLite verification of delegated steering scenarios
```

### Data Models

Added private per-turn tracking fields (no storage schema or domain model changes):

- On `updates.toolState`: `priorTurns int64` counts how many delegated steering promotions occurred after an unfinished tool call started so delayed `tool_call_update` results map back to the originating prompt via existing `DriverEvent.PriorTurns`.
- On `updates.Event`: `PriorTurns []int64` (parallel to `Outputs`, populated only when a delayed tool result carries `priorTurns > 0`) with accessor `PriorTurn(i int) int64`.
- On `submission.State`:
  - `pendingSteerCompleted bool`: records that a delegated steer RPC returned `end_turn` before Turn 1 responded.
  - `steerAnswerOffset int`: records the coalescer answer index predating the queued steer (or Turn 1's drain end) so delayed candidate delivery never replays Turn 1's pre-steer answer.
  - `steerNonResumable error`: preserves a classified session-loss failure from an early delegated steer RPC error until Turn 1 settles.
  - `canceling bool`: marks an active `Interrupt` (`session/cancel`) drain so Turn 1's response does not prematurely promote a queued steer.
  - `priorEnded bool`, `priorOutcome TurnOutcome`: hold Turn 1's classified outcome while draining an in-flight steer RPC during cancellation.

### Programming Interfaces

- `(*updates.Coalescer).ResetForSteer()`, `ResetFilter()`, `AnswerCount() int`, and `AccumulatedTextFrom(start int) string` in `internal/infra/driver/acp/updates`. `PrepareRetry()` retains unfinished inherited tool calls (`priorTurns > 0`) without advancing their offset while clearing current-turn tools.
- `(*submission.State).NoteOutputs(outputs []execution.Progress, priorTurns []int64)`: counts only current-turn (`priorTurns == 0`) outputs as progress for the active attempt's retry planner.
- `(*submission.State).BeginCancel()`: added in `internal/infra/driver/acp/submission`, called by `(*protocol).interrupt` in `internal/infra/driver/acp/protocol.go` before writing `session/cancel`.
- `(*submission.State).InFlight()`: includes `supersededID != 0` while a retired RPC has not yet been cleared on promotion or settlement.
- `internal/usecase/execution` `DriverEvent` contract, `internal/domain/delegation`, and `Managed == true` ACP submission paths remain unchanged.

### Contracts

No external MCP, HTTP/TypeSpec, or SQLite contracts change. Delegated callers continue calling `subagent_send` -> `subagent_wait` / `subagent_stop`.

### Behavior and Configuration

- **No promotion on `usage_update` in delegated mode:** `HandleStepBoundary` returns `nil` unconditionally when `!Managed`. `usage_update` continues flushing buffered chunks via `updates.Coalescer` without promoting, even while `activeID == 0` during cancel drain or after a denied delivery ACK. Steering during retry backoff (`activeID == 0`, `retryPending == true`) still promotes immediately via `promotePendingSteer`.
- **Pre-steer boundary on `submitSteer`:** After writing the concurrent steer RPC while Turn 1 is active, flush any already-buffered Turn 1 text under Turn 1 and snapshot `steerAnswerOffset = Coalescer.AnswerCount()`. This separates pre-send text from post-send candidate output even when no `usage_update` preceded the steer.
- **Normal order (Turn 1 responds first, not canceling):**
  - When Turn 1 returns `end_turn` or `cancelled` without an RPC error while a delegated steer is queued, flush Turn 1's buffered output and classify Turn 1's accumulated content/log for session-wide poison (`NonResumable: true`). If `NonResumable`, publish that failure immediately instead of promoting and erasing the evidence. Ordinary non-fatal Turn 1 notices still allow Turn 2 to take over cleanly.
  - Otherwise emit `SteeringDelivered` for Turn 2 (ownership transfer, not wire proof that the model interrupted an already-running step), transfer `activeID` and `activeAttemptID` to Turn 2 (keeping `AuthorizePermission` working for Turn 2 tool calls), keep the diagnostic log offset anchored at prompt dispatch rather than calling `BeforeTurn` after Turn 2 was already written, call `Coalescer.ResetForSteer()` (preserving unfinished Turn 1 tool calls with `priorTurns++` so their later `tool_call_update` results route to Prompt 1 via `DriverEvent.PriorTurns` without counting as Turn 2 retry progress), and continue observing until Turn 2 settles.
  - If `Emit(SteeringDelivered)` fails, clear `activeID` to deny new permissions while keeping `pendingSteerID` in flight for drain.
  - If Turn 1 returns an RPC error or refusal, fall through to `settleActive` without scheduling a retry so Turn 1's failure and Turn 2's unconfirmed status commit immediately.
- **Reverse order (Turn 2 responds before Turn 1):**
  - Turn 2 `RPCError`: classify via the profile classifier; if `NonResumable: true`, emit the classified diagnostics and retain `steerNonResumable` so Turn 1's settlement applies session loss (`NonResumable: true`, `Stopped: false`, non-nil failure), ensuring `domain/execution.State.Settle` marks the session non-resumable (`Status: Error`) even if Turn 1 later ends as `cancelled`. For ordinary asynchronous rejections (`DEC.01`), emit the RPC error diagnostic and keep Turn 1 running.
  - Turn 2 `refusal`: clear pending steer tracking, emit a diagnostic, and keep Turn 1 running.
  - Turn 2 `cancelled`: clear pending steer tracking without emitting an error diagnostic, and keep Turn 1 running.
  - Turn 2 `end_turn`: record `pendingSteerCompleted = true`, refuse any third concurrent steer, and keep observing Turn 1. When Turn 1 finishes with a failure (RPC error, refusal, or classified failure), flush and settle Turn 1's failure without emitting `SteeringDelivered`. When Turn 1 finishes cleanly (`end_turn` or `cancelled`), emit `SteeringDelivered`, flush still-buffered candidate output under Turn 2 (avoiding transcript duplication), and settle with `AccumulatedTextFrom(steerAnswerOffset)` so text predating the steer is never replayed as Turn 2's answer.
- **Cancel drain (`Stop` / `Interrupt`):**
  - `BeginCancel` suppresses promotion while draining both RPCs. If Turn 1 responds first, flush and classify Turn 1 (including checking Turn 1 content/log for `NonResumable` poison even when Turn 1 returned `cancelled`). If Turn 1 failed, emit its failure diagnostics immediately (so partial cancel drain timeout/EOF preserves the provider cause in durable history; under unchanged `usecase/execution`, an incomplete drain still settles via the existing Stop/loss path) and clear `priorOutcome.Diagnostics` so full drain does not duplicate them; otherwise call `Coalescer.ResetFilter()` so non-fatal Turn 1 notices do not spoil a Turn 2 completion. Save `priorOutcome`, update `steerAnswerOffset`, clear `activeID`, and keep waiting for Turn 2.
  - When Turn 2 responds with `end_turn` and Turn 1 had no failure, emit `SteeringDelivered`, flush buffered candidate text under Turn 2, and settle with `AccumulatedTextFrom(steerAnswerOffset)`.
  - When Turn 2 responds with `cancelled`, `refusal`, or `RPCError` (or when Turn 1 already failed), flush remaining output, emit any Turn 2 error diagnostic (applying `NonResumable: true`, `Stopped: false` if Turn 2's RPC error indicates session loss), and publish `priorOutcome` without emitting `SteeringDelivered`. Under `usecase/execution`, a stopped Turn 1 (`Stopped: true`, nil cause) cleanly cancels Turn 2 as `stopped`, whereas a completed Turn 1 (`end_turn`) paired with a canceled Turn 2 preserves Turn 1's answer and records Turn 2 as `steering_delivery_unconfirmed`.
- **Known ACP protocol limit (`QST.01`):** `agy acp` does not tag `session/update` text chunks by prompt request ID. Late Turn 1 text arriving after Turn 1's early `end_turn` stays in Turn 2's stream and final `subagent_wait` response rather than being dropped or guessed via `usage_update`, and in synthetic reverse order any untagged post-send text already flushed by an intervening `usage_update` before Turn 1 finishes remains recorded under Prompt 1 while still included in `AccumulatedTextFrom(steerAnswerOffset)` (which can cause `transcript.Projector` to display that block under both prompts).

## Performance and Resource Considerations

No material impact on memory, latency, or storage. A few scalar fields are added to `submission.State` and `updates.toolState`, and E2E tests use deterministic peer and SQLite barriers without fixed sleeps.

## Rollout and Data Migration

No database migrations, configuration changes, or special rollout steps are required. Managed ACP chat sessions remain unaffected until `ISS.51` is implemented.

## Security Considerations

No change to trust boundaries, credentials, or permission policies. Preserving `activeID`/`activeAttemptID` on Turn 2 keeps `AuthorizePermission` gated on the active turn's `TurnEffect` barrier, while clearing `activeID` during cancel drain or after a denied delivery barrier continues denying permissions.

## Overengineering and Overspecification Considerations

- **Complexity:** Handling dual-RPC coordination, prior-turn tool correlation, non-resumable preservation, and partial-drain diagnostics inside `internal/infra/driver/acp` reuses existing `DriverEvent.PriorTurns`, `TurnClassifier`, and `usecase/execution` settlement semantics without adding cross-layer contracts, DB migrations, or buffering layers.
- **Overall assessment:** Changes remain localized to the ACP driver and align with the dual-RPC tracking model specified in `ISS.51`.
- **Implementation discretion:** Private helper factoring in `submission/steering.go`, `updates/updates.go`, and E2E peer scenario helpers stays internal to those packages.

## Open Questions

- `QST.01` (distinguishing mid-step steering from post-Turn-1 follow-up in managed Web Workbench `Steer`): remains tracked for managed chats in [ISS.51](../web-outgoing-messages/solution.md); delegated `subagent_send` does not separate `Steer` from `Queue`, so completing both `session/prompt` RPCs satisfies its contract.

## References

- [ISS.49 problem statement](problem.md) - Incident analysis and controlled `agy acp` 1.6.4 timing reproduction.
- [ISS.51 technical solution](../web-outgoing-messages/solution.md) - Approved managed Web Workbench messaging and managed ACP tracking design.
- [ACP driver implementation decisions](../../features/acp-driver/decisions.md) - Prior `DEC.01`, `DEC.11`, and `DEC.13` steering decisions.
