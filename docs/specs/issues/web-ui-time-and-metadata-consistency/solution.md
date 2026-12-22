# Technical Solution: Consistent Date, Time, Duration, Card Layout, and Subagent Header Metadata (ISS.43)

## Problem Statement

See [problem.md](problem.md) and [prd.md](prd.md).

- Left Chats cards and right Subagents cards diverge in timing placement, indentation, hover visibility, and elapsed duration presence.
- Subagent Detail header repeats self-evident prefixes (`Backend`, `Model`, `Dir`, `Created`, `Duration`) and renders `Parent` as a plain text label.
- Dates, times, and durations are formatted inconsistently across Web Workbench and `subfleet watch`, depend on browser locale, mix `HH:MM:SS` with `Dec 21, HH:MM` in the same column, format hours with a space (`1h 12m`), and omit execution duration on tool calls and delegation waits.

## Proposed Solution

Centralize all human-facing date, time, and duration formatting into one locale-independent module per UI surface (`web/src/utils/time.ts` for Web Workbench and `internal/controller/watch/render/time.go` for `subfleet watch`), expose already-persisted entity and operation timestamps through the existing Web Monitor TypeSpec/OpenAPI contract without database migrations, and update card, header, timeline, and transcript components to follow the two canonical compositions defined in [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md).

### 1. Canonical Timing Module and Enforcement Guard (Web UI)

Create `web/src/utils/time.ts` as the sole owner of human-facing date, time, and duration formatting in `web/src/`, replacing `formatTimestamp`, `formatShortTime`, and `formatElapsed` in `web/src/utils/format.ts` (update all callers directly per project no-backwards-compatibility policy).

```ts
// Fixed English month abbreviations guarantee locale-independent rendering across browsers.
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'] as const;

const pad2 = (n: number) => String(n).padStart(2, '0');

export function formatDate(iso?: string): string;          // "Dec 21"
export function formatTime(iso?: string): string;          // "01:21"
export function formatDateTime(iso?: string): string;      // "Dec 21, 01:21"
export function formatFullDateTime(iso?: string): string;  // "Dec 21, 01:21:38" (tooltips)
export function formatDuration(ms: number): string;        // "0s", "10s", "4m", "1h:00m", "5h:10m"
export function formatEntityTiming(iso?: string, durationMs?: number): string;
// -> "Dec 21, 01:21, 4m" when durationMs is finite, otherwise "Dec 21, 01:21"
```

- **Local-time extraction without `toLocaleString`:** Construct `new Date(iso)` once, validate `!Number.isNaN(date.getTime())`, and read `date.getMonth()`, `date.getDate()`, `date.getHours()`, `date.getMinutes()`, `date.getSeconds()`. This is deterministic in every browser and `jsdom` locale (`en-US`, `ru-RU`, `de-DE`), eliminates locale formatting overhead on virtualized lists, and guarantees `Dec 5` / `Dec 21` and 24-hour `00:00`-`23:59`.
- **Duration rules (`formatDuration`):**
  - Clamp negative values to `0` (`const seconds = Math.max(0, Math.floor(ms / 1000))`).
  - `seconds < 60` -> `${seconds}s` (`0s`, `1s`, `10s`, `59s`).
  - `minutes < 60` -> `${minutes}m` (`1m`, `4m`, `59m`).
  - `minutes >= 60` -> `${Math.floor(minutes / 60)}h:${pad2(minutes % 60)}m` (`1h:00m`, `5h:05m`, `5h:10m`).
  - All existing `formatElapsed` consumers (`SessionsPane`, `SessionHeader`, `Delegation`, `WaitDetails`, `SubagentCallBody`) switch to `formatDuration` so wait timeouts (`Timeout 1h:30m`), subagent durations, chat durations, and tool durations share one formatter.
- **Shared live-clock hook (`useLiveNow`):** Extract the existing 1-second ticking interval (currently duplicated in `SessionsPane.tsx` and `SessionHeader.tsx`) into one small hook `useLiveNow(active: boolean)` in `web/src/state/useLiveNow.ts` (or colocated with `TimingMeta`), reused by `Chats.tsx`, `SessionsPane.tsx`, `SessionHeader.tsx`, and live pending tool/wait rows so inactive views mount zero timers.
- **Shared presentation components (`web/src/components/Timing.tsx`):**
  - `<EntityTiming createdAt={...} latestActivityAt={...} active={...} now={...} />`: renders `<time dateTime={stamp} title={formatFullDateTime(stamp)}>{formatDateTime(stamp)}</time>` plus `, ${formatDuration(elapsed)}` when `createdAt` is valid.
    - Note on which timestamp displays on cards vs detail header:
      - Navigation cards (`Chats.tsx`, `SessionsPane.tsx`) display `latest_activity_at` (matching their sort order and current card behavior) together with elapsed duration `(active ? now : latest_activity_at) - created_at`.
      - Subagent Detail header (`SessionHeader.tsx`) displays `created_at` (matching its current creation-time semantics) together with elapsed duration `(active ? now : latest_activity_at) - created_at`.
  - `<OperationTiming timestamp={...} completedAt={...} pending={...} now={...} showTitle={...} leading={...} />`: renders optional leading inline control (such as `<CopyButton />`), optional right-aligned duration span (`<span className="sf-op-duration">10s</span>`), and fixed-width right-aligned `<time className="sf-op-time" title={formatFullDateTime(timestamp)}>{formatTime(timestamp)}</time>`.
- **Automated drift guard (`web/src/utils/time.test.ts`):** Add a Vitest guard test that scans all non-test `.ts`/`.tsx` files under `web/src/` (excluding `web/src/utils/time.ts`) and fails on any `.toLocaleString(`, `.toLocaleDateString(`, or `.toLocaleTimeString(` call.

### 2. Backend and OpenAPI Additions (Zero Database Migration)

All timestamps needed for chat duration and tool/wait execution duration are already stored in SQLite (`sessions.created_at_ms`, `session_events.created_at_ms`, and `session_activity.created_at_ms`). Update `api/operator/main.tsp` and regenerate server/client types via `task generate` and `npm --prefix web run generate:api`:

1. **Chat creation timestamp (`WebTask.created_at`):**
   - Add `created_at: utcDateTime;` to `model WebTask` in `api/operator/main.tsp`.
   - Add `CreatedAt time.Time` to `internal/controller/web/task_types.go` (`Task`) and map `row.CreatedAt` (already loaded in `internal/usecase/webmonitor/interfaces.go:105`) in `internal/usecase/webmonitor/tasks.go` and `internal/controller/web/tasks.go`.
2. **Subagent transcript tool completion timestamp (`TranscriptEntry.completed_at`):**
   - Add `completed_at?: utcDateTime;` to `model TranscriptEntry` in `api/operator/main.tsp`.
   - Add `CompletedAt mo.Option[time.Time]` to `internal/usecase/transcript/types.go` (`Entry`) and `internal/controller/web/types.go`.
   - In `internal/usecase/transcript/tool.go` (`projectTool`), when `settled` is true, record `entry.CompletedAt = mo.Some(ev.CreatedAt)` for initial results with an observed start; on `update == true`, guard assignment with `entry.ToolState == ToolPending || entry.CompletedAt.IsSome()` (checked before mutating `entry.ToolState`) so orphan `tool_result` corrections never fabricate a result-to-result duration.
3. **Managed chat timeline tool completion timestamp (`WebTaskActivity.completed_at`):**
   - Add `completed_at?: utcDateTime;` to `model WebTaskActivity` in `api/operator/main.tsp`.
   - Resolve pairing in SQL inside `taskSlice` (`internal/repository/inspection/task_activity.go`) so snapshots, `limit=1` pagination, and SSE stay consistent for both regular tools and Subfleet calls:
     - Update `nativeStartJoin` (`internal/repository/inspection/task_attempts.go`) by removing the missing-field skip guard and adding `AND s.id < m.id` so every settled native `tool_result` locates its preceding `tool_call` within the same attempt.
     - Join `started_act` on `session_activity(managed_event)` and `call_start` on `session_activity(call_id)` (`phase='tool_call'`) for failed non-verified workflow journal `tool_result` rows; `taskActivityTiming` sets `item.CreatedAt` to the call start and `item.CompletedAt` to the result time when paired, and omits `CompletedAt` for orphan results.
   - Wire `CompletedAt` through `internal/usecase/webmonitor/interfaces.go`, `file_links.go`, `internal/controller/web/task_types.go`, and `tasks.go`.
   - In `web/src/state/taskHistory.ts` (`combine` and `appendActivity`), when live SSE merges an arriving `tool_result` onto a cached `tool_call`, preserve `created_at` and record `completed_at` without fabricating `completed_at` on non-result updates.
4. **Delegation action return timestamp (`WebAction.returned_at`):**
   - Add `returned_at?: utcDateTime;` to `model WebAction` in `api/operator/main.tsp`.
   - Add `ReturnedAt mo.Option[time.Time]` to `internal/domain/delegation/action.go` (`Action`), select `r.created_at_ms` from the existing `phase = 'tool_result'` join `r` in `readActions` (`internal/repository/inspection/actions.go`), and clear `action.ReturnedAt = mo.None[time.Time]()` inside `actionAt` whenever `action.Returned.OrEmpty() > cursor` so coalesced SSE `tool_call` frames never leak `returned_at`.
   - Map `ReturnedAt` in `internal/controller/web/activity.go` (`mapActionValue`) onto `WebAction.returned_at`.
   - In `Delegation.tsx`, display execution duration on `subagent_wait` (freezing on `action.returned_at`) and on pending RPCs only, rather than driving duration or ticking from `iconCallState === 'pending'`.

### 3. Left and Right Navigation Card Parity (`Chats.tsx`, `SessionsPane.tsx`, `styles.css`)

- **`Chats.tsx`:**
  - Remove `<time>` from the top `.sf-row` of `Card`, freeing the full top row for the entity icon, title, and optional outcome dot.
  - Add a dedicated bottom timing row `<div className="sf-card-time">` indented identically to `.sf-card-meta` (`padding-inline-start: 20px`), rendering `<EntityTiming createdAt={task.created_at} latestActivityAt={task.latest_activity_at} active={isActiveChat} now={now} />` (`Dec 22, 01:23, 5m`).
  - Remove the CSS rules in `web/src/styles.css` (lines 364-393) that hid `.sf-row time` on `:hover`, `:focus-within`, and `@media (hover: none)`. Keep `.sf-card-actions` (`...`) anchored in the top-right corner of the card; it no longer collides with the timestamp.
  - Tick `now` in `Chats` via `useLiveNow(hasActiveChat)` only when at least one visible chat card in `renderedSections` is active (`!task.archived && !(task.kind === 'managed' && stopped) && (task.status === 'working' || task.waiting || task.active_count > 0)`).
- **`SessionsPane.tsx`:**
  - Move the active workflow badge (`.sf-session-stage`) inline inside `.sf-session-meta` (matching `Chats.tsx`) with single-line ellipsis truncation (preserving full `title` tooltip) so workflow activation and exit do not shift vertical card height.
  - Scope right-card indentation to `.sf-session-card > .sf-session-meta, .sf-session-card > .sf-item-path, .sf-card-time` so inline workflow badges are never double-indented and both left and right panels align metadata strictly beneath the title text.
  - Replace the split left/right `.sf-session-time` flex row (`01:21:45` left, `1m` right) with the same `.sf-card-time` bottom row rendering `<EntityTiming createdAt={session.created_at} latestActivityAt={session.latest_activity_at} active={running} now={now} />` (`Dec 22, 01:21, 1m`, `Dec 21, 18:35, 5h:10m`).
  - Reuse `useLiveNow(active)` instead of inline `setInterval`.

### 4. Compact Subagent Detail Header, Parent Chip, and Unified Active Dot (`SessionHeader.tsx`, `EntityIcon.tsx`, `styles.css`, `workbench.css`)

- **`EntityIcon.tsx`:**
  - Add the `parent` (`corner-left-up`) shape for clickable parent navigation chips.
  - Replace the spinning corner arc in `callStateBadges.pending` with a solid 6px pulsing blue dot (`r="4.5"` plus halo `r="5.1"`, centered at `(18.5, 18.5)`, knockout mask `r="5.8"`, `overflow: visible`) matching `.sf-running::before` and respecting `prefers-reduced-motion`.
- **`SessionHeader.tsx`:**
  - Keep `<SessionStatus session={session} />`, `<Tag color="purple">{session.agent}</Tag>`, and the active workflow tag ahead of the factual metadata strip.
  - Replace the `Parent` chip (`<span className="sf-meta-key">Parent</span>` + plain link) with a compact clickable `<button type="button" className="sf-parent-chip" title={...}>` containing a 12px `corner-left-up` SVG icon (added to `EntityIcon.tsx` or a dedicated inline icon helper matching existing `strokeWidth` and `currentColor` conventions) and `{parentLabel || 'Parent session'}`. When `onSelectSession` is absent, render a non-interactive `<span className="sf-parent-chip">` with the same icon.
  - Remove `Backend`, `Model`, `Dir`, `Created`, and `Duration` `.sf-meta-key` labels and `.sf-meta-chip` wrappers. Render factual metadata as one compact `.sf-detail-facts` strip with ` · ` separators matching `TaskHeader.tsx`:
    - Optional non-orchestrator `session.initiator` (when present and `!== 'orchestrator'`, included with `title="Initiator"` if distinct from backend)
    - `session.backend`
    - `modelDisplay` (`[session.model, session.thinking].filter(Boolean).join(' · ')`, omitted when empty)
    - Abbreviated working directory (`abbreviateHomePath(path, homePath)` with full `title={path}`)
    - `<EntityTiming createdAt={session.created_at} latestActivityAt={session.latest_activity_at} active={isActiveStatus(session.status)} displayAt="created" />` (`Dec 22, 01:21, 3m`, with full `title="Dec 22, 01:21:38"`).
  - Delete unused CSS rules (`.sf-meta-key`, `.sf-meta-chip`, `.sf-meta-chip-cwd`, `.sf-detail-dates`) once no callers remain.

### 5. Aligned Operation Rows (`History.tsx`, `Delegation.tsx`, `TranscriptView.tsx`, `workbench.css`, `styles.css`)

- Replace direct `formatShortTime` / `formatTimestamp` `<time>` markup across `History.tsx`, `Delegation.tsx`, and `TranscriptView.tsx` with `<OperationTiming />`.
- CSS layout for `.sf-op-timing`:
  - `display: inline-flex; align-items: center; gap: 8px; margin-inline-start: auto; flex: none; font-family: var(--sf-font-mono); font-size: 11px; font-variant-numeric: tabular-nums; white-space: nowrap;`
  - `.sf-op-time`: `width: 5ch; text-align: end; color: var(--sf-text-muted);` (always pinned to the right edge at exact `HH:MM` width).
  - `.sf-op-duration`: `color: var(--sf-text-secondary); text-align: end;` placed directly to the left of `.sf-op-time`.
  - Optional `<CopyButton />` sits to the left of `.sf-op-duration` (or directly left of `.sf-op-time` on prompts/answers), keeping `.sf-op-time` identically aligned across prompts, answers, tool calls, waits, and instantaneous workflow/lifecycle events.
- Pending operation live ticking:
  - In `History.tsx` and `TranscriptView.tsx`, check whether any rendered tool or wait row is currently pending (`tool_state === 'pending'`, `kind === 'tool_call'` without `completed_at`, or `action` without `returned_at`). Only when true, subscribe to `useLiveNow(hasPending)` so active tools/waits tick live (`0s`, `1s`, ..., `1m`) and freeze when settled.

### 6. `subfleet watch` TUI Unification (Omitted)

- Intentionally omitted by user decision because `subfleet watch` is scheduled for removal in [`RM27`](../../../roadmap.md#rm27planned-remove-subfleet-watch-sfw-terminal-monitor). No changes were made under `internal/controller/watch/`.

### 7. Planned-Feature Compatibility (`RM21`, `RM22`)

- `RM22` (`docs/specs/features/web-workbench-collapsed-intermediate-steps/solution.md`) previously described a local elapsed formatter (`4m 05s` / `1h 12m`). Implementation of `RM22` must instead import `formatDuration` and `<OperationTiming />` from `web/src/utils/time.ts` / `web/src/components/Timing.tsx`, yielding `10s`, `4m`, `5h:10m` positioned to the left of fixed right-aligned `HH:MM`.
- `RM21` unified stream headers preserve the compact `SessionHeader` factual strip and `corner-left-up` parent chip specified here.

## Performance and Resource Considerations

- Replacing `Date.prototype.toLocaleString` / `toLocaleTimeString` with direct `Date` getter formatting removes per-row `Intl.DateTimeFormat` lookup cost during virtualized scrolling in large timelines and transcripts.
- `useLiveNow` mounts a 1-second interval only while at least one visible entity or pending operation is active; idle views incur zero background timer wakeups.
- Backend timestamp fields (`created_at`, `completed_at`, `returned_at`) are already present in existing SQLite query rows or attempt scans, adding negligible CPU and payload overhead (one optional RFC3339 string on settled tool/wait rows and task cards).

## Rollout and Data Migration

- No SQLite schema migration is required; all underlying `created_at_ms` columns already exist in `sessions`, `session_events`, and `session_activity`.
- Update `api/operator/main.tsp`, run `task generate` and `npm --prefix web run generate:api`, and rebuild the embedded web bundle via `task build-web` (`task check` runs this automatically).
- Historical records already persisted in SQLite immediately gain chat durations and settled tool/wait durations on read without backfill.

## Security Considerations

- No impact on authentication, authorization, file grants, or trust boundaries. Only non-sensitive timestamps already owned by the local operator are exposed.

## Overengineering and Overspecification Considerations

- **Justified additions:**
  - Exposing `WebTask.created_at`, `TranscriptEntry.completed_at`, `WebTaskActivity.completed_at`, and `WebAction.returned_at` is the minimal contract addition required to compute chat and tool/wait durations authoritatively across page reloads and pagination without client-only clock drift.
  - A ~15-line Vitest drift guard forbidding `toLocale*` calls outside `web/src/utils/time.ts` has near-zero maintenance cost and directly prevents the recurring formatting divergence documented in `PRM.03`.
- **Left to the implementer:**
  - Exact CSS class names and subtle color/border opacity values for `.sf-parent-chip` and `.sf-op-duration` in dark and light themes (preserving visual parity with [mockup.html](mockup.html)).
  - Whether `useLiveNow` lives in `web/src/state/useLiveNow.ts` or inside `web/src/components/Timing.tsx`.
  - Exact helper factoring inside `internal/usecase/webmonitor/task_projection.go` for pairing `tool_call` and `tool_result` timestamps across paginated windows.

## Open Questions

None.

## References

- [Problem Statement](problem.md) - Observed inconsistencies, code evidence, and boundaries.
- [Requirements (PRD)](prd.md) - Approved functional/non-functional requirements and critical scenarios.
- [Conceptual Mockup](mockup.html) - Visual reference for dark/light cards, aligned operation rows, and subagent header with parent chip.
- [UI Date, Time, Duration, and Entity Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md) - Project-wide formatting and layout standard.
- `api/operator/main.tsp` - TypeSpec contract for `WebTask`, `WebAction`, `WebTaskActivity`, and `TranscriptEntry`.
- `web/src/utils/format.ts`, `web/src/components/Chats.tsx`, `web/src/components/SessionsPane.tsx`, `web/src/components/SessionHeader.tsx`, `web/src/components/History.tsx`, `web/src/components/Delegation.tsx`, `web/src/components/TranscriptView.tsx` - Affected Web Workbench modules.
- `internal/controller/watch/render/` - Affected `subfleet watch` TUI renderers.
