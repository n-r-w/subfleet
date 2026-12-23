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
  - `UsedTokens int64` - reported tokens currently occupying the active context window.
  - `LimitTokens int64` - reported maximum token capacity of the active model's context window.
  - `Valid() bool` - returns `u.LimitTokens > 0 && u.UsedTokens >= 0`.
- Add `ContextUsage mo.Option[ContextUsage]` to `chat.State`.
  - When absent (`mo.None`), no indicator is rendered.
  - When present (`mo.Some`), `ContextUsage.Valid()` holds. `UsedTokens > LimitTokens` is allowed (backends occasionally report overshoot before compaction); the UI clamps the visual ring/bar at `100%` while showing the exact reported figures.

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

- **Wire decoding (`updates/updates.go`):**
  - Extend `updateBody` with `Used *int64` (`json:"used"`) and `Size *int64` (`json:"size"`).
  - Extend `updates.Event` with `ContextUsage mo.Option[chat.ContextUsage]`.
  - Add a small helper `parseContextUsage(used, size *int64) mo.Option[chat.ContextUsage]` returning `mo.Some(...)` only when both pointers are non-nil and `Valid()` holds.
  - In `Coalescer.Handle(raw, active)`:
    - Handle `KindUsageUpdate` before the `if !active { return Event{} }` short-circuit:
      - Parse `usage := parseContextUsage(body.Used, body.Size)`.
      - When `active == true`, preserve existing behavior verbatim (`Outputs: c.Flush()`, `StepBoundary: true`) and attach `ContextUsage: usage`.
      - When `active == false`, return `Event{Outputs: nil, StepBoundary: false, ContextUsage: usage}` (so idle / post-`session/new` / post-`session/load` usage updates are captured without flushing or firing `HandleStepBoundary`).
    - Return `SessionID` (or validate `params.SessionID` in `protocol.dispatchNotification`) so updates belonging to unrelated sessions cannot leak into the parent chat.
- **Protocol routing (`protocol.go`):**
  - Do **not** short-circuit `KindUsageUpdate` inside `controlUpdate`, so `StepBoundary` flushing and managed steering promotion remain completely unchanged.
  - In `dispatchNotification`, for both the `p.commandActive` branch and the regular branch: when `p.sub.Managed`, `ev.ContextUsage.IsSome()`, and `params.SessionID` matches `p.sessionID` (or, if `p.sessionID == ""` during `session/new`/`session/load`, buffer the latest snapshot keyed by `params.SessionID` and emit once `p.sessionID` is bound, mirroring `available_commands_update`), publish `NewContextUsageEvent(epoch, ev.ContextUsage)` via `p.emit`.
- **Antigravity profile note:**
  - `acp/antigravity` uses standard ACP `usage_update` notifications without profile-specific overrides. During a live `/compact` turn `agy` may emit a pre-compaction `usage_update`; because context usage is an orientation cue and the next prompt immediately overwrites it with post-compaction usage, no brittle `/compact`-suppression state machine is added.

#### 3.2 Pi Driver (`internal/infra/driver/pi/`)

- **Framing & model metadata (`framing/lf_jsonl.go`, `submission/managed_session.go`):**
  - Add `CommandGetSessionStats = "get_session_stats"` to `framing/lf_jsonl.go`.
  - Add `ContextWindow int64` (`json:"contextWindow"`) to `nativeModel` (`managed_session.go`).
  - Cache the active model's `contextWindow` in an `atomic.Int64` on `managedSession`, updated whenever `get_state` (`idle`), `discover`, or `applySelection` observes `state.Model.ContextWindow`.
- **Safe RPC refresh (`refreshContextUsage` on serialized command worker):**
  - Add a helper on `Transport` that invokes `t.query(ctx, framing.CommandGetSessionStats, &stats)` decoding:
    ```go
    var stats struct {
        ContextUsage *struct {
            Tokens        *int64 `json:"tokens"`
            ContextWindow int64  `json:"contextWindow"`
        } `json:"contextUsage"`
    }
    ```
  - Mapping rules:
    - `stats.ContextUsage == nil || stats.ContextUsage.ContextWindow <= 0`: do nothing.
    - `stats.ContextUsage.Tokens != nil && *stats.ContextUsage.Tokens >= 0`: publish `mo.Some(chat.ContextUsage{UsedTokens: *tokens, LimitTokens: contextWindow})`.
    - `stats.ContextUsage.Tokens == nil` (Pi's explicit post-compaction unknown state): publish `mo.None[chat.ContextUsage]()`.
  - Any `get_session_stats` error is logged via `slog.DebugContext` and ignored (telemetry must never fail open, resume, model selection, or command execution).
  - **Concurrency safety:** Because `Transport.request` uses a single `t.pending` slot acknowledged only by `readProtocol`, `refreshContextUsage` is called **only** from serialized command-worker paths where `readProtocol` is running independently and no turn is active:
    1. `Transport.qualify` (on open and resume, after `discover` / `applySelection`),
    2. `Transport.applySelection` (after model or thinking change),
    3. `Transport.Command` (after standalone commands such as `/compact`).
  - `readProtocol` / `Stream.Consume` **never** issues RPC queries.
- **Live mid-turn updates (`submission/managed_stream.go`):**
  - On `EventMessageEnd` (`message_end`) inside `Stream.observeManaged`, decode assistant `role`, `stopReason`, and `usage` (`totalTokens`, `input`, `output`, `cacheRead`, `cacheWrite`) from `r.Message`.
  - When `role == "assistant"`, `stopReason != "aborted"`, and `stopReason != "error"`:
    - Compute `used := usage.TotalTokens`; if `used == 0`, use `usage.Input + usage.Output + usage.CacheRead + usage.CacheWrite` (matching Pi's `calculateContextTokens`).
    - Read `limit := t.managed.contextWindow.Load()`.
    - If `used > 0 && limit > 0`, publish `NewContextUsageEvent(t.managed.epoch, mo.Some(chat.ContextUsage{UsedTokens: used, LimitTokens: limit}))` via `s.emit`.

#### 3.3 Codex Driver (`internal/infra/driver/codex/`)

- **Framing (`framing/lf_jsonrpc.go`):**
  - Add `TokenUsageUpdated = "thread/tokenUsage/updated"`.
- **Notification dispatch (`session/app_server_session.go`, `session/controls.go`, `handle.go`):**
  - Route `sessionControls` emissions (both `CapabilitiesChanged` and `ContextUsageUpdated`) through a `Transport` emit callback wired to `protocol.emit` so `s.draining` buffering stays consistent with `s.active.Observe`.
  - Intercept `framing.TokenUsageUpdated` in `Transport.Dispatch` right next to `settingsUpdated`:
    - Unmarshal `threadId`, `tokenUsage.modelContextWindow` (`*int64`), and `tokenUsage.last.totalTokens` (`int64`). Never read `tokenUsage.total` (cumulative lifetime spend).
    - Ignore if `modelContextWindow == nil || *modelContextWindow <= 0 || last.totalTokens < 0`.
    - If `t.controls.thread != ""`: emit `ContextUsageUpdated` when `n.ThreadID == t.controls.thread`.
    - If `t.controls.thread == ""` (notification arrived during `thread/start` or `thread/resume` before `t.discover` initializes `t.controls.thread`): store the latest valid snapshot in a small per-thread map on `t.controls` and emit it when `t.discover` binds `c.thread`.

### 4. SQLite Persistence (`internal/repository/`)

- **Migration `internal/repository/sqlite/migrations/024_managed_context_usage.sql`:**
  ```sql
  -- +goose Up
  ALTER TABLE managed_conversations ADD COLUMN context_used_tokens INTEGER;
  ALTER TABLE managed_conversations ADD COLUMN context_limit_tokens INTEGER;
  ```
  - Storing on `managed_conversations` (rather than inside `managed_chats.controls` JSON):
    - leaves `managed_chats.controls` untouched (preserving the `unchanged_controls` test trigger and avoiding full JSON rewrites on every usage update);
    - requires zero changes to any existing `INSERT INTO managed_conversations` statements or test fixtures (nullable columns default to `NULL`);
    - fits existing deletion (`DELETE FROM managed_conversations`) with zero extra cleanup.
- **Repository read/write:**
  - `internal/repository/execution/chat.go`:
    - `readChatRecord`: select `c.context_used_tokens, c.context_limit_tokens` into `sql.NullInt64` and populate `r.State.ContextUsage` when both are valid and pass `ContextUsage.Valid()`.
    - `updateConversation`: extend the existing `UPDATE managed_conversations SET ...` with `context_used_tokens=?, context_limit_tokens=?` (passing `nil` when `v.ContextUsage.IsNone()`).
  - `internal/repository/inspection/tasks.go`:
    - `taskNavigation` and `scanTasks`: select and scan `c.context_used_tokens, c.context_limit_tokens` into `chat.State.ContextUsage` (already joined on `managed_conversations c`).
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

- **Component `web/src/components/ContextUsageRing.tsx`:**
  - Props: `{ usage: NonNullable<Chat['context_usage']> }`. Not mounted by `Composer.tsx` when `chat.context_usage` is undefined.
  - **Percentage & formatting:**
    - `rawPct = Math.round((usage.used_tokens / usage.limit_tokens) * 100)` (display percentage in popover).
    - `ringPct = Math.min(100, Math.max(0, rawPct))` (clamped visual fill for SVG arc, progress bar, and ring label).
    - Format `used_tokens` and `limit_tokens` with a shared `const tokenFormat = new Intl.NumberFormat('en-US')` (never `Number.prototype.toLocaleString`, which is disallowed outside `web/src/utils/time.ts` by `web/src/utils/time.test.ts`).
  - **Ring geometry & visual tones:**
    - `26×26px` `<button type="button" className="sf-context-ring" data-tone={tone}>` (borderless ghost chrome, `border-radius: 6px`, `--sf-surface-hover` on hover, crisp focus ring on `:focus-visible`, `flex-shrink: 0`).
    - SVG (`22×22px` viewBox centered inside `26×26px`, radius `9.5`, `strokeWidth: 2`): muted track (`var(--sf-border)`) and rounded arc (`stroke-dasharray` / `stroke-dashoffset` starting at `-90deg`).
    - Tone thresholds:
      - `normal` (`ringPct < 70`): `--sf-accent` arc, `--sf-text-secondary` text.
      - `warning` (`70 <= ringPct < 90`): `light-dark(#946000, #eab650)` (matching `.ant-tag-warning`).
      - `danger` (`ringPct >= 90`): `--sf-hl-keyword` (matching danger/error controls).
    - Centered percentage label inside the ring using `tabular-nums` (`font-size: 8px` / `7px` for 3-digit `100` so digits stay cleanly inside the inner diameter without touching the stroke; `aria-label` carries the full readable summary `Context window: <used> of <limit> tokens (<rawPct>%)`).
  - **Popover:**
    - Wrap the ring button in AntD `<Popover trigger={['hover', 'focus', 'click']} placement="topRight">` (reusing existing dark/light `.ant-popover` styling in `web/src/workbench.css:904-929`, supporting desktop hover, keyboard focus + `Escape`, and touch taps).
    - Popover content:
      - Label: `Context window`
      - Exact telemetry line (`tabular-nums`): `<used>/<limit> (<rawPct>%)` (for example, `64,200/200,000 (32%)`)
      - Horizontal `5px` rounded progress bar matching the active tone, filled to `ringPct%`.
- **Composer integration & toolbar spacing (`web/src/components/Composer.tsx`, `web/src/styles.css`):**
  - Render `{chat.context_usage && <ContextUsageRing usage={chat.context_usage} />}` inside `.sf-submit` immediately before `<IntentButton>`.
  - Update `.sf-settings` width budget in `web/src/styles.css` when the ring is present:
    ```css
    .sf-toolbar:has(.sf-context-ring) .sf-settings {
      max-width: calc(100% - 148px);
    }
    ```
    (accounting for the `26px` ring plus `6px` gap on top of the existing `116px` budget for `+` and the primary button) so model and thinking selectors truncate cleanly without wrapping or pushing `.sf-submit` off-row.

### 7. Verification Strategy

- **Go unit & integration tests:**
  - `internal/domain/chat`: `ContextUsage.Valid()` boundary cases (`0/200000`, `250000/200000`, `100/0`, `-1/200000`).
  - `internal/infra/driver/acp/updates` & `acp`: `usage_update` parsing (active with `StepBoundary` + steering preservation, idle/post-load capture, malformed/missing fields ignored, session ID filtering).
  - `internal/infra/driver/pi`: `nativeModel.ContextWindow` decoding, `message_end` usage extraction (`totalTokens` and sum fallback, skipping `aborted`/`error`), `get_session_stats` on open/resume/model-change/command (including `tokens: null` clear and non-fatal error handling).
  - `internal/infra/driver/codex`: `thread/tokenUsage/updated` decoding (`last.totalTokens` vs `total.totalTokens`, `modelContextWindow: null`, thread filtering, pre-bind buffering).
  - `internal/usecase/execution`: `ContextUsageUpdated` handling in `Starting`/`Ready`/`Working`/`Stopping`, deduplication no-op, and delegated `transitions.go` no-op.
  - `internal/repository/execution` & `inspection`: migration `024`, persistence across `releaseChat` and DB reopen, `NULL` round-trip on clear, and untouched `unchanged_controls` trigger.
  - `internal/controller/web`: `mapChat` with `Some` and `None`.
- **End-to-end `itestkit` tests (`tests/`):**
  - Extend managed Workbench / driver E2E cases to verify that driver usage updates appear in `GET /api/v1/web/tasks/{id}` (`chat.context_usage`) and survive idle handle release / reopen.
- **Web unit tests & live browser check:**
  - Vitest tests for `ContextUsageRing` and `Composer` (omitted when absent, tone thresholds `<70%` / `70-89%` / `>=90%`, `>100%` clamp, `Intl.NumberFormat` formatting, hover/click/focus popover + `Escape`, narrow toolbar spacing).
  - Visual browser verification in dark and light themes across desktop and narrow viewports (`0%`, `32%`, `75%`, `95%`, `100%`, and open popover).

## Performance and Resource Considerations

- **Database writes & SSE traffic:** Identical snapshots are deduplicated in `chatActor.event` before opening a SQLite transaction, and `transcriptStream` already throttles `task_changed` notifications with a 150ms trailing window. Each turn emits at most a few usage updates (one per model step), adding negligible SQLite and SSE overhead.
- **Pi RPC overhead:** `get_session_stats` runs only on discrete idle boundaries (open/resume, model change, standalone command), never per streaming chunk; live turn updates piggyback on already-streamed `message_end` frames with zero extra IPC round-trips.
- **Initial payload budget:** `GET /api/v1/web/tasks` list responses are unchanged; `WebContextUsage` adds two integers to `GET /api/v1/web/tasks/{id}` only when present.

## Rollout and Data Migration

- Migration `024_managed_context_usage.sql` runs automatically via `goose` on daemon startup, adding two nullable `INTEGER` columns (`context_used_tokens`, `context_limit_tokens`) to `managed_conversations`.
- Pre-existing managed chats start with `NULL` values (indicator omitted) and populate automatically on their next resumed session (immediately on Pi open via `get_session_stats`, or on the next reported usage update on ACP/Codex).
- No special deployment order or data backfill is required.

## Security Considerations

No material impact on authentication, access control, trust boundaries, or secrets. Token counts and model context window sizes are non-sensitive operational metrics already scoped to the existing Web Workbench Operator API surface.

## Overengineering and Overspecification Considerations

- **No synthetic token counting or fallback model-limit tables:** Computing local estimates or maintaining static model context-window tables would create maintenance drift and diverge from the actual CLI backend. Omitting the indicator when a backend does not report `(used, limit)` keeps the design simple and honest.
- **No Antigravity `/compact` suppression state machine:** Because the indicator is an orientation cue and the next turn immediately overwrites pre-compaction numbers, adding profile-specific `/compact` suppression hooks to shared ACP logic is disproportionate. (Pi's post-compaction clear comes for free from Pi's own `get_session_stats` returning `tokens: null`.)
- **No new SSE event type or polling loop:** Reusing `ExecutionCommitted -> task_changed -> overlayTask` avoids introducing a parallel live-delivery path.
- **Deliberately left to the implementer:** Exact SVG stroke width/radius tuning and pixel-level font sizing inside the `26×26px` ring (subject to visual legibility verification in Chromium), exact helper function decomposition inside each driver package, and exact `itestkit` fixture scenario structuring.

## Open Questions

No open questions.

## References

- [problem.md](problem.md) - Problem statement and boundary.
- [prd.md](prd.md) - Requirements and critical scenarios.
- [terms.md](terms.md) - Feature terminology.
- [docs/roadmap.md](../../../roadmap.md#rm25planned-context-window-usage-telemetry-in-managed-drivers-operator-api-and-web-workbench-composer) - Roadmap item `RM25`.
- [docs/guidelines/ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) - Web Workbench UI control and layout guidelines.
- [docs/artefacts/antigravity-acp-drivers-analysis.md](../../../artefacts/antigravity-acp-drivers-analysis.md) - Antigravity ACP `usage_update` observations.
