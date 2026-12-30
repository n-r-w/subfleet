# Implementation Plan: RM34 Subscription Quota Display

## Delivery Boundary

Deliver all of RM34 (`FRQ.01`–`FRQ.12`, `NRQ.01`–`NRQ.04`, `SCN.01`–`SCN.06`) as one cohesive delivery backed by the approved specifications:
- [problem.md](problem.md)
- [terms.md](terms.md)
- [prd.md](prd.md)
- [scenarios.md](scenarios.md)
- [mockup.html](mockup.html)
- [architecture.md](architecture.md)
- [solution.md](solution.md)

## Baseline Metrics (`36550b6a`)

- `task check` wall time: `28.98s` (target ceiling `<= 31.9s`, <= 10% growth).
- Combined Go coverage: `90.3%` (required `>= 90.0%`).

## Settled Decisions, Accepted Limitations, and Rejected Proposals

Delegated assignments must follow these approved decisions verbatim unless verified primary evidence reveals an unaccounted system defect:
- **CLI compatibility floors:** Raise directly to `codex >= 0.179.0` (`minimum`/`verified`) and `agy >= 1.6.6` (`minimum`/`verified`) with zero legacy-version branching or fallbacks (`codex` sends `{"excludeResetCreditDetails": true}` unconditionally).
- **Antigravity authentication isolation (`NRQ.01`):** Strictly lexical normalization of effective CLI selectors (`GEMINI_CLI_HOME`, `--gemini-dir`, `XDG_CONFIG_HOME`, `XDG_DATA_HOME`); never include tmux observation-only `data_dir`, never inspect/modify `internal/infra/antigravity/auth_paths.go`, and never stat/read/copy/mount/pass Antigravity token files.
- **RM50 settings extension (`DEC.02`):** Add `KindStringList` (`[]string`) natively in `shared_settings.payload_json` without new tables, migrations, `FieldSpec.MaxItems`, a 128-entry list cap, or a production `settings.Value.Equal` method; sync preferences via `live.RegistryState()` with a pre-admission revision check instead of callbacks on `usecase/settings`.
- **API & stream contract (`DEC.03`):** `GET /api/v1/web/quota` returns bounded summary by default and full groups/credits/diagnostics on `?detail=1` (single active query depth on client); `POST /api/v1/web/quota/refresh` returns an empty `202 Accepted`; `quota_changed` SSE drives a dedicated `quota` family in `fleetRefresh.ts`. Omit redundant `is_stale`, per-subscription `refreshing`, `Credits.Currency`, and `PushObservation.Complete`.
- **Existing primitives over custom ones:** Reuse `testing/synctest` (no custom clock/interval hooks), `web/src/state/useLiveNow.ts` (no custom 30s timer), TanStack Query `scope: { id: 'quota-preferences' }` (no custom promise queue), and `proc`'s 64 KiB stderr capture tail (no parallel unbounded capture).
- **Accepted limitations:** 64 KiB stderr tail capture; actionable error on relative `CODEX_HOME` in raw backend env; `< 360px` ultra-narrow viewports deferred to mobile Workbench redesign; last-writer-wins on truly simultaneous cross-tab edits of `disabled_subscriptions`; non-daemon external CLI usage refreshes on next poll/manual refresh/active push.

## Ordered Steps and Work Assignments

### Step 1 — Core Quota Domain, RM50 `KindStringList`, Operator Contract, and Web Controller Endpoints
- **Order:** Sequential prerequisite (unblocks all downstream Go and Web slices).
- **Role:** `coder`
- **Scope:**
  - `internal/domain/quota/`: pure domain models (`DisplayMode`, `Credits`, `Window`, `Group`, `Snapshot`), `PercentFromFraction`, `PercentFromUsed`, `NormalizeGroups`, `SummarizeTopBar` (preserving global minimum across >2 windows and earliest-reset ties), `SettingsNamespaceSpec`, `ValidateSettings` + `!integration` unit tests.
  - `internal/domain/settings/` & `internal/repository/settings/`: `KindStringList`, `Value.StringList`, `StringListValue`, `ResolvedNamespace.StringList`, `ValidatePatch`, native JSON string-array encode/decode rejecting `null`/non-string elements, update `settings_test.go` and `internal/usecase/settings/service_test.go` to `require.Equal`/`require.NotEqual`, add SQLite `integration` round-trip tests.
  - `api/operator/main.tsp` + `task generate`: add `WebSettingValueKind.string_list`, `string_list_value`, `WebQuota*` models, `GET /api/v1/web/quota` (`?detail`), `POST /api/v1/web/quota/refresh` (`202`), `WebStreamQuotaChanged`; regenerate OpenAPI Go and TypeScript files.
  - `internal/controller/web/`: add `QuotaUsecase`/`QuotaView`/`QuotaSubscriptionView` in `interfaces.go` (+ `mockgen`), add `quota.go` (`GetWebQuota`, `RefreshWebQuota`), add `StreamEventQuotaChanged` in `types.go`/`stream.go`, extend `settings.go` (`string_list_value` + strict single-arm validation), accept `QuotaUsecase` in `service.go` (temporary `nil` in `internal/app/service.go` until Step 5) + unit tests.
- **Verification:** `task generate`, `go test ./internal/domain/... ./internal/usecase/settings/... ./internal/controller/web/...`, `go test -tags=integration ./internal/repository/settings/...`, `cd web && npm run typecheck`, `go tool ifaceguard --config ifaceguard.cfg`, `golangci-lint` on changed packages. Local commit.

### Step 2 — Driver CLI Compatibility Floor Upgrades & Bulk Fixture Updates
- **Order:** Parallel with Step 3 (depends on Step 1; zero file overlap with Step 3).
- **Role:** `coder-simple`
- **Scope:**
  - Raise compatibility floors to `codex >= 0.179.0` (`internal/infra/driver/codex/service.go`) and `agy >= 1.6.6` (`internal/infra/driver/acp/antigravity/profile.go`, `internal/infra/driver/tmux/antigravity/compatibility.go`).
  - Update existing version fixtures and compatibility tests in `internal/infra/driver/...`, `internal/app/codex_health_integration_test.go`, `tests/fixtures/catalog.yaml`, `tests/internal/fixtures/`, and `tests/cases/`.
- **Resource boundary:** Only edit listed driver compatibility definitions and existing version fixtures. Do not run `task generate` or `task build-web`.
- **Verification:** `go test ./internal/infra/driver/...`, `go test -tags=integration ./internal/infra/driver/... ./internal/app/... ./tests/...`.

### Step 3 — Quota Coordinator Use Case (`internal/usecase/quota`)
- **Order:** Parallel with Step 2 (depends on Step 1; zero file overlap with Step 2).
- **Role:** `coder`
- **Scope:**
  - New package `internal/usecase/quota/` (`interfaces.go`, generated `interfaces_mock_test.go`, `service.go`, and cohesive split files <500 lines): `Collector`, `PushCollector`, `SettingsReader`, `PreferenceWakeSource`, `ChangeNotifier`; `New` returning `(*Service, error)`, `Start`, `BeginShutdown`, `Close`; candidate discovery/deduplication, post-classification labeling, disabled precedence on restart, `RegistryState` preference sync with pre-admission revision barrier, probe admission/retirement/non-overlapping drain, active-slot push-vs-pull merge, sparse-push recovery rules, offline settlement freshness invalidation, 5s turn debounce, 5m client-gated polling (`0 <-> 1`), `ApplyConfig` reload reconciliation, and `GetQuota`/`RefreshQuota` projections implementing `webcontroller.QuotaUsecase`.
  - Deterministic `testing/synctest` unit test suite (`//go:build !integration`) covering every coordinator invariant and timing transition without real sleeps.
- **Resource boundary:** Only edit `internal/usecase/quota/`. Do not run global `task generate` or `task build-web` (run `go generate ./internal/usecase/quota` only).
- **Verification:** `go generate ./internal/usecase/quota && go test -race ./internal/usecase/quota/...`, `golangci-lint` on `./internal/usecase/quota/...`. Local commits after integrating Steps 2 and 3.

### Step 4 — Provider Quota Adapters (2 parallel assignments)
- **Order:** Parallel 4A and 4B (depends on Steps 2 & 3; zero file overlap).
- **Assignment 4A — Antigravity Quota Adapter (`coder`):**
  - `internal/infra/antigravity/quota/`: lexical CLI-state identity helper (env + ExtraArgs, excluding tmux `data_dir`, zero file reads/stats, `NRQ.01`), `agy usage --json` probe via `proc.RunWithStdout` (`15s` timeout), strict JSON parser (`remaining_fraction` required), domain `Snapshot` builder, unit + integration fake-CLI tests.
  - `internal/infra/driver/acp/` & `internal/infra/driver/acp/antigravity/`: optional `QuotaProfile` hook, `Collector` on `acp.Service` decoding `LaunchSnapshot` and merging profile `DefaultEnv`, compile-time assertions + tests.
  - `internal/infra/driver/tmux/` & `internal/infra/driver/tmux/antigravity/`: optional `QuotaProfile` hook, `Collector` on `tmux.Service` via `Compatibility.Default()`, root-decoded `launchSnapshot` excluding `data_dir`, compile-time assertions + tests.
- **Assignment 4B — Codex Quota Adapter & Active Session Push (`coder`):**
  - `internal/infra/driver/codex/session/`: extract `Initialize(ctx, *Transport, clientVersion)` from `Acquire`.
  - `internal/infra/driver/codex/framing/`: wire `OnRateLimits` handler on `Transport` for `account/rateLimits/updated`.
  - `internal/infra/driver/codex/quota/`: effective `CODEX_HOME` identity helper (no raw `~` expansion; actionable error on relative path), isolated short-lived `codex app-server --stdio` probe (single-owner `sync.Once` process-group teardown + scanner drain, `account/read` + `account/rateLimits/read` with `{"excludeResetCreditDetails": true}`, auth classification for `chatgpt` vs `apiKey`/`amazonBedrock`/`gcp` vs unknown vs `account: null`), sparse `account/rateLimits/updated` parser, unit + integration tests (including cancel teardown).
  - `internal/infra/driver/codex/`: implement `quotauc.Collector` + `quotauc.PushCollector` on `*Service` with compile-time assertions; wire non-fatal `Transport.OnRateLimits` into both managed and delegated handles (outside `plan.Bridge.IsSome()`).
- **Resource boundary:** 4A edits only `antigravity/quota`, `driver/acp`, `driver/tmux`; 4B edits only `driver/codex`. Neither runs `task build-web`.
- **Verification:** Scoped unit and integration `go test` + `golangci-lint` + `ifaceguard` on each assignment's packages. Local commits.

### Step 5 — Daemon Wiring, Live/SSE Stream, Turn Settlement, Reload Hook, & App Assembly
- **Order:** Sequential after Step 4.
- **Role:** `coder`
- **Scope:**
  - `internal/usecase/live/`: `quotaRev`/`quotaWake`, `QuotaState()`, `NotifyQuotaChanged()`, compile-time assertions + tests.
  - `internal/usecase/settings/service.go`: compile-time assertion `var _ quotauc.SettingsReader = (*Service)(nil)`.
  - `internal/usecase/webmonitor/`: `QuotaClientTracker`, extend `SessionSource` with `QuotaState()`, attach/detach on non-monitor-only stream open/close (including early-error cleanup), idle `waitForWake` + busy `nextInterleaved` `quota_changed` delivery, regenerate mocks + tests.
  - `internal/usecase/execution/`: `QuotaTurnNotifier` + `ConfigureQuotaNotifier`, post-commit `NotifyTurnSettled` in `chat_actor.go` (before adopting `Following`) and `actor.go` (`RecordsResult` across batches) + tests.
  - `internal/usecase/daemon/`: `QuotaConfigSync`, invoke `ApplyConfig(cfg)` after `catalog.Publish` during `Reload` (before memory early return) + tests.
  - `internal/usecase/quota/service.go`: remaining compile-time assertions (`webmonitor.QuotaClientTracker`, `execution.QuotaTurnNotifier`, `daemon.QuotaConfigSync`).
  - `internal/app/service.go`: linear assembly, register `quota` `RM50` namespace in `settingsuc.New`, `quotaSvc.Start()` / startup unwind, `Serve` shutdown (`BeginShutdown` alongside `CloseReloadAdmission`, `Close(drainCtx)` after `daemon.Close` and before `db.Close`) + integration test.
- **Verification:** `go generate ./internal/usecase/...`, `task lint`, `go test ./...`, `go test -tags=integration ./internal/app/...`. Local commit.

### Step 6 — Web Workbench Quota UI (`web/`)
- **Order:** Parallel with Step 7 and Early Backend Assessment (depends on Step 5 commit; zero file overlap with Step 7).
- **Role:** `coder`
- **Scope:**
  - `web/src/utils/time.ts`: `formatQuotaCountdownShort`, `formatQuotaCountdownFull`, `computePacePercent`, `formatQuotaCredits` + tests.
  - `web/src/api/settings.ts`, `web/src/api/quota.ts` (new): typed `string_list_value`, `fetchQuota(detail, signal)`, `triggerQuotaRefresh()`.
  - `web/src/state/fleetRefresh.ts`, `web/src/state/useWebStream.ts`, `web/src/state/useQuota.ts` (new): `quota` refresh family, `quota_changed` listener, single `onStreamSynced` reconcile, single active query depth (`summary` vs `detail`), TanStack Query `scope: { id: 'quota-preferences' }` mutation serialization with optimistic overlay, rollback, and absent-ID preservation + tests.
  - `web/src/components/shell/TopBarQuota.tsx` (new), `TopBar.tsx`, `MonitorShell.tsx`: desktop (`>= 920px`), narrow (`481–919px`), phone (`<= 480px`) triggers, unified breakdown Popover (`usePopconfirmEscape`, opening click handler, `useLiveNow` countdown leaves, full tooltips, `Remaining | Used` toggle, `↻` refresh), matching `mockup.html`, `ui-time-and-metadata.md`, and `ui-controls-and-navigation.md` + Vitest tests.
  - `web/src/components/settings/QuotaSettingsSection.tsx` (new), `QuotaSettingsSection.css` (new, lazy inside `SettingsModal`), `SettingsModal.tsx`: `Subscription quota` section below `SendingPreferences` in `General` tab + Vitest tests.
  - `web/src/styles.css`, `web/src/workbench.css`: dark/light quota tokens, `.sf-topbar-right { flex: none }`, `<= 600px` brand text/gap compaction, `<= 480px` ring-only trigger, `>= 920px` `96px` label truncation.
- **Resource boundary:** Only edit files under `web/src/`. Run `cd web && npm run lint && npm run typecheck && npm test` (hold `task build-web` until Step 7 completes so `internal/controller/web/dist` is not rewritten during concurrent Go integration tests).

### Step 7 — End-to-End Integration Suite (`tests/`)
- **Order:** Parallel with Step 6 and Early Backend Assessment (depends on Step 5 commit; zero file overlap with Step 6).
- **Role:** `coder`
- **Scope:**
  - `tests/internal/fixtures/`: isolated stub CLI modes for Antigravity (`agy usage --json` returning healthy/stale/timeout/multi-group payloads) and Codex (`codex app-server` `account/read` + `account/rateLimits/read` with `excludeResetCreditDetails: true` + `account/rateLimits/updated` push + `apiKey`/`null` auth modes), plus an unconfigured sentinel executable on `PATH` asserting zero invocations.
  - `tests/cases/workbench/subscription_quota.jsonc`: fast signal-driven JSONC scenarios covering `SCN.01`–`SCN.06` over the real daemon (`GET /api/v1/web/quota`, `?detail=1`, `POST /api/v1/web/quota/refresh`, `PATCH /api/v1/web/settings/quota`, `GET /api/v1/web/stream` `quota_changed`, `POST /api/v1/reload`, SQLite persistence) with zero fixed sleeps.
- **Resource boundary:** Only edit files under `tests/`. Run `go test -tags=integration ./tests/... -run TestSubscriptionQuota`.

### Step 8 — Build Integration, Docs Sync, & Full Gate Check
- **Order:** Sequential after Steps 6 & 7 and Early Backend Assessment triage.
- **Role:** Coordinator (or targeted `coder` for fixes)
- **Scope:**
  - Apply any accepted findings from the early backend `behavior-assessor`.
  - Update `docs/roadmap.md` (RM34 status -> `Implemented`, add links to `problem`, `terms`, `prd`, `scenarios`, `architecture`, `solution`, `plan`, `mockup`) and `README.md` (brief user-facing Web Workbench mention if appropriate).
  - Run `task build-web` (verifies `startupPolicy.ts` & brotli budget), `task fmt`, `task fix_dry_run`, `task lint`, `cd web && npm test`, and timed `task check` (verifying coverage `>= 90.0%` and wall time `<= 31.9s`). Local commits.

## Independent Verification Staging

- **Early Assessment (parallel with Steps 6 & 7, read-only):**
  - Fresh `behavior-assessor` covering Steps 1–5 backend commits (`36550b6a..<Step 5 commit>`) against `prd.md`, `scenarios.md`, `architecture.md`, and `solution.md` -> `/tmp/subfleet-scratch/rm34-early-backend-behavior.md`.
  - Reused in final `verify` for unchanged backend commits.
- **Final `verify` Assessments (all fresh sessions, writing reports under `/tmp/subfleet-scratch/`):**
  1. `behavior-assessor`: Steps 6–7 (`web/`, `tests/`), cross-layer contracts, and any backend files modified after Step 5 -> `/tmp/subfleet-scratch/rm34-final-behavior.md`.
  2. `arch-assessor`: Cumulative diff against Clean Architecture, consumer-owned interfaces, provider isolation, and `architecture.md` `DEC.01`–`DEC.05` -> `/tmp/subfleet-scratch/rm34-final-arch.md`.
  3. `code-quality`: Cumulative diff against `AGENTS.md`, `golang`, `COMMENTS AND NAMING`, `ui-time-and-metadata.md`, `ui-controls-and-navigation.md`, and `PROPORTIONALITY` -> `/tmp/subfleet-scratch/rm34-final-quality.md`.
  4. `ux-assessor`: Real built Workbench rendered via Playwright across `360px`, `375px`, `480px`, `481px`, `599px`, `600px`, `720px`, `919px`, `920px`, and `1280px` in dark and light themes covering all user-observable states -> `/tmp/subfleet-scratch/rm34-final-ux.md`.
  5. `simplification-assessor` (runs after findings from 1–4 and their fixes settle): Cumulative diff against upstream requirements (`prd.md`, `scenarios.md`, `solution.md`) -> `/tmp/subfleet-scratch/rm34-final-simplification.md`.
- **Final Race Gate:** Run `task check-race` once after all code changes and verification fixes settle.
