# ISS.29: Thinking previews expose Markdown delimiters and flatten line boundaries

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

A preview is a compact summary of visible thinking text. The expanded entry contains the full available body.

## Context

Assistants may use emphasis and line breaks in the text they expose for display.

## Observed Problem

- PRM.01: Thinking previews expose Markdown delimiters and flatten line boundaries.
  - PRB.01: A short line such as `**Inspecting schema wiring**` shows literal asterisks. A multiline preview can turn two separate steps into what looks like one sentence.

## Affected Audience

Operators reading formatted thinking summaries.

## Evidence

The screenshot shows literal emphasis markers. Short thoughts use file-link text rendering while expandable summaries display plain text.

## Impact

LOW. Formatting noise obscures the short descriptions operators use to follow the work.

## Current State

The display path differs from formatted answers. A collapsed summary does not communicate every source line boundary.

Relevant sources:

- [`web/src/components/History.tsx`](../../../../web/src/components/History.tsx#L103-L132)
- [`web/src/utils/format.ts`](../../../../web/src/utils/format.ts#L279-L305)
- [`web/src/components/TranscriptView.tsx`](../../../../web/src/components/TranscriptView.tsx#L184-L236)

## Desired State

Basic emphasis is readable and separate lines remain distinguishable without losing the compact row layout.

## Problem Boundary

Only content already available for display. Empty thinking blocks and missing backend content are not part of this issue.

## Assumptions

The desired extent of block formatting inside expanded thoughts remains open.

## Open Questions

None.
