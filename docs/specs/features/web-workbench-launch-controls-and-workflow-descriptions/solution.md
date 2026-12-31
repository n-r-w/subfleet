# Technical Solution: Web Workbench Launch Controls, Starting-State Continuity, Catalog Refresh, and Workflow Descriptions

## Problem Statement

See [problem.md](problem.md) (`PRM.01`: `PRB.01`, `PRB.01.1`, `PRB.02`, `PRB.03`; `PRM.02`: `PRB.04`, `PRB.05`), [terms.md](terms.md), and reconciled requirements and critical scenarios in [prd.md](prd.md) (`FRQ.01`-`FRQ.08`, `NRQ.01`-`NRQ.03`, `SCN.01`-`SCN.13`).

Core gaps addressed by this design against current `master`:
- **No pre-launch or `Starting`-state model controls or launch override:** `GET /api/v1/web/launch-options` returns only `configurations: string[]` and `workflows: string[]`, `POST /api/v1/web/tasks` takes no launch model/thinking override, and `ReserveChat`/`openChat` leave `Starting` chats with empty `Capabilities` (`models: []`) until assistant startup completes.
- **No durable per-orchestrator catalog cache or remembered defaults:** model catalogs persist only on individual chats (`managed_chats.controls`), with no per-orchestrator durable cache, no remembered `(model, thinking)` across chats, no static-config-change reset, and no backend-reassignment invalidation.
- **Session-coupled discovery without refresh:** drivers discover models only during live session open, with no side-effect-free `CatalogProber` or live-handle `ManagedRefresher` port.
- **Pre-write stale selection / image-limit hold and launch-failure phase:** while ISS.51 already provides immediate `Starting` first-prompt admission (`ordinary_posted`), follow-up queueing, and failed-launch recovery, a stale cached selection or stricter live image capability on a direct `Starting` prompt needs safe return to the paused queue (`Controls.Hold`), and startup failure after admitting an early prompt needs a durable `launch_failed` marker so the header shows `Retry launch` rather than `Resume chat`.
- **Opaque workflow pickers:** `workflow.Definition.Description` is dropped before reaching **New chat** (`LaunchDialog.tsx`) and **Choose workflow** (`WorkflowPicker.tsx`), **Choose workflow** fetches the full launch-options endpoint, and its replacement confirmation lacks `[←] Replace workflow [×]` header navigation and footer consistency.

## Proposed Solution

Extend Subfleet's Clean Architecture layers through consumer-owned ports with four focused additions and no provider branching in shared layers:

1. **One SQLite state table (`managed_orchestrator_state`) plus `launch_failed` on `managed_conversations` (`039_managed_orchestrator_state.sql`)** to store each named orchestrator's backend binding, cached catalog (`Models`, `Images`, `ImageKnown`) + freshness timestamp, remembered UI `(model, thinking)` selection, and reconciled static `(model, thinking)` baseline.
2. **Provisional `Starting`-state settings continuity and unified pre-write hold (`holdUnsentAttempt`) in `domain/chat` and `usecase/execution`** building directly on ISS.41 (`ImageLimits`) and ISS.51 (`ordinary_posted` + `ordinaryTerminal` safe return): seed new and reopened `Starting` chats from cached capabilities (`Provisional: true`), allow editing settings during `Starting`, return definitely-unsent stale-selection or image-limit rejections to the paused queue (`Controls.Hold`) without marking the chat failed, and persist `State.LaunchFailed` for `Retry launch`.
3. **Optional consumer-owned driver interfaces in `usecase/execution`** (`CatalogProber` for lightweight side-effect-free discovery and `ManagedRefresher` for live-handle rediscovery) coordinated by an in-package `orchestrator_catalog.go` helper with single-flight deduplication and non-blocking stale-while-revalidate background refreshes on launch reads only.
4. **Strictly additive Operator Web API (`api/operator/main.tsp`) and lazy-isolated Web Workbench UI (`web/src/`)** keeping existing routes/fields intact (`configurations`, `workflows`), adding optional structured launch/workflow/controls fields plus dedicated probe-free `GET /api/v1/web/workflow-options` and manual refresh endpoints, and isolating new launch/workflow picker UI and styles inside lazy chunks within `web/build/startupPolicy.ts`.

### 1. Package Ownership and Dependency Direction

All interfaces remain owned by their consuming packages with compile-time assertions directly under each implementing struct (`ifaceguard`-compliant, zero import cycles):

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
 storage DTOs)                           to optional CatalogProbeProfile)
```

- `internal/domain/chat` owns pure value types (`CatalogSnapshot`, `HoldNotice` with `HoldKind`, `ImageLimitError`, `Capabilities.Provisional`, `Capabilities.ImageKnown`, `State.ConfiguredSelection`, `State.LaunchFailed`, `OrchestratorState`) and pure rules (`CanEditSettings()`, `CanSend()`, `CanResume()`, `UnavailableSelection()`, `ImageBudget()`, initial default precedence). `State.ConfiguredSelection` lives on `chat.State` (hydrated from `managed_conversations.settings`), never double-persisted inside `managed_chats.controls` JSON.
- `internal/usecase/execution` owns `drivers`, active `chatActor` handles, `orchestratorCatalog`, and `CanRefreshModels` (exposed to `webmonitor` through a narrow `RefreshCapability` interface accepting only `chat.State` and `ManagedSettings` / configuration name, avoiding any reverse import).
- `internal/usecase/catalog` extends `LaunchOptions()` (returning `WorkflowOptions []WorkflowOption{ID, Description}` and per-orchestrator launch metadata under one immutable publication revision) and `ManagedLaunch`.
- `internal/usecase/daemon` calls `SessionLifecycle.ReconcileOrchestrators(ctx, candidate)` on startup and reload **after** config validation/materialization and **before** publishing the new catalog snapshot.

### 2. Persistence Model, Reload Reconciliation, and Default Precedence (`039_managed_orchestrator_state.sql`)

Add forward migration `internal/repository/sqlite/migrations/039_managed_orchestrator_state.sql` (with `-- +goose Down`):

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

-- +goose Down
ALTER TABLE managed_conversations DROP COLUMN launch_failed;
DROP TABLE managed_orchestrator_state;
```

- **Backend binding (`FRQ.02`, `SCN.11`):** `backend_binding` is a canonical JSON string encoding `[backend_name, driver, profile, bin]` (unambiguous for arbitrary alias/path strings, non-secret). Reassigning an orchestrator to a different backend alias, driver kind, ACP profile, or executable invalidates its cached catalog and remembered default immediately.
- **Repository-local storage DTO:** `repository/execution` encodes/decodes `catalog_json` via a package-private DTO (`models`, `images` with `supported`/`max_per_message`/`max_per_request`, `image_known`) mapped cleanly to/from `chat.CatalogSnapshot`. No obsolete `image_counts` or `image_bytes` fields.
- **Reconciliation and guarded writes (`SCN.03`, `SCN.11`):**
  - On startup and reload (before `catalog.Publish`), `ReconcileOrchestrators` runs inside one SQLite writer transaction:
    - Deletes rows for orchestrators removed from configuration.
    - For each configured orchestrator: if missing or `row.backend_binding != cfg.backend_binding`, replaces the row with empty `catalog_json`, `catalog_updated_at_ms = NULL`, empty defaults, and current `(backend_binding, static_model, static_thinking)`; otherwise if `(row.static_model, row.static_thinking) != (cfg.Model, cfg.Thinking)`, clears `default_model`/`default_thinking` and updates `(static_model, static_thinking)` while preserving the compatible `catalog_json`.
  - All runtime updates use conditional `UPDATE`s guarded by the reconciled row:
    - **Remembered preference** (inside the same writer tx as `ReserveChat` on explicit launch override, or `ChangeChat` on `chat.Settings`, never on replay or live readback): `UPDATE managed_orchestrator_state SET default_model=?, default_thinking=? WHERE configuration=? AND backend_binding=? AND static_model=? AND static_thinking=?`, passing the **currently published** `(backend_binding, static_model, static_thinking)` after confirming the chat's frozen binding equals the published `backend_binding`. Thus explicit `Settings` edits in an older compatible chat update the remembered default under the active static baseline, a reassigned-backend chat never writes to the new backend, and a writer racing against reload affects `0` rows globally without failing the chat's local edit.
    - **Catalog observation** (live `readyChat`, live `CapabilitiesChanged` when model/image inventory changed, or stateless `CatalogProber` completion): executes **only** when `len(models) > 0` (so a failed or fixed-model discovery never wipes a good cache or renews its TTL), running `UPDATE managed_orchestrator_state SET catalog_json=?, catalog_updated_at_ms=? WHERE configuration=? AND backend_binding=? AND (catalog_updated_at_ms IS NULL OR catalog_updated_at_ms <= ?)` using `observedAtMs`. Settings-only `Effective` changes do not bump `catalog_updated_at_ms`.
    - When a stateless probe sets `ImageKnown == false` (Antigravity `agy models`) and the matching same-binding row already has `Images` entries from prior live sessions, preserve previously live-observed `Images[name]` for model names still present in the probed list while keeping `ImageKnown: false` for any unobserved new models.
  - `readChatRecord` joins `managed_chats.configuration` into `ManagedRecord.Configuration` and hydrates `State.ConfiguredSelection` from `ManagedSettings.Choice`. `viewrow.Controls` also hydrates `State.ConfiguredSelection` and `State.LaunchFailed` on detail reads.
- **Initial default precedence (`FRQ.02`):**
  1. If `row.BackendBinding == cfg.BackendBinding`, `(row.StaticModel, row.StaticThinking) == (cfg.Model, cfg.Thinking)`, `default_model != ""`, and (`len(catalog.Models) == 0` OR `catalog.Supports(defaultSelection)`): return `(default_model, default_thinking)`.
  2. Else if `cfg.Model != ""` or `cfg.Thinking != ""`: return the static configuration default (`configured_selection`).
  3. Else: return `mo.None[chat.Selection]()` (assistant native default).

### 3. Launch Intent, `Starting`-State Continuity, and Pre-Write Hold (`FRQ.01`, `FRQ.07`, `FRQ.08`)

Keep four selection concepts distinct across `domain/chat` and `usecase/execution`:
1. **Static baseline (`ManagedSettings.Choice`):** immutable `config.yaml` preset (hydrated onto `State.ConfiguredSelection` for read-only display and provisional image lookup).
2. **Explicit launch override (`ManagedSettings.LaunchOverride mo.Option[chat.Selection]`):** populated **only** when **New chat** explicitly submitted a selected `model` (and optional `thinking`); hashed into `workbench.intent` ONLY when present so existing no-override operation replays keep their exact digest and conflicting explicit choices return `409 Conflict`.
3. **Mutable next-turn preference (`Controls.Desired`):** initialized at `ReserveChat` only when `LaunchOverride` is `Some`; updated by `chat.Settings`.
4. **Frozen attempt selection (`ManagedRecord.Selection`):** captured once in `begin()` on `Send` or `Claim`; unaffected by subsequent `Settings` edits while that attempt is `Preparing`/`Working` (`SCN.04`).

#### Creation Seeding vs. Reopen Continuity
- **At `ReserveChat` (new chat):** inside the writer tx, if `managed_orchestrator_state` matches the active binding and has cached `models`, seed `Controls.Capabilities` with `Provisional: true`, `Revision: 0`, `Models`, `Images`, and `ImageKnown` (`Effective: None`, `Commands: nil`, `Steer: false`, `SteerImages: false`, `Compact: false`). If `LaunchOverride` is `Some(sel)`, set `Controls.Desired = mo.Some(sel)` and `Controls.SettingsRevision = 1`, and update the remembered default atomically.
- **At `openChat` (reopen of `Released`, `Failed` retry, or restart recovery):** preserve `Controls.Desired`, `SettingsRevision`, `UsedRevision`, `Queue`, `Hold`, and any frozen `Preparing` attempt. Clear `State.LaunchFailed = false` and live-only capability fields (`Effective: None`, `Commands: nil`, `Steer: false`, `SteerImages: false`, `Compact: false`, `Revision: 0`), setting `Provisional: true` and refreshing `Models`/`Images`/`ImageKnown` from matching `managed_orchestrator_state` (falling back to previously saved catalog fields if none).
- **Provisional image budget (reconciled with ISS.41 `FRQ.05` & `SCN.13`):**
  In `State.ImageBudget(steer bool)`: when `!steer && Status == Starting && Capabilities.Revision == 0`, resolve `choice := Controls.Desired.OrElse(ConfiguredSelection.OrEmpty())`. If `choice.Model != ""`: if `limits, ok := caps.Images[choice.Model]; ok` return `limits`; else if `caps.ImageKnown && caps.HasModel(choice.Model)` return unsupported `ImageLimits{}`. Otherwise (cold start without cache, unobserved model from `ImageKnown == false` probe, or native default with unknown model) keep ISS.41's unbounded provisional `ImageLimits{Supported: true}` and revalidate strictly on live discovery. Steering remains disabled until live confirmation.

#### Domain Permissions and `Starting`-State Editing
- **`State.UnavailableSelection() bool`:** when `Desired` is `Some(d)`: if `len(Capabilities.Models) > 0`, returns `!Capabilities.CanApplySaved(d)` (covering both live `Ready` and refreshed `Starting`/`Released` catalogs); else if `!Capabilities.Provisional && Capabilities.Revision > 0`, returns `!Capabilities.Confirms(d)`. Otherwise `false`.
- **`State.CanEditSettings() bool`:** `!Stopping && Active.IsNone() && Compaction.IsNone() && (Status == Starting || Status == Ready || Status == Working || (!Blocked && Status == Released))`. Used identically in `State.Select` (alongside epoch, capability-revision, `Capabilities.Supports`, and `SettingsRevision` guards) and UI projection so operators can edit settings during `Starting` and always repair an unavailable selection.
- **`State.CanSend() bool`:** preserves ISS.51's existing `Starting` first-send eligibility and adds `!UnavailableSelection()`.
- **`State.CanQueue() bool`:** preserves existing `!Stopping && (InFlight() || pendingStart() || Compaction.IsSome())`.
- **`State.CanSelectWorkflow() bool`:** preserves existing `releasableIdle()`.
- **`State.CanResume() bool`:** preserves ISS.51's exact-prefix check (`!Blocked && releasableIdle() && Controls.Paused && len(prefix()) > 0 && Overflow() == ""`) and adds `!UnavailableSelection()`.
- **`State.Claim(false)`:** checks both `UnavailableSelection()` and `Overflow()`, pausing the queue (`Controls.Paused = true`) if either blocks automatic dispatch. `Claim(true)` clears `Controls.Hold` upon claiming.

#### Direct Launch with Graceful Stale-Override Fallback in Drivers
Fresh opens (`backendID == ""`) receive `LaunchOverride` via `ManagedOpen` (saved resumes never replay a creation override). Drivers apply valid overrides natively (`FRQ.01`), while treating an unsupported cached `LaunchOverride` as a non-fatal mismatch so the healthy session opens and hands reconciliation to execution (`SCN.05`):
- **ACP (`applyManagedSession`):** attempts the effective target after `session/new` (keeping Antigravity's empty-catalog retry/bridge rotation). When `LaunchOverride` is present and its model or dependent thinking tier is missing from `ConfigOptions`, keeps the healthy session on its actual options, runs `refreshModelThinking` + `publishCapabilities` (emitting live `CapabilitiesChanged`), emits `BackendSessionBound`, and returns `nil`.
- **Codex (`Acquire` / `qualify`):** passes the launch target to `thread/start`. When `LaunchOverride` is present and `thread/start` returns a model/reasoning RPC refusal, retries once without `model`/`config.model_reasoning_effort`; relaxes only the selector equality check in `qualify` for a launch override, updates `submission.State.Plan` to the actual confirmed `(model, effort)` (so `turn/start` never replays the stale override), runs `discover`, and emits live `CapabilitiesChanged`. Aligns `Transport.Select` readback with `Confirms` when `want.Thinking == ""`.
- **Pi (`StartManaged` / `Qualify`):** fixes inline `--api-key` detection to recognize both `--api-key <val>` and `--api-key=<val>` (normalizing attached `--api-key=<val>` to native separate tokens on launch/probe argv). When `LaunchOverride` is present and no inline `--api-key` is configured, passes `--model` and optional `--thinking` on argv, retries once without the override argv flags if Pi exits pre-readiness on a confirmed model/provider resolution error, and relaxes only the selector equality check during `Qualify` to emit live `CapabilitiesChanged`. When inline `--api-key` is configured, keeps argv model pinning intact for startup credential binding and applies a supported `LaunchOverride` via `SelectSettings` after qualification (leaving unsupported overrides for safe hold). In `Transport.discover`, tolerate a missing current model in `get_available_models` so operators can repair away from a removed model (`SelectSettings` validates only the target choice).

#### Unified Pre-Write Hold (`holdUnsentAttempt`) and Launch-Failure Phase
Building directly on ISS.51's `ordinary_posted` + `ordinaryTerminal` safe-return pipeline (NO duplicate `pending_input` field):
1. **Typed pre-write errors:**
   - `chat.ImageLimitError` (`domain/chat/images.go`): returned by `ImageLimits.Check`, reused by driver pre-write image checks, while preserving `execution.OverflowError` for encoded frame overflow. `inputBarrier` returns `chat.ImageLimitError` directly instead of wrapping it in `errSelectionChanged`, and `chatActor.apply` excludes it from `storageFault`.
   - `execution.SelectionMismatchError` (`usecase/execution/driver_errors.go`): returned when a pre-write selection/dependent-tier rejection occurs after emitting updated live `CapabilitiesChanged` (covering `chatActor.submit` unsupported choice / missing `ManagedSelector`, driver `SelectSettings` mismatch, and Pi preflight selection drift).
   - Single classifier maps `ImageLimitError`/`OverflowError` -> `HoldImageLimit` (recording `RecordOverflow` for `OverflowError`) and `SelectionMismatchError`/`errSelectionChanged` -> `HoldSelection`. Transport loss, auth/permission errors, `chat.ErrStalePrompt`, and post-barrier (`Delivery != Preparing`) errors stay on ordinary failure/refusal paths.
2. **Non-failure returned attempt marker:** close returned-unsent attempts with internal DB sentinel `delivery = 'returned', outcome = 'returned'` and `c.Event = ""` (satisfying `one_active_managed_input` and `managed_operations` FK without writing a failed transcript row). Normalize on read (`repository/execution/chat.go`, `repository/inspection/tasks.go`, `repository/execution/viewrow/receipt.go`) so `outcome='returned'` maps to `None` and `delivery='returned'` maps to `""`.
3. **`holdUnsentAttempt` transition:** runs in `readyChat` (when live capabilities reject `r.Selection.Choice` or `r.Messages` images on a `Preparing` startup attempt) and in `job.failedSubmission` (when `Delivery == Preparing` and error classifies as `HoldSelection` or `HoldImageLimit`), provided `len(Queue) == 0 || r.Messages[len-1].ID < Queue[0].ID`:
   - Sets `Status = chat.Ready`, closes Attempt as `returned/returned`, sets `ClosedToCorrections = true`, `FinishInput = chat.Done` (preserving `FinishOpen = chat.Done` in `readyChat`), restores `r.Messages` to the paused queue (`Controls.Paused = true`), and sets `Controls.Hold = Some(HoldNotice{Kind, Reason, Selection, ItemID: r.Messages[0].ID})`.
   - Existing `ordinaryTerminal` (`len(c.Restored) > 0`) automatically suppresses the attempt's `ordinary_posted` rows (`visibility = Internal`) and emits `OutgoingChange{Returned: true, QueueRevision}`, moving the prompt cleanly from the stream into the paused Queue with its original `operation_id` and `accepted_at` intact!
   - Preserves any newer valid `Controls.Desired` without silently rerouting the held prompt until explicit **Resume** (`SCN.05`).
   - Clearing rules: withdrawing `Hold.ItemID` clears `Controls.Hold`; a valid `Settings` change clears `HoldSelection` (and clears `HoldImageLimit` if `Overflow() == ""`) without auto-unpausing; an edit saving `Hold.ItemID` that resolves `Overflow() == ""` clears `HoldImageLimit` without auto-unpausing; explicit `Resume` atomically clears `Controls.Hold` upon claiming.
   - For the rare direct `Send` sent past an older paused queue (`!r.Queued && len(Queue) > 0 && r.Messages[len-1].ID > Queue[0].ID`), keep the older paused queue and its hold untouched and fall back to existing `retainHandle` refused-direct recovery.
4. **Idle settings application (`chatActor`):** seed `a.appliedSettings` from the pre-open `SettingsRevision` when starting an actor so cold reopens preserve ISS.18 without auto-applying prior-epoch overrides, while edits made during `Starting` advance `SettingsRevision` past `a.appliedSettings`; on `Starting -> Ready` (`checkReady`), advance `a.appliedSettings = controls.SettingsRevision` when `Desired` is None or already confirmed by `Effective`, and wake `dispatchIdleSettings` whenever `hasApplicableIdleSettings()` holds; in `finishJob`, mark `a.appliedSettings = job.settings` on completion to avoid retry loops.
5. **Launch-failure phase (`SCN.06`):** `failChat` sets `State.LaunchFailed = (r.State.Status == chat.Starting)` (persisted to `managed_conversations.launch_failed` in the same commit); `openChat`/`readyChat`/`releaseChat`/`stopChat` clear it to `false`. Exposed as optional `WebChat.launch_failed` so `TaskHeader` shows **`Retry launch`** whenever startup failed, even after an early prompt was admitted.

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
  - `CatalogProber`: resolves binary via `proc.LookPath` + `compat.ProbeExecutable`, launches probe-neutral `codex app-server --stdio` (no `mcp_servers.subfleet`, no bridge proof, nil Subfleet env, validated `extra_args`, `cwd = ""`), runs `initialize` + `initialized` (stopping before `config/read`, `PrepareEffect`, and `thread/start`), pages `model/list` (with repeated-cursor guard and strict error propagation), and cleans up its process group within `15s` (`ImageKnown: true`).
  - `ManagedRefresher` (on live `*handle`): runs serialized `model/list` on the idle command loop preserving `thread`, retained `provider`, and `Effective`, bumping `caps.Revision` on change, returning cleanly when unchanged, and leaving prior controls intact on error.
- **Pi (`infra/driver/pi`):**
  - `CatalogProber`: validates `extra_args` with a probe-safe operand-aware check (rejecting `--mode`, `--session`, `--session-id`, `--resume`, `--continue`, `--fork`, `--extension`/`-e`, `--no-mcp`, `--no-approve`, `--`), resolves executable via `proc.LookPath` + `compat.ProbeExecutable`, spawns bare `pi --mode rpc --no-session --no-extensions` with nil Subfleet env and no temp extension dir, runs `get_available_models` with direct EOF/stderr exit handling, maps via existing `nativeModel` helpers (`ImageKnown: true`, preserving optional published `MaxPerMessage`/`MaxPerRequest`), and exits within `15s`.
  - `ManagedRefresher` (on live `*managedHandle`): runs serialized strict `idle` + `get_available_models` + `get_available_thinking_levels` + `get_commands` (propagating RPC failures, tolerating a removed current model in `discover`, preserving `wakeVerified` integrity on error, and succeeding cleanly when unchanged).
- **ACP (`infra/driver/acp`) + Antigravity profile (`infra/driver/acp/antigravity`):**
  - `acp.Service` delegates `CatalogProber` to the profile's optional `CatalogProbeProfile` interface.
  - `antigravity` profile runs standard `agy models` via `proc.RunWithStdout` with nil Subfleet env, `AGY_CLI_DISABLE_AUTO_UPDATE=true` + backend env, `cwd = ""`, and `10s` timeout (never accessing auth token files separately). Shares one TSV parser stripping canonical thinking suffixes (`none`, `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`) while keeping bare IDs (`ModelOnly: true`), returning explicit errors on failure or empty output (`ImageKnown: false`).
  - On successful `ProbeModelCatalog`, clears `acp/thinking_cache.go` `observed` and `probed` entries for that backend (matching both configured and resolved executable key) so subsequent opens pick up refreshed thinking tiers.
  - `acp.handle` does not implement `ManagedRefresher` (Antigravity shows **Refresh** in **New chat**, `Starting`, and `Released`, omitting it on live `Ready`/`Working`).
  - `generic` ACP implements neither interface (`can_refresh_models: false` everywhere; passive discovery from live sessions only — `SCN.09`).
- **Proof-free credential redaction (`NRQ.02`, `SCN.12`):** guard `if plan.Proof != ""` in Codex `modelDiagnostic`, and sanitize configured secret env values, both inline Pi `--api-key` forms, native RPC error payloads, and stderr across both `ProbeModelCatalog` and `RefreshCapabilities`.

### 5. Refresh Orchestration and Shutdown Lifecycle

Inside `internal/usecase/execution/orchestrator_catalog.go`:

- **Freshness TTL:** `const catalogFreshnessTTL = 12 * time.Hour`.
- **Single-flight deduplication:** `inFlight map[probeKey]*probeCall` keyed by `(configuration, publication_revision)` so concurrent callers share one probe while pre- and post-reload probes never coalesce. Probes run under a context canceled on `s.shutdown` (bounded by `15s`) and tracked by the existing admission gate / `s.actors` WaitGroup so `Serve` shutdown drains probes via `daemon.Service.Close()` -> `execution.Service.Close()` before SQLite closes. HTTP cancel unblocks the caller immediately and cancels the probe only when no waiters remain.
- **Separate workflow-options vs launch-options reads:**
  - `GET /api/v1/web/workflow-options` (used by `WorkflowPicker.tsx`) reads only `Catalog` publication (`revision` + `workflow_options`) with **zero** directory queries or CLI probes.
  - `GET /api/v1/web/launch-options` (used by `LaunchDialog.tsx`) returns one immutable `Catalog` publication + persisted `managed_orchestrator_state` immediately, scheduling deduplicated background probes (concurrency cap `2`) for stale/missing refreshable orchestrators that write only to SQLite (without changing `revision` or mutating open dialogs).
- **Manual New chat refresh (`RefreshOrchestrator(ctx, configuration, revision)`):** validates `revision` against active `Catalog` (`409` if stale), verifies `SupportsCatalogProbe`, runs/joins single-flight probe, commits via guarded `UPDATE` if publication still matches, and returns the updated `workbench.LaunchOrchestrator`.
- **Manual chat refresh (`RefreshChatModels(ctx, taskID)`):** governed by one `CanRefreshModels(state, settings)` rule (also exposed to `webmonitor` for `GetTask`):
  - **`Status == Ready` (`ManagedRefresher`):** releases `managed.mu`, dispatches a bounded `refreshRequest` on `chatActor.refresh` (requiring `ReadyIdle() && !busy && handle != nil`, `409` otherwise), keeps the pump responsive for `CapabilitiesChanged`, handles errors non-fatally, updates `managed_orchestrator_state` on success (`len(models) > 0`), and unblocks waiters cleanly on Stop/TTL/shutdown.
  - **`Status == Starting` or `Status == Released` (`CatalogProber`):** runs/joins stateless probe outside locks, updates `managed_orchestrator_state`, and applies via `ChangeChat` only after re-verifying `epoch`, `status`, and `!archived` (discarding if live `Ready` won first; clearing stale live-only `Commands`/`Steer`/`Compact` on `Released` with `Provisional: true`); emits `ExecutionCommitted` and returns updated `chat.State`.
  - **`Status == Working`:** returns `409 Conflict` (UI disables **Refresh** while `Working` when live refresh is supported, omitting it otherwise).

### 6. Strictly Additive Operator API Contract (`api/operator/main.tsp`)

All changes to `api/operator/main.tsp` are **strictly additive** (preserving every existing operation signature and existing field name/type so parallel branches merge cleanly) and regenerate Go (`api/operator/webapi`) and TypeScript (`web/src/api/schema.gen.ts`) via `task generate`:

- **New models:**
  - `WebWorkflowOption`: `{ id: string; description: string; }`
  - `WebWorkflowOptions`: `{ revision: string; workflows: WebWorkflowOption[]; }`
  - `WebLaunchOrchestrator`: `{ name: string; models: WebModelChoice[]; default_selection?: WebSelection; configured_selection?: WebSelection; can_refresh_models: boolean; catalog_updated_at?: utcDateTime; }`
  - `WebRefreshOrchestratorRequest`: `{ revision: string; }`
  - `WebHoldNotice`: `{ kind: "selection" | "image_limit"; reason: string; selection?: WebSelection; item_id: int64; }`
- **Additive optional fields on existing models:**
  - `WebModelChoice`: `model_only?: boolean;`
  - `WebLaunchOptions`: keep `configurations: string[]`, `revision: string`, `directories: string[]`, `workflows: string[]`; add `orchestrators?: WebLaunchOrchestrator[];` and `workflow_options?: WebWorkflowOption[];`
  - `WebResolution`: keep `workflows: string[]`; add `workflow_options?: WebWorkflowOption[];`
  - `WebCreateTask`: add `` `model`?: string; `` and `thinking?: string;` (reject whitespace-only values or `thinking` without `model` with `400`; hash into `workbench.intent` when present).
  - `WebControls`: add `can_refresh_models?: boolean;`, `can_edit_settings?: boolean;`, `provisional?: boolean;`, `configured_selection?: WebSelection;`, `hold?: WebHoldNotice;`
  - `WebChat`: add `launch_failed?: boolean;`
- **New additive endpoints:**
  - `GET /api/v1/web/workflow-options` -> `200 WebWorkflowOptions` | `500 WebCommandError`
  - `POST /api/v1/web/orchestrators/{configuration}/models/refresh` (body `WebRefreshOrchestratorRequest`) -> `200 WebLaunchOrchestrator` | `400/404/409/502/500 WebCommandError`
  - `POST /api/v1/web/tasks/{id}/models/refresh` -> `200 WebChat` | `400/404/409/502/500 WebCommandError`

### 7. Web Workbench UI and Startup Bundle Isolation (`web/src/`)

Adapt the UI to current project/checkout-first `LaunchDialog`, ISS.51 `PendingGroup`/`OutgoingException`, and `web/build/startupPolicy.ts` (`<= 140 KiB` entry, `<= 600 KiB` total Brotli; zero edits to `FileViewer`, `DiffView`, or `ChangesPanel`):

- **Lazy-loaded components and local stylesheets (zero startup bundle cost):**
  - `web/src/components/ui/WorkflowOptionRow.tsx` + `workflow-option-row.css` (imported only by lazy `LaunchDialog.tsx` and lazy `WorkflowPicker.tsx`): monospace `id` left (`flex: 0 1 auto; min-width: 0`) and muted truncated `description` right (`flex: 1 1 0; min-width: 0; max-width: max-content; margin-left: auto`) with full `title` tooltip.
  - `web/src/components/chats/LaunchDialog.tsx` + local `launch-controls.css` (already in `startupPolicy.ts` `deferredModules`; add `.sf-launch-model-bar` to `deferredCssSelectors`):
    - Captures the first completed `['launch-options', openSeq]` response as a frozen per-open snapshot (explicit **Refresh choices** replaces snapshot while preserving workspace).
    - Initializes per-orchestrator picks from `default_selection ?? configured_selection`; sends explicit `model`/`thinking` only when chosen from a loaded catalog.
    - Fixed-height `28px` settings bar directly beneath **Orchestrator**: searchable `Model`, non-searchable `Thinking` (hidden when `thinking.length === 0`; switching models matches a valid tier or prompts `"Choose thinking"` per `FRQ.01`), and `26×26px` ghost `IconButton` (`ReloadOutlined`) with `useDelayedValue` anti-flicker spinner when `can_refresh_models` is true.
    - Cold start (`models.length === 0`): fixed-height `.sf-settings-static` (`default_selection ?? configured_selection` or `Default model`) plus ghost `Refresh` when `can_refresh_models` is true; omitted cleanly when neither exists.
    - Cancellable `25s` manual **Refresh** bound to `(openSeq, configuration, revision)` updating only that orchestrator in place, flagging removed selections cleanly (`SCN.12`), and showing errors inline without clearing workspace selection or disabling **Start chat**.
    - Footer **Workflow** picker uses `SearchSelect` (`allowClear`, `popupMatchSelectWidth={false}`, capped to `min(520px, 90vw)`) with `WorkflowOptionRow` and `searchText` matching both ID and description.
  - `web/src/components/task/WorkflowPicker.tsx` + local `workflow-picker.css` (already lazy-loaded in `TaskHeader.tsx`; add to `startupPolicy.ts` `deferredModules` and `.sf-workflow-picker` to `deferredCssSelectors`):
    - Fetches `GET /api/v1/web/workflow-options` (`['workflow-options']`), renders vertical `WorkflowOptionRow` list with active workflow disabled and marked `Active`, and uses `[←] Replace workflow [×]` header + plain copy + single footer (`Cancel`, primary `Replace workflow`) on confirmation (`SCN.10`), preserving staleness/revision guards.
- **Minimal eager changes (protecting startup headroom):**
  - `web/src/components/ui/SearchSelect.tsx`: add optional `searchText?: string` on `SearchSelectOption`.
  - `web/src/components/composer/Composer.tsx` & `Settings.tsx`: gate settings editability on `controls.can_edit_settings`, revalidate `choosing` on catalog updates, support static indicator + `Default model` during `Starting`, add `26×26px` ghost `Refresh` button (`useDelayedValue`, disabled while `working` or refreshing, running outside `workbenchJournal` command locks and refetching task detail), and render inline alerts for refresh failure, unavailable `desired`, removed `effective`, and `controls.hold` (wrapping cleanly on `390px` viewports).
  - `web/src/components/task/TaskHeader.tsx`: use `chat.launch_failed` to choose **`Retry launch`** vs `Resume chat` (`SCN.06`).
  - `web/src/state/outgoingProjection.ts`: guard provisional `Send` projection against items already returned to `controls.queue`.

## Performance and Resource Considerations

- **No idle background overhead:** zero periodic polling timers or CLI spawns when idle.
- **Bounded probing:** `GET /api/v1/web/workflow-options` triggers zero directory scans or probes; `GET /api/v1/web/launch-options` background refreshes are single-flight deduplicated per `(configuration, publication_revision)`, concurrency-capped at `2`, and bounded by `10-15s` timeouts with process-group cleanup.
- **Bounded startup bundle:** all new launch/workflow picker UI and styles remain lazy-loaded under `web/build/startupPolicy.ts`.

## Rollout and Data Migration

- Additive goose migration `039_managed_orchestrator_state.sql` runs automatically on daemon startup, preserving all existing chats, sessions, messages, and controls without data loss.
- Existing `managed_chats.controls` JSON rows without `provisional`, `image_known`, or `hold` decode cleanly with Go zero values.
- `api/operator/main.tsp` changes regenerate Go and TypeScript bindings via `task generate` and rebuild embedded SPA via `task build-web`.
- Update existing tests encoding migration count (`038` -> `039`) or old cleared-`Starting` assumptions alongside new unit, integration, `itestkit` E2E, and Vitest tests covering `SCN.01`-`SCN.13`.

## Security Considerations

- **Antigravity authentication:** `antigravity` catalog probing runs only standard `agy models` (`AGY_CLI_DISABLE_AUTO_UPDATE=true`), never reading, copying, mounting, or passing auth token files separately.
- **Credential redaction:** `CatalogProber` and `ManagedRefresher` error paths sanitize configured secret env values, both inline Pi `--api-key` forms, native RPC error payloads, and stderr (including empty-`plan.Proof` guard in Codex `modelDiagnostic`).
- **Side-effect isolation:** probes omit bridge config/proofs and never create persistent sessions or rollouts.
- **Access control:** new endpoints sit under `/api/v1/web/` behind `ProtectWebHandler`.

## References

- [Problem Statement](problem.md)
- [Glossary](terms.md)
- [Requirements & Critical Scenarios](prd.md)
- [Conceptual UI Mockup](mockup.html)
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [UI Time and Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md)
- [ISS.41 Solution](../../issues/web-image-limits-and-attachment-ux/solution.md)
- [ISS.51 Solution](../../issues/web-outgoing-messages/solution.md)
