# ISS.29: Thinking previews expose Markdown delimiters and flatten line boundaries

[Issue register](../issues.md) · [Solution and checks](solution.md)

## Key definitions and abbreviations

A preview is a compact summary of visible thinking text. The expanded entry contains the full available body.

## Context

Assistants may use emphasis and line breaks in the text they expose for display.

## Observed Problem

- PRM.01: Thinking previews expose Markdown delimiters and flatten line boundaries.
  - PRB.01: A short line such as `**Inspecting schema wiring**` shows literal asterisks. A multiline preview can turn two separate steps into what looks like one sentence.

## Affected Audience

Operators reading reasoning summaries in task history and session transcripts.

## Evidence

A collapsed group shows literal emphasis markers, while expanding the group turns the same words into bold text in the individual preview and body.

## Impact

LOW. Formatting noise obscures the short descriptions operators use to follow the work.

## Current State

A group preview displays the supplied text, but individual rows interpret it as inline Markdown. The same thought changes appearance on expansion.

## Desired State

A thought reads as plain text in every view. Compact previews separate lines with spaces; expanded thoughts preserve line breaks.

## Problem Boundary

Only content already available for display. Empty thinking blocks and missing backend content are not part of this issue.

## Assumptions

None.

## Open Questions

None.
