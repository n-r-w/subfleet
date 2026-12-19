# ISS.25: Save and Cancel scroll out of reach during queue editing

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

The queue editor changes an existing message. The main composer below it creates a different message.

## Context

The queue and the ordinary message composer share a limited amount of vertical space.

## Observed Problem

- PRM.01: Save and Cancel scroll out of reach during queue editing.
  - PRB.01: Open a queued message containing a screenshot and several lines. Its editor and image previews occupy the visible queue. Save and Cancel appear below the visible area.

## Affected Audience

Operators editing long messages, especially those with screenshots.

## Evidence

The editor renders its controls after previews and errors. The surrounding queue scrolls within 18% of viewport height.

## Impact

MEDIUM. Operators scroll away from the text to finish editing and can mistake the composer button for an edit action.

## Current State

The editor has a separate bottom action row, including a file picker when images are supported.

Relevant sources:

- [`web/src/components/Queue.tsx`](../../../../web/src/components/Queue.tsx#L49-L90)
- [`web/src/styles.css`](../../../../web/src/styles.css#L488-L516)
- [`web/src/components/DraftEditor.tsx`](../../../../web/src/components/DraftEditor.tsx)

## Desired State

An operator can see the editing target and finish or discard an edit without scrolling past its content.

## Problem Boundary

Actions for the active row. Queue header and list scrolling are covered in [ISS.26](../web-queue-list-layout/problem.md).

## Assumptions

Exact clipping depends on viewport height, text wrapping and image count.

## Open Questions

None.
