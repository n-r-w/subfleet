# Architecture: subfleet

## Architectural Goals and Constraints

- Provide a single local Go binary (`subfleet`) supporting three primary modes: daemon with embedded Web Monitor (`serve`), MCP stdio-to-HTTP bridge (`mcp`), and interactive terminal monitor (`watch`), alongside host setup and lifecycle hook helpers (`setup`, `hook`).
- Decouple business rules from transports (HTTP, MCP, TUI), storage (SQLite), logging infrastructure, and backend CLIs (`pi_rpc`, `codex_app_server`, `acp` with `generic`/`antigravity` profiles, `tmux_session` with `antigravity` profile) using Clean Architecture.
- Enforce strict consumer-owned interfaces and compile-time implementation assertions (`ifaceguard`) with zero import cycles. Go interfaces are strictly behavioral ports (Dependency Inversion); multi-variant data structures use concrete discriminated structs, never sealed interfaces.
- Keep session and workflow updates atomic in one local SQLite database. Recovery uses the same binary version and state directory.
- Support the Operator HTTP API and embedded Web Monitoring API through a versioned (`/api/v1/...`) strict TypeSpec/OpenAPI contract while keeping streaming endpoints clean and unbuffered.
- Keep the design focused on a trusted local developer environment: loopback-only binding (`127.0.0.1`) for MCP, hooks, and Operator APIs, optional fail-closed LAN listener (`server.web`) limited strictly to the Web UI, Web Monitoring API, and `POST /api/v1/reload`, no multi-tenant authentication, and no overengineering.
- Preserve original error text and root causes for operators. For orchestrators, use the [MCP tool contract](mcp-contract.md).

## Key definitions and abbreviations

See `docs/terms.md` for the full domain glossary. Key terms used in this document:

- **MCP**: Model Context Protocol served to clients over stdio via `subfleet mcp`.
- **Session actor**: Lazily spawned per-session goroutine that owns mutable session state, consumes driver events, commits SQLite transactions, and coordinates a serialized command worker for long-running driver I/O.
- **Driver event**: Concrete discriminated struct (`usecase/session.DriverEvent`) sent by a driver to a session actor over a session-scoped channel, with `HandleEpoch` and an optional `Ack` channel for durability barriers.
- **WAL**: SQLite Write-Ahead Logging mode enabling concurrent reads alongside a single active write transaction.

## System Context

- **System boundary**: `subfleet` runs on the developer's local machine as one daemon process (`subfleet serve`) plus short-lived CLI clients (`subfleet mcp`, `subfleet watch`).
- **External consumers**:
  - Local host agents (IDEs, CLI coding agents) connecting through the `subfleet mcp` stdio bridge.
  - Human operators inspecting sessions and workflows via the embedded Web Monitoring SPA (on `127.0.0.1:<port>` by default or an optional dedicated `server.web` local/LAN listener), reloading configuration, or running `subfleet watch` over the loopback Operator HTTP API (`/health`, `/api/v1/...`).
- **Neighbor systems**:
  - Backend CLI executables (`pi`, `codex`, ACP CLIs such as `agy` or standard ACP binaries, and `antigravity` via `tmux`) launched as detached POSIX process groups.
  - Local filesystem for YAML configuration, rotating structured logs, managed agent definition files, and the SQLite database file in `state_dir`.

## Solution Overview

- **Core idea**: One local MCP service handles delegation and optional workflow tools and prompts. The daemon owns conversation continuity, workflow progress, permissions and durable history.
- **Primary data flow**:
  1. External requests enter through `controller/mcp` or `controller/http`, which validate transport inputs and call their consumer-owned use-case interfaces.
  2. `usecase/session` (`SessionManager`) routes session commands atomically to a lazily created session actor goroutine.
  3. The session actor dispatches long-running driver I/O (`Launch`, `Send`, `Interrupt`, `Close`) to a single serialized command-worker goroutine per session via a non-blocking in-actor queue, while the actor goroutine continuously pumps `DriverEvent` values from its session-scoped `events` channel.
  4. When a driver requires a durability barrier before an irreversible side effect (for example, persisting a tmux target before spawning `tmux new-session`, or recording pending terminal input before pasting a prompt), the `DriverEvent` carries an `Ack chan error`; the session actor commits the change atomically in SQLite via `repository/session` and replies on `Ack`.
  5. After each committed state change or event batch, the actor notifies `SessionManager`, which broadcasts to active `subagent_wait` callers and signals operator SSE subscribers via a manager-owned non-blocking coalescing wakeup channel so readers query committed rows from the SQLite reader pool independently of actor throughput and lifetime.
- **Failure modes**:
  - Backend process exit or crash: the driver emits `ProcessExit`; if its `HandleEpoch` matches the active handle, the session actor settles any pending turn as `failed` with preserved stderr, exit status, and failure facts.
  - Mid-turn SQLite write fault: the session actor replies with the storage error on `ev.Ack`, detaches the active handle (bumping `handleEpoch`, canceling the handle context, and dispatching `Close` to the command worker), settles the active turn as `failed` in memory, and exposes that state through the in-memory write-fault overlay so both MCP and Operator reads stay consistent.
  - Daemon crash or restart: after binding the listener but before serving HTTP, `app.New` calls `usecase/session.Restore`. The session manager reads committed records, validates saved launch data and reconciles each record before activating any staged actor or observer. A failed startup closes the listener and repository without running the ordinary shutdown sweep. A verified surviving tmux pane can be adopted to observe its accepted active turn from the saved checkpoint, or reattached without an observer when the conversation is already settled and no input is pending. If input was pending before a crash, the daemon records the uncertainty without resuming the old observer or replaying input. It releases a pane only after verifying ownership; a [reservation alone](specs/features/subfleet-runtime/decisions.md#recovery-before-acknowledgment) never authorizes pane access. Other unrecoverable turns are marked failed explicitly.
  - Invalid config on reload: `usecase/daemon` rejects the candidate before publishing it, keeping the active configuration and running sessions intact.

## Components

- `cmd/subfleet`:
  - Purpose: minimal CLI entry point dispatching `serve`, `mcp`, `watch`, `setup`, and `hook`, loading process environment settings through `internal/config/env` resolving setup instructions and selecting settings for the requested client, and wiring CLI controllers (`controller/{bridge,hook,setup,watch}`) to their `usecase` and `infra`/`repository` adapters.
  - Project dependencies: `internal/app`, `internal/config`, `internal/config/{env,watch}`, `internal/domain/{client,config}`, `internal/controller/{bridge,hook,setup,watch,watch/theme}`, `internal/usecase/{bridge,clienthook,setup,watch}`, `internal/repository/hookstate`, and `internal/infra/{antigravity/checkpoint,hookclient,mcpbridge,operatorclient,projectdir/watch,setup}`.
- `internal/app`:
  - Purpose: composition root wiring concrete daemon implementations across all layers: exposes `OrchestratorClientDecoders()` (`infra/antigravity/config`, `infra/claude/config`, `infra/codex/config`, and `infra/pi/config`, keyed by `domain/client` constants, with zero `controller/*` imports) reused by both `LoadConfig` and `cmd/subfleet/setup.go`, wires stateless driver config decoders (`NewConfigDecoder`) into `internal/config` to parse the initial YAML and learn `server.state_dir`, then constructs runtime drivers (`infra/driver/tmux.New(terminalProfiles(<state_dir>/tmux-logs))`, `infra/driver/acp.New(acpProfiles(<state_dir>/acp-logs))`, `infra/driver/pi.New`, `infra/driver/codex.New`), invokes `acpDriver.SweepStaleArtifacts(ctx)` after `sqlite.New` and loopback `listen` succeed (so a second daemon failing to bind the port cannot delete live artifacts), passes maps (`map[driver.Kind]Driver`, `map[driver.Kind]AvailabilityChecker`, `map[driver.Kind]daemon.ManagedAgentManager`) directly into use-case constructors with no wrapper types in `internal/app`, configures `internal/infra/logging` with a shared `*slog.LevelVar` injected directly into `usecase/daemon`, mounts the concrete MCP handler into `controller/http` after session restore, and orchestrates the 4-phase graceful shutdown sequence.
  - Interfaces: none (uses concrete types only).
- `internal/config`:
  - Purpose: split into YAML-free `internal/config/env` (process environment variables `SUBFLEET_CONFIG`/`SUBFLEET_SESSION_ID`, default paths/ports/URLs, `ResolvePath`), reusable `internal/config/fields` (YAML `Fields` map decoder and `ReadFile`), `internal/config/watch` (`ThemePreferences` and `LoadThemePreference` for `subfleet watch`), and daemon YAML loader `internal/config` (loads and validates reloadable YAML daemon configuration and the shared `orchestrator:` section, owns the two-level mapping from authored YAML backend `type`/`profile` to `(driver.Kind, driver.ProfileKind)`, uses `ServerConfigDecoder`, `DriverConfigDecoder`, and `OrchestratorClientConfigDecoder` with `fields.Fields`, resolves YAML-relative `instructions_file` paths, and supplies the validated `internal/domain/config` snapshot on startup and reload). Driver and orchestrator-client settings are carried as opaque JSON bytes.
  - Contracts: YAML config file, process environment variables (`SUBFLEET_CONFIG`, `SUBFLEET_SESSION_ID`).
- `internal/domain`:
  - Purpose: pure business models and rules with zero I/O or framework coupling and no serialization tags (`client`, `config`, `session`, `catalog`, `driver`, `workflow`); `domain/client` defines shared orchestrator client names (`Antigravity`, `Claude`, `Codex`, `Pi`), `SubfleetServerKey`, and hook event constants (`EventSessionStart`, `EventCompact`, `EventPostTool`, `EventPreInvocation`); allows pure value-type `mo.Option` (per `AGENTS.md`) and plain `[]byte` for opaque driver JSON payloads. Adapters (`repository/session`, `internal/config`, `controller/mcp`) own package-local tagged DTOs for serialization under `musttag`.
- `internal/usecase/daemon`:
  - Purpose: orchestrates serialized configuration reload (preserving startup `port`, `web`, `state_dir`, and log rotation limits), atomic managed-agent materialization and guarded pruning across registered `ManagedAgentManager` drivers, dynamic log-level updates via `*slog.LevelVar`, and daemon-side shutdown phases (`BeginShutdown`, `Close`).
  - Consumes: `SessionLifecycle`, `CatalogLifecycle`, `ManagedAgentManager`, `ConfigLoader`, plus concrete `*slog.LevelVar` from `log/slog`.
  - Provides: `controller/http.ReloadUsecase`, `controller/web.ReloadUsecase`.
- `internal/usecase/mcp`:
  - Purpose: application-layer orchestrator for all 16 MCP operations (discovery/init/workflow previews, delegation tools, and workflow tools), enforcing caller auth selection, single-snapshot catalog consistency, and workflow identity-failure attribution. After a successful delegated workflow mutation it forwards the committed event to the session journal on a best-effort basis.
  - Consumes: `Catalog`, `Orchestrators`, `Sessions`, `Status`, and `Workflows` (declared in `internal/usecase/mcp/interfaces.go`).
  - Provides: `controller/mcp.Usecase`.
- `internal/usecase/catalog`:
  - Purpose: single atomic owner of the active `domain/config.Config` snapshot (updated by `CatalogLifecycle.Publish`); computes caller tool-family access (including `Init`) from one `toolAccessFrom` helper, serves atomic `StartupCatalog` and `InitCatalog` snapshots, and checks current grants, depth, and backend availability for discovery and launch.
  - Consumes: `AvailabilityChecker` (wired as `map[driver.Kind]AvailabilityChecker` from `internal/app`).
  - Provides: `usecase/mcp.Catalog`, `controller/http.CatalogUsecase`, `usecase/daemon.CatalogLifecycle`, `usecase/hook.Catalog`, `usecase/session.CatalogPolicy`, `usecase/workflow.Catalog`.
- `internal/usecase/orchestrator`:
  - Purpose: owns agent authentication (`Identify`, `IdentifyForDiscovery`, `VerifyOrchestrator` via `domain/session.Credentials`) and orchestrator credential issuance (`Initialize`, `InitializeForStartup`).
  - Consumes: `repository/session`, `infra/projectdir`, and `usecase/session` (`WriteFaultReader`).
  - Provides: `usecase/mcp.Orchestrators`, `usecase/hook.Orchestrators`.
- `internal/usecase/status`:
  - Purpose: owns owner-scoped status and wait queries (`Status`, `Wait`).
  - Consumes: `repository/session` (`SessionReader`) and `usecase/session` (`LiveObserver`).
  - Provides: `usecase/mcp.Status`, `usecase/hook.SessionStatus`.
- `internal/usecase/session`:
  - Purpose: single owner of session execution, actor state transitions, lazy session actors and serialized command workers with race-free manager-to-actor handoff, handle-epoch isolation, turn ordering, live overlays (`AttachHint` + write-fault states) and manager-level broadcast/SSE coalescing wakeups, managed-agent selection gating, serialized workflow-event journaling, idle TTL release, retained-resource cleanup for cold sessions, startup recovery, and consumer-owned driver contracts (`driver_contract.go`, `driver_event.go`, `driver_errors.go`).
  - Consumes: `SessionRepository`, `ProjectDirResolver`, `Driver` (wired as `map[driver.Kind]Driver`), `CatalogPolicy`, `WorkflowSupport`.
  - Provides: `usecase/mcp.Sessions`, `usecase/daemon.SessionLifecycle`, `usecase/operator.SessionSource`, `usecase/webmonitor.SessionSource` (faults and subscriptions only), `usecase/orchestrator.WriteFaultReader`, `usecase/status.LiveObserver`.
- `internal/usecase/workflow`:
  - Purpose: applies grants to new work, checks ownership and revision on saved runs, and records recent operational failures independently of SQLite.
  - Consumes: `Repository`, `ProjectDirResolver`, `Catalog`, `ActivationText`.
  - Provides: `usecase/mcp.Workflows`, `usecase/hook.Workflows`, `usecase/session.WorkflowSupport`, `usecase/operator.WorkflowDiagnostics`.
- `internal/usecase/hook`:
  - Purpose: orchestrates daemon-side `SessionStart` and compaction-restore hook responses over consumer-owned inter-usecase contracts (`Catalog`, `Orchestrators`, `SessionStatus`, `Workflows`) without importing `controller/mcp`.
  - Provides: `controller/http.HookUsecase`.
- `internal/usecase/operator`:
  - Purpose: queries the SQLite reader pool for workflow progress, unscoped session lists, project-scoped watch queries (filtering by the recorded Git common directory or a resolved directory root, and by immediate initiator before the inactive-session window and limit), merges the live in-memory overlay (`AttachHint` and any active write-fault states) from `SessionSource`, and serves committed history streams with manager-owned non-blocking wakeup subscriptions.
  - Consumes: `SessionSource`, `SessionQueryRepository`, `RunQueryRepository`, `ProjectDirResolver`, `WorkflowDiagnostics`.
  - Provides: `controller/http.OperatorUsecase`.
- `internal/usecase/setup`:
  - Purpose: orchestrates host-client setup (`setup` root + `setup/antigravity`, `setup/claude`, `setup/codex`, and `setup/pi` installers) including ownership checks, agent/profile/flag validation, `hooks.state` diffing, and rollback-on-RPC-failure rules without `infra/*` or serialization tags.
  - Consumes: `Installer` (`setup/antigravity`, `setup/claude`, `setup/codex`, `setup/pi`), `Store` (`infra/setup/*`), `AppServer` (`infra/setup/codex`).
  - Provides: `controller/setup.Usecase`.
- `internal/usecase/clienthook`:
  - Purpose: provider-neutral client-side hook orchestration (`SessionStart`, `RecordToken`, `Restore`, pseudo-XML formatting) for `subfleet hook`.
  - Consumes: `DaemonClient` (`infra/hookclient`), `StateStore` (`repository/hookstate`), and optional `CheckpointReader` (`infra/antigravity/checkpoint`).
  - Provides: `controller/hook.Runner`.
- `internal/usecase/bridge`:
  - Purpose: owns stdio MCP bridge handshake sequencing, `pendingCalls`, admission gating, single-flight `ErrUnknownSession` recovery, disconnect teardown, and server-frame forwarding.
  - Consumes: `Upstream` (`infra/mcpbridge`).
  - Provides: `controller/bridge.Usecase`.
- `internal/usecase/transcript`:
  - Purpose: pure in-memory transcript projection (`*Projector`) shared between `usecase/watch` and `usecase/webmonitor`, handling tool call/result pairing, 24-field subagent call decoding, subagent role learning, bidirectional workflow tool deduplication, multi-patch `Apply` deltas, and UI-readability `orchestrator_token` omission without TUI/HTTP/SQLite dependencies.
- `internal/usecase/webmonitor`:
  - Purpose: fleet-wide project grouping and per-project paginated session listing, live write-fault overlay merging, `LastSeq`-bounded transcript detail projection via `*transcript.Projector`, and unified per-tab SSE stream orchestration (`150ms` persistent trailing-edge throttle on fleet/session changes and atomic `transcript_patches`).
  - Consumes: `SessionQueryRepository` (`repository/session`), `SessionSource` (`usecase/session`), `LaunchReader`.
  - Provides: `controller/web.MonitorUsecase`, `controller/web.TranscriptStream`.
- `internal/usecase/watch`:
  - Purpose: owns `subfleet watch` data loading, SSE/polling subscriptions, and mapping projected `*transcript.Projector` entries into `controller/watch/viewdata`.
  - Consumes: `ClientOpener` / `OperatorClient` (`infra/operatorclient`), `Subscription`, and `ScopeResolver` (`infra/projectdir/watch`).
  - Provides: `controller/watch.Usecase`.
- `internal/controller/http`:
  - Purpose: enforces distinct primary and dedicated loopback `Host`/`Origin` rules and protects the dedicated LAN listener against cross-origin requests, implements `api/operator.StrictServerInterface` for JSON REST routes (`/health`, `/api/v1/agents`, `/api/v1/sessions`, `/api/v1/workflow-runs`, `/api/v1/workflow-errors`, `/api/v1/reload`, `/api/v1/hooks/session-start`, and `/api/v1/hooks/restore`), reads `domain/workflow.Run` active-stage projection, serves on the HTTP context supplied and canceled by `internal/app`, while the daemon use case detaches a reload from request cancellation only after admitting it, mounts a dedicated `http.Handler` on the same `http.ServeMux` for streaming `GET /api/v1/sessions/{id}/events` (chunked JSONL snapshot by default or live SSE with keepalives, backpressure, pre-header auth errors, and disconnect handling), mounts `/mcp` as a standard-library `http.Handler` supplied by `internal/app`, and delegates unmatched non-legacy routes to `controller/web`.
- `internal/controller/web`:
  - Purpose: fail-closed Web UI and Web Monitoring API HTTP controller implementing `api/operator/webapi.StrictServerInterface` (`GET /api/v1/projects`, `GET /api/v1/projects/{projectKey}/sessions`, `GET /api/v1/sessions/{id}`, `GET /api/v1/web/files/{token}`, `POST /api/v1/reload`), unified per-tab SSE (`GET /api/v1/web/stream`) with generated `webapi` payloads and controller-owned framing, CSP/security headers, and embedded static SPA serving (`//go:embed dist`). Mounted on loopback delegation by default, or also on a dedicated local (loopback `Host`/`Origin` guarded) / LAN (`http.NewCrossOriginProtection()` guarded) TCP listener wired by `internal/app`.
- `internal/controller/mcp`:
  - Purpose: thin Streamable HTTP MCP transport and presentation adapter. Checks `mcpwire.BridgeMarker`, binds the SDK transport session to the external context or one global session ID, tracks admitted tool/prompt calls in cancellation and drain, validates wire-format arguments, filters `tools/list` and paginates `prompts/list`, translates domain errors (`domain/session.RejectionError`, `domain/workflow.OperationError`, `domain/workflow.ErrWorkflowsUnavailable`) into agent-safe guidance per the [MCP tool contract](mcp-contract.md), and delegates all 16 application operations to a single `controller/mcp.Usecase` interface (implemented by `usecase/mcp`).
- `internal/controller/bridge`:
  - Purpose: thin stdio MCP controller (`mcp.IOTransport` / `mcp.Connection` framing, lossless comparable `CallID` / `Frame` conversion, and JSON-RPC error sanitization via `mcpwire.ProtocolAdvice`), delegating session lifecycle and recovery to `controller/bridge.Usecase` (implemented by `usecase/bridge.Service`). Zero `net/http`, zero SSE, zero `controller/mcp` import.
- `internal/controller/watch`:
  - Purpose: thin `bubbletea/v2` interactive terminal monitor decomposed into `watch/viewdata` (untagged TUI view-models and response aggregates shared with `usecase/watch`), `watch/theme` (theme catalog, WCAG palette adaptation, Glamour/Chroma styling, `Clean`/`SingleLine` ANSI primitives), `watch/render` (pure entity/card/row renderers), and `watch` root (Bubble Tea model, input, viewport cache, and startup check), delegating all API transport and history projection to `usecase/watch.Usecase`.
- `internal/controller/setup`:
  - Purpose: thin CLI controller validating setup options, delegating to `usecase/setup` (`controller/setup.Usecase`), and formatting `[]Action` results to stdout.
- `internal/controller/hook`:
  - Purpose: thin fail-open CLI hook dispatch (`Service`, `New`, `Adapter`, `RunHook`, `MaxHookPayload`, `EmptyHookReply`, `ExtractOrchestratorToken`) with `hook/antigravity`, `hook/claude`, `hook/codex`, and `hook/pi` stdin/stdout JSON envelope codecs delegating to `usecase/clienthook` (`controller/hook.Runner`), using `domain/client` constants with zero `internal/infra/*` imports in production code.
- `internal/repository/session`:
  - Purpose: monotonic sequence allocation and atomic transactions for orchestrators, sessions, turn results and event history.
- `internal/repository/workflow`:
  - Purpose: owner-scoped run lookup, operator summaries, unique starts and atomic revision changes including replacement.
- `internal/repository/sqlite`:
  - Purpose: generic SQLite WAL pool initialization, Goose migrations, and transaction execution with zero use-case or domain imports.
- `internal/repository/visibility`:
  - Purpose: single-source recursive CTE SQL filters for workspace-scoped delegation visibility across `orchestrators`, `sessions`, and `workflow_runs`, shared by `repository/session` and `repository/workflow`.
- `internal/repository/hookstate`:
  - Purpose: `syscall.Flock`-serialized atomic JSON file store (`<stateDir>/hook-state.json` + `.lock`) implementing `usecase/clienthook.StateStore`.
- `internal/infra/loopbackhttp`:
  - Purpose: shared loopback URL validation (`127.0.0.1`/`localhost`/`[::1]`) and proxy-free, redirect-rejecting `*http.Client` builder shared by `infra/hookclient`, `infra/mcpbridge`, and `infra/operatorclient`.
- `internal/infra/mcpwire`:
  - Purpose: shared bridge-daemon wire constants (`Path`, `AuthorizationHeader`, `BridgeMarker`, `DelegatedSessionHeader`, `ManagedByHooksHeader`, `ManagedByHooksValue`, `ProtocolAdvice`) consumed by `controller/{mcp,bridge}`, `infra/mcpbridge`, and `internal/app`.
- `internal/infra/projectdir`:
  - Purpose: OS infrastructure adapter validating working directories, resolving physical paths, and discovering the Git common directory for daemon use cases (`session`, `workflow`, `orchestrator`, `operator`), with CLI-only `projectdir/watch` adapting `usecase/watch.ScopeResolver` so `internal/app` stays isolated from `watch` and TUI packages.
- `internal/infra/antigravity`:
  - Purpose: stateless Antigravity `.md` agent YAML frontmatter codec (`DefinitionExtension`, `AgentDefinition`, `RenderAgentDefinition`, `EffectiveTools`), with `antigravity/config` (`orchestrator.clients.antigravity` YAML decoder) and `antigravity/checkpoint` (JSONL checkpoint reader for `usecase/clienthook`).
- `internal/infra/claude`:
  - Purpose: stateless Claude Code `.md` agent YAML frontmatter codec (`DefinitionExtension`, `BuiltinAgentToolName`, `AgentDefinition`, `RenderAgentDefinition` ensuring line-1 `---` and `Agent` in `disallowedTools`), with `claude/config` (`orchestrator.clients.claude` YAML decoder).
- `internal/infra/codex`:
  - Purpose: hosts `codex/config` (`orchestrator.clients.codex` YAML decoder).
- `internal/infra/pi/config`:
  - Purpose: `orchestrator.clients.pi` YAML schema decoder (`tools`, `exclude_tools`, `replace_system_prompt`).
- `internal/infra/setup`:
  - Purpose: shared setup filesystem/command helpers (`AtomicWriteFile`, `ShellQuoteCommand`, `ExpandHomePath`, `ResolveExecutablePath`), with `setup/antigravity` (JSON/frontmatter file store), `setup/claude` (`.claude.json`, `settings.json`, and managed `agents/*.md` file store), `setup/codex` (`go-toml/v2` config/profile store and `codex app-server --stdio` NDJSON JSON-RPC client), and `setup/pi` (`mcp.json` and ownership-marked `extensions/subfleet.ts` store with Pi built-in flag collision checks) implementing `usecase/setup/*` ports.
- `internal/infra/hookclient`:
  - Purpose: loopback `api/operator` HTTP client implementing `usecase/clienthook.DaemonClient` over `infra/loopbackhttp` with strict fail-open handling.
- `internal/infra/mcpbridge`:
  - Purpose: Streamable HTTP (`POST`/`GET`/`DELETE /mcp`) and SSE client implementing `usecase/bridge.Upstream` over `infra/loopbackhttp` and `infra/mcpwire`.
- `internal/infra/operatorclient`:
  - Purpose: loopback Operator HTTP/SSE client implementing `usecase/watch.{OperatorClient,Subscription}` over `infra/loopbackhttp` and `api/operator`. It maps history to domain events and identifies scope denials without changing HTTP diagnostics.
- `internal/infra/logging`:
  - Purpose: stateful I/O observability adapter using `slog.NewJSONHandler` with the `gopkg.in/natefinch/lumberjack.v2` rotating file writer in `state_dir` (stripping raw terminal screen snapshots from JSONL logs) plus optional foreground stderr output, controlled via a shared `*slog.LevelVar` wired by `internal/app`.
- `internal/infra/driver`:
  - Purpose: backend-specific adapters (`pi`, `codex`, `acp` + `acp/generic` + consolidated `acp/antigravity`, `tmux` + `tmux/antigravity`) and focused shared driver packages: `infra/driver/proc` (detached POSIX process groups, opt-in launch-marker process-tree teardown, `AgentEnv`, bounded `RunCaptured` probe execution), `infra/driver/compat` (`LookPath`, `ProbeVersion`, `ProbeExecutable`, `Compatibility[T]` SemVer routing table), `infra/driver/manageddef` (atomic symlink-safe `ManagedDefinitionStore` used solely by `acp` and `tmux`), and narrowed `infra/driver/common` (CLI selectors, tool payload helpers, instruction reading, and generic bounded offset log-tail reader). Each driver exposes a stateless `NewConfigDecoder(...)` (wired before YAML parsing, validating `extra_args` via its default route) alongside its runtime `New(...)` constructor, and owns its CLI version compatibility table (or unversioned executable probe for `acp/generic`) mapping version boundaries to typed operation sets, stable `handler_id` bindings, and `ValidateSaved` restore validator (tolerating unknown JSON fields for forward compatibility).
  - `infra/driver/acp` owns the reusable stdio JSON-RPC 2.0 ACP transport, framing, handshake, session acquisition/resumption, non-blocking submission/steering, in-turn retry scheduling, bounded cancellation, post-bind startup artifact cleanup delegation (`SweepStaleArtifacts`), and the consumer-owned `Profile` / `Session` contract (`generic` and `antigravity`) with optional capability boundaries (`SessionOpener`, `TurnRetrier`, `ManagedDefinitionProfile` using the disjoint `subfleet-acp-<role>-<hash>.md` prefix, `OptionFallbackProfile`, and `StartupCleaner`). `infra/driver/acp/antigravity` owns its backend/role settings (`agents_dir`, `use_agent`, `startup_retry_*`, `verification_retry_*`), private per-launch diagnostic logs under its injected `<state_dir>/acp-logs` directory, startup retry loop, transient verification retry policy, raw notice capture, and vendor option fallbacks.
  - `infra/driver/tmux` owns `HandleEpoch` stamping, `DriverEvent` emission, tmux pane lifecycle and recovery, optional managed-agent materialization/pruning (`subfleet-<role>-<hash>.md` via `ManagedDefinitionProfile`), and opaque per-launch profile runtime state behind `Profile` / `Session`, while `infra/driver/tmux/antigravity` owns its backend/role settings (`data_dir`, `agents_dir`, `use_agent`, `mode`), private launch logs under its injected `<state_dir>/tmux-logs` directory, display label, version routes, `.md` definition rendering, and pure profile observations without importing `internal/usecase/session`. Both `infra/driver/tmux` and `infra/driver/acp` implement `usecase/daemon.ManagedAgentManager`.
- `internal/pkg`:
  - Purpose: shared pure in-memory operations using the standard library, pure value libraries and optionally domain types. File reference resolution uses the home directory supplied at daemon startup.
- `internal/testutil`:
  - Purpose: test-only helpers, including executable filesystem fixtures.

## Component diagram

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    Host["`**Host Agents**
    MCP clients`"]
    Operator["`**Operator / Browser / Watch**
    Web UI, HTTP and TUI`"]
    CLIs["`**Backend CLIs**
    pi, codex, acp, tmux/antigravity`"]
    DB[("`**SQLite WAL**
    state_dir/subfleet.db`")]
    Logs[("`**Log Files / stderr**
    state_dir/logs`")]

    subgraph controllers["Controllers"]
        direction LR
        Bridge["`**controller/bridge**
        Streamable HTTP stdio proxy`"]
        MCP["`**controller/mcp**
        Streamable HTTP handler`"]
        HTTP["`**controller/http**
        Strict REST + SSE + /mcp + web fallback`"]
        Web["`**controller/web**
        Web API + SSE + embedded SPA`"]
        Watch["`**controller/watch**
        bubbletea/v2 TUI`"]
    end

    subgraph usecases["Use Cases"]
        direction LR
        DaemonUC["`**usecase/daemon**
        lifecycle + reload`"]
        MCPUC["`**usecase/mcp**
        MCP orchestration`"]
        CatalogUC["`**usecase/catalog**
        agent grants + probes`"]
        OrchestratorUC["`**usecase/orchestrator**
        auth + init`"]
        StatusUC["`**usecase/status**
        status + wait`"]
        SessionUC["`**usecase/session**
        actors + state + drivers`"]
        WorkflowUC["`**usecase/workflow**
        run operations`"]
        OperatorUC["`**usecase/operator**
        views + history`"]
        WebMonitorUC["`**usecase/webmonitor**
        projects + pagination + SSE`"]
        TranscriptUC["`**usecase/transcript**
        shared pure projector`"]
    end

    subgraph infra["Repositories, Infra, Config, and Drivers"]
        direction LR
        Config["`**internal/config**
        YAML + env loader`"]
        Repo["`**repository/session**
        sessions and history`"]
        Runs["`**repository/workflow**
        saved runs`"]
        Logging["`**infra/logging**
        rotating slog JSONL`"]
        Drivers["`**infra/driver/**
        pi, codex, acp, tmux`"]
    end

    Host -->|MCP stdio| Bridge
    Bridge -->|MCP HTTP| HTTP
    Operator -->|TUI| Watch
    Watch -->|Operator HTTP and SSE| HTTP
    Operator -->|Web UI local or LAN| Web
    Operator -->|Operator HTTP and SSE| HTTP

    HTTP -->|fallback web handler| Web
    Web -->|MonitorUsecase| WebMonitorUC
    Web -->|ReloadUsecase| DaemonUC
    WebMonitorUC -->|SessionQueryRepository| Repo
    WebMonitorUC -->|SessionSource| SessionUC
    WebMonitorUC -->|Projector| TranscriptUC
    Watch -->|Projector via usecase/watch| TranscriptUC

    HTTP -->|http.Handler wired by app| MCP
    HTTP -->|Reload use case| DaemonUC
    HTTP -->|CatalogUsecase| CatalogUC
    HTTP -->|OperatorUsecase| OperatorUC
    MCP -->|Usecase| MCPUC
    MCPUC -->|Orchestrators| OrchestratorUC
    MCPUC -->|Status| StatusUC
    MCPUC -->|Sessions| SessionUC
    MCPUC -->|Catalog| CatalogUC
    MCPUC -->|Workflows| WorkflowUC
    WorkflowUC -->|Catalog| CatalogUC
    WorkflowUC -->|Repository| Runs
    SessionUC -->|WorkflowSupport| WorkflowUC
    OperatorUC -->|WorkflowDiagnostics| WorkflowUC

    DaemonUC -->|ConfigLoader| Config
    DaemonUC -->|SessionLifecycle| SessionUC

    DaemonUC -->|CatalogLifecycle| CatalogUC
    DaemonUC -->|ManagedAgentManager| Drivers
    DaemonUC -->|*slog.LevelVar| Logging
    OperatorUC -->|SessionSource| SessionUC
    OrchestratorUC -->|WriteFaultReader| SessionUC
    StatusUC -->|LiveObserver| SessionUC

    SessionUC -->|CatalogPolicy| CatalogUC
    SessionUC -->|SessionRepository| Repo
    OrchestratorUC -->|Repository| Repo
    StatusUC -->|SessionReader| Repo
    OperatorUC -->|SessionQueryRepository| Repo
    OperatorUC -->|RunQueryRepository| Runs
    SessionUC -->|Driver + DriverEvent chan| Drivers
    CatalogUC -->|AvailabilityChecker| Drivers

    Repo -->|Writer + Reader WAL| DB
    Repo -->|AssignmentWriter| Runs
    Runs -->|Shared WAL| DB
    Logging -->|rotating JSONL / stderr| Logs
    Drivers -->|stdio / acp / tmux| CLIs
```

## Overengineering and Overspecification Considerations

- **Overengineering check**:
  - Two-level per-session concurrency (lazy actor goroutine + serialized command-worker goroutine with non-blocking in-actor queue) + single session-scoped `DriverEvent` channel with `Ack chan error`: justified as the minimal deadlock-free mechanism keeping SQLite commits and state transitions single-threaded per session while drivers execute synchronous durability barriers mid-call (`Launch`, `Send`, `Interrupt`).
  - Dual-pool SQLite WAL (`writer` `SetMaxOpenConns(1)` + `reader` `query_only=1`) with embedded transactional Goose migrations and split launch/driver JSON columns: justified to eliminate `SQLITE_BUSY` write-upgrade failures, enforce per-connection `foreign_keys`, allow concurrent SSE/operator reads, keep cold managed-agent references queryable without violating driver opacity, and initialize a consistent schema before serving.
  - Split `oapi-codegen` passes (full spec for `types`/`client`; `exclude-tags: [streaming]` for `strict-server`): justified by future Operator API growth (Web UI, management endpoints) paired with unbuffered SSE/JSONL streaming on the same `http.ServeMux`.
  - Direct injection of stdlib `*slog.LevelVar` into `usecase/daemon`, direct `map[driver.Kind]...` wiring in `internal/app`, and direct `map[driver.ProfileKind]ProfileRegistration` injection into `infra/driver/tmux`: eliminates wrapper interfaces and registry boilerplate.
  - `ManagedAgentManager` implemented only by `infra/driver/tmux` and `infra/driver/acp` (with optional `ManagedDefinitionProfile` on ACP profiles): avoids no-op boilerplate on `infra/driver/pi`, `infra/driver/codex`, and `infra/driver/acp/generic`.
  - No distributed locks, message brokers, write-behind event caches, multi-tier write-fault fallback journals, or remote auth are included because `subfleet` is a local single-daemon developer tool.
- **Overspecification boundaries left to implementers**:
  - Exact SQLite table DDL, column lengths, and secondary index definitions inside `internal/repository/sqlite/migrations/`.
  - Exact TypeSpec file organization under `api/operator/`.
  - Internal channel buffer sizes, backoff timings, and polling intervals inside each driver.
  - Visual layout, keybindings, and styling of the `bubbletea/v2` TUI in `controller/watch`.

## Folder structure

```txt
- cmd/ - new; process entry points with minimal wiring code
  - subfleet/ - CLI argument parsing, process env loading (`internal/config/env`), and dispatch to `serve`, `mcp`, `watch`, `setup`, and `hook`
- api/ - external API specifications and generated wire code (`*.gen.go`)
  - operator/ - TypeSpec definitions, OpenAPI spec, `types.gen.go`, `client.gen.go`, `server.gen.go` (`exclude-tags: [streaming, web]`), and `webapi/server.gen.go` (`include-tags: [web, reload]`, `exclude-tags: [streaming]`)
- web/ - React 19 + TypeScript + Ant Design 6 + Vite 8 + Biome SPA source building embedded static assets into `internal/controller/web/dist/`
- internal/ - private application packages
  - app/ - dependency wiring, `internal/infra/logging` setup, startup and 4-phase graceful shutdown
  - config/ - daemon YAML loader, shared `orchestrator:` validation, and `DriverConfigDecoder`/`ServerConfigDecoder`/`OrchestratorClientConfigDecoder` contracts
    - env/ - YAML-free process env vars, default paths/ports/URLs, and `ResolvePath`
    - fields/ - reusable YAML `Fields` mapping decoder and strict `ReadFile`
    - watch/ - `watch.theme` YAML preference loader (`ThemePreferences`, `LoadThemePreference`)
  - domain/ - pure domain models, value objects, and domain errors (zero serialization tags)
    - client/ - shared orchestrator client names (`Antigravity`, `Claude`, `Codex`, `Pi`), `SubfleetServerKey`, and hook event constants (`EventSessionStart`, `EventCompact`, `EventPostTool`, `EventPreInvocation`)
    - config/ - immutable runtime configuration model (`Config.ServerDriverSettings`, backend/agent settings as opaque `[]byte`)
    - session/ - caller `Identity`, `Origin`, `Credentials`, `RejectionReason`/`RejectionError`, session status, turns, settlements, failure facts, and committed `HistoryEvent` records
    - catalog/ - availability states
    - workflow/ - graph compilation, stage and route rules, `OperationError`, and workflow operation sentinels (`ErrWorkflowsUnavailable`, etc.)
    - driver/ - driver kind, profile kind, `AgentReference`, `SavedLaunch`, and `LaunchSelection` value objects
  - usecase/ - business scenarios and consumer-owned dependency interfaces
    - daemon/ - serialized reload, managed-agent sweep, log-level reload, shutdown phases
    - mcp/ - MCP application-scenario orchestrator (discovery/init/previews, delegation, workflows)
    - catalog/ - current grants, single-source `Init` capability, atomic `StartupCatalog`/`InitCatalog`, agent discovery, availability probing
    - workflow/ - authorization, continuation and diagnostics
    - orchestrator/ - agent authentication (`Identify`, `IdentifyForDiscovery`, `VerifyOrchestrator`) and orchestrator credential issuance (`Initialize`, `InitializeForStartup`)
    - status/ - owner-scoped status and wait queries (`Status`, `Wait`)
    - hook/ - daemon-side client hook responses (`SessionStart`, `Restore`) with consumer-owned inter-usecase DTOs
    - session/ - `SessionManager` (live overlay, broadcast/SSE wakeups, managed-agent selection gating), lazy actors + command workers, `DriverEvent` and driver contracts (`driver_contract.go`, `driver_event.go`, `driver_errors.go`), turn execution, serialized workflow-event journaling, idle TTL, recovery
    - operator/ - operator session and run projections, SQLite project watch queries + write-fault overlay merge, history streaming
    - setup/ - host-client setup orchestration (`Service`, `Installer`, untagged `Options`/`Action`)
      - antigravity/ - Antigravity setup rules, ownership checks, and install/uninstall/dry-run planning
      - claude/ - Claude Code setup rules, agent-name/ownership validation, and install/uninstall/dry-run planning
      - codex/ - Codex setup rules, profile validation, `hooks.state` diffing, and rollback policy
      - pi/ - Pi setup rules, `agent_name` syntax validation, ownership checks, and install/uninstall/dry-run planning
    - clienthook/ - provider-neutral client hook orchestration (`SessionStart`, `RecordToken`, `Restore`, pseudo-XML formatting)
    - bridge/ - stdio MCP bridge session lifecycle, single-flight unknown-session recovery, and disconnect teardown
    - transcript/ - shared pure in-memory transcript projector (`*Projector`) used by `watch` and `webmonitor`
    - webmonitor/ - fleet-wide project grouping, paginated per-project session queries, live overlay, and unified per-tab SSE stream
    - watch/ - `subfleet watch` data loading, SSE/polling subscriptions, and `viewdata` adaptation of `*transcript.Projector`
  - controller/ - thin external input/output adapters and transport validation
    - http/ - loopback HTTP server, strict `/api/v1/...` + `/health` handlers, dedicated streaming handler for `/api/v1/sessions/{id}/events`, `/mcp` handler mount, and fallback delegation to `controller/web`
    - web/ - fail-closed Web Monitoring REST/SSE/reload controller and embedded static SPA (`//go:embed dist`)
    - mcp/ - thin shared `*mcp.Server` Streamable HTTP transport and presentation adapter delegating all 16 MCP operations to `controller/mcp.Usecase`
    - bridge/ - thin stdio `mcp.IOTransport` / `mcp.Connection` framing and JSON-RPC error sanitization delegating to `usecase/bridge`
    - setup/ - thin CLI setup controller validating options and formatting `[]Action` output
    - hook/ - thin fail-open runtime hook dispatch (`Adapter`, `Registry`, `RunHook`)
      - antigravity/ - Antigravity hook stdin/stdout JSON envelope codec
      - claude/ - Claude Code `session-start` and `post-tool` (with `agent_id` subagent filtering) stdin/stdout JSON envelope codec
      - codex/ - Codex `session-start` and `post-tool` stdin/stdout JSON envelope codec
      - pi/ - Pi `session-start`, `compact`, and `post-tool` stdin/stdout JSON envelope codec
    - watch/ - `bubbletea/v2` interactive terminal monitor and viewport cache
      - viewdata/ - leaf untagged TUI view-model and response-aggregate types shared with `usecase/watch`
      - theme/ - theme catalog, WCAG contrast adaptation, Glamour/Chroma styling, ANSI primitives (`Clean`, `SingleLine`)
      - render/ - pure entity/card/row renderers
  - repository/ - persistence adapters
    - sqlite/ - generic WAL pools, transaction runner, and schema lifecycle
      - migrations/ - embedded SQL schema (`//go:embed migrations/*.sql`)
    - visibility/ - recursive CTE SQL filters for workspace-scoped delegation visibility
    - session/ - session records, inspection and history
    - workflow/ - run storage and conditional updates
    - hookstate/ - `syscall.Flock`-serialized atomic JSON store (`hook-state.json`) for `usecase/clienthook`
  - infra/ - infrastructure I/O adapters, external format codecs, and backend drivers
    - logging/ - rotating JSONL `slog.Handler` (stripping screen snapshots) and stderr foreground output
    - loopbackhttp/ - shared loopback URL validation and proxy-free, redirect-rejecting `*http.Client` builder
    - mcpwire/ - shared bridge-daemon wire constants (`Path`, bridge headers, `ProtocolAdvice`)
    - projectdir/ - working directory validation, physical path resolution, and Git common directory discovery
      - watch/ - CLI-only `usecase/watch.ScopeResolver` adapter keeping `internal/app` isolated from `watch` and TUI packages
    - antigravity/ - stateless Antigravity `.md` agent YAML frontmatter codec (`RenderAgentDefinition`, `EffectiveTools`)
      - config/ - `orchestrator.clients.antigravity` YAML schema decoder
      - checkpoint/ - JSONL transcript `CHECKPOINT` reader for `usecase/clienthook`
    - claude/ - stateless Claude Code `.md` agent YAML frontmatter codec (`RenderAgentDefinition`, `BuiltinAgentToolName`)
      - config/ - `orchestrator.clients.claude` YAML schema decoder
    - codex/ - Codex configuration codecs
      - config/ - `orchestrator.clients.codex` YAML schema decoder
    - pi/
      - config/ - `orchestrator.clients.pi` YAML schema decoder
    - setup/ - shared setup filesystem/command helpers (`AtomicWriteFile`, `ShellQuoteCommand`, `ExpandHomePath`, `ResolveExecutablePath`)
      - antigravity/ - Antigravity `mcp_config.json`, `hooks.json`, and managed orchestrator `.md` file store
      - claude/ - Claude Code `.claude.json`, `settings.json`, and managed `agents/*.md` file store
      - codex/ - Codex `$CODEX_HOME/config.toml` / `hooks.json` / `<name>.config.toml` store and `codex app-server --stdio` RPC adapter
      - pi/ - Pi `mcp.json` and ownership-marked `extensions/subfleet.ts` store, extension renderer, and built-in flag collision checks
    - hookclient/ - loopback `api/operator` HTTP client for `usecase/clienthook`
    - mcpbridge/ - Streamable HTTP (`POST`/`GET`/`DELETE /mcp`) and SSE client for `usecase/bridge`
    - operatorclient/ - loopback Operator HTTP/SSE client for `usecase/watch`
    - driver/ - backend CLI wrappers
      - proc/ - detached POSIX process groups, `AgentEnv`, launch-marker process-tree teardown, and bounded `RunCaptured`
      - compat/ - executable lookup, `--version` probing, and `Compatibility[T]` SemVer routing table
      - manageddef/ - atomic symlink-safe `ManagedDefinitionStore` (used solely by `acp` and `tmux`)
      - common/ - lightweight cross-driver helpers (CLI selectors, tool payloads, instructions, generic offset log-tail reader)
      - pi/ - `pi_rpc` driver orchestration, config decoder, and per-operation algorithm subpackages (`framing/`, `launch/`, `settlement/`, `submission/`)
      - codex/ - `codex_app_server` driver orchestration, config decoder, and per-operation algorithm subpackages (`framing/`, `launch/`, `requests/`, `session/`, `settlement/`, `submission/`)
      - acp/ - reusable stdio JSON-RPC 2.0 ACP driver, managed-agent manager, config decoder, `Profile` / `SessionOpener` / `ManagedDefinitionProfile` / `OptionFallbackProfile` / `StartupCleaner` contracts, and per-operation subpackages (`framing/`, `handshake/`, `requests/`, `submission/`, `updates/`)
        - generic/ - baseline standard ACP profile (`Registration()`, `LookPath` probing, no CLI-specific flags or managed files)
        - antigravity/ - consolidated Antigravity ACP profile (`Registration()`, version table, private `--log-file` lifecycle, permissions, tool normalization, outcome classification)
      - tmux/ - `tmux_session` driver, managed-agent manager, config decoder, and `Profile` / `ProfileRegistration` contracts
        - antigravity/ - Antigravity profile registration (no `usecase/session` import), version table, and per-operation algorithm subpackages (`agents/`, `control/`, `discovery/`, `launch/`, `observation/`, `readiness/`, `status/`)
  - pkg/ - shared pure operations without I/O or dependencies on application services
  - testutil/ - test-only helpers
- tests/ - itestkit suite for whole-service scenarios exercised through public MCP and Operator APIs; The root keeps the Go test entry points, embedded assets and suite registration. Test-only packages under `tests/internal/` own the harness, MCP client, Operator HTTP client and driver-specific fixture code. JSONC cases under `tests/cases/` remain grouped by behavior; test data and scripts stay under `tests/fixtures/`. Component tests live beside the code they exercise.
```

## Data Models

All durable data is stored in a single SQLite database (`state_dir/subfleet.db`) using typed columns for indexed/queried attributes, `INTEGER` UTC timestamps (milliseconds or nanoseconds) for exact ordering, and JSON columns (`encoding/json/v2`) for extensible or driver-owned payloads:

- `workflow_runs` (owned by `repository/workflow`): nullable session reference, immediate initiator, original and physical workspace, Git identity, timestamps, status, revision and retry key. The operator query reads the executor from the linked session, not the current role catalog. The expanded definition is immutable. The route and all visits persist separately from it.
- `sequences` (owned by `repository/session`):
  - `name` (TEXT PK, e.g. `orchestrator`, `session`), `last_value` (INTEGER) for atomic monotonic allocation of `orch-N` and global `sf-N` without lexicographical `MAX(id)` bugs.
- `orchestrators` (owned by `repository/session`):
  - `id` (TEXT PK, `orch-N`), `token_hash` (TEXT UNIQUE, SHA-256 verifier), `parent_session_id` (nullable global ID for delegated owners), `initialized_at_ms` (INTEGER), `last_local_seq` (INTEGER).
- `sessions` (owned by `repository/session`):
  - `id` (TEXT PK, global `sf-N`), `orchestrator_id` (TEXT FK -> `orchestrators.id`), `local_session_id` (TEXT, owner-local `sf-N`), `agent` (TEXT), `backend` (TEXT), `driver` (TEXT), `initiator` (TEXT), `cwd` (TEXT), `physical_cwd` (TEXT), `git_common_dir` (TEXT NULL, recorded for Git sessions at creation), `description` (TEXT NOT NULL DEFAULT `''`), `status` (TEXT: `starting|running|idle|suspended|error`), `outcome` (TEXT NULL: `completed|failed|stopped`), `prompt_number` (INTEGER), `last_event_seq` (INTEGER NOT NULL DEFAULT 0), `backend_session_id` (TEXT NULL), `handler_id` (TEXT NULL, mutable active-launch CLI handler binding), `installed_version` (TEXT NULL, mutable active-launch CLI version), `created_at_ms` (INTEGER), `updated_at_ms` (INTEGER), `last_activity_at_ms` (INTEGER), `turn_started_at_ms` (INTEGER), `last_turn_at_ms` (INTEGER, completion time of last settled turn or `turn_started_at_ms`, used for the 24-hour watch window).
  - Constraints: `UNIQUE (orchestrator_id, local_session_id)`.
  - Session-owned JSON columns: `launch_settings_json` (write-once immutable common launch settings: backend, agent, `idle_ttl_seconds`, `depth`, saved role options), `managed_agent_json` (nullable `ManagedAgentSnapshot` queryable directly by `SessionRepository` during `SweepManagedAgents` for cold resumable sessions), `last_failure_json` (structured `FailureFacts`).
  - Driver-owned opaque JSON columns (decoded solely by the owning driver): `driver_launch_json` (write-once immutable driver-specific launch snapshot), `runtime_json` (retained backend resource state), `observation_json` (driver observation checkpoint).
  - Relationships: belongs to one `orchestrators` row; owns many `turn_results` and `session_events`.
- `turn_results` (owned by `repository/session`):
  - `session_id` (TEXT FK -> `sessions.id`), `prompt_number` (INTEGER), `outcome` (TEXT), `response` (TEXT NULL), `failure_json` (TEXT NULL), `completed_at_ms` (INTEGER), `duration_ms` (INTEGER).
  - Primary key: `(session_id, prompt_number)`.
- `session_events` (owned by `repository/session`):
  - `session_id` (TEXT FK -> `sessions.id`), `seq` (INTEGER), `prompt_number` (INTEGER), `kind` (TEXT), `payload_json` (TEXT), `created_at_ms` (INTEGER).
  - Primary key: `(session_id, seq)`.

## Programming Interfaces

Interfaces and their command/response types are owned by the consuming package and verified with compile-time assertions in implementing packages. All exported constructors (`controller/mcp.New`, `controller/http.New`, `infra/logging.New`, `driver/*.New`, etc.) return concrete pointer types while their packages declare compile-time assertions for every implemented interface (including standard-library `http.Handler` and `slog.Handler`). When one provider satisfies multiple consumer interfaces (`usecase/catalog`, `infra/projectdir`), consumers either use distinct method names for distinct views or share `internal/domain/*` / standard-library types to avoid Go method-name collisions:

- `controller/mcp.Usecase` (all 16 MCP discovery, delegation, and workflow operations):
  - Location: `internal/controller/mcp/interfaces.go`
  - Consumer: `controller/mcp`; Provider: `usecase/mcp`.
- `usecase/mcp.Catalog`, `usecase/mcp.Orchestrators`, `usecase/mcp.Sessions`, `usecase/mcp.Status`, `usecase/mcp.Workflows`:
  - Location: `internal/usecase/mcp/interfaces.go`
  - Consumer: `usecase/mcp`; Providers: `usecase/catalog`, `usecase/orchestrator`, `usecase/session`, `usecase/status`, `usecase/workflow`.
- `controller/http.ReloadUsecase`, `controller/http.CatalogUsecase`, `controller/http.OperatorUsecase`, `controller/http.HookUsecase`:
  - Location: `internal/controller/http/interfaces.go`
  - Consumer: `controller/http`; Providers: `usecase/daemon`, `usecase/catalog`, `usecase/operator`, `usecase/hook`.
- `usecase/daemon.SessionLifecycle` (atomic sweep of managed definitions for a driver kind, with a prune callback that receives retained references, `BeginShutdown`, `Close`), `CatalogLifecycle` (`Publish`), `ManagedAgentManager` (wired as `map[driver.Kind]ManagedAgentManager` in `internal/app`), `ConfigLoader`:
  - Location: `internal/usecase/daemon/interfaces.go`
  - Consumer: `usecase/daemon`; Providers: `usecase/session`, `usecase/catalog`, `infra/driver/tmux`, `infra/driver/acp`, `internal/config`.
  - Note: `usecase/daemon` receives concrete `*slog.LevelVar` directly in its constructor (no custom logging interface).
- `usecase/operator.SessionSource` (manager-owned non-blocking coalescing wakeup subscriptions + in-memory live overlay carrying `AttachHint` and active write-fault states), `SessionQueryRepository` (unscoped listings, SQL project watch queries, keyset-paginated event history reads), `RunQueryRepository` (active and recent progress), `ProjectDirResolver`, `WorkflowDiagnostics`:
  - Location: `internal/usecase/operator/interfaces.go`
  - Consumer: `usecase/operator`; Providers: `usecase/session`, `repository/session`, `repository/workflow`, `infra/projectdir`, `usecase/workflow`.
- `usecase/orchestrator.Repository`, `ProjectDirResolver`, `WriteFaultReader`:
  - Location: `internal/usecase/orchestrator/interfaces.go`
  - Consumer: `usecase/orchestrator`; Providers: `repository/session`, `infra/projectdir`, `usecase/session`.
- `usecase/status.SessionReader`, `LiveObserver`:
  - Location: `internal/usecase/status/interfaces.go`
  - Consumer: `usecase/status`; Providers: `repository/session`, `usecase/session`.
- `usecase/hook.Catalog`, `usecase/hook.Orchestrators`, `usecase/hook.SessionStatus`, `usecase/hook.Workflows`:
  - Location: `internal/usecase/hook/interfaces.go`
  - Consumer: `usecase/hook`; Providers: `usecase/catalog`, `usecase/orchestrator`, `usecase/status`, `usecase/workflow`.
- `usecase/session.Driver` (prepare and launch an initial or resumed conversation; validate saved launch data), `RetainedDriver` (recover or release a verified retained resource without launching or sending input), `AgentHandle` (submit input, interrupt, and close a live conversation), `AttachableHandle` (optional capability exposing `AttachHint()` for terminal-backed handles), `SessionRepository` (includes saved agent references for `SweepManagedAgents` and the cold `runtime_json IS NOT NULL` query for retained-resource cleanup), `ProjectDirResolver`, `WorkflowSupport` (task guidance and scoped failure reporting), `CatalogPolicy` (authorization and immutable launch selection for the acting agent and target):
  - Location: `internal/usecase/session/interfaces.go`, `internal/usecase/session/driver_contract.go`
  - Consumer: `usecase/session`; Providers: `infra/driver/*`, `repository/session`, `infra/projectdir`, `usecase/catalog`, `usecase/workflow`.
- `repository/session.AssignmentWriter`:
  - Location: `internal/repository/session/interfaces.go`
  - Consumer: `repository/session`; Provider: `repository/workflow`.
- `usecase/workflow.ActivationText`:
  - Consumer: `usecase/workflow`; Provider: the activation presenter in `controller/mcp`, supplied by `app`.
- `usecase/workflow.Repository`, `ProjectDirResolver`, `Catalog`:
  - Location: `internal/usecase/workflow/interfaces.go`
  - Consumer: `usecase/workflow`; Providers: `repository/workflow`, `infra/projectdir`, `usecase/catalog`.
- `usecase/catalog.AvailabilityChecker`:
  - Location: `internal/usecase/catalog/interfaces.go`
  - Consumer: `usecase/catalog`; Providers: `infra/driver/*` (wired directly as `map[driver.Kind]AvailabilityChecker` in `internal/app`).
- `internal/config.DriverConfigDecoder`, `internal/config.OrchestratorClientConfigDecoder`:
  - Location: `internal/config/interfaces.go`
  - Consumer: `internal/config`; Providers: `infra/driver/pi`, `infra/driver/codex`, `infra/driver/acp`, `infra/driver/tmux` (drivers), and `infra/antigravity/config`, `infra/claude/config`, `infra/codex/config`, `infra/pi/config` (orchestrator clients, wired via `app.OrchestratorClientDecoders()`).
- `infra/driver/acp.Profile` and `infra/driver/acp.Session` (plus optional `SessionOpener`, `ManagedDefinitionProfile`, `OptionFallbackProfile`, and `StartupCleaner`):
  - Location: `internal/infra/driver/acp/interfaces.go`
  - Consumer: `infra/driver/acp`; Providers: `infra/driver/acp/generic`, `infra/driver/acp/antigravity` (wired as `map[driver.ProfileKind]ProfileRegistration` in `internal/app`).
- `infra/driver/tmux.Profile` and `infra/driver/tmux.Session` (plus optional `ManagedDefinitionProfile`):
  - Location: `internal/infra/driver/tmux/interfaces.go`
  - Consumer: `infra/driver/tmux`; Provider: `infra/driver/tmux/antigravity` (wired as `map[driver.ProfileKind]ProfileRegistration` in `internal/app`).
- `controller/setup.Usecase`, `usecase/setup.Installer`, `usecase/setup/antigravity.Store`, `usecase/setup/claude.Store`, `usecase/setup/codex.{Store,AppServer}`, `usecase/setup/pi.Store`:
  - Consumer/Provider chain: `controller/setup` -> `usecase/setup` (+ `antigravity`, `claude`, `codex`, `pi`) -> `infra/setup/{antigravity,claude,codex,pi}`.
- `controller/hook.Runner`, `usecase/clienthook.{DaemonClient,StateStore,CheckpointReader}`:
  - Consumer/Provider chain: `controller/hook` -> `usecase/clienthook` -> `infra/hookclient`, `repository/hookstate`, `infra/antigravity/checkpoint`.
- `controller/bridge.Usecase`, `usecase/bridge.Upstream`:
  - Consumer/Provider chain: `controller/bridge` -> `usecase/bridge` -> `infra/mcpbridge`.
- `controller/watch.{Usecase,Session,Journal,Subscription}`, `usecase/watch.{ClientOpener,OperatorClient,Subscription,ScopeResolver}`:
  - Consumer/Provider chain: `controller/watch` -> `usecase/watch` -> `infra/operatorclient`, `infra/projectdir/watch`.

## Contracts

- **MCP Tool Contract**:
  - Type: stdio (`subfleet mcp`) with internal Streamable HTTP (`/mcp`) to the daemon.
  - Operations: seven `subagent_*` tools and, with a catalog, six `workflow_*` tools plus prompt discovery and preview.
  - Tool descriptions, input fields, outputs and tool errors: [MCP tool contract](mcp-contract.md).
  - Location: `internal/controller/mcp/`.
- **Operator HTTP API**:
  - Type: REST (strict `oapi-codegen`) + dedicated streaming SSE/JSONL over loopback HTTP (`127.0.0.1`).
  - JSON REST endpoints (`server.gen.go` `StrictServerInterface` with `exclude-tags: [streaming]`; `client.gen.go` `ClientWithResponses`): `GET /health`, `GET /api/v1/agents`, `GET /api/v1/sessions`, `GET /api/v1/workflow-runs`, `GET /api/v1/workflow-errors` (optional `agent`, `project` and `git_common_dir` filters), `POST /api/v1/reload`, `POST /api/v1/hooks/session-start`, `POST /api/v1/hooks/restore`.
  - Streaming endpoint (dedicated `http.Handler` in `controller/http`; raw `Client` from `client.gen.go` in `infra/operatorclient`): `GET /api/v1/sessions/{id}/events` (`Accept: application/x-ndjson` or omitted/`*/*` bounded chunked JSONL snapshot, or `Accept: text/event-stream` live SSE stream).
  - Session, run, history and workflow error queries intersect workspace filters with the exact, case-sensitive recorded initiator. This is the external label `orchestrator` or the role that launched the session. A role's current grants and catalog membership do not affect inspection. The monitor sends the same filter when it reconnects to a journal.
  - Each JSONL line or SSE data field carries the generated `HistoryEvent` with a typed `HistoryPayload`. The repository decodes committed rows to history facts, retaining recorded empty or false values. The HTTP publisher maps those facts to public fields for both formats; `watch` reads the generated record, not SQLite JSON. An event with no facts has payload `{}`. Failure text and any saved pane screen are separate members.
  - Location: `api/operator/` (TypeSpec -> OpenAPI -> `oapi-codegen` `types.gen.go`, `client.gen.go`, `server.gen.go`, and `webapi/server.gen.go`).
- **Web Monitoring API and Embedded SPA**:
  - Type: REST (strict `oapi-codegen` `webapi.StrictServerInterface` with `include-tags: [web, reload]`, `exclude-tags: [streaming]`) + unified per-tab SSE (`GET /api/v1/web/stream`) + embedded static SPA (`//go:embed dist` from `web/`).
  - Endpoints: `GET /api/v1/projects`, `GET /api/v1/projects/{projectKey}/sessions`, `GET /api/v1/sessions/{id}`, `GET /api/v1/web/stream` (`fleet_changed`, `session_updated`, `session_missing`, atomic `transcript_patches` with SSE `id:`), and `POST /api/v1/reload`.
  - Served via loopback fallback delegation on `controller/http` in default local-only mode, or also on a dedicated fail-closed TCP listener (`server.web`) that never mounts `/mcp`, `/api/v1/hooks/*`, or unrelated Operator routes.
  - Location: `api/operator/webapi/`, `internal/controller/web/`, `web/`.
- **Driver Event Stream**:
  - Type: in-process unidirectional session-scoped channel (`chan<- DriverEvent`) carrying concrete discriminated `usecase/session.DriverEvent` structs (`Kind DriverEventKind` checked by `exhaustive`, `HandleEpoch uint64`, `mo.Option[...]` payloads, constructed via variant constructors such as `NewTurnAcceptedEvent` for `exhaustruct_v5` ergonomics).
  - The driver distinguishes a confirmed process exit (`ProcessExit`) from loss of the observation stream (`ObservationLost`). The event types are defined in `internal/usecase/session/driver_event.go`.
  - Durability-critical variants carry `Ack chan error` (buffer 1) so the driver waits on `<-ev.Ack` or `<-ctx.Done()` until the session actor commits to SQLite (or receives `ErrStaleHandle` if the handle epoch is stale).
  - Location: `internal/usecase/session/`.

## Key Behavior

Each workflow request uses one immutable publication of definitions and grants. External clients share standalone runs. A delegated session owns at most one active run. The session reference alone scopes run access, including guarded writes: null selects standalone work. Start keys are unique across all standalone directories or within one delegated session. An exact retry reads the saved run before applying new-start grants or checking the directory. Changes require the active revision; a conditional update and any replacement commit together. Session workers obtain guidance before follow-ups and preserve accepted conversations if lookup fails.

Launch selection takes the target role and optional initial workflow from one catalog generation. The session repository reserves the session and any assignment in one transaction. The first ordinary message carries the saved activation. Until acceptance commits, the session tracks the pending run for recovery. A terminal failure or stop before acceptance prevents delegated access and marks the assignment failed in the same commit, even without a current catalog. The session use case reports transaction failures to the workflow error view with the original scope, even if reservation rolled back.

The bridge reads the optional global session ID once. Every internal request carries the fixed bridge marker and the same optional ID. SDK bearer middleware binds a nonempty user ID to the negotiated transport so later requests cannot change context. Only an unknown transport session permits reinitialization and a single retry before dispatch.

The session use case resolves the delegated executor, origin and depth from SQLite for each privileged operation. A non-null committed turn start time proves first acceptance. A still-starting session can retry unless a live write fault invalidated its reservation. A native ID alone cannot authorize delegation or resume. An owner token is valid only in its original external context or its exact parent session. Changes to grants affect new discovery and launch, not existing ownership.

The worker gives the driver original input and extra context separately. Drivers preserve recognized native commands and use the composed ordinary message for submission and native echo matching. The actor journals the original input and preserves all fields of recorded tool calls and results, including during recovery.

Internal failures retain their causes until serialization. Operator responses and logs use the original diagnostic text. The MCP controller chooses advice from the action, refusal reason and delivery facts, independently of that text. The bridge distinguishes that advice from SDK errors raised before dispatch, which can quote raw arguments. It reports those diagnostics and transport failures on stderr, keeping the JSON-RPC response correlated with the caller's request.

- **Deadlock-free lazy session actor, manager-owned registries, and race-free handoff**:
  - During startup, the session manager selects inspection for cleanup, settled reattachment, active observation, or a read-only drain of interrupted work. It calls the retained-resource driver directly and activates local actors and watchers only after reconciliation succeeds. During normal operation actors are spawned lazily on `subagent_start`, `subagent_send`, or explicit `subagent_stop` of a cold session with `runtime_json IS NOT NULL`. Startup restore also transitions any persisted `status = 'idle'` sessions (`runtime_json IS NULL`) to `suspended` after an ungraceful daemon exit; `usecase/status` reads cold `suspended`/`error` sessions with no retained resource directly from SQLite (`SessionReader`) for `subagent_status`/`subagent_wait` and subscribes to `SessionManager` via `LiveObserver`.
  - Both `subagent_wait` broadcast notifications (a manager-level swap-and-close broadcast channel subscribed *before* inspecting batch state in SQLite/overlay via `LiveObserver`) and per-session SSE coalescing wakeup subscriptions (keyed by global `session_id`) live in `SessionManager`, independent of lazy actor lifetime.
  - Manager-to-actor command handoff is atomic under `manager.mu` (storing each actor's pending command slice and `closed` flag under `manager.mu` with a cap-1 wakeup channel, checking `len(pending) == 0` before setting `closed = true` and deleting from `manager.actors` under the same lock), preventing lookup-vs-eviction deadlocks.
  - Each active session runs one actor goroutine (the sole reader of `events chan DriverEvent` and sole owner of mutable state and SQLite commits) and one serialized command-worker goroutine executing long-running driver I/O (`Launch`, `Send`, `Interrupt`, `Close`, `ReleaseResource`). Handle-lifetime context (used by the live observer and canceled on detach/close) is separate from per-command context (`sendCtx`, passed to `Send` and canceled on `subagent_stop`/shutdown). Drivers serialize `TurnAccepted` emission ahead of any `Output`/`TurnSettled` events from background protocol readers on `events`.
  - Commands flow from the actor to the stateless command worker through a non-blocking in-actor queue plus a worker-idle signal in the actor's `select` loop. `Launch` jobs and their worker results carry `HandleEpoch`: if a fast `ProcessExit` or mid-`Launch` write fault already bumped `actor.handleEpoch` before `workerDone` arrives, the actor discards the handle and dispatches its `Close` to the command worker (never closing inline on the actor goroutine). When `Launch` fails (canceled or non-canceled) with retained `runtime_json`, or when `Send` is canceled, the worker returns to the actor, which dispatches an explicit `Release` job using a bounded detached context and, for a cold resource, its saved launch and opaque runtime identity. The release job invokes `AgentHandle.Interrupt` (the sole producer of `drainedEvents`) only on explicit `subagent_stop` of an active turn without prior failure, then runs `AgentHandle.Close` (or `RetainedDriver.ReleaseResource`) and returns `(drainedEvents, released, cleanupErr)` to the actor, which owns clearing or retaining `runtime_json` in SQLite.
  - Every launched `AgentHandle` has a monotonic `handleEpoch`. While explicit stop drains the exact retiring handle, the actor may still apply its final observations, including natural settlement, unless a storage fault already detached it. It rejects new input from that handle and events from obsolete handles, replying `ErrStaleHandle` to rejected barriers. When an `AgentHandle` implementing `AttachableHandle` attaches, the actor records its `AttachHint()` in `SessionManager`'s live overlay and clears it on detach.
  - On a mid-turn SQLite write fault, the actor returns the error on `ev.Ack`, detaches the active handle (bumping `handleEpoch`, canceling its context, and dispatching `Close` to the command worker), settles the turn as `failed` in memory, and pins the actor in memory (exposing the failed state via the live overlay) until a subsequent durable write succeeds or daemon shutdown.
  - An actor is evicted under `manager.mu` only when it has no live handle, `workerBusy == false`, no pending commands, and no uncommitted write-fault state.
- **Transactional dual-pool SQLite WAL**:
  - `repository/sqlite` initializes and migrates the writer `*sql.DB` first (`SetMaxOpenConns(1)`, `_txlock=immediate`, per-connection DSN `_pragma` ordered with `busy_timeout=5000` first, then `journal_mode=WAL`, `synchronous=NORMAL`, `foreign_keys=1`), and then opens the concurrent reader `*sql.DB` (`SetMaxOpenConns(N)`, per-connection DSN `_pragma` for `busy_timeout=5000`, `query_only=1`, `foreign_keys=1`, without write PRAGMAs).
  - Session metadata updates, `last_event_seq` increments, turn results, and event inserts commit in one atomic transaction.
- **SQLite initialization**:
  - The Goose library applies numbered, embedded SQL migrations from `internal/repository/sqlite/migrations/` before the daemon starts listening. Goose records each version in `goose_db_version` in the same transaction as the schema change. This table is the only version store. If the recorded version is higher than the highest embedded migration, startup fails without applying SQL or changing the schema. The daemon runs only forward migrations and needs no external migration command.
  - `launch_settings_json` and `driver_launch_json` are write-once immutable after session creation; driver-owned JSON blobs (`driver_launch_json`, `runtime_json`, `observation_json`) are opaque bytes decoded solely by the owning driver.
- **Unified operator read model and non-blocking SSE/JSONL streaming**:
  - Unscoped and project-scoped session listings execute against the SQLite reader pool, matching the Git common directory by exact equality when requested, performing nested-root deduplication (for `root == "/"`, matching `substr(physical_cwd, 1, 1) = '/'`; for all other normalized `root` values with trailing slashes stripped, `BINARY` range predicates `physical_cwd = ? OR (physical_cwd > root||'/' AND physical_cwd < root||'0')`) and exact initiator filtering in SQL *before* applying the 24-hour watch window (`COALESCE(last_turn_at_ms, updated_at_ms)`) and `LIMIT 20` on inactive sessions, then merging the live overlay (`AttachHint` and any active write-fault states) from `SessionSource`.
  - The workflow repository applies the same scope to active and recently closed runs without reading private definitions. Joining the linked session for executor attribution does not limit runs to the session discovery window. The monitor refreshes sessions, runs and recent workflow errors independently under the same filters. It keeps the selected journal separate from those views and resumes its stream from the last applied sequence even after discovery omits the session. A live write fault belongs to the session summary because the failed write may have left no journal event.
  - JSONL history snapshots (`Accept: application/x-ndjson` or omitted/`*/*`) stream using HTTP/1.1 chunked transfer encoding over short keyset-paginated SQLite read transactions (`seq > ? AND seq <= max_seq LIMIT N`) so paused clients never pin WAL checkpoints.
  - SSE readers subscribe to a manager-owned non-blocking coalescing wakeup channel (`chan struct{}` capacity 1) on `usecase/operator.SessionSource`, reading committed rows from the SQLite reader pool (`WHERE session_id = ? AND seq > ?`) so a slow `watch` terminal never stalls a session actor.
- **Config reload and atomic managed-agent sweep**:
  - Reloads are serialized in `usecase/daemon`. The daemon validates the complete candidate, including driver-owned option conflicts, and materializes its managed definitions before publishing it. Validation does not probe executable availability. The terminal driver only prunes files the current daemon exclusively installed and can still identify as unchanged. It does not claim existing files, even when their names and bytes match. It compares retained targets by file identity so directory aliases do not break retention.
  - On `subagent_start`, `SessionManager` acquires its selection gate *before* reading the active launch configuration from `CatalogPolicy` and holds the gate only through `Driver.PrepareLaunch` and in-flight agent reference registration (releasing before slow `Driver.Launch`). `SweepManagedAgents` uses the same gate to collect selected references before querying saved references for the terminal driver. The terminal driver interprets both bindings and decides which files they protect. The driver also protects current role selections. A native agent name can reference a file without generating it; saved launch data protects that name even for cold conversations.
- **CLI version compatibility**:
  - Each driver owns an immutable `common.Compatibility[T]` table mapping lower semantic-version boundaries to typed executable operation sets. Probing (`CheckAvailability`, `PrepareLaunch`, `PrepareResume`) selects the greatest boundary not above the installed CLI version (falling back to the oldest route below the lowest boundary when any configured minimum is satisfied) and attaches an unverified-version warning when the installed version is absent from the route's verified list. Drivers persist `(handler_id, installed_version)` in `sessions.handler_id` and `sessions.installed_version` on initial launch and on every relaunch before spawning the process, and resolve saved bindings by `handler_id` (`ValidateSaved`, `Launch`, `Recover`) so surviving resources restore with the exact operations that launched them. Live handles and protocol loops receive their resolved operation set before any background goroutine starts.
- **Ordered 4-phase graceful shutdown (orchestrated by `internal/app`)**:
  1. Phase 1: `app.Serve` calls `daemon.BeginShutdown()` to close reload and session-work admission, then `mcpController.BeginShutdown()` to close MCP admission and cancel in-flight tool handlers. `app.Serve` cancels the shared HTTP context to stop open SSE streams and other cancellable requests, and starts closing SDK sessions asynchronously. Admitted reload computation is detached from that context.
  2. Phase 2: stop accepting connections and drain ordinary HTTP requests for the usual grace period. If it expires, close remaining ordinary connections. On protected HTTP/1.x reload connections, wait for the server to flush or close the connection; `ConnState` signals that transition, not peer receipt. The write deadline starts at the headers, after the generated visitor has encoded the response.
  3. Phase 3: run a final close sweep of any `mcp.ServerSession` initialized just before Phase 2 and drain in-flight MCP handlers, then call `daemon.Close(ctx)` to wait for admitted reloads before draining resident actors and releasing resources retained by cold sessions. Catalog probes are joined by their request handlers.
  4. Phase 4: close SQLite reader and writer pools and flush `internal/infra/logging`.

## Configuration

- **Process/CLI environment variables**: `SUBFLEET_CONFIG` selects the configuration file. The bridge checks `SUBFLEET_SESSION_ID` separately so that absence selects external access and an empty value fails.
- **Daemon configuration** (loaded from reloadable YAML file via `internal/config` into `internal/domain/config`):
  - `server`: `host` (`127.0.0.1`), `port` (default `7337`), optional `web` (`host`, `port` defaulting to `7338` when a dedicated listener is configured), `state_dir`, `idle_ttl_seconds`, `max_depth`, `log_level`, `log_max_size_mib` (positive integer, default `10`), `log_max_archives` (positive integer, default `3`), plus driver-owned server fields (`server.tmux_socket` validated by `infra/driver/tmux` even when no tmux backend is configured).
  - `backends`: driver `type`, optional `profile`, executable `bin`, `extra_args`, `env`, and driver/profile-specific backend settings validated by `DriverConfigDecoder` and carried as opaque JSON bytes.
  - `orchestrator`: optional top-level grants for roles and workflows (each defaulting to all configured targets), shared orchestrator profile settings (`agent_name`, `instructions`, `instructions_file`), and strictly validated client-specific subsections under `orchestrator.clients.<client>` (`antigravity`, `claude`, `codex`, `pi`) validated by `OrchestratorClientConfigDecoder`.
  - `agents`: launchable roles with their own grants, each defaulting to none. Roles bind a backend with description, model, thinking/effort, instructions, YAML-relative `instructions_file`, tool filters, tags, optional `idle_ttl_seconds`, and driver-specific per-agent options validated against the selected backend and carried as opaque JSON bytes.
  - `workflows_dir`: optional directory of workflow definitions. Validation and literal prompt expansion precede publication; omission disables workflow requests without changing saved runs.
- **Restore validation**: persisted `launch_settings_json`, `driver_launch_json`, and `runtime_json` are validated on startup via `Driver.ValidateSaved` without applying YAML-only defaults or path normalization. Start with an empty state directory for a new installation; recovery applies to the same version.
- **Reload behavior**: listener address, `state_dir`, and log rotation limits remain fixed after startup; `POST /api/v1/reload` reads the startup YAML path and updates discovery, agent permissions, managed agents, the log level and settings for new launches, including the tmux socket. Existing conversations keep their saved launch settings. A request accepted before shutdown finishes independently of the connection. The `200` response with `{"applied":true}` confirms that the candidate was published, even if a later reload has already superseded it; if the sweep fails, the same response also includes `warning` with the original error, independently of log level. The daemon logs that error at warning severity under the active threshold. Validation and materialization failures log at error level and return `400` with the original error and leave the active snapshot unchanged. A valid local reload request dispatched after admission closes returns `503` with a JSON error.
  - **Access**: discovery and launch use the acting agent's current grants. Operator reads use the stored initiator and workspace, never current grants. Reload cannot invalidate an open stream. The monitor retains the selected session and last applied cursor independently of the discovery window.

## Non-Functional Considerations

- **Reliability**: Dual-pool SQLite WAL with per-connection `foreign_keys = 1` and `busy_timeout = 5000`; detached POSIX process groups (`Setpgid`) with escalating `SIGTERM` -> `SIGKILL` termination; explicit crash recovery and adoption.
- **Scaling and performance**: Local single-machine workload (tens of concurrent subagent sessions). Dedicated writer and reader pools allow unblocked operator/SSE reads during active session writes; SQLite indexes on `physical_cwd`, `last_turn_at_ms`, and `(session_id, seq)` serve project watch queries and incremental history reads without archive scans.
- **Security**: Loopback-only primary listener (`127.0.0.1`) with strict `Host` and `Origin` header validation for MCP, hooks, and Operator APIs; optional dedicated `server.web` listener is fail-closed (never mounting `/mcp`, `/api/v1/hooks/*`, or non-web Operator routes), enforces loopback IPv4/IPv6 authority checks in `local` mode and Go stdlib `http.NewCrossOriginProtection()` in `lan` mode, and serves all Web UI responses with strict CSP (`script-src 'self'`), `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, and DOMPurify Markdown sanitization; owner verification by SHA-256 digest and connection context; the public bridge marker and global session IDs do not authenticate local processes; `HOME` environment variable never overwritten. Logs and history are local operator data preserving original errors and recorded tool inputs/outputs.
- **Observability**: Global `log/slog` with context (`slog.InfoContext`, `slog.WarnContext`, `slog.ErrorContext`), constant log messages with structured attributes, rotating JSONL log file in `state_dir` via `internal/infra/logging` (omitting raw terminal screen snapshots), optional foreground stderr output, and hot-reloadable log severity via `*slog.LevelVar`.

## Architectural Decisions

- `DEC.01`: **Lazy two-level per-session actor + command worker with manager-owned registries and session-scoped discriminated `DriverEvent` channel**:
  - What: drivers emit concrete discriminated `usecase/session.DriverEvent` structs (`Kind` checked by `exhaustive`, `HandleEpoch`, optional `Ack chan error`) into a session-scoped channel consumed by a lazily spawned session actor; long-running driver I/O runs in a serialized command worker; `subagent_wait` and SSE wakeup registries live on `SessionManager` with atomic `manager.mu` command handoff.
  - Why: preserves strict FIFO causal ordering and deadlock-free durability barriers, enforces Dependency Inversion (Go interfaces remain behavioral ports, not data unions), eliminates lookup-vs-eviction races and goroutine leaks on cold historical sessions, and avoids complex multi-method mocks.
  - Alternatives: direct driver callbacks into session state would let a driver re-enter the session while a command was still in progress. The event channel keeps the actor in charge of state changes, including while the command worker waits for a commit. Keeping wait/SSE registries on each actor would drop subscriptions when the actor is evicted. A `gochecksumtype` sealed interface would represent event data as a behavioral port, contrary to `ifaceguard`.
- `DEC.02`: **Dual-pool SQLite WAL with embedded `internal/repository/sqlite/migrations/` and split session/driver JSON columns**:
  - What: persist sequences, orchestrators, sessions, turn results, events and workflow runs in `state_dir/subfleet.db` using `modernc.org/sqlite` with writer-first initialization (`SetMaxOpenConns(1)`, `_txlock=immediate`, `journal_mode=WAL`, `synchronous=NORMAL`) and concurrent reader pool (`query_only=1`), transactional Goose SQL migrations, session-owned `launch_settings_json` + `managed_agent_json`, and driver-owned opaque `driver_launch_json`.
  - Why: a reader sees a completed turn and its final history event together or neither, including after a daemon restart. The dedicated writer prevents `SQLITE_BUSY` write-upgrade errors. Separate columns keep cold managed-agent references queryable without exposing driver-owned payloads. Embedded migrations keep schema evolution inside `repository/sqlite`.
  - Alternative: one opaque `launch_json` blob was rejected because cold resumable sessions cannot be queried during `SweepManagedAgents`.
- `DEC.03`: **Versioned `/api/v1/...` Operator HTTP API with split `oapi-codegen` passes (`StrictServerInterface` + dedicated streaming handler) and dedicated Streamable HTTP proxy across `controller/bridge`, `usecase/bridge`, and `infra/mcpbridge`**:
  - What: generate `types.gen.go` and `client.gen.go` from the full TypeSpec-emitted OpenAPI spec (including `streaming`-tagged `GET /api/v1/sessions/{id}/events`), generate `server.gen.go` (`StrictServerInterface`) with `exclude-tags: [streaming]`, mount a dedicated streaming `http.Handler` in `controller/http`, serve `/mcp` via one shared `*mcp.Server` (`go-sdk` `v1.9.0+`), and split the stdio MCP bridge into `controller/bridge` (`mcp.IOTransport` framing + error sanitization), `usecase/bridge` (session lifecycle & recovery state machine), and `infra/mcpbridge` (Streamable HTTP + SSE client).
  - Why: provides compile-time safety on request bodies, statuses, and DTOs as the Operator API expands (for example, for a future Web UI), avoids duplicate `http.ServeMux` routes or dead strict-server methods, preserves unbuffered SSE/chunked JSONL streaming, and avoids relying on unexported `go-sdk` client hooks in the stdio bridge.
  - Alternatives: non-strict `ServerInterface` everywhere (loses compile-time checks as API grows) or raw `mcp.StreamableClientTransport` pass-through in `controller/bridge` (breaks `Mcp-Protocol-Version` and standalone GET SSE because `sessionUpdated` is unexported).
- `DEC.04`: **Pure runtime configuration model in `internal/domain/config` and direct `*slog.LevelVar` injection with `internal/infra/logging`**:
  - What: place immutable runtime config structs (with opaque JSON bytes for driver settings) in `internal/domain/config`, keep `internal/config` strictly as the loader/validator, place the rotating `slog.Handler` in `internal/infra/logging`, and pass `*slog.LevelVar` directly into `usecase/daemon`.
  - Why: eliminates `internal/config <-> usecase/daemon` and `internal/pkg <-> usecase/daemon` import cycles while avoiding unnecessary wrapper interfaces over `log/slog`.
  - Alternatives: putting config structs in `internal/config` or the rotating logger in `internal/pkg` (causes compile-time import cycles and mixes stateful I/O adapters with stateless utilities).

## Architecture Risks

- **SQLite write contention under heavy event bursts** (impact: LOW): multiple active sessions emitting rapid tool/text events share one writer pool. Mitigation: batch event inserts per observation tick in the session actor and configure `_txlock=immediate` + `busy_timeout=5000`.
- **Driver goroutine leak on canceled durability barrier or stale handle** (impact: MEDIUM): if a session stops, shuts down, or replaces a handle while a driver waits on `<-ev.Ack`, the driver goroutine could block forever. Mitigation: every send to `events` and every wait on `ev.Ack` selects on `<-ctx.Done()`, and the actor replies `ErrStaleHandle` on non-nil `ev.Ack` for stale-epoch events.
- **Multi-consumer interface collisions under `ifaceguard`** (impact: MEDIUM): providers serving multiple consumers (`usecase/catalog`, `infra/projectdir`) cannot declare identical method names with differing consumer-owned types. Mitigation: use distinct consumer-oriented method names per view or share `internal/domain/*` types for identical queries.

## Trade-off/technical debt

- **Pros**: idiomatic deadlock-free Go concurrency, lazy actor lifecycle, atomic persistence with zero CGo, unified SQLite operator read model, versioned strict REST contract ready for Web UI expansion, and strict architectural boundaries enforced by `ifaceguard`.
- **Cons**: SQLite database files are binary (require `sqlite3` CLI for manual inspection); maintaining two `oapi-codegen` config files for `api/operator` adds a minor codegen step; `modernc.org/sqlite` increases binary size compared to plain file I/O.
- **Mitigation**: `subfleet watch` and Operator HTTP endpoints provide full inspection without opening the database manually; `task generate` runs both `oapi-codegen` passes in one command.

## Assumptions

- `go.mod` pins `modernc.org/sqlite` and `github.com/modelcontextprotocol/go-sdk`. The final integration gate exercised SQLite and MCP on Linux.
- The Linux and macOS implementations rely on POSIX process groups (`Setpgid`) and `tmux` 3.x for terminal sessions. The [UNT.13 runtime evidence](specs/features/subfleet-runtime/plan.md#final-runtime-evidence) covers Linux Go processes, controlled CLI peers, and private PTYs. macOS arm64 was cross-built only; no native backend CLI, provider, or model turn was verified.

## Open Questions

No open questions.

## Standards Deviations

- `ifaceguard.cfg` excludes generated `oapi-codegen` files (`.*\.gen\.go$`) alongside generated mocks (`*_mock.go`) and test files (`*_test.go`), because generated wire packages declare interfaces and concrete stubs in the same package; all hand-written production code remains strictly checked with zero suppressions.

## References

- `AGENTS.md` (project rules, tech stack, and module layout)
- `docs/terms.md` (domain glossary)
- `ifaceguard.cfg` (interface ownership, assertion, and constructor linter configuration)
- `.golangci.yml` (static analysis and linter configuration)
