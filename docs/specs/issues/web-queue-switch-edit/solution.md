# ISS.24: A pending edit prevents opening another message

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Wired immediate local edit switching from edited message A to message B using B's latest displayed revision (discarding unsaved A without sending an extra save, resume, or pause), while keeping owner-aware requests and surfacing conflict/recovery feedback if B changed or disappeared (`web/src/components/Queue.tsx`, `web/src/state/useWorkbench.ts`).

## Constraints and alternatives

Recheck the target before discarding the current draft. If B was removed or changed in another tab, keep A visible and explain the conflict. Distinguish switching drafts from switching during an unacknowledged save.

## Verification

Covered by `web/src/components/Composer.test.tsx`.
