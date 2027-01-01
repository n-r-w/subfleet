# Analysis Results: Underfilled Chat and Subagent Views on Open

This analysis was conducted to determine why opening a Main Chat or Subagent Detail view in Web Workbench intermittently renders only a few rows at the top of the viewport with blank space below, why reopening the same conversation fixes the view, and which code changes address all verified causes cleanly.

## Scope

- **In scope:** Client scroll and automatic underfill controller (`useStreamScroll.ts`), disjoint tail replacement in Main Chat (`useTask.ts`, `taskWindow.ts`) and Subagent Detail (`useSessionDetail.ts`, `sessionCache.ts`), and server-side history page density budgeting (`session_page.go`, `task_window.go`, `summary.go`).
- **Out of scope:** Visual redesign of step groups or the history scrollbar, cold-load startup bundle policy, and manual scrolling behavior beyond bounded underfill recovery.

## Key definitions and abbreviations

- **Underfill backfill:** Automatic loading of adjacent pages by `useStreamScroll` when the loaded window fits inside the viewport (`scrollHeight <= clientHeight`) and more history exists in the current navigation direction.
- **`placementResetGen`:** Monotonic counter on `TaskState` and `SessionDetailCache` incremented when a live tail refresh replaces the loaded window across a disjoint gap while following, causing `<Virtuoso>` to remount at `LAST`.
- **Density credit (`maxFoldedRunCredit`):** Server-side pagination discount that counts consecutive foldable intermediate steps at reduced display cost (bounded by `maxSummaryRawRows`) so a single page covers enough content to fill a viewport.

## Executive Summary

Three verified defects produce the underfilled-on-first-open / filled-on-second-open symptom:

1. **Primary defect (`placementResetGen` disables underfill):** On any disjoint tail replacement while following, [useStreamScroll.ts](../../../../web/src/components/stream/useStreamScroll.ts#L229-L239) sets `budget.current = 0` permanently for the replacement mount (and leaves `direction.current` and `historyScale.current` stale). Because only a single tail page is loaded into the fresh `<Virtuoso>` mount, zero older pages are backfilled when that page collapses below viewport height. Reopening the conversation mounts fresh with `reset.current === placementResetGen` and `budget.current = UNDERFILL_CAP` (`2`), immediately loading older history.
2. **Secondary defect (underfill stall after fenced or raced `pending` reads):** [useStreamScroll.ts](../../../../web/src/components/stream/useStreamScroll.ts#L449-L450) decrements `budget.current` before confirming whether `loadOlder` changed the window, and `run()`'s `finally` ([useStreamScroll.ts](../../../../web/src/components/stream/useStreamScroll.ts#L526)) calls `schedule()` with `layout = false`, which exits early at the `!layout` guard ([L436](../../../../web/src/components/stream/useStreamScroll.ts#L436)) and stalls further backfill if a concurrent `windowGen` fence discarded the page or a layout frame fired before `pending.current` cleared.
3. **Secondary defect (missing server-side density budgeting for Subagent Detail):** Unlike Main Chat ([task_window.go](../../../../internal/usecase/webmonitor/task_window.go#L373-L402)), Subagent Detail ([session_page.go](../../../../internal/usecase/webmonitor/session_page.go#L143-L171)) caps every page at strictly 50 visible entries with no folded-step credit. With `UNDERFILL_CAP = 2`, even a cold open caps at 150 entries (which collapse to ~5-10 short rows on long subagent turns), leaving the screen mostly empty until a second visit resets `budget.current = 2` on top of the retained cache.

**Impact:** MEDIUM (broken initial reading experience on active chats and subagents; workaround is bouncing out and back in).

**Recommended next step:** Implement `OPT.02` (fix `useStreamScroll.ts` placement reset and `pending` scheduling, and add bounded folded-step density budgeting to `session_page.go` / `summary.go` matching `task_window.go`).

## Background and Context

Both Main Chat (`History.tsx`) and Subagent Detail (`TranscriptView.tsx`) share `useStreamScroll` for virtualization, auto-follow, custom history scrollbar modeling, and bounded underfill (`UNDERFILL_CAP = 2`). RM63 (`67b005fe`, [solution.md](../../features/web-workbench-chat-performance/solution.md#L430)) introduced `placementResetGen` for clean single-pass bottom placement after disjoint reconnects and added server-side display-density budgeting (`maxFoldedRunCredit = 60`, `maxSummaryRawRows = 250`) to Main Chat pagination (`task_window.go`).

## Method and Data Sources

- **Incident inspection:** Inspected the captured screenshot of an active `coder` subagent session showing 5 rendered rows at the top, blank space below, and the rendered custom scrollbar thumb.
- **Code inspection:** Read [useStreamScroll.ts](../../../../web/src/components/stream/useStreamScroll.ts), [useStreamIndex.ts](../../../../web/src/components/stream/useStreamIndex.ts), [HistoryScrollbar.tsx](../../../../web/src/components/stream/HistoryScrollbar.tsx), [TranscriptView.tsx](../../../../web/src/components/transcript/TranscriptView.tsx), [History.tsx](../../../../web/src/components/transcript/History.tsx), [useSessionDetail.ts](../../../../web/src/state/useSessionDetail.ts), [sessionCache.ts](../../../../web/src/state/sessionCache.ts), [useTask.ts](../../../../web/src/state/useTask.ts), [taskWindow.ts](../../../../web/src/state/taskWindow.ts), [useWebStream.ts](../../../../web/src/state/useWebStream.ts), [session_page.go](../../../../internal/usecase/webmonitor/session_page.go), [task_window.go](../../../../internal/usecase/webmonitor/task_window.go), [summary.go](../../../../internal/usecase/webmonitor/summary.go), and [handlers.go](../../../../internal/controller/web/handlers.go).
- **Limitations:** Analysis is based on source inspection and the incident screenshot; no live Chromium reproduction was executed yet.

## Observations

- **Screenshot evidence (active `coder` subagent):**
  - The 5 visible rows contain `31 + 1 + 6 + 1 + 17 = 56` visible entries, ending with a live pending step (`1m` spinner).
  - `HistoryScrollbar` is visible with its thumb pinned to the bottom (`progress = 1`) and stretched to near-full height (`calc(100% - 8px)`), with neither floating jump button (`↑` / `↓`) visible.
- **Scrollbar visibility and scale calculation ([useStreamScroll.ts](../../../../web/src/components/stream/useStreamScroll.ts#L306-L339)):**
  - The scrollbar renders only when `before || after || max > 1` (`L328`). With 5 short rows (`max === 0`) and `after === false`, a visible scrollbar proves `before === true`.
  - `pixelsPerRank` is sampled as `list.offsetHeight / position.within` (`L311`). With ~150 px height across 56+ ranks, `estimatedHeight = total * pixelsPerRank` stays below `clientHeight` (~1000 px), yielding `share = 1` (clamped by CSS to `calc(100% - 8px)`).
- **Disjoint tail replacement in `useStreamScroll` ([useStreamScroll.ts](../../../../web/src/components/stream/useStreamScroll.ts#L223-L239)):**
  - Initial mount sets `budget.current = UNDERFILL_CAP` (`2`) and `direction.current = pages.after ? 'newer' : 'older'`.
  - When `reset.current !== placementResetGen`, lines `229-239` set `following.current = true` and `budget.current = 0`, and do not reset `direction.current` or `historyScale.current`.
- **Disjoint tail triggers:**
  - Subagent Detail: [reconcileSessionTail](../../../../web/src/state/sessionCache.ts#L166-L228) increments `placementResetGen` (`L217`) whenever a live refresh (`useRefreshSessionDetail`, [useSessionDetail.ts](../../../../web/src/state/useSessionDetail.ts#L399-L428)) fetches a tail page whose first cursor exceeds the cached tail cursor while following.
  - Main Chat: [attachTask](../../../../web/src/state/taskWindow.ts#L365-L406) increments `placementResetGen` (`L386`) whenever `useTask` ([useTask.ts](../../../../web/src/state/useTask.ts#L420-L427)) replaces a cached window on `task_reset` (>200 eligible rows) or an unbridgeable reconnect gap while following.
  - Both queries use `staleTime: Infinity`, so revisiting a previously opened chat mounts immediately from stale cache (`placementResetGen = N`) before the live refresh/reset bumps `placementResetGen` to `N + 1`.
- **Underfill scheduling and `run()` cleanup ([useStreamScroll.ts](../../../../web/src/components/stream/useStreamScroll.ts#L435-L451), [L505-L528](../../../../web/src/components/stream/useStreamScroll.ts#L505-L528)):**
  - Line `449` decrements `budget.current -= 1` unconditionally before calling `continueAtRef.current(direction.current, false)`.
  - Both `useSessionDetail` ([L217-L226](../../../../web/src/state/useSessionDetail.ts#L217-L226)) and `useTask` ([L538-L548](../../../../web/src/state/useTask.ts#L538-L548)) silently discard an older page read (`return` without mutating cache) if `windowGen` or the leading cursor changed while in flight.
  - In `run()`'s `finally` (`L526`), `if (!replaced) schedule()` schedules a frame with `layout = false`, whereas line `436` gates underfill on `if (!layout || ...) return`.
- **Backend page sizing:**
  - Default page limit is `defaultSessionsLimit = 50` ([handlers.go](../../../../internal/controller/web/handlers.go#L13)).
  - Main Chat ([task_window.go](../../../../internal/usecase/webmonitor/task_window.go#L17-L20), [L373-L402](../../../../internal/usecase/webmonitor/task_window.go#L373-L402)) applies `taskDensity` (`maxFoldedRunCredit = 60`, `foldableTaskStep` in [summary.go](../../../../internal/usecase/webmonitor/summary.go#L33-L41)) capped at `maxSummaryRawRows = 250`. Because `include()` ([L289](../../../../internal/usecase/webmonitor/task_window.go#L289)) caps raw source rows, a single streaming answer or thinking block spanning ~150-250 raw deltas can still occupy an entire page.
  - Subagent Detail ([session_page.go](../../../../internal/usecase/webmonitor/session_page.go#L143-L171)) counts visible rows strictly (`c.count >= c.limit`) with no folded-step density credit. Its `seek()` path ([L119-L128](../../../../internal/usecase/webmonitor/session_page.go#L119-L128)) re-joins the two halves by calling `selectRows(first-1, count, Forward)`.

## Analysis and Interpretations

- **The screenshot directly matches `placementResetGen` zeroing `budget.current`, not merely `UNDERFILL_CAP = 2` exhaustion.**
  - Evidence: Every `GetSessionDetail` page returns at least 50 visible rows when `has_before` is true (`session_page.go:155-162`). Even one successful `loadOlder()` call would produce >= 100 visible entries; two calls would produce >= 150. Seeing 56 visible entries (~1 page + live tail) with `has_before === true` and `max === 0` proves automatic underfill ran zero times.
- **`budget.current = 0` on `placementResetGen` was an overly broad guard meant to retire stale old-mount underfill triggers, and it directly causes the "empty on first open, full on second open" cycle in both Main Chat and Subagent Detail.**
  - Evidence: On revisit after a burst, the stale cached mount increments `placementResetGen`, forcing `budget.current = 0` on the replacement `<Virtuoso>` mount (which has only 1 tail page). Leaving and reopening mounts fresh with the already-updated `placementResetGen`, restoring `budget.current = UNDERFILL_CAP` (`2`) and immediately filling the screen.
- **Even with `useStreamScroll.ts` fixed, busy subagent sessions will still underfill on first open unless `session_page.go` receives folded-step density budgeting.**
  - Evidence: Subagent turns routinely run 150-300 consecutive foldable tool/thought steps. Without density credit in `session_page.go`, 1 initial page + `UNDERFILL_CAP = 2` older pages caps at 150 visible entries (~5-10 collapsed rows, ~150-300 px), still leaving most of a desktop viewport blank on first visit while a second visit loads pages 4 and 5 on top of the cached 150 entries.
- **Adding density credit to `session_page.go` is small and localized, with one explicit edge case to preserve in `seek()`.**
  - Evidence: `session_page.go` already projects each interval row into `transcript.Entry` before `cut.add(row)` (`session_page.go:194-211`). Adding a `sessionDensity` helper (matching `taskDensity` with `maxFoldedRunCredit = 60` and `maxSummaryRawRows = 250`) requires keeping `seek()`'s join pass (`L119-L128`) exact (bounded by `last` or raw count) so density credit does not widen past the joined seed cut.

## Hypotheses and Tests

- **Subpixel DPI rounding on `viewport.scrollHeight > viewport.clientHeight` ([useStreamScroll.ts](../../../../web/src/components/stream/useStreamScroll.ts#L443)):**
  - *Claim:* On fractional DPI scaling (e.g., 125%/150%), `scrollHeight` can exceed `clientHeight` by 1 px even when rendered content fits inside the viewport, blocking underfill (note `sampleModel` at `L328` already uses `max > 1` and tail-pin uses `TAIL_PIN_EPSILON_PX = 2`).
  - *How to test:* Verify in unit tests and real Chromium at 125% zoom whether `scrollHeight - clientHeight <= 1` blocks underfill on a short list.
  - *Effort:* Low.
- **Existing reconnect/pagination tests under restored `placementResetGen` budget:**
  - *Claim:* Restoring `budget.current = UNDERFILL_CAP` on `placementResetGen` will not violate bounded-reconnect assertions when `has_before` is false or when the tail page fills the viewport, and will execute at most 2 bounded underfill reads when underfilled (identical to fresh open).
  - *How to test:* Run `npm --prefix web test` (specifically `workbenchStreaming.test.tsx`, `useStreamScroll.test.ts`, `HistoryScroll.test.tsx`, `TranscriptViewScroll.test.tsx`) and `task check`.
  - *Effort:* Low.

## Options and Trade-offs

- **OPT.01 (Frontend scroll controller fix only):**
  - *Changes:* In `useStreamScroll.ts`, reset `budget.current = UNDERFILL_CAP`, `direction.current = 'older'`, and `historyScale.current = undefined` when `placementResetGen` changes; call `schedule(true)` in `run()`'s `finally` when `!replaced` (and avoid permanently burning budget when `older`/`newer` returns without mutating the window).
  - *Pros:* Minimal, strictly localized frontend diff; fixes the exact zero-underfill bug seen in the screenshot for both Main Chat and Subagent Detail.
  - *Cons:* Leaves long subagent runs (>150 consecutive folded steps) underfilling on cold first open until reopened a second time.
  - *Risks:* Low; must verify no spurious extra read fires before the replacement `<Virtuoso>` mount measures its rows (`MEASURED_ITEM` guard already gates this).
  - *Cost/effort:* Small (~20-40 lines + unit tests).
  - *When to choose:* Only if backend pagination changes must be deferred.

- **OPT.02 (Frontend scroll controller fix + Subagent Detail density budgeting):**
  - *Changes:* Everything in `OPT.01`, plus folded-step density budgeting in `session_page.go` / `summary.go` (`foldableSessionStep`, `maxFoldedRunCredit = 60`, `maxSummaryRawRows = 250`, keeping `seek()` join exact).
  - *Pros:* Fixes both disjoint-reopen underfill (Main Chat and Subagent Detail) and cold-open underfill on long subagent tool/thought runs; brings Subagent Detail into parity with Main Chat (`task_window.go` / RM63 FRQ.08).
  - *Cons:* Touches Go pagination logic and tests in addition to `useStreamScroll.ts`; existing unit/E2E tests expecting exact raw-row cutoffs on foldable-only subagent fixtures need verification.
  - *Risks:* Low-to-medium; must guard `seek()` join boundaries and verify `useSessionDetail` dirty-range validation (`unvalidatedDirtyEnd` remains sound because density pages return a superset `>= PAGE_SIZE`).
  - *Cost/effort:* Small-to-medium (~60-90 lines across frontend and Go + unit tests).
  - *When to choose:* Default choice for a complete fix without leaving a known subagent cold-open gap.

## Recommendation

Adopt **OPT.02**. `OPT.01` alone fixes the `placementResetGen` zero-budget regression but leaves subagent turns with >150 consecutive folded steps reproducing the exact same underfilled-first-open / filled-second-open symptom. The backend addition in `session_page.go` is small (~30-40 lines), mirrors the existing `task_window.go` design, and directly satisfies RM63 FRQ.08 parity.

## Action Plan

1. **P1 (`useStreamScroll.ts`):** Reset `budget.current = UNDERFILL_CAP`, `direction.current = 'older'`, and `historyScale.current = undefined` on `placementResetGen` change; schedule layout check (`schedule(true)`) in `run()` cleanup when `!replaced` and avoid burning budget on fenced no-op reads; evaluate 1 px rounding tolerance on `scrollHeight - clientHeight`. Add regression tests in `useStreamScroll.test.ts` and `TranscriptViewScroll.test.tsx` / `HistoryScroll.test.tsx`.
2. **P2 (`session_page.go` / `summary.go`):** Add `foldableSessionStep` and bounded density credit (`maxFoldedRunCredit = 60`, `maxSummaryRawRows = 250`) to `sessionCut`, keeping `seek()`'s join pass strictly bounded by `last`. Add unit tests in `session_page_test.go` covering long foldable runs, `maxSummaryRawRows` cap, equal-cursor slot grouping, and `seek()`.
3. **P3 (Verification):** Run `task fmt`, `task fix_dry_run`, `task build-web`, `task lint`, `npm --prefix web test`, `task check`, and `task check-race`.

## Assumptions

- `useSessionDetail`'s `unvalidatedDirtyEnd` ([useSessionDetail.ts](../../../../web/src/state/useSessionDetail.ts#L328-L350)) remains valid when a density-budgeted page returns `>= PAGE_SIZE` visible entries, because the returned span covers a superset of the requested `PAGE_SIZE` slice; verify during implementation tests.
- No existing E2E suite relies on foldable-only `GetSessionDetail` pages truncating strictly at `limit` raw entries; verify with `task check` during implementation.

## Open Questions

### QST.01: Should Main Chat `maxSummaryRawRows = 250` also be revisited for delta-heavy streamed answers/thoughts?
- Determine whether single-turn streaming prose/thinking delta counts routinely cause Main Chat pages to contain only 1-2 short logical rows even after `OPT.02`, or whether `OPT.02` (restoring `budget = UNDERFILL_CAP` after `placementResetGen`) is already sufficient in practice.
- Impact: LOW (affects only rare turns where 3 consecutive pages each exhaust 250 raw deltas on compact collapsed thinking blocks).
- Expected answer: Empirical check on real chats after `OPT.02` lands (or query of delta distribution per logical row in local `subfleet.db`).
- What has been done: Verified `maxSummaryRawRows = 250` in `task_window.go:18,289`; did not yet measure local delta-per-row distribution.
- Resolution: Check during or after `OPT.02` implementation if Main Chat cold-open underfill is still observed.

## References

- [useStreamScroll.ts](../../../../web/src/components/stream/useStreamScroll.ts) - Shared scroll, auto-follow, scrollbar model, and underfill controller.
- [sessionCache.ts](../../../../web/src/state/sessionCache.ts) - Disjoint tail replacement (`placementResetGen`) for Subagent Detail.
- [taskWindow.ts](../../../../web/src/state/taskWindow.ts) - Disjoint tail replacement (`placementResetGen`) for Main Chat.
- [session_page.go](../../../../internal/usecase/webmonitor/session_page.go) - Subagent Detail transcript pagination.
- [task_window.go](../../../../internal/usecase/webmonitor/task_window.go) - Main Chat pagination with `taskDensity` and `maxSummaryRawRows`.
- [summary.go](../../../../internal/usecase/webmonitor/summary.go) - Shared summary helpers including `foldableTaskStep`.
- [RM63 PRD](../../features/web-workbench-chat-performance/prd.md) - `FRQ.08` viewport-filling history density requirement.
- [RM63 Solution](../../features/web-workbench-chat-performance/solution.md) - Original `placementResetGen` single-pass placement design.
