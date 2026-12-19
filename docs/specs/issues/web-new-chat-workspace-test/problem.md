# ISS.33: The /new workspace test intermittently observes the home directory

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

The active workspace is the physical directory of the current task. The directory browser displays a listing returned for a requested path.

## Context

The managed composer suite exercises opening another chat in the same workspace without submitting the current draft.

## Observed Problem

- PRM.01: The /new workspace test intermittently observes the home directory.
  - PRB.01: In the managed composer test, invoke `/new` from a task rooted at `/actual`. The workspace field was found but read `/home` instead. Subsequent full runs passed without changing that test.

## Affected Audience

Maintainers running frontend checks and investigating workspace selection.

## Evidence

One frontend run failed at the Workspace path assertion in Composer.test.tsx. The fixture sets physical_cwd to `/actual`, while its generic directory handler returns `/home` for every directory request.

## Impact

MEDIUM. The suite gives inconsistent results. A real wrong-directory launch would be consequential, but no such launch has been demonstrated.

## Current State

The composer passes the task directory to the launch dialog. While browsing, the field can display the requested folder before a response and the returned directory afterward. The assertion waits for the field, not for the listing to settle.

Relevant sources:

- [`web/src/components/Composer.test.tsx`](../../../../web/src/components/Composer.test.tsx#L1078-L1085)
- [`web/src/test/workbench.ts`](../../../../web/src/test/workbench.ts#L25-L34)
- [`web/src/test/workbench.ts`](../../../../web/src/test/workbench.ts#L61-L69)
- [`web/src/components/Composer.tsx`](../../../../web/src/components/Composer.tsx#L65-L75)
- [`web/src/components/Launch.tsx`](../../../../web/src/components/Launch.tsx#L53-L68)

## Desired State

The test distinguishes the requested workspace from the final resolved directory and reliably checks the intended launch behavior.

## Problem Boundary

Investigation of an intermittent test failure. Do not treat it as a confirmed production defect or weaken the assertion.

## Assumptions

No additional assumptions.

## Open Questions

QST.01: Does the real directory endpoint return a different path for this valid request? Does controlling response timing reproduce both observed outcomes?
