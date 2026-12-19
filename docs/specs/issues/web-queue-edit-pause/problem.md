# ISS.23: Finishing an edit leaves the queue paused

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

An edit pause protects unsaved work. A recovery hold keeps pending work from running after a stop, interruption or failure.

## Context

Pending work must stay editable even if the current turn finishes while the editor is open.

## Observed Problem

- PRM.01: Finishing an edit leaves the queue paused.
  - PRB.01: The operator edits a pending message and saves or cancels. The running reply completes, yet the next message waits until the operator finds Resume queue.

## Affected Audience

Operators editing pending work or recovering after an interruption.

## Evidence

The reported screen shows Paused and Resume queue. [FRQ.07.2](../../features/web-workbench/prd.md#L47) specifies idle-only resumption, whereas the running-turn branch also accepts Resume and clears the hold.

## Impact

HIGH. A correction can remain unsent indefinitely. Conversely, blindly resuming after Stop could immediately restart unwanted work.

## Current State

Edit begins with a server pause when necessary. Saving changes or discarding a draft does not release that pause. A direct send does not release a held queue either.

Relevant sources:

- [`web/src/components/Queue.tsx`](../../../../web/src/components/Queue.tsx)
- [`internal/domain/chat/controls.go`](../../../../internal/domain/chat/controls.go#L187-L190)
- [`internal/usecase/execution/chat_commands.go`](../../../../internal/usecase/execution/chat_commands.go#L261-L282)
- [`internal/app/workbench_queue_integration_test.go`](../../../../internal/app/workbench_queue_integration_test.go)

## Desired State

Editing alone never requires a second manual action to continue. An intentional stop cannot accidentally restart work.

## Problem Boundary

Queue dispatch only, not reconnecting a chat or interrupting a subagent. See [ISS.24](../web-queue-switch-edit/problem.md) for switching items.

## Assumptions

The desired policy for recovery holds has not been selected.

## Open Questions

None.
