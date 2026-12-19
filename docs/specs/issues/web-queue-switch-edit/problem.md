# ISS.24: A pending edit prevents opening another message

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

A draft is a local working copy. A saved queue item is the version eligible for delivery.

## Context

A queue can contain several notes that need revision before delivery.

## Observed Problem

- PRM.01: A pending edit prevents opening another message.
  - PRB.01: Open Edit on A, change text or attachments, then click Edit on B. The second control is disabled, so the operator must first find Cancel on A.

## Affected Audience

Operators revising multiple queued messages.

## Evidence

The reported interaction matches the per-row disabled condition in Queue. A single local edit is stored per task.

## Impact

MEDIUM. Changing the editing target requires extra scrolling and actions. With automatic resumption, separate cancel and edit actions could also dispatch B before it opens.

## Current State

The first active edit disables other Edit buttons. Other pending messages may still be removed.

Relevant sources:

- [`web/src/components/Queue.tsx`](../../../../web/src/components/Queue.tsx#L118-L159)
- [`web/src/state/useWorkbench.ts`](../../../../web/src/state/useWorkbench.ts)

## Desired State

One deliberate click moves editing to B and discards unsaved changes to A without a dispatch gap.

## Problem Boundary

Switching within one queue, not simultaneous collaborative editing. Pause ownership is covered in [ISS.23](../web-queue-edit-pause/problem.md).

## Assumptions

The interaction requested is discard on switch, not autosave or preservation of multiple drafts.

## Open Questions

None.
