# Technical Solution: Manual Context Compaction in Web Workbench

## Problem Statement

See [problem.md](problem.md), [prd.md](prd.md), and [docs/roadmap.md](../../../roadmap.md#rm42implemented-manual-context-compaction-in-web-workbench) (`RM42`), including the approved dark and light UI designs ([dark](../../../artefacts/manual-compaction/dark.png), [light](../../../artefacts/manual-compaction/light.png)).

Managed Web Workbench chats need an end-to-end manual context compaction capability across every managed backend that supports native compaction (Pi RPC, Codex app-server, and Antigravity ACP) with strict busy-chat ordering (current reply -> compaction -> queued messages), preserved history/workflow/subagent links, a hard guarantee that `/compact` is never sent as an ordinary prompt, and both slash-menu and confirmed `Context window` pointer entry points.

## Proposed Solution

Model manual compaction as a dedicated managed chat operation (`chat.Compact`) backed by a consumer-owned optional driver capability (`execution.ManagedCompactor`), an identity-only durable `Compaction` slot on `chat.State` (stored in the existing `managed_operations` table with zero schema migrations), a dedicated JSON endpoint `POST /api/v1/web/tasks/{id}/compact` defined in TypeSpec, and explicit capability flags (`compact`, `can_compact`, `compacting`) on `WebControls`.

Separating `State.Compaction` from `State.Active` (which owns mid-turn `Steer` and idle `Native` commands) lets a compaction request be admitted while the orchestrator is busy—even alongside an active `Steer`—without interfering with the running turn. Because `State.CanSend()` requires `Compaction.IsNone()`, every queue-claim boundary (`settlementChange`, `readyChat`, queue edit/cancel-edit, and explicit resume) automatically yields to pending compaction before claiming queued messages. When compaction finishes successfully, `settleCompaction` clears the slot through `finishCompaction` and claims eligible queued work in the same SQLite transaction; every unsuccessful exit clears the slot and holds queued messages for explicit recovery.

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    UI["`**Web Workbench**
/compact or Context window Popconfirm`"] --> API["`**Operator API**
POST /api/v1/web/tasks/id/compact`"]
    API --> WB["`**Workbench Usecase**
idempotency + worktree check`"]
    WB --> EX["`**Execution Actor & Writer**
State.Compaction slot`"]
    EX --> READY{"`Chat state?`"}
    READY -->|"Ready"| RUN["`**Dispatch Compact**
ManagedCompactor.Compact`"]
    READY -->|"Working"| WAIT["`**Wait for TurnSettled**
CanSend=false blocks queue claim`"]
    READY -->|"Released"| OPEN["`**Open Handle**
openChat then readyChat`"]
    WAIT --> RUN
    OPEN --> RUN
    RUN --> DRV["`**Native Driver**
Pi / Codex / Antigravity ACP`"]
    DRV --> SETTLE["`**settleCompaction**
update receipt + claim eligible work or hold queue`"]
    SETTLE --> LIVE["`**SSE task_changed**
refresh controls + usage ring`"]
```

### Folder structure

No new top-level modules or package directories are introduced; changes extend existing layer owners cleanly:

```text
api/operator/
  main.tsp                                       # Existing: WebCompact, CompactTask endpoint, WebControls flags
internal/domain/chat/
  chat.go, controls.go, intent_kind.go           # Existing: Compact constants, State.Compaction, guards, HasCompactPrefix
internal/usecase/execution/
  interfaces.go, managed_interfaces.go           # Existing: ManagedCompactor interface, ManagedChange compaction fields
  chat.go, chat_commands.go, chat_events.go      # Existing: admission, busy/reopen scheduling, settlement, failure/recovery
  chat_actor.go, stop.go                         # Existing: actor dispatch, stop/interrupt attribution & handling
internal/usecase/workbench/
  service.go                                     # Existing: /compact ordinary-input rejection, command routing
internal/usecase/webmonitor/
  tasks.go                                       # Existing: taskCard working priority during active compaction
internal/repository/execution/
  viewrow/controls.go, controls.go, receipts.go  # Existing: load/save admitted compact operation in managed_operations
internal/repository/inspection/
  tasks.go                                       # Existing: project admitted compact presence onto navigation rows
internal/controller/web/
  controls.go                                    # Existing: CompactTask handler, mapControls compaction fields
internal/infra/driver/pi/
  managed.go, framing/lf_jsonl.go                # Existing: ManagedCompactor, CommandCompact constant
  submission/managed_prompt.go, managed_catalog.go  # Existing: Transport.Compact, capabilities.Compact
internal/infra/driver/codex/
  handle.go, framing/lf_jsonrpc.go               # Existing: ManagedCompactor, thread/compact/start method
  session/controls.go, submission/managed_compact.go # New file in existing package: compaction wait, usage scoping & settlement
internal/infra/driver/acp/
  interfaces.go, handle.go, managed.go           # Existing: CompactionProfile hook, ManagedCompactor, stale usage policy
  controls.go, protocol.go, submission/managed.go # Existing: capabilities.Compact, Compact RPC reusing Session.ClassifyTurn
  antigravity/profile.go                         # Existing: CompactionProfile implementation for Antigravity
web/src/
  api/types.ts, api/client.ts                    # Existing: compact Intent and POST /compact adapter
  state/useWorkbench.ts                          # Existing: reconcile & polling for compact receipt, draft preservation
  components/composer/
    commands.ts, Composer.tsx, Queue.tsx         # Existing: /compact menu entry, no-prompt guard, immediate submit
    ContextUsageRing.tsx, ManagedControls.tsx    # Existing: CompressOutlined icon, controlled nested Popconfirm, status label
  components/task/
    TaskActivity.tsx, TaskHeader.tsx             # Existing: live "Compacting context…" progress and working glyph
  styles.css                                     # Existing: .sf-context-header layout and active icon styling
```

### Data Models

#### Domain (`internal/domain/chat/`)

- Constants and errors:
  - `Compact = "compact"` (operation kind, included in `MayExecute`).
  - `compactCommand = "/compact"` (reserved command token).
  - `ErrReservedCompact = errors.New("use the compact action instead of sending /compact as a prompt")`.
- Pure helper `HasCompactPrefix(text string) bool`:
  - Splits `text` with `strings.Fields(text)` and returns `len(fields) > 0 && strings.EqualFold(fields[0], compactCommand)`.
  - Permits ordinary prose mentioning `/compact` later in a sentence while catching `/compact`, leading-whitespace `/compact`, `/compact <args>`, and case variants.
- `Capabilities` additions:
  - `Compact bool` — whether the live handle supports native context compaction.
- `State` additions and guard updates:
  - `Compaction mo.Option[string]` — identity-only operation ID of the pending or actively executing compaction (`None` when no compaction is admitted). The receipt digest covers the observed `epoch` and `capability_revision` validated at admission (`Current(req)`), while the receipt stores the assigned epoch as described under SQLite storage below. Runtime readiness and dispatch check live `Controls.Capabilities.Compact` instead of tracking a second mutable revision.
  - `CanSend()`: adds `s.Compaction.IsNone()`. This single invariant prevents direct `Send`, `settlementChange`, `readyChat`, queue `Edit`/`CancelEdit`, and explicit `Resume` from claiming queued messages ahead of compaction.
  - `ReadyIdle()`: adds `s.Compaction.IsNone()`. Keeps idle TTL, idle settings dispatch, and generic `Native` standalone commands from interfering with active compaction.
  - `CanQueue()`: becomes `!s.Stopping && (s.InFlight() || s.pendingStart() || s.Compaction.IsSome())` so operators can queue follow-up messages even while compaction is running or reopening.
  - `HasWork()`: adds `s.Compaction.IsSome()` so `Stop`, `Archive`, `Delete`, and checkout busy checks cover pending and running compaction.
  - `CanCompact() bool`: returns `!s.Stopping && s.Controls.Capabilities.Compact && s.Compaction.IsNone() && (s.Active.IsNone() || s.InFlight()) && (s.Status == Ready || s.Status == Working || (!s.Blocked && s.Status == Released))`.
  - `Compacting() bool`: returns `s.Status == Ready && s.Compaction.IsSome()` (actively executing compaction on a ready handle, distinct from pending behind a `Working` reply or `Starting` reopen).
  - `ReadyForCompaction() bool`: returns `!s.Stopping && s.Status == Ready && s.Active.IsNone() && s.Compaction.IsSome()`.

#### Usecase & Persistence (`internal/usecase/execution/`, `internal/repository/execution/`, `internal/repository/inspection/`)

- `ManagedChange` additions:
  - `CompactionResult string` — terminal disposition (`chat.Done`, `chat.Failed`, or `chat.Uncertain`) to persist for `prev.Compaction`.
  - `CompactionError string` — optional diagnostic for `prev.Compaction`.
- SQLite storage (no schema migration required):
  - Reuses the existing `managed_operations` table (`kind = 'compact'`, `disposition = 'admitted'`, `attempt_id = NULL`, `input = NULL`).
  - `receipts.go:changeTx` adds an explicit `case chat.Compact:` setting `receipt.Disposition = chat.Admitted`. `receipt.Epoch` and `managed_operations.epoch` hold the assigned handle generation (`state.Epoch`, including the rotated generation after a released-chat reopen); the caller's observed `epoch` and `capability_revision` guards are validated at admission (`v.Current(req)`) and hashed into the idempotency digest by `workbench.Service`.
  - Because `input IS NULL` and `attempt_id IS NULL`:
    - `viewrow.Controls` existing `Active` query (`disposition = 'admitted' AND input IS NOT NULL`) is unaffected.
    - `finishReceipts` (`kind IN ('create','open')` and `attempt_id = ? AND input IS NULL`) never touches compact rows.
  - `viewrow.Controls` runs one indexed lookup on `admitted_operations(owner, disposition)` for `kind = 'compact' AND disposition = 'admitted'` to populate `state.Compaction`.
  - `internal/repository/inspection/tasks.go` (`taskNavigation`) projects the same indexed admitted-compact lookup (`SELECT id FROM managed_operations WHERE owner=t.id AND kind='compact' AND disposition='admitted' LIMIT 1`) directly into `TaskRow`'s `chat.State.Compaction` so sidebar cards, project active indicators, and lifecycle active-work checks stay accurate without per-row queries or loading full controls/queues.
  - `controls.go:storeControls` persists `c.CompactionResult` / `c.CompactionError` for `prev.Compaction.OrEmpty()` **before** the unchanged-controls early return, independently of `c.ActionResult` so simultaneous `Steer` + pending `Compaction` settle atomically on failure or stop.
  - `Controls.Capabilities.Compact` persists naturally inside the existing `managed_chats.controls` JSON column (defaulting to `false` for pre-existing rows until reopened).

### Programming Interfaces

- `internal/usecase/execution/interfaces.go` (consumer-owned optional handle capability):
  ```go
  // ManagedCompactor compacts the active session's model context natively without ordinary turn delivery.
  type ManagedCompactor interface {
      Compact(context.Context) error
  }
  ```
  - Implemented with compile-time assertions by:
    - `internal/infra/driver/pi`: `*managedHandle`
    - `internal/infra/driver/codex`: `*handle`
    - `internal/infra/driver/acp`: `*handle`
  - `chatActor.available(caps)` clears `caps.Compact` if `a.handle` does not implement `ManagedCompactor`.
- `internal/infra/driver/acp/interfaces.go` (profile- and session-owned optional capability hooks):
  ```go
  // CompactionProfile optionally declares native context compaction support for an ACP profile.
  type CompactionProfile interface {
      // CompactionCommand returns the exact native command text sent over session/prompt.
      CompactionCommand() string
      // SuppressCompactionUsage reports whether usage_update notifications emitted during compaction are stale.
      SuppressCompactionUsage() bool
  }

  // CompactionSession optionally specializes compaction turn classification on the bound ACP session.
  type CompactionSession interface {
      ClassifyCompaction(in submission.TurnInput) submission.TurnOutcome
  }
  ```
  - Implemented by `internal/infra/driver/acp/antigravity`: `*profile` implements `CompactionProfile` (command `"/compact"`, `SuppressCompactionUsage() = true`) and `*launchSession` implements `CompactionSession` (running `ClassifyTurn` plus Antigravity's non-empty `end_turn` rejection rule entirely inside the Antigravity profile package, with zero provider-specific switches in shared `acp/submission`).
  - Not implemented by `internal/infra/driver/acp/generic`, so `acp.protocol.capabilities()` sets `caps.Compact = false` for generic ACP and `acp.protocol.compact` refuses calls on generic profiles.

### Contracts

#### Operator HTTP API (`api/operator/main.tsp`, regenerated via `task generate`)

- New request model:
  ```tsp
  /** Request manual native context compaction against the observed capability snapshot. */
  model WebCompact extends WebIntent {
    epoch: int64;
    capability_revision: int64;
  }
  ```
- New endpoint:
  ```tsp
  @post
  @route("/api/v1/web/tasks/{id}/compact")
  @operationId("CompactTask")
  @tag("web")
  op compactTask(@path id: string, @body input: WebCompact):
    { @statusCode status: 202; @body receipt: WebReceipt; }
    | { @statusCode status: 400; @body detail: WebCommandError; }
    | { @statusCode status: 409; @body detail: WebCommandError | WebWorkspaceError; }
    | { @statusCode status: 500; @body detail: WebCommandError; };
  ```
- `WebControls` additions:
  - `compact: boolean;` — whether this chat's backend supports native context compaction.
  - `can_compact: boolean;` — whether compaction can be requested in the chat's current state.
  - `compacting?: boolean;` — true while compaction is actively executing on a ready handle (omitted when false).
- No new SSE event kinds: commits continue to trigger `ExecutionCommitted -> task_changed -> GET /api/v1/web/tasks/{id}`.

### Behavior and Configuration

#### 1. Managed Chat Scheduling, Failure, Recovery, and Stop

- **Admission & Wake Binding (`chat.go`, `chat_commands.go`):**
  - `requiresActor(chat.Compact, status)` returns `status != chat.Released`.
  - The `chat.Compact` branch of `admitControl` requires `r.State.Current(req)` and `r.State.CanCompact()`, then sets `r.State.Compaction = mo.Some(i.ID)`.
  - If `v.Status == chat.Released`, `admit` calls `m.openChat(c)` and `CommandChat` starts the actor.
  - Immediate wake is computed directly inside the writer callback from the admitted state: `dispatch = admitted.Record.State.ReadyForCompaction()` (passed to `wakeChat` alongside `prepared`). `chat.Compact` is **not** added to `needsDispatch(receipt)`. Thus:
    - When `Ready`: `ReadyForCompaction()` is `true` -> wakes actor immediately.
    - When `Working`: `ReadyForCompaction()` is `false` -> does **not** wake the actor mid-turn (preventing duplicate dispatch of an awaiting-delivery `Steer`); compaction waits for `TurnSettled`.
    - When `Released`: `openChat` starts the actor, and `checkReady` wakes it after `readyChat`.
- **Ready / Reopen (`chat_actor.go:readyChat`, `checkReady`):**
  - After installing fresh capabilities, if `r.State.Compaction.IsSome()`:
    - If `!c.Record.State.Controls.Capabilities.Compact`: settle `Compaction` as `chat.Failed` (`"native context compaction is unavailable on this session"`) **and** call `c.Record.State.Hold(nil)` so any messages queued during reopen are held for explicit operator recovery instead of auto-running on uncompacted context.
    - Otherwise keep `Compaction` set (so `CanSend()` remains `false` and `Claim(false)` is skipped) and wake the actor from `checkReady` whenever `a.record.State.Status == chat.Working || a.record.State.ReadyForCompaction()`.
- **Turn Settlement (`chat_events.go:settlementChange`, `event`):**
  - On successful turn settlement, `c.Record.State.Claim(false)` returns `false` because `CanSend()` checks `Compaction.IsNone()`.
  - If `r.State.Stopping` is already true when a natural successful `TurnSettled` arrives with `r.State.Compaction.IsSome()`, settle the waiting compaction right there as `chat.Failed` (`"conversation stopped before compaction started"`) because the incoming `Working` state proves compaction never ran (preventing subsequent `stopChat` on `Ready` from misreporting it as `Uncertain`).
  - `chatActor.event` wakes the actor whenever `TurnSettled` leaves either `Delivery == execution.Preparing` or `ReadyForCompaction() == true`.
  - `chatActor.dispatch` checks `r.State.Active` first (for `Steer` during `Working` or `Native` during `Ready`), then `r.State.ReadyForCompaction()` (running `a.runCompaction` with dedicated `chatJob.compact` identity), before `Preparing` turns and idle settings.
- **Execution & Settlement (`chat_commands.go:runCompaction`, `settleCompaction`, `finishCompaction`):**
  - `runCompaction` checks live checkout liveness (`chatCheckout`), verifies `r.State.Controls.Capabilities.Compact` and `h.(ManagedCompactor)`, and calls `compactor.Compact(ctx)`.
  - `settleCompaction`:
    - `err == nil`: uses `finishCompaction` to clear `Compaction` and record `chat.Done`, then calls `Claim(false)` -> `begin(...)` to prepare eligible queued messages (preserving any existing `Paused` or `EditOwner` hold), and wakes the actor if a queued turn was prepared or idle settings are pending.
    - `RefusalError`: clears `Compaction`, sets `CompactionResult = chat.Failed` with `err.Error()`, calls `Hold(nil)` to pause queued messages for explicit recovery, and leaves the live handle healthy in `Ready`.
    - Non-refusal error: ignored if `r.State.Stopping` (Stop drain settles it); otherwise clears `Compaction`, sets `CompactionResult = chat.Uncertain` with `err.Error()`, and calls `Hold(nil)`.
    - `workspace.ErrWorktreeRemoved`: `finishJob`'s `checkoutUnavailable()` branch routes both `job.compact != ""` and open jobs with `a.record.State.Compaction.IsSome()` through `releaseUnavailableChat` (which settles compaction via `abandonCompaction` and holds queued work).
- **Unsuccessful Exits, Stop Attribution, and Restart Recovery:**
  - `abandonCompaction(c *ManagedChange, prev chat.State, hold bool)`: inspects `prev` **before** status changes. When `prev.Compaction.IsSome()`, clears `c.Record.State.Compaction`:
    - If `prev.Status == chat.Starting || prev.InFlight()` (compaction had not started): `CompactionResult = chat.Failed`, `CompactionError = "conversation stopped or failed before compaction started"`.
    - Otherwise (`prev.Status == chat.Ready`, compaction occupied the handle): `CompactionResult = chat.Uncertain`, `CompactionError = "lost session before context compaction was confirmed"`.
    - When `hold` is `true`, calls `c.Record.State.Hold(nil)` so no unsuccessful exit (shutdown, restart recovery, loss of capability, refusal) can ever silently release queued messages. Callers that already call `c.holdQueue()` (`failChat`, `releaseUnavailableChat`) pass `hold = false` so the queue is held once per transition; `stopChat` passes `hold = !input` (since `stopChat` calls `c.holdQueue()` only for an input).
  - **Stop attribution (`chat.go:Generation`, `stop.go:actionDisposition`, `interrupt`):**
    - `ManagedRecord.Generation()` populates `Action` from `Active` first, and from `Compaction` **only when `r.State.Compacting()`** (`Status == Ready && Compaction.IsSome()`).
    - Consequently, stopping a `Working` reply with a pending compaction settles the turn as `stopped` (Stop succeeds!) while independently marking the unstarted pending compaction receipt `failed`—never corrupting the Stop receipt into a failed Stop.
    - Stopping a `Ready` chat whose handle is actively executing compaction attributes `Generation.Action` to the compaction ID, and `actionDisposition` recognizes both `chat.Native` and `chat.Compact` (distinguishing clean stop vs natural completion/failure during drain).
    - `chatActor.interrupt` checks `a.jobs` non-blockingly for an already-completed compaction job, cancels `a.cancelWork()` so the driver's `Compact(ctx)` unblocks immediately, and lets `release` close the handle.
    - Startup Stop UI (`web/src/components/task/Stop.tsx`): retains the existing pre-ready startup exception (Stop appears once the reopened handle becomes `ready` and starts compacting; backend fencing and lifecycle Archive/Delete still cover `Starting`).
  - **Daemon restart (`restoreChats`):** a chat that crashed while `Starting` to compact (`canRecover() == true`) automatically reopens and compacts; a chat that crashed while `Ready` with active compaction is released with `CompactionResult = chat.Uncertain` and held queue (never blindly replayed). If `removedDuringRecovery` detects a removed checkout for a chat with an admitted `Compaction`, settle the admitted compaction via `abandonCompaction` and hold queued work without opening the removed checkout.
- **Never Send `/compact` as an Ordinary Prompt (Single-Owner Server Defense):**
  - `workbench.Service.command` is the single new-input rejection owner: rejects any new `Send`, `Queue`, `Edit`, `Steer`, or `Native` request where `chat.HasCompactPrefix(c.Text)` (or `Native` with `chat.HasCompactPrefix(c.Command)`) with `400 Bad Request` (`BindPrompt` remains focused on catalog skill binding).
  - `chat.State.CheckPrompts(messages []Message)` rejects any message (head or trailing) matching `HasCompactPrefix(m.Text)` with `chat.ErrReservedCompact`, preventing even pre-existing persisted queued `/compact` messages from entering ordinary submission on Resume or recovery while keeping the held queue editable.
  - `chatActor.available(caps)` filters out any advertised command matching `chat.HasCompactPrefix(c.Name)` in one single place across all drivers so `/compact` never collides with or routes through generic `Standalone` or `PromptBound` command lists.

#### 2. Driver Native Compaction Protocols

- **Pi (`internal/infra/driver/pi/`):**
  - `nativeRegistry.capabilities` sets `caps.Compact = true` for managed Pi sessions.
  - `Transport.Compact(ctx)`:
    1. Verifies idle session state via `t.idle(idleCtx)` under `framing.AckTimeout` (returns `RefusalError` on error).
    2. Sends `{"id":"<uuid>","type":"compact"}` via `t.request(ctx, call)` using caller `ctx` (unbounded by the 30s `AckTimeout` so LLM summarization completes; cancelled immediately on Stop/Close, and unblocked on reader loss through `PublishLoss` + actor teardown).
    3. Pi emits `compaction_end` (already handled in `rpc_stream.go` to emit `ContextUsageUpdated(None)` on committed non-aborted rewrite) and replies `{"type":"response","command":"compact","success":true/false,...}`. `decodeAcknowledgment` converts `success: false` into `RefusalError`.
    4. On success, calls `t.refreshUsage(ctx)` so any fresh stats reported by Pi update usage immediately (while `tokens: null` deduplicates cleanly against `compaction_end`).
- **Codex (`internal/infra/driver/codex/`):**
  - `session/controls.go:discover` sets `caps.Compact = true`.
  - `handle.Compact(ctx)` dispatches `compactCommand` to the protocol loop with caller `ctx` (not capped at `framing.RPCTimeout` for the full turn wait).
  - `submission.Compact(ctx)` (`internal/infra/driver/codex/submission/managed_compact.go`):
    1. Verifies managed thread is acquired, idle (`ActiveTurnID() == ""`), and healthy (`uncertain == nil`, `loss == nil`).
    2. Temporarily replaces `s.Transport.OnUsage` (restored via `defer`) with a local capture sink holding the latest valid `ContextUsage` emitted during the compaction turn without publishing it prematurely.
    3. Issues `thread/compact/start` (`{"threadId": thread}`) with a `framing.RPCTimeout`-bounded subcontext, collecting any early notifications while `Transport.Dispatch` continues answering server requests and routing usage into the local capture sink. Any JSON-RPC `framing.RPCError` returns `RefusalError`.
    4. Waits via `Transport.Receive(ctx, nil)` + `Transport.Dispatch` until `turn/completed` arrives for `s.thread` (tracking `turnID` from `turn/started` or `contextCompaction` items and recording it in `s.Seen`, without emitting ordinary chat `Output` or `TurnSettled` events).
    5. On `turn/completed`:
       - `"completed"`: publishes the captured `ContextUsage` once via the restored usage emitter (or `mo.None[chat.ContextUsage]()` if Codex completed without emitting a usable snapshot, clearing stale pre-compaction usage), then returns `nil`.
       - `"failed"`: discards captured usage (preventing failed local compaction `set_total_tokens_full` spikes from overwriting the ring) and returns `RefusalError` with the native turn/error diagnostic.
       - `"interrupted"`: discards captured usage and returns `RefusalError`.
    6. Any post-write indeterminate error while `ctx.Err() == nil` (for example, `thread/compact/start` start timeout expiring after write with stdout still open, or unexpected terminal status) sets `*s.Loss = err` so the handle retires cleanly instead of allowing subsequent turns on an indeterminate thread, while returning the raw error (`Uncertain` receipt + held queue). Cancelling `ctx` (Stop/Close) immediately exits `Receive`, discarding provisional usage and letting Stop own teardown.
- **ACP & Antigravity (`internal/infra/driver/acp/`, `internal/infra/driver/acp/antigravity/`):**
  - `antigravity`: `*profile` implements `acp.CompactionProfile` (`CompactionCommand() = "/compact"`, `SuppressCompactionUsage() = true`), and `*launchSession` implements `acp.CompactionSession` (`ClassifyCompaction(in)` runs `s.ClassifyTurn(in)` and treats non-empty `AccumulatedText` on `end_turn` as a compaction failure).
  - `acp.protocol.capabilities` sets `caps.Compact = true` only when `p.profile` implements `CompactionProfile` with a non-empty command.
  - `acp.protocol.compact(ctx)`:
    1. Verifies managed, idle (`!p.sub.Active()`), bound `p.sessionID != ""`, and `CompactionProfile` support.
    2. Sets `p.commandActive = true` and `p.suppressUsage = cp.SuppressCompactionUsage()` (both reset via `defer`). While `p.suppressUsage` is true, `controlUpdate` skips `observeUsage` (while still returning `false` so step boundaries reach the coalescer) so stale pre-compaction `usage_update` notifications are never published.
    3. Selects `classify := p.session.ClassifyTurn` (upgraded to `cs.ClassifyCompaction` when `p.session` implements `CompactionSession`) and calls `p.sub.Compact(ctx, p.rpc, p.sessionID, cp.CompactionCommand(), classify)` (sharing the bare `session/prompt` exchange with `State.Command`):
       - If `outcome.Failure != nil` and `outcome.NonResumable`: returns the raw failure and records `p.loss` (retiring the poisoned handle instead of keeping it as a healthy refusal).
       - On a correlated `framing.RPCError`, flushes buffered text and classifies the error. A non-resumable failure takes precedence; otherwise, the returned cause is `outcome.Failure` when present, or the original `err`. Only `refused("", err)`, evaluated against the original RPC error, wraps that cause in `RefusalError`. Non-correlated call errors are returned unchanged.
       - Without an RPC error, a resumable `outcome.Failure` or a stop other than `StopReasonEndTurn` yields `RefusalError`.
    4. On confirmed success, when `cp.SuppressCompactionUsage()` is true, emits `NewContextUsageEvent(epoch, mo.None[chat.ContextUsage]())` so known-stale pre-compaction usage is cleared until the next turn reports fresh usage (failed compaction retains prior usage).

#### 3. Web Workbench UI (`web/src/`)

- **API, Navigation & Journal (`api/types.ts`, `api/client.ts`, `state/useWorkbench.ts`, `components/composer/ManagedControls.tsx`, `components/task/`):**
  - Add `Intent` variant `{ kind: 'compact'; task: string; body: Body<'WebCompact'>; fromDraft?: boolean }`.
  - `submit` posts JSON to `/api/v1/web/tasks/{id}/compact`.
  - `useWorkbench.run` attaches `source = current.current.drafts[key]` **only** when `intent.kind === 'compact' && intent.fromDraft === true` (slash submission clears `/compact` from the composer on admission; pointer button preserves any unrelated unsent draft).
  - `reconcile` includes `'compact'` in `waiting` kinds so `useReceiptPolling` tracks the admitted operation to completion/failure while `blocking()` immediately unlocks the composer upon `202` admission.
  - `ManagedControls.tsx` maps `compact: 'Compacting context'`, surfacing backend failures inline with expandable `Technical details` and `Dismiss`.
  - `webmonitor/tasks.go:taskCard` maps `state.Compaction.IsSome()` to `workingStatus` ahead of historical `state.Outcome == Failed` (keeping `state.Status == chat.Failed` highest and leaving unrelated active-child precedence unchanged).
  - `TaskActivity.tsx` (`chatProgress`) shows `'Compacting context…'` when `chat.status === 'ready' && chat.controls?.compacting`; `TaskHeader.tsx` (`terminalState`, `iconState`, and `ChatNotice`) suppresses historical terminal labels, shows `workingLabel`, and does not infer lost continuity (`Start a new chat to continue.`) while `chat?.controls?.compacting` is true (preserving the prior diagnostic in context without advising abandoning a live compacting chat).
- **Slash Menu & Composer (`components/composer/commands.ts`, `Composer.tsx`, `Queue.tsx`):**
  - Helper `hasCompactPrefix(text: string)` (`leadingToken(text.trimStart()).toLowerCase() === '/compact'`) and `compactCommandOption = { name: '/compact', kind: 'standalone', source: 'subfleet', description: 'Compact conversation context' }`.
  - `Composer` memoizes the augmented `commands` list (`useMemo`) with `compactCommandOption` whenever `controls?.compact` is `true` so `DraftEditor` does not close an open slash menu on unrelated re-renders, and passes `canCompact={!disabled && !!controls?.can_compact}` to `ContextUsageRing`.
  - In `Composer.primary()`:
    - Check `hasCompactPrefix(text)` **before** ordinary `Send`/`Queue`/`Steer` and generic standalone branches:
      - If `!controls?.compact`: `label: 'Compact'`, `disabled: true`, `issue: 'This chat does not support context compaction.'`
      - Else if trailing arguments exist: `label: 'Compact'`, `disabled: true`, `issue: '/compact does not take arguments.'`
      - Else if `draft.images.length > 0`: `label: 'Compact'`, `disabled: true`, `issue: 'Remove images to compact context.'`
      - Else: `label: 'Compact'`, `disabled: disabled || !controls.can_compact`, `run: () => void work.run({ kind: 'compact', task: id, body: { epoch, capability_revision: controls.capability_revision }, fromDraft: true })`.
    - Guard the `Steer` label branch on `chat.status === 'working'` so queueing while `compacting` on a `ready` handle displays `Queue ↵`, not `Steer ↵`.
  - Submitting `/compact` runs immediately without confirmation and never opens either context popover.
  - In `Queue.tsx`: if `hasCompactPrefix(edit.text)`, set inline validation `issue: 'Use /compact in the main composer instead of a queued message.'` so queued-message edits can never save `/compact`.
- **Context Window Popover & Nested Popconfirm (`components/composer/ContextUsageRing.tsx`, `styles.css`):**
  - Props: `{ usage, compactSupported, canCompact, onCompact }`.
  - Ring trigger remains a non-focusable `<span className="sf-context-ring">` with `<meter>`, identical geometry and tone thresholds.
  - Controlled state `popoverOpen` and `confirmOpen`; when `!canCompact && confirmOpen`, reset `confirmOpen` to `false` (matching `Composer`'s render-time state reset so availability returning later cannot unexpectedly resurrect an old confirmation):
    - Outer `Popover`: uses `trigger={['hover', 'click']}` on `(hover: hover)` devices and `trigger="click"` on non-hover touch devices, `open={popoverOpen || confirmOpen}`, and pins hover-leave dismissal while `confirmOpen` is active, right after `Cancel`/`Escape` dismisses the portaled `Popconfirm` under the pointer, or after a hybrid touch tap until non-touch re-entry, ring re-tap, or click-away.
    - Title: `<div className="sf-context-header" ref={headerRef}><span>Context window</span>{compactSupported && <Popconfirm ...><IconButton label="Compact context" icon={<CompressOutlined />} disabled={!canCompact} data-open={confirmOpen || undefined} /></Popconfirm>}</div>`.
    - Inner `Popconfirm`: `placement="topRight"`, `title="Compact context?"`, `description="The assistant may forget some details."`, `okText="Compact"`, `cancelText="Cancel"` (primary blue `Compact` button, default AntD warning icon, matching `dark.png` and `light.png`), `afterOpenChange` focusing `Cancel`, `usePopconfirmEscape` closing only `Popconfirm` and returning focus to the icon button.
    - AntD v6 `Popconfirm.onOpenChange(next)` receives only a boolean and updates `confirmOpen`. While either overlay is open, a capture-phase document `pointerdown` listener closes both only when the target is outside `.ant-popconfirm`, the usage `.ant-popover`, and the trigger ring. Clicking `Cancel` or pressing `Escape` closes only `Popconfirm`.
    - `Popconfirm.onConfirm`: immediately closes both `confirmOpen` and `popoverOpen`, then calls `onCompact()` (running `kind: 'compact'` with `fromDraft: false`).
  - Usage prop updates never mutate `popoverOpen` or `confirmOpen`, ensuring fresh usage updates the ring without opening or reopening either popover.

## Performance and Resource Considerations

- No additional background polling loops, timers, or SSE event types; reuses existing `ExecutionCommitted -> task_changed` invalidation and `useReceiptPolling` while an operation is admitted.
- Indexed SQLite lookup on `admitted_operations(owner, disposition)` in `viewrow.Controls` and `taskNavigation` adds negligible overhead with zero per-row N+1 queries and no payload growth on list responses.
- Frontend adds only one Ant Design icon (`CompressOutlined`, already in `@ant-design/icons` vendor chunk) and minimal JSX in `ContextUsageRing`, staying within `web/vite.config.ts` startup budgets.

## Rollout and Data Migration

- No SQLite schema migration is needed: `managed_operations` already has all required columns (`id, kind, target, digest, owner, epoch, disposition, capability_revision, diagnostic`), and `managed_chats.controls` JSON defaults missing `compact` booleans to `false`.
- Pre-existing idle-released chats created before this update learn `compact: true` on their next open/resume without backfill.

## Security Considerations

No changes to authentication, authorization, MCP bridge tokens, or Antigravity credential handling. Manual compaction reuses the existing managed chat session and Operator Web API trust boundary.

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *Separate identity-only `State.Compaction` slot instead of reusing `State.Active`:* Reusing `State.Active` would prevent admitting compaction during an active `Steer` (or steering after scheduling compaction while busy) and would conflate `input IS NOT NULL` active-action queries. An optional string ID on `chat.State` eliminates those conflicts with zero SQLite migrations.
  - *On-demand reopen for `Released` chats:* Idle TTL automatically releases inactive handles while `ContextUsageRing` remains visible. Reusing `m.openChat(c)` matches `Send` and avoids leaving operators with a dead compaction button after idle TTL.
  - *Argument-free `Compact(context.Context) error`:* Codex `thread/compact/start` takes no instructions and Antigravity ACP treats trailing text after `/compact` as a new turn. Keeping compaction argument-free avoids backend divergence and prevents accidental prompt delivery.
  - *Codex operation-scoped usage capture:* Scopes `OnUsage` locally inside `managed_compact.go` during the serialized compaction turn so failed compactions cannot overwrite the ring and successful compactions without fresh telemetry clear stale numbers—without altering the shared event model.
  - *No dedicated compaction transcript card or toast:* `RM42` updates the ring on fresh usage without extra popovers or timing details; failures reuse existing inline `OperationStatus` recovery.
- **Accepted limitations:**
  - *Conservative ambiguity on `Ready` crash:* If the daemon crashes while a chat is `Ready` with an admitted compaction, the operation settles as `Uncertain` with the queue held rather than automatically replaying, because a second write-ahead phase cannot prove whether the external CLI already compacted.
  - *Pre-existing released chats:* Chats released before this feature existed have no stored `compact: true` capability and learn support on their next open/resume rather than probing every stored chat or hardcoding driver names in shared layers.
  - *Startup Stop visibility during compaction reopen:* Retains the existing startup Stop exception while the handle opens (bounded by readiness timeout); Stop becomes visible as soon as compaction executes on the ready handle, and backend fencing/lifecycle still cover `Starting`.
- **Overall assessment:** Every added abstraction (`ManagedCompactor`, `CompactionProfile`, `State.Compaction`, `POST /compact`) maps 1:1 to a real architectural boundary or requirement without speculative generalizations.
- **Implementation discretion:** Exact helper function decomposition within each driver package, exact CSS spacing/padding inside `.sf-context-header` (visually verified against `dark.png` and `light.png`), and test fixture file organization are left to the implementer.

## Open Questions

No open questions.

## References

- [problem.md](problem.md) - Problem statement.
- [prd.md](prd.md) - Requirements and critical scenarios.
- [terms.md](terms.md) - Feature terminology.
- [docs/roadmap.md](../../../roadmap.md#rm42implemented-manual-context-compaction-in-web-workbench) - Roadmap item `RM42`.
- [docs/artefacts/manual-compaction/dark.png](../../../artefacts/manual-compaction/dark.png) and [light.png](../../../artefacts/manual-compaction/light.png) - Approved UI designs.
- [docs/guidelines/ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) - UI control and nested confirmation guidelines.
- [docs/specs/features/web-workbench-context-usage/solution.md](../web-workbench-context-usage/solution.md) - Existing context usage architecture (`RM25`).
