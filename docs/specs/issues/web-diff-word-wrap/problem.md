# ISS.35: Long diff lines extend beyond the right edge

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

A **logical line** is one source line in the patch. **Soft wrapping** continues it on additional visual rows without inserting newlines into the source.

## Context

The Workbench Changes view shows a unified diff alongside other panels. Long source lines, URLs and prose can exceed the remaining review width.

## Observed Problem

- PRM.01: Changed lines do not wrap and their right-hand ends are out of view.
  - PRB.01: Open a file with a long changed line and inspect an edit near its end. At the right edge the visible text stops instead of continuing below. The operator cannot review the complete change at the current horizontal position.

## Affected Audience

Operators reviewing staged, unstaged or untracked file changes, particularly with a narrow review pane.

## Evidence

The operator reported right-edge clipping. [Patch rendering](../../../../web/src/components/Changes.tsx#L299-L345) selects unified output without an overflow option. The installed `@pierre/diffs` supports `scroll` and `wrap` and defaults to `scroll`. This explains the lack of wrapping, not necessarily every instance of clipping.

## Impact

MEDIUM. An important change at the end of a line can be overlooked. Comparing additions and deletions requires repeated horizontal navigation.

## Current State

Patches with hunks use PatchDiff. Other patch text uses a separate preformatted fallback. The [diff panel](../../../../web/src/styles.css#L829-L845) and [body](../../../../web/src/workbench.css#L193-L213) also constrain available space.

## Desired State

Long lines remain readable within the visible width. Continuations belong visually to their original line, with correct numbering, highlighting and copy behavior.

## Problem Boundary

Workbench diff presentation, not modification of patch data, source formatting, the file editor or chat code blocks.

## Assumptions

No evidence yet that the server truncates patch data. The report concerns the visible right edge.

## Open Questions

QST.01: Is the missing suffix reachable via horizontal scrolling today, or does an ancestor also clip the renderer? Does the plain-text fallback exhibit the same symptom?
