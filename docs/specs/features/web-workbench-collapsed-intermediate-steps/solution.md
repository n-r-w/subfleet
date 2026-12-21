# Technical Solution: Collapsible Intermediate Steps in Web Workbench Timelines

## Problem Statement

See [problem.md](problem.md) and [prd.md](prd.md).

Both Web Workbench timeline surfaces — Subagent Transcript (`web/src/components/TranscriptView.tsx`) and Main Chat Timeline (`web/src/components/History.tsx`) — render every visible reasoning block, succeeded tool call, and read-only Subfleet query as a standalone top-level row. This solution introduces a shared frontend grouping projection and presentation component so contiguous runs of two or more intermediate steps collapse by default into a compact Variant C summary row (tool counts, thought count, latest-thought context peek, duration, and right-aligned end timestamp) without modifying backend storage, Operator APIs, or `subfleet watch`.

## Proposed Solution

Keep all grouping, classification, summary formatting, and group disclosure purely in the Web SPA presentation/state layer via two focused modules shared across `TranscriptView` and `History`:

1. **`web/src/state/stepGroups.ts`** — pure, deterministic grouping projection (`groupIntermediateSteps`) and summary builder (`StepGroupSummary`) parameterized by a surface-specific classifier.
2. **`web/src/components/StepGroup.tsx`** — reusable Variant C collapsible group row header and indented child container styled exclusively with existing `--sf-*` CSS tokens for dark and light theme parity.

```text
TranscriptView:
  visibleTranscriptEntries() -> filtered panels[]
    -> groupIntermediateSteps(panels, classifyTranscriptPanel)
    -> top-level <StepGroup> (nested <Collapse> panels) & <Collapse> anchor panels

History:
  snapshot.history.rows (already deduplicated/filtered by taskHistory.ts)
    -> groupIntermediateSteps(rows, classifyHistoryRow)
    -> <Virtuoso> items of <StepGroup> (nested <ActivityItem> rows) & <ActivityItem> anchors
```

### 1. Shared Grouping Model (`web/src/state/stepGroups.ts`)

Define a single generic projection so grouping boundaries, minimum run length, tool frequency ordering, truncation, duration formatting, and context-peek selection cannot diverge between the two timelines:

```ts
export type StepClassification =
  | { foldable: false; key: string }
  | {
      foldable: true;
      key: string;
      kind: 'thinking' | 'tool';
      toolName?: string;
      thoughtText?: string;
      createdAt?: string;
    };

export interface ToolCount {
  name: string;
  count: number;
}

export interface StepGroupSummary {
  stepCount: number;
  tools: ToolCount[];          // all distinct tools, sorted count desc then first-seen
  visibleTools: ToolCount[];   // first 4 tools
  overflowToolCount: number;   // max(0, tools.length - 4)
  thoughtsCount: number;
  lastThought?: string;        // single-lined raw markdown from latest non-empty thinking step
  firstAt?: string;
  lastAt?: string;
  durationLabel?: string;      // formatted when elapsed >= 1s (e.g. "18s", "1m 05s", "1h 02m")
}

export type TimelineNode<T> =
  | { kind: 'single'; key: string; item: T }
  | { kind: 'group'; key: string; childKeys: string[]; items: T[]; summary: StepGroupSummary };
```

#### Grouping invariants

- **Run threshold (`MIN_GROUP_SIZE = 2`):** Scan items linearly in chronological order, accumulating consecutive `foldable: true` items into a buffer. When a `foldable: false` anchor arrives (or input ends), flush the buffer:
  - `buffer.length === 1` -> emit `{ kind: 'single', key: item.key, item }` (no wrapper).
  - `buffer.length >= 2` -> emit `{ kind: 'group', key: 'group:' + buffer[0].key, childKeys, items, summary }`.
- **Pre-filtered inputs:** Both callers pass already-visible items (after suppressing `hidden: true`, empty `thinking`, detail-less `session_suspended`, `INTERNAL_LIFECYCLE_KINDS`, and nested `caller_session_id` actions). Suppressed records therefore never split a contiguous run.
- **Stable group identity across live appends:** Because the group key is derived from the **first** child's stable key (`group:<firstChildKey>`), appending new thoughts or settled tools to the tail of a group preserves the exact group key, React subtree identity, and user open/closed state.
- **Tool counting and ordering:** Count `kind === 'tool'` items with a `Map<string, number>` (falling back to `'tool'` only if `toolName` is unexpectedly empty), then sort stably by `b.count - a.count` (preserving first-seen insertion order on ties, which ES2019+ `Array.prototype.sort` guarantees). Cap inline display at `MAX_VISIBLE_TOOLS = 4` (`overflowToolCount = tools.length - 4`), retaining the complete `tools` list for the native hover `title` tooltip.
- **Thought counting and context peek:** Increment `thoughtsCount` for each `kind === 'thinking'` item and capture `lastThought = singleLine(thoughtText)` from the latest item with non-empty text. When rendering, pass `lastThought` through existing `thinking()` (`web/src/components/Thinking.tsx`) so inline Markdown (`**bold**`, `` `code` ``) renders consistently without raw HTML or clickable links inside a disclosure button.
- **Duration formatting:** Compute `ms = Date.parse(lastAt) - Date.parse(firstAt)`. When both timestamps parse and `ms >= 1000`, format human-readable elapsed time (`${s}s` under 1 minute, `${m}m ${String(s).padStart(2, '0')}s` under 1 hour, `${h}h ${m}m` at or above 1 hour). When `ms < 1000` or invalid, omit `durationLabel` while still displaying `formatShortTime(lastAt)` on the right timestamp column.

### 2. Surface Classification Rules

Keep a single shared constant set of read-only Subfleet MCP operations in `stepGroups.ts`:

```ts
const FOLDABLE_WORKFLOW_READ_OPS = new Set(['workflow_inspect', 'workflow_find', 'workflow_list']);
const FOLDABLE_SUBAGENT_READ_OPS = new Set(['init', 'subagent_list', 'subagent_status']);
```

#### `TranscriptView` classifier (`classifyTranscriptPanel(panel: TranscriptPanel)`)

| Panel shape | Classification | Summary contribution |
|---|---|---|
| Standalone `row.action` or standalone `row.outcome` (`!panel.entry`) | `foldable: false` (anchor) | — |
| `entry.kind === 'thinking'` (non-empty, already filtered) and `entry.status !== 'failure'` | `foldable: true`, `kind: 'thinking'` | Increments `thoughtsCount`, updates `lastThought` |
| `entry.kind === 'tool'` with `entry.tool_state === 'succeeded'` and `entry.status !== 'failure'` | `foldable: true`, `kind: 'tool'` | `toolName = toolDisplayName(entry.tool_name, entry.tool_server)` |
| `entry.workflow_call` with `op` in `FOLDABLE_WORKFLOW_READ_OPS`, `state === 'succeeded'`, `entry.status !== 'failure'` | `foldable: true`, `kind: 'tool'` | `toolName = entry.workflow_call.op` |
| `entry.subagent` with `op` in `FOLDABLE_SUBAGENT_READ_OPS`, `state === 'succeeded'`, `entry.status !== 'failure'` | `foldable: true`, `kind: 'tool'` | `toolName = entry.subagent.op` |
| `entry.tool_state === 'pending'`, `workflow_call.state === 'pending'`, `subagent.state === 'pending'` | `foldable: false` (pinned live tail) | — |
| Any `failed` tool/Subfleet call, `entry.status === 'failure'`, `prompt`, `answer`, `workflow` lifecycle event, `subagent` mutation/wait (`start`/`send`/`wait`/`stop`), `diagnostic`, `session_started`, visible `session_suspended`, `turn_failed`, `turn_finished_other`, `interrupt_diagnostic`, `lifecycle_failure`, `unknown_event` | `foldable: false` (anchor) | — |

#### `History` classifier (`classifyHistoryRow(row: HistoryRow)`)

| Row shape | Classification | Summary contribution |
|---|---|---|
| `row.action` or `row.workflow` | `foldable: false` (anchor) | — |
| `row.workflow_call` with `op` in `FOLDABLE_WORKFLOW_READ_OPS` and `state === 'succeeded'` and `!row.chat?.tool_failed && !row.chat?.error` | `foldable: true`, `kind: 'tool'` | `toolName = row.workflow_call.op` |
| `row.subagent` with `op` in `FOLDABLE_SUBAGENT_READ_OPS` and `state === 'succeeded'` and `!row.chat?.tool_failed && !row.chat?.error` | `foldable: true`, `kind: 'tool'` | `toolName = row.subagent.op` |
| `row.kind === 'thinking'` (non-empty, already filtered) and `!row.chat?.error && !row.chat?.tool_failed` | `foldable: true`, `kind: 'thinking'` | Increments `thoughtsCount`, updates `lastThought` |
| `row.kind === 'tool_result'` with `!row.workflow_call && !row.subagent && !row.chat?.tool_failed && !row.chat?.error` | `foldable: true`, `kind: 'tool'` | `toolName = toolDisplayName(row.chat?.tool, row.chat?.tool_server)` |
| `row.kind === 'tool_call'` (no `tool_result` folded yet), or `workflow_call.state === 'pending'`, or `subagent.state === 'pending'` | `foldable: false` (pinned live tail) | — |
| Any prompt, answer, failed tool/Subfleet call, `chat.error`, `diagnostic`, `turn_finished`, `session_created`, `submission_failed`, `steering_failed`, `command_*`, or other unknown kind | `foldable: false` (anchor) | — |

*Why `row.kind === 'tool_call'` cleanly matches `TranscriptEntry.tool_state === 'pending'`:* in `web/src/state/taskHistory.ts` (`combine()`), a tool invocation starts with `kind = 'tool_call'` and is overwritten in-place with `kind = 'tool_result'` (sharing key `tool:${attempt_id}:${tool_id}`) once the result arrives. Keeping unsettled `tool_call` rows pinned matches `TranscriptView`'s `tool_state === 'pending'` both during live execution and if a turn is interrupted mid-tool.

### 3. Shared Presentation Component (`web/src/components/StepGroup.tsx`)

Render Variant C consistently on both surfaces:

- **Trigger button:** `<button type="button" className="sf-step-group-header" aria-expanded={open} onClick={onToggle} title={tooltip}>`
  - Left side (`.sf-step-group-left`):
    1. Disclosure chevron rotating `90deg` when expanded, positioned at the exact same horizontal offset as peer rows' disclosure chevrons.
    2. Compact muted stacked-layers SVG icon (14×14, `aria-hidden="true"`).
    3. Monospace summary (`bash (3), read (1), edit (1)` + optional `+N more` + optional `, 5 thoughts`, or `3 thoughts` when tools are empty).
    4. When `!open && summary.lastThought`: muted separator (`—`) + single-line truncated `.sf-step-group-peek` rendered with `thinking(summary.lastThought)`. Hidden cleanly at `@media (max-width: 560px)` so tool counts stay legible on narrow panes.
  - Right side (`.sf-step-group-right`):
    1. Muted `durationLabel` (when present; hidden at `@media (max-width: 560px)`).
    2. Right-aligned `<time>` (`formatShortTime(summary.lastAt)`) aligned on the same tabular-nums column as peer rows.
- **Expanded child container:** `<div className="sf-step-group-children">` indented beneath the chevron axis with `border-left: 2px solid var(--sf-border)`, rendering surface-native child items (`TranscriptView` AntD `<Collapse>` items or `History` `<ActivityItem>` rows) without re-implementing their internals.
- **Theme tokens:** Use only existing CSS variables (`--sf-surface`, `--sf-surface-hover`, `--sf-border`, `--sf-text`, `--sf-text-secondary`, `--sf-text-muted`, `--sf-font-mono`, `--sf-font-sans`) so dark and light themes match automatically.

### 4. `TranscriptView.tsx` Integration

- **Projection:** Compute `nodes = useMemo(() => groupIntermediateSteps(panels, classifyTranscriptPanel), [panels])` immediately after building `panels`.
- **Rendering:**
  - Preserve existing `.sf-transcript-collapse` spacing and per-entry AntD `<Collapse>` styling (`Prompt`, `Answer`, failed tools, workflow rows, verified waits, copy buttons, `data-entry` attributes).
  - Top-level `single` nodes render as AntD `<Collapse>` items (contiguous `single` nodes can share a `<Collapse>` or each node renders cleanly inside the flex column `.sf-transcript-list` with `gap: 2px`), and `group` nodes render `<StepGroup data-entry={node.key}>` whose expanded children render an AntD `<Collapse size="small" destroyOnHidden>` using the exact same `panel()` builder and shared `active`/`handleCollapseChange` state.
  - This preserves all existing entry body formatting, copy buttons, file links, and wait result panels with zero duplication.
- **Disclosure state & persistence:**
  - Reuse `overrides: Record<string, boolean>` in `TranscriptPosition` (`MonitorShell.tsx:110`) for both entry keys (`"42"`, `"action:7"`) and group keys (`"group:42"`). The `group:` prefix guarantees disjoint namespaces.
  - Default expanded state: `overrides[key] ?? (entry?.kind === 'answer' || entry?.kind === 'prompt')` for entries; `overrides[groupKey] ?? false` for groups.
- **`Expand all` / `Collapse all`:**
  - Collect all toggleable keys: `expandableEntryKeys` + `groupKeys`.
  - `allExpanded` is `true` only when every group is open AND every expandable entry is active.
  - `handleToggleAll()` sets all group keys and all expandable entry keys to `!allExpanded`.
  - Keep the toolbar label displaying the total visible entry count (`panels.length`), not the collapsed visual row count, so operators still see true transcript size.
- **Scroll anchoring:** `data-entry` sits on both top-level single panels and `<StepGroup>` wrappers (plus nested child headers when expanded), so existing `positions` scroll restoration across session switches works seamlessly.
- **`RM21` compatibility:** Because grouping (`stepGroups.ts`), group rendering (`StepGroup.tsx`), and `overrides` toggle callbacks are independent of `.sf-transcript-toolbar`, moving `Expand all` / `Collapse all` into a unified stream header under `RM21` requires no changes to the grouping layer.

### 5. `History.tsx`, `TaskActivity.tsx`, and `MonitorShell.tsx` Integration

- **Projection:** Compute `nodes = useMemo(() => groupIntermediateSteps(rows.toArray(), classifyHistoryRow), [rows])` inside `History.tsx`, alongside a lookup map `childToNodeIndex: Map<string, number>` mapping every `itemKey(row)` (whether standalone or inside a group) to its index in `nodes`.
- **Virtuoso binding:**
  - `totalCount={nodes.length}`
  - `computeItemKey={(index) => nodes[index - firstItemIndex]?.key ?? index}`
  - `itemContent` renders either `<ActivityItem>` (for `single` nodes) or `<article data-anchor={node.key}><StepGroup ...>{node.items.map(renderChild)}</StepGroup></article>` (for `group` nodes).
- **Backward pagination (`Earlier activity`) & `firstItemIndex`:**
  - Currently `History.tsx:474` computes `firstItemIndex = 1000000 - (origin ? indices.get(origin, 0) : 0)` using raw `rows` indices.
  - With grouping, replace `indices.get(origin, 0)` with `childToNodeIndex.get(origin) ?? 0`. That way `firstItemIndex` tracks display-node prepends accurately even when newly fetched older rows form new groups or coalesce into the top group.
  - Anchor restoration (`saved?.key`) resolves against both `node.key` and `childToNodeIndex.get(saved.key)` so a saved reading anchor remains valid if pagination merges its row into a group.
- **Fold-state persistence decoupled from `following` scroll map:**
  - `History.tsx:533` deletes `positions.delete(id)` whenever the user scrolls back to the bottom, and `TaskActivity.tsx:151` initializes `following` from `!positions.has(task.id)`.
  - Therefore, **do not** conflate group open state with the presence of a scroll-position record. Keep `historyPositions` strictly for scroll anchoring (or split `HistoryPosition` into `{ scroll?: ..., expandedGroups: Set<string> }`), and store per-task expanded group keys in a separate `Map<string, Set<string>>` owned by `MonitorShell` (cleared only on task deletion/reset).
  - **Pagination coalescing preservation:** When checking whether a group is open, treat `group` as open if `expandedGroups.has(group.key)` OR if `expandedGroups` contains `'group:' + k` for any `k` in `group.childKeys` (and normalize the stored key to `group.key` on toggle/reconcile). If `Earlier activity` prepends older foldable rows onto an already-expanded top group, its open state is preserved automatically.
- **Auto-follow and live updates:**
  - Keep `tailKey` in `History.tsx` dependent on `lastRow`'s `itemKey`, `kind`, `chat?.text?.length`, `workflow_call?.state`, `subagent?.state`, and `pendingMessage`.
  - When a live `thinking` delta streams into the tail group, `tailKey` changes and `followTail()` keeps the bottom pinned while the collapsed group's context peek updates smoothly.
  - When a `pending` `tool_call` finishes as `tool_result` and folds into the preceding group, `nodes.length` decreases by 1 and total scroll height shrinks; existing `History.tsx:530` (`layoutShrank = max < prev.max - 2`) already prevents shrinking height from falsely canceling `following`.

### 6. Testing and Visual Verification Strategy

- **Pure unit tests (`web/src/state/stepGroups.test.ts`):**
  - Run boundary formation (`N = 0`, `N = 1` ungrouped, `N >= 2` grouped, alternating anchors and runs).
  - Classification of all `TranscriptEntryKind` and `HistoryRow` shapes, including read-only vs. mutating Subfleet calls, failed calls, and `pending` tools.
  - Tool frequency ordering (descending count, first-seen tie-breaker), foreign MCP `server/tool` naming, truncation at >4 distinct tools, thoughts-only and tools-only summaries, duration formatting edge cases (`< 1s`, seconds, minutes+seconds, hours+minutes), and stable `group:<firstChildKey>` identity on tail appends.
- **Component tests (`web/src/components/TranscriptView.test.tsx`, `web/src/components/History.test.tsx`):**
  - `SCN.01`–`SCN.08`: default collapse of runs, pinned anchors (`Prompt`, `Answer`, failed tools, workflow mutations, delegations, pending tools), nested expansion, `Expand all` / `Collapse all` in `TranscriptView`, live `tool_call` -> `tool_result` folding without losing auto-follow, Virtuoso scroll persistence, and `Earlier activity` pagination coalescing in `History`.
- **Visual verification:**
  - Render both timelines in a real browser against a local build (`task build-web`) in both dark and light themes at desktop and narrow widths to verify chevron/timestamp alignment, truncation, hover states, expanded guide rail, and contrast.

## Performance and Resource Considerations

- **Runtime complexity:** `groupIntermediateSteps` executes a single $O(N)$ pass memoized on `panels` (`TranscriptView`) and `rows` (`History`), where $N$ is typically tens to a few hundred visible entries per page/session (sub-millisecond).
- **DOM & virtualization improvement:** In typical multi-step coding sessions, collapsing intermediate runs reduces rendered DOM nodes in `TranscriptView` (non-virtualized) and measured item count in `History` (`Virtuoso`) by 3×–10× while groups remain collapsed.
- **Memory:** Per-task and per-session fold maps store only explicitly toggled group keys (typically a handful of strings per tab session).

## Rollout and Data Migration

No database migrations, backend changes, or API contract changes are required. The change ships inside the embedded SPA bundle built via `task build-web` and takes effect immediately on browser reload with full backward/forward compatibility with existing durable SQLite event histories.

## Security Considerations

No impact on authentication, access control, trust boundaries, or secret visibility:
- Collapsed context peeks reuse `thinking()` (`web/src/components/Thinking.tsx`), which parses inline Markdown into React elements without raw HTML injection or clickable links inside disclosure triggers.
- Folded read-only Subfleet calls continue using existing sanitized `SubagentCallBody` / `WorkflowCallBody` renderers (`orchestrator_token`, `run_id`, and `revision` remain omitted from human-facing UI).

## Overengineering and Overspecification Considerations

- **Justified shared module (`stepGroups.ts` + `StepGroup.tsx`):** Extracting one small pure grouper and one presentation component avoids duplicating run-boundary logic, read-only Subfleet classification, frequency sorting, duration formatting, and Variant C styling across `TranscriptView` and `History`, directly reducing drift risk across the two Web UI timelines.
- **Deliberately omitted complexity:**
  - No server-side grouping or new API fields (grouping is strictly a human UI presentation concern; durable APIs and `subfleet watch` remain untouched).
  - No user-configurable grouping rules, filter drawers, or new `History` toolbar chrome (aligned with `RM21`).
  - No forced lifting of individual inner `<details>` open state in `History` beyond group open state unless needed during implementation.
- **Left to implementer judgment:** Exact CSS class names and stylesheet placement (`styles.css` vs. `workbench.css`), whether the stacked-layers icon lives inside `EntityIcon.tsx` or locally in `StepGroup.tsx`, and whether `History` stores expanded group keys in a sibling `Map` or a nested field on `HistoryPositions` (provided scrolling to bottom never clears expanded groups and never breaks `following` detection).

## Open Questions

None.

## References

- [Problem Statement](problem.md) — observed timeline clutter and scope boundaries
- [PRD](prd.md) — functional/non-functional requirements and critical scenarios
- [Glossary](terms.md) — feature-specific terms
- [UI Mockup](mockup.html) — conceptual interactive Variant C mockup across both timelines and themes
- `web/src/components/TranscriptView.tsx` — subagent transcript component and `TranscriptPosition`
- `web/src/components/History.tsx` — virtualized task timeline, `HistoryPositions`, and auto-follow mechanics
- `web/src/state/taskHistory.ts` — client-side activity projection and `tool_call` / `tool_result` folding
- `web/src/components/TaskActivity.tsx` and `web/src/components/MonitorShell.tsx` — timeline state ownership and `following` initialization
- `web/src/components/Thinking.tsx` and `web/src/utils/format.ts` — inline thinking formatting, `toolDisplayName`, and time formatting helpers
- `docs/roadmap.md` (`RM21`, `RM22`) — compatibility with planned stream header unification
