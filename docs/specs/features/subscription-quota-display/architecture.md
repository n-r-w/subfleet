# Architecture: RM34 Subscription Quota Display

## Architectural Goals and Constraints

- Close `PRM.01` ([problem.md](problem.md)) and satisfy all approved requirements `FRQ.01`–`FRQ.12` and `NRQ.01`–`NRQ.04` ([prd.md](prd.md)), critical scenarios `SCN.01`–`SCN.06` ([scenarios.md](scenarios.md)), and visual interactions ([mockup.html](mockup.html)).
- Enforce strict Clean Architecture and dependency direction (`internal/domain` -> `internal/usecase` -> outer `controller`/`repository`/`infra`, with consumer-owned interfaces, strict compile-time implementation assertions, acyclic construction order, and `internal/app` composition only).
- Keep all provider-specific CLI invocations, protocol schemas, version routing, auth-mode classification, and effective CLI-state identity derivation inside driver and profile packages (`internal/infra/antigravity/quota/`, `internal/infra/driver/acp/antigravity/`, `internal/infra/driver/tmux/antigravity/`, `internal/infra/driver/codex/quota/`); upper layers (`domain/quota`, `usecase/quota`, `controller/web`, `web/`) remain strictly provider-agnostic.
- Never access, read, copy, mount, or pass Antigravity authentication tokens or token files outside standard `agy` invocations (`NRQ.01`).
- Keep long-running provider probes asynchronous (`202 Accepted` manual refresh, non-blocking startup/reload) and strictly isolated from chat execution and live streams (`NRQ.04`).
- Keep initial startup and background API payloads strictly bounded while preserving complete untruncated diagnostics in on-demand detail responses (`NRQ.03`).
- Decouple operator quota preferences (`display_mode`, `disabled_subscriptions`) from `config.yaml` by extending the existing SQLite shared settings store (`RM50`), keeping backend discovery decoupled from YAML file layout for planned DB-backed configuration (`RM33`).
- Define all Operator HTTP and SSE contract additions in TypeSpec (`api/operator/main.tsp`) with `oapi-codegen` generation and zero new third-party runtime dependencies.

## Key definitions and abbreviations

- For project-wide terms (`subfleet`, `daemon`, `operator`, `backend`, `driver`, `profile`, `session`, `turn`), see [docs/terms.md](../../../terms.md).
- For subscription quota terms (`subscription`, `quota-capable backend`, `quota group`, `quota window`, `reset time`, `pace`, `quota snapshot`, `stale quota snapshot`, `display mode`), see [terms.md](terms.md).
- For shared preference terms (`global setting`, `namespace`, `sparse override storage`), see [shared-settings/terms.md](../shared-settings/terms.md).

## System Context

Subfleet runs as a local single-operator daemon serving Web Workbench over loopback or trusted remote HTTP/SSE while launching local CLI coding backends (`agy`, `codex`, `pi`, generic ACP).

- **Web Workbench (browser client):** Displays compact quota telemetry in `TopBar`, full breakdown in a unified popover, and per-subscription switches in `Settings > General`; reads bounded summaries via `GET /api/v1/web/quota`, fetches full breakdowns and complete error diagnostics on demand via `GET /api/v1/web/quota?detail=1`, triggers async refreshes via `POST /api/v1/web/quota/refresh`, updates preferences via `RM50` `PATCH /api/v1/web/settings/quota`, and receives live invalidations via `GET /api/v1/web/stream`.
- **Antigravity CLI (`agy`):** External local CLI queried exclusively via bounded one-shot `agy usage --json` subprocesses through Antigravity profile/infra adapters.
- **Codex CLI (`codex`):** External local CLI queried via bounded one-shot `codex app-server --stdio` JSON-RPC probes (`initialize`, `initialized`, `account/read`, `account/rateLimits/read` without starting any thread) and passively observed via `account/rateLimits/updated` notifications on already-running managed and delegated Codex session handles.
- **SQLite (`subfleet.db`):** Existing durable store backing `RM50` `shared_settings`; stores global `quota` namespace preferences without new tables or migrations.

## Solution Overview

A new daemon use case (`internal/usecase/quota`) owns the in-memory subscription candidate registry, classification and snapshot/error cache, preference watcher, refresh coordinator (single per-subscription in-flight probe with retirement/cancellation, post-turn debounce, client-gated periodic polling, serialized passive push merging), and summary/detail projections.

- **What stays unchanged:** Existing backend configuration loading (`internal/config`, `internal/usecase/catalog`), chat/subagent execution state machines (`internal/usecase/execution`), `usecase/settings` mutation logic (reused without adding reciprocal callbacks), SQLite schema (`029_shared_settings.sql`), `internal/infra/antigravity/auth_paths.go` file-browsing denier policy, and TopBar `Connection` / `Global Activity` controls.
- **What is added:**
  - `internal/domain/quota`: pure provider-agnostic domain value objects (`Snapshot`, `Group`, `Window`, `Credits`, `DisplayMode`), universal window normalization and ordering (`NormalizeGroups`, `CompareWindows`, `CompareRemaining`), and the `quota` `RM50` `NamespaceSpec`.
  - `internal/usecase/quota`: candidate discovery, eligibility classification, snapshot/error caching, `RegistryState` preference observation, coalesced/retired probing, post-turn debounce, periodic polling, and summary/detail projection (including single-source TopBar 2-window bottleneck selection).
  - Optional driver/profile quota capabilities: shared `internal/infra/antigravity/quota/` collector + effective CLI-state identity helper (consumed by `acp/antigravity` and `tmux/antigravity` optional `QuotaProfile`), and `internal/infra/driver/codex/quota/` one-shot `app-server` probe + passive `account/rateLimits/updated` notification decoding wired into both managed and delegated Codex handles.
  - Operator API contract additions in `api/operator/main.tsp`: `GET /api/v1/web/quota` (with optional `detail=1`), `POST /api/v1/web/quota/refresh` (empty `202 Accepted`), `quota_changed` SSE event on `GET /api/v1/web/stream`, and additive `string_list` value kind on `RM50` `WebSettingValue`.
  - Web Workbench quota module: `useQuota`, `quota` family in `fleetRefresh.ts`, `TopBarQuota`, `QuotaSettingsSection`, and shared countdown/pace helpers in `web/src/utils/time.ts`.
- **What changes minimally in existing components:**
  - `RM50` (`domain/settings`, `repository/settings`, `controller/web/settings.go`, `api/operator/main.tsp`): add `KindStringList` (`[]string`) value kind; no changes to `usecase/settings` constructor or mutation callbacks.
  - `live.Service` and `webmonitor.Service`: add dedicated `quota_changed` wake/SSE invalidation channel (`QuotaState` / `NotifyQuotaChanged`, checked in both idle and busy stream loops) and attach/detach client presence tracking on non-monitor-only Workbench streams.
  - `execution.Service` and `daemon.Service`: emit optional post-commit `NotifyTurnSettled(TurnQuotaSource)` carrying frozen launch identity for settled managed and delegated turns, and `ApplyConfig(cfg)` on live config reload.
  - `codex` session handles (`internal/infra/driver/codex`): wire non-fatal `account/rateLimits/updated` notification observation on both managed and delegated handles (outside the managed-only token usage branch).
  - `TopBar` CSS (`web/src/styles.css`): reserve right-side action button width and compact secondary chrome (brand text and outer gaps) below `600px` so the narrow exhausted countdown pill (`481–919px`) and `26x26px` phone ring (`<= 480px`) never overlap adjacent controls.

## Components

- **`internal/domain/quota` (Core Domain Model):**
  - Purpose: Owns core quota facts (`Snapshot`, `Group`, `Window`, `Credits`, `DisplayMode`), universal window ordering and comparison (`NormalizeGroups`, `CompareWindows`, `CompareRemaining`), and `quota` `RM50` `NamespaceSpec`.
  - Dependencies: Standard library, `mo.Option`, `internal/domain/settings`. Zero I/O, zero serialization tags, zero view models, zero UI layout rules, zero worker state, zero provider constants.
- **`internal/usecase/quota` (Quota Coordinator & Cache):**
  - Purpose: Reconciles configured candidates from `config.Config`, synchronizes global `quota` preferences from `RM50` via `live.RegistryState()` (linear construction, no cycle), tracks per-candidate classification (`Unclassified`, `Eligible`, `Unavailable`), caches snapshots/errors, serializes push vs pull updates, retires in-flight probes on disable/removal/replacement, coordinates debounced/periodic/manual refreshes, and serves bounded summary (including TopBar 2-window bottleneck selection) vs full detail projections.
  - Interfaces consumed: `Collector` (per `driver.Kind`), optional `PushCollector`, `SettingsReader` (implemented by `usecase/settings`), `PreferenceWakeSource` (implemented by `usecase/live`), `ChangeNotifier` (implemented by `usecase/live`).
  - Interfaces provided: `webcontroller.QuotaUsecase`, `execution.QuotaTurnNotifier`, `daemon.QuotaConfigSync`, `webmonitor.QuotaClientTracker`.
- **Provider Quota Adapters (`internal/infra/antigravity/quota/`, `internal/infra/driver/acp/`, `internal/infra/driver/tmux/`, `internal/infra/driver/codex/`):**
  - Purpose: Derive deterministic `(provider, effective CLI state)` identity using the same effective executable/environment/flag resolver used for invocation (separate from `auth_paths.go`'s conservative file-browsing denier), extract frozen identity from opaque frozen launch snapshots (`execution.PreparedLaunch` bytes) for settled turns, execute bounded one-shot probes with explicit process-group teardown on cancellation, classify explicit non-subscription auth modes as `Unavailable`, and emit generic `quota.PushObservation` from active Codex handles without failing turns on decode errors.
  - Interfaces: `acp.QuotaProfile` and `tmux.QuotaProfile` (optional profile hooks consumed by `acp.Service` and `tmux.Service`); `acp.Service`, `tmux.Service`, and `codex.Service` implement `quota.Collector`, and `codex.Service` additionally implements `quota.PushCollector`.
- **Shared Settings Extension (`internal/domain/settings`, `internal/repository/settings`, `internal/controller/web`):**
  - Purpose: Add `KindStringList` (`[]string`) to `RM50` so `quota.display_mode` (`string`) and `quota.disabled_subscriptions` (`string_list`) persist as native JSON in existing `shared_settings` without new tables or migrations.
- **Live & Web Stream Integration (`internal/usecase/live`, `internal/usecase/webmonitor`, `internal/controller/web`):**
  - Purpose: Expose `GET /api/v1/web/quota` (`detail=0|1`) and `POST /api/v1/web/quota/refresh`, track active non-monitor-only Workbench stream connections, and deliver `quota_changed` SSE invalidations over `GET /api/v1/web/stream`.
- **Web Workbench Quota UI (`web/src/api/quota.ts`, `web/src/state/useQuota.ts`, `web/src/state/fleetRefresh.ts`, `web/src/utils/time.ts`, `web/src/components/shell/TopBarQuota.tsx`, `web/src/components/settings/QuotaSettingsSection.tsx`):**
  - Purpose: Fetch bounded quota summary while `live`, fetch `?detail=1` on demand while the quota popover is open, reconcile `quota` query family via `fleetRefresh.ts` across stream opens/replacements and in-flight invalidations, mutate preferences via `RM50` while preserving unrelated saved `disabled_subscriptions` IDs, render responsive TopBar (`>= 920px`, `481–919px`, `<= 480px`), unified popover, and `Settings > General` switches.

## Component diagram

### Control, Read, Preference Sync, and Live Update Flow

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    WebUI["`**Web Workbench**
    TopBarQuota, Popover,
    Settings > General`"]

    subgraph Daemon["Subfleet Daemon"]
        direction TB
        WebCtrl["`**controller/web**
        GET /api/v1/web/quota
        POST /api/v1/web/quota/refresh
        PATCH /api/v1/web/settings/quota
        GET /api/v1/web/stream`"]

        WebMon["`**usecase/webmonitor**
        SSE stream & client tracking`"]
        LiveBus["`**usecase/live**
        quota_rev & registry_rev`"]
        SettingsUC["`**usecase/settings**
        RM50 global quota namespace`"]
        QuotaUC["`**usecase/quota**
        Discovery, cache, debounce,
        5m polling, push merge`"]
        SettingsRepo["`**repository/settings**
        SQLite shared_settings`"]
    end

    WebUI -- "HTTP / SSE" --> WebCtrl
    WebCtrl -- "QuotaUsecase" --> QuotaUC
    WebCtrl -- "SettingsUsecase" --> SettingsUC
    WebCtrl -- "MonitorService" --> WebMon
    WebMon -- "QuotaClientTracker" --> QuotaUC
    WebMon -- "QuotaState wake" --> LiveBus
    SettingsUC -- "SettingsStore" --> SettingsRepo
    SettingsUC -- "NotifyWorkspaceChanged" --> LiveBus
    QuotaUC -- "PreferenceWakeSource" --> LiveBus
    QuotaUC -- "SettingsReader" --> SettingsUC
    QuotaUC -- "ChangeNotifier" --> LiveBus
```

### Provider Probing, Passive Push, and Lifecycle Triggers

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    DaemonReload["`**usecase/daemon**
    Live config reload`"]
    ExecUC["`**usecase/execution**
    Post-commit turn settlement
    with frozen launch`"]
    QuotaUC["`**usecase/quota**
    Coordinator & cache`"]

    subgraph Drivers["infra/driver & infra/antigravity"]
        direction TB
        ACP["`**acp.Service**
        via antigravity QuotaProfile`"]
        Tmux["`**tmux.Service**
        via antigravity QuotaProfile`"]
        Codex["`**codex.Service**
        One-shot probe +
        active session push`"]
    end

    AgyCLI["`**agy usage --json**
    Standard CLI`"]
    CodexCLI["`**codex app-server**
    account/read &
    account/rateLimits/*`"]

    DaemonReload -- "QuotaConfigSync" --> QuotaUC
    ExecUC -- "QuotaTurnNotifier" --> QuotaUC
    QuotaUC -- "Collector" --> ACP
    QuotaUC -- "Collector" --> Tmux
    QuotaUC -- "Collector & PushCollector" --> Codex
    ACP --> AgyCLI
    Tmux --> AgyCLI
    Codex --> CodexCLI
```

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *Summary vs on-demand `?detail=1` on `GET /api/v1/web/quota`:* Matches existing `/api/v1/web/memory/status?summary=1` with one optional boolean query parameter, guarantees strictly bounded initial/background payloads even when a provider emits a 64 KiB CLI diagnostic, preserves complete untruncated errors in popover detail reads (`AGENTS.md` Decision 7.2), and keeps single-source server ownership of TopBar 2-window summary selection in `usecase/quota`.
  - *Dedicated `quota_changed` SSE invalidation + `fleetRefresh.ts` family:* Avoids triggering full workspace refetches (projects, checkouts, settings, memory status) on every 5-minute poll or Codex push while reusing `fleetRefresh.ts`'s existing trailing-refetch and stream-replacement reconciliation without adding a custom replay cursor.
  - *Preference sync via existing `live.RegistryState()` instead of reciprocal `OnChanged` callbacks:* Eliminates constructor coupling between `usecase/settings` and `usecase/quota`, leaves `usecase/settings` untouched, and guarantees linear initialization order (`drivers/live -> settings -> quota -> execution -> daemon/webmonitor -> webCtrl`).
  - *`KindStringList` on `RM50` vs JSON-encoded `KindString`:* Small additive extension (~40 lines across `settings` layers) that stores native JSON arrays in `shared_settings.payload_json` without fragile double-encoding.
  - *Isolated short-lived Codex probes paired with passive session push:* Avoids multiplexing pull RPCs onto active session handles (`NRQ.04`) and avoids keeping an idle daemon-wide Codex process alive when Workbench is closed.
- **Overall assessment:** Combined complexity is proportional to a single-owner local daemon: no new SQLite tables or migrations, no persistent background provider daemons, no custom cross-tab transaction protocol, and zero provider leakage above driver/profile adapters.
- **Specification boundary:**
  - *Deferred to technical solution (`solution.md`):* Exact Go struct definitions, TypeSpec schemas, timeout/debounce/freshness/retry constants, fraction-to-percent rounding rules, Codex credit formatting rules, `web/src/utils/time.ts` countdown helpers, `codex` initialize-only handshake refactor, and test plan.
  - *Left to implementer:* Internal goroutine/lock mechanics within `usecase/quota`, CSS class naming, and unit test helper layout within repository rules.

## Folder structure

- `api/operator/main.tsp` (existing) — Add `WebQuota*` models, `GET /api/v1/web/quota` (optional `detail`), `POST /api/v1/web/quota/refresh`, `quota_changed` SSE event, and `string_list` arm on `WebSettingValue`.
- `internal/domain/quota/` (new) — Pure provider-agnostic quota models, `NormalizeGroups`, `CompareWindows`, `CompareRemaining`, and `quota` `RM50` `NamespaceSpec`.
- `internal/domain/settings/` (existing) — Add `KindStringList` value kind and validation.
- `internal/repository/settings/` (existing) — Encode/decode `KindStringList` JSON arrays in `shared_settings`.
- `internal/usecase/quota/` (new) — Candidate discovery, classification, cache, preference watcher, probe lifecycle/retirement, debounce, periodic polling, push merge, and summary/detail projections.
- `internal/usecase/live/` (existing) — Add `QuotaState()` / `NotifyQuotaChanged()` wake channel; reuse existing `RegistryState()` for `RM50` preference sync.
- `internal/usecase/webmonitor/` (existing) — Forward `quota_changed` SSE frames (in both idle and busy loops) and notify `QuotaClientTracker` on non-monitor-only stream open/close.
- `internal/usecase/execution/` (existing) — Emit optional post-commit `QuotaTurnNotifier.NotifyTurnSettled(TurnQuotaSource)` carrying frozen launch identity for settled managed and delegated turns.
- `internal/usecase/daemon/` (existing) — Add optional `QuotaConfigSync` invoked during live config reload.
- `internal/infra/antigravity/quota/` (new) — Shared Antigravity `agy usage --json` probe, JSON parser, and effective lexical CLI-state identity helper (separate from `auth_paths.go`; zero token file access).
- `internal/infra/driver/acp/` & `internal/infra/driver/acp/antigravity/` (existing) — Add optional `QuotaProfile` hook and `quota.Collector` delegation.
- `internal/infra/driver/tmux/` & `internal/infra/driver/tmux/antigravity/` (existing) — Add optional `QuotaProfile` hook and `quota.Collector` delegation.
- `internal/infra/driver/codex/` & `internal/infra/driver/codex/quota/` (existing/new) — Keep version routing/registration in driver root; place one-shot `account/read` + `account/rateLimits/read` probe and `account/rateLimits/updated` parsing in `codex/quota/` (reusing `framing` and initialize-only session handshake without `thread/start`); wire non-fatal push observation into both managed and delegated handles.
- `internal/controller/web/` (existing) — Consumer `QuotaUsecase` contract types, HTTP handlers for `GetWebQuota`/`RefreshWebQuota`, `quota_changed` SSE serialization, and `string_list` settings mapping.
- `internal/app/` (existing) — Linear assembly (`drivers/live -> settings -> quota -> execution -> daemon/webmonitor -> webCtrl`), lifecycle start/unwind, and `Serve` shutdown sequence (`BeginShutdown` + `Close` before `db.Close`).
- `web/src/` (existing) — Add `api/quota.ts`, `state/useQuota.ts`, `components/shell/TopBarQuota.tsx`, `components/settings/QuotaSettingsSection.tsx`; extend `utils/time.ts`, `api/settings.ts`, `state/fleetRefresh.ts`, `state/useWebStream.ts`, `components/shell/TopBar.tsx`, `components/shell/MonitorShell.tsx`, `components/settings/SettingsModal.tsx`, and `styles.css` header width budgeting.

## Data Models

- **Core Domain Models (`internal/domain/quota`):**
  - `Snapshot`: `UpdatedAt`, optional `Plan`, optional `Credits`, and normalized `Groups` (each with `ID`, `Name`, optional `Description`, and duration-sorted `Windows` carrying `Key`, `Label`, `Duration`, `RemainingPercent`, and optional `ResetAt`).
  - `DisplayMode`: `"remaining"` | `"used"`.
  - Pure operations: `NormalizeGroups` (sorts windows shortest-to-longest, unknown duration last), `CompareWindows`, and `CompareRemaining` (ranks lowest `RemainingPercent` with earliest `ResetAt` tie-break). TopBar 2-window summary selection (`summarizeTopBar`) lives privately in `internal/usecase/quota` alongside its summary projection caller.
- **Private Coordinator State (`internal/usecase/quota`, ephemeral in daemon memory):**
  - Candidate records keyed by deterministic `SubscriptionID`, holding: sorted configured backend names, selected probe backend, classification (`Unclassified`, `Eligible`, `Unavailable`), active in-flight probe slot (`cancel`, `generation`, `startedAt`), optional cached `Snapshot` (`LastCompleteAt` tracked separately from `LastAttemptAt`), optional `LastError`, and pending debounce timer.
  - Display names, short names, `Enabled` flag, and `Refreshing` flag are derived dynamically from current eligible candidates and cached `RM50` preferences during projection rather than stored as duplicated mutable copies.
- **Consumer Read Contracts (`internal/controller/web/interfaces.go`):**
  - `QuotaSummary` / `QuotaDetail` projection structs owned by `controller/web` (keeping view models and wire DTO concerns outside `internal/domain/quota`).
- **Shared Settings `quota` Namespace (`shared_settings` SQLite table, owned by `RM50`):**
  - `scope = "global"`, `project_key = ""`, `namespace = "quota"`, both fields `AllowProjectOverride: false`:
    - `display_mode`: `KindString`, default `"remaining"`, valid values `"remaining"` | `"used"`.
    - `disabled_subscriptions`: `KindStringList`, default `[]`, list of disabled `SubscriptionID` strings.

## Programming Interfaces

- `quota.Collector` (`internal/usecase/quota/interfaces.go`): Consumer `usecase/quota`; providers `acp.Service`, `tmux.Service`, `codex.Service`. Methods: `ResolveSubscription(config.Backend) (SubscriptionDescriptor, bool)`, `ResolvePreparedSubscription(launchSnapshot []byte) (SubscriptionDescriptor, bool)`, `ProbeQuota(context.Context, config.Backend) (ProbeResult, error)`.
- `quota.PushCollector` (`internal/usecase/quota/interfaces.go`): Consumer `usecase/quota`; provider `codex.Service` (optional). Method: `SubscribeQuotaPush(func(PushObservation))` (wired before handles start).
- `acp.QuotaProfile` & `tmux.QuotaProfile` (`internal/infra/driver/{acp,tmux}/interfaces.go`): Consumer driver root service; providers `acp/antigravity`, `tmux/antigravity` (`acp/generic` does not implement it).
- `quota.SettingsReader` (`internal/usecase/quota/interfaces.go`): Consumer `usecase/quota`; provider `usecase/settings`.
- `quota.PreferenceWakeSource` (`internal/usecase/quota/interfaces.go`): Consumer `usecase/quota`; provider `usecase/live` (backed by `RegistryState()`).
- `quota.ChangeNotifier` (`internal/usecase/quota/interfaces.go`): Consumer `usecase/quota`; provider `usecase/live` (backed by `NotifyQuotaChanged()`).
- `webcontroller.QuotaUsecase` (`internal/controller/web/interfaces.go`): Consumer `controller/web`; provider `usecase/quota`.
- `webmonitor.QuotaClientTracker` (`internal/usecase/webmonitor/interfaces.go`): Consumer `usecase/webmonitor`; provider `usecase/quota`.
- `execution.QuotaTurnNotifier` (`internal/usecase/execution/interfaces.go`): Consumer `usecase/execution`; provider `usecase/quota` (receives frozen launch identity on post-commit turn settlement).
- `daemon.QuotaConfigSync` (`internal/usecase/daemon/interfaces.go`): Consumer `usecase/daemon`; provider `usecase/quota`.

## Contracts

- **Operator HTTP API (`api/operator/main.tsp`):**
  - `GET /api/v1/web/quota` (optional query `detail?: boolean`, default `false`):
    - Summary (`detail=false`, startup and background refresh): strictly bounded `WebQuotaResponse` containing `display_mode`, optional `updated_at`, `refreshing`, `disabled_subscriptions`, and per eligible/disabled subscription: `id`, `name`, `short_name`, `enabled`, `plan`, `updated_at`, `has_error`, and `summary_windows[]` (at most 2 windows). Omits `groups`, `description`, `credits`, and raw `error` text; stale state is derived as `has_error && updated_at != nil`.
    - Detail (`detail=true`, fetched on demand while popover is open): adds full `groups[]` (with optional `description` model tooltips and all sorted `windows[]`), optional `credits`, and complete captured `error` diagnostic.
    - Never blocks on live CLI probes; serves cached snapshots from daemon memory (synchronously refreshing `RM50` preferences from SQLite only when the registry revision is ahead of the watcher).
  - `POST /api/v1/web/quota/refresh`: Triggers coalesced asynchronous refresh for all enabled discovered subscriptions (detached from HTTP request cancellation) and returns an empty `202 Accepted` response immediately.
  - `PATCH /api/v1/web/settings/quota` (existing `RM50` route, extended with `string_list`): Updates `display_mode` or `disabled_subscriptions` globally with domain validation (`400 validation_failed` on invalid mode or malformed list).
- **Workbench SSE Stream (`GET /api/v1/web/stream` in `api/operator/main.tsp`):**
  - Additive named event `quota_changed` (`{ "quota_rev": int64 }`), emitted on snapshot updates, error/stale transitions, refreshing transitions, subscription discovery/classification changes, or quota preference changes.
- **External Provider Contracts:**
  - Antigravity: standard `agy usage --json` stdout JSON (`command.data.groups[].{name, description, buckets[].{id, name, window, remaining_fraction, reset_time}}`); non-zero exit treated as probe failure.
  - Codex: standard `codex app-server --stdio` JSON-RPC 2.0 (`initialize`, `initialized`, `account/read`, `account/rateLimits/read` with `excludeResetCreditDetails: true`, and server notification `account/rateLimits/updated`).

## Key Behavior

- **Linear startup and preference synchronization (`FRQ.11`, `FRQ.12`):**
  - `internal/app/service.go` builds `drivers & live -> settings -> quota -> execution -> daemon & webmonitor -> webCtrl`.
  - `quota.New` loads initial `quota` preferences from `RM50` synchronously and subscribes to `live.RegistryState()` before sampling so no preference write is missed and disabled subscriptions never trigger startup probes. On a settings read error during wake processing, the coordinator preserves prior effective preferences and logs the error. Effective preference diffs wake `NotifyQuotaChanged()` without feeding back into `RegistryState`.
- **Candidate classification, disabled precedence, and dynamic labeling (`FRQ.01`, `FRQ.02`, `FRQ.03`, `FRQ.12`):**
  - Discovery groups configured backends by deterministic `SubscriptionID` derived from `(provider, effective CLI state)`.
  - Each candidate is `Unclassified` (initial probe pending), `Eligible` (observed subscription data or probe error), or `Unavailable` (observed explicit non-subscription auth such as Codex `apiKey`/`amazonBedrock`/`gcp`).
  - **Disabled precedence:** Any configured candidate whose `SubscriptionID` is in `disabled_subscriptions` is always surfaced in `Settings > General` as disabled and is never probed; silent omission applies strictly to observed explicit non-subscription auth modes once probing is permitted.
  - Display labels (`Antigravity`/`AGY`, `Codex`, or configured backend names when multiple eligible/disabled subscriptions exist for one provider) are computed strictly over **visible post-classification subscriptions** (eligible + disabled, excluding `Unavailable` and pending `Unclassified`), so a hidden API-key backend never renames the sole real subscription.
  - Live config reload (`ApplyConfig`) reconciles candidates, resets `Unavailable` status on changed/reloaded candidates so auth changes can be picked up on reload, and schedules probes for newly added or changed enabled candidates immediately when clients are connected.
- **Freshness, periodic polling, and client lifecycle (`FRQ.05`, `FRQ.10`):**
  - Periodic (~5 min) polling ticker is owned strictly by `connectedClients` transitions (`0 -> 1` starts ticker, `1 -> 0` stops ticker).
  - Freshness eligibility is evaluated independently on **every** main-stream attach, **every** live config reload while `connectedClients > 0`, and **every** re-enable of a disabled subscription: a subscription is considered fresh only when it has a complete snapshot with `LastError.IsNone()` and `now.Sub(LastCompleteAt) < freshnessThreshold` (failed or unclassified candidates are always eligible, subject only to single-in-flight coalescing and the per-subscription automatic CLI probe cooldown).
  - **Automatic CLI probe cooldown:** Every subscription enforces a 60-second minimum interval (`defaultAutoProbeCooldown`) after the completion of its previous non-retired CLI probe before admitting another automatic CLI probe (periodic, post-turn, or freshness/error retry). Automatic demand arriving during the cooldown is coalesced and deferred via a per-subscription timer until the cooldown expires (canceled on last-client detach, disable/removal/replacement, complete push recovery, or immediate manual refresh). Manual `POST /api/v1/web/quota/refresh` bypasses the cooldown immediately.
- **Probe retirement and isolation (`FRQ.10`, `FRQ.12`, `NRQ.04`):**
  - Each subscription owns at most one active in-flight probe slot (`cancel`, `generation`). Transient probe failures and per-attempt timeouts (`20s`) retry up to twice with short backoff (`2s`, `5s`) via `cenkalti/backoff/v7` inside the active slot before surfacing an error; permanent failures (such as unauthenticated accounts, invalid CLI configuration, missing executables, or JSON decode errors) stop immediately without retrying.
  - Disabling, removing, or changing a subscription's probe backend cancels its active probe context (aborting both in-flight attempts and any backoff sleep), stops its debounce and cooldown timers, and increments its generation so any late completion or cancellation error is discarded (never recorded as a provider fault). Codex's one-shot probe explicitly closes and reaps its stdio subprocess group on context cancellation.
  - Re-enabling a subscription while an old probe is tearing down serializes admission cleanly so two probes never overlap for the same `SubscriptionID`.
- **Serialized push vs pull merging and incomplete metadata (`FRQ.04`, `FRQ.09`, `FRQ.10`):**
  - All cache mutations serialize under the coordinator lock. A pull completing with `startedAt` older than a newer push's group update preserves the newer push data instead of reverting it.
  - Sparse passive pushes (`PushObservation`, e.g., Codex `account/rateLimits/updated`) update matching groups immediately (by non-empty `Group.ID`, or sole group when cached snapshot has `<= 1` group) and update `Plan`/`Credits` only when `Some`. A sparse push clears `LastError` and cancels a pending post-turn debounce **only** when the subscription already has a complete single-group baseline matching that group ID and the push covers every previously known window of that group; otherwise it delivers live window updates while retaining untouched siblings and `LastError` / letting the pending pull complete full recovery.
  - Incomplete provider metadata degrades gracefully: missing `group.Description` omits the hover tooltip; unknown/null window duration renders the window row without a pace tick; if a provider ever reports `> 2` distinct window durations, the popover lists all sorted durations while `usecase/quota`'s `summarizeTopBar` selects up to 2 windows always retaining the subscription's global minimum window (even if it is a middle duration) plus the worst additional warning window (`<= 25%`) or, when none exists, the shortest or longest complementary boundary window to preserve the 34px TopBar height.
- **Frozen launch routing on turn settlement (`FRQ.10`):**
  - After durable commit of settled managed or delegated turns (including batched outcomes, excluding failed commits and metadata-only writes), `execution` calls `NotifyTurnSettled(TurnQuotaSource)` carrying the turn's frozen launch identity (`driver.Kind` and frozen `launchSnapshot` bytes).
  - `usecase/quota` resolves the frozen `SubscriptionID` via the driver and, when `connectedClients > 0`, schedules a debounced refresh if that `SubscriptionID` is currently configured and enabled in the active catalog; when `connectedClients == 0`, it clears cached freshness (`LastCompleteAt = None`) without launching background CLIs so the next Workbench attach refreshes immediately.
- **Frontend reconciliation and preference safety (`FRQ.05`, `FRQ.06`, `FRQ.11`):**
  - `quota` is registered as its own invalidation family in `web/src/state/fleetRefresh.ts`: `quota_changed` invalidates only `['quota']`, trailing refetches catch updates arriving while an initial GET is in flight, and every main-stream open/replacement reconciles `['quota']` without touching `fleet` or `workspace` queries.
  - `Settings > General` toggles derive replacement `disabled_subscriptions` lists from the complete persisted `RM50` field (preserving saved disabled IDs of temporarily absent backends) and serialize rapid mutations in the client.
  - Responsive `TopBar` width budget reserves right-side action controls, compacts secondary chrome (brand text and outer gaps) below `600px` so the `481–919px` exhausted countdown pill never overlaps right tools, truncates long custom backend labels with ellipsis (full name in tooltip/popover), and collapses to the `26x26px` ring-only icon at `<= 480px`.
- **Admission fencing and shutdown choreography (`internal/app/service.go` `Serve`):**
  - Start the quota coordinator only after daemon assembly succeeds (or unwind cleanly on startup error).
  - During `Serve` shutdown: call `quotaSvc.BeginShutdown()` alongside `daemon.CloseReloadAdmission()` to immediately fence all new probes, timers, reloads, settlements, pushes, and client attaches and cancel active probe contexts; then call `quotaSvc.Close(shutdownCtx)` after `daemon.Close(ctx)` and before `db.Close()` to drain all workers cleanly before SQLite closes.

## Configuration

- **Active backend catalog (`config.yaml` via `catalog.Service`):** Sole source of configured backends (`backends.*`, reloaded live via `POST /api/v1/reload`). No new YAML fields are introduced.
- **Operator preferences (SQLite `RM50` `shared_settings`, namespace `quota`, global scope):**
  - `display_mode`: `"remaining"` (default) or `"used"`.
  - `disabled_subscriptions`: `[]` (default; all discovered subscriptions enabled).
- **Fixed operational bounds (daemon constants, not operator YAML knobs):** Per-attempt probe timeout (`20s`), bounded transient probe retries (up to 2 retries with `2s` / `5s` backoff), post-turn debounce interval, connection freshness threshold, automatic CLI probe cooldown (60 seconds per subscription), and periodic polling interval (~5 minutes).

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

- Single-developer workload: typically 1–3 subscriptions, 1–4 open browser tabs.
- `GET /api/v1/web/quota` (summary) serves cached snapshots from daemon memory without blocking on live CLI probes (reading updated `RM50` preferences from SQLite only when the registry revision advances ahead of the watcher) and stays strictly bounded regardless of raw CLI stderr size; full group metadata and untruncated errors are transferred only on demand via `?detail=1` while the popover is open.
- Periodic probing executes at most once per ~5 minutes per enabled subscription and pauses completely when zero Workbench clients are connected.
- Each CLI probe runs with a strict context timeout and explicit process-group teardown so hung provider CLIs cannot accumulate zombie processes or exhaust file descriptors.

### Security

- Single-owner trusted local/remote Operator boundary (identical to existing `/api/v1/web/*` endpoints).
- **Antigravity authentication isolation (`NRQ.01`):** Antigravity CLI-state identity uses purely lexical normalization of effective env/flag selectors; quota collection runs exclusively through standard `agy usage --json`. No code reads, stats, copies, mounts, or passes Antigravity token files, and `auth_paths.go`'s file-browsing denier remains strictly unchanged.
- Complete captured external CLI diagnostics (bounded by Subfleet's shared 64 KiB `proc` stderr tail with truncation marker) are preserved verbatim in `?detail=1` Operator API responses and UI popover error cards, while Subfleet's own runtime and transport failures (such as Go context timeouts or process kill signals) are translated into plain user-facing messages and logged with full raw Go causes via structured logs, keeping tokens and personal account identifiers out of logs.

### Reliability and Observability

- Provider failures, timeouts, and passive notification decode errors are strictly isolated per subscription and never fail chat turns, block SSE delivery, or fail daemon startup/reload.
- Structured `slog` logging with context: `DebugContext` for routine probe completions and coalesced/retired skips; `WarnContext` for probe failures/timeouts and settings-read failures with `subscription_id` and error attributes.

## Evolution, Compatibility, and Transition

- All HTTP API (`GET /api/v1/web/quota`, `POST /api/v1/web/quota/refresh`), SSE (`quota_changed`), and `RM50` (`string_list` value kind, `quota` namespace) additions are strictly additive and backward-compatible with existing SQLite databases.
- Driver CLI compatibility floors rise directly to the current verified releases (`codex >= 0.179.0`, `agy >= 1.6.6`) with zero legacy-version branching or backward-compatibility fallbacks.
- Zero SQLite schema migrations are required (`029_shared_settings.sql` already stores arbitrary JSON payloads per namespace).
- Because `usecase/quota` depends only on `config.Config` and `RM50` `shared_settings`, future migration of backend configuration to DB-backed storage (`RM33`) requires zero redesign of quota discovery or preferences.
- Future quota-capable providers plug in by implementing `quota.Collector` (and optionally `quota.PushCollector`) and registering in `internal/app/service.go`, with zero changes to `domain/quota`, `usecase/quota`, Operator API, or Web Workbench UI.

## Architectural Decisions

- **DEC.01: Provider-agnostic `quota.Collector` + optional `PushCollector` & `QuotaProfile` hooks**
  - *Decision:* Model quota collection as an optional driver capability registered per `driver.Kind` in `internal/app`, with `acp`/`tmux` delegating to optional `QuotaProfile` implementations, `codex` implementing `PushCollector`, and version-specific RPC/CLI parsing living in per-operation subpackages (`codex/quota/`, `antigravity/quota/`).
  - *Rationale:* Preserves strict provider isolation (`AGENTS.md` Architecture Principles 4–6), shares Antigravity CLI parsing across `acp` and `tmux` without touching `acp/generic` or `pi`, and routes settled turns by frozen launch bindings without new session DB columns.
  - *Alternatives rejected:* Provider switches in `usecase/quota` (violates Clean Architecture); reusing `auth_paths.go`'s defensive denier list as CLI-state identity (conflates security denier with effective CLI precedence).
- **DEC.02: Extend `RM50` with `KindStringList` and observe updates via `live.RegistryState()`**
  - *Decision:* Store `quota.display_mode` (`string`) and `quota.disabled_subscriptions` (`string_list`) in existing SQLite `shared_settings` (`RM50`), mutate them through existing `PATCH /api/v1/web/settings/quota`, and have `usecase/quota` observe changes via `live.RegistryState()`.
  - *Rationale:* Zero new tables/migrations, zero duplicate preference endpoints, native JSON array storage without double-encoding, strictly linear construction order (no `settings <-> quota` constructor cycle), and zero changes to `usecase/settings`.
  - *Alternatives rejected:* Reciprocal `OnChanged` callback on `settings.Registration` (creates construction loop with `SettingsReader`); separate SQLite `quota_preferences` table (duplicates `RM50`); JSON-encoded list inside `KindString` (fragile double-encoding).
- **DEC.03: Bounded summary vs `?detail=1` read + empty async `202` refresh + dedicated `quota_changed` SSE family**
  - *Decision:* `GET /api/v1/web/quota` returns bounded TopBar/Settings summaries by default and full groups + captured error diagnostics on `?detail=1`; `POST /api/v1/web/quota/refresh` returns an empty `202 Accepted`; `quota_changed` drives a dedicated `quota` invalidation family in `fleetRefresh.ts`.
  - *Rationale:* Complies with `AGENTS.md` async API and bounded-startup transfer rules while preserving full error diagnostics on demand, eliminates in-flight GET / stream-replacement races via `fleetRefresh.ts`, and avoids unnecessary `workspace_changed` refetches.
  - *Alternatives rejected:* Unbounded startup payload carrying full 64 KiB errors; synchronous `POST` blocking HTTP for 4–15s; reusing `workspace_changed`; building a custom SSE replay cursor.
- **DEC.04: Isolated short-lived Codex `app-server` probes paired with passive active-session push**
  - *Decision:* Observe `account/rateLimits/updated` on both managed and delegated active Codex handles for immediate updates (merging sparsely without falsely clearing partial failures or outrunning newer pulls), and spawn isolated short-lived `codex app-server --stdio` processes (initialize-only, no `thread/start`, explicit teardown on cancel) for pull refreshes.
  - *Rationale:* Keeps pull probes 100% isolated from active turns (`NRQ.04`), avoids an idle daemon-wide Codex process, and prevents partial pushes from masking multi-group staleness or errors.
  - *Alternatives rejected:* Long-lived daemon-level `codex app-server`; multiplexing pull RPCs onto active session handles; letting any sparse push unconditionally clear `LastError` and cancel pending pulls.
- **DEC.05: Client-gated periodic polling decoupled from freshness admission**
  - *Decision:* Anchor periodic (~5 min) ticker strictly on `webmonitor` non-monitor-only stream `0 <-> 1` transitions, while evaluating snapshot freshness (`LastCompleteAt` + `LastError.IsNone()`) independently on every stream attach, live config reload with clients, and re-enable.
  - *Rationale:* Stops background CLI execution completely when no Workbench tab is open while guaranteeing newly reloaded backends and recovered errors refresh immediately even when another tab stayed open.
  - *Alternatives rejected:* Checking freshness only on `0 -> 1` or gating on `LastAttemptAt` (misses live reloads and post-error reconnects); unconditional background polling; browser-side 5-minute timers.

## Architecture Risks

- **RSK.01 (MEDIUM): Provider CLI output/schema drift (`agy usage --json` or `codex app-server`):** Neither `agy usage --json` nor experimental `codex app-server` methods carry a formal long-term wire stability guarantee across CLI upgrades. *Mitigation:* Keep all parsing tolerant of unknown fields/window names and nullable durations inside provider subpackages, map parse failures to per-subscription errors without crashing or suppressing sibling subscriptions, and cover known shapes with fixture tests.
- **RSK.02 (LOW): Auth-mode change inside a disabled or `Unavailable` home:** A disabled subscription is never probed (`FRQ.12`), and an `Unavailable` (API-key) home is not polled every 5 minutes, so switching auth mode offline is noticed only upon re-enabling, live config reload (`POST /api/v1/reload`), or daemon restart. *Mitigation:* Explicit precedence rule (disabled candidates stay re-enableable in `Settings > General`; reload resets `Unavailable` classification).

## Trade-off/technical debt

- **In-memory quota snapshot cache (not persisted to SQLite):**
  - *Pros:* Zero schema migrations, zero stale-across-restart disk baggage, fast warm browser reloads during daemon lifetime.
  - *Cons:* After a full daemon restart, the first Workbench connection waits asynchronously (~0.4–4s) for initial probes to complete before the TopBar strip appears.
  - *Mitigation:* Non-blocking async load with live `quota_changed` push keeps Workbench immediately interactive.
- **Accepted limitations (proportionate to a single-owner local daemon):**
  - *Diagnostic capture bound:* Provider stderr is bounded by Subfleet's shared 64 KiB `proc` capture tail (with truncation marker when exceeded); closed TopBar trigger tooltips show a concise error cue while full captured diagnostics display inside the open popover.
  - *External non-daemon activity:* Usage incurred purely outside Subfleet updates on the next periodic (~5 min) or manual refresh (or passive Codex push when an active session exists).
  - *Simultaneous cross-tab edits of `disabled_subscriptions`:* Last-writer-wins on truly simultaneous edits of the same `RM50` field across two tabs; same-tab rapid clicks serialize cleanly and unrelated saved IDs are preserved. A distributed lock or field-versioning protocol is disproportionate for one owner.
  - *Ultra-narrow viewports below `360px` (for example `320px`):* Full TopBar icon set (`212px` right controls + left chrome + `26px` quota ring = `349px`) fits standard phones (`>= 360px`) without overlap; ultra-narrow `< 360px` viewports are deferred to the future dedicated mobile Web Workbench redesign.

## Assumptions

- **ASM.01:** Every active Web Workbench UI session maintains a non-monitor-only `GET /api/v1/web/stream` SSE connection while open (verified in `web/src/components/shell/MonitorShell.tsx` and `web/src/state/useWebStream.ts`).
- **ASM.02:** Deployed `codex` (`>= 0.179.0`) and `agy` (`>= 1.6.6`) CLIs match the current verified compatibility floors supporting `account/read`, `account/rateLimits/read` with `{"excludeResetCreditDetails": true}`, `account/rateLimits/updated`, and `agy usage --json`.

## Open Questions

None. (Disabled-candidate precedence on restart and incomplete-metadata fallbacks are resolved in Key Behavior and confirmed with the operator before detailing `solution.md`.)

## Standards Deviations

None. All boundaries comply with `AGENTS.md`, Clean Architecture (`go-service-architecture`), TypeSpec/OpenAPI generation rules, and Web Workbench UI guidelines.

## References

- [problem.md](problem.md)
- [terms.md](terms.md)
- [prd.md](prd.md)
- [scenarios.md](scenarios.md)
- [mockup.html](mockup.html)
- [solution.md](solution.md)
- [RM50 Shared Settings Architecture](../shared-settings/architecture.md)
- [Architecture Overview](../../../arch.md)
