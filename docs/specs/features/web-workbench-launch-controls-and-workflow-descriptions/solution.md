# Technical Solution: Web Workbench Launch Controls, Starting-State Continuity, Catalog Refresh, and Workflow Descriptions

## Problem Statement

See [problem.md](problem.md) (`PRM.01`: `PRB.01`, `PRB.01.1`, `PRB.02`, `PRB.03`; `PRM.02`: `PRB.04`, `PRB.05`), [terms.md](terms.md), approved requirements and critical scenarios in [prd.md](prd.md) (`FRQ.01`-`FRQ.08`, `NRQ.01`-`NRQ.03`, `SCN.01`-`SCN.13`), and the approved conceptual UI mockup in [mockup.html](mockup.html).

Core technical challenges addressed by this design:
- **No pre-launch or startup-period model visibility and selection:** `GET /api/v1/web/launch-options` exposes only orchestrator names, `POST /api/v1/web/tasks` accepts no launch model/thinking choice, and newly created chats enter `Starting` with empty `Capabilities` and `CanSend() == false`, blocking both model changes and first-prompt submission until assistant initialization completes.
- **No durable per-orchestrator catalog cache or remembered defaults:** Runtime selections live only in per-chat records (`managed_chats.controls`) and ephemeral React refs, with no durable cache, no static-config-change reset, and no backend-binding invalidation.
- **Session-coupled discovery without refresh:** Drivers discover models only during live session startup, with no side-effect-free pre-session probe or live-handle refresh capability.
- **Opaque workflow pickers:** Mandatory `workflow.Definition.Description` values are dropped in `catalog.Service.LaunchOptions` before reaching **New chat** (`Launch.tsx`) and the chat header's **Choose workflow** modal (`WorkflowPicker.tsx`), and `WorkflowPicker`'s confirmation view lacks consistent header/footer structure.

## Proposed Solution

The solution extends Subfleet's Clean Architecture layers through existing consumer-owned ports without introducing import cycles, duplicate state machines, or provider branching in shared layers:

1. **Durable per-orchestrator state in SQLite (`managed_orchestrator_state`)** stores each named orchestrator configuration's non-secret backend binding fingerprint, cached model/thinking/image catalog snapshot with freshness timestamp, remembered `(model, thinking)` selection, and the reconciled static `(model, thinking)` baseline that acts as the write-side concurrency guard across reloads.
2. **Unified `Starting`-state continuity and pre-write recovery in `domain/chat` and `usecase/execution`** separates static configuration policy, explicit launch override, mutable per-turn `Desired`, and frozen attempt selection; seeds new chats once at creation with provisional cached capabilities; enables settings edits and first-prompt submission during `Starting` via `pendingStart` (`Status == Starting && Delivery == Preparing`); and routes any definitely-unsent selection or image rejection (at readiness, selection readback, or the pre-write barrier) through one non-failure return-to-queue hold transition with explicit recovery projection.
3. **Optional driver capabilities owned by `internal/usecase/execution`** (`CatalogProber` for side-effect-free pre-session / cold-chat discovery and `ManagedRefresher` for live-handle rediscovery, each with explicit availability predicates and proof-free credential sanitization) coordinated by an in-package `orchestratorCatalog` helper with binding-scoped single-flight deduplication and non-blocking stale-while-revalidate background refresh triggered only on launch reads.
4. **Updated TypeSpec Operator Web API (`api/operator/main.tsp`) and idiomatic Web Workbench UI updates (`web/src/`)** exposing structured launch options (with a probe-free `workflows` scope for **Choose workflow**), optional launch overrides, bounded cancellable manual **Refresh** endpoints, detail-only `GetTask` projections for pending/refused input and launch-failure phase, frozen per-open **New chat** snapshots, `Starting`-state composer controls, and the redesigned **Choose workflow** confirmation modal matching [mockup.html](mockup.html).

### 1. Package Ownership and Dependency Direction

All interfaces remain owned by their consuming packages with compile-time assertions directly under every implementing struct, handle, and optional profile (`ifaceguard`-compliant, zero new import cycles):

```text
controller/web (HTTP + consumer WorkbenchUsecase, MonitorUsecase; maps to api/operator/webapi)
      ^                                       ^
usecase/workbench                       usecase/webmonitor
(implements web.WorkbenchUsecase;       (implements web.MonitorUsecase;
 consumes Catalog, Execution,            consumes Inspection + narrow
 Inspection)                             RefreshCapability reader)
      ^                                       ^
usecase/execution (implements workbench.Execution, daemon.SessionLifecycle,
                   and webmonitor.RefreshCapability; owns ManagedDriver,
                   CatalogProber, ManagedRefresher, orchestratorCatalog, chatActor)
      ^                                       ^
repository/execution                    infra/driver/{codex,pi,acp}
(persists managed_orchestrator_state    (implement optional CatalogProber /
 & chat state atomically with local      ManagedRefresher; acp delegates
 storage DTOs)                           to optional profile interfaces)
```

- `internal/domain/chat` owns pure value types (`CatalogSnapshot`, `HoldNotice` with structured `HoldKind`, `ImageLimitError`, `Capabilities.Provisional`, `Controls.RemovedEffective`, `Controls.LastEffective`, `Controls.ConfiguredSelection`, `State.LaunchFailed`, `OrchestratorPolicy` / `OrchestratorPreference`) and pure domain rules: default precedence resolution, backend-binding compatibility, `CanEditSettings()`, `CanSend()`, `CanResume()`, `UnavailableSelection()`, `UnavailableAttempt()`, and `ImageBudget()`. Detail-only read aggregates stay out of `internal/domain/chat` (`webmonitor.TaskRecord` + `webmonitor.PendingInput` belong to `internal/usecase/webmonitor`, while `web.TaskSnapshot` + `web.PendingInput` belong to `internal/controller/web`, mapped in `webmonitor.GetTask` and then into `api/operator/webapi` inside `controller/web/tasks.go`). No JSON tags, SQL names, or external I/O enter `internal/domain/chat`.
- `internal/usecase/execution` owns `drivers map[driver.Kind]ManagedDriver`, active `chatActor` handles, `CapabilitiesChanged` / `Settings` commits, and `orchestratorCatalog`. All results returned across `workbench.Execution` use `workbench`-owned contract types; `webmonitor.RefreshCapability` accepts only domain/primitive task arguments (never `execution.ManagedSettings`, preventing any `execution -> webmonitor -> execution` cycle); `controller/web` alone maps to generated `api/operator/webapi` types.
- `internal/usecase/catalog` extends `LaunchOptions()` (returning `workbench.WorkflowOption{ID, Description}` and per-orchestrator static metadata under one immutable publication revision) and `ManagedCatalog` (resolving published orchestrator bindings and `ManagedSettings`).
- `internal/usecase/daemon` invokes `SessionLifecycle.ReconcileOrchestrators(ctx, candidate)` during startup and configuration reload **after** fallible validation/materialization and **before** publishing the new catalog snapshot, aborting reload if reconciliation fails.

### 2. Persistence Model, Binding Identity, Reload Ordering, and Default Precedence (`024_managed_orchestrator_state.sql`)

Add additive migration `internal/repository/sqlite/migrations/024_managed_orchestrator_state.sql`:

```sql
-- +goose Up
CREATE TABLE managed_orchestrator_state (
    configuration TEXT PRIMARY KEY NOT NULL,
    backend_binding TEXT NOT NULL,
    catalog_json TEXT NOT NULL DEFAULT '{}',
    catalog_updated_at_ms INTEGER,
    default_model TEXT NOT NULL DEFAULT '',
    default_thinking TEXT NOT NULL DEFAULT '',
    static_model TEXT NOT NULL DEFAULT '',
    static_thinking TEXT NOT NULL DEFAULT ''
);

ALTER TABLE managed_conversations ADD COLUMN launch_failed INTEGER NOT NULL DEFAULT 0;
```

- **Backend binding fingerprint (`FRQ.02`, `SCN.11`):** `backend_binding` encodes a non-secret, deterministic compatibility tuple `<backend_name>|<driver>|<profile>|<bin>` (for example, `codex|codex_app_server||codex` or `antigravity|acp|antigravity|agy`). Reassigning an orchestrator to a different backend alias, driver kind, ACP profile, or executable invalidates its cached catalog and remembered default immediately.
- **Repository-local storage DTO:** `repository/execution` encodes/decodes `catalog_json` via a package-private DTO with explicit JSON tags (`models`, `image_counts`, `image_bytes`, `image_known`) mapped to/from `chat.CatalogSnapshot`.
- **Single write-side ordering point across reload (`SCN.03`, `SCN.11`):**
  - On startup and on every configuration reload (before publishing the new catalog snapshot), `ReconcileOrchestrators` runs inside one SQLite writer transaction:
    - Deletes rows whose `configuration` is no longer present in the candidate configuration (so a later re-add starts clean).
    - For each configured orchestrator, upserts its policy row:
      - If no row exists or `row.backend_binding != cfg.backend_binding`: replaces the row with empty `catalog_json`, `catalog_updated_at_ms = NULL`, empty defaults, and current `(backend_binding, static_model, static_thinking)`.
      - Else if `(row.static_model, row.static_thinking) != (cfg.Model, cfg.Thinking)`: clears `default_model = ''`, `default_thinking = ''` and updates `(static_model, static_thinking)` while preserving the compatible `catalog_json`.
  - Every subsequent preference or catalog write is a **conditional `UPDATE`** (never a blind `INSERT OR REPLACE`) guarded by the reconciled policy row:
    - Preference write (inside the same writer tx as `ReserveChat` on explicit launch override, or `ChangeChat` on `chat.Settings`, never on replay or readback): `UPDATE managed_orchestrator_state SET default_model=?, default_thinking=? WHERE configuration=? AND backend_binding=? AND static_model=? AND static_thinking=?`. The `backend_binding`, `static_model`, and `static_thinking` arguments come from the **currently published** orchestrator configuration (after checking that the chat's frozen binding equals the published `backend_binding`), NOT from the chat's frozen launch `ManagedSettings.Choice`. Thus an explicit `Settings` pick in an older same-binding chat created before a static config edit updates the remembered default under the active static baseline, a reassigned-backend chat never writes to the new backend (`SCN.11`), and a racing writer carrying an older publication snapshot affects `0` rows after reload reconciliation while still committing the chat's local controls (`SCN.03`), preventing edit-then-revert resurrection without global locks across I/O.
    - Catalog write (live `readyChat`, live `CapabilitiesChanged` when inventory changed, or stateless `CatalogProber` completion): `UPDATE managed_orchestrator_state SET catalog_json=?, catalog_updated_at_ms=? WHERE configuration=? AND backend_binding=? AND (catalog_updated_at_ms IS NULL OR catalog_updated_at_ms <= ?)` using `observedAtMs` (captured when a probe starts, or commit time for live announcements). Settings-only `Effective` updates do not renew `catalog_updated_at_ms`.
    - When a stateless probe reports `ImageKnown == false` (Antigravity `agy models`) and the matching same-binding row already has `ImageKnown == true` with `ImageBytes > 0`, preserve previously live-observed `ImageCounts` and `ImageBytes` only for model names still present in the probed list (leaving cold-start `ImageCounts` empty and never overriding an explicit `0` from `ImageKnown == true` drivers).
  - `readChatRecord` joins `managed_chats.configuration` into `ManagedRecord.Configuration`.
- **Pure domain initial default precedence (`FRQ.02`):**
  1. If `row.BackendBinding == cfg.BackendBinding` and `(row.StaticModel, row.StaticThinking) == (cfg.Model, cfg.Thinking)` and `default_model != ""` and (catalog is empty or catalog supports `(default_model, default_thinking)`): return `(default_model, default_thinking)`.
  2. Otherwise, if `cfg.Model != ""` or `cfg.Thinking != ""`: return the static configuration default (`configured_selection`).
  3. Otherwise: return `mo.None[chat.Selection]()` (assistant native default).
  *(Interactive model switching — `FRQ.01` — and in-modal Refresh removal recovery — `SCN.12` — separately apply the match-candidate-or-prompt-`"Choose thinking"` rule rather than overriding a valid static default during initial resolution.)*

### 3. Launch Intent, `Starting`-State Continuity, and Unified Pre-Write Recovery (`FRQ.01`, `FRQ.07`, `FRQ.08`)

Extend the managed chat state machine (`internal/domain/chat` and `internal/usecase/execution`) with four distinct selection concepts:

1. **Static baseline (`ManagedSettings.Choice`):** immutable `config.yaml` preset (`Model` and `Thinking` independently optional; may be partial or a short Pi model ID). Never overwritten by UI launch choices.
2. **Explicit launch override (`ManagedSettings.LaunchOverride mo.Option[chat.Selection]`):** single authoritative field carried from `CreateTask` -> `workbench.Create` -> `Reservation.Settings.LaunchOverride`, present **only** when **New chat** explicitly submitted a selected model (and optional thinking). Hashed with length-delimited encoding in `workbench.intent` so replaying the same `operation_id` with a different choice returns `409 Conflict`. Cold-start **New chat** launches without a picked catalog model omit `model`/`thinking`, leaving `LaunchOverride = None` so the static baseline applies passively.
3. **Mutable next-turn preference (`Controls.Desired`):** initialized at `ReserveChat` **only** when `LaunchOverride` is `Some` (never fabricated from a partial static config). Updated by `chat.Settings` commands across the chat's lifetime.
4. **Frozen attempt selection (`ManagedRecord.Selection`):** captured once in `begin()` when `Send` or `Claim` admits an attempt; unchanged by subsequent `chat.Settings` edits made while that attempt is `Preparing`/`Working` (`SCN.04`).

#### Creation-Only Seeding vs. Reopen/Restore Continuity
- **At `ReserveChat` (brand-new chat only):**
  - Read `managed_orchestrator_state` for `r.Configuration` inside the writer transaction and verify `row.BackendBinding == activeBinding`.
  - If a valid cached catalog exists (`len(models) > 0`), seed `Controls.Capabilities` with `Provisional: true`, `Revision: 0`, `Models`, `ImageCounts`, and `ImageBytes` (`Effective: None`, `Commands: nil`, `Steer: false`).
  - If `LaunchOverride` is `Some(sel)`, set `Controls.Desired = mo.Some(sel)` and `Controls.SettingsRevision = 1` (`UsedRevision = 0`).
  - Persist encoded `Controls` JSON in the same `ReserveChat` transaction.
- **At `openChat` (reopen of `Released`, `Failed` retry, or daemon restart `ResumeChats`):**
  - **Never** reset `Controls.Desired`, `SettingsRevision`, `UsedRevision`, `Queue`, `Hold`, `Controls.LastEffective`, or a frozen `Preparing` attempt (`r.Selection`).
  - Clear `State.LaunchFailed = false`, `Controls.RemovedEffective = mo.None[chat.Selection]()`, and live-session fields of `Controls.Capabilities` (`Effective: None`, `Commands: nil`, `Steer: false`, `SteerImages: false`, `Revision: 0`), marking `Provisional: true`.
  - Inside the same writer transaction, populate `Models`/`ImageCounts`/`ImageBytes` from `managed_orchestrator_state` when its `backend_binding` matches the chat's frozen binding; if no orchestrator cache exists, retain any previously saved `Controls.Capabilities.Models`/`ImageCounts`/`ImageBytes`.
- **Provisional display target and image budget during `Starting`:**
  - Hydrate the chat's frozen `ManagedSettings.Choice` into the domain value `Controls.ConfiguredSelection` on **both** write (`repository/execution/chat.go:readChatRecord`) and detail-read (`repository/inspection/tasks.go:ReadTask`) paths via `repository/execution/viewrow`, without importing `execution.ManagedSettings` into `domain/chat`. Update `Controls.LastEffective` whenever a live `Capabilities.Effective` is observed.
  - When `Desired` and `Effective` are both None on a `Starting` chat, project `Controls.ConfiguredSelection` as `WebControls.configured_selection` for read-only display without mutating `Desired`, `SettingsRevision`, or global remembered defaults.
  - Remove the unconditional `Status == Starting && Revision == 0 -> hostImageLimits()` fallback in `internal/domain/chat/images.go`. `State.ImageBudget(false)` evaluates `caps.ImageBudget(choice, false)` where `choice` resolves `Controls.Desired` -> `Capabilities.Effective` -> `Controls.LastEffective` -> `Controls.ConfiguredSelection` (only when it matches a known `caps.ImageCounts` entry with count `> 0`; unknown or short unmatched IDs return zero, never false positive image evidence). Cold-start new chats with no cached catalog therefore omit image upload (`SCN.13` Case A), while cached image-capable models allow upload (`SCN.13` Case B).

#### Separate Domain Permissions for Settings Edit, Early Send, Queue Resume, and Workflow
- **Known-removed effective tracking (`State.ApplyCapabilities`) and `UnavailableSelection` (`FRQ.04`, `SCN.12`):**
  - `State.ApplyCapabilities(next)` updates `Controls.RemovedEffective`:
    - When `next.Effective` is absent, or `len(next.Models) == 0`, or `next.Supports(eff)` is `true`: clear `Controls.RemovedEffective = mo.None[chat.Selection]()` (so fixed-model sessions without a picker, hidden/non-selectable models such as Codex `Hidden: true` that were never in `Models`, and repaired/reappeared selections are never falsely marked removed).
    - When `next.Effective` is `Some(eff)` and `len(next.Models) > 0` and `!next.Supports(eff)`: set `Controls.RemovedEffective = mo.Some(eff)` if and only if `(prev.Effective == next.Effective && prev.Supports(eff)) || prevRemovedEffective == next.Effective`. Failed refreshes never call `ApplyCapabilities`, preserving prior state.
  - **`State.UnavailableSelection() bool`:** if `Desired` is `Some(d)`, returns `!Capabilities.Provisional && Capabilities.Revision > 0 && !Capabilities.CanApplySaved(d)` (so picking a valid replacement `B` immediately resolves an earlier `RemovedEffective` on `A` without waiting for idle readback); otherwise (implicit `Effective`-only selection), returns `Controls.RemovedEffective.IsSome()`. Exposed directly to the UI via `WebControls.unavailable_selection`.
  - **`State.UnavailableAttempt(frozen mo.Option[Selection], requireConfirmed bool) bool`:** single-source pre-write validator for an admitted attempt's **frozen** target without consulting later `Controls.Desired` edits. When `frozen` is `Some(choice)`, checks `!Capabilities.Supports(choice) || (requireConfirmed && !Capabilities.Confirms(choice))` (or `!Capabilities.CanApplySaved(choice)` before setter); when `frozen` is `None` (implicit attempt relying on `Effective`), checks `Controls.RemovedEffective.IsSome()`.
- **`State.CanEditSettings() bool`:** `!Stopping && Active.IsNone() && (Status == Starting || Status == Ready || Status == Working || (!Blocked && Status == Released))`. Used identically in `State.Select` (alongside existing epoch, `Capabilities.Supports`, and `SettingsRevision` guards) and UI projection, independent of `UnavailableSelection()`, `Paused`, and `Hold` so the operator can always repair an invalid setting.
- **`State.CanSend() bool`:** `!Stopping && Active.IsNone() && !UnavailableSelection() && (Status == Ready || (Status == Starting && Delivery == "" && len(Queue) == 0) || (!Blocked && Status == Released))`. Preserves Web Workbench `FRQ.07.2` (an ordinary paused queue does not block direct Send once the selection is valid).
- **`State.CanQueue() bool`:** unchanged (`!Stopping && (InFlight() || pendingStart())`), where `pendingStart()` is `Status == Starting && Delivery == execution.Preparing`.
- **`State.CanSelectWorkflow() bool`:** gated strictly on `!Stopping && Active.IsNone() && (Status == Ready || (!Blocked && Status == Released))`.
- **`State.CanResume() bool`:** `!Blocked && CanSend() && Controls.Held() && len(Queue) > 0 && Overflow() == ""` (automatically `false` while `UnavailableSelection()` or `Overflow() != ""`, and becomes `true` once repaired — even while `Controls.Hold` remains visible explaining why work was paused, with explicit `Resume` atomically clearing `Controls.Hold` upon claiming!).
- **`State.Claim(false)` (automatic claim):** before claiming a non-empty queue, checks `UnavailableSelection()` in addition to `Overflow()` (`PauseOnOverflow()` + `PauseOnUnavailableSelection()`), pausing the queue (`Controls.Paused = true`, `QueueRevision++`) whenever the next selection or head image budget is invalid so follow-ups are never left waiting unpaused without a Resume control!
- **`managedRuntime.admit` for `Send` during `Starting`:**
  - When `i.Kind == chat.Send` and `v.Status == chat.Starting` (`Delivery == ""`): call `begin(r, []chat.Message{msg}, false)` to create Attempt 1 (`Delivery = execution.Preparing`, freezing `r.Selection`), then **keep `c.Record.State.Status = chat.Starting`** without calling `openChat` or spawning a second actor.
  - Because `pendingStart()` becomes `true`, follow-up messages queue immediately, subsequent `Settings` edits update `Controls.Desired` for the next turn without mutating Attempt 1 (`SCN.04`), and `Stop` becomes available for the admitted startup turn (`Stop.tsx` enables `Stop` when `chat.delivery === 'preparing' || chat.delivery === 'dispatching'` during `Starting`, while remaining hidden before input when no descendants exist).

#### Direct Launch with Graceful Stale-Override Handling in Drivers
Fresh managed opens (`backendID == ""`) receive `LaunchOverride` explicitly via `ManagedOpen` (so saved continuations/resumes never replay a creation override over a later in-chat selection!). Drivers apply a valid `LaunchOverride` natively (`FRQ.01`), while treating an unsupported cached `LaunchOverride` as a non-fatal mismatch so the healthy session still opens and hands reconciliation to execution (`SCN.05`):
- **ACP (`applyManagedSession`):** on fresh open, attempts the effective launch target (`LaunchOverride` if present, else static `Choice`) after `session/new` (preserving Antigravity's empty-catalog retry and bridge rotation). When `LaunchOverride` is present and either its model is missing from `result.ConfigOptions` OR switching to that model returns model-specific options omitting the requested thinking tier, retains the healthy session on its actual options, emits live `CapabilitiesChanged`, and returns `nil`. Never swallows transport, permission, or bridge errors.
- **Codex (`Acquire` / `qualify`):** passes the launch target to `thread/start` and preserves all non-selection checks in `checkThread`. When `LaunchOverride` is present: retries `thread/start` once without `model`/`effort` only on an explicit pre-creation model/effort RPC rejection; if `thread/start` succeeds on a valid fallback pair, retains that thread, updates the handle's submission plan to the actual confirmed `(model, effort)` (so `submission/turn_submission.go` never re-sends the stale override), runs `discover`, and emits live `CapabilitiesChanged`. Aligns `Transport.Select` readback with intentionally omitted partial thinking.
- **Pi (`StartManaged` / `Qualify`):**
  - When `LaunchOverride` is present and no inline `--api-key` is configured: passes `--model` (splitting `provider/id`) and `--thinking` directly on argv (`FRQ.01`). Inside `Qualify`, validates `state.Messages == 0`, storage, and idle state strictly while separating configured-argv checks from optional `LaunchOverride` fallback so an unknown cached model keeps the healthy session open and emits live `CapabilitiesChanged`.
  - When inline `--api-key` is present: preserves configured argv `--provider`/`--model` so credential binding is never moved to another provider; after `discover`, applies `LaunchOverride` via `SelectSettings` only if supported under the bound provider/model, otherwise leaves the session open for reconciliation.
  - Normalizes short static model IDs against Pi's `provider/id` entries during comparison/confirmation.
  - **Unified Pi inventory acquisition:** `Transport.discover` never rejects when the currently active model is missing from `get_available_models`; instead it emits the refreshed catalog alongside current `Effective`, and `SelectSettings` validates only the requested **target** `choice` against `registry.Models`, allowing operators to repair away from a removed current model while still requiring confirmed readback before dispatch.

#### Unified Definitely-Unsent Hold Transition (`holdUnsentAttempt`) and Non-Failure Projection
To handle BOTH readiness (`readyChat`) AND late pre-write rejections (`chatActor.submit`, `SelectSettings` dependent-tier failure on ACP, Pi preflight rediscovery/image limits, or `inputBarrier` before native write) through one provider-neutral mechanism:

1. **Typed pre-write classification across domain, execution, and drivers:**
   - **Domain image-budget error (`internal/domain/chat/images.go`):** introduce pure domain `chat.ImageLimitError` returned by `ImageLimits.Check` for unavailable images, count limits, and byte limits, and reused by driver pre-write image count checks (such as `pi/submission/managed_prompt.go:rpcCall.attach`) while preserving `execution.OverflowError` for encoded frame-size overflow.
   - **Execution selection mismatch error (`internal/usecase/execution/driver_errors.go`):** introduce `SelectionMismatchError` (wrapping the cause) returned ONLY when a definitely-unsent selection/dependent-tier rejection occurs prior to any native prompt write and AFTER emitting updated live `CapabilitiesChanged` (covering `chatActor.submit` pre-setter `UnavailableAttempt` or missing `ManagedSelector`, driver `SelectSettings` dependent-tier rejection, and Pi preflight `Effective` change before `GuidedInputSent`).
   - **Distinct `inputBarrier` and `chatActor.apply` handling (`chat_events.go`, `chat_actor.go`):** `inputBarrier` checks `r.State.UnavailableAttempt(r.Selection.Choice, true)` -> returns `errSelectionChanged`; checks `r.State.CheckPrompts` -> returns `chat.ErrStalePrompt` (unchanged); checks `caps.ImageBudget(...).CheckGroup(r.Messages)` -> returns `chat.ImageLimitError` directly (no longer wrapped in `errSelectionChanged`). `chatActor.apply` excludes `chat.ImageLimitError` from `a.storageFault` alongside `errSelectionChanged` and `chat.ErrStalePrompt`. Transport loss, auth/permission errors, `chat.ErrStalePrompt`, and post-barrier (`Delivery != Preparing`) errors remain ordinary failure/refusal paths.
2. **Non-failure closed attempt marker (`managed_attempts`):**
   - Close returned-unsent `Delivery == execution.Preparing` attempts with internal sentinel **`delivery = 'returned', outcome = 'returned'`** and **`c.Event = ""`** (satisfying `one_active_managed_input` and `managed_operations` FK without writing a failed transcript row).
   - Normalize consistently at ALL storage read boundaries (`repository/inspection/tasks.go`, `repository/execution/chat.go` `readChatRecord`, and `viewrow/receipt.go`): map `outcome = 'returned'` to `mo.None[execution.Outcome]()` and `CASE WHEN a1.delivery='returned' THEN '' ELSE coalesce(a1.delivery,'') END` (avoiding SQL `NULL` into non-nullable Go string scans!) so no sidebar card, header, or conflict response ever shows a false `Failed` state.
3. **Structured `HoldNotice` on `Controls`:**
   - `chat.HoldNotice{Kind chat.HoldKind, Reason string, Selection mo.Option[chat.Selection], ItemID int64}` where `HoldKind` is `HoldSelection` or `HoldImageLimit` (no parsing of free-text `Reason`).
   - Single-source classifier maps `chat.ImageLimitError` / `OverflowError` -> `HoldImageLimit` (also recording `RecordOverflow` for `OverflowError`) and `SelectionMismatchError` / `errSelectionChanged` -> `HoldSelection`.
   - `holdUnsentAttempt` triggers **only** when `r.State.Epoch == a.epoch && r.State.Version.AttemptID == attempt && r.State.Delivery == execution.Preparing && a.handle != nil` and the rejection matches one of the two hold categories:
     - Transitions `Status = chat.Ready`, closes Attempt as `returned/returned`, sets `FinishInput = chat.Done` (queue is the single recovery surface). When invoked during `readyChat` (initial open completion), also preserves **`c.FinishOpen = chat.Done`** so the open operation settles cleanly.
     - Restores `r.Messages` (direct or queued) to the head of `Queue` via `c.Restored = c.Record.State.Hold(r.Messages)` (`Controls.Paused = true`).
     - Sets `Controls.Hold` with structured `Kind`, `Reason`, `Selection` (`r.Selection.Choice` when present, otherwise `r.State.Controls.RemovedEffective`), and `ItemID: r.Messages[0].ID`.
     - Preserves any newer valid `Controls.Desired` (if the operator already picked `Y` for a follow-up while starting), while `Controls.Paused = true` + `Controls.Hold` ensures `r.Messages[0]` is never silently rerouted to `Y` without explicit operator **Resume**.
   - Clearing rules: withdrawing `Hold.ItemID` clears `Controls.Hold`; a valid `Settings` change clears `HoldSelection` (without auto-unpausing `Controls.Paused`!); explicit `Resume` (allowed once `!UnavailableSelection() && Overflow() == ""`) atomically clears `Controls.Hold` upon claiming; `HoldImageLimit` clears when the edited message or chosen model satisfies `Overflow() == ""` and resumes.
4. **Idle settings application fix (`chatActor.checkReady` & `dispatchIdleSettings`):**
   - Set `a.appliedSettings = controls.SettingsRevision` on `Starting -> Ready` **only** when `Desired` is None or confirmed by `caps.Effective`; otherwise leave `a.appliedSettings = 0` and call `a.wake()`.
   - In `finishJob`, mark `a.appliedSettings = job.settings` on confirmed success OR on `SelectionMismatchError` (after capabilities updated, preventing an infinite wake loop while surfacing the mismatch via `Capabilities` / `Desired`).
5. **Durable launch-failure phase and detail-only `PendingInput` projection (`SCN.04`, `SCN.06`):**
   - Persist `managed_conversations.launch_failed` (`State.LaunchFailed bool`) directly in the committed transition rather than inferring it from handle-local `managed_operations` rows (which do not cover a daemon restart that rotates `epoch` via `ResumeChats` without a new intent!). `failChat` sets `v.LaunchFailed = (r.State.Status == chat.Starting)` in the exact same commit as `c.FinishOpen = chat.Failed`; `openChat`, `readyChat`, `releaseChat`, and `stopChat` clear `v.LaunchFailed = false`.
   - `repository/inspection/tasks.go:ReadTask` scans `c.launch_failed` into `State.LaunchFailed` and populates `webmonitor.TaskRecord.PendingInput` (detail `GetTask` ONLY, never `ListTasks`, mapped by `webmonitor.GetTask` to controller-owned `web.TaskSnapshot.PendingInput`) from `managed_members` + `managed_messages` when:
     - `Delivery` is `preparing` or `dispatching` (for direct `queued = 0` attempts with no committed `InputSent` row yet), OR
     - `Delivery == 'refused' && State.LaunchFailed` (so any browser tab without `localStorage` — even after a daemon restart during `Starting` followed by a failed recovered open — renders `Not delivered` + original text/image recovery alongside **`Retry launch`** without duplicating tab-local recovery or auto-resending!).

### 4. Driver Catalog Probing, Live Refresh, and Credential Safety (`FRQ.03`, `FRQ.04`, `NRQ.02`)

Define two optional consumer-owned interfaces in `internal/usecase/execution`:

```go
// CatalogProber discovers available models and thinking levels without creating a persisted session.
type CatalogProber interface {
	SupportsCatalogProbe(settings ManagedSettings) bool
	ProbeModelCatalog(ctx context.Context, settings ManagedSettings) (chat.CatalogSnapshot, error)
}

// ManagedRefresher rediscovers live session capabilities on an open idle handle.
type ManagedRefresher interface {
	SupportsLiveRefresh() bool
	RefreshCapabilities(ctx context.Context) error
}
```

Per-driver implementation strategy:
- **Codex (`internal/infra/driver/codex`):**
  - `SupportsCatalogProbe`: `true`. `ProbeModelCatalog`: resolves executable via `compat.LookPath` + `compat.ProbeExecutable`, launches a probe-neutral `codex app-server --stdio` (no `mcp_servers.subfleet`, no bridge proof, nil Subfleet env, validated `extra_args`, `cwd = ""`), runs the extracted `initialize` + `initialized` prefix (preserving server-request replies, stopping before `config/read`, `PrepareEffect`, and `thread/start`), pages `model/list`, and closes with process-group cleanup within `15s`. Returns `ImageKnown: true`.
  - Live handle `SupportsLiveRefresh`: `true`. `RefreshCapabilities(ctx)` runs `model/list` on the serialized idle command loop preserving `thread`, `provider`, and current `Effective`, bumps `c.caps.Revision++` monotonically on change, returns explicit unchanged success without dropping controls, and leaves prior controls untouched on error.
- **Pi (`internal/infra/driver/pi`):**
  - `SupportsCatalogProbe`: `true`. `ProbeModelCatalog`: validates `extra_args` with a probe-safe subset check (rejecting `--session`, `--session-id`, `--resume`, `--continue`, `--fork`, `--extension`/`-e`, `--no-mcp`, and `--` via existing `optionFlags`), spawns `pi --mode rpc --no-session --no-extensions` with nil Subfleet env and no temp extension dir, runs `get_available_models` with direct EOF/stderr termination, maps via existing `nativeModel.thinking()` / `imageCount()` and frame limits, and closes cleanly within `15s`. Returns `ImageKnown: true`.
  - **Live handle `SupportsLiveRefresh`:** `true`. `RefreshCapabilities(ctx)` runs serialized strict `idle` + `get_available_models` + `get_available_thinking_levels` + `get_commands` (propagating RPC failures rather than swallowing refusals, permitting a missing current model in `discover`, and completing cleanly on unchanged inventory).
- **ACP (`internal/infra/driver/acp`) + Antigravity profile (`internal/infra/driver/acp/antigravity`):**
  - `acp.Service` implements `CatalogProber` by delegating to the selected profile's optional `CatalogProbeProfile` interface.
  - `antigravity` profile implements `CatalogProbeProfile`: runs standard `agy models` via a `proc`-backed full-stdout runner with process-group cleanup, nil Subfleet env, merged profile defaults (`AGY_CLI_DISABLE_AUTO_UPDATE=true`) + backend env, `cwd = ""`, and `10s` timeout (never accessing auth token files separately). Uses one shared profile-owned TSV parser stripping canonical thinking suffixes (`none`, `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`) while preserving bare/non-suffixed IDs (`gemini-pro-orchestrator`, `gemini-pro-orchestrator-neon`) with `ModelOnly: true`, returning explicit errors on command failure or empty parseable output. Sets `ImageKnown: false`.
  - **ACP `thinkingCache` freshness across BOTH `observed` and `probed` maps:** `acp/thinking_cache.go` tracks a per-backend monotonic `generation uint64` (and records `backendKey` on `probedThinkingEntry`). When `acp.Service.ProbeModelCatalog` succeeds, it atomically increments `generation[backendKey]`, clears stale `observed[backendKey]` entries, removes all older `probed` entries belonging to `backendKey`, and seeds the refreshed `probed` entry under the new generation; any concurrent older in-flight `probe()` whose captured generation no longer matches skips writing back to `c.probed`. Subsequent live active-model readbacks still record into `observed[backendKey]` and take precedence over probed levels.
  - **Live ACP handle capability boundary:** ACP v1 defines no live `models/list` RPC to expand an already-open session's selectable `configOptions`; therefore `acp.handle` returns `SupportsLiveRefresh() == false`. Antigravity ACP displays **Refresh** in **New chat**, `Starting`, and `Released` chats (via `agy models`) and omits **Refresh** on live `Ready`/`Working` sessions (recorded in `QST.02`).
  - `generic` ACP implements neither interface (`can_refresh_models: false` everywhere; passive discovery from live sessions only — `SCN.09`).
- **Proof-free credential redaction across BOTH probes and live refresh (`NRQ.02`, `SCN.12`):**
  - Guard `if plan.Proof != ""` in Codex `modelDiagnostic`, and sanitize native JSON-RPC error data + stderr + configured secret env values on both `ProbeModelCatalog` and `RefreshCapabilities`.
  - Sanitize Pi stderr, RPC refusal details, configured secret env values, and any inline `--api-key` value on both `ProbeModelCatalog` and `RefreshCapabilities`.
  - Sanitize ACP probe stderr and configured secret env values; never include raw argv or env in logged or returned diagnostics.

### 5. Refresh Orchestration, Actor Serialization, and Shutdown Lifecycle

Inside `internal/usecase/execution/orchestrator_catalog.go`:

- **Freshness TTL:** `const catalogFreshnessTTL = 12 * time.Hour`.
- **Binding-scoped single-flight deduplication:** `inFlight map[probeKey]*probeCall` keyed by `(configuration, backend_binding)`. Each probe runs under a shared context canceled when `s.shutdown` closes (bounded by `15s` / `10s` per probe) and tracked by the existing admission close gate / `s.actors` WaitGroup so `Serve` shutdown (`internal/app/service.go`) drains all active probes via `daemon.Service.Close()` -> `execution.Service.Close()` **before** SQLite closes. Individual HTTP request cancellations unblock only that caller unless no waiters remain.
- **Workflow-only vs. Launch reads:**
  - `GET /api/v1/web/launch-options?scope=workflows` (used by `WorkflowPicker.tsx`) reads only the active `Catalog` publication (`revision` + `workflows`) and triggers **zero** directory queries or catalog probes.
  - `GET /api/v1/web/launch-options` (`scope=launch`, used by `Launch.tsx`) reads one immutable `Catalog` publication + persisted `managed_orchestrator_state` rows and returns immediately, scheduling deduplicated background probes (concurrency cap `2`) for stale/missing refreshable orchestrators that write only to storage.
- **Manual **New chat** refresh (`RefreshOrchestrator(ctx, configuration, revision)`):**
  - Checks `revision` against the active `Catalog` publication (`409 Conflict` if stale), verifies `SupportsCatalogProbe`, runs/joins the binding-scoped single-flight probe, writes via the guarded `UPDATE` (`observedAtMs`), rechecks that the publication revision has not rotated to a different binding before returning, and returns the winning stored snapshot mapped to `workbench.OrchestratorCatalog`.
- **Manual chat composer refresh (`RefreshChatModels(ctx, taskID)`):**
  - Uses one single-source `CanRefreshModels(state, settings)` rule (also exposed to `webmonitor` through `webmonitor.RefreshCapability` for `GetTask`):
    - **`Status == Ready` (live handle supports `ManagedRefresher`):** releases `managed.mu` and dispatches a bounded `refreshRequest` on `chatActor.refresh`. The actor verifies `ReadyIdle() && !busy && handle != nil` (`409` if busy/stopping), runs `chatJob{refresh: true}` while keeping the pump responsive for `CapabilitiesChanged`, handles refresh errors non-fatally (never calling `a.fail`), updates `managed_orchestrator_state` on success (bumping `catalog_updated_at_ms` even on unchanged success), and unblocks waiters cleanly on Stop/TTL/shutdown.
    - **`Status == Starting` or `Status == Released` (driver supports `CatalogProber`):** runs/joins the binding-scoped stateless probe (no lock held during I/O), persists `managed_orchestrator_state`, and applies the result inside `ChangeChat` only after re-verifying `epoch`, `status`, and `!archived` (discarding if live `Ready` won first!). On `Released` refresh, clears any stale live-only `Commands`/`Steer` and updates `Models`/`ImageCounts`/`ImageBytes` with `Provisional: true`; emits `ExecutionCommitted` over SSE and returns the updated `chat.State`.
    - **`Status == Working`:** returns `409 Conflict` (UI disables **Refresh** while `Working` when live refresh is supported, and omits it otherwise).

### 6. Operator API Contract (`api/operator/main.tsp`)

All endpoints and models are defined in `api/operator/main.tsp` and regenerated across Go (`api/operator/webapi`) and TypeScript (`web/src/api/schema.gen.ts`) via `task generate`:

- **`WebWorkflowOption`**: `{ id: string; description: string; }`
- **`WebModelChoice`**: adds `model_only?: boolean` so the UI knows whether omitting `thinking` is valid without duplicating `CanApplySaved`.
- **`WebLaunchOrchestrator`**: `{ name: string; models: WebModelChoice[]; default_selection?: WebSelection; configured_selection?: WebSelection; can_refresh_models: boolean; catalog_updated_at?: utcDateTime; }`
- **`WebLaunchOptions`**: `{ orchestrators: WebLaunchOrchestrator[]; revision: string; directories: string[]; workflows: WebWorkflowOption[]; }` (all array fields are non-null arrays; `orchestrators` and `directories` are empty `[]` when `scope=workflows`).
- **`GET /api/v1/web/launch-options`**: adds optional query `scope?: "launch" | "workflows"` (default `"launch"`).
- **`WebResolution`**: updates `workflows: WebWorkflowOption[]` (performs no catalog probing).
- **`WebCreateTask`**: adds optional `` `model`?: string `` and `thinking?: string` (whitespace-only explicit values and `thinking` without `model` rejected with `400`; hashed into `workbench.intent`).
- **`WebHoldNotice`**: `{ kind: "selection" | "image_limit"; reason: string; selection?: WebSelection; item_id: int64; }`
- **`WebPendingInput`**: `{ attempt_id: int64; text: string; images: WebImage[]; delivery: "preparing" | "dispatching" | "refused"; }`
- **`WebControls`**: adds `can_refresh_models: boolean`, `can_edit_settings: boolean`, `unavailable_selection?: boolean` (directly reflecting domain `State.UnavailableSelection()`), `provisional?: boolean`, `configured_selection?: WebSelection`, and `hold?: WebHoldNotice`. (No redundant response-only `catalog_revision` counter: `Settings` validation relies on `Capabilities.Supports(choice)` + `SettingsRevision`, and UI `choosing` state revalidates directly against current `models`.)
- **`WebChat`**: adds `launch_failed?: boolean` and detail-only `pending_input?: WebPendingInput` (omitted on list endpoints).
- **Manual refresh endpoints (bounded cancellable HTTP):**
  - `POST /api/v1/web/orchestrators/{configuration}/models/refresh` (body `{ revision: string }`) -> `200 WebLaunchOrchestrator` | `400/404/409/502/500 WebCommandError`.
  - `POST /api/v1/web/tasks/{id}/models/refresh` -> `200 WebChat` | `400/404/409/502/500 WebCommandError`.
  - Controller maps dedicated refresh error categories (`400` invalid/unsupported, `404` unknown configuration/task, `409` stale revision/busy/archived, `502` sanitized upstream probe failure) without altering existing command error mappings.

### 7. Web Workbench UI Adaptation (`web/src/`)

Adapt [mockup.html](mockup.html) to existing Ant Design / `SearchSelect` / `IconButton` primitives in `web/src/` (keeping `prd.md` authoritative where demo scripts simplified interactions):

- **`SearchSelect` + `WorkflowOptionRow`:** extend `SearchSelect` options with optional `searchText?: string` so filtering matches both `id` and `description` while the trigger shows compact `Workflow: <id>`. `WorkflowOptionRow` renders Tier 2 monospace `id` left (`flex: 0 1 auto; min-width: 0`) and Tier 4 muted truncated `description` right (`flex: 1 1 0; min-width: 0; max-width: max-content; margin-left: auto`) with full `title` tooltip and no percentage caps.
- **`Launch.tsx` (**New chat** modal):**
  - Uses query key `['launch-options', openSeq]` (`scope=launch`, incrementing `openSeq` per open) and captures **that open's completed response** as the frozen modal snapshot (never freezing stale cache from a previous open, while allowing explicit replacement on `409` rejected-choice recovery with workspace preserved).
  - Initializes per-orchestrator selections from `default_selection ?? configured_selection`. Submits explicit `model`/`thinking` in `WebCreateTask` only when selected from a loaded catalog (omitting them on cold start so static defaults apply passively).
  - Fixed-height `28px` settings bar beneath **Orchestrator**: searchable `Model`, non-searchable `Thinking` (hidden when `thinking.length === 0`; interactive model switches preserve a matching tier or enter `"Choose thinking"` per `FRQ.01`), and `26×26px` borderless ghost `IconButton` (`ReloadOutlined`) when `can_refresh_models` is true, with `useDelayedValue` anti-flicker spinner.
  - Cold start (`models.length === 0`): renders fixed-height `.sf-settings-static` (`configured_selection` or `Default model`) plus ghost `Refresh` only when `can_refresh_models` is true (or omits the row when neither `configured_selection` nor `can_refresh_models` exists).
  - Manual **Refresh** uses a cancellable `25s` mutation bound to `(openSeq, configuration, revision)`, updating only that orchestrator in the frozen snapshot, flagging/prompting cleanly if the current model was removed (`SCN.12`), and surfacing errors inline without clearing workspace selection or disabling **Start chat**.
  - Footer **Workflow** picker uses `SearchSelect` (`allowClear`, `popupMatchSelectWidth={false}`, capped to `min(520px, 90vw)`), filtering by ID + description and rendering `WorkflowOptionRow`.
- **`Composer.tsx`, `Settings.tsx`, `Queue.tsx`, `TaskHeader.tsx`, `Stop.tsx`, `ManagedControls.tsx`, and `TaskActivity.tsx`:**
  - `Composer.tsx`: gates `Settings` on `controls.can_edit_settings` (not `can_send || working`), and revalidates `choosing` against current `models` whenever options change instead of dropping `"Choose thinking"` blindly.
  - `Settings.tsx`:
    - When `models.length === 0`: renders `.sf-settings-static` (`desired ?? effective ?? configured_selection`, or `Default model` during `Starting` / when `can_refresh_models` is true — including cold non-refreshable `Starting` chats per `FRQ.07`), plus `26×26px` ghost `Refresh` `IconButton` strictly when `can_refresh_models` is true.
    - When `models.length > 0`: renders `Model`, optional `Thinking`, and (when `can_refresh_models` is true) `26×26px` ghost `Refresh` `IconButton` (disabled while `chat.status === 'working'` or refreshing, with `useDelayedValue` spinner).
    - Inline alerts surface `controls.unavailable_selection` (covering both unavailable `desired` and removed previously-selectable `effective`, without false alerts on fixed/hidden models) and `controls.hold` (even when `desired` was already updated for a later turn!). On narrow viewports (`390px`), alert action controls wrap cleanly below the message copy rather than squeezing the alert text, and selecting a replacement preserves the explicit **Resume** decision on paused queued items (`FRQ.07`, `SCN.05`).
    - Manual **Refresh** uses a separate cancellable `25s` mutation outside `workbenchJournal` command locks and invalidates/refetches the exact task query (or applies a revision-guarded metadata merge without erasing `pending_input` or transcript history).
  - `TaskActivity.tsx`, `ManagedControls.tsx`, `TaskHeader.tsx`, and `Stop.tsx`:
    - `pendingSend` uses `work.local.pending` OR server `chat.pending_input` (`preparing`/`dispatching`), deduplicating once `InputSent` appears (`SCN.04`).
    - When `chat.launch_failed` is true, `TaskHeader` renders **`Retry launch`** (never `Resume chat`!), and `ManagedControls` merges server `chat.pending_input` (`delivery === 'refused'`) with tab-local recovery by `(task_id, attempt_id)` so any browser shows `Not delivered` + original prompt recovery once (`SCN.06`).
    - `Stop.tsx` enables **Stop** during `Starting` once an early prompt is admitted (`delivery === 'preparing' || delivery === 'dispatching'`), keeping pre-input `Starting` without descendants unchanged.
- **`WorkflowPicker.tsx` (chat header **Choose workflow** modal):**
  - Uses query key `['workflow-options']` calling `GET /api/v1/web/launch-options?scope=workflows` (zero probes!).
  - Renders vertical two-column `WorkflowOptionRow` list with the active workflow disabled and marked `Active`.
  - Replacement confirmation uses modal header `[←] Replace workflow [×]` (top-left `26×26px` ghost `←` Back returning to list, top-right `26×26px` ghost `×` closing modal), unboxed confirmation copy, and one unified bottom footer row (`Cancel` + primary `Replace workflow`) (`SCN.10`).

## Performance and Resource Considerations

- **No idle background overhead:** zero periodic polling timers or CLI processes run when Web Workbench is idle.
- **Scoped probe fan-out:** workflow-only modal opens (`scope=workflows`) spawn zero processes; **New chat** (`scope=launch`) background stale refreshes are deduplicated per `(configuration, backend_binding)` and concurrency-capped at `2`, bounded by `10-15s` per-probe timeouts with process-group cleanup.
- **Bounded payloads:** `pending_input` is projected only on single-task `GetTask` detail reads, keeping `ListTasks` and startup SSE payloads bounded (`AGENTS.md` Architecture Decision 8). Latency and payload sizes for large provider catalogs (for example, Pi) will be measured during implementation verification rather than assumed upfront.

## Rollout and Data Migration

- Additive goose migration `024_managed_orchestrator_state.sql` creates `managed_orchestrator_state` and adds `managed_conversations.launch_failed` (`DEFAULT 0`) automatically on daemon startup with no backfill required.
- Existing `managed_chats.controls` JSON rows without `provisional` or `hold` decode cleanly with Go zero values.
- `api/operator/main.tsp` changes regenerate Go (`api/operator/webapi`) and TypeScript (`web/src/api/schema.gen.ts`) bindings together via `task generate` and embed the built SPA via `task build-web` (no backwards-compatibility shims).
- Existing test suites encoding migration count (`migrate_integration_test.go`), legacy `WebLaunchOptions` shapes, or previous blocked-`Starting` assumptions (`chat_test.go`, `workbench_upload_integration_test.go`, `tests/cases/workbench/starting_images.jsonc`, Web component suites) are updated alongside new signal-gated fake-CLI unit, integration, and `itestkit` E2E tests covering `SCN.01`-`SCN.13`.

## Security Considerations

- **Antigravity authentication:** `antigravity` catalog probing executes only standard `agy models` (with `AGY_CLI_DISABLE_AUTO_UPDATE=true`), never accessing, copying, mounting, or forwarding Antigravity auth token files separately.
- **Credential redaction:** Both `CatalogProber` and `ManagedRefresher` error paths sanitize configured secret env values, inline API keys, native RPC error data, and bearer/authorization headers before logging or returning `WebCommandError` payloads (including guarding empty `plan.Proof` in Codex's `modelDiagnostic`).
- **Side-effect isolation:** Probe invocations (`codex app-server` without `thread/start` or bridge config, `pi --mode rpc --no-session --no-extensions` with probe-safe flag validation, `agy models` via `proc` cleanup with nil Subfleet env) never inject bridge proofs or create persisted conversations/rollouts.
- **Access control:** New refresh routes sit under `/api/v1/web/` behind existing `ProtectWebHandler` Origin/LAN protections.

## Overengineering and Overspecification Considerations

- **Justified additions:**
  - `backend_binding` + reconciled `(static_model, static_thinking)` with conditional `UPDATE`s is the minimal lock-free guard against cross-backend contamination and reload race resurrection (`SCN.03`, `SCN.11`).
  - `delivery='returned', outcome='returned'` plus structured `Controls.Hold` preserves `managed_attempts` FK and unique-index invariants while cleanly separating recoverable holds from failed chats (`SCN.05`, `SCN.13`).
  - `scope=workflows` avoids unrelated CLI launches when opening **Choose workflow**.
  - `managed_conversations.launch_failed` (`DEFAULT 0`) provides an unambiguous durable failure phase across daemon restarts without inferring open status from handle-local operation receipts.
  - Binding-scoped single-flight deduplication prevents duplicate CLI spawns across tabs or reloads.
- **Deliberately omitted:**
  - No idle daemon polling scheduler, no warm CLI process pool, no YAML knob for `catalogFreshnessTTL`, no durable 202 refresh-job/polling table, no response-only `catalog_revision` counter, no `default_updated_at_ms` column, and no throwaway generic ACP sessions.
- **Accepted limits & implementation verification items:**
  - **Inline `--api-key` Pi configurations:** Preserve configured argv provider/model pinning so UI overrides cannot redirect an inline key to a different provider.
  - **Standalone `agy models` TSV edge cases:** Verify representative CLI output during implementation for bare IDs and suffix edge cases.
- **Left to implementer:**
  - Internal helper splits inside `internal/usecase/execution/orchestrator_catalog.go`, exact repository helper signatures, CSS class naming, and exact `10-15s` probe timeout tuning.

## Open Questions

### QST.01: Bounded waiting HTTP 200 vs. async 202 + SSE for manual Refresh
- **Purpose & consequence:** Project architecture prefers async operations for noticeable latency, whereas manual Refresh runs a bounded (`10-15s`) operator-initiated probe whose UI mutation is non-blocking and cancellable and whose result updates `managed_orchestrator_state` (and, on live chat refresh, `managed_chats.controls`). If undecided before implementation, the OpenAPI endpoints and Web mutation handling could require rework between waiting HTTP `200` (matching existing `POST /api/v1/reload` and `POST /api/v1/web/workspaces/resolve`) and `202 Accepted` + SSE completion tracking.
- **Impact:** MEDIUM.
- **Expected answer:** Confirm bounded cancellable HTTP `200` (recommended: keeps actor pump and UI non-blocking without adding a refresh job lifecycle) or require `202 Accepted` + SSE completion events.
- **Done so far:** Checked existing Operator API precedents (`POST /api/v1/reload`, `POST /api/v1/web/workspaces/resolve`) and verified that the actor pump and HTTP cancel semantics remain non-blocking under bounded `200`.
- **Resolution:** Confirmed during technical solution approval before implementation begins.

### QST.02: Antigravity ACP live `Ready` Refresh omission and `Starting` `Stop` visibility
- **Purpose & consequence:** ACP v1 provides no live `models/list` RPC to add new selectable models to an already-open session, so the design omits **Refresh** on live `Ready`/`Working` Antigravity ACP sessions (keeping **Refresh** active in **New chat**, `Starting`, and `Released` chats, and everywhere on Codex and Pi) and exposes **Stop** during `Starting` once an early prompt is admitted (`delivery` is `preparing` or `dispatching`, keeping it hidden before input). If undecided, driver capability reporting and `Stop.tsx` gating could diverge from operator expectations.
- **Impact:** MEDIUM.
- **Expected answer:** Confirm omitting **Refresh** on live `Ready`/`Working` Antigravity ACP sessions alongside showing **Stop** for admitted `Starting` prompts (recommended), or request an alternative behavior (such as keeping **Refresh** on live Antigravity ACP solely for thinking-tier/global-cache refresh).
- **Done so far:** Verified ACP v1 `configOptions` handling in `internal/infra/driver/acp/controls.go` and standalone `agy models` probing in `internal/infra/driver/acp/antigravity/models_catalog.go`, and aligned [mockup.html](mockup.html) Views 3A, 3B, and 4 accordingly.
- **Resolution:** Confirmed during technical solution approval before implementation begins.

## References

- [Problem Statement](problem.md) - observed problems (`PRM.01`, `PRM.02`) and boundaries
- [Glossary](terms.md) - feature-specific terminology
- [Requirements & Critical Scenarios](prd.md) - approved `FRQ.01`-`FRQ.08`, `NRQ.01`-`NRQ.03`, and `SCN.01`-`SCN.13`
- [Conceptual UI Mockup](mockup.html) - approved interactive layout and states across all 5 views
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md) - quiet-chrome buttons, header navigation, and modal hierarchy
- [UI Time and Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md) - icon states and Tier 1-4 truncation priority
- `api/operator/main.tsp` - Operator Web HTTP API specification
- `internal/domain/chat/` - managed chat state machine (`chat.go`, `controls.go`, `images.go`)
- `internal/usecase/execution/` - managed chat runtime (`chat.go`, `chat_actor.go`, `chat_commands.go`, `chat_events.go`, `chat_handle.go`, `managed_interfaces.go`)
- `internal/usecase/workbench/`, `internal/usecase/catalog/`, `internal/usecase/daemon/`, and `internal/usecase/webmonitor/` - launch options, reload coordination, and task detail projection
- `internal/repository/execution/`, `internal/repository/inspection/`, and `internal/repository/sqlite/migrations/` - durable persistence, queries, and migrations
- `internal/infra/driver/{codex,pi,acp}` - managed driver probing, capability discovery, and error sanitization
- `web/src/components/{Launch,Composer,Settings,Queue,WorkflowPicker,TaskHeader,TaskActivity,Stop,ManagedControls,SearchSelect}.tsx` - affected Web Workbench UI components
