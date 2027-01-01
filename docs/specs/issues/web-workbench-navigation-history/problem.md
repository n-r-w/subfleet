# Problem Statement

## Key definitions and abbreviations

- **Browser history:** the sequence of locations visited with the browser's Back and Forward commands.
- **View history:** the return locations offered by controls inside a Workbench view, such as a file or a diff.

## Context

Operators move between chats, sessions, projects, file previews and diffs. From a file or working diff, they can follow a definition or select a reference in the same or another file.

## Observed Problem

- PRM.01: Browser history and view history disagree about which location the operator visited last. The operator can leave an inspection instead of retracing a code path.
  - PRB.01: Open a file, choose a result in References that opens another file, then use browser Back. The operator can leave file viewing instead of returning to the originating code position.
  - PRB.02: After following a symbol, use the viewer's Back control. The original location is available, but the corresponding forward step is not available in browser history. The operator must find the destination again.

## Affected Audience

Workbench users who move between related locations while reading, reviewing or editing code.

## Evidence

The reported References case is PRB.01. Compare [symbol navigation](../../../../web/src/components/codenav/host.ts), [Files previews](../../../../web/src/state/useFileBrowser.ts), [review navigation](../../../../web/src/state/useReview.ts) and [browser history handling in the shell](../../../../web/src/components/shell/MonitorShell.tsx).

## Impact

MEDIUM. Unexpected exits interrupt review and force users to reconstruct their reading position. No loss of saved data was reported.

## Current State

A nested link from a transcript file can be a browser history step. A symbol jump is a viewer-local step. Files previews have their own return sequence. Browser history traversal can dismiss a preview. Back, Forward and closing a view are therefore not interchangeable.

## Desired State

Users can predictably retrace and revisit meaningful locations without unexpectedly leaving the current task or losing their place.

## Problem Boundary

Workbench-wide navigation, not just the References picker. Compare browser commands, in-view Back, Escape and Close across chat and session navigation, projects, Files, transcript links, nested documents, diffs, symbol jumps and standalone views. Include position restoration, direct entry and unsaved edits. This does not imply that every transient panel or selection belongs in history.

## Assumptions

The reported failure concerns browser Back. The viewer's own Back action is distinct.

## Open Questions

Which other transitions lose the prior position or forward destination in actual use? Which differences are intentional when a view was opened directly rather than reached from another Workbench location?
