# Technical Solution: Web Workbench Launch Controls, Starting-State Continuity, Catalog Refresh, and Workflow Descriptions

## Problem Statement

See [problem.md](problem.md) (`PRM.01`: `PRB.01`, `PRB.01.1`, `PRB.02`, `PRB.03`; `PRM.02`: `PRB.04`, `PRB.05`), [terms.md](terms.md), approved requirements and critical scenarios in [prd.md](prd.md) (`FRQ.01`-`FRQ.08`, `NRQ.01`-`NRQ.03`, `SCN.01`-`SCN.13`), and the approved conceptual UI mockup in [mockup.html](mockup.html).

Core gaps addressed by this design:
- **No pre-launch or `Starting`-state model selection and prompt admission:** `GET /api/v1/web/launch-options` returns only orchestrator names, `POST /api/v1/web/tasks` takes no launch model/thinking override, and new chats stay blocked in `Starting` with empty `Capabilities` and `CanSend() == false` until assistant startup completes.
- **No durable per-orchestrator catalog cache or remembered defaults:** model catalogs live only inside live sessions (`managed_chats.controls`), with no durable cache across restarts, no static-config-change reset, and no backend-reassignment invalidation.
- **Session-coupled discovery without refresh:** drivers discover models only during full session startup, with no side-effect-free pre-session probe or live-handle refresh hook.
- **Opaque workflow pickers:** `workflow.Definition.Description` is dropped before reaching **New chat** (`Launch.tsx`) and the chat header's **Choose workflow** modal (`WorkflowPicker.tsx`), and the replacement confirmation view lacks consistent header/footer structure.

## Proposed Solution

Extend Subfleet's Clean Architecture layers through existing consumer-owned ports with four focused additions and no provider branching in shared layers:

1. **One SQLite state table (`managed_orchestrator_state`) plus a `launch_failed` flag on `managed_conversations`** to store each named orchestrator's backend binding, cached catalog + freshness timestamp, remembered UI `(model, thinking)` selection, and reconciled static `(model, thinking)` baseline.
2. **`Starting`-state continuity and pre-write recovery in `domain/chat` and `usecase/execution`** to seed new chats from cached capabilities (`Provisional: true`), allow settings edits and first-prompt submission during `Starting` (followed by immediate queueing), and return definitely-unsent stale-selection or image-limit rejections to the paused queue without marking the chat failed.
3. **Optional consumer-owned driver interfaces in `usecase/execution`** (`CatalogProber` for lightweight side-effect-free discovery and `ManagedRefresher` for live-handle rediscovery) coordinated by an in-package `orchestratorCatalog` helper with single-flight deduplication and non-blocking stale-while-revalidate background refreshes on launch reads only.
4. **Updated TypeSpec Operator Web API (`api/operator/main.tsp`) and Web Workbench UI (`web/src/`)** exposing structured launch options (with a probe-free `workflows` scope for **Choose workflow**), optional launch overrides, bounded cancellable manual **Refresh** endpoints, detail-only `GetTask` projections for pending/refused prompts, frozen per-open **New chat** snapshots, `Starting`-state composer controls, and the redesigned **Choose workflow** confirmation modal matching [mockup.html](mockup.html).

### 1. Package Ownership and Dependency Direction

All interfaces remain owned by their consuming packages with compile-time assertions directly under each implementing struct, handle, or optional profile (`ifaceguard`-compliant, zero new import cycles):

```text
controller/web (HTTP + WorkbenchUsecase, MonitorUsecase; maps to api/operator/webapi)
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

- `internal/domain/chat` owns pure value types (`CatalogSnapshot`, `HoldNotice` with `HoldKind`, `ImageLimitError`, `Capabilities.Provisional`, `State.ConfiguredSelection`, `State.LaunchFailed`, `OrchestratorPolicy`) and pure rules (`CanEditSettings()`, `CanSend()`, `CanResume()`, `UnavailableSelection()`, `ImageBudget()`, initial default precedence). `State.ConfiguredSelection` sits on `chat.State` (outside `chat.Controls`), so hydrating it from `managed_conversations.settings` never double-persists it in `managed_chats.controls` JSON. Detail-only read DTOs stay out of `domain/chat` (`webmonitor.TaskRecord` + `webmonitor.PendingInput` live in `usecase/webmonitor`, mapped in `webmonitor.GetTask` to controller-owned `web.TaskSnapshot` + `web.PendingInput`, and mapped to `api/operator/webapi` in `controller/web/tasks.go`).
- `internal/usecase/execution` owns `drivers`, active `chatActor` handles, `orchestratorCatalog`, and `CanRefreshModels` (exposed to `webmonitor` through a narrow `RefreshCapability` interface accepting only domain/primitive task arguments, avoiding any reverse import).
- `internal/usecase/catalog` extends `LaunchOptions()` (returning `workbench.WorkflowOption{ID, Description}` and per-orchestrator static metadata under one immutable publication revision) and `ManagedCatalog`.
- `internal/usecase/daemon` calls `SessionLifecycle.ReconcileOrchestrators(ctx, candidate)` on startup and reload **after** config validation/materialization and **before** publishing the new catalog snapshot.

### 2. Persistence Model, Reload Reconciliation, and Default Precedence (`024_managed_orchestrator_state.sql`)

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

- **Backend binding (`FRQ.02`, `SCN.11`):** `backend_binding` is a non-secret compatibility key `<backend_name>|<driver>|<profile>|<bin>` (for example, `codex|codex_app_server||codex` or `antigravity|acp|antigravity|agy`). Reassigning an orchestrator to a different backend alias, driver kind, ACP profile, or executable invalidates its cached catalog and remembered default immediately.
- **Repository-local storage DTO:** `repository/execution` encodes/decodes `catalog_json` via a package-private DTO (`models`, `image_counts`, `image_bytes`, `image_known`) mapped to/from `chat.CatalogSnapshot`.
- **Reconciliation and guarded writes (`SCN.03`, `SCN.11`):**
  - On startup and reload (before publication), `ReconcileOrchestrators` runs inside one SQLite writer transaction:
    - Deletes rows for orchestrators removed from configuration.
    - For each configured orchestrator: if missing or `row.backend_binding != cfg.backend_binding`, replaces the row with empty `catalog_json`, `catalog_updated_at_ms = NULL`, empty defaults, and current `(backend_binding, static_model, static_thinking)`; otherwise if `(row.static_model, row.static_thinking) != (cfg.Model, cfg.Thinking)`, clears `default_model`/`default_thinking` and updates `(static_model, static_thinking)` while preserving the compatible `catalog_json`.
  - All runtime updates use conditional `UPDATE`s guarded by the reconciled row:
    - **Remembered preference** (inside the same writer tx as `ReserveChat` on explicit launch override, or `ChangeChat` on `chat.Settings`, never on replay or live readback): `UPDATE managed_orchestrator_state SET default_model=?, default_thinking=? WHERE configuration=? AND backend_binding=? AND static_model=? AND static_thinking=?`, passing the **currently published** `(backend_binding, static_model, static_thinking)` after confirming the chat's frozen binding equals the published `backend_binding`. Thus explicit `Settings` edits in an older compatible chat update the remembered default under the active static baseline, a reassigned-backend chat never writes to the new backend, and a writer racing against a reload affects `0` rows globally without failing the chat's local edit.
    - **Catalog observation** (live `readyChat`, live `CapabilitiesChanged` when inventory changed, or stateless `CatalogProber` completion): executes **only** when `len(models) > 0` (so a failed or fixed-model discovery never wipes a good cache or renews its TTL), running `UPDATE managed_orchestrator_state SET catalog_json=?, catalog_updated_at_ms=? WHERE configuration=? AND backend_binding=? AND (catalog_updated_at_ms IS NULL OR catalog_updated_at_ms <= ?)` using `observedAtMs` (probe start time or live commit time). Settings-only `Effective` changes do not bump `catalog_updated_at_ms`.
    - When a stateless probe sets `ImageKnown == false` (Antigravity `agy models`) and the matching same-binding row already has `ImageKnown == true` with `ImageBytes > 0`, preserve previously live-observed `ImageCounts`/`ImageBytes` for model names still present in the probed list (leaving cold-start `ImageCounts` empty).
  - `readChatRecord` joins `managed_chats.configuration` into `ManagedRecord.Configuration`.
- **Initial default precedence (`FRQ.02`):**
  1. If `row.BackendBinding == cfg.BackendBinding`, `(row.StaticModel, row.StaticThinking) == (cfg.Model, cfg.Thinking)`, `default_model != ""`, and `catalog.Supports((default_model, default_thinking))`: return `(default_model, default_thinking)`.
  2. Else if `cfg.Model != ""` or `cfg.Thinking != ""`: return the static configuration default (`configured_selection`).
  3. Else: return `mo.None[chat.Selection]()` (assistant native default).

### 3. Launch Intent, `Starting`-State Continuity, and Pre-Write Recovery (`FRQ.01`, `FRQ.07`, `FRQ.08`)

Keep four selection concepts distinct across `domain/chat` and `usecase/execution`:
1. **Static baseline (`ManagedSettings.Choice`):** immutable `config.yaml` preset (hydrated onto `State.ConfiguredSelection` on write and detail reads via `repository/execution/viewrow` for read-only display and provisional image lookup).
2. **Explicit launch override (`ManagedSettings.LaunchOverride mo.Option[chat.Selection]`):** populated **only** when **New chat** explicitly submitted a selected model (and optional thinking); hashed into `workbench.intent` so idempotent replays with a different choice return `409 Conflict`. Cold-start launches omit `model`/`thinking`, leaving `LaunchOverride = None`.
3. **Mutable next-turn preference (`Controls.Desired`):** initialized at `ReserveChat` only when `LaunchOverride` is `Some`; updated by `chat.Settings`.
4. **Frozen attempt selection (`ManagedRecord.Selection`):** captured once in `begin()` on `Send` or `Claim`; unaffected by subsequent `Settings` edits while that attempt is `Preparing`/`Working` (`SCN.04`).

#### Creation Seeding vs. Reopen Continuity
- **At `ReserveChat` (new chat):** inside the writer tx, if `managed_orchestrator_state` matches the active binding and has cached `models`, seed `Controls.Capabilities` with `Provisional: true`, `Revision: 0`, `Models`, `ImageCounts`, and `ImageBytes` (`Effective: None`, `Commands: nil`, `Steer: false`). If `LaunchOverride` is `Some(sel)`, set `Controls.Desired = mo.Some(sel)` and `Controls.SettingsRevision = 1`.
- **At `openChat` (reopen of `Released`, `Failed` retry, or restart recovery):** preserve `Controls.Desired`, `SettingsRevision`, `UsedRevision`, `Queue`, `Hold`, and any frozen `Preparing` attempt. Clear `State.LaunchFailed = false` and live-only capability fields (`Effective: None`, `Commands: nil`, `Steer: false`, `SteerImages: false`, `Revision: 0`), setting `Provisional: true` and refreshing `Models`/`ImageCounts`/`ImageBytes` from matching `managed_orchestrator_state` (falling back to previously saved catalog fields if none).
- **Provisional image budget (`SCN.13`):** remove the unconditional `Status == Starting && Revision == 0 -> hostImageLimits()` fallback in `domain/chat/images.go`. `State.ImageBudget(false)` evaluates `caps.ImageBudget(choice, false)` where `choice` resolves `Controls.Desired -> Capabilities.Effective -> State.ConfiguredSelection` (only when `caps.ImageCounts[model] > 0`, else `0`). Cold-start new chats with no cache therefore omit image upload (`SCN.13` Case A), while cached image-capable models allow upload (`SCN.13` Case B).

#### Domain Permissions and `Starting`-State Admission
- **`State.UnavailableSelection() bool`:** when `Desired` is `Some(d)`: if `len(Capabilities.Models) > 0`, returns `!Capabilities.CanApplySaved(d)` (covering both live `Ready` and refreshed `Starting`/`Released` catalogs); else if `!Capabilities.Provisional && Capabilities.Revision > 0`, returns `!Capabilities.Confirms(d)` (fail-closed if live listing returned no picker and did not confirm `d`). Otherwise `false`.
- **`State.CanEditSettings() bool`:** `!Stopping && Active.IsNone() && (Status == Starting || Status == Ready || Status == Working || (!Blocked && Status == Released))`. Used identically in `State.Select` (alongside existing epoch, `Capabilities.Supports`, and `SettingsRevision` guards) and UI projection so operators can always repair an unavailable selection.
- **`State.CanSend() bool`:** `!Stopping && Active.IsNone() && !UnavailableSelection() && (Status == Ready || (Status == Starting && Delivery == "" && len(Queue) == 0) || (!Blocked && Status == Released))`.
- **`State.CanQueue() bool`:** unchanged (`!Stopping && (InFlight() || pendingStart())`, where `pendingStart()` is `Status == Starting && Delivery == execution.Preparing`).
- **`State.CanSelectWorkflow() bool`:** `!Stopping && Active.IsNone() && (Status == Ready || (!Blocked && Status == Released))`.
- **`State.CanResume() bool`:** `!Blocked && CanSend() && Controls.Held() && len(Queue) > 0 && Overflow() == ""` (explicit `Resume` atomically clears `Controls.Hold` upon claiming).
- **`State.Claim(false)`:** checks both `UnavailableSelection()` and `Overflow()`, pausing the queue (`Controls.Paused = true`) if either blocks automatic dispatch.
- **`Send` during `Starting` (`managedRuntime.admit`):** when `i.Kind == chat.Send` and `v.Status == chat.Starting` (`Delivery == ""`), call `begin(r, [msg], false)` (`Delivery = execution.Preparing`, freezing `r.Selection`) and keep `Status = chat.Starting` without spawning a second open. Follow-up messages queue immediately, later `Settings` edits target the next turn (`SCN.04`), and `Stop` enables while `Delivery` is `preparing` or `dispatching`.

#### Direct Launch with Graceful Stale-Override Fallback in Drivers
Fresh opens (`backendID == ""`) receive `LaunchOverride` via `ManagedOpen` (saved continuations/resumes never replay a creation override). Drivers apply valid overrides natively (`FRQ.01`), while treating an unsupported cached `LaunchOverride` as a non-fatal mismatch so the healthy session still opens and hands reconciliation to execution (`SCN.05`):
- **ACP (`applyManagedSession`):** attempts the effective target after `session/new` (keeping Antigravity's empty-catalog retry/bridge rotation). When `LaunchOverride` is present and its model or dependent thinking tier is missing from `ConfigOptions`, keeps the healthy session on its actual options, emits live `CapabilitiesChanged`, and returns `nil`.
- **Codex (`Acquire` / `qualify`):** passes the launch target to `thread/start`. When `LaunchOverride` is present and `thread/start` returns an explicit pre-creation model/effort RPC rejection, retries once without `model`/`effort`, updates the handle's submission plan to the actual confirmed `(model, effort)` (so `turn_submission.go` never re-sends the stale override), runs `discover`, and emits live `CapabilitiesChanged`. Aligns `Transport.Select` readback with omitted partial thinking.
- **Pi (`StartManaged` / `Qualify`):** passes `--model` (splitting `provider/id`) and `--thinking` directly on argv when `LaunchOverride` is present and no inline `--api-key` is configured, keeping the healthy session open on unknown cached model during `Qualify` to emit live `CapabilitiesChanged`. When inline `--api-key` is configured, keeps argv provider/model pinning intact and applies `LaunchOverride` via `SelectSettings` only if supported under that bound provider. In `Transport.discover`, allow a missing current model in `get_available_models` so operators can repair away from a removed model (`SelectSettings` validates only the target choice).

#### Unified Pre-Write Hold (`holdUnsentAttempt`) and Prompt Recovery
For definitely-unsent `Delivery == execution.Preparing` rejections (at `readyChat`, `chatActor.submit`, `SelectSettings` dependent-tier failure, Pi preflight image/selection checks, or `inputBarrier`):

1. **Typed pre-write errors:**
   - `chat.ImageLimitError` (`domain/chat/images.go`): returned by `ImageLimits.Check` and reused by driver pre-write image checks (such as `pi/submission/managed_prompt.go:rpcCall.attach`), while preserving `execution.OverflowError` for encoded frame overflow. `inputBarrier` returns `chat.ImageLimitError` directly instead of wrapping it in `errSelectionChanged`, and `chatActor.apply` excludes it from `storageFault`.
   - `execution.SelectionMismatchError` (`usecase/execution/driver_errors.go`): returned only when a pre-write selection/dependent-tier rejection occurs after emitting updated live `CapabilitiesChanged` (covering `chatActor.submit` unsupported choice / missing `ManagedSelector`, driver `SelectSettings` mismatch, and Pi preflight effective-selection drift).
   - Single classifier maps `ImageLimitError`/`OverflowError` -> `HoldImageLimit` (recording `RecordOverflow` for `OverflowError`) and `SelectionMismatchError`/`errSelectionChanged` -> `HoldSelection`. Transport loss, auth/permission errors, `chat.ErrStalePrompt`, and post-barrier (`Delivery != Preparing`) errors stay on ordinary failure/refusal paths.
2. **Non-failure closed attempt marker:** close returned-unsent attempts with internal sentinel `delivery = 'returned', outcome = 'returned'` and `c.Event = ""` (satisfying `one_active_managed_input` and `managed_operations` FK without writing a failed transcript row). Normalize consistently on read (`repository/inspection/tasks.go`, `repository/execution/chat.go`, `viewrow/receipt.go`) so `outcome='returned'` maps to `None` and `delivery='returned'` maps to `""`, never showing a false `Failed` badge.
3. **`holdUnsentAttempt` transition:** runs when `Epoch`, `AttemptID`, `Delivery == Preparing`, `handle != nil`, and restoring `r.Messages` preserves SQLite's `ORDER BY id` queue order (`len(Queue) == 0 || r.Messages[len-1].ID < Queue[0].ID` — always true for startup first prompts, claimed queued prefixes, and empty queues):
   - Sets `Status = chat.Ready`, closes Attempt as `returned/returned`, sets `FinishInput = chat.Done` (and preserves `FinishOpen = chat.Done` when triggered during `readyChat`), restores `r.Messages` to the paused queue (`Controls.Paused = true`), and sets `Controls.Hold = Some(HoldNotice{Kind, Reason, Selection, ItemID: r.Messages[0].ID})`.
   - Preserves any newer valid `Controls.Desired` without silently rerouting the held prompt until explicit **Resume** (`SCN.05`).
   - Clearing rules: withdrawing `Hold.ItemID` clears `Controls.Hold`; a valid `Settings` change clears `HoldSelection` (without auto-unpausing); explicit `Resume` atomically clears `Controls.Hold` upon claiming.
   - For the rare case of a direct `Send` sent past an older paused queue (`!r.Queued && r.Messages[len-1].ID > Queue[0].ID`), keep the older paused queue and its hold untouched and fall back to existing `retainHandle` refused-direct recovery.
4. **Idle settings application (`chatActor`):** on `Starting -> Ready`, set `a.appliedSettings = controls.SettingsRevision` only if `Desired` is None or confirmed by `Effective` (else leave `0` and wake); in `finishJob`, mark `a.appliedSettings = job.settings` on success or `SelectionMismatchError` to avoid retry loops.
5. **Launch-failure phase & detail-only `PendingInput` (`SCN.04`, `SCN.06`):**
   - `failChat` sets `State.LaunchFailed = (r.State.Status == chat.Starting)` (persisted to `managed_conversations.launch_failed` in the same commit); `openChat`/`readyChat`/`releaseChat`/`stopChat` clear it to `false`. Governs **`Retry launch`** vs `Resume chat` in `TaskHeader`.
   - `repository/inspection/tasks.go:ReadTask` populates `webmonitor.TaskRecord.PendingInput` (detail `GetTask` ONLY, never `ListTasks`) from `managed_attempts` + `managed_members` + `managed_messages` whenever the latest attempt is direct (`queued = 0`), has no `input_sent` event, and has `delivery IN ('preparing', 'dispatching', 'refused')`. Any browser therefore sees the admitted prompt above startup progress (`SCN.04`) and retains `Not delivered` + original text/image recovery across reloads or `Retry launch` until a new attempt supersedes it (`SCN.06`), deduplicated by `(task_id, attempt_id)` with local journal and never auto-replayed.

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

- **Codex (`infra/driver/codex`):**
  - `CatalogProber`: resolves binary via `compat.LookPath` + `compat.ProbeExecutable`, launches probe-neutral `codex app-server --stdio` (no `mcp_servers.subfleet`, no bridge proof, nil Subfleet env, validated `extra_args`, `cwd = ""`), runs `initialize` + `initialized` (stopping before `config/read`, `PrepareEffect`, and `thread/start`), pages `model/list`, and cleans up its process group within `15s` (`ImageKnown: true`).
  - `ManagedRefresher` (on live handle): runs serialized `model/list` on the idle command loop preserving `thread`, `provider`, and `Effective`, bumping `caps.Revision` on change, returning cleanly when unchanged, and leaving prior controls intact on error.
- **Pi (`infra/driver/pi`):**
  - `CatalogProber`: validates `extra_args` with a probe-safe check (rejecting `--session`, `--session-id`, `--resume`, `--continue`, `--fork`, `--extension`/`-e`, `--no-mcp`, `--`), spawns `pi --mode rpc --no-session --no-extensions` with nil Subfleet env and no temp extension dir, runs `get_available_models` with direct EOF/stderr exit handling, maps via existing `nativeModel` helpers, and exits within `15s` (`ImageKnown: true`).
  - `ManagedRefresher` (on live handle): runs serialized strict `idle` + `get_available_models` + `get_available_thinking_levels` + `get_commands` (propagating RPC failures, tolerating a removed current model in `discover`, and succeeding cleanly when unchanged).
- **ACP (`infra/driver/acp`) + Antigravity profile (`infra/driver/acp/antigravity`):**
  - `acp.Service` delegates `CatalogProber` to the profile's optional `CatalogProbeProfile` interface.
  - `antigravity` profile runs standard `agy models` via `proc` cleanup with nil Subfleet env, `AGY_CLI_DISABLE_AUTO_UPDATE=true` + backend env, `cwd = ""`, and `10s` timeout (never accessing auth token files separately). Shares one TSV parser stripping canonical thinking suffixes (`none`, `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`) while keeping bare IDs (`ModelOnly: true`), returning explicit errors on failure or empty output (`ImageKnown: false`).
  - On successful `ProbeModelCatalog`, clear `acp/thinking_cache.go` `observed` and `probed` entries for that backend so subsequent opens pick up refreshed thinking tiers.
  - ACP v1 has no live `models/list` RPC to expand an open session's `configOptions`, so `acp.handle` returns `SupportsLiveRefresh() == false` (Antigravity shows **Refresh** in **New chat**, `Starting`, and `Released`, omitting it on live `Ready`/`Working`).
  - `generic` ACP implements neither interface (`can_refresh_models: false` everywhere; passive discovery from live sessions only — `SCN.09`).
- **Proof-free credential redaction (`NRQ.02`, `SCN.12`):** guard `if plan.Proof != ""` in Codex `modelDiagnostic`, and sanitize configured secret env values, inline Pi `--api-key`, native RPC error payloads, and stderr across both `ProbeModelCatalog` and `RefreshCapabilities`.

### 5. Refresh Orchestration and Shutdown Lifecycle

Inside `internal/usecase/execution/orchestrator_catalog.go`:

- **Freshness TTL:** `const catalogFreshnessTTL = 12 * time.Hour`.
- **Single-flight deduplication:** `inFlight map[probeKey]*probeCall` keyed by `(configuration, publication_revision)` so tabs share one probe while pre- and post-reload probes never coalesce. Probes run under a context canceled on `s.shutdown` (bounded by `10-15s`) and tracked by the existing admission gate / `s.actors` WaitGroup so `Serve` shutdown (`internal/app/service.go`) drains probes via `daemon.Service.Close()` -> `execution.Service.Close()` before SQLite closes. HTTP cancel unblocks the caller immediately and cancels the probe only if no waiters remain.
- **Scoped launch reads:**
  - `GET /api/v1/web/launch-options?scope=workflows` (used by `WorkflowPicker.tsx`) reads only `Catalog` publication (`revision` + `workflows`) with **zero** directory queries or probes.
  - `GET /api/v1/web/launch-options` (`scope=launch`, used by `Launch.tsx`) returns one immutable `Catalog` publication + persisted `managed_orchestrator_state` immediately, scheduling deduplicated background probes (concurrency cap `2`) for stale/missing refreshable orchestrators that write only to SQLite.
- **Manual **New chat** refresh (`RefreshOrchestrator(ctx, configuration, revision)`):** validates `revision` against active `Catalog` (`409` if stale), verifies `SupportsCatalogProbe`, runs/joins single-flight probe, commits via guarded `UPDATE` if publication still matches, and returns the updated `workbench.OrchestratorCatalog`.
- **Manual chat refresh (`RefreshChatModels(ctx, taskID)`):** governed by one `CanRefreshModels(state, settings)` rule (also exposed to `webmonitor` for `GetTask`):
  - **`Status == Ready` (`ManagedRefresher`):** releases `managed.mu`, dispatches a bounded `refreshRequest` on `chatActor.refresh` (requiring `ReadyIdle() && !busy && handle != nil`, `409` otherwise), keeps the pump responsive for `CapabilitiesChanged`, handles errors non-fatally, updates `managed_orchestrator_state` on success (`len(models) > 0`), and unblocks waiters cleanly on Stop/TTL/shutdown.
  - **`Status == Starting` or `Status == Released` (`CatalogProber`):** runs/joins stateless probe outside locks, updates `managed_orchestrator_state`, and applies via `ChangeChat` only after re-verifying `epoch`, `status`, and `!archived` (discarding if live `Ready` won first; clearing stale live-only `Commands`/`Steer` on `Released` with `Provisional: true`); emits `ExecutionCommitted` and returns updated `chat.State`.
  - **`Status == Working`:** returns `409 Conflict` (UI disables **Refresh** while `Working` when live refresh is supported, omitting it otherwise).

### 6. Operator API Contract (`api/operator/main.tsp`)

All endpoints and types live in `api/operator/main.tsp` and regenerate Go (`api/operator/webapi`) and TypeScript (`web/src/api/schema.gen.ts`) bindings via `task generate`:

- **`WebWorkflowOption`**: `{ id: string; description: string; }`
- **`WebModelChoice`**: adds `model_only?: boolean`.
- **`WebLaunchOrchestrator`**: `{ name: string; models: WebModelChoice[]; default_selection?: WebSelection; configured_selection?: WebSelection; can_refresh_models: boolean; catalog_updated_at?: utcDateTime; }`
- **`WebLaunchOptions`**: `{ orchestrators: WebLaunchOrchestrator[]; revision: string; directories: string[]; workflows: WebWorkflowOption[]; }` (all arrays non-null; `orchestrators`/`directories` empty when `scope=workflows`).
- **`GET /api/v1/web/launch-options`**: optional query `scope?: "launch" | "workflows"` (default `"launch"`).
- **`WebResolution`**: updates `workflows: WebWorkflowOption[]` (zero probing).
- **`WebCreateTask`**: adds optional `` `model`?: string `` and `thinking?: string` (reject whitespace-only values or `thinking` without `model` with `400`; hash into `workbench.intent`).
- **`WebHoldNotice`**: `{ kind: "selection" | "image_limit"; reason: string; selection?: WebSelection; item_id: int64; }`
- **`WebPendingInput`**: `{ attempt_id: int64; text: string; images: WebImage[]; delivery: "preparing" | "dispatching" | "refused"; }`
- **`WebControls`**: adds `can_refresh_models: boolean`, `can_edit_settings: boolean`, `provisional?: boolean`, `configured_selection?: WebSelection`, and `hold?: WebHoldNotice`.
- **`WebChat`**: adds `launch_failed?: boolean` and detail-only `pending_input?: WebPendingInput` (omitted on list endpoints).
- **Manual refresh endpoints (bounded cancellable HTTP `200`, matching existing `/reload` and `/workspaces/resolve` while keeping UI mutations and the actor pump non-blocking):**
  - `POST /api/v1/web/orchestrators/{configuration}/models/refresh` (body `{ revision: string }`) -> `200 WebLaunchOrchestrator` | `400/404/409/502/500 WebCommandError`.
  - `POST /api/v1/web/tasks/{id}/models/refresh` -> `200 WebChat` | `400/404/409/502/500 WebCommandError`.

### 7. Web Workbench UI Adaptation (`web/src/`)

Adapt [mockup.html](mockup.html) to existing Ant Design / `SearchSelect` / `IconButton` primitives in `web/src/` (keeping `prd.md` authoritative where demo scripts simplified interactions):

- **`SearchSelect` + `WorkflowOptionRow`:** add optional `searchText?: string` so filtering matches `id` and `description` while the trigger displays compact `Workflow: <id>`. `WorkflowOptionRow` puts monospace `id` left (`flex: 0 1 auto; min-width: 0`) and muted truncated `description` right (`flex: 1 1 0; min-width: 0; max-width: max-content; margin-left: auto`) with full `title` tooltip.
- **`Launch.tsx` (**New chat**):**
  - Uses `['launch-options', openSeq]` (`scope=launch`) and captures that open's completed response as the frozen snapshot for the modal lifetime (allowing explicit replacement on `409` recovery with workspace preserved).
  - Initializes per-orchestrator picks from `default_selection ?? configured_selection`; sends explicit `model`/`thinking` in `WebCreateTask` only when chosen from a loaded catalog.
  - Fixed-height `28px` settings bar below **Orchestrator**: searchable `Model`, non-searchable `Thinking` (hidden when `thinking.length === 0`; interactive model switches preserve a matching tier or enter `"Choose thinking"` per `FRQ.01`), and `26×26px` ghost `IconButton` (`ReloadOutlined`) when `can_refresh_models` is true, with `useDelayedValue` anti-flicker spinner.
  - Cold start (`models.length === 0`): fixed-height `.sf-settings-static` (`configured_selection` or `Default model`) plus ghost `Refresh` when `can_refresh_models` is true (omits row completely when neither exists).
  - Manual **Refresh** uses a cancellable `25s` mutation bound to `(openSeq, configuration, revision)`, updating only that orchestrator in place, flagging/prompting cleanly if the chosen model disappeared (`SCN.12`), and showing errors inline without clearing workspace selection or disabling **Start chat**.
  - Footer **Workflow** picker uses `SearchSelect` (`allowClear`, `popupMatchSelectWidth={false}`, capped to `min(520px, 90vw)`) with `WorkflowOptionRow`.
- **`Composer.tsx`, `Settings.tsx`, `Queue.tsx`, `TaskHeader.tsx`, `Stop.tsx`, `ManagedControls.tsx`, `TaskActivity.tsx`:**
  - `Composer.tsx` gates `Settings` on `controls.can_edit_settings` and revalidates `choosing` against current `models` when options update.
  - `Settings.tsx`: renders `.sf-settings-static` (`desired ?? effective ?? configured_selection`, or `Default model` during `Starting` / when `can_refresh_models` is true) + ghost `Refresh` when `models.length === 0`; renders `Model`, optional `Thinking`, and ghost `Refresh` (disabled during `working` or refreshing, with `useDelayedValue`) when `models.length > 0`. Surfaces inline alerts for unavailable `desired`, missing `effective`, and `controls.hold`; on narrow viewports (`390px`), alert actions wrap cleanly below the text and preserve explicit **Resume** on paused items (`SCN.05`). Manual **Refresh** runs outside `workbenchJournal` command locks and refetches exact task detail.
  - `TaskActivity.tsx`, `ManagedControls.tsx`, `TaskHeader.tsx`, `Stop.tsx`: render `pendingSend` from `work.local.pending` or server `chat.pending_input` (`preparing`/`dispatching`) above startup progress (`SCN.04`); show **`Retry launch`** when `chat.launch_failed` is true; merge server `chat.pending_input` (`delivery === 'refused'`) with tab-local recovery by `(task_id, attempt_id)` (`SCN.06`); enable **Stop** during `Starting` once `delivery` is `preparing` or `dispatching`.
- **`WorkflowPicker.tsx` (**Choose workflow** modal):** fetches `GET /api/v1/web/launch-options?scope=workflows`, renders vertical `WorkflowOptionRow` list with active workflow disabled and marked `Active`, and uses `[←] Replace workflow [×]` header + plain copy + single footer (`Cancel`, primary `Replace workflow`) on confirmation (`SCN.10`).

## Performance and Resource Considerations

- **No idle background overhead:** zero periodic polling timers or CLI spawns when idle.
- **Bounded probing:** `scope=workflows` triggers zero probes; `scope=launch` background refreshes are single-flight deduplicated per `(configuration, publication_revision)`, concurrency-capped at `2`, and bounded by `10-15s` timeouts with process-group cleanup.
- **Bounded payloads:** `pending_input` is projected only on single-task `GetTask`, keeping `ListTasks` and startup SSE payloads bounded (`AGENTS.md` Architecture Decision 8). Large provider catalog payload/latency characteristics (such as Pi) will be measured during implementation verification.

## Rollout and Data Migration

- Additive goose migration `024_managed_orchestrator_state.sql` runs automatically on daemon startup with no backfill required (forward-only; downgrade to pre-`024` binaries is out of scope).
- Existing `managed_chats.controls` JSON rows without `provisional` or `hold` decode cleanly with Go zero values.
- `api/operator/main.tsp` changes regenerate Go and TypeScript bindings together via `task generate` and embed the SPA via `task build-web`.
- Update existing tests encoding migration count, legacy `WebLaunchOptions` shape, or old blocked-`Starting` assumptions alongside new fake-CLI unit, integration, and `itestkit` E2E tests covering `SCN.01`-`SCN.13`.
- **Sequencing overlap:** Do not run in parallel with `RM26` ([post-rm12-execution-refactoring](../post-rm12-execution-refactoring/proposal.md); shared managed execution and driver files: `chat_actor.go`, `chat_events.go`, `controls.go`, `pi/*`, `acp/*`) or `RM17` ([web-frontend-refactoring](../web-frontend-refactoring/proposal.md); shared `web/src/components/` files and tests); sequence them explicitly.

## Security Considerations

- **Antigravity authentication:** `antigravity` catalog probing runs only standard `agy models` (`AGY_CLI_DISABLE_AUTO_UPDATE=true`), never reading, copying, mounting, or passing auth token files separately.
- **Credential redaction:** `CatalogProber` and `ManagedRefresher` error paths sanitize configured secret env values, inline `--api-key`, native RPC error data, and stderr (including empty-`plan.Proof` guard in Codex `modelDiagnostic`).
- **Side-effect isolation:** probes omit bridge config/proofs and never create persistent sessions or rollouts.
- **Access control:** new refresh endpoints sit under `/api/v1/web/` behind `ProtectWebHandler`.

## Overengineering and Overspecification Considerations

- **Justified additions:**
  - `managed_orchestrator_state` with conditional `UPDATE`s cleanly handles reload resets and backend reassignments (`SCN.03`, `SCN.11`) without global locks across I/O.
  - `delivery='returned', outcome='returned'` + `Controls.Hold` preserves existing SQLite FK/unique invariants while separating recoverable startup holds from failed chats (`SCN.05`, `SCN.13`).
  - `managed_conversations.launch_failed` gives an unambiguous launch-failure signal across restarts without querying handle-local operation receipts.
  - `scope=workflows` prevents unrelated CLI spawns when opening **Choose workflow**.
- **Deliberately omitted (proportionality for a local single-user developer tool):**
  - No idle daemon polling scheduler, no warm CLI process pool, no YAML knob for `catalogFreshnessTTL`, no durable 202 refresh-job table, and no custom queue-ordering column for priority insertion past an older paused queue.
  - No per-driver installation-identity hook or env-hash comparison on every live chat write: changing internal backend paths/env (such as `codex_home`) under the exact same alias/binary is easily refreshed with one click on **Refresh** rather than adding cross-layer identity machinery.
  - No multi-flag capability provenance state machine (`RemovedEffective`/`CatalogObserved`/`DiscoveryError`): simply refusing to overwrite cache with empty `Models` and warning in `Settings` when an effective model disappears covers real usage cleanly.
  - No per-backend generation counters or live-handle cache re-sync inside ACP's `thinkingCache`: clearing cached `observed`/`probed` entries for that backend on `ProbeModelCatalog` is sufficient.
  - Pi pre-RPC exit on a removed provider follows normal `SCN.06` startup failure recovery (no blanket process retry); inline `--api-key` Pi configs keep argv provider pinning intact.
- **Left to implementer:**
  - Internal helper splits in `orchestrator_catalog.go`, exact repository helper signatures, CSS class naming, `10-15s` probe timeout tuning, and verifying real `agy models` TSV edge cases during implementation.

## Open Questions

No open questions remain. Both manual **Refresh** HTTP semantics (bounded cancellable `200` without an extra job lifecycle) and Antigravity ACP live-session **Refresh** omission (keeping **Refresh** in **New chat**, `Starting`, and `Released`, and across all eligible states on Codex and Pi) are settled.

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
