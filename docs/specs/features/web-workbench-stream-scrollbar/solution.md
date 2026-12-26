# Technical Solution: History-wide navigation

## Problem Statement
[Problem](problem.md), [requirements](prd.md), [architecture](../../../arch.md).

## Proposed Solution
Use an ordinal in the committed source stream, not a cursor delta, visible row number or estimated total pixel height. Reuse the two snapshot readers and their page projection rules. Keep the Web Workbench as the only UI consumer, delivered together with the generated API.

### Folder structure
Existing layout: api/operator, internal/controller/web, internal/usecase/webmonitor, internal/repository/inspection, web/src and tests. No separate service.

### Data Models
Count unique eligible source cursors in chronological order before body projection: Task uses the task batch candidate scope (not unrelated descendants); Session uses native events and the invocation and child points of its transcript. Hidden facts can occupy space between displayed anchors, updates can fold into a single item, and multiple slots share one rank. These are not counts of chat bubbles. No stored ranks.

### Programming Interfaces
Extend the existing snapshot contracts for index/header-only counting and ordinal lookup under the same read snapshot. Share selection predicates with page reads. Keep ordering and SQL in inspection, page selection and interpretation in webmonitor, request parsing and DTO mapping in web. Regenerate with task generate.

### Contracts
GetTask and GetSessionDetail accept optional zero-based integer seek, exclusive with before/after, negative or conflicting inputs return 400. Clamp past the last rank to the end; empty histories remain empty. Preserve limit as a target. Both replies add required count_before, count_within, count_after integers partitioning the full source range around returned cursors; assign uncovered edge facts to the window at exhausted edges. Empty cuts partition at the requested boundary. has_before/has_after remain authoritative for visible navigation. Return history_indices, a parallel array of zero-based ranks aligned with timeline/history (same index for equal cursors). This keeps activity DTOs identical across REST and SSE.

### Behavior and Configuration
Treat the indexed seek cursor as an inclusive seed rather than a clipping boundary. Close task spans transitively in both directions before final probes; retain exclusive clipping only for ordinary pagination. Resolve seek by indexed position, select bounded context around it, preserve complete overlapping task item spans and session cursor slots, and use nearest available content for suppressed positions. Reuse ordinary projection and hydration, including necessary prompt replay, not an unbounded page walk.

Extend useTask and useSessionDetail navigation with disjoint seek using generation fencing and existing retry handling. Retain the old view until success, replace rather than merge distant pages, preserve counts across adjacent reads, reconcile live additions and refresh authoritative positions on snapshots. Use the latest authoritative window snapshot for scale and gesture targets, including while detached. Estimate appended ranks locally until refreshed; do not poll. Never use a transport watermark as an ordinal. Use existing top/latest for exact edges and preserve detached semantics until returning to the tail.

History and TranscriptView map visible members and collapsed groups to their rank spans. Use the same monotone coordinate for measurement and landing: first display anchors in order, splitting equal positions among slots, assigning gaps to the preceding anchor, allocating collapsed spans once and avoiding double counting expanded headers. Preserve the fractional target locally. Interpolate within measured entries for fractional progress, including tall entries. Map position and seeks to the global range using visible ranks. For thumb size alone, estimate visible share from viewport height and total ranks using the first measured window's pixels per rank. Retain the estimate through paging so a sparse gap or folded group passing through the viewport cannot stretch the handle. Recalibrate when disclosure changes the row count within the same rank window. For fully loaded content local pixel navigation is possible where it preserves continuity. Land on the target member via the existing virtual index and anchor mechanism. Keep the shared overlay beside floating navigation, hide native stream chrome only, and use a minimum draggable thumb. Provide keyboard, pointer capture and cancellation, visible focus, and theme tokens. No new settings.

## Performance and Resource Considerations
Exact counts and offsets can traverse linear index entries and lightweight headers, not unloaded payloads. Limit body reads to the destination and existing projection dependencies. An indivisible prompt or cluster can exceed the target; bounding applies to skipping intervening pages, not splitting replay dependencies. Drag preview is local, with one seek on release.

## Rollout and Data Migration
Ship daemon and embedded UI together. No data conversion or compatibility layer.

## Security Considerations
No new access path. Scope every lookup to the requested stream.

## Overengineering and Overspecification Considerations
- Complexity: per-row ranks avoid incorrect interpolation over sparse or suppressed activity. Replaying all history or maintaining materialized visible ranks would add disproportionate read or write cost.
- Overall assessment: one shared control and extensions of existing pagination owners suffice.
- Implementation discretion: query shape, context split, local helper names and exact thumb dimensions.

## Open Questions
None.

## References
[Navigation conventions](../../../guidelines/ui-controls-and-navigation.md).
