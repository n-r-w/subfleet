# Idea: Context Window Usage Indicator for Managed Chats

## Definitions

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

## Context and Problem

See [problem.md](problem.md). Operators running managed chats in Web Workbench cannot see how full the active context window is before sending a follow-up prompt or attachment, nor when returning to an already-started chat after a pause or daemon restart.

## Goal

Surface the latest backend-reported context window utilization and capacity end to end from managed drivers (ACP, Pi, and Codex) through durable chat state and the Operator API into a compact circular indicator in the Web Workbench composer, so operators can gauge remaining context headroom at a glance both during live work and immediately upon reopening an existing chat.

## Affected Scenarios

- Live streaming and turn completion in managed Workbench chats across ACP (Antigravity and generic), Pi, and Codex drivers.
- Reopening a previously started managed chat after switching chats, idle backend release, page reload, or daemon restart.
- Switching models or running compaction in a managed chat.
- Inspecting context details in the Web Workbench composer on desktop pointer, keyboard, and touch viewports in dark and light themes.

## Scope and Non-Scope

### In Scope

- Capturing optional context window usage (`used_tokens`, `limit_tokens`) reported by the ACP, Pi, and Codex managed drivers without fabricating synthetic estimates.
- Persisting the latest reported context usage per managed chat in SQLite so reopening an existing chat displays it immediately.
- Exposing optional `context_usage` on managed chat details in the Operator API and pushing live updates through the existing Web Workbench live stream.
- Rendering a compact `26×26px` circular progress ring with centered rounded percentage inside the managed chat composer toolbar and an on-demand popover showing `<used>/<limit> (<pct>%)` and a progress bar.
- Omitting the indicator completely when no valid usage snapshot is available.
- Unit, integration, and end-to-end test coverage across drivers, persistence, Operator API, and Web UI.

### Out of Scope

- Showing context usage outside the managed chat composer (for example, in the chat sidebar list, chat header, delegated subagent detail views, or external read-only sessions).
- Billing, cost currency tracking, cumulative lifetime token totals, or per-turn token breakdowns.
- Client-side tokenizer estimation or fallback capacity tables when a backend omits usage or capacity.
- Automatic compaction triggers or blocking prompt submission based on context usage.
- Terminal monitor (`subfleet watch`) changes.

## Requirements

### Functional Requirements

- [ ] **FRQ.01 (End-to-end context usage collection from managed drivers):**
  - Each managed driver reports the latest available context window snapshot (`used_tokens >= 0`, `limit_tokens > 0`) representing the active request's context window footprint (never cumulative lifetime session tokens):
    - **ACP (generic and Antigravity):** extracts `used` and `size` from `session/update` notifications of kind `usage_update` (both during active turns and outside turns) without disrupting step-boundary flushing or steering promotion.
    - **Codex:** extracts `tokenUsage.last.totalTokens` as `used_tokens` and `tokenUsage.modelContextWindow` as `limit_tokens` from `thread/tokenUsage/updated` notifications for the active thread, ignoring notifications without a positive `modelContextWindow`.
    - **Pi:** reports context usage from `get_session_stats` (`contextUsage.tokens` and `contextUsage.contextWindow`) on session open/resume, model/thinking updates, and standalone commands, and updates live during turns from completed assistant `message_end` usage combined with the active model's `contextWindow`. When `get_session_stats` explicitly reports unknown post-compaction tokens (`tokens: null`), Pi clears the chat's displayed context usage until the next reported assistant turn.
  - Drivers never fabricate token counts when the backend does not report both usage and a positive capacity, and telemetry lookup errors never fail chat startup, turn execution, or model selection.
- [ ] **FRQ.02 (Durable persistence across reopens and restarts):**
  - Subfleet persists the latest valid `(used_tokens, limit_tokens)` snapshot for each managed chat in SQLite and clears it if a driver explicitly reports unknown post-compaction usage.
  - Reopening an already-started managed chat after switching chats, browser reload, idle backend process release, or daemon restart immediately returns and displays the last persisted context usage before any new turn is sent.
  - Brand-new managed chats before any usage report (and chats on backends that never emit usage) have no persisted snapshot and omit `context_usage`.
- [ ] **FRQ.03 (Operator API exposure and live refresh):**
  - `GET /api/v1/web/tasks/{id}` includes optional `chat.context_usage` (`{ used_tokens, limit_tokens }`) whenever a valid snapshot is present on a managed chat and omits it otherwise.
  - `GET /api/v1/web/tasks` list responses remain unchanged and do not carry context usage.
  - When a managed chat's context usage changes during a turn, on open/resume, or after a model/compaction update, open Web Workbench clients receive a live refresh and update the composer indicator without requiring a manual page reload. Identical repeated snapshots do not trigger redundant persistence writes or stream refreshes.
- [ ] **FRQ.04 (Web Workbench composer ring and detail popover):**
  - When `chat.context_usage` is present on a managed chat, the composer toolbar renders a `26×26px` circular progress ring immediately to the left of the primary submission button (`Send` / `Queue` / `Steer` / `Run command`), keeping the submission button pinned at the trailing edge.
  - The ring displays the rounded integer fill percentage (`0%` to `100%`, visually clamped for the arc while remaining legible inside the `26×26px` geometry) and shifts stroke/accent tone by fill level: neutral/accent below `70%`, warning from `70%` through `89%`, and danger at `90%` and above.
  - Interacting with the ring via pointer hover, keyboard focus, or click/tap opens a themed detail popover showing `Context window`, exact thousand-separated token counts and percentage (`<used>/<limit> (<pct>%)`), and a horizontal progress bar matching the fill tone, with no internal estimation caveats or backend jargon. Pressing `Escape` closes the popover.
  - When `chat.context_usage` is absent (including brand-new chats and unsupported backends), the ring is omitted completely with no placeholder, zero-state label, or missing-telemetry notice.
  - The composer toolbar remains spatially stable across live percentage updates and narrow viewports without crowding or overflowing model/thinking selectors or the submission button.

### Non-Functional Requirements

- [ ] **NRQ.01 (Architectural boundaries and proportional complexity):**
  - Backend-specific protocol parsing stays inside each driver (`internal/infra/driver/{acp,pi,codex}`), shared chat state remains backend-agnostic in `internal/domain/chat`, and HTTP/TS contracts are generated from TypeSpec (`api/operator/main.tsp`) via `task generate`.
  - Context usage telemetry remains lightweight orientation state with no new SSE event families, no background polling loops, and no cross-layer dependency reversals.
- [ ] **NRQ.02 (Verification and test stability):**
  - Full unit, integration, and end-to-end tests (`task check`) pass with no flaky timing dependencies and no wall-time regression above 10%.
  - UI states (normal, warning, danger, `0%`, `100%`, absent, dark/light themes, narrow viewport, open popover) are visually verified in a real browser.

## Justification of Requirements

- `FRQ.01` and `FRQ.03` close `PRM.01` (`PRB.01`) by propagating real backend context window utilization into the composer live during active work.
- `FRQ.02` closes `PRM.01` (`PRB.02`) by persisting the latest known context snapshot in SQLite so reopened sessions show their context fill immediately before the next prompt.
- `FRQ.04` delivers the compact `26×26px` ring and detail popover in the managed chat composer while keeping unavailable telemetry invisible and supporting pointer, keyboard, and touch interaction.
- `NRQ.01` and `NRQ.02` preserve Subfleet's Clean Architecture boundaries, generated API workflow, and fast verification guarantees.

## Critical Scenarios

- **SCN.01 (ACP live update and steering preservation):** An ACP managed chat receives `usage_update` (`used: 64200, size: 200000`) mid-turn while a steer is queued. Text chunks flush, the queued steer promotes normally on the step boundary, `GET /api/v1/web/tasks/{id}` exposes `chat.context_usage = { used_tokens: 64200, limit_tokens: 200000 }`, and the composer displays the `32%` ring in neutral tone with popover `64,200/200,000 (32%)`.
- **SCN.02 (Codex `last` vs cumulative `total`):** A Codex managed chat receives `thread/tokenUsage/updated` where `last.totalTokens = 150000`, `total.totalTokens = 1800000`, and `modelContextWindow = 200000`. Subfleet records `used_tokens = 150000, limit_tokens = 200000` (`75%`, warning tone) rather than the cumulative total. A notification with `modelContextWindow: null` is ignored without corrupting the last valid snapshot.
- **SCN.03 (Pi live turn update, resume readback, and post-compaction clear):** A Pi managed chat updates context usage mid-turn from assistant `message_end` usage + active `model.contextWindow`, refreshes via `get_session_stats` on resume and model change, and clears the displayed ring when `get_session_stats` reports `tokens: null` after `/compact` until the next assistant turn reports new usage.
- **SCN.04 (Persistence across idle release, reload, and daemon restart):** A managed chat records `used_tokens: 184000, limit_tokens: 200000` (`92%`, danger tone), becomes idle and releases its backend handle (or the daemon restarts). When the operator reopens the chat in Web Workbench before sending any new prompt, the composer immediately displays the `92%` danger ring and popover `184,000/200,000 (92%)`.
- **SCN.05 (Absent telemetry omitted cleanly):** A brand-new managed chat before its first usage report, or an ACP backend that never emits `usage_update` with `used`/`size`, omits `chat.context_usage` in the API and renders no ring or placeholder in the composer.
- **SCN.06 (Popover accessibility and narrow-viewport stability):** Hovering, focusing by keyboard, or tapping the ring opens the themed popover (`<used>/<limit> (<pct>%)` + progress bar) in both dark and light themes; pressing `Escape` closes it. At narrow composer widths alongside long model and thinking labels, model/thinking selectors truncate without pushing the ring or `Send` button out of the toolbar.
- **NRQ.01, NRQ.02:** Verified through static linting (`task lint`), full test suite (`task check`), and rendered browser inspection.

## Open Questions

No open questions.

## Technical Supplement

None. Technical design, wire mappings, migration schema, and UI layout details live in [solution.md](solution.md).

## References

- [problem.md](problem.md) - Problem statement and boundary.
- [solution.md](solution.md) - Technical design across drivers, persistence, API, and Web UI.
- [docs/roadmap.md](../../../roadmap.md#rm25planned-context-window-usage-telemetry-in-managed-drivers-operator-api-and-web-workbench-composer) - Roadmap entry `RM25`.
- [docs/guidelines/ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) - Web Workbench control geometry, touch support, and spatial stability rules.
