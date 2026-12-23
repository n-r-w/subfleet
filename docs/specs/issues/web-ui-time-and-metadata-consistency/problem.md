# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Web Workbench glossary](../../features/web-workbench/terms.md), the [Subfleet glossary](../../../terms.md), and the [UI Date, Time, Duration, and Entity Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md).

## Context

Operators monitor chats, delegated subagents, tool invocations, and workflow activity simultaneously across three panes in Web Workbench (left Chats sidebar, center Main Chat Timeline, right Activity/Subagents sidebar), inside the Subagent Detail view (header + transcript), and in the `subfleet watch` terminal UI. Because timestamps, elapsed durations, card layouts, and metadata headers evolved independently across screens, visually equivalent information is rendered with conflicting layouts, verbose labels, and incompatible time formats.

## Observed Problem

- PRM.01: Navigation cards in the left Chats pane and right Activity/Subagents pane display timing and metadata inconsistently and omit execution duration for chats.
  - PRB.01: On left Chats cards, the timestamp sits in the top-right corner of the title row (and disappears on hover or touch behind the `...` lifecycle menu), while on right Subagents cards, the timestamp and duration sit on a separate bottom row (timestamp on the left, duration on the right). Scanning across the two peer sidebars breaks visual rhythm. Examples: an active chat card shows `01:23:08` at top-right while its active subagent card in the opposite pane shows `01:21:45` at bottom-left and `1m` at bottom-right.
  - PRB.02: Left Chats cards indent their second metadata row beneath the title text (past the leading icon), whereas right Subagents cards start their badge row flush under the leading icon, creating mismatched vertical alignment across peer sidebars.
  - PRB.03: Right Subagents cards display elapsed execution duration alongside the timestamp, whereas left Chats cards display no execution duration at all, even though both represent running or completed agent work.
- PRM.02: The Subagent Detail header repeats self-evident boilerplate labels and presents metadata in a noisier format than the Main Chat header.
  - PRB.04: Below the subagent title, the metadata strip prints `Backend antigravity   Model gemini-4-neon-high   Dir ~/dev/nrw/subfleet-go   Created Dec 22, 01:21:38 · Duration 2m`, whereas the Main Chat header already omits `Backend` and `Dir` labels and renders compact `·`-separated facts (`antigravity · ~/dev/nrw/subfleet-go`). The redundant prefixes add clutter and cause unnecessary horizontal wrapping.
  - PRB.05: For nested subagents, the parent session link displays a plain `Parent` text prefix beside non-interactive metadata instead of a compact, clearly interactive navigation affordance.
- PRM.03: Dates, times, and durations follow incompatible, locale-dependent formats across views, and momentary tool operations lack execution duration and stable column alignment.
  - PRB.06: Timestamps in Web UI mix browser-locale `toLocaleString` / `toLocaleTimeString` outputs and switch formats mid-column (`01:21:10` with seconds for today next to `Dec 21, 18:40` with date and no seconds for prior days). In `subfleet watch`, four different ad-hoc layouts coexist (`02.01.2006 15:04`, `15:04`, `15:04:05`, and RFC3339).
  - PRB.07: Durations use space-separated hours (`1h 12m`, `1h 0m`) instead of compact `5h:10m` notation, and tool calls in Main Chat Timeline and Subagent Transcript do not display execution duration at all.
  - PRB.08: Without a single enforced formatting module and written project UI guideline, each new view or planned feature introduces its own local date/time/duration format, causing recurring UI inconsistency.

## Affected Audience

- Operators monitoring live or historical chats, subagents, and tool executions in Web Workbench and `subfleet watch`.
- Contributors adding or modifying UI views who currently have no canonical timing/metadata standard or automated guard against formatting drift.

## Evidence

- `web/src/components/Chats.tsx` (lines 41-90) and `web/src/styles.css` (lines 364-393, 418-423): chat cards place `<time>` in top-right `.sf-row`, hide it on hover/focus/touch behind `.sf-card-actions`, indent `.sf-card-meta` by `20px`, and omit elapsed duration because `WebTask` (`api/operator/main.tsp` lines 718-735) only exposes `latest_activity_at` even though `TaskRow` (`internal/usecase/webmonitor/interfaces.go` line 105) already loads `CreatedAt`.
- `web/src/components/SessionsPane.tsx` (lines 217-303) and `web/src/styles.css` (lines 1203-1285): subagent cards place `.sf-session-meta` at `0px` indent and place `.sf-session-time` on the bottom row with timestamp left and elapsed right.
- `web/src/components/SessionHeader.tsx` (lines 93-146) vs `web/src/components/TaskHeader.tsx` (lines 234-243): `SessionHeader` renders `Backend`, `Model`, `Dir`, `Created`, `Duration`, and `Parent` key labels, while `TaskHeader` renders compact `·`-separated metadata without prefixes.
- `web/src/utils/format.ts` (lines 22-77): `formatTimestamp` and `formatShortTime` delegate to `toLocaleString(undefined, ...)` / `toLocaleTimeString(undefined, ...)` (locale-dependent and switching between `HH:MM:SS` and `Mon DD, HH:MM`), while `formatElapsed` outputs `${h}h ${m}m` with a space.
- `internal/usecase/transcript/tool.go` (lines 23-65), `web/src/state/taskHistory.ts` (lines 116-129), and `internal/domain/delegation/action.go` (lines 29-33): `tool_result` timestamps and delegation `returned` phase timestamps exist in SQLite (`session_events.created_at_ms` and `session_activity.created_at_ms`) but are not projected onto `TranscriptEntry`, `WebTaskActivity`, or `WebAction`, so tool and wait execution durations cannot be displayed.
- `internal/controller/watch/render/session.go` (line 24), `runs.go` (lines 43, 188), and `workflow.go` (line 16): four unrelated time layouts (`02.01.2006 15:04`, `15:04`, `15:04:05`, `time.RFC3339`) coexist in the TUI.

## Impact

- MEDIUM: Recurring layout and formatting mismatches increase visual scanning effort across panes, clutter the subagent detail header, hide chat and tool execution durations during diagnosis, and allow formatting drift to compound across new UI work.

## Current State

- Left Chats cards show top-right `HH:MM:SS` (hidden on hover/touch) with no duration; right Subagents cards show bottom-left `HH:MM:SS` and bottom-right elapsed duration (`1h 12m`), with badges unindented under the icon.
- Subagent Detail header prints verbose `Backend`, `Model`, `Dir`, `Created`, and `Duration` prefixes and a plain `Parent` text label.
- Timeline and transcript rows show locale-dependent `HH:MM:SS` for today mixed with `Mon DD, HH:MM` for prior days, and omit execution duration on tool calls and waits.
- `subfleet watch` uses four separate hardcoded Go time layouts.

## Desired State

- One canonical, locale-independent date/time/duration convention (`Dec 21`, `HH:MM`, `10s / 4m / 5h:10m`) is implemented once per UI surface and enforced against drift:
  - Entities (left Chats cards, right Subagents cards, and Subagent Detail header) uniformly present `Dec 21, HH:MM, <dur>`, with both sidebars using a consistent title-aligned dedicated bottom timing row.
  - Subagent Detail header renders compact `·`-separated metadata without redundant prefixes and uses a clickable `corner-left-up` parent navigation chip for nested subagents.
  - Momentary operations in timelines and transcripts omit the date and align fixed-width `HH:MM` along the right edge, with optional execution duration right-aligned directly to the left of `HH:MM`.
  - `subfleet watch` uses the same canonical date/time convention from one shared helper.

## Problem Boundary

Covers date, time, and duration formatting, left/right navigation card timing and alignment parity, Subagent Detail header compaction and parent navigation chip, chat and tool/wait execution duration exposure across Web Workbench and its backing Web Monitor API, `subfleet watch` timestamp consistency, and a permanent project UI guideline + automated drift guard. Excludes stream-header toolbar unification (`RM21`), intermediate-step grouping (`RM22`), and tool output expansion layout (`RM23`), except that those planned specs align with the shared timing convention.

## Assumptions

- None. All current API schemas, database timestamp columns, Web UI components, and TUI renderers were verified directly in the repository.

## Open Questions

None.
