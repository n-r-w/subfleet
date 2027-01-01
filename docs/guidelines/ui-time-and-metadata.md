# UI Date, Time, Duration, Icons, Status, and Entity Metadata Guidelines

This guideline defines the single canonical convention for formatting dates, times, durations, entity icons, lifecycle statuses, session boundaries, event row grammar, disclosure rows, and compact entity metadata in Web Workbench.

## 1. Single Source of Truth

- **Web UI**: All date, time, and duration formatting must live in one dedicated module (`web/src/utils/time.ts`). Components and hooks must never call `toLocaleString`, `toLocaleDateString`, `toLocaleTimeString`, or hand-assemble elapsed-time strings directly. A unit test guards `web/src/` against direct `toLocale*` calls outside `web/src/utils/time.ts`.
- **Locale independence**: Visible UI dates and times use fixed English short month names and 24-hour clocks rather than the host or browser locale, so formatting stays consistent across machines and tests.

## 2. Canonical Atomic Formats

Every human-facing timestamp or duration in the UI is composed from three fixed tokens:

| Token | Format | Examples | Notes |
| --- | --- | --- | --- |
| **Date** | `<Mon> <D>` (or `<Mon> <D>, YYYY` for historical cross-year dates) | `Jan 5`, `Dec 21`, `Nov 14, 2025` | Always English 3-letter month (`Jan`-`Dec`) + numeric day without leading zero. Historical views spanning prior calendar years (such as File Viewer Git blame) append `, YYYY` whenever the timestamp falls outside the current local calendar year. Never numeric dates (`22/12/26`, `02.01.2006`) and never locale-dependent month names. |
| **Time** | `HH:MM` | `00:54`, `01:21`, `18:40` | Always 24-hour zero-padded hours and minutes. Seconds are omitted from visible UI text and preserved in hover tooltips (`Dec 22, 01:21:38`). |
| **Duration** | `<s>s` / `<m>m` / `<h>h:<mm>m` | `0s`, `10s`, `4m`, `1h:00m`, `5h:10m` | Under 60 seconds: whole seconds (`10s`). Under 60 minutes: whole minutes (`4m`). 60 minutes or longer: hours and zero-padded minutes separated by `:` (`5h:10m`, `1h:05m`, `1h:00m`). Never space-separated (`1h 12m`) or mixed minute-second forms (`4m 05s`). |
| **Reset countdown (multi-day)** | `<d>d` (compact) / `<d>d <h>h` (full) | `4d`, `6d 9h`, `2d 23h` | Used for future reset countdowns of 24 hours or longer (for example, weekly quota windows). Sub-24h reset countdowns follow `<1m`, `<m>m`, `<h>h` (compact), and `<h>h:<mm>m` (full). |

Tooltips (`title` attributes in Web UI) always expose full precision using the same date/time grammar: `Dec 22, 01:21:38`.

## 3. Composition Rules

Only two compositions are used across the entire interface:

### A. Entities (Chats, Subagents, Session Headers)

- **Orchestrator cards in Chats and Archive** show only creation date and time (`Dec 24, 21:55`), with seconds in the tooltip (`Dec 24, 21:55:38`). Within each project, Archive cards remain strictly ordered by creation time descending, then chat ID descending. Live activity never moves a card.
- **Active Chats ordering within each project**:
  - **By work stage** (default): Active → Research → Unstaged → Waiting → On hold. Within each category, use stage catalog position, then creation time descending and chat ID descending.
  - **Newest**: creation time descending, then chat ID descending. When parked folding is enabled and no search or stage filter is active, place parked chats (Waiting and On hold) after non-parked chats, keeping newest order within each partition.
  - If no chats have assigned work stages, both modes give the same order.
- **Subagent cards and SessionHeader** show creation date, time, and elapsed duration (`Dec 22, 01:21, 3m`). Measure elapsed time from `created_at` to `latest_activity_at`, or to the live clock while active.

- **Navigation cards (both left Chats list and right Activity/Subagents list)**:
  - Render entity timing on a dedicated bottom row aligned under the title text (indented past the leading entity icon).
  - Place active workflow badges inline inside the metadata row on both left Chats cards and right Activity/Subagents cards with single-line ellipsis truncation (preserving full `title` tooltips) so workflow activation and exit never shift vertical card height.
  - On chat cards, place any compact work-stage badge and active subagent count pill (purple `subagent` icon + `N`, via `ActiveSubagentCount`) right-aligned on the bottom timing row (`.sf-card-time`) rather than on the conditional metadata row, keeping `.sf-card-meta` dedicated to the active workflow badge and keeping card height stable across stage edits and subagent starts and finishes. Use the four geometric stage-category icons independently of `EntityIcon` lifecycle marks.
  - On Chats and Archive cards, do not repeat the project name from the group heading. Keep the profile in the open chat's header, not on the card.
  - Keep unread/unseen chat markers visually distinct by both color and shape: static green dot (`--sf-hl-addition` for `Updated`) or red dot (`--sf-hl-keyword` for `Failed`) with a semibold card title (`600` vs `400` for read cards), never using the active blue dot. On desktop (`hover: hover`), reveal row action triggers (`⋮`) on hover, keyboard focus, or while the menu is open, reserving trailing clearance in the title row only while revealed so the unread dot stays visible and the title truncates cleanly with native ellipsis without gradient masking (keeping actions visible with trailing clearance at rest on `@media (hover: none)` touch devices).
  - Never place entity timestamps in the top-right title row of one panel and on the bottom row of another panel, and never hide timestamps behind hover action controls.
- **Detail headers (for example, Subagent Detail header)**:
  - Render entity timing at the end of the compact `·`-separated metadata strip without `Created` or `Duration` prefix labels.

### B. Momentary Operations Inside an Entity (Timeline and Transcript Rows)

Operations executed inside a chat or subagent (tool calls, delegation actions/waits/completions, workflow events, system diagnostics, user prompts, assistant answers, and grouped intermediate steps) share one unified timing component (`OperationTiming`) and one shared context menu hook (`useStreamContextMenu`, built on `PointDropdown` from `ActionRow.tsx`) across both Main Chat and Subagent Detail.

- **Zero reserved clock width and zero hover occlusion:** settled messages and operation rows give 100% of horizontal width to titles, previews, and message bodies without reserving a permanent right-hand `HH:MM` or `Copy` column and without popping up hover overlays over reading text.
- **Unified row context menu (`<Mon> <D>, HH:MM:SS [· <duration>]` + `Copy`):**
  - On desktop pointers (`hover: hover`), right-clicking any message, step row, step group, or transcript entry opens the shared `PointDropdown` menu at the cursor with the full-precision timestamp, optional execution duration (`Dec 27, 12:08:14 · 12s`), and `Copy message` / `Copy` when the row carries copyable text. Keyboard users can invoke the same menu with `ContextMenu` or `Shift+F10`.
  - Preserve the native browser context menu on `Shift+right-click`, on links (`a[href]`), images, editable inputs, and whenever the user has an active text selection.
  - On touch pointers (`hover: none`), short-tapping a message or non-expandable static row (ignoring interactive controls and text selection) opens the same `PointDropdown` menu, while expandable rows (`<details>`, step groups, and collapsible transcript entries) display timing inline at the right end of their expanded header where collapsed previews are hidden.
- **Live running operations:** while an operation or step group is actively running (`pending` with a live duration), keep its ticking duration (`12s`, `46s`) visible right-aligned in plain muted text without reserving clock width; full timestamp details remain available via the row context menu.
- Never switch formats within the same timestamp column or menu based on whether a timestamp falls on today versus a prior day, and never reserve an empty trailing slot to the right of `HH:MM` for instantaneous events.
- Render rare Main Chat message exception badges (`Partial`, `Stopped`, `Failed`, `Canceled`, `Not delivered`, `Delivery uncertain`) only when present in a compact flush-left row below the message content (above `Technical details` when present) so they stay visible without causing horizontal shifts.
- Differentiate conversation turns from auxiliary operations consistently across Main Chat and Subagent Detail: keep auxiliary operation rows (thinking previews, tool calls, workflow/subagent rows, and step groups) in calm secondary/muted tones with softened icons (`opacity: 0.78` except active/failed state badges) that brighten on hover or focus; render prompts in soft `--sf-prompt-bg` rounded bubbles without outer borders, and render assistant answers on a transparent canvas with vertical breathing room and a `2px` `--sf-answer-accent` left bar (`--sf-err-border` when an answer has failure status; using quiet borderless `Prompt`/`Answer` collapsible header labels in Subagent Detail, while reserving bordered red cards for turn- or session-level failures).

## 4. Compact Entity Metadata Strip

- Omit self-evident field-name prefixes (`Backend`, `Model`, `Dir`, `Created`, `Duration`) when values are visually recognizable on their own.
- Join factual attributes with ` · ` in a single consistent order matching the chat header:

```text
antigravity · gemini-4-neon · high · ~/dev/nrw/subfleet-go · Dec 22, 01:21, 3m
```

  When a separate `thinking` level is present, append it directly after `model` with ` · ` (`gemini-4-neon · high`).
- **Compact parent session chip (`↰ <parent agent>`):** when a nested subagent links to its parent session in `SessionHeader`, render a compact interactive chip with the `corner-left-up` icon and the **parent agent role only** (`↰ analyst`), exposing the full parent description solely in its hover `title` tooltip. Whenever a parent-session chip is present, omit the redundant initiator label from the adjacent factual strip.
- **Separator-safe narrow truncation:** lay out the `SessionHeader` metadata strip on a single non-wrapping flex track where the working directory path shrinks down to zero width (carrying its leading ` · ` inside the shrinking element so collapsing the path never leaves an orphaned double `· ·`) before entity timing (`<Mon> <D>, HH:MM, <dur>`) loses width.

## 5. Entity Icons, Session Boundaries, Lifecycle Status, and Row Grammar

- **Single icon component, strict domain vocabulary, and uniform default size (Web UI):** render all entity pictograms through `web/src/components/ui/EntityIcon.tsx` at a uniform default size (`16px`; pass `12px` only for compact inline metadata badges such as workflow stage chips). Maintain strict domain separation across entity icon kinds:
  - `project`, `chat`, `external`, `parent` for workspace and navigation surfaces.
  - Use the pink fork (`worktree`, deep magenta in light mode) for named linked worktrees, including removed ones. Use `WorktreeLabel` for compact inline names and the default entity icon in standalone rows. Keep the project folder for the main checkout and leave plain branch references unmarked.
  - `tool` exclusively for ordinary/external tools.
  - `setup` for session initialization (`init` / `Setup`).
  - `workflow` for workflow queries and transitions (visually calmer for read-only queries `workflow_inspect` / `workflow_find` / `workflow_list` than for state transitions).
  - `subagent` for subagent operations (visually calmer for read-only queries `subagent_status` / `subagent_list` than for delegation actions and completions).
  - `wait` for subagent waits.
  - `thinking` for reasoning entries.
  - `system` for diagnostics and lifecycle notices/failures (replacing ad-hoc colored badge pills).
- **Icon-first lifecycle status**: Convey the four lifecycle states (in progress, failed, stopped, or normal completion and readiness) on the entity icon rather than with text pills, parenthesized suffixes, `State` metadata rows, or progress ellipses (for example, `(succeeded)`, `Inspecting…`, or `Starting subagent…`):
  - **In progress**: show a pulsing 6px blue corner dot (`--sf-hl-value`) on entity icons, a pulsing purple 12px `subagent` icon + count pill (`ActiveSubagentCount`, with accessible label and tooltip `N active`) for running subagent counts on chat cards, task headers, and collapsed subagent branches, and a static blue waveform + count pill for collapsed project group activity summaries. Animated indicators respect `prefers-reduced-motion`.
  - **Failed**: show a red corner cross on the entity icon. Keep error output styled as errors inside expanded bodies, and reserve full-row red failure cards for turn- or session-level errors rather than call rows (for example, `tool`, `workflow`, `subagent`, and `wait` calls).
  - **Stopped**: show a crisp warning-colored corner square (`■`, `--sf-hl-warning`) that stays distinct from the active dot at both `16px` and `14px`. Omit text pills on entity cards and headers. Where an event or result includes outcome text, use plain muted `Stopped` without actor attribution in text or tooltips.
  - **Baseline completion or readiness**: render the clean base entity icon with no corner checkmark and no completion text badge.
  - Keep `title` and `aria-label` on stateful icons so hover tooltips and assistive technology expose the exact state.
- **Non-baseline text qualifiers**: Show concise text qualifiers only for states not conveyed by the corner marks (for example, `Timed out`, `Canceled`, `Not delivered`, `Delivery uncertain`, `Inactive`, or `storage fault`), placed right-aligned before the timestamp on rows or in card metadata. Because wait timeouts are expected polling behavior rather than failures or warnings, render `Timed out` as calm regular-weight muted metadata (`--sf-text-muted`) without bold or amber warning emphasis. On user prompt bubbles, render status pills strictly for delivery exceptions (`Not delivered`, `Canceled`, `Delivery uncertain`), omitting transient sending pills (`Sending`, `Pending`, which belong solely to the bottom live progress row) and internal delivery-mode pills (`Steered`). Do not invent extra sub-5px corner shapes that become illegible at `16px`.
- **Flush-left row axis, uniform `·` separators, and inline disclosure**: Align all timeline and transcript row icons flush left on one vertical axis without reserving an empty leading gutter on non-expandable rows. Separate structured row segments uniformly with middle-dot (`·`) separators across all chronological streams (`Start · coder · <description>`, `bash · <preview>`, `Setup · <summary>`, `coding · scope → implement · <ground> · <basis>`), never mixing `:` between role and description. Place the disclosure chevron inline immediately after the row label or preview, and size labels to content (`flex: 0 1 auto`) so short text does not push the inline chevron to the right edge.
- **Strict current-agent session boundaries:**
  - Main Chat and External Session timelines display strictly events owned by the root orchestrator plus **direct-child** `Finished` settlements. Never mix child subagents' internal workflow transitions, indented child-step wrappers, role pills on workflow rows, or grandchild events into the parent timeline; each subagent's live workflow stage appears on its right-panel `Activity` card and `SessionHeader`, and its own transitions live in Subagent Detail.
  - Subagent Detail transcripts display the selected subagent's own events plus its **direct children's** `Start`, `Send`, `Stop`, `Wait`, and chronological `Finished` settlement rows (never leaking grandchildren's internal steps or workflows).
- **Uniform delegation, completion, and wait grammar (shared across Main Chat, External Session, and Subagent Detail):**
  - Delegation lifecycle rows use explicit operation verbs and clickable targets following the same left-to-right tone as peer step rows (`Start · <role>`, `Send · <role>`, `Stop · <role>`, and `Finished · <role>` in secondary tone with muted `· <description>`, highlighting the full clickable target uniformly in link blue with underline on hover or focus).
  - Subagent turn settlements appear chronologically as explicit `Finished ·` rows (never silently folded into earlier `Start`/`Send` rows), carrying completion `HH:MM`, icon outcome state (plus plain muted `Stopped` for a stopped settlement), and expandable bounded summary/error details when present.
  - `Wait · <roles>` rows stay visible in **both** Managed Chats and External Sessions (never suppressing routine completed waits), collapse repeated roles (`coder ×2, behavior-assessor`), omit a single target's full launch description from the collapsed row, and expose full target details in tooltips and expandable target chips/responses.

## 6. Information Priority and Truncation Order

When multiple items share a single-line row or compact metadata strip in Web Workbench, allocate horizontal space across four priority tiers so lower-priority text yields cleanly to ellipsis (down to zero width) before higher-priority information is clipped:

1. **Tier 1 (fixed signals; never truncated):** entity icons and status marks, right-aligned operation timing (`duration` + `HH:MM`), inline disclosure chevrons (`›`), compact discrete state/actor markers (for example, role tags such as `coder`, active counts such as `● 1`, outcome text such as `Stopped` on settlement rows or `Timed out`, storage fault tags, and branch-toggle counters). Use `flex: none`.
2. **Tier 2 (structured identity and state transition):** workflow and stage/transition labels (`workflow_id · from → to`, `workflow_id · stage`, `workflow_id · exited`), tool and operation names (`read`, `bash`, `Workflow · Inspect`, `Start · coder`, `Finished · coder`), wait targets (`Wait · coder ×2`), and project folder names in workspace pickers. Use `flex: 0 1 auto; min-width: 0` (`.sf-priority-primary` / `.sf-wf-label` / `.sf-workflow-call-title`) so secondary previews never squeeze them. Inside composite workflow labels (`WorkflowLabel`), truncate the `workflow_id` prefix (`flex: 0 1000 auto`) before the distinguishing stage, transition, or successor target (`flex: 0 1 auto`) without percentage caps.
3. **Tier 3 (contextual qualifiers):** workflow transition grounds rendered as **plain secondary text separated by ` · ` without a bordered pill** (for example, `· User changes scope`, `· Direct implement`) and secondary structural context sharing a single line with Tier 2 and Tier 4. Use `flex: 1000 1 0; min-width: 0; max-width: max-content` (`.sf-priority-context`) so Tier 3 stays full while Tier 4 shrinks and yields cleanly to zero width only after Tier 4 is exhausted.
4. **Tier 4 (free-text previews and secondary descriptions):** workflow `basis` / `reason` excerpts, workflow-call and subagent-call detail previews, parent directory paths in workspace pickers, and standalone thinking previews. Use `flex: 1 1 0; min-width: 0; max-width: max-content` (`.sf-priority-preview`) so previews take only the space left after Tiers 1–3, keep inline disclosure chevrons snug after short text, and compress smoothly to ellipsis before any higher-priority tier loses width.

- **File lists grouped by directory:** keep filenames in the primary text color. Directory headings provide context, so use regular weight and `--sf-text-muted` for their labels and the same muted color for disclosure chevrons in both themes. This distinction applies when files are the primary items (for example, Changes), not when the operator is choosing a directory.
- **Accessibility of truncated content:** every truncatable Tier 2, Tier 3, and Tier 4 element must expose its full untruncated text via a `title` attribute (and expandable row body where applicable) so no information is permanently lost on narrow panels.
- **No ad-hoc percentage caps:** avoid fixed percentage `max-width` caps (such as `24%`, `48%`, or `55%`) on competing single-line items; rely on the shared tier rules and `WorkflowLabel` instead.

## 7. Relationship to Planned Features

- For Web Workbench buttons, panel headers, Top Bar layout toggles, Back/Close transitions, floating stream scroll navigation, and queue/attachment ergonomics, see [`ui-controls-and-navigation.md`](ui-controls-and-navigation.md).
- [`RM21`](../roadmap.md#rm21implemented-web-workbench-unified-visual-interface-rebuild) ([`docs/specs/features/web-workbench-visual-rebuild/`](../specs/features/web-workbench-visual-rebuild/prd.md)) consolidates and implements the unified Web Workbench visual rebuild—reusing the shared timing module, `WorkflowLabel`, priority classes, strict session boundaries, entity icons, delegation/wait/completion grammar, collapsible intermediate step groups, and bounded tool expansion defined here.
