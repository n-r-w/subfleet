# Managed Pi background progress: Operator API changes for Web Workbench

## Scope and Companion Contracts

- Consumer: Web Workbench.
- Companion contract: [Operator API TypeSpec](../../../../api/operator/main.tsp). See `WebTask`, `WebTaskBackground`, `GetTasks`, `GetTask`, and the Web stream contract.
- Out of scope: subagent session summaries, other clients' waiting behavior and background command output in history.

## Business Context

A managed Pi orchestrator can work independently while other tasks are running. Pending tasks alone do not mean the orchestrator is waiting.

## Summary of Changes

Task snapshots distinguish actual waiting from active work and report pending direct subagents and background commands.

## Contract and Behavioral Changes

### Task snapshots

- **Contract:** `GET /api/v1/web/tasks` (GetTasks) and `GET /api/v1/web/tasks/{id}` (GetTask). In `WebTask`, required boolean `waiting` represents actual waiting for managed Pi. Optional object `background` has two required nonnegative `int32` values: `subagents` and `commands`. Example fragment: `{"waiting":false,"background":{"subagents":2,"commands":1}}`.
- **Access and invocation requirements:** Existing Operator API access and request parameters are unchanged.
- **Business logic and observable behavior:** Counts include pending direct work, not completed results awaiting delivery or descendants. Present zero counts mean no pending work. Absence means the summary is unavailable or inapplicable. Active work can have nonzero counts. Waiting ends when work resumes, including on Steer. No live progress survives terminal settlement.

### Stream notifications

- **Contract:** `GET /api/v1/web/stream` retains existing task invalidations, including cursor-free `task_changed`. No new history entry or event type is required for a progress change.
- **Access and invocation requirements:** Existing stream scope and resume parameters are unchanged.
- **Business logic and observable behavior:** Snapshots may contain updated progress at the same history cursor. Automatic reads are not model actions. A real request failure remains visible.

## Errors and Edge Cases

No new HTTP errors. Stop is asynchronous: work already entering generation when cancellation arrives can be interrupted. Pending work does not restart a cancelled request.

## Compatibility

The optional object is additive. Manual callers retain existing waiting semantics. There is no change to session-summary fields.

## Open Questions

None.
