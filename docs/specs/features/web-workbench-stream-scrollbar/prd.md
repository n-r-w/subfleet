# Idea: History-wide stream navigation

## Definitions
See [terms](terms.md).

## Context and Problem
See [problem](problem.md).

## Goal
Make both position and navigation independent of page boundaries.

## Affected Scenarios
Reading older entries, jumping across history and returning to live output.

## Scope and Non-Scope
All three streams in the problem statement. Not a search feature or a change to entry grouping.

## Requirements

### Functional Requirements
- [X] FRQ.01: Replace the stream's native bar with one slim overlay reflecting position and visible share across committed history, stable through page loads.
- [X] FRQ.02: Support track clicks and thumb dragging across the entire history.
- [ ] FRQ.03 (Decided under delegated authority): Preserve ordinary scrolling, automatic paging, reading anchors, jump buttons and live follow. Hide the control when everything fits; support keyboard navigation and both themes.
- [ ] FRQ.04 (Decided under delegated authority): Preview the destination while dragging, commit on release, discard cancelled or obsolete moves and allow retry after failure without losing the previous window.

### Non-Functional Requirements
- [ ] NRQ.01 (Decided under delegated authority): Report counts before, within and after each window using indexes. Skip intervening payloads and keep destination reads bounded.

## Justification of Requirements
FRQ.01 and FRQ.03 address PRB.01. FRQ.02, FRQ.04 and NRQ.01 address PRB.02. Seeking is required rather than optional because an indicator alone leaves PRB.02 unresolved.

## Critical Scenarios
- SCN.01: With mixed-height entries, scroll across page boundaries in either direction. The same anchored content retains its history position and thumb scale when a page alone changes.
- SCN.02: From the tail click halfway or drag to a quarter. Reach the corresponding history region directly. At the ends reach the true start or resume live follow; keyboard users can reach both.
- SCN.03: Cancel a drag, switch streams during loading or seek twice rapidly. No stale move wins. After a failed seek the reader can retry from the original view.
- SCN.04: Empty or short streams need no bar until overflow or unloaded history exists. A single tall entry remains scrollable. Live updates do not pull detached readers to the tail.
- SCN.05: For 100 committed records a window of 20 starting at ordinal 30 reports 30/20/50 even with sparse identifiers. No intervening payloads are projected.

## Open Questions
None.

## Technical Supplement
See [solution](solution.md).

## References
[Original proposal](proposal.md).
