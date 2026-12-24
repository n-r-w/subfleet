# Technical Solution: Web Page for Monitoring All Subagent Sessions

This document records the original Web Monitor design. The legacy `GET /api/v1/projects` and `GET /api/v1/projects/{projectKey}/sessions` routes below have been removed. See the [Web Workbench architecture](../../../arch.md) and the [current Operator API contract](../../../../api/operator/main.tsp) for the routes served today.

## Problem Statement

See [problem.md](problem.md) (`PRM.01`, `PRB.01`-`PRB.04`) and [prd.md](prd.md) (`FRQ.01`-`FRQ.10`, `NRQ.01`-`NRQ.06`, `SCN.01`-`SCN.10`).

Subfleet currently provides only a workspace-locked, read-only terminal monitor (`sfw`) and a loopback-only machine-readable Operator HTTP API. Operators need a browser-accessible monitoring page that lists all projects managed by the daemon, shows all active and historical subagent sessions for the selected project in near real time, renders readable default-collapsed transcripts, supports triggering daemon configuration reload, and runs in local-only mode by default or unauthenticated LAN mode by configuration without exposing MCP or hook endpoints to the local network.

## Proposed Solution

### Overview

Subfleet will serve an embedded static Single-Page Application (React 19, TypeScript, Ant Design 6, Vite 8, React Router 8 in library mode, TanStack Query 5, and safe client-side Markdown rendering via `marked` + `DOMPurify`) built on demand into gitignored assets under `internal/controller/web/dist/` and embedded into the Go binary via `//go:embed dist`. All backend JSON and SSE endpoints consumed by the SPA are specified in TypeSpec (`api/operator/main.tsp`) and generated with `oapi-codegen` (for Go) and `openapi-typescript` (for TypeScript). Transcript projection is extracted once in Go (`internal/usecase/transcript`) and shared between `sfw` and the Web UI so the frontend renders pre-projected entries without duplicating backend projection rules.

In default local-only mode, the Web UI and its API routes are served through the existing loopback daemon listener (`127.0.0.1:<server.port>`). When local-network access (or a distinct web listener address/port) is configured via `server.web`, the daemon starts a second, dedicated fail-closed TCP listener whose handler exposes **only** the Web UI static bundle, its monitoring JSON/SSE endpoints, and `POST /api/v1/reload`, leaving `/mcp`, `/api/v1/hooks/*`, and all other Operator API endpoints strictly on `127.0.0.1:<server.port>`.

### Key Architectural Choices and Trade-offs

#### 1. Frontend Stack and Embedded Delivery (`NRQ.03`)

- **Chosen stack (`web/`):**
  - **React 19 (`>= 19.2.7`) + TypeScript (`^5.x`)** for component rendering and type safety (pinned to `^5.x` to satisfy `openapi-typescript@^7`'s `typescript: ^5.x` peer dependency).
  - **Ant Design 6 (`antd@6`, `@ant-design/icons@6`)** for native React 19 UI components (`Layout`, `Collapse`, `Drawer`, `Tag`, `Badge`, `Input`, `Select`, `Alert`, `Button`, `Empty`, `Spin`, dark/light `ConfigProvider`).
  - **Vite 8 (`vite@^8`)** with `base: '/'` (never `'./'`, so reloads on deep routes `/projects/:projectKey/sessions/:sessionId` still load `/assets/*`) and `build.emptyOutDir: true` targeting `../internal/controller/web/dist/` to bundle all JS, CSS, and icon assets into self-contained static files with zero external CDN requests (`NRQ.03`) and no stale hashed bundles.
  - **React Router 8 (`react-router@^8`, library mode only)** for direct linkable URLs (`/projects/:projectKey/sessions/:sessionId`, `/sessions/:sessionId`) and browser history (`FRQ.09`).
  - **TanStack Query 5 (`@tanstack/react-query@^5`)** for project listing, paginated session listing (`useInfiniteQuery`), session detail caching, `POST /api/v1/reload` mutation state/duplicate-click guards, and cache invalidation on live SSE signals.
  - **`marked` + `DOMPurify`** for safe client-side Markdown rendering of subagent answers (`FRQ.04`), stripping scripts, event handlers, and unsafe URI schemes (`javascript:`, `data:`).
  - **`openapi-typescript`** (dev dependency) to generate `web/src/api/schema.gen.ts` directly from `api/operator/openapi.yaml`.
  - **`@biomejs/biome`** (dev dependency, `web/biome.json`) for TypeScript/TSX/CSS formatting and static linting (`npm run format` / `npm run lint`), wired into `task fmt` and `task lint` alongside `npm run typecheck`.
  - **`uPlot` excluded:** No time-series charts or metrics exist in approved requirements; adding a charting library now would be unused complexity.
- **Asset build workflow:**
  - Add `/web/node_modules/` and `/internal/controller/web/dist/` to `.gitignore`.
  - `task build-web` installs dependencies when absent (`npm ci --ignore-scripts --no-audit --no-fund`), generates `web/src/api/schema.gen.ts` from `api/operator/openapi.yaml`, runs `npm run typecheck`, and builds the production Vite bundle into `internal/controller/web/dist/`.
  - `task generate` runs `go generate ./...` (TypeSpec -> OpenAPI -> Go codegen + mocks) followed by `task build-web`.
  - Built assets in `internal/controller/web/dist/` are gitignored (keeping large minified bundles out of Git history) and embedded via `//go:embed dist` (avoiding `all:dist` so dotfiles are never embedded). `task build`, CI, and release workflows run `task build-web` before `go build`, while `task lint`, `task vet`, `task test`, `task itest`, and `task check` bootstrap `internal/controller/web/dist/` automatically when absent.
  - Node 24.11+ and `npm` are already required by `task generate` for TypeSpec (`api/operator/package.json`), so no new system runtime prerequisite is introduced.

#### 2. Network Binding and Fail-Closed LAN Isolation (`FRQ.08`, `NRQ.01`, `NRQ.06`)

- **Chosen approach:** Keep the primary daemon listener (`server.host: 127.0.0.1`, `server.port: 7337`) permanently bound to loopback (`127.0.0.1`). Add an optional `server.web` YAML block; when a separate bind address (such as `0.0.0.0`, `::`, a LAN IP, or `::1`) or distinct port is configured, start a second dedicated `*net.TCPListener` and `*http.Server` whose handler mounts **only** the Web UI API (`GET /api/v1/projects`, `GET /api/v1/projects/{projectKey}/sessions`, `GET /api/v1/sessions/{id}`, `GET /api/v1/web/stream`, `POST /api/v1/reload`) and SPA static/fallback routes.
- **Alternative considered:** Rebinding the single daemon listener to `0.0.0.0:7337` and gating `/mcp` and `/api/v1/hooks/*` with `r.RemoteAddr` loopback middleware.
- **Why chosen:**
  - **Fail-closed by construction (`NRQ.01`):** `/mcp`, `/api/v1/hooks/*`, and unrelated Operator API endpoints are never mounted on the dedicated web listener and cannot become LAN-reachable through a future routing oversight.
  - **Zero regression to local tooling (`NRQ.06`):** `127.0.0.1:7337`, its existing `Host`/`Origin` admission boundary, `sfw`, `subfleet mcp`, and `subfleet hook` keep identical behavior in both modes.
  - **Zero extra port or config in default local-only mode (`FRQ.08`):** Omitting `server.web` serves the Web UI directly on `http://127.0.0.1:7337/`.

#### 3. Server-Side Shared Transcript Projection (`FRQ.04`, `NRQ.02`)

- **Chosen approach:** Extract pure transcript projection (`history.go`, `subagent.go`, `workflow.go`, `tool_arguments.go`) out of `internal/usecase/watch` into a shared usecase package `internal/usecase/transcript` operating on `internal/domain/session.HistoryEvent`, and serve pre-projected JSON `TranscriptEntry` records and atomic multi-patch SSE updates over the Web Monitoring API.
- **Alternative considered:** Streaming raw `HistoryEvent` records to the browser and re-implementing tool call/result pairing, workflow suppression, interrupted-turn settlement, subagent role learning, and `orchestrator_token` omission in TypeScript.
- **Why chosen:** Eliminates duplicating ~600 lines of subtle stateful projection logic across Go and TypeScript, guarantees lossless transcript parity between `sfw` and the Web UI, and keeps projection logic covered by Go unit tests.

### Configuration Design (`internal/domain/config`, `internal/config`, `internal/usecase/daemon`)

Extend `server` in `config.yaml` with an optional `web` block:

```yaml
server:
  host: 127.0.0.1
  port: 7337
  web:
    host: 0.0.0.0 # Optional. Default "" (local-only on primary 127.0.0.1:<server.port>).
    port: 7338    # Optional. Defaults to 7338 (env.DefaultWebPort) when a dedicated listener is needed.
```

- **Domain model (`internal/domain/config/config.go`):** Add `Web WebConfig` to `Config`:
  - `Host string` (empty or canonical IP literal).
  - `Port mo.Option[int]` (`None` => default port; `Some(0)` => OS-assigned ephemeral port for tests; `Some(p)` => explicit port).
  - Add `DefaultWebPort = 7338` in `internal/config/env`.
  - Update existing non-empty `config.Config{...}` struct literals across production and test files (including `//go:build integration` tests) for `exhaustruct_v5`.
- **Strict YAML parsing, listener resolution, and validation (`internal/config/service.go`, `internal/app/service.go`):**
  - Reject unknown keys inside `server.web`, `server.web: null` or non-mapping values, and non-integer `server.web.port` (including `null`, strings, floats).
  - If `server.web` is omitted: `Host = ""`, `Port = mo.None[int]()`.
  - If `server.web.host` is non-empty: parse via `netip.ParseAddr`, reject IPv6 zone IDs (`addr.Zone() != ""`), normalize IPv4-mapped IPv6 addresses via `addr.Unmap()` and store canonical `addr.Unmap().String()` in `WebConfig.Host` (so `::ffff:127.0.0.1` / `::ffff:0.0.0.0` normalize to `"127.0.0.1"` / `"0.0.0.0"` for `IsLoopback()` / `IsUnspecified()` and primary-listener reuse), and reject hostnames or malformed strings.
  - If `server.web.port` is present: must be a YAML integer in `[0, 65535]`.
  - **Primary listener reuse rule:** Unpack `port, hasPort := web.Port.Get()` (never `MustGet()`, because `config.Load` also runs during live `POST /api/v1/reload`). Reuse the primary `127.0.0.1:<server.port>` listener **only** when `(web.Host == "" || web.Host == "127.0.0.1") && (!hasPort || (server.Port != 0 && port == server.Port))`. When `server.port: 0` and `server.web.port: 0` is explicitly set, a dedicated ephemeral loopback listener is allocated.
  - **Dedicated web listener rule:** For any other `web.Host` (including `0.0.0.0`, `::`, a LAN IP, `::1`, or another loopback IP like `127.0.0.2`) or any distinct explicit `web.Port`:
    - Default omitted `web.Port` to `DefaultWebPort` (`7338`), and default omitted `web.Host` (when only a distinct `web.Port` is set) to `"127.0.0.1"`.
    - Select the TCP listener network from the normalized `netip.Addr`: `"tcp4"` for IPv4 addresses, `"tcp"` for the IPv6 wildcard `"::"` (enabling dual-stack IPv4+IPv6 LAN acceptance on Linux where `"tcp6"` sets `IPV6_V6ONLY=1`), and `"tcp6"` for explicit non-wildcard IPv6 addresses.
    - If `addr.IsUnspecified()` (`0.0.0.0` or `::`) and `effectivePort == server.Port && server.Port != 0`, fail validation with an explicit port-collision error.
  - **Web mode classification:** `web_mode = "local"` whenever `web.Host == "" || normalizedAddr.IsLoopback()`, else `"lan"`.
  - **Admission on dedicated listener:**
    - When `web_mode == "local"` on a dedicated loopback listener (e.g., `127.0.0.1:7338` or `[::1]:7338`), apply loopback `Host`/`Origin` authority checks matching `http.Service`, properly parsing bracketed IPv6 hosts (e.g., `[::1]` on port 80 and `[::1]:7338`) via `netip.ParseAddr`.
    - When `web_mode == "lan"`, wrap the dedicated web handler with Go 1.27's standard library `http.NewCrossOriginProtection().Handler(...)` (protecting non-safe methods such as `POST /api/v1/reload` against cross-site browser requests while accepting normal LAN `Host` headers).
- **Hot reload (`internal/usecase/daemon/service.go`):** Record `web config.WebConfig` in `startupSettings` and preserve `cfg.Web = s.fixed.web` on reload (matching `cfg.Port` and `cfg.StateDir`; listener address changes apply on daemon restart).
- **Startup reporting (`internal/app/service.go`, `cmd/subfleet/serve.go`):** Expose `WebAddr() string` and `WebMode() string` (`"local"` or `"lan"`) on `app.Service` and log `"web_mode"` and `"web_addr"` in `"subfleet listening"` (`FRQ.08`), keeping `"address", daemon.Addr()` as the **first** slog attribute so existing readiness parsers (`tests/internal/harness/built_process.go:101`) continue matching unchanged.

### TypeSpec Contract and Code Generation (`api/operator/`)

All new JSON and streaming endpoints are specified in `api/operator/main.tsp` (emitting the single `api/operator/openapi.yaml`):

| Method & Path | Operation ID | Tags | Contract Summary |
|---|---|---|---|
| `GET /api/v1/projects` | `GetProjects` | `web` | Returns `200 { web_mode: "local" \| "lan", web_addr: string, projects: ProjectSummary[] }` or `400`/`500 ErrorDetail`. Each `ProjectSummary` contains `{ key, name, path, kind: "git" \| "dir", total_count, active_count, error_count, fault_count, latest_activity_at }`, ordered active-first, then newest activity, with `key ASC` tie-breaker. `web_mode` and `web_addr` are populated by `internal/controller/web` from listener settings passed at wiring time (keeping `usecase/webmonitor` transport-agnostic). |
| `GET /api/v1/projects/{projectKey}/sessions` | `GetProjectSessions` | `web` | Query params: `?status`, `?role`, `?q`, `?limit` (`1..200`, default `50`), `?offset` (`>= 0`, default `0`). Returns `200 { project: ProjectSummary, summary: { total, active, errored, faulted }, available_roles: string[], sessions: WebSessionSummary[], total_matching: int64, has_more: boolean }`, or `400`/`404`/`500 ErrorDetail`. `available_roles` is computed across the unfiltered selected project (`SCN.03`). |
| `GET /api/v1/sessions/{id}` | `GetSessionDetail` | `web` | Returns `200 { project_key: string, session: WebSessionDetail, last_event_seq: int64, entries: TranscriptEntry[], subagent_roles: Record<string> }`, or `400`/`404`/`500 ErrorDetail`. |
| `GET /api/v1/web/stream` | `GetWebStream` | `web`, `streaming` | Unified per-tab SSE endpoint (`Accept: text/event-stream`, optional `?session=`, `?after_seq=` >= 0, `Last-Event-ID` header). Returns `200 text/event-stream` or `400`/`406`/`500 ErrorDetail`. Streams JSON SSE events: `fleet_changed`, `session_updated`, `session_missing`, and atomic `transcript_patches`, plus `: keepalive` comments every 15s. |
| `POST /api/v1/reload` *(existing)* | `PostReload` | `reload` | Add `@tag("reload")` to existing `op reload()` in `api/operator/main.tsp` (`200 ReloadResult { applied, warning? }`, `400 ErrorDetail`, `503 ErrorDetail`). Reused directly by the SPA. |

**Code generation layout (`api/operator/generate.go`):**
All OpenAPI Go generation commands run sequentially inside `api/operator/generate.go` immediately after `tsp compile .` (guaranteeing deterministic execution order):
1. `api/operator/types.codegen.yaml` -> `api/operator/types.gen.go` (`models: true`, `skip-prune: true`).
2. `api/operator/client.codegen.yaml` -> `api/operator/client.gen.go`.
3. `api/operator/server.codegen.yaml` -> `api/operator/server.gen.go` (`exclude-tags: [streaming, web]`, keeping `http.Service` focused on existing Operator + Hook + Reload routes).
4. `api/operator/webapi/server.codegen.yaml` -> `output: webapi/server.gen.go` (resolved relative to `api/operator/` CWD), `package: webapi`, `models: true`, `strict-server: true`, `std-http-server: true`, `include-tags: [web, reload]`, `exclude-tags: [streaming]` (without `skip-prune`, so `[web, reload]` models are self-contained in `package webapi`).
5. **TypeSpec keywords, enum naming, and empty-string JSON parity:** Backtick-escape TypeSpec reserved keywords (for example, `` `op`: `` in `TranscriptPatch` and `TranscriptSubagentCall`, matching existing `` `model` `` in `main.tsp`). Declare every new closed string set (including `web_mode`, project `kind`, patch `op`, entry/tool/subagent kinds, status/outcome) as a named TypeSpec `enum` annotated with `@extension("x-enum-varnames", #[...])` using distinct prefixes so no package-level constant names collide in `api/operator/types.gen.go`. Model `TranscriptEntry.event_kind` as `string` so `UnknownEvent` can carry unrecognized event kinds. Annotate optional explicit-empty string fields (`WebSessionDetail.response`, `TranscriptSubagentWaitResult.response`) with `@extension("x-omitempty", false)` and `@extension("x-omitzero", true)` (matching `HistoryPayload`) so REST (`oapi-codegen/runtime` `encoding/json` v1) and SSE (`encoding/json/v2`) both preserve `mo.Some("")`.
6. **SSE frame schemas:** Define SSE envelope models (`WebStreamFleetChanged`, `WebStreamSessionMissing`, `WebStreamTranscriptPatches`, `TranscriptPatch`) in `api/operator/main.tsp` so `openapi.yaml` and `openapi-typescript` expose typed client definitions; in `internal/controller/web`, define minimal JSON SSE frame structs wrapping `webapi.TranscriptEntry` and `webapi.WebSessionDetail`. Validate SSE schema conformance against `//go:embed openapi.yaml` in `api/operator/web_schema_test.go` (parallel to `api/operator/history_schema_test.go`), keeping JSON serialization tests in `internal/controller/web`.
7. `web/src/api/schema.gen.ts`: generated from `api/operator/openapi.yaml` via `openapi-typescript` inside `task build-web`.

### Module Boundaries and Dependency Direction

All packages adhere to Clean Architecture, consumer-owned interfaces (`ifaceguard` `requireassertionsstrict: true` compliant), and zero import cycles:

```mermaid
flowchart LR
    app["internal/app"]
    httpc["internal/controller/http"]
    webc["internal/controller/web"]
    webuc["internal/usecase/webmonitor"]
    watchuc["internal/usecase/watch"]
    trans["internal/usecase/transcript"]
    sessuc["internal/usecase/session"]
    daemonuc["internal/usecase/daemon"]
    sessrepo["internal/repository/session"]
    dom["internal/domain/{config,driver,session,workflow}"]
    apiop["api/operator"]
    apiweb["api/operator/webapi"]

    app --> httpc
    app --> webc
    app --> webuc
    app --> sessuc
    app --> daemonuc
    app --> sessrepo

    httpc --> apiop
    httpc --> dom
    webc --> apiweb
    webc --> dom
    webuc --> webc
    webuc --> trans
    webuc --> dom
    watchuc --> trans
    trans --> dom
    daemonuc --> httpc
    daemonuc --> webc
    sessuc --> webuc
    sessrepo --> webuc
    sessrepo --> dom
```

1. **`internal/usecase/transcript` (new shared pure projection package):**
   - Extracted from `internal/usecase/watch/{history,subagent,workflow,tool_arguments}.go`.
   - Depends only on `internal/domain/session`, `internal/domain/workflow`, `github.com/samber/mo`, and Go stdlib (no TUI, HTTP, or SQLite imports).
   - Used directly as a concrete in-memory projector (`*transcript.Projector`, zero-value usable) by both `internal/usecase/watch` and `internal/usecase/webmonitor`.
   - Preserves **all 24 fields** of `viewdata.SubagentCall` (`Op`, `State`, `TargetRole`, `TargetSessionID`, `SessionIDs`, `CWD`, `Description`, `Prompt`, `Message`, `Mode`, `TimeoutSeconds`, `RawResult`, `ErrorText`, `ListParsed`, `StartedID`, `WaitParsed`, `WaitTimeout`, `StatusParsed`, `StopOutcome`, `WaitResults`, `Sessions`, `InitSubagents`, `ListItems`, `AvailableWorkflows`) and `SubagentRoles() map[string]string` learned from `subagent_start`/`subagent_status` tool results.
   - Carries explicit semantic kinds/sub-kinds and metadata on `transcript.Entry` (`Prompt`, `Answer`, `Thinking`, `Tool`, `Subagent`, `Workflow`, `Diagnostic`, `SessionStarted`, `SessionSuspended`, `TurnFailed`, `TurnFinishedOther`, `InterruptDiagnostic`, `LifecycleFailure`, `UnknownEvent`, plus `Index`, `Hidden`, `TurnNumber`, `CreatedAt`, `Settlement`, `EventKind`, `Outcome`, `ToolName`, `ToolState`, `Text`, `Detail`, `ToolArgs`) so `watch` formats exact TUI headings losslessly (`NRQ.06`) and the Web UI distinguishes thinking, diagnostics, and lifecycle rows cleanly (`FRQ.04`, `FRQ.05`).
   - `Projector.Apply(ev session.HistoryEvent) ApplyResult` returns `{Patches []Patch, RolesChanged bool}` and maintains `Revision()` and `ReflowRevision()` (including bumps when `recordSubagentRoles` learns a new role). A single event may emit zero, one, or multiple patches (`EventWorkflow` hides paired `ToolEntry` + appends `WorkflowEntry`; `EventTurnFinished(OutcomeStopped)` appends unobserved answer + updates `PromptEntry.Settlement` + appends interrupt diagnostic). Orphan `OutputToolResult` records suppressed by `suppressMatchingTool` emit one `PatchAppend` with final `Hidden: true`.
   - Unconditionally strips `"orchestrator_token"` recursively from all structured tool `Args` on both `OutputToolCall` and `OutputToolResult` (matched or orphan), eliminating the conditional `hideToken` flag (rewording comments copied from `internal/usecase/watch/tool_arguments.go:15,57` to clarify this is solely UI display noise reduction, not security). In `applySubagentResult`, leave `RawResult = ""` for `SubagentOpInit` (and omit `raw_result` for `init` in `controller/web`) purely for UI display cleanliness so opaque `orchestrator_token` strings do not clutter rendered `init` cards (`NRQ.02`, zero impact on `sfw`, which ignores `RawResult` on `init`).
   - `internal/usecase/watch` delegates projection to `*transcript.Projector` (retaining a small local converter from `watch.HistoryEvent` to `domain/session.HistoryEvent` as accepted minimal-diff debt to avoid modifying `internal/infra/operatorclient`) and maps semantic entries to `viewdata.Entry`.
2. **`internal/controller/web` (new Web UI & Web API HTTP controller):**
   - Defines consumer interfaces `MonitorUsecase`, `ReloadUsecase`, and `TranscriptStream` (with a method signature distinct from `http.HistoryStream` to prevent cross-package `ifaceguard` `IFG003`) plus controller contract types in `internal/controller/web/interfaces.go` (zero imports of `internal/usecase/*`). Use AST mode (`-source=interfaces.go`) on `//go:generate mockgen` so `go generate ./...` succeeds during initial bootstrap before `dist/` is built.
   - Receives `webMode` and `webAddr` at `web.New(...)` from `internal/app` (returning concrete `*Service`; any `http.Handler`-returning wrapper helper uses a non-`New*` name to satisfy `ifaceguard` `IFG005`).
   - Implements `http.Handler` (`var _ http.Handler = (*Service)(nil)`) and generated `webapi.StrictServerInterface` (`var _ webapi.StrictServerInterface = (*Service)(nil)`), wiring `ErrorHandlerFunc` on `webapi.HandlerWithOptions` (for JSON `400 ErrorDetail` on query binding errors), validating `url.ParseQuery(r.URL.RawQuery)` before `apiMux` (catching malformed query syntax ignored by `r.URL.Query()`), explicitly validating query bounds (`limit` `1..200`, `offset >= 0`, `after_seq >= 0`, `status` enum), and initializing all required slice/map response fields (`projects`, `available_roles`, `sessions`, `entries`, `subagent_roles`, and non-optional nested arrays) to non-nil empty slices/maps so `oapi-codegen/runtime`'s `encoding/json` v1 encoder emits `[]`/`{}` instead of `null`.
   - **Split API mux vs static/SPA dispatch (preserving exact HTTP `405`):**
     - Registers `webapi.HandlerWithOptions` and `GET /api/v1/web/stream` (handling `HEAD /api/v1/web/stream` by returning `200` + SSE headers immediately without opening a live stream) on an internal `apiMux` with **no** `/` catch-all.
     - In `web.Service.ServeHTTP(w, r)`: sets security/CSP headers, normalizes `cleanPath := path.Clean("/" + r.URL.Path)` for prefix matching and `embed.FS` lookup, then:
       - If `cleanPath == "/api" || strings.HasPrefix(cleanPath, "/api/")`: sets `Cache-Control: no-store`, validates raw query syntax, and delegates original `r` to `s.apiMux.ServeHTTP(w, r)` (preserving exact `405 Method Not Allowed` with `Allow` header on wrong methods such as `GET /api/v1/reload` or `POST /api/v1/projects`, and `404`/redirect on `/api` or unknown `/api/...` paths).
       - If `cleanPath == "/mcp"` or `strings.HasPrefix(cleanPath, "/mcp/")` or `cleanPath == "/health"` or `strings.HasPrefix(cleanPath, "/health/")`: returns `404 Not Found`.
       - Otherwise handles embedded `dist/` (`//go:embed dist`): rejects non-`GET`/`HEAD` first with `405` (`Allow: GET, HEAD`); routes `cleanPath == "/" || cleanPath == "/index.html"` directly to `serveIndex` (`Cache-Control: no-cache` + `http.ServeContent` backed by `bytes.NewReader(indexBytes)`); for any other matching file where `!info.IsDir()`, serves static bytes via `http.ServeContent` on the `embed.FS` file (never `http.ServeFileFS`, avoiding `301` redirects; `Cache-Control: public, max-age=31536000, immutable` on `/assets/*`); returns `404` for missing or directory `/assets` paths; and falls back to `serveIndex` for SPA client-side routes.
   - Used identically on loopback delegation, dedicated `"local"` listener (wrapped with loopback `Host`/`Origin` authority checks), and dedicated `"lan"` listener (wrapped with `http.NewCrossOriginProtection().Handler(s)`).
3. **`internal/usecase/webmonitor` (new monitoring use case):**
   - Implements `webcontroller.MonitorUsecase` (`var _ webcontroller.MonitorUsecase = (*Service)(nil)`) and `webcontroller.TranscriptStream` (`var _ webcontroller.TranscriptStream = (*transcriptStream)(nil)`).
   - Defines consumer interfaces `SessionQueryRepository`, `SessionSource` (`InspectLiveSessions`, `SubscribeChanges`, `SubscribeHistory`; asserted via `var _ webmonitor.SessionSource = (*Service)(nil)` in `internal/usecase/session/service.go`), and `LaunchReader` in `internal/usecase/webmonitor/interfaces.go`.
   - Resolves opaque `projectKey` via `ListProjects` (returning `ErrUnknownProject` -> `404`), passes active `FaultOverride` entries into SQL queries, applies the exact `operator/service.go` live overlay (`Status = fault.Status`, `Outcome = fault.Outcome` only when committed `Outcome.IsNone()`, keeping committed `Failure` distinct from `WriteFault`), bounds `GetSessionDetail` event reads at `upper = record.View.LastSeq` for snapshot consistency, applies the `project_key ASC` tie-breaker in Go, and drives `TranscriptStream`.
4. **`internal/usecase/daemon` and `internal/domain/config.ErrReloadClosed`:**
   - Move `ErrReloadClosed` from `internal/controller/http` to `internal/domain/config` (updating its 3 existing callers: `http/reload.go`, `daemon/service.go`, `daemon/service_test.go`) so both `http.PostReload` and `web.PostReload` map daemon shutdown during reload to `503 Service Unavailable` and invalid config to `400 Bad Request` without cross-controller imports.
   - Add `var _ webcontroller.ReloadUsecase = (*Service)(nil)` on `daemon.Service`.
5. **`internal/controller/http` (zero duplicated web routes, preserved `PathValue` and `405`):**
   - Accepts `web http.Handler` in `http.New(...)` (defaulting `nil` to `http.NotFoundHandler()`, updating `app/service.go` and 6 test callers).
   - Keeps `s.mux` registering **only** `/mcp` and existing Operator/Hook/Reload routes.
   - In `http.Service.ServeHTTP(w, r)`, after existing `Host`/`Origin` validation:
     - Calls `_, pattern := s.mux.Handler(r)`.
     - If `pattern != ""`: runs existing `validateQuery` on the 5 legacy Operator patterns and dispatches via **`s.mux.ServeHTTP(w, r)`** (preserving `r.PathValue("id")` on `GET /api/v1/sessions/{id}/events`).
     - If `pattern == ""`: probes `s.mux.Handler` on a shallow copy of `*r` for both `GET` and `POST` (all method-specific routes on `s.mux`); when neither matches, delegates **all** methods to `s.web.ServeHTTP(w, r)` so loopback and dedicated listeners return identical `200`/`404`/`405` + `Allow` headers on web API and SPA routes (including `POST /api/v1/projects`, `DELETE /api/v1/sessions/sf-1`, `POST /`).
     - Otherwise dispatches via **`s.mux.ServeHTTP(w, r)`** so legacy `405 Method Not Allowed` (`Allow` header on `GET /api/v1/hooks/*`, `GET /api/v1/reload`) and `404` behavior stay unchanged (`NRQ.06`).
6. **`internal/app`:**
   - Wires `webmonitor.New(...)` and `webcontroller.New(...)` (passing resolved `webMode` and `webAddr`).
   - When `cfg.Web` requires a dedicated listener: binds `webListener` (`tcp4`/`tcp`/`tcp6` per normalized address), ensures every error path in `app.New` after binding closes `webListener`, wraps `web` with loopback authority checks (`local`) or `http.NewCrossOriginProtection()` (`lan`), and wraps it in `newHTTPRuntime(...)` (which already protects `POST /api/v1/reload` on shutdown).
   - In `app.Serve(ctx)`: monitors both `served` and `webServed` so an unexpected exit on either listener triggers shutdown of both, joins `primaryServeErr` and `webServeErr` before the `daemonShuttingDown` warning log and in `finalErr`, and shuts down both `httpRuntime` instances concurrently so both fit within the 5-second `shutdownTimeout` budget.

### Project Identification, Grouping, and Per-Project Pagination (`FRQ.01`-`FRQ.03`, `NRQ.05`)

#### Canonical Project Resolution

Every session belongs to one project determined by its **root session** (the session itself when its orchestrator has `parent_session_id IS NULL`, or the top-level ancestor reached by walking `sessions.orchestrator_id -> orchestrators.parent_session_id`):

- Compute normalized pair:
  - `project_git_dir = COALESCE(root.git_common_dir, '')`
  - `project_dir = CASE WHEN COALESCE(root.git_common_dir, '') != '' THEN '' ELSE root.physical_cwd END`
- If `project_git_dir != ""`: identity is `("git", project_git_dir)`.
  - `name`: `filepath.Base(filepath.Dir(project_git_dir))` when `filepath.Base(project_git_dir) == ".git"`, else `filepath.Base(project_git_dir)`.
  - `path`: `filepath.Dir(project_git_dir)` for standard `.git`, else `project_git_dir`.
- Otherwise: identity is `("dir", project_dir)`.
  - `name`: `filepath.Base(project_dir)`.
  - `path`: `project_dir`.
- **Deterministic URL-safe key:** `p_` + first 16 lowercase hex chars of `SHA-256("git:" + project_git_dir)` or `SHA-256("dir:" + project_dir)`.
- **Grouping guarantees and known trade-off:**
  - Subdirectories and secondary Git worktrees of one repository collapse to `(project_git_dir, '')` and produce one single project row.
  - Nested delegated child sessions launched from a parent session in Project A stay under Project A even if the child's own `cwd` is outside Project A.
  - An external orchestrator in a parent directory (e.g., `~/dev`) launching separate top-level sessions in `~/dev/repoA` and `~/dev/repoB` produces two separate projects (`repoA` and `repoB`). (Accepted trade-off: if an external orchestrator in `/repoA` launches a top-level session directly with `cwd=/tmp/scratch`, root-session grouping places that session under `/tmp/scratch` rather than `/repoA`.)

#### SQLite Queries (`internal/repository/session/webmonitor.go`, `webmonitor_queries.go`)

No SQLite schema migration is needed. All queries share one cycle-safe recursive root-session CTE using primary-key joins (`sessions.id`, `orchestrators.id`) and explicit cycle-terminal selection (`WHERE o.parent_session_id IS NULL OR instr(c.visited, ',' || o.parent_session_id || ',') > 0`), projecting `(project_git_dir, project_dir, root_orchestrator_id)` alongside each session's direct `orchestrator_id` and `parent_session_id` (via `orchestrators.parent_session_id`):

- **SQL-level live write-fault overrides:** Both `ListProjects` and `ListProjectSessions` accept `faults []webmonitor.FaultOverride` (`SessionID`, `ExpectedLastSeq`, `Status`) extracted from `session.Service.InspectLiveSessions()` (empty in the common case). When `len(faults) > 0`, bind a `VALUES` CTE (`WITH fault_overrides(session_id, expected_seq, status) AS (VALUES (?, ?, ?), ...)`) joined via `LEFT JOIN` to compute `has_write_fault` and `effective_status` once, keeping project counters, `?status` filters, active-first ordering, `total_matching`, `total_groups`, and `LIMIT/OFFSET` pagination consistent without repeating dynamic `CASE WHEN` chains.
- **Consistent root-orchestrator pagination, filtering, transaction snapshot, and NULL ordering:**
  - `ListProjects` groups strictly by `(project_git_dir, project_dir)` and computes `latest_activity_ms = MAX(COALESCE(s.last_turn_at_ms, s.updated_at_ms))`. Go (`usecase/webmonitor`) sorts by `(active_count > 0) DESC, latest_activity_ms DESC, project_key ASC`.
  - `ListProjectSessions` runs inside one read-only SQLite transaction (`s.db.Reader.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelDefault, ReadOnly: true})`) so `project` counters, `summary`, unfiltered `available_roles`, exact `total_matching` and `total_groups` (`COUNT(DISTINCT rt.root_orchestrator_id)`), and paginated root-orchestrator trees reflect a single consistent snapshot (using a distinct `roots` CTE alias `rt` to avoid colliding with `currentResult`'s `turn_results r` alias).
  - Pagination (`limit`, `offset`) operates over distinct matching `root_orchestrator_id` groups ordered active-first then newest activity (`MAX(CASE WHEN effective_status IN active THEN 1 ELSE 0 END) DESC, MAX(COALESCE(s.last_turn_at_ms, s.updated_at_ms)) DESC, MAX(s.updated_at_ms) DESC, MAX(s.rowid) DESC, rt.root_orchestrator_id DESC`), fetching all sessions belonging to the paged groups so a root orchestrator's session tree is never split across pages. When filters (`?status`, `?role`, `?q`) are active, unmatched non-ancestor sessions are pruned while keeping unmatched ancestor sessions marked `context_only: true` so the parent-child tree path to every matching session remains intact. (Pre-existing `internal/repository/session/operator.go` is intentionally left untouched as accepted debt so `sfw` behavior stays unchanged per `NRQ.06`.)
- **Escaped case-insensitive text search (`FRQ.03`):** `?q` is lowercased in Go, escapes `\` before `%` and `_`, and matches `LOWER(col) LIKE ? ESCAPE '\'` across `s.id`, `s.local_session_id`, `s.agent`, `s.initiator`, `s.description`, `s.cwd`, and `s.physical_cwd` (noting SQLite's built-in `LOWER()` performs ASCII case-folding).
- **`GetWebSession(ctx, sessionID)`:** Seeds the root-session CTE with `WHERE s.id = ?` (avoiding full-table scans) and returns one session record together with its normalized root `(project_git_dir, project_dir)`.
- **`ReadWebEventPage(ctx, id, after, upper, limit)`:** Distinct repository method name avoiding collision with `operator.SessionQueryRepository.ReadEventPage`, sharing the internal SQL event-page helper in `internal/repository/session`. Compile-time assertion `var _ webmonitor.SessionQueryRepository = (*Service)(nil)` lives in `internal/repository/session/service.go`.

### Unified Per-Tab SSE Stream and Frontend State Sync (`FRQ.04`-`FRQ.10`)

Each browser tab opens **one** `EventSource` to `GET /api/v1/web/stream` (staying well below the HTTP/1.1 6-connection-per-origin limit and providing a single connection-health signal):

1. **Immediate header flush (`SCN.09`):** Immediately after writing `200` `text/event-stream` headers and before entering the event loop, the handler flushes headers (`flush(ctx, nil)` / initial `: connected\n\n`) so `EventSource.onopen` fires immediately on connect/reconnect rather than waiting up to `15s` for the first keepalive.
2. **Persistent throttle state for fleet/session changes and watched-session updates (`SubscribeChanges()`):**
   - `session.Service.SubscribeChanges()` is a one-shot channel closed on every output chunk and write fault. Because `web.Service` drives `TranscriptStream.Next(ctx)` with per-call `15s` keepalive deadlines and concurrent `SubscribeHistory(id)` wakeups, `transcriptStream` stores `changes <-chan struct{}`, `throttlePending bool`, `throttleTimer *time.Timer`, and a `pending []StreamEvent` queue as persistent fields (stopping `throttleTimer` in `Close()`):
     - When `s.changes` closes: set `s.throttlePending = true`, `s.changes = nil` (avoiding busy-looping on a closed channel), and arm `s.throttleTimer` (`150ms`) once. Intervening `SubscribeHistory` wakes and `15s` keepalive timeouts return without clearing `s.throttlePending` or stopping `s.throttleTimer`.
     - When `s.throttleTimer.C` fires: set `s.throttlePending = false`, re-call `s.changes = s.source.SubscribeChanges()` **before** reading state, enqueue `fleet_changed` (`data: {"rev": N}`, **without** SSE `id:`), and when the watched session's normalized wire summary changed (compared via normalized struct or canonical JSON `bytes.Equal`, never raw `==` on `state.FailureError`) also enqueue `session_updated` (`data: WebSessionDetail`, **without** SSE `id:`) into `s.pending`, draining `s.pending` on subsequent `Next` calls.
   - When `?session=<id>` is attached, initialize `lastSummary = nil` on connect and drain catch-up `transcript_patches` (`> cursor`) **before** emitting the initial `session_updated` frame (syncing post-restart status/fault changes without racing ahead of catch-up patches).
3. **Selected session atomic transcript patches (`?session=<id>&after_seq=<N>`):**
   - Frontend attaches `?session=<id>&after_seq=<N>` only after `GET /api/v1/sessions/{id}` succeeds (omitting unset query params on all requests).
   - If `?session=<id>` is unknown on `/api/v1/web/stream`, the server returns HTTP `200` (`text/event-stream`), emits `event: session_missing` (`data: {"session_id": "..."}`, **without** SSE `id:`), and keeps `fleet_changed` streaming (`SCN.08`).
   - For a valid session, the server replays durable events `1..cursor` silently through `transcript.Projector` (where `cursor` is `Last-Event-ID` when present, else `after_seq`), immediately streams any events `> cursor` committed between GET and SSE attach, emits the initial `session_updated` frame, and then waits on `SubscribeHistory(id)` + `s.changes` / `s.throttleTimer`.
   - Each committed `HistoryEvent` emits **one atomic SSE frame** (the **only** event type that emits SSE `id:` so browser `Last-Event-ID` is never polluted):
     - `id: <seq>`
     - `event: transcript_patches`
     - `data: {"seq": <seq>, "patches": [{"op": "append"|"update", "entry": TranscriptEntry}, ...], "subagent_roles"?: {...}}`
   - Keepalive comment `: keepalive\n\n` every `15s`; per-flush write deadline `2s`; immediate termination when the `admission` base context cancels during daemon shutdown.
4. **Client-side idempotent patching, TanStack Query cache ownership, cursor decoupling, and reconnect (`FRQ.05`, `FRQ.06`, `FRQ.10`, `SCN.08`, `SCN.09`):**
   - Configure `["sessionDetail", sessionId]` with `staleTime: Infinity`, `refetchOnWindowFocus: false`, and `refetchOnReconnect: false` so background TanStack Query refetches cannot race with and overwrite live SSE `transcript_patches` (`SCN.05`). Once loaded, SSE (`transcript_patches` + `session_updated`) is the sole live updater; explicit refetch occurs only when recovering from an initial query error state, and any incoming `GET` snapshot whose `last_event_seq` is lower than the currently cached `last_event_seq` for the same session is ignored.
   - Session detail cache stores entries indexed by stable `entry.index` (keeping `hidden: boolean` entries in the map and filtering `!entry.hidden` when rendering), `last_event_seq`, and `subagent_roles`.
   - **Strict cursor decoupling and cross-session ref sync:** Initialize `cached.last_event_seq` (and a mutable `lastEventSeqRef` used for reconnects, never placed in the `EventSource` `useEffect` dependency array) solely from `GET /api/v1/sessions/{id}.last_event_seq` and advance it solely on `transcript_patches` (`frame.seq`). Whenever `sessionId` changes (including switching back to a previously cached session), reset `lastEventSeqRef.current = cached.last_event_seq` before opening `EventSource`. On `session_updated`, update **only** `cached.session` and never overwrite `cached.last_event_seq` or `lastEventSeqRef` (preventing premature cursor advancement from dropping in-flight `transcript_patches`).
   - On `transcript_patches`: drop any frame with `frame.seq <= cached.last_event_seq`, upsert every patch by `patch.entry.index`, merge `subagent_roles`, and advance `last_event_seq = frame.seq` and `lastEventSeqRef.current = frame.seq`.
   - On `session_missing`: transition the session detail view into its not-found/unavailable state and detach `?session=` from the stream on subsequent reconnects while keeping the project list live (`SCN.08`).
   - On `EventSource.onerror`: flip live status pill to `Disconnected`, set `wasDisconnectedRef.current = true`, and show a non-destructive reconnecting `Alert` while keeping cached UI data visible; if `EventSource` enters `readyState === CLOSED` (for example, transient `500`), schedule a bounded backoff reconnect that opens a fresh `EventSource` using `after_seq=${lastEventSeqRef.current}`.
   - On `EventSource.onopen`: clear the disconnect banner; only when `wasDisconnectedRef.current` was true, reset it, invalidate `["projects"]` and `["projectSessions"]`, and refetch `["sessionDetail", sessionId]` only if its query is currently in error state (failed initial load during outage), otherwise relying on `Last-Event-ID` / `after_seq` replay + initial `session_updated`.
5. **UI behavior in React 19 + Ant Design 6:**
   - **Quick project filter (`FRQ.01`):** `ProjectsPane` includes a client-side case-insensitive quick filter matching `project.name` and `project.path` (disambiguating identically named repos across different directories) with live filtered count (`filtered / total`) and a one-click reset when empty.
   - **Hierarchical collapsible session tree (`FRQ.02`, `FRQ.03`):** `SessionsPane` builds cycle-safe orchestrator groups and recursive `parent_session_id` subtrees via `web/src/state/sessionTree.ts`. By default, all root orchestrator groups and nested subagent subtrees start collapsed (active/error/fault badges remain visible on collapsed headers). User-expanded groups and parent nodes are persisted per project in `localStorage` so returning to a project or reloading restores previously expanded branches; navigating to a `selectedSessionId` or applying filters auto-expands the relevant branches without overwriting the saved unfiltered expansion state. Context-only ancestors under filters render muted with a `parent` badge.
   - **Compact `SessionHeader` (`FRQ.04`):** Uses a compact 3-row layout: Row 1 shows session ID + status/outcome/role/fault tags on the left and only two timestamps (`Created` and `Last change`) on the right; Row 2 shows description; Row 3 shows an inline wrap strip of `Initiator`, `Orchestrator`, clickable `Parent` (when nested), `Backend (driver)`, `Model · thinking` (when present), and `Dir`. Redundant `Local ID`, `Updated`, and `Last turn` fields are omitted from the header.
   - **Default-collapsed and static transcript entries (`FRQ.05`):** `TranscriptView` uses controlled Ant Design `Collapse` keyed by stable `entry.index` with `activeKeys` initialized to `[]` per session. Entries with expandable details render collapsed by default with badge + one-line preview + timestamp and participate in `Expand all / Collapse all`; entries without additional body content (such as empty `session_started` / `session_suspended` markers) render as static non-expandable rows (`collapsible: 'disabled'`, `showArrow: false`) with human-readable labels. Internal raw `event_kind` pills are omitted from expanded bodies except on `unknown_event`. Updating an entry via `transcript_patches` never mutates `activeKeys`. Native browser text selection works everywhere (including plain-HTTP LAN where `navigator.clipboard` is undefined; any optional copy button guards `navigator.clipboard`).
   - **URL reconciliation (`FRQ.09`, `SCN.08`):** Direct `/projects/:projectKey/sessions/:sessionId` checks `detail.project_key === projectKey` and redirects (`replace`) to the canonical project route if mismatched; `/sessions/:sessionId` resolves `detail.project_key` and redirects (`replace`) to `/projects/:projectKey/sessions/:sessionId`.
   - **Auto-follow and scroll navigation (`FRQ.06`):** Transcript scroll container tracks bottom proximity (`<= 20px`) and top offset (`> 20px`); auto-scrolls on new entries while active, pauses when scrolled up, and provides both `Jump to top` (pausing auto-follow and scrolling to top) and `Jump to live tail`.
   - **Top bar mode badge and config reload (`FRQ.07`, `FRQ.08`):** Top bar displays a concise access-mode badge (`Local · <addr>` or `LAN · <addr>`) and a `Reload config` button using TanStack Query `useMutation` calling `POST /api/v1/reload`, disabling the button with `loading` state while in flight and rendering an inline dismissible Ant Design `Alert` for success, non-fatal warning, or failure reason without leaving the current view.
   - **Responsive layout (`NRQ.04`):** Resizable 3-column Ant Design `Splitter` layout on desktop (`>= 992px`) with pane widths persisted in `localStorage` (double-clicking a divider resets to defaults); Ant Design `Drawer` / stacked navigation for Projects and Sessions on narrow/tablet viewports (`< 992px`).

### Verification Plan

- **Go unit tests (`//go:build !integration`):**
  - `internal/config`: `server.web` strict YAML validation (unknown keys, `null`, non-integer port), IPv4/IPv6 + IPv4-mapped + zone-ID validation, `::1` and non-`127.0.0.1` loopback defaulting to `7338`, ephemeral port `0`, wildcard (`0.0.0.0`, `::`) collision with `server.port`.
  - `internal/usecase/transcript`: all 21 `HistoryEventKind`s, full 24-field `SubagentCall` and `subagent_roles` + `Revision`/`ReflowRevision` parity with `watch`, multi-patch emission (`EventWorkflow` suppression + append, `OutcomeStopped` answer + prompt settlement + interrupt diagnostic, orphan suppressed tool result), unconditional recursive `orchestrator_token` omission, and empty `RawResult` on `SubagentOpInit`.
  - `internal/usecase/webmonitor`: project key/name/path derivation, `project_key ASC` tie-break, `projectKey` resolution and `ErrUnknownProject`, live `FaultOverride` + `Outcome` overlay, `GetSessionDetail` bounded at `LastSeq`, unknown session handling.
  - `internal/controller/web`: `httptest` tests for `GetProjects` (controller-owned `web_mode`/`web_addr`), `GetProjectSessions` (bound validation, raw query syntax, `400`/`404`), `GetSessionDetail` (verifying `init` `raw_result` omission and non-nil empty arrays/maps), `PostReload` (`200`, `400`, `503` via `config.ErrReloadClosed`, and `http.NewCrossOriginProtection()` returning `403` on cross-site/same-site/mismatched-`Origin`), SSE immediate header flush, `HEAD /api/v1/web/stream`, persistent `150ms` throttle across intervening `SubscribeHistory` / keepalive timeouts, `id:` emitted only on `transcript_patches`, catch-up patches emitted before initial `session_updated`, `session_updated` on fault without panic on `FailureError`, `session_missing`, `Last-Event-ID` resume, split `apiMux` `405` preservation (`GET /api/v1/reload`, `POST /api/v1/projects`), `path.Clean` routing, SPA fallback (`http.ServeContent` no `301` on `index.html`, `405` on non-`GET`, `404` on `/api`, `/api/*`, `/mcp`, `/health`, `/assets`, `/assets/missing.js`), and security/CSP + `Cache-Control` headers.
  - `api/operator/web_schema_test.go`: validates SSE frame schema conformance against embedded `api/operator/openapi.yaml` (parallel to `api/operator/history_schema_test.go`).
  - `internal/controller/http`: `httptest` verifying loopback `s.mux.ServeHTTP` preserves `r.PathValue("id")` on `/api/v1/sessions/{id}/events`, preserves `405` on `GET /api/v1/hooks/*` and `GET /api/v1/reload`, and delegates all methods on non-legacy routes (`/`, `/favicon.ico`, `/projects`, `/unknown-spa-route`, `POST /api/v1/projects` -> `405`, Web API `GET` routes) cleanly.
- **Go integration tests (`//go:build integration`):**
  - `internal/repository/session`: SQLite recursive root-session CTE (Git repo + subdirs + worktrees collapsed to one project, non-Git `git_common_dir IS NULL`, nested child subagent in another cwd, corrupted parent cycle), `COALESCE(last_turn_at_ms, updated_at_ms)` ordering for `SubmissionFailed` sessions, SQL-level `FaultOverride` counts/filters/ordering/pagination, unfiltered `available_roles`, escaped `_`/`%` case-insensitive search, pagination beyond 20 sessions and >24h.
  - `internal/app`: real in-process daemon tests verifying default local-only mode, dedicated IPv4/IPv6 loopback listener (`[::1]:0`, `127.0.0.1:0`) with bracketed IPv6 `Host` checks, opt-in LAN listener (`SCN.07`: Web UI, Web API, and `POST /api/v1/reload` work on LAN; `/mcp`, `/api/v1/hooks/*`, `/api/v1/agents`, `/api/v1/sessions`, `/api/v1/workflow-runs`, `/api/v1/workflow-errors` return `404` on LAN; loopback listener continues serving MCP, hooks, Operator API, and Web UI), live SSE `session_updated` on `publishFault` and reconnect parity (`SCN.05`, `SCN.09`), and concurrent shutdown of both servers within timeout with active SSE clients.
- **Frontend and gate verification:**
  - `task generate` (TypeSpec + `oapi-codegen` + `openapi-typescript` + Vite 8 build), `task fmt` (Go formatters + Biome `check --write`), `task lint` (`golangci-lint`, `nilness`, `ifaceguard`, `govulncheck`, Biome `check`, `tsc --noEmit`), `task check` (race detector + combined Go coverage `>= 88%`).
  - Focused Vitest suites and live Playwright browser checks covering default-collapsed prompts/answers (`SCN.04`), Markdown XSS sanitization, auto-follow pause/resume (`SCN.05`), disconnect/reconnect recovery (`SCN.09`), and zero external network requests / responsive layout (`SCN.10`).

## Performance and Resource Considerations

- **SQLite concurrency:** Web reads and SSE refreshes use only the existing WAL reader pool (`MaxOpenConns = 4`, `query_only=1`) and never block turn commits on the writer pool.
- **Large session history (`NRQ.05`):** Project aggregation runs in SQLite via primary-key joins; per-project session lists paginate (`LIMIT 50` default, incremental load-more via TanStack Query `useInfiniteQuery`) so thousands of durable sessions never freeze the browser. (Accepted limitation: `LIMIT/OFFSET` can briefly shift a boundary row if a new session starts while viewing page 2+ before `fleet_changed` triggers TanStack Query's sequential page refetch; multi-column keyset cursors over live fault overlays would be disproportionate complexity for a local developer daemon.)
- **Live event load:** One SSE connection per browser tab with a `150ms` trailing-edge arm-once throttle on `SubscribeChanges()` avoids HTTP/1.1 connection exhaustion and prevents burst starvation.
- **Binary size:** Embedded Vite 8 production bundle (React 19 + Ant Design 6 + `marked` + `DOMPurify`) adds ~865 KB uncompressed (~278 KB gzipped) to the `subfleet` binary, which is acceptable for a local developer daemon binary.

## Rollout and Data Migration

- **Data migration:** None required; all needed columns already exist in the current SQLite schema.
- **Rollout and configuration compatibility:**
  - Existing `config.yaml` files work with zero changes: omitting `server.web` enables local-only monitoring on `http://127.0.0.1:<server.port>/`.
  - Enabling LAN mode requires adding `server.web.host` (and optionally `server.web.port`) to `config.yaml` and restarting `subfleet serve`.
  - Existing `sfw`, `subfleet mcp`, `subfleet hook`, and Operator API clients continue working unchanged (`NRQ.06`).
- **Rollback:** Reverting the binary removes the Web UI and optional LAN listener without altering SQLite state (removing `server.web` from `config.yaml` if added).

## Security Considerations

- **Fail-closed LAN isolation (`NRQ.01`):** `/mcp`, `/api/v1/hooks/*`, and non-web Operator API endpoints are never mounted on the dedicated web listener; unmatched `/api/*`, `/mcp`, and `/health` requests return `404` rather than SPA `index.html`.
- **Cross-site POST protection on unauthenticated LAN `POST /api/v1/reload`:** Dedicated LAN web listener wraps its handler in Go 1.27's `http.NewCrossOriginProtection().Handler(...)`, rejecting cross-site and cross-port `same-site` browser POST requests with `403 Forbidden` (falling back to `Origin == Host` on plain-HTTP LAN where browsers omit `Sec-Fetch-Site`) while permitting legitimate same-origin LAN requests without authentication.
- **Dedicated local listener DNS-rebinding defense:** Dedicated loopback listeners (`web_mode == "local"`) enforce loopback `Host`/`Origin` authority checks matching `internal/controller/http`, including bracketed IPv6 literals.
- **XSS defense for untrusted LLM outputs:**
  - All metadata, prompts, thinking, diagnostics, and tool arguments/results render as plain React text nodes (auto-escaped).
  - Markdown answers pass through `marked` + `DOMPurify` restricting link/image URIs to `http:`, `https:`, `mailto:`, `/`, and `#`.
  - All Web UI responses include security headers: `Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'` (`'unsafe-inline'` on `style-src` is required for Ant Design 6's `@ant-design/cssinjs` runtime style tags, while `script-src 'self'` strictly forbids inline scripts and external origins), `X-Content-Type-Options: nosniff`, and `Referrer-Policy: no-referrer`.
- **Trusted LAN disclosure:** Per `problem.md` (`ASM.01`), enabling `server.web.host` on a non-loopback address intentionally allows unauthenticated LAN access to session transcripts and config reload; startup logs and the UI mode badge explicitly indicate when LAN mode is active.

## Overengineering and Overspecification Considerations

- **Justified additions:**
  - *Extracting `internal/usecase/transcript`:* Eliminates duplicating ~600 lines of stateful transcript projection across Go (`sfw`) and TypeScript while keeping TUI dependencies out of the daemon.
  - *Dedicated web listener (`server.web`) + `api/operator/webapi` generated server:* Fail-closed `NRQ.01` isolation at both TCP socket and `*http.ServeMux` levels (`CRITICAL` security boundary).
  - *Single unified SSE stream per tab with atomic `transcript_patches` and trailing-edge throttle:* Prevents HTTP/1.1 6-connection-per-origin exhaustion (`OCCURS` with multiple tabs), preserves `Last-Event-ID` atomicity on multi-entry events (`EventWorkflow`, `OutcomeStopped`), avoids debounce starvation under continuous streaming, and provides one disconnect/reconnect signal (`FRQ.10`).
  - *SQL-level `FaultOverride` evaluation:* Prevents `status=error` / `status=running` filtering and pagination bugs when live storage faults occur (`OCCURS` on write faults).
  - *Stdlib `http.NewCrossOriginProtection()` on LAN listener:* Single-line standard-library defense against cross-site browser POSTs on unauthenticated LAN setups (`RARE` with `HIGH` impact).
  - *Selected frontend stack (React 19, TypeScript `^5.x`, Ant Design 6, Vite 8, React Router 8 library mode, TanStack Query 5):* Chosen for polished built-in UI components and future UI extensibility, with built assets generated on demand into gitignored `internal/controller/web/dist/` during `task build`, CI, and release workflows; `uPlot` was omitted as unjustified by current requirements.
- **Accepted debt and explicit limits:**
  - Retaining `watch.HistoryEvent` in `internal/usecase/watch` with a small converter to `domain/session.HistoryEvent` avoids modifying `internal/infra/operatorclient` out of scope.
  - Leaving pre-existing `internal/repository/session/operator.go` `last_turn_at_ms` ordering untouched preserves exact `sfw` behavior (`NRQ.06`).
  - Using concrete `*transcript.Projector` directly in `usecase/watch` and `usecase/webmonitor` avoids redundant interfaces/mocks around pure in-memory projection.
  - Runtime verification of full `npm ci --ignore-scripts` + Vite 8 build (including confirming materialized `web/node_modules/` contains no `.go` files affecting `go list`/`golangci-lint`/`ifaceguard`/`govulncheck`), Vite 8 + Ant Design 6 production bundle execution under the proposed CSP header and DOMPurify sanitization in a real browser (`SCN.04`, `SCN.10`), live cross-browser LAN `EventSource` and `CrossOriginProtection` testing (`SCN.07`, `SCN.09`), binary size delta, and `task lint` / `task check` combined coverage (`>= 88%`) and wall-time delta (`<= +10%`) remain to be verified during implementation.
- **Avoided complexity:**
  - No charting library (`uPlot`), no SSR/framework mode for React Router, no new SQLite schema migrations, no keyset pagination over live fault overlays, no authentication subsystem, and no session control mutations beyond `POST /api/v1/reload`.
- **Deliberately left to the implementer:**
  - Exact Ant Design 6 component composition, theme tokens, spacing, typography sizes, and light/dark toggle persistence (`mockup.html` is a technology-agnostic conceptual wireframe illustrating layout and information hierarchy, not a literal visual or markup specification).
  - Exact internal file split under `web/src/` and `internal/usecase/transcript/`.
  - Exact preview truncation length for collapsed transcript entry headers.
  - Exact minor/patch versions pinned in `web/package.json` within the approved major versions.

## Open Questions

No open questions blocking the technical solution.

## References

- [problem.md](problem.md) - Approved problem statement.
- [terms.md](terms.md) - Feature terminology.
- [prd.md](prd.md) - Approved functional/non-functional requirements and critical scenarios.
- [mockup.html](mockup.html) - Conceptual, technology-agnostic UI layout mockup (illustrative layout and hierarchy reference only; not a literal specification of visual styling, DOM markup, or frontend technologies).
- [api/operator/main.tsp](../../../../api/operator/main.tsp) - TypeSpec Operator API specification.
- [internal/app/service.go](../../../../internal/app/service.go) - Daemon assembly, TCP listener binding, and graceful shutdown.
- [internal/controller/http/service.go](../../../../internal/controller/http/service.go) - Loopback HTTP admission boundary and route mounting.
- [internal/usecase/watch/history.go](../../../../internal/usecase/watch/history.go) - Existing transcript projection logic to extract into `internal/usecase/transcript`.
- [internal/repository/visibility/visibility.go](../../../../internal/repository/visibility/visibility.go) - Existing recursive session/orchestrator visibility CTE pattern.
- [ifaceguard.cfg](../../../../ifaceguard.cfg) - Repository interface-ownership and assertion linter configuration.
