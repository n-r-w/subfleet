# ISS.30: Collapsed tool rows show only a name despite available content

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

A subject describes a call, for example a file path or shell command. Arguments and results are separate sources of preview content.

## Context

A sequence of calls to the same tool is common when inspecting or editing files.

## Observed Problem

- PRM.01: Collapsed tool rows show only a name despite available content.
  - PRB.01: A codemode operation starts several reads and edits. The operator sees a stack of identical names with empty space after each one and must expand each row to locate a particular operation.

## Affected Audience

Operators following repeated calls to the same tool.

## Evidence

The reported screenshot shows consecutive name-only rows. Stored nested reads included results without recorded arguments. Other codemode calls carried a code argument but no subject.

## Impact

MEDIUM. Finding a relevant edit or result takes repeated clicks even though the row has room for useful text.

## Current State

History joins tool name and subject before falling back to text. A nonempty name prevents the fallback. The separate transcript preview uses name, state and detail.

Relevant sources:

- [`web/src/components/History.tsx`](../../../../web/src/components/History.tsx#L111-L134)
- [`web/src/state/taskHistory.ts`](../../../../web/src/state/taskHistory.ts#L36-L55)
- [`web/src/utils/format.ts`](../../../../web/src/utils/format.ts#L244-L254)
- [`internal/infra/driver/common/tool.go`](../../../../internal/infra/driver/common/tool.go)

## Desired State

Show the beginning of the most informative available content beside the name, without changing the full expanded entry.

## Problem Boundary

Collapsed tool calls and results in both activity views. Missing provider data should not be invented.

## Assumptions

Some calls genuinely have no displayable content before the first result.

## Open Questions

None.
