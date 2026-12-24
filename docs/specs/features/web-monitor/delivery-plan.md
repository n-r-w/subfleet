# Delivery Plan: Web Page for Monitoring All Subagent Sessions

This plan describes the original Web Monitor; see [solution.md](solution.md) for the status of its legacy routes.

Deliver the complete browser-accessible fleet monitoring interface specified in [solution.md](solution.md) and [prd.md](prd.md) (`FRQ.01`-`FRQ.10`, `NRQ.01`-`NRQ.06`, `SCN.01`-`SCN.10`), preserving existing `sfw`, MCP, hook, and Operator API behavior.

## Key definitions and abbreviations

- Project-wide and feature terminology follow [docs/terms.md](../../../terms.md) and [terms.md](terms.md).
- `SPA`: Single-Page Application served from embedded static assets under `internal/controller/web/dist/`.
- `SSE`: Server-Sent Events (`text/event-stream`).
- `CSP`: Content Security Policy HTTP response header.

## Delivery Strategy

See [Rollout and Data Migration](solution.md#rollout-and-data-migration) and [Key Architectural Choices and Trade-offs](solution.md#key-architectural-choices-and-trade-offs) in [solution.md](solution.md).

## Main Changes

1. Extract pure transcript projection from `internal/usecase/watch` into shared `internal/usecase/transcript` and route `sfw` through it with lossless parity (`NRQ.02`, `NRQ.06`).
2. Add optional `server.web` (`host`, `port`) configuration with strict YAML validation, IP normalization, listener resolution, `DefaultWebPort = 7338`, domain-level `config.ErrReloadClosed`, and hot-reload preservation (`FRQ.07`, `FRQ.08`).
3. Extend `api/operator/main.tsp` with Web Monitoring REST and SSE contracts (`GetProjects`, `GetProjectSessions`, `GetSessionDetail`, `GetWebStream`, `@tag("reload")` on `PostReload`), generate `api/operator/webapi/server.gen.go`, and implement SQLite root-session project grouping/pagination (`internal/repository/session/webmonitor.go`), monitoring use case (`internal/usecase/webmonitor`), and HTTP/SSE/static controller (`internal/controller/web`).
4. Delegate unmatched non-legacy routes on the primary loopback HTTP controller (`internal/controller/http`) to `controller/web`, add the dedicated fail-closed local/LAN TCP listener with loopback authority or `http.NewCrossOriginProtection()` admission and concurrent shutdown in `internal/app`, and log `web_mode`/`web_addr` on startup in `cmd/subfleet/serve.go` (`FRQ.08`, `NRQ.01`, `NRQ.06`).
5. Implement the embedded React 19 / TypeScript / Ant Design 6 / Vite 8 / React Router 8 / TanStack Query 5 / `marked` + `DOMPurify` SPA under `web/`, wire `task build-web` into `Taskfile.yml`, commit built assets in `internal/controller/web/dist/`, verify end-to-end in a real browser against a live daemon, and update user/project documentation.

## Entities and Invariants

See [Configuration Design](solution.md#configuration-design-internaldomainconfig-internalconfig-internalusecasedaemon), [Project Identification, Grouping, and Per-Project Pagination](solution.md#project-identification-grouping-and-per-project-pagination-frq01-frq03-nrq05), and [Unified Per-Tab SSE Stream and Frontend State Sync](solution.md#unified-per-tab-sse-stream-and-frontend-state-sync-frq04-frq10) in [solution.md](solution.md).

## New Folders and Components

See [Module Boundaries and Dependency Direction](solution.md#module-boundaries-and-dependency-direction) and [TypeSpec Contract and Code Generation](solution.md#typespec-contract-and-code-generation-apioperator) in [solution.md](solution.md).

## Backward Compatibility

No backward compatibility is required for new contracts or internal APIs; existing `config.yaml` without `server.web`, `sfw`, MCP, hooks, and Operator API clients continue operating unchanged (`NRQ.06`). See [Rollout and Data Migration](solution.md#rollout-and-data-migration) in [solution.md](solution.md).

## Order of Work

The feature is executed in five ordered vertical slices. Each slice produces a compiling, lint-clean, tested repository state before advancing:

1. **Step 1: Shared Transcript Projection (`internal/usecase/transcript` + `sfw` migration)**
   - Extract pure projection (`Projector`, semantic `Entry`, multi-patch `Apply`, full 24-field `SubagentCall`, `subagent_roles`, `Revision`/`ReflowRevision`, unconditional recursive `orchestrator_token` omission, empty `RawResult` on `init`) and migrate `internal/usecase/watch` to delegate to it.
   - *Prerequisites:* None. *Parallelism:* Independent of Step 2 (disjoint files).
2. **Step 2: `server.web` Configuration, `ErrReloadClosed`, and Daemon Reload Preservation**
   - Add `WebConfig` and `ErrReloadClosed` in `internal/domain/config`, `DefaultWebPort = 7338` in `internal/config/env`, strict YAML parsing/IP normalization/collision checks in `internal/config`, hot-reload preservation in `internal/usecase/daemon`, and update all 14 existing non-empty `config.Config{...}` struct literals.
   - *Prerequisites:* None. *Parallelism:* Independent of Step 1 (disjoint files).
3. **Step 3: TypeSpec Web API Contract, SQLite Project/Session Queries, `usecase/webmonitor`, and `controller/web`**
   - Add Web Monitoring REST/SSE operations and schemas to `api/operator/main.tsp`, configure `api/operator/webapi/server.codegen.yaml` and `api/operator/server.codegen.yaml`, run Go codegen, add `api/operator/web_schema_test.go`, implement cycle-safe recursive root-session CTE + SQL-level `FaultOverride` queries in `internal/repository/session/webmonitor.go`, implement `internal/usecase/webmonitor` (project listing, pagination, live overlay, bounded detail, 150ms throttled `TranscriptStream`), and implement `internal/controller/web` (REST, SSE, `POST /api/v1/reload`, split `apiMux`, static/SPA dispatch with CSP headers and a minimal placeholder `dist/index.html`).
   - *Prerequisites:* Step 1 (`internal/usecase/transcript`) and Step 2 (`config.ErrReloadClosed`).
4. **Step 4: Loopback Delegation, Dedicated Fail-Closed Web Listener, Startup Logging, and Daemon Integration Tests**
   - Update `internal/controller/http` (`http.New` accepts `web http.Handler`, `ServeHTTP` delegates non-legacy routes while preserving `PathValue("id")` and legacy `405`/`Allow`), wire `webmonitor` and `controller/web` in `internal/app` (primary reuse vs dedicated local/LAN TCP listener with IPv4/IPv6 loopback authority or `http.NewCrossOriginProtection()`, concurrent dual-`httpRuntime` shutdown, `WebAddr()`/`WebMode()`), update `cmd/subfleet/serve.go` startup log (`"address"` first, followed by `"web_mode"` and `"web_addr"`), and add full in-process daemon integration tests (`SCN.05`, `SCN.07`, `SCN.09`).
   - *Prerequisites:* Step 2 and Step 3.
5. **Step 5: Embedded React 19 / Ant Design 6 / Vite 8 SPA (`web/`), Build Pipeline, Browser Verification, and Docs**
   - Initialize `web/` with pinned dependencies, generate `web/src/api/schema.gen.ts`, implement the complete responsive 3-pane monitoring UI (`FRQ.01`-`FRQ.10`, `NRQ.02`-`NRQ.05`, `SCN.01`-`SCN.10`) using `mockup.html` as a conceptual layout reference, wire `task build-web` into `Taskfile.yml` and `.gitignore`, build and commit `internal/controller/web/dist/`, run Vitest component tests, verify all UI flows in a real browser against a live built daemon (including zero external network requests, CSP compliance, XSS sanitization, auto-follow, disconnect/reconnect, responsive viewports), and update `docs/roadmap.md`, `docs/arch.md`, `docs/operation.md`, `README.md`, and any affected feature specs in `docs/specs/features/web-monitor/`.
   - *Prerequisites:* Step 4.

### Delivery Boundaries

The entire feature ships as one delivery unit (`UNT.01`) because no staged rollout or partial external release is required and all backend endpoints, listener isolation, and embedded SPA assets form one coherent operator-facing capability.

## Overengineering and Overspecification Considerations

See [Overengineering and Overspecification Considerations](solution.md#overengineering-and-overspecification-considerations) in [solution.md](solution.md). No additional abstractions or complexity beyond [solution.md](solution.md) are introduced by this plan.

## Deliveries

### Unit UNT.01: Web Page for Monitoring All Subagent Sessions

#### Goal

Deliver the complete local and opt-in LAN web monitoring page, its fail-closed backend API and SSE stream, shared transcript projection, and documentation as specified in [prd.md](prd.md) and [solution.md](solution.md).

#### Behavior

- **Startup & Network Modes (`FRQ.08`, `NRQ.01`, `NRQ.06`):** Omitting `server.web` serves the Web UI and Web API on `127.0.0.1:<server.port>` (`web_mode=local`). Configuring a distinct `server.web.host` (loopback or LAN IP/wildcard) or `server.web.port` starts a second dedicated TCP listener mounting only the Web UI static bundle, Web monitoring API/SSE routes, and `POST /api/v1/reload`, never `/mcp`, `/api/v1/hooks/*`, or other Operator API routes (returning `404` for them). Startup logs include `"web_mode"` and `"web_addr"` after `"address"`.
- **Project List & Per-Project Sessions (`FRQ.01`-`FRQ.03`, `NRQ.05`):** Operators see all projects discovered across durable sessions (grouped by root session's `git_common_dir` or `physical_cwd`), ordered active-first then newest activity with `key ASC` tie-breaker. Selecting a project shows only that project's active and historical sessions (paginated via `limit`/`offset`, default 50), summary counts, unfiltered `available_roles`, status/role filters, and escaped case-insensitive text search.
- **Session Detail & Transcript (`FRQ.04`, `FRQ.05`, `NRQ.02`):** Selecting a session displays full metadata, prominent live storage-fault notice when present, and chronological pre-projected transcript entries collapsed by default with per-entry toggle, expand/collapse-all, safe Markdown rendering (`marked` + `DOMPurify`), unobstructed native text selection, and `orchestrator_token` omission.
- **Live Updates, Reload, Direct URLs & Recovery (`FRQ.06`, `FRQ.07`, `FRQ.09`, `FRQ.10`):** A single per-tab SSE connection (`/api/v1/web/stream`) delivers throttled `fleet_changed` (150ms trailing-edge), `session_updated`, `session_missing`, and atomic `transcript_patches` (`id: <seq>`). Auto-follow pauses on scroll-up and resumes via `Jump to live tail`. Direct URLs restore or reconcile project/session selection and render unavailable-item states cleanly. `Reload config` calls `POST /api/v1/reload` with in-flight duplicate guard and inline result/warning/error alerts. Connection loss shows a non-destructive banner and automatically catches up on reconnect.

#### Work

- **Step 1:** Create `internal/usecase/transcript/` (`projector.go`, `entries.go`, `subagent.go`, `workflow.go`, `tool_arguments.go`, unit tests) and refactor `internal/usecase/watch/` to delegate projection to `*transcript.Projector` while retaining existing `viewdata` formatting and tests.
- **Step 2:** Update `internal/domain/config/config.go` (`WebConfig`, `Config.Web`, `ErrReloadClosed`), `internal/config/env/env.go` (`DefaultWebPort`), `internal/config/service.go` (strict `server.web` parsing/validation + tests), `internal/controller/http/{interfaces,reload}.go`, `internal/usecase/daemon/{service,service_test}.go`, and all 13 remaining non-empty `config.Config{...}` struct literals across unit and integration tests.
- **Step 3:** Update `api/operator/main.tsp`, `api/operator/server.codegen.yaml`, `api/operator/generate.go`; add `api/operator/webapi/server.codegen.yaml` and `api/operator/web_schema_test.go`; implement `internal/repository/session/webmonitor.go` + integration tests; implement `internal/usecase/webmonitor/` + unit tests + assertions in `internal/usecase/session/service.go` and `internal/repository/session/service.go`; implement `internal/controller/web/` + mockgen (`-source=interfaces.go`) + placeholder `dist/index.html` + unit tests + assertion in `internal/usecase/daemon/service.go`.
- **Step 4:** Update `internal/controller/http/service.go` (web fallback delegation + 5 test callers + unit tests), `internal/app/service.go` (dual-listener wiring, loopback IPv4/IPv6 authority helper, `http.NewCrossOriginProtection()` for LAN, concurrent shutdown, `WebAddr()`/`WebMode()`), `cmd/subfleet/serve.go`, and add in-process daemon integration tests in `internal/app/`.
- **Step 5:** Create `web/` SPA (`package.json`, `biome.json`, Vite 8 config targeting `../internal/controller/web/dist/` with `base: '/'` and `emptyOutDir: true`, TypeScript `^5.x`, React 19, Ant Design 6, React Router 8 library mode, TanStack Query 5, `marked` + `DOMPurify`, `openapi-typescript`, `@biomejs/biome`, Vitest tests); update `.gitignore` and `Taskfile.yml` (`build-web`, `generate`, `fmt`, `lint`); build and commit `internal/controller/web/dist/`; verify in real browser; update `docs/roadmap.md`, `docs/arch.md`, `docs/operation.md`, `README.md`, and keep `docs/specs/features/web-monitor/` artifacts synchronized with implementation.

#### Requirements for the performer

- Strict adherence to Go 1.27 project conventions: Clean Architecture with consumer-owned interfaces (`ifaceguard` strict assertions, zero import cycles), `exhaustruct_v5`, `encoding/json/v2` (never `encoding/json` v1), `mo.Option`, `log/slog` with context, `testify`, `mockgen`, `//go:build !integration` vs `//go:build integration` split.
- Stateful SSE and SQLite concurrency care: single read-only transaction snapshot for paginated project queries, cycle-safe recursive CTE, SQL-level `FaultOverride` VALUES CTE, persistent trailing-edge throttle timer across keepalive timeouts, `Last-Event-ID` emitted exclusively on `transcript_patches`.
- Frontend SPA engineering: strict TanStack Query cache ownership (`staleTime: Infinity` on `sessionDetail`), decoupled SSE cursor ref (`lastEventSeqRef`), DOMPurify URI allowlist under Ant Design 6 CSP (`script-src 'self'`), responsive layout (`>= 992px` desktop 3-pane, `< 992px` Drawer/stacked), offline/zero external CDN guarantee.
- Live browser verification against a real running `subfleet` daemon covering all critical scenarios (`SCN.01`-`SCN.10`).

#### Verification

- **Unit (`//go:build !integration`):** `internal/config`, `internal/usecase/transcript`, `internal/usecase/watch`, `internal/usecase/daemon`, `internal/usecase/webmonitor`, `internal/controller/web`, `internal/controller/http`, `api/operator/web_schema_test.go`.
- **Integration (`//go:build integration`):** `internal/repository/session` (real SQLite recursive CTE, worktrees, cycles, `FaultOverride`, escaped search, pagination), `internal/app` (real in-process daemon in local, dedicated IPv4/IPv6 loopback, and LAN modes; fail-closed 404 isolation; `CrossOriginProtection` 403; live fault SSE; concurrent shutdown).
- **Frontend & Real Browser:** `npm run typecheck`, Vitest unit/component tests, and real browser verification via headless browser against a running built `subfleet` binary (verifying rendered DOM, zero external requests, zero CSP/console errors, default-collapsed transcript entries, Markdown XSS sanitization, auto-follow pause/resume, config reload states, direct URLs/404s, disconnect/reconnect recovery, desktop/tablet/mobile viewports).
- **Full Repository Gates:** `task generate`, `task fmt`, `task fix_dry_run`, `task lint` (`nilness`, `golangci-lint` default & integration, `ifaceguard`, `govulncheck`), `time task check` (combined coverage `>= 88%`, wall-time growth `<= +10%` vs 51s baseline).

#### Exit criteria

- All 5 steps implemented, verified, and committed cleanly in sequence.
- `task generate`, `task fmt`, `task lint`, and `task check` pass with combined Go coverage `>= 88%` and wall-time delta within `<= +10%` of the 51s baseline (or explicitly justified).
- `web/node_modules/` contains no `.go` files interfering with Go commands/linters.
- All critical scenarios (`SCN.01`-`SCN.10`) verified by automated tests plus live browser inspection, with independent behavioral and code-quality checks passing.
- Project documentation (`docs/roadmap.md`, `docs/arch.md`, `docs/operation.md`, `README.md`) and `docs/specs/features/web-monitor/` artifacts reflect the delivered implementation.

#### Relation

- Steps 1 and 2 have no mutual dependencies or file conflicts.
- Step 3 depends on Step 1 (`internal/usecase/transcript`) and Step 2 (`config.ErrReloadClosed`).
- Step 4 depends on Step 2 (`config.WebConfig`) and Step 3 (`webmonitor`, `controller/web`).
- Step 5 depends on Step 4 (live daemon API for browser verification and `api/operator/openapi.yaml` for `openapi-typescript`).

#### Risks

- **Interface ownership / `ifaceguard` violations (`MEDIUM`):** Strict `requireassertionsstrict: true` and cross-package method signature checks (`IFG003`, `IFG005`). *Mitigation:* Follow [solution.md](solution.md) dependency graph strictly, keep `TranscriptStream` signature distinct from `http.HistoryStream`, use non-`New*` helper names for `http.Handler` wrappers, and run `task lint` after every step.
- **SSE reconnect race or cursor drift (`HIGH`):** Background query refetches or `session_updated` advancing `last_event_seq` could drop or duplicate patches. *Mitigation:* Follow [solution.md](solution.md) cache ownership (`staleTime: Infinity`) and decoupled `lastEventSeqRef` rules strictly; verify with unit tests and live disconnect/reconnect browser tests.
- **CSP blocking Ant Design 6 styles or Vite bundle (`HIGH`):** Incorrect CSP directives or relative Vite `base` could break deep-route reloads or styling. *Mitigation:* Use exact `base: '/'` and CSP header from [solution.md](solution.md) and verify in a real browser on deep routes with console/network checks.
- **Test coverage drop below 88% or `task check` wall-time regression > 10% (`MEDIUM`):** New Go packages with low coverage or slow integration sleeps could fail `task check`. *Mitigation:* Write targeted unit tests alongside each package, use channel/event signals instead of sleeps in integration tests, and check coverage/timing before completion.
- **`web/node_modules/` affecting Go tooling (`LOW`):** Any `.go` file inside npm dependencies could confuse `go list ./...` or linters. *Mitigation:* Verify after `npm ci` that `find web/node_modules -name '*.go'` is empty and `task lint` / `task check` remain clean.

## Test Strategy

- **Go Unit Tests (`//go:build !integration`):** Exhaustive table/suite tests for transcript projection (all 21 event kinds, 24 `SubagentCall` fields, multi-patch emission, token omission), strict `server.web` config validation, `webmonitor` project grouping/live overlay/streaming, `controller/web` REST/SSE/CSP/405/404/SPA handling, `controller/http` delegation, and `api/operator/web_schema_test.go`.
- **Go Integration Tests (`//go:build integration`):** Real SQLite tests in `internal/repository/session` and real in-process dual-listener daemon tests in `internal/app` covering `SCN.01`, `SCN.03`, `SCN.05`, `SCN.06`, `SCN.07`, `SCN.09`.
- **Frontend Automated + Live Browser Verification:** Vitest tests for transcript folding/XSS/SSE patch reconciliation/auto-follow/reload state + headless browser verification against a live built `subfleet` daemon covering `SCN.01`-`SCN.10` (network isolation, CSP, zero external requests, responsive desktop/tablet/mobile viewports).
- **Independent Verification:** Independent behavioral verification against [prd.md](prd.md) and [solution.md](solution.md) scenarios followed by independent code-quality verification on the final integrated diff.

## Dependencies and Resourcing

- **Go modules:** No new Go dependencies required (uses existing `go.mod` toolchain and Go 1.27 stdlib `http.NewCrossOriginProtection`).
- **Node/npm (`web/`):** Uses existing Node 24 (`v24.21.0`) and `npm` (`12.0.2`). Installs the following packages in `web/package.json`:
  - Runtime: `react` (`>= 19.2.7`), `react-dom` (`>= 19.2.7`), `antd` (`^6`), `@ant-design/icons` (`^6`), `react-router` (`^8`), `@tanstack/react-query` (`^5`), `marked`, `dompurify`.
  - Dev: `vite` (`^8`), `@vitejs/plugin-react`, `typescript` (`^5`), `@types/react`, `@types/react-dom`, `@types/dompurify`, `openapi-typescript` (`^7`), `@biomejs/biome`, `vitest`, `@testing-library/react`, `@testing-library/jest-dom`, `jsdom`.

## Project Definition of Done

- All requirements `FRQ.01`-`FRQ.10`, `NRQ.01`-`NRQ.06`, and scenarios `SCN.01`-`SCN.10` satisfied and verified.
- `task generate`, `task fmt`, `task fix_dry_run`, `task lint`, and `task check` pass with combined Go coverage `>= 88%` and acceptable wall time.
- Built SPA assets committed in `internal/controller/web/dist/` and load cleanly offline under the configured CSP header.
- Documentation and feature artifacts updated: `docs/roadmap.md`, `docs/arch.md`, `docs/operation.md`, `README.md`, and `docs/specs/features/web-monitor/`.

## Assumptions

- Node 24 (`v24.21.0`) and `npm` (`12.0.2`) in the local environment have access to the npm registry to resolve `web/package.json` and generate `web/package-lock.json` during Step 5.
- [problem.md](problem.md), [terms.md](terms.md), [prd.md](prd.md), [solution.md](solution.md), and [mockup.html](mockup.html) are the authoritative baseline specifications and are updated immediately if implementation reveals any required adjustment.

## Open Questions

No open questions.

## Standards Deviations

No new deviations beyond the accepted debt explicitly documented in [solution.md](solution.md#overengineering-and-overspecification-considerations) (`watch.HistoryEvent` local converter, leaving `internal/repository/session/operator.go` untouched, concrete `*transcript.Projector` usage).

## References

- [solution.md](solution.md) - Technical solution for the web monitoring page.
- [prd.md](prd.md) - Approved functional/non-functional requirements and critical scenarios.
- [problem.md](problem.md) - Problem statement and boundaries.
- [terms.md](terms.md) - Feature terminology.
- [mockup.html](mockup.html) - Conceptual, technology-agnostic UI wireframe reference.
