# UI Date, Time, Duration, Icons, Status, and Entity Metadata Guidelines

This guideline defines the single canonical convention for formatting dates, times, durations, entity icons, lifecycle statuses, disclosure rows, and compact entity metadata across Subfleet's human-facing interfaces (Web Workbench and `subfleet watch` TUI).

## 1. Single Source of Truth

- **Web UI**: All date, time, and duration formatting must live in one dedicated module (`web/src/utils/time.ts`). Components and hooks must never call `toLocaleString`, `toLocaleDateString`, `toLocaleTimeString`, or hand-assemble elapsed-time strings directly. A unit test guards `web/src/` against direct `toLocale*` calls outside `web/src/utils/time.ts`.
- **TUI (`subfleet watch`)**: Deprecated and scheduled for removal in [`RM27`](../roadmap.md#rm27planned-remove-subfleet-watch-sfw-terminal-monitor); Web Workbench is the active human-facing surface. Until removal, any remaining TUI timestamp formatting follows the same atomic formats.
- **Locale independence**: Visible UI dates and times use fixed English short month names and 24-hour clocks rather than the host or browser locale, so formatting stays consistent across machines and tests.

## 2. Canonical Atomic Formats

Every human-facing timestamp or duration in the UI is composed from three fixed tokens:

| Token | Format | Examples | Notes |
| --- | --- | --- | --- |
| **Date** | `<Mon> <D>` | `Jan 5`, `Dec 21`, `Dec 22` | Always English 3-letter month (`Jan`-`Dec`) + numeric day without leading zero. Never numeric dates (`22/12/26`, `02.01.2006`) and never locale-dependent month names. |
| **Time** | `HH:MM` | `00:54`, `01:21`, `18:40` | Always 24-hour zero-padded hours and minutes. Seconds are omitted from visible UI text and preserved in hover tooltips (`Dec 22, 01:21:38`). |
| **Duration** | `<s>s` / `<m>m` / `<h>h:<mm>m` | `0s`, `10s`, `4m`, `1h:00m`, `5h:10m` | Under 60 seconds: whole seconds (`10s`). Under 60 minutes: whole minutes (`4m`). 60 minutes or longer: hours and zero-padded minutes separated by `:` (`5h:10m`, `1h:05m`, `1h:00m`). Never space-separated (`1h 12m`) or mixed minute-second forms (`4m 05s`). |

Tooltips (`title` attributes in Web UI) always expose full precision using the same date/time grammar: `Dec 22, 01:21:38`.

## 3. Composition Rules

Only two compositions are used across the entire interface:

### A. Entities (Chats, Subagents, Session Headers)

Entities carry **date, time, and duration**:

```text
Dec 22, 01:21, 3m
Dec 21, 18:35, 5h:10m
```

Navigation cards and detail headers show `created_at` and elapsed duration: “started at X, ran for Y.” Measure elapsed time from `created_at` to `latest_activity_at`, or to the live clock while active. Navigation cards still sort by latest activity when using activity order.

- **Navigation cards (both left Chats list and right Activity/Subagents list)**:
  - Render entity timing on a dedicated bottom row aligned under the title text (indented past the leading entity icon).
  - Place active workflow badges inline inside the metadata row on both left Chats cards and right Activity/Subagents cards with single-line ellipsis truncation (preserving full `title` tooltips) so workflow activation and exit never shift vertical card height.
  - Never place entity timestamps in the top-right title row of one panel and on the bottom row of another panel, and never hide timestamps behind hover action controls.
- **Detail headers (for example, Subagent Detail header)**:
  - Render entity timing at the end of the compact `·`-separated metadata strip without `Created` or `Duration` prefix labels.

### B. Momentary Operations Inside an Entity (Timeline and Transcript Rows)

Operations executed inside a chat or subagent (tool calls, delegation actions/waits, workflow events, user prompts, assistant answers, and grouped intermediate steps) **omit the date** because the parent chat or subagent already displays it.

- Display fixed-width 24-hour `HH:MM` pinned cleanly to the right edge of every row (`tabular-nums`, `5ch` width).
- When an operation has an execution duration (for example, a tool call, wait, or collapsed step group), render the duration right-aligned **to the left of `HH:MM`** so the `HH:MM` column stays on one exact vertical axis across timed operations, instantaneous events, and messages:

```text
read · workflow_activate.json              1s  01:21
coding · scope                                 01:21
investigator                               4m  01:25
full-suite                             5h:10m  06:35
```

- Never switch formats within the same column based on whether a timestamp falls on today versus a prior day (for example, mixing `01:21:10` and `Dec 21, 18:40`).
- Never reserve an empty trailing slot to the right of `HH:MM` for instantaneous events.

## 4. Compact Entity Metadata Strip

- Omit self-evident field-name prefixes (`Backend`, `Model`, `Dir`, `Created`, `Duration`) when values are visually recognizable on their own.
- Join factual attributes with ` · ` in a single consistent order matching the chat header:

```text
antigravity · gemini-4-neon-high · ~/dev/nrw/subfleet-go · Dec 22, 01:21, 3m
```

  When a separate `thinking` level is present, append it directly after `model` with ` · ` (`gemini-4-neon · high`).
- **Parent session navigation**: When a nested subagent links to its parent session, render a compact interactive chip with a `corner-left-up` ("up one level") icon and the parent session label (without the word `Parent` and without a downward `↳` arrow), visually distinguishing the clickable control from adjacent non-interactive tags such as active workflow progress.

## 5. Entity Icons, Lifecycle Status, and Row Alignment

- **Single icon component and uniform default size (Web UI)**: Render all entity pictograms through `web/src/components/EntityIcon.tsx` at a uniform default size (`16px`). Pass an explicit smaller size (for example, `12px`) only for inline metadata badges such as compact workflow stage chips. Orient entity shapes (for example, the diagonal workflow icon) so the bottom-right corner remains legible when a status mark is applied.
- **Icon-first lifecycle status**: Convey baseline lifecycle states (in progress, failed, or normal completion and readiness, for example `pending`, `running`, `starting`, `Working`, `succeeded`, `completed`, `idle`, `Ready`, or `failed`) on the entity icon rather than with text pills, parenthesized suffixes, `State` metadata rows, standalone completion rows, or progress ellipses (for example, `(succeeded)`, `Inspecting…`, or `Starting subagent…`):
  - **In progress**: show a pulsing 6px blue corner dot (`--sf-hl-value`) matching the active count indicator (`1 active`), respecting `prefers-reduced-motion`.
  - **Failed**: show a red corner cross on the entity icon. Keep error output styled as errors inside expanded bodies, and reserve full-row red failure cards for turn- or session-level errors rather than call rows (for example, `tool`, `workflow`, `subagent`, and `wait` calls).
  - **Baseline completion or readiness**: render the clean base entity icon with no corner checkmark and no completion text badge.
  - Keep `title` and `aria-label` on stateful icons so hover tooltips and assistive technology expose the exact state.
- **Non-baseline text qualifiers**: Show concise text qualifiers only for states that cannot be distinguished by the two `16px` corner marks alone (for example, `stopped by ...`, `Timed out`, `Canceled`, `Inactive`, `storage fault`, `Waiting`, or active counts such as `2 active`), placed right-aligned before the timestamp on rows or in card metadata. Do not invent extra sub-5px corner shapes that become illegible at `16px`.
- **Flush-left row axis and inline disclosure**: Align all timeline and transcript row icons flush left on one vertical axis without reserving an empty leading gutter on non-expandable rows. Place the disclosure chevron inline immediately after the row label or preview, and size labels to content (`flex: 0 1 auto`) so short text does not push the inline chevron to the right edge.
- **Delegation and wait deduplication** *(pending revision in [`ISS.46`](../specs/issues/web-timeline-event-taxonomy-and-session-boundaries/prd.md), which replaces silent `turn_finished` folding with explicit `Finished ·` rows, keeps `Wait · <roles>` visible across both managed chats and external sessions, enforces strict current-agent session boundaries by removing child subagent workflow events from Main Chat, and adds dedicated `setup` and `system` icons)*:
  - Fold a subagent's matching `turn_finished` event into its `subagent_start` or `subagent_send` row so one live row transitions from spinner to final icon state without duplicating the entry; render unmatched completions on the same flush-left axis.
  - Omit routine `subagent_wait` rows from external session timelines (where live subagent rows already show progress) and show waits there only on timeout, cancellation, or error. Whenever a wait row is shown, omit `Waiting` or `Waited` words next to the clock icon, collapse repeated target roles in headers (for example, `investigator ×2`), and group expanded targets under section labels as compact chips with entity-icon status rather than repeating full launch links or `completed`/`failed` text tags.

## 6. Information Priority and Truncation Order

When multiple items share a single-line row or compact metadata strip in Web Workbench, allocate horizontal space across four priority tiers so lower-priority text yields cleanly to ellipsis (down to zero width) before higher-priority information is clipped:

1. **Tier 1 (fixed signals; never truncated):** entity icons and status marks, right-aligned operation timing (`duration` + `HH:MM`), inline disclosure chevrons (`›`), compact discrete state/actor markers (for example, role pills such as `coder`, active counts such as `1 active`, non-baseline outcomes such as `Stopped` or `Timed out`, storage fault tags, and branch-toggle counters). Use `flex: none`.
2. **Tier 2 (structured identity and state transition):** workflow and stage/transition labels (`workflow_id · from → to`, `workflow_id · stage`, `workflow_id · exited`), tool and operation names (`read`, `bash`, `Workflow · Inspect`, `Started · coder`), wait targets, and project folder names in workspace pickers. Use `flex: 0 1 auto; min-width: 0` (`.sf-priority-primary` / `.sf-wf-label` / `.sf-workflow-call-title`) so secondary previews never squeeze them. Inside composite workflow labels (`WorkflowLabel`), truncate the `workflow_id` prefix (`flex: 0 1000 auto`) before the distinguishing stage, transition, or successor target (`flex: 0 1 auto`) without percentage caps.
3. **Tier 3 (contextual qualifiers):** transition ground tags (for example, `User changes scope`, `Direct implement`) and secondary structural context sharing a single line with Tier 2 and Tier 4. Use `flex: 1000 1 0; min-width: 0; max-width: max-content` (`.sf-priority-context`, wrapping pills in `.sf-priority-context-pill` so padded pills clip cleanly to zero width without leaving an empty pill stub) so Tier 3 stays full while Tier 4 shrinks and yields only after Tier 4 is exhausted.
4. **Tier 4 (free-text previews and secondary descriptions):** workflow `basis` / `reason` excerpts, workflow-call and subagent-call detail previews, parent directory paths in workspace pickers, and standalone thinking previews. Use `flex: 1 1 0; min-width: 0; max-width: max-content` (`.sf-priority-preview`) so previews take only the space left after Tiers 1–3, keep inline disclosure chevrons snug after short text, and compress smoothly to ellipsis before any higher-priority tier loses width.

- **Accessibility of truncated content:** every truncatable Tier 2, Tier 3, and Tier 4 element must expose its full untruncated text via a `title` attribute (and expandable row body where applicable) so no information is permanently lost on narrow panels.
- **No ad-hoc percentage caps:** avoid fixed percentage `max-width` caps (such as `24%`, `48%`, or `55%`) on competing single-line items; rely on the shared tier rules and `WorkflowLabel` instead.

## 7. Relationship to Planned Features

- For Web Workbench buttons, panel headers, Back/Close transitions, and floating stream scroll navigation, see [`ui-controls-and-navigation.md`](ui-controls-and-navigation.md).
- Upcoming Web Workbench features (`RM21` unified controls, headers, and stream navigation, `RM22` collapsible intermediate steps, `RM23` compact tool call expansion, and `RM28` subagent transcript pagination) must import and reuse the shared timing module, `WorkflowLabel`, priority classes, and operation-row alignment defined in this guideline rather than introducing local duration formatters or ad-hoc flex/truncation rules, and align event boundaries, icons, and delegation/wait grammar with [`ISS.46`](../specs/issues/web-timeline-event-taxonomy-and-session-boundaries/prd.md).
