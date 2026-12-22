# ISS.44: Inconsistent icons and verbose status and badge labels in `subfleet watch`

[Issue register](../issues.md)

**Status:** Canceled — `subfleet watch` is scheduled for removal in [`RM27`](../../../roadmap.md#rm27planned-remove-subfleet-watch-sfw-terminal-monitor).

## Key definitions and abbreviations

- **`subfleet watch` (`sfw`)**: Subfleet's terminal monitoring UI for inspecting sessions, transcripts, workflow runs, and errors.
- **Entity glyph**: A terminal symbol prefixing an entry, session, workflow event, or delegation call to indicate its type or state at a glance.

## Context

Web Workbench has already standardized its entity icons (including distinct symbols for workflows, subagents, tools, and lifecycle states) and shortened its status and badge labels for compact scanning. The equivalent audit and cleanup for `subfleet watch` remains incomplete, leaving terminal views with overloaded glyphs and verbose status or counter labels.

## Observed Problem

- PRM.01: Terminal glyphs across `subfleet watch` views are not systematized and reuse the same symbol for different entity kinds, making activity and state harder to scan.
  - PRB.01: When viewing session history containing both workflow events and subagent delegation calls, both kinds render with the same `◆` glyph, forcing the operator to read the call name to tell workflow activity apart from subagent delegation.
  - PRB.02: Across the session list, workflow runs list, and transcript entries, entity and status glyphs are chosen ad hoc per renderer rather than following one consistent terminal symbol vocabulary aligned with Web Workbench.
- PRM.02: Status, badge, and counter labels in `subfleet watch` remain verbose compared to Web Workbench, crowding narrow terminal panes and causing adjacent details to truncate earlier than necessary.
  - PRB.03: In narrow terminal widths, header badges, status labels, and summary counters (such as `[FOLLOW]`, `[SCROLL +N]`, `· N running · M total`, `· e errors: N`, and raw status strings) consume horizontal space needed for session names, backend labels, and run context, triggering truncation or awkward fallback forms.

## Affected Audience

Operators monitoring live or historical sessions and workflows in `subfleet watch`, especially in split or narrow terminal panes.

## Evidence

- [internal/controller/watch/render/workflow.go](../../../../internal/controller/watch/render/workflow.go#L15) defines `workflowIcon = "◆  "`, which [internal/controller/watch/render/subagent.go](../../../../internal/controller/watch/render/subagent.go#L91) reuses directly for subagent call headings instead of using a distinct subagent glyph.
- [internal/controller/watch/render/runs.go](../../../../internal/controller/watch/render/runs.go#L160-L166) assigns separate status glyphs (`●`, `✓`), while [web/src/components/EntityIcon.tsx](../../../../web/src/components/EntityIcon.tsx) already establishes shared distinct entity and lifecycle icons for Web Workbench.
- [internal/controller/watch/view.go](../../../../internal/controller/watch/view.go#L105-L109), [internal/controller/watch/runs.go](../../../../internal/controller/watch/runs.go#L51-L57), and [internal/controller/watch/render/session.go](../../../../internal/controller/watch/render/session.go#L127-L155) format header counters, run summaries, and follow/scroll badges independently, whereas [web/src/utils/format.ts](../../../../web/src/utils/format.ts) already uses shortened labels (such as `Error` or `Fault` where surrounding context identifies the subject).

## Impact

LOW. Overloaded glyphs slow visual scanning between workflows, subagents, and session states, and verbose labels crowd narrow terminal panes and cause earlier truncation of adjacent session details.

## Current State

- Workflow calls/events and subagent calls share the `◆` glyph, and terminal symbols vary across `watch` renderers without a unified icon mapping.
- Status, counter, and badge labels in `subfleet watch` have not undergone the conciseness pass already completed for Web Workbench.

## Desired State

- `subfleet watch` uses one consistent, well-distinguished set of terminal glyphs across sessions, transcripts, subagent calls, workflow runs, and errors, aligned in meaning with Web Workbench.
- Terminal status labels, badges, and summary counters are concise and preserve room for primary session and run details in narrow panes.

## Problem Boundary

Glyph semantics and status/badge/counter label conciseness across `subfleet watch` views (`internal/controller/watch/`). Excludes date, time, and duration format unification, which is tracked in [ISS.43](../web-ui-time-and-metadata-consistency/problem.md).

## Assumptions

No assumptions.

## Open Questions

No open questions.
