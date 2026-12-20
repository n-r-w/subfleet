# ISS.23: Finishing an edit leaves the queue paused

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Separated edit-owned pause (with an `edit_owner` token and `editing` state) from Stop, failure, and overflow recovery holds in `chat.State`. Only the edit owner's `Save` or `Cancel` (`POST /queue/cancel-edit`) releases an edit-hold; Stop or failure invalidates edit-release authority even when already paused. Edit completion commits update and optional idle claim in one transaction and wakes the actor independently of the edit receipt. Explicit `Resume` is idle-only and disabled while overflow-blocked. Eligible pending work is also claimed and woken after a successful standalone native command completion.

## Constraints

Reconciled `FRQ.07.2` in [web-workbench/prd.md](../../features/web-workbench/prd.md). Abandoned or conflicting edits remain held for explicit idle-only `Resume`.

## Verification

Covered by domain, execution, app integration, web (`Queue.tsx` / `useWorkbench.ts`), and E2E tests covering Stop-during-edit races and multi-tab edit conflicts.
