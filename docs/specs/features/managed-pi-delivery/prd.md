# Automatic subagent results for managed Pi chats

## Definitions

See [managed Pi background work terms](terms.md).

## Context and Problem

See the [problem statement](problem.md).

## Goal

The orchestrator can use delegated answers without another user message, an explicit model wait or an extra model turn just to check progress.

## Affected Scenarios

Independent work alongside delegation, multiple subagents finishing at different times, follow-up tasks, failures and interruptions.

## Scope and Non-Scope

Scope depends on the caller, not the subagent's backend. Automatic delegation remains out of scope for external Pi sessions, other orchestrators and subagents acting as callers. Include coordination with Pi harness background Bash in managed Pi chats. Preserve existing Bash launch, result, cancellation and final settlement guarantees. Only the existing chat progress row changes in Workbench. No unsolicited requests after completion.

## Requirements

### Functional Requirements

- [X] FRQ.01: Only the managed Pi orchestrator receives results automatically instead of being offered `subagent_wait`. Other callers retain their existing behavior.
- [X] FRQ.02: The orchestrator can continue independent work. When that work ends, the model can finish its turn. If delegated work remains, the request stays open and automatically continues with results without user input.
- [X] FRQ.03: Make each available result identifiable by subagent session and available at the next opportunity to persist it in order as model input, without waiting for slower siblings. Include failures and user stops. Do not retry stopped work automatically.
- [X] FRQ.04: Cover both initial tasks and accepted follow-ups. Steering a running task does not itself require an additional answer. An unread answer remains available for automatic delivery if a follow-up is rejected.
- [X] FRQ.05: Preserve existing stop behavior. If the orchestrator stops a subagent, a stopped or failed outcome already consumed by that operation needs no further delivery. An answer completed before the stop remains due if unread. Stopping only a subagent from Workbench lets the orchestrator continue with the outcome.
- [X] FRQ.06: Stopping the orchestrator ends automatic waiting and prevents further automatic turns for that request. Respect the selected stop scope. Late results do not reopen the request.

- [X] FRQ.07: In a managed Pi chat, when the model ends its turn with background work pending, the first available result from any participating source can resume it without waiting for remaining commands or subagents. Supply all results Pi has received at the next safe history insertion point. A result arriving after preparation of the next model input begins can reach the following turn. Native Pi recovery takes precedence: retain ready results through recovery and deliver them at the next such opportunity if the request continues. Keep the request open for remaining work until completion or interruption.
- [X] FRQ.08: Automatic delegation in managed Pi chats works without installing Pi harness or enabling background Bash. No manual wait is required in that configuration.

- [X] FRQ.09: In the existing Workbench chat progress row, distinguish active work from actual waiting for background results. Show pending direct subagents and background commands separately, omitting zero counts. Observing an unfinished task during independent work does not mean waiting. On continuation show working with remaining counts; clear progress on completion, failure or stop. See the [progress mockup](progress.html).

- [X] FRQ.10: When Pi accepts a Steer message while the managed orchestrator is waiting, resume work with that message immediately, without waiting for any background result. Steering alone does not cancel pending commands or delegated work. Return to working progress with the remaining counts. Ordinary queued messages retain their existing scheduling.

- [X] FRQ.11: When Pi ends the managed request with a terminal model failure and will not retry, cancel its outstanding background Bash commands. Do not cancel them solely because Pi is recovering. This does not change subagent stop scope.

### Non-Functional Requirements

- [X] NRQ.01: During normal operation deliver each result once, including when several finish together. A waiting timeout alone neither ends the request nor triggers a model turn.
- [X] NRQ.02: If delivery fails and cannot continue, surface the failure rather than report successful completion or wait indefinitely. Retain the existing at-most-once guarantee across interruptions; automatic replay after a crash or connection loss is not required.

## Justification of Requirements

FRQ.01 and FRQ.02 remove model-managed waiting without changing other clients. FRQ.03 and FRQ.04 ensure useful answers arrive as work progresses, including on reused sessions. FRQ.05 and FRQ.06 distinguish stopping one task from interrupting the whole request. NRQ.01 prevents duplicate work and idle model calls. NRQ.02 avoids silent success without requiring stronger crash recovery than the current delivery contract. FRQ.07 prevents independent waits from delaying each other. A single coordination mechanism must support both sources without making Pi harness depend on Subfleet. Waiting for all commands before final settlement does not imply waiting for all before resuming the model. FRQ.08 keeps Subfleet independently usable without requiring a second implementation of coordination.

FRQ.09 prevents a background observation from falsely implying that the orchestrator has stopped working and makes command-only waits visible. FRQ.10 lets the user redirect work even if no background task finishes. Pi alone decides when to compact context or retry generation; background coordination must not replace its recovery logic. FRQ.11 prevents commands from continuing after the request has failed and can no longer use their results.

## Critical Scenarios

See [critical scenarios](scenarios.md), including mixed-source ordering and chat progress.

## Open Questions

None. NRQ.02 accepts that an answer recorded as delivered just before a disconnect can remain in Subfleet history without reaching the model.

## Technical Supplement

No implementation choices specified.

## References

- Subfleet [glossary](../../../terms.md) and [MCP contract](../../../mcp-contract.md), sections on start, send, status, wait and stop.
- Subfleet [single-delivery requirements](../subagent-wait-any-and-single-delivery/prd.md).
- Pi harness `docs/specs/features/rpc-background-bash/prd.md`.
