# Technical Solution: Context Window Usage Indicator for Managed Chats

## Problem Statement

See [problem.md](problem.md) and [prd.md](prd.md).

Managed Web Workbench chats need an end-to-end path to capture optional backend-reported context window utilization (`used_tokens`, `limit_tokens`) from ACP, Pi, and Codex drivers, persist the latest known snapshot per managed chat across handle releases and daemon restarts, expose it in `GET /api/v1/web/tasks/{id}`, and render a compact `26×26px` ring with a detail popover in the Web Workbench composer without introducing billing-grade token accounting or disrupting existing turn, steering, and layout invariants.

## Proposed Solution

Propagate context usage as a lightweight optional domain value (`chat.ContextUsage`) carried over a dedicated non-blocking `DriverEventKind` (`ContextUsageUpdated`) alongside `CapabilitiesChanged`, persisted in two nullable columns on `managed_conversations`, exposed via `WebChat.context_usage` in TypeSpec/OpenAPI, delivered to open browsers through the existing `ExecutionCommitted -> task_changed -> overlayTask` refresh flow, and rendered by a self-contained `ContextUsageRing` component in the composer toolbar.

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    ACP["`**ACP driver**
usage_update used/size`"] --> EV["`**DriverEvent**
ContextUsageUpdated`"]
    PI["`**Pi driver**
get_session_stats and message_end`"] --> EV
    CDX["`**Codex driver**
thread/tokenUsage/updated`"] --> EV
    EV --> ACTOR["`**chatActor**
validate, dedup, commit`"]
    ACTOR --> DB[("`**SQLite**
managed_conversations`")]
    ACTOR --> LIVE["`**Live stream**
SSE task_changed`"]
    DB --> API["`**Operator API**
GET /api/v1/web/tasks/id`"]
    LIVE --> WEB["`**Web Workbench**
Composer ContextUsageRing`"]
    API --> WEB
```

### 1. Domain Model (`internal/domain/chat/`)

Add a pure value type to `internal/domain/chat/chat.go` (no serialization tags, preserving `internal/domain` purity):

- `ContextUsage`:
  - `UsedTokens mo.Option[int64]` - reported tokens currently occupying the active context window (`mo.None` after compaction invalidates the prior footprint until the next reported turn).
  - `LimitTokens int64` - reported maximum token capacity of the active model's context window.
  - `Valid() bool` - returns `u.LimitTokens > 0` and, when `UsedTokens` is present, `used >= 0`.
  - `Cleared() ContextUsage` - drops `UsedTokens` while preserving `LimitTokens`.
- Add `ContextUsage mo.Option[ContextUsage]` to `chat.State`.
  - When absent (`mo.None`), no indicator is rendered (brand-new chats before first usage or telemetry-free backends).
  - When present (`mo.Some`), `ContextUsage.Valid()` holds. When `UsedTokens` is absent after compaction, the ring remains mounted in a neutral empty state (`–`, popover `–/<limit>` + `Updates after next reply`) instead of disappearing. `UsedTokens > LimitTokens` is allowed (backends occasionally report overshoot before compaction); the UI clamps the visual ring/bar at `100%` while showing the exact reported figures.

### 2. Execution Event & Actor Handling (`internal/usecase/execution/`)

- **Event contract (`driver_event.go`):**
  - Add `ContextUsageUpdated` to `DriverEventKind`.
  - Add `ContextUsage mo.Option[chat.ContextUsage]` to `DriverEvent` (updating all non-empty struct literals for `exhaustruct_v5`).
  - Provide constructors `NewContextUsageEvent(epoch uint64, usage mo.Option[chat.ContextUsage]) DriverEvent` with `Ack: nil` (telemetry updates are ordered on the actor's unbuffered event channel without making driver protocol loops fail if the handle is closing or stale).
- **Actor transition (`chat_events.go`):**
  - Handle `e.Kind == ContextUsageUpdated` immediately alongside `CapabilitiesChanged` (before the `r.State.InFlight()` and `AttemptID` guard) so updates are accepted in `Starting` (open/resume), `Ready` (idle / post-model-switch / post-command), and `Working` (mid-turn).
  - Include `ContextUsageUpdated` in `drainable()` so a final usage update emitted while draining an interrupt is accepted rather than rejected.
  - Validate and deduplicate before committing:
    - If `e.ContextUsage.IsSome()` and `!e.ContextUsage.MustGet().Valid()`, return `ManagedChange{}, nil` (ignore malformed telemetry).
    - If `e.ContextUsage == r.State.ContextUsage`, return `ManagedChange{}, nil` (skip redundant SQLite writes, revision bumps, and SSE notifications).
    - Otherwise update `r.State.ContextUsage = e.ContextUsage` and return `change(r)` (with empty `c.Event`, so no synthetic timeline row is written to `managed_events` / `session_activity`).
  - Because `chatActor.apply` commits through `Store.ChangeChat` and calls `live.Service.ExecutionCommitted(a.id)`, open browsers automatically receive a coalesced `task_changed` event.
- **Delegated sessions (`transitions.go`):**
  - Add `case ContextUsageUpdated: return nil` in delegated `actor.applyCurrent` so the exhaustive event switch stays safe (managed drivers also only emit `ContextUsageUpdated` in managed mode).

### 3. Managed Drivers (`internal/infra/driver/`)

Each driver stays strictly isolated to its own wire format and emits `ContextUsageUpdated` only in managed mode.

#### 3.1 ACP Driver (`internal/infra/driver/acp/`)

- **Managed notifications (`controls.go`, `managed.go`):** Decode `used` and `size` in the session-scoped control observer before command and active-turn routing. Ignore missing or invalid values. Buffer the latest valid report per candidate session until binding, then emit only the matching snapshot via `protocol.emit`. Return control to the existing coalescer even for malformed usage so text flushes and steering step boundaries remain independent of telemetry.
- **Antigravity profile note:**
  - `acp/antigravity` uses standard ACP `usage_update` notifications without profile-specific overrides. During a live `/compact` turn `agy` may emit a pre-compaction `usage_update`; because context usage is an orientation cue and the next prompt immediately overwrites it with post-compaction usage, no brittle `/compact`-suppression state machine is added.

#### 3.2 Pi Driver (`internal/infra/driver/pi/`)

- **Model metadata:** Cache the verified `get_state` model's `contextWindow` in `managedSession.window` (atomic for the concurrent event reader).
- **Safe RPC refresh (`submission/usage.go`):** Query `get_session_stats` with a one-second upper bound. Decode `contextUsage.tokens` as raw JSON so only explicit null clears the saved snapshot. Ignore missing or malformed reports and log query failures at debug level without failing the operation.
  - Only the serialized command worker can issue this request because the reader must remain free to acknowledge the single pending call. Refresh from:
    1. `Transport.qualify` (on open and resume, after `discover` / `applySelection`),
    2. `Transport.applySelection` (after model or thinking change),
    3. `Transport.Command` (after standalone commands such as `/compact`).
  - `readProtocol` / `Stream.Consume` **never** issues RPC queries.
- **Compaction:** A successful `compaction_end` with a result and `aborted: false` clears the prior snapshot in stream order, including when no further assistant message follows. Cancelled or failed compactions retain the snapshot. No RPC is issued by the reader.
- **Live mid-turn updates (`submission/managed_stream.go`):**
  - On `EventMessageEnd` (`message_end`) inside `Stream.observeManaged`, decode assistant `role`, `stopReason`, and `usage` (`totalTokens`, `input`, `output`, `cacheRead`, `cacheWrite`) from `r.Message`.
  - When `role == "assistant"`, `stopReason != "aborted"`, and `stopReason != "error"`:
    - Compute `used := usage.TotalTokens`; if `used == 0`, use `usage.Input + usage.Output + usage.CacheRead + usage.CacheWrite` (matching Pi's `calculateContextTokens`).
    - Read the cached capacity and emit a snapshot via `s.emit` only for positive totals and capacity.

#### 3.3 Codex Driver (`internal/infra/driver/codex/`)

- Intercept `thread/tokenUsage/updated` alongside settings notifications in `Transport.Dispatch`. Only managed launches install the `OnUsage` callback to `protocol.emit`, preserving stop-drain ordering.
- Use only `tokenUsage.last.totalTokens` and a positive `tokenUsage.modelContextWindow`. Ignore incomplete or unrelated updates. Buffer the latest valid snapshot per candidate thread until discovery binds the active thread.

### 4. SQLite Persistence (`internal/repository/`)

- **Migration `internal/repository/sqlite/migrations/025_managed_context_usage.sql`:**
  ```sql
  -- +goose Up
  ALTER TABLE managed_conversations ADD COLUMN context_used_tokens INTEGER;
  ALTER TABLE managed_conversations ADD COLUMN context_limit_tokens INTEGER;
  ```
  - Storing on `managed_conversations` (rather than inside `managed_chats.controls` JSON):
    - leaves `managed_chats.controls` untouched (preserving the `unchanged_controls` test trigger and avoiding full JSON rewrites on every usage update);
    - requires zero changes to any existing `INSERT INTO managed_conversations` statements or test fixtures (nullable columns default to `NULL`);
    - fits existing deletion (`DELETE FROM managed_conversations`) with zero extra cleanup.
- **Repository read/write:** `execution/chat.go:updateConversation` saves both counts together, writing NULL for both when cleared. The shared `execution/viewrow.Controls` query reads the two nullable integers on the same snapshot for execution and inspection. This avoids separate mapping rules and extra round trips.
  - `internal/usecase/webmonitor/tasks.go`:
    - `applyChatFault` preserves `ContextUsage` on the overlaid `chat.State` unchanged.

### 5. Operator API & SSE (`api/operator/main.tsp`, `internal/controller/web/`)

- **TypeSpec (`api/operator/main.tsp`):**
  - Add:
    ```tsp
    /** Latest reported context window utilization for a managed chat. */
    model WebContextUsage {
      /** Tokens currently occupying the active context window. */
      used_tokens: int64;
      /** Maximum token capacity of the active model's context window. */
      limit_tokens: int64;
    }
    ```
  - Add `context_usage?: WebContextUsage;` to `WebChat`.
  - Run `task generate` to update generated Go (`api/operator/webapi/`) and TypeScript (`web/src/api/schema.gen.ts`) contracts.
- **Controller mapping (`internal/controller/web/commands.go`):**
  - Map `state.ContextUsage` to `ContextUsage` on `webapi.WebChat` in `mapChat` (omitted/`nil` when `None`).
- **Live delivery:**
  - Reuses the existing `ExecutionCommitted -> transcriptStream (150ms trailing throttle) -> task_changed -> TanStack Query ['task'] refetch -> overlayTask` pipeline with no new SSE event kind.
  - Because `overlayTask` (`web/src/state/taskWindow.ts:47-55`) replaces `state.chat` whenever `seq >= state.metadataSeq` at equal `cursor`, context-only commits update the composer immediately in both attached and detached scroll positions.

### 6. Web Workbench Composer UI (`web/src/`)

- **Component `web/src/components/composer/ContextUsageRing.tsx`:**
  - Props: `{ usage: NonNullable<Chat['context_usage']> }`. Not mounted by `Composer.tsx` when `chat.context_usage` is undefined.
  - **Percentage & formatting:**
    - `rawPct = Math.round((usage.used_tokens / usage.limit_tokens) * 100)` (display percentage in popover).
    - `ringPct = Math.min(100, Math.max(0, rawPct))` (clamped visual fill for SVG arc, progress bar, and ring label).
    - Format `used_tokens` and `limit_tokens` with a shared `const tokenFormat = new Intl.NumberFormat('en-US')` (never `Number.prototype.toLocaleString`, which is disallowed outside `web/src/utils/time.ts` by `web/src/utils/time.test.ts`).
  - **Ring geometry & visual tones:** Use a 26px non-focusable meter and SVG track with a tabular label. Use shared accent, warning and error tokens at the thresholds in FRQ.04. Keep the label on one line at 100%.
  - **Popover:** AntD handles hover and tap without moving keyboard focus to the indicator.
    - Popover content:
      - Label: `Context window`
      - Exact telemetry line (`tabular-nums`): `<used>/<limit> (<rawPct>%)` (for example, `64,200/200,000 (32%)`)
      - Horizontal `5px` rounded progress bar matching the active tone, filled to `ringPct%`.
- **Composer integration & toolbar spacing (`web/src/components/composer/Composer.tsx`, `web/src/styles.css`):**
  - Render `{chat.context_usage && <ContextUsageRing usage={chat.context_usage} />}` inside `.sf-submit` immediately before `<IntentButton>`.
  - Update `.sf-settings` width budget in `web/src/styles.css` when the ring is present:
    ```css
    .sf-toolbar:has(.sf-context-ring) .sf-settings {
      max-width: calc(100% - 148px);
    }
    ```
    (accounting for the `26px` ring plus `6px` gap on top of the existing `116px` budget for `+` and the primary button) so model and thinking selectors truncate cleanly without wrapping or pushing `.sf-submit` off-row.

### 7. Verification Strategy

- **Go tests:** Exercise handle-scoped observations, deduplication, explicit clears, invalid reports, Pi stats and live assistant accounting. Verify native reports through the public cases below.
- **End-to-end `itestkit` tests (`tests/`):**
  - Extend managed Workbench / driver E2E cases to verify that driver usage updates appear in `GET /api/v1/web/tasks/{id}` (`chat.context_usage`) and survive idle handle release / reopen.
- **Web unit tests & live browser check:**
  - Vitest: update an open composer via `task_changed` without cursor advancement, including zero, overshoot, hover and tap, and clearing.
  - Visual browser verification in dark and light themes across desktop and narrow viewports (`0%`, `32%`, `75%`, `95%`, `100%`, and open popover).

## Performance and Resource Considerations

- **Database writes & SSE traffic:** The actor compares snapshots inside the existing change transaction. Identical values skip the write, revision increment and live notification.
- **Pi RPC overhead:** `get_session_stats` runs only on discrete idle boundaries (open/resume, model change, standalone command), never per streaming chunk; live turn updates piggyback on already-streamed `message_end` frames with zero extra IPC round-trips.
- **Initial payload budget:** `GET /api/v1/web/tasks` list responses are unchanged; `WebContextUsage` adds two integers to `GET /api/v1/web/tasks/{id}` only when present.

## Rollout and Data Migration

- Migration `025_managed_context_usage.sql` runs automatically via `goose` on daemon startup, adding two nullable `INTEGER` columns (`context_used_tokens`, `context_limit_tokens`) to `managed_conversations`.
- Pre-existing managed chats start with `NULL` values (indicator omitted) and populate automatically on their next resumed session (immediately on Pi open via `get_session_stats`, or on the next reported usage update on ACP/Codex).
- No special deployment order or data backfill is required.

## Security Considerations

No material impact on authentication, access control, trust boundaries, or secrets. Token counts and model context window sizes are non-sensitive operational metrics already scoped to the existing Web Workbench Operator API surface.

## Overengineering and Overspecification Considerations

- **No synthetic token counting or fallback model-limit tables:** Computing local estimates or maintaining static model context-window tables would create maintenance drift and diverge from the actual CLI backend. Omitting the indicator when a backend does not report `(used, limit)` keeps the design simple and honest.
- **No Antigravity `/compact` suppression state machine:** Because the indicator is an orientation cue and the next turn immediately overwrites pre-compaction numbers, adding profile-specific `/compact` suppression hooks to shared ACP logic is disproportionate. (Pi reports successful compaction directly and also returns `tokens: null` in session stats.)
- **No new SSE event type or polling loop:** Reusing `ExecutionCommitted -> task_changed -> overlayTask` avoids introducing a parallel live-delivery path.
- **Deliberately left to the implementer:** Exact SVG stroke width/radius tuning and pixel-level font sizing inside the `26×26px` ring (subject to visual legibility verification in Chromium), exact helper function decomposition inside each driver package, and exact `itestkit` fixture scenario structuring.

## Open Questions

No open questions.

## References

- [problem.md](problem.md) - Problem statement and boundary.
- [prd.md](prd.md) - Requirements and critical scenarios.
- [terms.md](terms.md) - Feature terminology.
- [docs/roadmap.md](../../../roadmap.md#rm25implemented-context-window-usage-telemetry-in-managed-drivers-operator-api-and-web-workbench-composer) - Roadmap item `RM25`.
- [docs/guidelines/ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) - Web Workbench UI control and layout guidelines.
- [docs/artefacts/antigravity-acp-drivers-analysis.md](../../../artefacts/antigravity-acp-drivers-analysis.md) - Antigravity ACP `usage_update` observations.
