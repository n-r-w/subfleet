# Technical Solution: Seamless Starting-Chat Composer and Image Attachments (ISS.40)

## Problem Statement

See [problem.md](problem.md) and [prd.md](prd.md).

During the `starting` phase of a newly created or reopened managed chat:
- Backend admission and projection return `can_send: false`, `can_queue: true`, and zero image limits (`controls.images` omitted), causing Web Workbench to show `Queue ↵`, hide `Attach images`, reject pasted images with `Queue: Images unavailable. Remove images or change the model.`, and reject API uploads with `409 Conflict`.
- Reopening a chat retains prior-epoch `Controls.Capabilities` in SQLite until readiness, surfacing stale models/image limits and allowing `CanSteer()` (which checks `CanQueue()` instead of `InFlight()`) to falsely report `can_steer: true` during `starting`.
- Post-discovery or startup refusal of a pending `Send` waits up to 3 seconds for periodic receipt polling before surfacing `<Recovery>` / `Restore draft`, and restoring a draft with images onto a `failed` chat triggers a spurious `Images unavailable` alert on a disabled composer.

## Proposed Solution

Keep the existing OpenAPI schema, multipart upload path, cold-send pending-message display, and failure recovery mechanisms intact, and fix the lifecycle invariants across four focused boundaries: (1) domain state predicates and provisional host image budget in `internal/domain/chat`, (2) capability-epoch lifecycle and starting-send admission in `internal/usecase/execution`, (3) control projection in `internal/controller/web`, and (4) failure reconciliation and disabled-state alert suppression in Web Workbench.

### 1. Domain State Predicates and Provisional Host Image Budget (`internal/domain/chat`)

#### 1.1 Starting-Phase Lifecycle Predicates
Use the durable predicate `s.Status == Starting && s.Delivery == execution.Preparing` to distinguish a `starting` chat that already has a pending direct turn (admitted during `starting` or via cold-send from `released`) from an idle `starting` chat (newly created with `Delivery == ""`, or reopened after a prior terminal attempt with `Delivery` in `"" | acknowledged | refused | uncertain | canceled`):

- **`State.PendingStart()`** (unexported or exported helper if reused): `s.Status == Starting && s.Delivery == execution.Preparing`.
- **`State.CanSend()`** (`internal/domain/chat/chat.go`):
  ```go
  !s.Stopping && s.Active.IsNone() &&
      (s.Status == Ready ||
          (s.Status == Released || s.Status == Starting && s.Delivery != execution.Preparing) && !s.Blocked)
  ```
  - Idle `starting` chat -> `CanSend() == true`, allowing direct `Send` and `/workflow` (`CanSelectWorkflow() == s.CanSend()`, since `chat_handle.go` reloads workflow guidance on `submit`).
  - `starting` chat with pending turn -> `CanSend() == false`.
- **`State.CanQueue()`** (`internal/domain/chat/controls.go`):
  ```go
  !s.Stopping && (s.InFlight() || s.Status == Starting && s.Delivery == execution.Preparing)
  ```
  - Idle `starting` chat -> `CanQueue() == false` (composer displays `Send ↵`).
  - `starting` chat with pending turn -> `CanQueue() == true` (composer displays `Queue ↵` for follow-up messages).
- **`State.CanSteer()`** (`internal/domain/chat/controls.go`):
  ```go
  !s.Stopping && s.InFlight() && s.Delivery == execution.Acknowledged && s.Controls.Capabilities.Steer && s.Active.IsNone()
  ```
  - Tightened from `s.CanQueue()` to `s.InFlight()` so steering is strictly limited to an acknowledged running turn (`Status == Working`) and can never evaluate to `true` during `Starting`.
- **`State.CanResume()` and `State.Claim(false)`** (`internal/domain/chat/controls.go`):
  - Require `s.Status != Starting` (in addition to `s.CanSend()`), so resuming or auto-claiming an existing queue while already `Starting` waits for `readyChat` to publish real discovered capabilities and evaluate real `Overflow()`. (`Released` chats continue to allow `Resume` and edit-triggered claims against retained capabilities before launch.)
  - `Edit`, `CancelEdit`, `Withdraw`, and `Pause` continue to work during `Starting`; releasing an edit hold simply leaves the queue ready for `readyChat` to claim atomically once startup completes.
- **`State.PauseOnOverflow()`** (`internal/domain/chat/controls.go`):
  - Evaluates head-group overflow independently of `Claim(false)`: when `len(s.Queue) > 0 && !s.Controls.Paused && s.Overflow() != ""`, sets `s.Controls.Paused = true` and increments `s.Controls.QueueRevision`.
  - Preserves queue membership, FIFO head grouping, and any active `EditOwner` (unlike `Hold(nil)`, which clears `EditOwner`).
- **Model-scoped encoded overflow (`Controls.EncodedOverflowModel`)** (`internal/domain/chat/controls.go`):
  - Store `EncodedOverflowModel string` alongside `EncodedOverflow string` in `chat.Controls` (serialized in `managed_chats.controls` JSON).
  - `RecordOverflow(model, diagnostic)` stores both `EncodedOverflow` and `EncodedOverflowModel` when `model == s.QueueModel()`.
  - `State.ApplyCapabilities(caps Capabilities)` updates `s.Controls.Capabilities = caps` and clears `EncodedOverflow` / `EncodedOverflowModel` only when a real capability snapshot is published (`caps.Revision > 0`) and `s.Controls.EncodedOverflowModel != s.QueueModel()` (distinguishing an unnamed model `""` on a published snapshot from the absence of a snapshot during `Starting`).
  - `Select(r)` and head-mutating `updatePending` also clear both `EncodedOverflow` and `EncodedOverflowModel`.

#### 1.2 Single-Owner Image Budget (`HostImageLimits` and `State.ImageBudget`)
Introduce one domain owner for operator admission and UI projection image budgets in `internal/domain/chat/images.go`:

- **`hostImageLimits() ImageLimits`** (unexported helper): returns `ImageLimits{Count: MaxImages, Bytes: MaxTotalBytes}`.
- **`State.ImageBudget(steer bool) ImageLimits`**:
  - When `!steer && s.Status == Starting && s.Controls.Capabilities.Revision == 0`: returns `HostImageLimits()`.
  - Otherwise delegates to `s.Controls.Capabilities.ImageBudget(choice, steer)` where `choice` is `Effective` for steer and `Desired.OrElse(Effective)` for non-steer.
- **`State.ResolveImages(kind string, r Request)`** (`internal/domain/chat/images.go`): replace direct `caps.ImageBudget(...)` call with `s.ImageBudget(kind == Steer).Check(parts)`.
  - `Native` commands still reject images.
  - `Edit` with retained-only IDs (`!hasUploads`) continues to bypass budget check until dispatch/claim.
  - `Send`, `Queue`, and `Edit` with new uploads during `Starting` validate against `HostImageLimits()` (complementing HTTP multipart host validation in `internal/controller/web/upload.go`).
- **`State.Overflow()`** (`internal/domain/chat/controls.go`): check `s.ImageBudget(false).CheckGroup(s.prefix())` so reopened `starting` chats with existing queued images do not produce false `"images unavailable"` warnings before capability discovery completes.
- **Strict dispatch validation unchanged**: `chatActor.submit` (`internal/usecase/execution/chat_handle.go`) and `inputBarrier` (`internal/usecase/execution/chat_events.go`) continue calling `caps.ImageBudget(...)` directly after `readyChat`, ensuring no message is ever sent to a backend driver without positive model capability proof.

### 2. Usecase Lifecycle: Starting-Send Admission & Capability Epoch Isolation (`internal/usecase/execution`)

#### 2.1 Preserving `Status == Starting` When Admitting Direct `Send` During Startup
In `managedRuntime.admit` (`internal/usecase/execution/chat_commands.go`):
- `admitControl` handles `chat.Send` via `begin(r, []chat.Message{msg}, false)`, which increments `AttemptID`, sets `Delivery = execution.Preparing`, sets `r.Messages`, freezes `r.Selection`, and sets `Status = Working`.
- Right after `admitControl`:
  - When `v.Status == chat.Released && c.Record.State.InFlight()`: existing cold-send path calls `m.openChat(c)` (which starts a new actor, sets `Status = Starting`, and clears prior-epoch capabilities).
  - When `v.Status == chat.Starting && c.Record.State.InFlight()`: restore `c.Record.State.Status = chat.Starting` (without calling `m.openChat`, since the current epoch's actor launch is already running).
- Invariant preserved: `checkReady` (`chat_actor.go`) only runs when `a.record.State.Status == chat.Starting`. Keeping `Status = Starting` guarantees `readyChat` runs after both `a.open` and MCP `tools/list` finish, installs filtered capabilities, transitions `Status` to `Working` (because `Delivery == Preparing`), and wakes `dispatch` -> `submit`.
- Daemon restart recovery (`canRecover` / `shutdownChat`) already preserves `Status == Starting && Delivery == Preparing` intact, so restarting the daemon mid-startup still recovers and dispatches the pending turn.
- If `a.open` fails or times out after `Send` was admitted, `failChat` already resolves `Delivery == Preparing` to `Delivery = Refused`, `Outcome = Failed`, `Status = Failed`, and marks both the open receipt and the `Send` receipt `failed`.
- If `submit` fails after readiness (for example, the discovered model rejects images or has a stricter image budget), `job.failedSubmission` already calls `failChat` + `retainHandle`, keeping the live handle in `Status = Ready` with the newly discovered capabilities, setting `Delivery = Refused`, and marking the `Send` receipt `failed`.

#### 2.2 Clearing Prior-Epoch Capabilities and Atomic Publication at Readiness
- **`openChat`** (`internal/usecase/execution/chat.go`): clear `c.Record.State.Controls.Capabilities = chat.Capabilities{}` when entering `Starting`.
  - `Controls.Desired`, `SettingsRevision`, `UsedRevision`, `EncodedOverflow`, `EncodedOverflowModel`, `Queue`, `Paused`, and `EditOwner` are preserved.
  - `releaseChat` is NOT changed, so `Released` chats continue to retain prior-epoch capabilities until reopened or cold-sent.
- **Single-source capability progress in `chatActor`** (`internal/usecase/execution/chat_actor.go`, `chat_events.go`, `chat.go`):
  - Replace `discovered bool` with `pendingCaps mo.Option[chat.Capabilities]` on `chatActor` (owned exclusively by the single-goroutine actor pump).
  - In `replaceCapabilities(r, caps)`:
    - Reject `caps.Revision <= 0`; strip reserved command names (`/new`, `/workflow`, `/stop`).
    - When `r.State.Status == chat.Starting`: ignore if `a.pendingCaps` already holds a revision `>= caps.Revision`; otherwise store `a.pendingCaps = mo.Some(caps)` and return an empty `ManagedChange{}` (no premature SQLite row update or SSE broadcast of unfiltered capabilities).
    - When `r.State.Status != chat.Starting`: reject `caps.Revision <= r.State.Controls.Capabilities.Revision`, filter with `a.available(caps)`, and apply via `c.Record.State.ApplyCapabilities(caps)`.
  - In `readyChat(r)`:
    - Install `a.available(pending)` via `c.Record.State.ApplyCapabilities(...)` when `a.pendingCaps` is `Some`, or reset `c.Record.State.Controls.Capabilities = chat.Capabilities{}` when `None`.
    - Transition `Status = Ready`, then call `c.Record.State.PauseOnOverflow()` **before** branching on `Delivery == Preparing` vs `Claim(false)`, so an oversized head queue group immediately enters a persisted recovery pause (even when no capability snapshot was announced during startup, or while a pending direct turn transitions to `Working`, or while an editor holds `EditOwner`).
    - Transition to `Working` (if `Delivery == Preparing`) or call `c.Record.State.Claim(false)`.
    - Clear `a.pendingCaps = mo.None[chat.Capabilities]()` in `checkReady` once `a.apply(ctx, a.readyChat)` commits cleanly, so no stale buffered catalog lingers on the actor.
  - Consequence: throughout the entire `Starting` phase, `Controls.Capabilities` is consistently empty (`Models: []`, `Commands: []`, `Steer: false`, `Revision: 0`, `Effective: None`), eliminating mid-startup unfiltered capability flicker, stale model dropdowns, and spurious `Steer` buttons. When `readyChat` commits, handle-filtered capabilities and any head-group overflow pause become visible atomically with `Ready`/`Working`.

### 3. Controller Projection (`internal/controller/web/controls.go`)

Update `mapControls(s chat.State)` to delegate image limit projection to the single domain owner:
- `Images: imageLimits(s.ImageBudget(false))`
- `SteerImages: imageLimits(s.ImageBudget(true))`

Because `controls.images` now carries `HostImageLimits()` during `Starting`:
- `Composer.tsx` automatically renders `+ -> Attach images` and validates pasted/picked images against host limits.
- `Queue.tsx` automatically renders the attachment paperclip during queue edits and validates new uploads against host limits.
- No frontend copy of host image limit constants is needed.

### 4. Frontend Reconciliation and Composer Failure Hygiene (`web/src/`)

- **Immediate authoritative receipt check on settled attempts (`web/src/state/useWorkbench.ts`, `web/src/state/useReceiptPolling.ts`)**:
  - Keep the existing `delivery === 'acknowledged'` fast path in `useWorkbench.ts` unchanged.
  - Do NOT synthesize failed/stopped receipts from mutable `snapshot.chat.error` (which may reflect a later reopen or handle-close diagnostic rather than the specific failed operation).
  - Instead, pass a lightweight trigger signal derived from terminal snapshot evidence (`delivery` in `'refused' | 'uncertain' | 'canceled'` or `status === 'failed'`, scoped by `task.id` and `attempt_id`, without requiring equal epochs since daemon recovery can rebind the same attempt) into `useReceiptPolling` so matching pending `send`/`resume` entries immediately call the authoritative `fetchReceipt(op.id)` (`GET /api/v1/web/operations/{id}`) instead of waiting for the 3-second polling timer.
  - Result: on startup failure or post-discovery image rejection, the authoritative operation-specific `disposition`, `delivery`, and `error` settle immediately on the first SSE `task_changed` refresh, surfacing `<Recovery>` (`Original message` with text + image thumbnails and `Restore draft`) without duplicating `ChatNotice`'s error text and without risking misattributed diagnostics across tabs or reopens.
- **Keep recovery actions visible and unclipped (`web/src/components/ManagedControls.tsx`, `web/src/styles.css`)**:
  - Render `Restore draft` beside `Dismiss` in `.sf-recovery-actions` outside the collapsed `Original message` disclosure, and raise `.sf-composer-status` `max-height` to `30vh` so expanded image previews and recovery buttons remain fully visible without clipping on desktop and mobile viewports.
- **Suppress composer validation alert when chat is `failed` (`web/src/components/Composer.tsx`)**:
  - When `failed` is `true` (`chat.status === 'failed' && !can_send && !working`), the composer is disabled awaiting `Resume chat` / `Retry launch` and no model selector is available.
  - Omit `action.issue` when `failed` is `true`, so restoring a draft with images onto a failed chat does not flash `Send: Images unavailable. Remove images or change the model.` before the user clicks `Resume chat`.
- **Reused existing UI behavior (no structural changes needed)**:
  - `TaskActivity.tsx` (`pendingSend` + `LiveActivityFooter`) already renders tab-owned admitted `chat.status === 'starting' && chat.delivery === 'preparing'` messages (text + image thumbnails + `Sending` badge) in the chat stream alongside `Preparing <configuration>…`.
  - `Settings.tsx` already hides the interactive model dropdown when `controls.models` is empty and renders any preserved `controls.desired` as quiet static text (`.sf-settings-static`).
  - `Composer.tsx` already switches between `Send ↵` (`!working`) and `Queue ↵` (`working`) based on `controls.can_queue`, and hides `Steer ↵` when `controls.steer` is `false`.

### 5. Deliberate Scope Boundaries and Accepted Limits

- **Pre-acknowledgment `Steer` label during `working` (`Composer.tsx:124`)**: Changing `Composer.tsx` to switch its button label from `Steer` to `Queue` during the brief `working/preparing` or `working/dispatching` window (or during an active action) is intentionally left out of scope for ISS.40. That behavior occurs after `starting` completes, is explicitly covered by existing `Composer.test.tsx` intent-retargeting coverage, and avoids button-label flicker at turn start; during `starting`, clearing `Capabilities` guarantees `controls.steer` and `controls.can_steer` are `false`, so `Steer` never renders during `starting`.
- **No new header `Open` button for `released` chats**: `TaskHeader.tsx` only displays `Resume chat` / `Retry launch` for `failed` chats; `released` chats continue to use direct cold-`Send` in the Web UI and `POST /open` in the Operator API.

## Performance and Resource Considerations

- Buffering `CapabilitiesChanged` in memory during `Starting` avoids premature database row updates and redundant SSE `task_changed` broadcasts during chat launch.
- Triggering an immediate `fetchReceipt(op.id)` on terminal snapshot evidence costs one targeted read per failed/canceled attempt instead of waiting for periodic polling timers.
- No additional memory, storage, or network overhead.

## Rollout and Data Migration

- No database migrations, configuration changes, or OpenAPI schema changes.
- Adding `EncodedOverflowModel` to `chat.Controls` JSON requires no backward-compatibility handling (new project).
- On daemon restart, `ResumeChats` reopens recoverable `Starting` conversations via `openChat` (clearing prior capabilities and launching a fresh actor).

## Security Considerations

- Host upload validation (`internal/controller/web/upload.go`: `MaxBytesReader`, 60-second deadline, magic-byte PNG/JPEG verification, pixel limit, full decode) remains unchanged on every multipart endpoint (`messages`, `queue`, `queue/{item}`). *(Outdated: the controller-level 60-second read deadline was later removed when the daemon moved to a uniform server-wide `ReadTimeout: 60s` in [http_runtime.go](../../../../internal/app/http_runtime.go) and [service.go](../../../../internal/app/service.go).)*
- Backend dispatch (`submit` and `inputBarrier`) continues to enforce strict per-model `Capabilities.ImageBudget` checks before any bytes reach a managed driver.
- No impact on authentication, access control, secrets, or trust boundaries.

## Overengineering and Overspecification Considerations

- All proposed changes extend the existing owners (`chat.State`, `managedRuntime`, `chatActor`, `mapControls`, `useWorkbench`, `Composer`) without introducing new abstractions, endpoints, frontend constants, or parallel validation logic.
- Implementation details left to the implementer: exact helper naming/signatures inside `internal/domain/chat`, exact unit/integration/e2e test structuring and helper reuse, and minor refactorings inside touched functions to keep files concise and lint-clean.

## Open Questions

No open questions.

## References

- [problem.md](problem.md) - ISS.40 problem statement.
- [prd.md](prd.md) - ISS.40 functional and non-functional requirements and critical scenarios.
- [internal/domain/chat/chat.go](../../../../internal/domain/chat/chat.go) - Chat lifecycle state and `CanSend`.
- [internal/domain/chat/controls.go](../../../../internal/domain/chat/controls.go) - `CanQueue`, `CanSteer`, `CanResume`, `Overflow`, `Claim`.
- [internal/domain/chat/images.go](../../../../internal/domain/chat/images.go) - Host image limits, `ImageBudget`, `ResolveImages`.
- [internal/usecase/execution/chat.go](../../../../internal/usecase/execution/chat.go) - `openChat`.
- [internal/usecase/execution/chat_commands.go](../../../../internal/usecase/execution/chat_commands.go) - `admit` and `begin`.
- [internal/usecase/execution/chat_actor.go](../../../../internal/usecase/execution/chat_actor.go) - `chatActor`, `checkReady`, `readyChat`, `failedSubmission`.
- [internal/usecase/execution/chat_events.go](../../../../internal/usecase/execution/chat_events.go) - `replaceCapabilities`, `failChat`, `retainHandle`.
- [internal/controller/web/controls.go](../../../../internal/controller/web/controls.go) - `mapControls`.
- [web/src/state/useWorkbench.ts](../../../../web/src/state/useWorkbench.ts) - Pending operation reconciliation.
- [web/src/components/Composer.tsx](../../../../web/src/components/Composer.tsx) - Composer controls and validation alert rendering.
