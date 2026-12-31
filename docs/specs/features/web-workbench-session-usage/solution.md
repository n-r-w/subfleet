# Technical Solution: Session Token Usage and Cost in Web Workbench

See [proposal.md](proposal.md) and the companion [RM43 design notes](../web-workbench-subagent-context-usage/design.md).

## Overview

RM47 extends the shared session-metrics pipeline established for context window usage (`RM25` and `RM43`) to capture, persist, expose, and render cumulative session token counts, prompt-cache hits, and session cost with currency across both managed main chats and delegated subagents using backend-reported structured telemetry from CLI drivers (ACP, Codex, and Pi), without adding Subfleet-side synthetic token or cost estimates (a CLI backend itself may report estimated values where its native protocol does so) and without modifying `tmux`.

## Domain Model (`internal/domain/execution/metrics.go`)

- `SessionCost`: `Amount float64` (finite, non-negative) and `Currency string` (non-empty currency code or unit label such as `"USD"` or `"credits"`).
- `SessionUsage`: independently optional `TotalTokens`, `InputTokens`, `OutputTokens`, `CachedInputTokens` (`mo.Option[int64]`), and `Cost` (`mo.Option[SessionCost]`). `Valid()` requires at least one present metric and valid non-negative values so missing data is never conflated with zero.
- Stored directly on both `execution.State.SessionUsage` (delegated sessions via `delegation.View`) and `chat.State.SessionUsage` (managed chats).

## Driver Metric Normalization

Each driver decodes backend-reported structured protocol telemetry in both managed and delegated modes without adding Subfleet-side synthetic estimates (noting that a CLI backend itself may emit estimated values where its native protocol does so):

- **Codex (`internal/infra/driver/codex/`):** Decodes `thread/tokenUsage/updated` `tokenUsage.total` (`totalTokens`, `inputTokens`, `outputTokens`, `cachedInputTokens`) independently of `last` and nullable `modelContextWindow`, replacing prior cumulative snapshots without summing across replayed notifications and ignoring Codex's `set_total_tokens_full` context-overflow marker. Buffers pre-bind snapshots per thread until `BindUsage`, dispatches notification frames during broken-pipe drains, passes `SessionUsageUpdated` through during managed compaction while keeping `ContextUsageUpdated` isolated, and omits cost (no synthetic pricing or experimental billing estimates).
- **Pi (`internal/infra/driver/pi/submission/`):** Decodes message usage in a single pass and normalizes Pi's non-cached `input` field so `InputTokens = input + cacheRead + cacheWrite` (only when `input` is present), `CachedInputTokens = cacheRead`, `OutputTokens = output`, and `TotalTokens = total` (falling back to the complete four-part component sum when total is 0 with positive parts). Reports `Cost` in `"USD"` only when `cost > 0` so unpriced/local models omit cost rather than fabricating `$0.00`. Maintains a mutex-guarded accumulator with resume-baseline tracking on `Transport`: replaced authoritatively by `get_session_stats` (suppressing all-zero fresh sessions before any model activity, and withholding ungrounded resumed deltas until stats succeed so persisted totals survive) and updated live on billable stream events (`message_end` for `assistant` and `toolResult`, committed `compaction_end` `result.usage`, and `entry_appended` for `usage`, `branch_summary`, and `compaction`) across managed and delegated streams.
- **ACP (`internal/infra/driver/acp/`):** Decodes optional stable v1 `usage_update.cost` (`{ amount, currency }`) independently of `used`/`size`, preserving explicit `amount: 0` and arbitrary currency/unit labels (`USD`, `credits`, etc.). Buffers pre-bind snapshots until session binding and keeps cumulative cost unsuppressed during managed compaction. Does not parse deprecated `PromptResponse.usage` or fabricate cumulative token counts.
- **`tmux`:** Untouched; omits both context usage and cumulative session usage.

## Execution, Persistence, and Live Updates

- **Events & actors (`internal/usecase/execution/`):** `SessionUsageUpdated` (`NewSessionUsageEvent`) is handle-scoped and accepted across active lifecycle states and stop drains. Unlike `ContextUsageUpdated`, compaction never clears cumulative `SessionUsage`. Identical snapshots deduplicate before writing or notifying. Delegated storage failures log a warning and return without failing turns or installing a write fault.
- **SQLite migration (`internal/repository/sqlite/migrations/038_session_usage.sql`):** Adds six nullable columns (`usage_total_tokens`, `usage_input_tokens`, `usage_output_tokens`, `usage_cached_input_tokens`, `usage_cost_amount`, `usage_cost_currency`) to both `managed_conversations` and `sessions`, preserving existing records with `NULL` values.
- **Repository (`internal/repository/execution/`):** `viewrow` reconstructs `SessionUsage` via a shared helper for both `viewrow.Controls` (managed) and `viewrow.Scan` (delegated). Delegated updates persist both context and session metrics through `UpdateSessionMetrics` without inserting synthetic `session_events` rows or mutating `execution_revision`, `attempt_id`, `last_event_seq`, or activity timestamps.
- **Operator API & SSE (`api/operator/main.tsp`, `internal/usecase/webmonitor/`, `internal/controller/web/`):** Adds additive `WebSessionCost` and `WebSessionUsage` models and optional `usage?: WebSessionUsage` on `WebChat` and `WebSessionSummary` (spread into `WebSessionDetail`). `SessionUsage` participates in `task_changed` metadata digests and `session_updated` comparisons so open Web Workbench views refresh live without transcript cursor changes.

## Web Workbench UI (`web/src/components/metrics/`)

All new styles live in the feature-local stylesheets `web/src/components/metrics/session-metrics.css` (entry-path chat composer metrics) and `web/src/components/metrics/subagent-metrics.css` (lazy-loaded with `SubagentContextUsage`, `SessionsPane`, `ArchivedBar`, and `RemovedWorktreeBar` to keep the startup bundle budget intact), sharing `MetricPopover` and `Intl.NumberFormat('en-US', ...)` formatters (`metricsFormat.ts`):

- **Formatting:** Compact token counts (`420`, `1.2K`, `184K`, `1.2M`), exact thousand-separated breakdown counts, cached input share (`Math.round((cached / input) * 100)%` shown only when `input_tokens > 0`), and currency formatting with adaptive precision (2 decimals for `0` and `>= 0.01`, up to 4 below `0.01`, up to 6 below `0.0001`, plus custom-unit fallback). Missing fields are omitted independently.
- **Main chat:** `SessionUsageSummary` renders inline beside `ContextUsageRing` inside `Composer` (and even when `context_usage` is absent), with compact mode on narrow toolbars (`< 420px`) and read-only `ArchivedBarMetrics` right-aligned in `ArchivedBar` and `RemovedWorktreeBar`.
- **Subagents:** `SessionUsageSummary` renders inline beside `SubagentContextUsage` in `SessionHeader`; `SessionsPane` cards embed the `Session usage` breakdown inside the card's `Context window` popover (preserving identical card height) and show a compact click-isolated `SessionUsageSummary` on the timing row when context telemetry is absent or cleared.
- **Cache overlay (`web/src/state/sessionCache.ts`):** `overlaySession` copies both `context_usage` and `usage` (including omission clears) from fresh task snapshots to open detail views without child-history refetches.
