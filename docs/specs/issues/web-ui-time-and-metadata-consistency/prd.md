# Idea: Consistent Date, Time, Duration, Card Layout, and Subagent Header Metadata (ISS.43)

## Definitions

See [terms.md](terms.md), the [Web Workbench glossary](../web-workbench/terms.md), the [Subfleet glossary](../../../terms.md), and the [UI Date, Time, Duration, and Entity Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md).

## Context and Problem

See [problem.md](problem.md). Across Web Workbench and `subfleet watch`, dates, times, durations, card layouts, and header metadata currently diverge in placement, verbosity, and formatting, and both chat cards and tool/wait operations omit execution duration.

## Goal

Establish a single, locale-independent date/time/duration standard (`Dec 21`, `HH:MM`, `10s / 4m / 5h:10m`) enforced from one shared module per UI surface, make left Chats cards and right Subagents cards structurally symmetric with a dedicated bottom timing row including duration, simplify the Subagent Detail header into a compact `·`-separated strip with a clickable `corner-left-up` parent chip, and show aligned operation time and execution duration (`10s  01:21`) on timeline and transcript rows without repeating dates.

## Affected Scenarios

- Scanning active and historical chats in the left Chats panel alongside active and historical subagents in the right Activity panel.
- Hovering or focusing a chat card to open its `...` lifecycle menu without obscuring its timestamp.
- Opening a subagent's detail view (both top-level and nested subagents, with or without active workflows and separate thinking settings) to inspect its metadata and navigate up to its parent session.
- Inspecting Main Chat Timeline and Subagent Transcript rows containing a mix of fast tool calls (`1s`, `10s`), long waits (`4m`, `5h:10m`), instantaneous workflow/lifecycle events, and user/assistant messages.
- Viewing session and workflow timestamps in `subfleet watch`.

## Scope and Non-Scope

### In Scope

- Single canonical time/date/duration formatting module in Web UI (`web/src/utils/time.ts`) with an automated guard preventing direct `toLocale*` calls outside it, plus one shared helper in `subfleet watch` (`internal/controller/watch/render/time.go`).
- Permanent project guideline ([ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md)) governing UI timing and metadata formatting.
- Exposing already-persisted timestamps (`WebTask.created_at`, `TranscriptEntry.completed_at`, `WebTaskActivity.completed_at`, `WebAction.returned_at`) in the Web Monitor API without database migrations.
- Symmetric card structure across left Chats (`Chats.tsx`) and right Subagents (`SessionsPane.tsx`): dedicated title-aligned bottom timing row showing `Dec 21, HH:MM, <dur>`, with chat duration computed identically to subagents (`created_at` to `latest_activity_at`, ticking live while active).
- Compact Subagent Detail header (`SessionHeader.tsx`) removing `Backend`, `Model`, `Dir`, `Created`, and `Duration` labels, rendering `antigravity · gemini-4-neon-high · ~/dev/nrw/subfleet-go · Dec 22, 01:21, 3m`, and replacing the `Parent` label with a clickable `corner-left-up` chip.
- Consistent operation row alignment in Main Chat Timeline (`History.tsx`, `Delegation.tsx`) and Subagent Transcript (`TranscriptView.tsx`): date omitted, fixed right-aligned `HH:MM`, and optional execution duration placed to the left of `HH:MM`.
- Unifying wait timeout durations (`Delegation.tsx`, `WaitDetails.tsx`, `SubagentCallBody.tsx`) to the same `10s / 4m / 5h:10m` format.
- Unifying `subfleet watch` date/time display to `Dec 21, HH:MM` (entities) and `HH:MM` (events).
- Unit, integration/end-to-end (`itestkit`), and visual verification in dark and light themes.

### Out of Scope

- Changing how chat duration counts multi-turn idle gaps (chat duration intentionally uses the same `created_at` to `latest_activity_at` / live interval as subagents).
- Database schema changes or migrations (all required timestamps already exist in SQLite).
- Stream-header toolbar unification (`RM21`), intermediate-step grouping (`RM22`), and tool call expansion layout (`RM23`), other than aligning their shared timing format with this standard.
- Machine-readable API, log, or diagnostic RFC3339 timestamps.

## Requirements

### Functional Requirements

- [X] **FRQ.01 (Canonical atomic date, time, and duration formats):**
  - Every human-facing date uses fixed English short-month format `Dec 21` (month abbreviation `Jan`-`Dec` + numeric day, independent of OS/browser locale).
  - Every human-facing visible time uses 24-hour `HH:MM` (zero-padded hours and minutes, no seconds). Hover tooltips (`title`) preserve full precision as `Dec 21, HH:MM:SS`.
  - Every human-facing duration (chat elapsed time, subagent elapsed time, tool execution duration, wait execution duration, wait timeout, and future step-group durations) uses `10s` (`< 60s`), `4m` (`< 60m`), and `5h:10m` (`>= 60m`, with colon separator and zero-padded minutes such as `1h:00m`, `5h:05m`).
- [X] **FRQ.02 (Symmetric Chats and Subagents navigation cards):**
  - Both left Chats cards and right Subagents cards render metadata rows and a dedicated bottom timing row aligned vertically beneath the title text (indented past the leading entity icon).
  - Both card types render entity timing on that dedicated bottom row as `Dec 21, HH:MM, <dur>` (for example, `Dec 22, 01:23, 5m` on Chats and `Dec 22, 01:21, 1m` or `Dec 21, 18:35, 5h:10m` on Subagents).
  - Chat card duration is computed identically to subagent card duration: `(active ? now : latest_activity_at) - created_at`, ticking live while the chat is active (`working`, `starting`, or having active child sessions) and freezing when inactive.
  - Hovering, focusing, or viewing a left Chats card on touch devices no longer hides its timestamp when the `...` lifecycle action button appears in the top-right corner.
- [X] **FRQ.03 (Compact Subagent Detail header and parent navigation chip):**
  - The Subagent Detail metadata strip removes the `Backend`, `Model`, `Dir`, `Created`, and `Duration` prefix labels and renders factual values joined by ` · `, matching the Main Chat header style: `<backend> · <model>[ · <thinking>] · <dir> · Dec 22, 01:21, 3m`.
  - Status badge, role badge, and active workflow badge remain visible ahead of the factual strip.
  - When a nested subagent has a parent session, its parent link renders as a compact clickable chip with a `corner-left-up` ("up one level") icon and the parent session label (omitting the `Parent` text prefix) with a descriptive hover tooltip (`Parent session: <label>`).
- [X] **FRQ.04 (Consistent momentary operation rows with aligned duration and time):**
  - Momentary operations inside Main Chat Timeline and Subagent Transcript (tool calls, delegation actions/waits, workflow events, lifecycle events, prompts, and answers) omit the date from visible row text and display `HH:MM` consistently (never mixing `HH:MM:SS` with `Dec 21, HH:MM` in the same list). Full `Dec 21, HH:MM:SS` remains available in the hover tooltip.
  - Settled tool calls and delegation waits expose their execution duration (`completed_at - created_at` or `returned_at - invoked_at`), and active (`pending`) tool calls or waits tick live from invocation time.
  - In every timeline and transcript row, `HH:MM` is pinned to the right edge at fixed width (`tabular-nums`), and optional execution duration is rendered right-aligned **to the left of `HH:MM`** (`1s  01:21`, `10s  01:21`, `4m  01:25`, `5h:10m  06:35`) so instantaneous rows (`01:21`) and messages (`[copy]  01:21`) keep the `HH:MM` column strictly aligned without an empty trailing column.
- [X] **FRQ.05 (TUI timestamp unification):**
  - Human-facing views in `subfleet watch` replace their four disparate hardcoded time layouts with the same canonical convention (`Dec 21, HH:MM` for session/run entity dates and `HH:MM` for intra-run workflow events) routed through one shared formatting helper.

### Non-Functional Requirements

- [X] **NRQ.01 (Single formatting owner and drift guard):**
  - Web UI routes all human-facing date, time, and duration formatting through one module (`web/src/utils/time.ts`), enforced by an automated test that fails if `toLocaleString`, `toLocaleDateString`, or `toLocaleTimeString` is called directly elsewhere in `web/src/`.
  - `subfleet watch` routes all human-facing date and time formatting through one helper (`internal/controller/watch/render/time.go`).
- [X] **NRQ.02 (Zero schema migration and stable live layout):**
  - Backend API additions (`created_at`, `completed_at`, `returned_at`) derive solely from already-persisted SQLite timestamps with no database migration.
  - Live ticking timers run only when at least one visible entity or pending operation is active and use `tabular-nums` so rows never jitter horizontally as digits change.

## Justification of Requirements

- `FRQ.01` and `NRQ.01` directly resolve `PRM.03` (`PRB.06`, `PRB.07`, `PRB.08`) by eliminating locale drift, mixed date/second columns, space-separated hour durations, and ad-hoc per-component formatting.
- `FRQ.02` directly resolves `PRM.01` (`PRB.01`, `PRB.02`, `PRB.03`) by making left Chats and right Subagents cards structurally identical, adding chat elapsed duration, and decoupling timestamps from hover actions.
- `FRQ.03` directly resolves `PRM.02` (`PRB.04`, `PRB.05`) by removing self-evident header prefixes and distinguishing the clickable parent link with a clear level-up chip.
- `FRQ.04` directly resolves `PRM.03` (`PRB.06`, `PRB.07`) by adding tool/wait execution durations and guaranteeing pixel-aligned `HH:MM` columns across timed operations, instantaneous events, and messages.
- `FRQ.05` resolves the TUI portion of `PRM.03` (`PRB.06`, `PRB.08`) so Web Workbench and `subfleet watch` share one product-wide timing standard.
- `NRQ.02` keeps rollout risk minimal and preserves spatial stability.

## Critical Scenarios

- **SCN.01 (Symmetric active and historical cards across sidebars):**
  - Actor: Operator viewing a project with an active chat (`working`), an older completed chat from a prior day, an active subagent (`running`), and a completed multi-hour subagent from a prior day.
  - Trigger: Open Web Workbench.
  - Expected: Left Chats cards show dedicated title-aligned bottom rows `Dec 22, 01:23, 5m` (ticking while active) and `Dec 21, 18:40, 24m` (frozen); right Subagents cards show identical title-aligned bottom rows `Dec 22, 01:21, 1m` (ticking) and `Dec 21, 18:35, 5h:10m` (frozen). Hovering a left chat card reveals `...` at top-right without hiding `Dec 22, 01:23, 5m`.
- **SCN.02 (Compact Subagent Detail header with and without parent/workflow/thinking):**
  - Actor: Operator opening a top-level subagent detail view and then a nested subagent detail view with an active workflow and explicit thinking level.
  - Trigger: Click the subagent card in Activity.
  - Expected: Top-level subagent displays `[running] [investigator]` followed by `antigravity · gemini-4-neon-high · ~/dev/nrw/subfleet-go · Dec 22, 01:21, 3m` with zero `Backend`/`Model`/`Dir`/`Created`/`Duration` labels. Nested subagent additionally renders the active workflow tag and clickable `[↰ coder: Review]` chip (navigating to parent on click) plus `gemini-4-neon · high`. Hovering the timestamp shows `Dec 22, 01:21:38`.
- **SCN.03 (Aligned operation rows across mixed events in timeline and transcript):**
  - Actor: Operator inspecting a chat timeline or subagent transcript containing a user message with a copy button, a 1s tool call, a 10s failed tool call, an instantaneous workflow stage transition (`coding · scope`), a 4m wait, and a 5h:10m wait (including entries spanning midnight/prior days).
  - Trigger: View Main Chat Timeline and Subagent Transcript.
  - Expected: Every row omits the date and aligns `HH:MM` identically along the right edge (`01:21`, `01:25`, `06:35`). Timed rows show `1s`, `10s`, `4m`, `5h:10m` directly to the left of `HH:MM`; instantaneous workflow and message rows leave no blank trailing column right of `HH:MM`. Hovering any timestamp reveals `Dec 21, 18:40:00` or `Dec 22, 01:21:10`.
- **SCN.04 (Live pending tool/wait ticking and settlement):**
  - Actor: Operator watching an active turn executing a slow tool call or `subagent_wait`.
  - Trigger: Tool call arrives (`tool_call` / `invoked`) and later settles (`tool_result` / `returned`).
  - Expected: While pending, duration ticks live (`0s`, `1s`, ..., `1m`) to the left of `HH:MM`; upon settlement, duration freezes at the authoritative `(completed_at - created_at)` / `(returned_at - invoked_at)` span and survives page reloads and backward pagination.
- **SCN.05 (Locale independence and drift guard):**
  - Actor: Operator running Web Workbench under a non-US browser locale (for example, `ru-RU` or `de-DE`) and contributor running `task check`.
  - Trigger: Render timestamps under non-US locale; add an ad-hoc `toLocaleString` call in a React component.
  - Expected: Dates still render as `Dec 21`, times as 24-hour `HH:MM`, and durations as `5h:10m`. The unit guard test fails if any code outside `web/src/utils/time.ts` invokes `toLocaleString`, `toLocaleDateString`, or `toLocaleTimeString`.
- **SCN.06 (`subfleet watch` TUI parity):**
  - Actor: Operator inspecting sessions and workflow runs in `subfleet watch`.
  - Trigger: Open session list and run detail views in TUI.
  - Expected: Session/run entity timestamps render as `Dec 21, 15:04` and intra-run workflow events render as `15:04`, formatted through one shared helper.

## Open Questions

None.

## References

- [Problem Statement](problem.md)
- [Technical Solution](solution.md)
- [Conceptual Mockup](mockup.html)
- [UI Date, Time, Duration, and Entity Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md)
