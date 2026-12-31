# Architecture: subfleet

## Architectural Goals and Constraints

- Provide a single local Go binary (`subfleet`) providing a daemon with embedded Web Workbench (`serve`) and an MCP stdio-to-HTTP bridge (`mcp`), alongside host setup and lifecycle hook helpers (`setup`, `hook`).
- Decouple business rules from transports (HTTP, MCP), storage (SQLite), logging infrastructure, and backend CLIs (`pi_rpc`, `codex_app_server`, `acp` with `generic`/`antigravity` profiles, `tmux_session` with `antigravity` profile) using Clean Architecture.
- Enforce strict consumer-owned interfaces and compile-time implementation assertions (`ifaceguard`) with zero import cycles. Go interfaces are strictly behavioral ports (Dependency Inversion); multi-variant data structures use concrete discriminated structs, never sealed interfaces.
- Keep session and workflow updates atomic in one local SQLite database. Recovery uses the same binary version and state directory.
- Support the Operator HTTP API and embedded Workbench API through a versioned (`/api/v1/...`) strict TypeSpec/OpenAPI contract while keeping streaming endpoints clean and unbuffered.
- Keep MCP, hooks and non-web Operator routes on loopback. The optional `server.web` listener exposes the full Workbench, including execution, host file access and reload. Cross-origin protection is not authentication; all reachable clients must be trusted.
- Preserve original error text and root causes for operators. For orchestrators, use the [MCP tool contract](mcp-contract.md).

## Key definitions and abbreviations

See `docs/terms.md` for the full domain glossary. Key terms used in this document:

- **MCP**: Model Context Protocol served to clients over stdio via `subfleet mcp`.
- **Session actor**: Lazily spawned per-session goroutine that owns mutable session state, consumes driver events, commits SQLite transactions, and coordinates a serialized command worker for long-running driver I/O.
- **Driver event**: Concrete discriminated struct (`usecase/execution.DriverEvent`) sent by a driver to a session actor over a session-scoped channel, with `HandleEpoch`, an attempt ID for attempt-specific events and an optional `Ack` channel for durability barriers.
- **WAL**: SQLite Write-Ahead Logging mode enabling concurrent reads alongside a single active write transaction.

## System Context

- **System boundary**: `subfleet` runs on the developer's local machine as one daemon process (`subfleet serve`) plus command-line invocations for the MCP stdio bridge, setup, and lifecycle hooks.
- **External consumers**:
  - Local host agents (IDEs, CLI coding agents) connecting through the `subfleet mcp` stdio bridge.
  - Human operators directing managed chats, observing external tasks and reviewing worktrees in Web Workbench, or inspecting sessions and workflows directly via the loopback Operator HTTP API.
- **Neighbor systems**:
  - Backend CLI executables (`pi`, `codex`, ACP CLIs such as `agy` or standard ACP binaries, and `antigravity` via `tmux`) launched as detached POSIX process groups.
  - Local filesystem for YAML configuration, rotating structured logs, managed agent definition files, and the SQLite database file in `state_dir`.

## Solution Overview

- **Core idea**: One local MCP service handles delegation, workflow tools and prompts, and session memory tools according to caller permissions. The daemon owns conversation continuity, workflow progress, permissions and durable history.
- **Primary data flow**:
  1. External requests enter through `controller/mcp` or `controller/http`, which validate transport inputs and call their consumer-owned use-case interfaces.
  2. `usecase/execution.Service` routes delegated commands to lazy actors. Each resident conversation has one authority for admission, execution writes and driver effects.
  3. A serialized worker performs blocking driver I/O while the actor processes commands, cancellation and driver events.
  4. A driver requests authorization for launch, input and retry effects. The actor checks the handle generation and relevant attempt, commits required evidence before acknowledging a durability barrier, and rejects stale or cancelled work.
  5. Execution and Workflow publish committed activity to `usecase/live`. Wait and stream subscribers reread committed facts through `repository/inspection` independently of actor lifetime.
- **Failure modes**:
  - Backend process exit or crash: the driver emits `ProcessExit`; if its `HandleEpoch` matches the active handle, the session actor settles any pending turn as `failed` with preserved stderr, exit status, and failure facts.
  - SQLite execution write fault: the actor denies the barrier, retires the handle and publishes a transient failure at the last committed execution version. Status can show that failure while wait preserves an already settled answer.
  - Daemon crash or restart: after binding the listener but before serving HTTP, `app.New` calls `executor.Restore`. Execution reads committed records, validates saved launch data and reconciles each record before activating any staged actor or observer. A failed startup closes the listener and repository without running the ordinary shutdown sweep. Execution cancels a follow-up still in `Preparing` before recovering the previous turn. With a verified surviving tmux pane, it can resume observation from the saved checkpoint, drain an interrupted turn or reattach a settled conversation without an observer. For `Dispatching` or `Queued` input, delivery is uncertain: Execution inspects the retained resource without resuming observation or replaying input. It releases a pane only after verifying ownership; a [reservation alone](specs/features/subfleet-runtime/decisions.md#recovery-before-acknowledgment) never authorizes pane access. Other unrecoverable turns are marked failed explicitly.
  - Invalid config on reload: `usecase/daemon` rejects the candidate before publishing it, keeping the active configuration and running sessions intact.

## Components

- `cmd/subfleet`:
  - Purpose: minimal CLI entry point dispatching `serve`, `mcp`, `setup`, and `hook`, loading process environment settings through `internal/config/env` resolving setup instructions and selecting settings for the requested client, and wiring CLI controllers (`controller/{bridge,hook,setup}`) to their `usecase` and `infra`/`repository` adapters.
  - Project dependencies: `internal/app`, `internal/config`, `internal/config/env`, `internal/domain/{client,config}`, `internal/controller/{bridge,hook,setup}`, `internal/usecase/{bridge,clienthook,setup}`, `internal/repository/hookstate`, and `internal/infra/{antigravity/checkpoint,hookclient,mcpbridge,setup}`.
- `internal/app`:
  - Purpose: composition root wiring concrete daemon implementations across all layers: exposes `OrchestratorClientDecoders()` (`infra/antigravity/config`, `infra/claude/config`, `infra/codex/config`, and `infra/pi/config`, keyed by `domain/client` constants, with zero `controller/*` imports) reused by both `LoadConfig` and `cmd/subfleet/setup.go`, wires stateless driver config decoders (`NewConfigDecoder`) into `internal/config` to parse the initial YAML and learn `server.state_dir`, then constructs runtime drivers (`infra/driver/tmux.New(terminalProfiles(<state_dir>/tmux-logs))`, `infra/driver/acp.New(acpProfiles(<state_dir>/acp-logs))`, `infra/driver/pi.New`, `infra/driver/codex.New`), invokes `acpDriver.SweepStaleArtifacts(ctx)` after `sqlite.New` and loopback `listen` succeed (so a second daemon failing to bind the port cannot delete live artifacts), passes maps (`map[driver.Kind]Driver`, `map[driver.Kind]AvailabilityChecker`, `map[driver.Kind]daemon.ManagedAgentManager`) directly into use-case constructors with no wrapper types in `internal/app`, configures `internal/infra/logging` with a shared `*slog.LevelVar` injected directly into `usecase/daemon`, mounts the concrete MCP handler into `controller/http` after session restore, and orchestrates the 4-phase graceful shutdown sequence.
  - Interfaces: none (uses concrete types only).
- `internal/config`:
  - Purpose: split into YAML-free `internal/config/env` (process environment variables `SUBFLEET_CONFIG`/`SUBFLEET_SESSION_ID`, default paths/ports/URLs, `ResolvePath`), reusable `internal/config/fields` (YAML `Fields` map decoder and `ReadFile`), and daemon YAML loader `internal/config` (loads and validates reloadable YAML daemon configuration and the shared `orchestrator:` section, owns the two-level mapping from authored YAML backend `type`/`profile` to `(driver.Kind, driver.ProfileKind)`, uses `ServerConfigDecoder`, `DriverConfigDecoder`, and `OrchestratorClientConfigDecoder` with `fields.Fields`, resolves YAML-relative `instructions_file` paths, and supplies the validated `internal/domain/config` snapshot on startup and reload). Driver and orchestrator-client settings are carried as opaque JSON bytes.
  - Contracts: YAML config file, process environment variables (`SUBFLEET_CONFIG`, `SUBFLEET_SESSION_ID`).
- `internal/domain`:
  - Purpose: pure business models and rules with zero I/O or framework coupling and no serialization tags (`client`, `config`, `execution`, `delegation`, `catalog`, `driver`, `workflow`, `workspace`); `domain/client` defines shared orchestrator client names (`Antigravity`, `Claude`, `Codex`, `Pi`), `SubfleetServerKey`, and hook event constants (`EventSessionStart`, `EventCompact`, `EventPostTool`, `EventPreInvocation`); allows pure value-type `mo.Option` (per `docs/guidelines/go-backend.md`) and plain `[]byte` for opaque driver JSON payloads. Adapters (`repository/execution`, `internal/config`, `controller/mcp`) own package-local tagged DTOs for serialization under `musttag`.
- `internal/usecase/daemon`:
  - Purpose: orchestrates serialized configuration reload (preserving startup `port`, `web`, `state_dir`, `worktrees_dir`, and log rotation limits), atomic managed-agent materialization and guarded pruning across registered `ManagedAgentManager` drivers, dynamic log-level updates via `*slog.LevelVar`, and daemon-side shutdown phases (`BeginShutdown`, `Close`).
  - Consumes: `SessionLifecycle`, `CatalogLifecycle`, `ManagedAgentManager`, `ConfigLoader`, plus concrete `*slog.LevelVar` from `log/slog`.
  - Provides: `controller/http.ReloadUsecase`, `controller/web.ReloadUsecase`.
- `internal/usecase/mcp`:
  - Purpose: application-layer orchestrator for MCP discovery, initialization, delegation, workflows, and session memory, enforcing caller auth selection, single-snapshot catalog consistency, and workflow identity-failure attribution.
  - Consumes: `Catalog`, `Orchestrators`, `Sessions`, `Status`, `Workflows`, and `Memory` (declared in `internal/usecase/mcp/interfaces.go`).
  - Provides: `controller/mcp.Usecase`.
- `internal/usecase/catalog`:
  - Purpose: single atomic owner of the active `domain/config.Config` snapshot (updated by `CatalogLifecycle.Publish`); computes caller tool-family access (including `Init`) from one `toolAccessFrom` helper, serves atomic `StartupCatalog` and `InitCatalog` snapshots, and checks current grants, depth, and backend availability for discovery and launch.
  - Consumes: `AvailabilityChecker` (wired as `map[driver.Kind]AvailabilityChecker` from `internal/app`).
  - Provides: `usecase/mcp.Catalog`, `controller/http.CatalogUsecase`, `usecase/daemon.CatalogLifecycle`, `usecase/hook.Catalog`, `usecase/execution.CatalogPolicy`, `usecase/workflow.Catalog`, `usecase/workspace.CatalogConfig`.
- `internal/usecase/orchestrator`:
  - Purpose: owns agent authentication (`Identify`, `IdentifyForDiscovery`, `VerifyOrchestrator` via `domain/delegation.Credentials`) and orchestrator credential issuance (`Initialize`, `InitializeForStartup`).
  - Consumes: `repository/registration`, `infra/projectdir`, and `usecase/live` (`WriteFaultReader`).
  - Provides: `usecase/mcp.Orchestrators`, `usecase/hook.Orchestrators`.
- `internal/usecase/status`:
  - Purpose: owns owner-scoped status and wait queries (`Status`, `Wait`).
  - Consumes: `repository/inspection` (`SessionReader`) and `usecase/live` (`LiveObserver`).
  - Provides: `usecase/mcp.Status`, `usecase/hook.SessionStatus`.
- `internal/usecase/execution`:
  - Purpose: admission, launch selection handoff, actors and workers, ordered transitions, driver effect authorization, idle release, retained-resource cleanup and startup recovery.
  - Consumes: `SessionRepository`, `ViewReader`, `LivePublisher`, `ProjectDirResolver`, `Driver` (wired as `map[driver.Kind]Driver`), `CatalogPolicy`, `WorkflowSupport`.
  - Provides: `usecase/mcp.Sessions`, `usecase/daemon.SessionLifecycle`.
- `internal/usecase/live`:
  - Purpose: transient write faults, attachment hints, wait broadcasts and coalesced history notifications.
  - Provides: `usecase/execution.LivePublisher`, `usecase/workflow.LivePublisher`, `usecase/operator.SessionSource`, `usecase/webmonitor.SessionSource` (faults and subscriptions only), `usecase/orchestrator.WriteFaultReader`, `usecase/status.LiveObserver`, `usecase/workspace.LiveNotifier`.
- `internal/usecase/workflow`:
  - Purpose: applies grants to new work, checks ownership and revision on saved runs, and records recent operational failures independently of SQLite.
  - Consumes: `Repository`, `LivePublisher`, `ProjectDirResolver`, `Catalog`, `ActivationText`.
  - Provides: `usecase/mcp.Workflows`, `usecase/hook.Workflows`, `usecase/execution.WorkflowSupport`, `usecase/operator.WorkflowDiagnostics`.
- `internal/usecase/hook`:
  - Purpose: orchestrates daemon-side `SessionStart` and compaction-restore hook responses over consumer-owned inter-usecase contracts (`Catalog`, `Orchestrators`, `SessionStatus`, `Workflows`) without importing `controller/mcp`.
  - Provides: `controller/http.HookUsecase`.
- `internal/usecase/operator`:
  - Purpose: queries the SQLite reader pool for workflow progress, unscoped session lists, project-scoped session lists (filtering by the recorded Git common directory or a resolved directory root, and by immediate initiator before the inactive-session window and limit), merges the live in-memory overlay (`AttachHint` and any active write-fault states) from `SessionSource`, and serves committed history streams with Live-owned non-blocking wakeup subscriptions.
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
- `internal/pkg/projection/transcript`:
  - Purpose: shared in-memory transcript projection for `usecase/webmonitor` and `usecase/memory`, handling tool pairing, subagent and workflow decoding, and stable transcript anchors without transport or storage dependencies.
- `internal/usecase/workbench`:
  - Coordinates launch choices, physical workspace resolution and managed commands through Catalog and Execution. Its reviewer resolves verified task and session origins before requesting read-only file, direct-path mention, and Git data for one checkout.
- `internal/usecase/filebrowser`:
  - Purpose: orchestrates read-only project tree listing, project file/directory search, host single-folder browsing/completion, and pre-grant path validation for browser-initiated file opens.
  - Consumes: `TaskWorkspaces` (`usecase/workspace`) and `BrowserFS` (`infra/projectdir`).
  - Provides: `controller/web.FileBrowserUsecase` and `usecase/webfile.BrowserPathResolver`.
- `internal/usecase/webfile`:
  - Purpose: issues and inspects bounded read-only file grants (both transcript-linked and explicit browser-initiated opens via `BrowserPathResolver`), classifies text/Markdown/HTML/image/PDF/binary previews, and streams safe raw content and sandboxed HTML previews subject to `infra/hostfile` path policy.
- `internal/usecase/workspace`:
  - Purpose: owns project creation and registration, checkout inventory, verified registered task-directory resolution, worktree provisioning and guarded removal.
  - Consumes: `Repository` (`repository/workspace`), `DirResolver` (`infra/projectdir`), `GitAdapter` (`infra/gitworktree`), `OperationOutputs` (`infra/operationoutput`), `CatalogConfig` (`usecase/catalog`), `ExecutionReleaser` (`usecase/execution`), and `LiveNotifier` (`usecase/live`).
  - Provides: `controller/web.ProjectUsecase`, `usecase/workbench.Workspaces`, `usecase/workbench.TaskDirectoryVerifier`, and `usecase/filebrowser.TaskWorkspaces`.
- `internal/domain/settings` and `internal/usecase/settings`: define typed preference namespaces and resolve defaults, global values, and project overrides. The use case validates changes before persistence.
- `internal/domain/quota` and `internal/usecase/quota`: model provider-agnostic subscription quota snapshots, window normalization, and preference schemas in the domain; coordinate configuration-driven subscription discovery, in-memory snapshot caching, `RM50` preference synchronization, TopBar summary projection, debounced post-turn and client-gated periodic refreshes, and passive Codex push updates via driver implementations of the quota coordinator's collector interfaces.
- `internal/domain/gitops` and `internal/usecase/gitops`: model Git state and operation results, authorize checkout mutations, and coordinate hosted reviews and drafting with the resolved writing preferences.
- `internal/usecase/fleet`:
  - Coordinates Stop across an admitted set of active attempts under a managed root or delegated branch. Execution owns per-target cancellation, settlement and recovery. Stop progress survives restart.
- `internal/usecase/webmonitor`:
  - Purpose: task navigation, outcomes, activity and session history for managed and external registrations, with live fault overlays and per-tab SSE updates. Visibility does not authorize control.
  - Consumes: `SessionQueryRepository` (`repository/inspection`), `SessionSource` (`usecase/live`), `LaunchReader`, `CheckoutInspector` (`infra/gitworktree`), and `BranchObservationStore` (`repository/workspace`).
  - Provides: `controller/web.MonitorUsecase`, `controller/web.TranscriptStream`.
- `internal/controller/http`:
  - Purpose: enforces distinct primary and dedicated loopback `Host`/`Origin` rules and protects the dedicated LAN listener against cross-origin requests, implements `api/operator.StrictServerInterface` for JSON REST routes (`/health`, `/api/v1/agents`, `/api/v1/sessions`, `/api/v1/workflow-runs`, `/api/v1/workflow-errors`, `/api/v1/reload`, `/api/v1/hooks/session-start`, and `/api/v1/hooks/restore`), reads `domain/workflow.Run` active-stage projection, serves on the HTTP context supplied and canceled by `internal/app`, while the daemon use case detaches a reload from request cancellation only after admitting it, mounts a dedicated `http.Handler` on the same `http.ServeMux` for streaming `GET /api/v1/sessions/{id}/events` (chunked JSONL snapshot by default or live SSE with keepalives, backpressure, pre-header auth errors, and disconnect handling), mounts `/mcp` as a standard-library `http.Handler` supplied by `internal/app`, and delegates unmatched non-legacy routes to `controller/web`.
- `internal/controller/web`:
  - Purpose: serves the embedded SPA and the generated `api/operator/webapi.StrictServerInterface`, with separate streaming handlers. Routes monitoring, managed commands, review, file reads and reload to their respective use cases.
- `internal/controller/mcp`:
  - Purpose: thin Streamable HTTP MCP transport and presentation adapter. Checks `mcpwire.BridgeMarker`, binds the SDK transport session to the external context or one global session ID, tracks admitted tool/prompt calls in cancellation and drain, validates wire-format arguments, filters `tools/list` and paginates `prompts/list`, translates domain errors (`domain/delegation.RejectionError`, `domain/workflow.OperationError`, `domain/workflow.ErrWorkflowsUnavailable`) into agent-safe guidance per the [MCP tool contract](mcp-contract.md), and delegates application operations to a single `controller/mcp.Usecase` interface (implemented by `usecase/mcp`).
- `internal/controller/bridge`:
  - Purpose: thin stdio MCP controller (`mcp.IOTransport` / `mcp.Connection` framing, lossless comparable `CallID` / `Frame` conversion, and JSON-RPC error sanitization via `mcpwire.ProtocolAdvice`), delegating session lifecycle and recovery to `controller/bridge.Usecase` (implemented by `usecase/bridge.Service`). Zero `net/http`, zero SSE, zero `controller/mcp` import.
- `internal/controller/setup`:
  - Purpose: thin CLI controller validating setup options, delegating to `usecase/setup` (`controller/setup.Usecase`), and formatting `[]Action` results to stdout.
- `internal/controller/hook`:
  - Purpose: thin fail-open CLI hook dispatch (`Service`, `New`, `Adapter`, `RunHook`, `MaxHookPayload`, `EmptyHookReply`, `ExtractOrchestratorToken`) with `hook/antigravity`, `hook/claude`, `hook/codex`, and `hook/pi` stdin/stdout JSON envelope codecs delegating to `usecase/clienthook` (`controller/hook.Runner`), using `domain/client` constants with zero `internal/infra/*` imports in production code.
- `internal/repository/execution`:
  - Purpose: session reservation, conditional execution writes, saved launches, attempts, results and recovery.
- `internal/repository/registration`:
  - Purpose: orchestrators, credential verification data, ownership and transaction-local ID allocation.
- `internal/repository/activity`:
  - Purpose: allocate per-session cursors and record references inside the originating writer transaction.
- `internal/repository/inspection`:
  - Purpose: read-only session, monitoring and ordered history queries.
- `internal/repository/workflow`:
  - Purpose: owner-scoped run lookup, operator summaries, unique starts and atomic revision changes including replacement.
- `internal/repository/workspace`:
  - Persists projects, worktree identities and checkout lifecycle state.
- `internal/repository/settings`: stores explicit global and project preferences in SQLite; project preferences are removed with their project.
- `internal/repository/sqlite`:
  - Purpose: generic SQLite WAL pool initialization, Goose migrations, and transaction execution with zero use-case or domain imports.
- `internal/repository/visibility`:
  - Purpose: single-source recursive CTE SQL filters for workspace-scoped delegation visibility across `orchestrators`, `sessions`, and `workflow_runs`, shared by `repository/inspection` and `repository/workflow`.
- `internal/repository/hookstate`:
  - Purpose: `syscall.Flock`-serialized atomic JSON file store (`<stateDir>/hook-state.json` + `.lock`) implementing `usecase/clienthook.StateStore`.
- `internal/infra/loopbackhttp`:
  - Purpose: shared loopback URL validation (`127.0.0.1`/`localhost`/`[::1]`) and proxy-free, redirect-rejecting `*http.Client` builder shared by `infra/hookclient` and `infra/mcpbridge`.
- `internal/infra/mcpwire`:
  - Purpose: shared bridge-daemon wire constants (`Path`, `AuthorizationHeader`, `BridgeMarker`, `DelegatedSessionHeader`, `ManagedByHooksHeader`, `ManagedByHooksValue`, `ProtocolAdvice`) consumed by `controller/{mcp,bridge}`, `infra/mcpbridge`, and `internal/app`.
- `internal/infra/hostfile`:
  - Purpose: enforces lexical and pre-probe symlink-hop path denial policies (`ResolvePath`, `IsRegular`, `Open`) for host file reads, directory listings, checkout metadata inspection, and browser navigation.
- `internal/infra/projectdir`:
  - Purpose: validates and resolves physical directories, discovers Git common directories, prepares and probes managed workspace paths, and supplies policy-checked project tree/search, host single-folder listing, and `@` direct path completion.
- `internal/infra/gitworktree`:
  - Purpose: initializes and clones repositories, observes full Git refs and physical checkout identity, performs worktree operations, and runs project setup scripts with a supplied output stream.
- `internal/infra/gitops`: inspects Git state and performs checkout-level Git operations against the local repository and its configured remotes.
- `internal/infra/hostreview`: discovers and creates GitHub and GitLab reviews through the host's `gh` and `glab` executables.
- `internal/infra/operationoutput`:
  - Purpose: stores private temporary setup and fetch output, supplies bounded previews, and opens and cleans up retained logs on request.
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
- `internal/infra/logging`:
  - Purpose: stateful I/O observability adapter using `slog.NewJSONHandler` with the `gopkg.in/natefinch/lumberjack.v2` rotating file writer in `state_dir` (stripping raw terminal screen snapshots from JSONL logs) plus optional foreground stderr output, controlled via a shared `*slog.LevelVar` wired by `internal/app`.
- `internal/infra/driver`:
  - Purpose: backend-specific adapters (`pi`, `codex`, `acp` + `acp/generic` + consolidated `acp/antigravity`, `tmux` + `tmux/antigravity`) and focused shared driver packages: `infra/driver/proc` (`LookPath`, detached POSIX process groups, opt-in launch-marker process-tree teardown, `AgentEnv`, bounded `RunCaptured` and full-stdout `RunWithStdout` probe execution), `infra/driver/compat` (`ProbeVersion`, `ProbeExecutable`, `Compatibility[T]` SemVer routing table), `infra/driver/manageddef` (atomic symlink-safe `ManagedDefinitionStore` used solely by `acp` and `tmux`), and narrowed `infra/driver/common` (CLI selectors, tool payload helpers, instruction reading, and generic bounded offset log-tail reader). Each driver exposes a stateless `NewConfigDecoder(...)` (wired before YAML parsing, validating `extra_args` via its default route) alongside its runtime `New(...)` constructor, and owns its CLI version compatibility table (or unversioned executable probe for `acp/generic`) mapping version boundaries to typed operation sets, stable `handler_id` bindings, and `ValidateSaved` restore validator (tolerating unknown JSON fields for forward compatibility).
  - The `pi` and `codex` drivers implement the optional `TextGenerator` capability for isolated Git drafting without starting a coding session.
  - `infra/driver/acp` owns the reusable stdio JSON-RPC 2.0 ACP transport, framing, handshake, session acquisition/resumption, fresh-process startup retry orchestration (`StartupRetrier` and `SessionValidator`) with ephemeral managed `StartupStatusChanged` progress emission, non-blocking submission/steering, in-turn retry scheduling, bounded cancellation, post-bind startup artifact cleanup delegation (`SweepStaleArtifacts`), and the consumer-owned `Profile` / `Session` contract (`generic` and `antigravity`) with optional capability boundaries (`StartupRetrier`, `SessionValidator`, `TurnRetrier`, `ManagedDefinitionProfile` using the disjoint `subfleet-acp-<role>-<hash>.md` prefix, `OptionFallbackProfile`, and `StartupCleaner`). `infra/driver/acp/antigravity` owns its backend/role settings (`agents_dir`, `use_agent`, `startup_retry_*`, `verification_retry_*`), private per-launch diagnostic logs under its injected `<state_dir>/acp-logs` directory, fresh-process startup retry policy and structured retry logging, transient verification retry policy, raw notice capture, and vendor option fallbacks.
  - `infra/driver/tmux` owns `HandleEpoch` stamping, `DriverEvent` emission, tmux pane lifecycle and recovery, optional managed-agent materialization/pruning (`subfleet-<role>-<hash>.md` via `ManagedDefinitionProfile`), and opaque per-launch profile runtime state behind `Profile` / `Session`, while `infra/driver/tmux/antigravity` owns its backend/role settings (`data_dir`, `agents_dir`, `use_agent`, `mode`), private launch logs under its injected `<state_dir>/tmux-logs` directory, display label, version routes, `.md` definition rendering, and pure profile observations without importing `internal/usecase/execution`. Both `infra/driver/tmux` and `infra/driver/acp` implement `usecase/daemon.ManagedAgentManager`.
- `internal/pkg`:
  - Purpose: shared pure in-memory operations using the standard library, pure value libraries and optionally domain types. File reference resolution uses the home directory supplied at daemon startup.
- `internal/testutil`:
  - Purpose: test-only helpers, including executable filesystem fixtures.

## Component diagram

The diagram shows the browser observation path. For managed commands, `controller/web` calls Workbench, which calls Execution directly for chat operations and through Fleet for scoped Stop. See the [Workbench solution](specs/features/web-workbench/solution.md) for the execution and recovery paths.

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
    Operator["`**Operator**
    Web Workbench and Operator HTTP`"]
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
        SessionUC["`**usecase/execution**
        actors + state + drivers`"]
        Live["`**usecase/live**`"]
        WorkflowUC["`**usecase/workflow**
        run operations`"]
        OperatorUC["`**usecase/operator**
        views + history`"]
        WebMonitorUC["`**usecase/webmonitor**
        tasks + session history + SSE`"]
        MemoryUC["`**usecase/memory**
        index and history search`"]
    end

    Transcript["`**pkg/projection/transcript**
    shared pure projector`"]

    subgraph infra["Repositories, Infra, Config, and Drivers"]
        direction LR
        Config["`**internal/config**
        YAML + env loader`"]
        Repo["`**repository/execution**
        attempts and results`"]
        Registration["`**repository/registration**`"]
        Inspection["`**repository/inspection**`"]
        Activity["`**repository/activity**`"]
        Runs["`**repository/workflow**
        saved runs`"]
        Logging["`**infra/logging**
        rotating slog JSONL`"]
        Drivers["`**infra/driver/**
        pi, codex, acp, tmux`"]
    end

    Host -->|MCP stdio| Bridge
    Bridge -->|MCP HTTP| HTTP
    Operator -->|Web UI local or LAN| Web
    Operator -->|Operator HTTP and SSE| HTTP

    HTTP -->|fallback web handler| Web
    Web -->|MonitorUsecase| WebMonitorUC
    Web -->|ReloadUsecase| DaemonUC
    WebMonitorUC -->|SessionQueryRepository| Inspection
    WebMonitorUC -->|SessionSource| Live
    WebMonitorUC -->|Projector| Transcript
    MemoryUC -->|Projector| Transcript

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
    SessionUC -->|LivePublisher| Live
    WorkflowUC -->|LivePublisher| Live
    OperatorUC -->|WorkflowDiagnostics| WorkflowUC

    DaemonUC -->|ConfigLoader| Config
    DaemonUC -->|SessionLifecycle| SessionUC

    DaemonUC -->|CatalogLifecycle| CatalogUC
    DaemonUC -->|ManagedAgentManager| Drivers
    DaemonUC -->|*slog.LevelVar| Logging
    OperatorUC -->|SessionSource| Live
    OrchestratorUC -->|WriteFaultReader| Live
    StatusUC -->|LiveObserver| Live

    SessionUC -->|CatalogPolicy| CatalogUC
    SessionUC -->|SessionRepository| Repo
    SessionUC -->|ViewReader| Inspection
    OrchestratorUC -->|Repository| Registration
    StatusUC -->|SessionReader| Inspection
    OperatorUC -->|SessionQueryRepository| Inspection
    OperatorUC -->|RunQueryRepository| Runs
    SessionUC -->|Driver + DriverEvent chan| Drivers
    CatalogUC -->|AvailabilityChecker| Drivers

    Repo -->|Writer + Reader WAL| DB
    Registration -->|Shared WAL| DB
    Inspection -->|Reader| DB
    Repo -->|Reserve IDs| Registration
    Repo -->|Execution reference| Activity
    Runs -->|Workflow reference| Activity
    Repo -->|AssignmentWriter| Runs
    Runs -->|Shared WAL| DB
    Logging -->|rotating JSONL / stderr| Logs
    Drivers -->|stdio / acp / tmux| CLIs
```

## Overengineering and Overspecification Considerations

- **Overengineering check**:
  - A serialized worker keeps the actor responsive when a driver waits for a durability acknowledgement. Only the actor commits execution transitions for the resident session.
  - Dual-pool SQLite WAL (`writer` `SetMaxOpenConns(1)` + `reader` `query_only=1`) with embedded transactional Goose migrations and split launch/driver JSON columns: justified to eliminate `SQLITE_BUSY` write-upgrade failures, enforce per-connection `foreign_keys`, allow concurrent SSE/operator reads, keep cold managed-agent references queryable without violating driver opacity, and initialize a consistent schema before serving.
  - Split `oapi-codegen` passes (full spec for `types`/`client`; `exclude-tags: [streaming]` for `strict-server`): justified by future Operator API growth (Web UI, management endpoints) paired with unbuffered SSE/JSONL streaming on the same `http.ServeMux`.
  - Direct injection of stdlib `*slog.LevelVar` into `usecase/daemon`, direct `map[driver.Kind]...` wiring in `internal/app`, and direct `map[driver.ProfileKind]ProfileRegistration` injection into `infra/driver/tmux`: eliminates wrapper interfaces and registry boilerplate.
  - `ManagedAgentManager` implemented only by `infra/driver/tmux` and `infra/driver/acp` (with optional `ManagedDefinitionProfile` on ACP profiles): avoids no-op boilerplate on `infra/driver/pi`, `infra/driver/codex`, and `infra/driver/acp/generic`.
  - No distributed locks, message brokers, write-behind event caches, multi-tier write-fault fallback journals, or remote auth are included because `subfleet` is a local single-daemon developer tool.
- **Overspecification boundaries left to implementers**:
  - Exact SQLite table DDL, column lengths, and secondary index definitions inside `internal/repository/sqlite/migrations/`.
  - Exact TypeSpec file organization under `api/operator/`.
  - Internal channel buffer sizes, backoff timings, and polling intervals inside each driver.

## Folder structure

```txt
- cmd/ - new; process entry points with minimal wiring code
  - subfleet/ - CLI argument parsing, process env loading (`internal/config/env`), and dispatch to `serve`, `mcp`, `setup`, and `hook`
- api/ - external API specifications and generated wire code (`*.gen.go`)
  - operator/ - TypeSpec definitions, OpenAPI spec, `types.gen.go`, `client.gen.go`, `server.gen.go` (`exclude-tags: [streaming, web]`), and `webapi/server.gen.go` (`include-tags: [web, reload]`, `exclude-tags: [streaming]`)
- web/ - React 19 + TypeScript + Ant Design 6 + Vite 8 + Biome SPA source building embedded static assets into `internal/controller/web/dist/`
- internal/ - private application packages
  - app/ - dependency wiring, `internal/infra/logging` setup, startup and 4-phase graceful shutdown
  - config/ - daemon YAML loader, shared `orchestrator:` validation, and `DriverConfigDecoder`/`ServerConfigDecoder`/`OrchestratorClientConfigDecoder` contracts
    - env/ - YAML-free process env vars, default paths/ports/URLs, and `ResolvePath`
    - fields/ - reusable YAML `Fields` mapping decoder and strict `ReadFile`
  - domain/ - pure domain models, value objects, and domain errors (zero serialization tags)
    - client/ - shared orchestrator client names (`Antigravity`, `Claude`, `Codex`, `Pi`), `SubfleetServerKey`, and hook event constants (`EventSessionStart`, `EventCompact`, `EventPostTool`, `EventPreInvocation`)
    - config/ - immutable runtime configuration model (`Config.ServerDriverSettings`, backend/agent settings as opaque `[]byte`)
    - delegation/ - identity, credentials, parentage, prompt and steering policy, parent-visible results
    - execution/ - attempt state, turns, settlements, failure facts and history
    - catalog/ - availability states
    - workflow/ - graph compilation, stage and route rules, `OperationError`, and workflow operation sentinels (`ErrWorkflowsUnavailable`, etc.)
    - driver/ - driver kind, profile kind, `AgentReference`, `SavedLaunch`, and `LaunchSelection` value objects
  - usecase/ - business scenarios and consumer-owned dependency interfaces
    - daemon/ - serialized reload, managed-agent sweep, log-level reload, shutdown phases
    - mcp/ - MCP application-scenario orchestrator (discovery/init/previews, delegation, workflows, memory)
    - catalog/ - current grants, single-source `Init` capability, atomic `StartupCatalog`/`InitCatalog`, agent discovery, availability probing
    - workflow/ - authorization, continuation and diagnostics
    - orchestrator/ - agent authentication (`Identify`, `IdentifyForDiscovery`, `VerifyOrchestrator`) and orchestrator credential issuance (`Initialize`, `InitializeForStartup`)
    - status/ - owner-scoped status and wait queries (`Status`, `Wait`)
    - hook/ - daemon-side client hook responses (`SessionStart`, `Restore`) with consumer-owned inter-usecase DTOs
    - execution/ - lazy actors, workers, driver contracts, admission, release and recovery
    - live/ - fault and attachment overlays, wait and stream subscriptions
    - operator/ - operator session and run projections, SQLite project-scoped queries + write-fault overlay merge, history streaming
    - setup/ - host-client setup orchestration (`Service`, `Installer`, untagged `Options`/`Action`)
      - antigravity/ - Antigravity setup rules, ownership checks, and install/uninstall/dry-run planning
      - claude/ - Claude Code setup rules, agent-name/ownership validation, and install/uninstall/dry-run planning
      - codex/ - Codex setup rules, profile validation, `hooks.state` diffing, and rollback policy
      - pi/ - Pi setup rules, `agent_name` syntax validation, ownership checks, and install/uninstall/dry-run planning
    - clienthook/ - provider-neutral client hook orchestration (`SessionStart`, `RecordToken`, `Restore`, pseudo-XML formatting)
    - bridge/ - stdio MCP bridge session lifecycle, single-flight unknown-session recovery, and disconnect teardown
    - filebrowser/ - project tree/search, host folder browsing/completion, and pre-grant browser open path resolution
    - webfile/ - transcript and browser-initiated file grants, bounded classification, and safe content/HTML preview streaming
    - webmonitor/ - task and session projections, live overlays and per-tab SSE
    - memory/ - session memory and conversation history search
    - workbench/ - managed commands, launch options and workspace review
    - workspace/ - project registration, verified task directories, and managed/external worktree lifecycle
    - fleet/ - scoped cancellation of managed work
  - controller/ - thin external input/output adapters and transport validation
    - http/ - loopback HTTP server, strict `/api/v1/...` + `/health` handlers, dedicated streaming handler for `/api/v1/sessions/{id}/events`, `/mcp` handler mount, and fallback delegation to `controller/web`
    - web/ - fail-closed Workbench REST/SSE/reload controller and embedded static SPA (`//go:embed dist`)
    - mcp/ - thin shared `*mcp.Server` Streamable HTTP transport and presentation adapter delegating MCP operations to `controller/mcp.Usecase`
    - bridge/ - thin stdio `mcp.IOTransport` / `mcp.Connection` framing and JSON-RPC error sanitization delegating to `usecase/bridge`
    - setup/ - thin CLI setup controller validating options and formatting `[]Action` output
    - hook/ - thin fail-open runtime hook dispatch (`Adapter`, `Registry`, `RunHook`)
      - antigravity/ - Antigravity hook stdin/stdout JSON envelope codec
      - claude/ - Claude Code `session-start` and `post-tool` (with `agent_id` subagent filtering) stdin/stdout JSON envelope codec
      - codex/ - Codex `session-start` and `post-tool` stdin/stdout JSON envelope codec
      - pi/ - Pi `session-start`, `compact`, and `post-tool` stdin/stdout JSON envelope codec
  - repository/ - persistence adapters
    - sqlite/ - generic WAL pools, transaction runner, and schema lifecycle
      - migrations/ - embedded SQL schema (`//go:embed migrations/*.sql`)
    - visibility/ - recursive CTE SQL filters for workspace-scoped delegation visibility
    - registration/ - owners, verifiers and numbering
    - execution/ - reservations, attempts, turns and saved launches
    - activity/ - transaction-local history ordering
    - inspection/ - read-only projections
    - workflow/ - run storage and conditional updates
    - hookstate/ - `syscall.Flock`-serialized atomic JSON store (`hook-state.json`) for `usecase/clienthook`
  - infra/ - infrastructure I/O adapters, external format codecs, and backend drivers
    - logging/ - rotating JSONL `slog.Handler` (stripping screen snapshots) and stderr foreground output
    - loopbackhttp/ - shared loopback URL validation and proxy-free, redirect-rejecting `*http.Client` builder
    - mcpwire/ - shared bridge-daemon wire constants (`Path`, bridge headers, `ProtocolAdvice`)
    - hostfile/ - policy-aware pre-probe host path resolver (`ResolvePath`) and regular-file reader
    - projectdir/ - working directory validation, physical path resolution, Git common directory discovery, project tree/search, host entries, and `@` path completion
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
    - driver/ - backend CLI wrappers
      - proc/ - backend `PATH`-aware `LookPath`, detached POSIX process groups, `AgentEnv`, launch-marker process-tree teardown, and bounded/full-stdout probe execution
      - compat/ - `--version` probing and `Compatibility[T]` SemVer routing table
      - manageddef/ - atomic symlink-safe `ManagedDefinitionStore` (used solely by `acp` and `tmux`)
      - common/ - lightweight cross-driver helpers (CLI selectors, tool payloads, instructions, generic offset log-tail reader)
      - pi/ - `pi_rpc` driver orchestration, config decoder, and per-operation algorithm subpackages (`framing/`, `launch/`, `settlement/`, `submission/`)
      - codex/ - `codex_app_server` driver orchestration, config decoder, and per-operation algorithm subpackages (`framing/`, `launch/`, `requests/`, `session/`, `settlement/`, `submission/`)
      - acp/ - reusable stdio JSON-RPC 2.0 ACP driver, managed-agent manager, config decoder, `Profile` / `StartupRetrier` / `SessionValidator` / `ManagedDefinitionProfile` / `OptionFallbackProfile` / `StartupCleaner` contracts, and per-operation subpackages (`framing/`, `handshake/`, `requests/`, `submission/`, `updates/`)
        - generic/ - baseline standard ACP profile (`Registration()`, `LookPath` probing, no CLI-specific flags or managed files)
        - antigravity/ - consolidated Antigravity ACP profile (`Registration()`, version table, private `--log-file` lifecycle, permissions, tool normalization, outcome classification)
      - tmux/ - `tmux_session` driver, managed-agent manager, config decoder, and `Profile` / `ProfileRegistration` contracts
        - antigravity/ - Antigravity profile registration (no `usecase/execution` import), version table, and per-operation algorithm subpackages (`agents/`, `control/`, `discovery/`, `launch/`, `observation/`, `readiness/`, `status/`)
  - pkg/ - shared pure operations without I/O or dependencies on application services
    - projection/transcript/ - transcript projector used by `usecase/webmonitor` and `usecase/memory`
  - testutil/ - test-only helpers
- tests/ - itestkit suite for whole-service scenarios exercised through public MCP and Operator APIs; The root keeps the Go test entry points, embedded assets and suite registration. Test-only packages under `tests/internal/` own the harness, MCP client, Operator HTTP client and driver-specific fixture code. JSONC cases under `tests/cases/` remain grouped by behavior; test data and scripts stay under `tests/fixtures/`. Component tests live beside the code they exercise.
```

## Data Models

All durable data is stored in a single SQLite database (`state_dir/subfleet.db`) using typed columns for indexed/queried attributes, `INTEGER` UTC timestamps (milliseconds or nanoseconds) for exact ordering, and JSON columns (`encoding/json/v2`) for extensible or driver-owned payloads:

- `workflow_runs` (owned by `repository/workflow`): nullable session reference, immediate initiator, original and physical workspace, Git identity, timestamps, `archived_at_ms` and `restored_at_ms` (for standalone runs), status, revision and retry key. The operator query reads the executor from the linked session, not the current role catalog. The expanded definition is immutable. The route and all visits persist separately from it.
- `sequences` (owned by `repository/registration`):
  - `name` (TEXT PK, e.g. `orchestrator`, `session`), `last_value` (INTEGER) for atomic monotonic allocation of `orch-N` and global `sf-N` without lexicographical `MAX(id)` bugs.
- `orchestrators` (owned by `repository/registration`):
  - `id` (TEXT PK, `orch-N`), `token_hash` (TEXT UNIQUE, SHA-256 verifier), `parent_session_id` (nullable global ID for delegated owners), `initialized_at_ms` (INTEGER), `archived_at_ms` (nullable INTEGER), `restored_at_ms` (nullable INTEGER, tracks fresh grace window after restore without distorting displayed activity timestamps), `last_local_seq` (INTEGER).
- `sessions` (owned by `repository/execution`):
  - `id` (TEXT PK, global `sf-N`), `orchestrator_id` (TEXT FK -> `orchestrators.id`), `local_session_id` (TEXT, owner-local `sf-N`), `agent` (TEXT), `backend` (TEXT), `driver` (TEXT), `initiator` (TEXT), `cwd` (TEXT), `physical_cwd` (TEXT), `git_common_dir` (TEXT NULL, recorded for Git sessions at creation), `description` (TEXT NOT NULL DEFAULT `''`), `status` (TEXT: `starting|running|idle|suspended|error`), `outcome` (TEXT NULL: `completed|failed|stopped`), `prompt_number` (INTEGER), `execution_revision` and `attempt_id` (execution write and fault version), `last_event_seq` (INTEGER NOT NULL DEFAULT 0), `backend_session_id` (TEXT NULL), `handler_id` (TEXT NULL, mutable active-launch CLI handler binding), `installed_version` (TEXT NULL, mutable active-launch CLI version), `created_at_ms` (INTEGER), `updated_at_ms` (INTEGER), `last_activity_at_ms` (INTEGER), `turn_started_at_ms` (INTEGER), `last_turn_at_ms` (INTEGER, completion time of last settled turn or `turn_started_at_ms`, used for the 24-hour Operator inspection window).
  - Constraints: `UNIQUE (orchestrator_id, local_session_id)`.
  - Session-owned JSON columns: `launch_settings_json` (write-once immutable common launch settings: backend, agent, `idle_ttl_seconds`, `depth`, saved role options), `managed_agent_json` (nullable `ManagedAgentSnapshot` queryable directly by `SessionRepository` during `SweepManagedAgents` for cold resumable sessions), `last_failure_json` (structured `FailureFacts`).
  - Driver-owned opaque JSON columns (decoded solely by the owning driver): `driver_launch_json` (write-once immutable driver-specific launch snapshot), `runtime_json` (retained backend resource state), `observation_json` (driver observation checkpoint).
  - Relationships: belongs to one `orchestrators` row; owns attempts, results and ordered activity.
- `execution_attempts` (`repository/execution`): `(session_id, attempt_id)` identifies an admission with a candidate prompt number, phase and optional evidence sequence. Refusal can free the prompt number but never reuses the attempt ID.
- `turn_results` (owned by `repository/execution`):
  - `session_id` (TEXT FK -> `sessions.id`), `prompt_number` (INTEGER), `outcome` (TEXT), `response` (TEXT NULL), `failure_json` (TEXT NULL), `completed_at_ms` (INTEGER), `duration_ms` (INTEGER).
  - Primary key: `(session_id, prompt_number)`.
- `session_events` (owned by `repository/execution`):
  - `session_id` (TEXT FK -> `sessions.id`), `seq` (INTEGER), `prompt_number` (INTEGER), `kind` (TEXT), `payload_json` (TEXT), `created_at_ms` (INTEGER).
  - Primary key: `(session_id, seq)`. Execution facts only.
- `session_activity` (`repository/activity`): `(session_id, seq)` references an execution event at that position or a canonical `workflow_events` row by run and revision. Workflow references retain the session prompt, envelope time and fractional event time. Inspection reconstructs the public history from these references.
- **Derived session memory index (`state_dir/memory.db`, owned by `repository/memorydb`)**: Separate, disposable SQLite WAL database storing normalized verbatim chunks (`memory_chunks` + `memory_chunks_fts` FTS5 index), conversation watermarks (`memory_conversations`), and model-bound L2-normalized float32 embeddings (`memory_embeddings`). Authoritative mutable metadata (titles, archive status, work stages, and `projects.memory_excluded`) remains strictly in `subfleet.db`; `usecase/memory` coordinates dirty-ID indexing, sequential background embedding via `infra/memoryhttp`, generation-fenced purges/rebuilds, shared delegated transcript projection (`internal/pkg/projection/transcript`), five pull-only MCP `memory_*` tools, and Web Workbench global/in-conversation search.

## Programming Interfaces

Interfaces and their command/response types are owned by the consuming package and verified with compile-time assertions in implementing packages. All exported constructors (`controller/mcp.New`, `controller/http.New`, `infra/logging.New`, `driver/*.New`, etc.) return concrete pointer types while their packages declare compile-time assertions for every implemented interface (including standard-library `http.Handler` and `slog.Handler`). When one provider satisfies multiple consumer interfaces (`usecase/catalog`, `infra/projectdir`), consumers either use distinct method names for distinct views or share `internal/domain/*` / standard-library types to avoid Go method-name collisions:

- `controller/mcp.Usecase` (MCP discovery, delegation, workflow, and memory operations):
  - Location: `internal/controller/mcp/interfaces.go`
  - Consumer: `controller/mcp`; Provider: `usecase/mcp`.
- `usecase/mcp.Catalog`, `usecase/mcp.Orchestrators`, `usecase/mcp.Sessions`, `usecase/mcp.Status`, `usecase/mcp.Workflows`:
  - Location: `internal/usecase/mcp/interfaces.go`
  - Consumer: `usecase/mcp`; Providers: `usecase/catalog`, `usecase/orchestrator`, `usecase/execution`, `usecase/status`, `usecase/workflow`.
- `controller/http.ReloadUsecase`, `controller/http.CatalogUsecase`, `controller/http.OperatorUsecase`, `controller/http.HookUsecase`:
  - Location: `internal/controller/http/interfaces.go`
  - Consumer: `controller/http`; Providers: `usecase/daemon`, `usecase/catalog`, `usecase/operator`, `usecase/hook`.
- `usecase/daemon.SessionLifecycle` (atomic sweep of managed definitions for a driver kind, with a prune callback that receives retained references, `BeginShutdown`, `Close`), `CatalogLifecycle` (`Publish`), `AutoArchiveConfigSync` (propagates `server.auto_archive_after_days` changes to `usecase/lifecycle`'s startup and hourly background inactivity sweeper), `ManagedAgentManager` (wired as `map[driver.Kind]ManagedAgentManager` in `internal/app`), `ConfigLoader`:
  - Location: `internal/usecase/daemon/interfaces.go`
  - Consumer: `usecase/daemon`; Providers: `usecase/execution`, `usecase/catalog`, `usecase/lifecycle`, `infra/driver/tmux`, `infra/driver/acp`, `internal/config`.
  - Note: `usecase/daemon` receives concrete `*slog.LevelVar` directly in its constructor (no custom logging interface).
- `usecase/operator.SessionSource` (Live-owned non-blocking coalescing wakeup subscriptions + in-memory live overlay carrying `AttachHint` and active write-fault states), `SessionQueryRepository` (unscoped listings, SQL project-scoped queries, keyset-paginated event history reads), `RunQueryRepository` (active and recent progress), `ProjectDirResolver`, `WorkflowDiagnostics`:
  - Location: `internal/usecase/operator/interfaces.go`
  - Consumer: `usecase/operator`; Providers: `usecase/live`, `repository/inspection`, `repository/workflow`, `infra/projectdir`, `usecase/workflow`.
- `usecase/orchestrator.Repository`, `ProjectDirResolver`, `WriteFaultReader`:
  - Location: `internal/usecase/orchestrator/interfaces.go`
  - Consumer: `usecase/orchestrator`; Providers: `repository/registration`, `infra/projectdir`, `usecase/live`.
- `usecase/status.SessionReader`, `LiveObserver`:
  - Location: `internal/usecase/status/interfaces.go`
  - Consumer: `usecase/status`; Providers: `repository/inspection`, `usecase/live`.
- `usecase/hook.Catalog`, `usecase/hook.Orchestrators`, `usecase/hook.SessionStatus`, `usecase/hook.Workflows`:
  - Location: `internal/usecase/hook/interfaces.go`
  - Consumer: `usecase/hook`; Providers: `usecase/catalog`, `usecase/orchestrator`, `usecase/status`, `usecase/workflow`.
- `usecase/execution.Driver` (prepare and launch an initial or resumed conversation; validate saved launch data), `RetainedDriver` (recover or release a verified retained resource without launching or sending input), `AgentHandle` (submit input, interrupt, and close a live conversation), `AttachableHandle` (optional capability exposing `AttachHint()` for terminal-backed handles), `SessionRepository` (reservation, admission, turn commits, launch, recovery and saved agent references), `ViewReader`, `LivePublisher`, `ProjectDirResolver`, `WorkflowSupport` (task guidance and scoped failure reporting), `CatalogPolicy` (authorization and immutable launch selection for the acting agent and target):
  - Location: `internal/usecase/execution/interfaces.go`, `internal/usecase/execution/driver_contract.go`
  - Consumer: `usecase/execution`; Providers: `infra/driver/*`, `repository/execution`, `repository/inspection`, `usecase/live`, `infra/projectdir`, `usecase/catalog`, `usecase/workflow`.
- `repository/execution.AssignmentWriter`:
  - Location: `internal/repository/execution/interfaces.go`
  - Consumer: `repository/execution`; Provider: `repository/workflow`.
- `usecase/workflow.ActivationText`:
  - Consumer: `usecase/workflow`; Provider: the activation presenter in `controller/mcp`, supplied by `app`.
- `usecase/workflow.Repository`, `ProjectDirResolver`, `Catalog`, `LivePublisher`:
  - Location: `internal/usecase/workflow/interfaces.go`
  - Consumer: `usecase/workflow`; Providers: `repository/workflow`, `infra/projectdir`, `usecase/catalog`, `usecase/live`.
- `usecase/catalog.AvailabilityChecker`:
  - Location: `internal/usecase/catalog/interfaces.go`
  - Consumer: `usecase/catalog`; Providers: `infra/driver/*` (wired directly as `map[driver.Kind]AvailabilityChecker` in `internal/app`).
- `internal/config.DriverConfigDecoder`, `internal/config.OrchestratorClientConfigDecoder`:
  - Location: `internal/config/interfaces.go`
  - Consumer: `internal/config`; Providers: `infra/driver/pi`, `infra/driver/codex`, `infra/driver/acp`, `infra/driver/tmux` (drivers), and `infra/antigravity/config`, `infra/claude/config`, `infra/codex/config`, `infra/pi/config` (orchestrator clients, wired via `app.OrchestratorClientDecoders()`).
- `infra/driver/acp.Profile` and `infra/driver/acp.Session` (plus optional `StartupRetrier`, `SessionValidator`, `ManagedDefinitionProfile`, `OptionFallbackProfile`, and `StartupCleaner`):
  - Location: `internal/infra/driver/acp/interfaces.go`
  - Consumer: `infra/driver/acp`; Providers: `infra/driver/acp/generic`, `infra/driver/acp/antigravity` (wired as `map[driver.ProfileKind]ProfileRegistration` in `internal/app`).
  - Both profiles negotiate ACP v1. The driver matches a `session/prompt` response to an outstanding request to determine turn completion. A `usage_update` marks a model step, not the end of a turn. While idle, unsolicited `session/update` output neither starts a turn nor revises a settled result. See [ACP v1 and background work](operation.md#acp-v1-and-background-work).
- `infra/driver/tmux.Profile` and `infra/driver/tmux.Session` (plus optional `ManagedDefinitionProfile`):
  - Location: `internal/infra/driver/tmux/interfaces.go`
  - Consumer: `infra/driver/tmux`; Provider: `infra/driver/tmux/antigravity` (wired as `map[driver.ProfileKind]ProfileRegistration` in `internal/app`).
- `controller/setup.Usecase`, `usecase/setup.Installer`, `usecase/setup/antigravity.Store`, `usecase/setup/claude.Store`, `usecase/setup/codex.{Store,AppServer}`, `usecase/setup/pi.Store`:
  - Consumer/Provider chain: `controller/setup` -> `usecase/setup` (+ `antigravity`, `claude`, `codex`, `pi`) -> `infra/setup/{antigravity,claude,codex,pi}`.
- `controller/hook.Runner`, `usecase/clienthook.{DaemonClient,StateStore,CheckpointReader}`:
  - Consumer/Provider chain: `controller/hook` -> `usecase/clienthook` -> `infra/hookclient`, `repository/hookstate`, `infra/antigravity/checkpoint`.
- `controller/bridge.Usecase`, `usecase/bridge.Upstream`:
  - Consumer/Provider chain: `controller/bridge` -> `usecase/bridge` -> `infra/mcpbridge`.

## Contracts

- **MCP Tool Contract**:
  - Type: stdio (`subfleet mcp`) with internal Streamable HTTP (`/mcp`) to the daemon.
  - Operations: `subagent_*` delegation tools, `workflow_*` tools plus prompt discovery and preview with a catalog, and caller-dependent `memory_*` tools.
  - Tool descriptions, input fields, outputs and tool errors: [MCP tool contract](mcp-contract.md).
  - Location: `internal/controller/mcp/`.
- **Operator HTTP API**:
  - Type: REST (strict `oapi-codegen`) + dedicated streaming SSE/JSONL over loopback HTTP (`127.0.0.1`).
  - JSON REST endpoints (`server.gen.go` `StrictServerInterface` with `exclude-tags: [streaming]`; `client.gen.go` `ClientWithResponses`): `GET /health`, `GET /api/v1/agents`, `GET /api/v1/sessions`, `GET /api/v1/workflow-runs`, `GET /api/v1/workflow-errors` (optional `agent`, `project` and `git_common_dir` filters), `POST /api/v1/reload`, `POST /api/v1/hooks/session-start`, `POST /api/v1/hooks/restore`.
  - Streaming endpoint (dedicated `http.Handler` in `controller/http`): `GET /api/v1/sessions/{id}/events` (`Accept: application/x-ndjson` or omitted/`*/*` bounded chunked JSONL snapshot, or `Accept: text/event-stream` live SSE stream).
  - Session, run, history and workflow error queries intersect workspace filters with the exact, case-sensitive recorded initiator. This is the external label `orchestrator` or the role that launched the session. A role's current grants and catalog membership do not affect inspection. Each history request applies its supplied filters, including when resuming an SSE stream.
  - Each JSONL line or SSE data field carries the generated `HistoryEvent` with a typed `HistoryPayload`. The repository decodes committed rows to history facts, retaining recorded empty or false values. The HTTP publisher maps those facts to public fields for both formats. An event with no facts has payload `{}`. Failure text and any saved pane screen are separate members.
  - Location: `api/operator/` (TypeSpec -> OpenAPI -> `oapi-codegen` `types.gen.go`, `client.gen.go`, `server.gen.go`, and `webapi/server.gen.go`).
- **Web Workbench API and Embedded SPA**:
  - Type: REST (strict `oapi-codegen` `webapi.StrictServerInterface` with `include-tags: [web, reload]`, `exclude-tags: [streaming]`) + unified per-tab SSE (`GET /api/v1/web/stream`) + embedded static SPA (`//go:embed dist` from `web/`).
  - The [TypeSpec contract](../api/operator/main.tsp) covers task browsing, launch, conversation controls, stop scopes, operation lookup, review, file access and reload. Snapshots and stream cursors let the browser reconcile missed activity without replaying commands.
  - Static SPA assets are pre-compressed at build time (`.br`/`.gz`) with `Accept-Encoding` negotiation, coarse vendor chunk splitting, and lazy loading for heavy secondary views behind `ChunkErrorBoundary`, keeping initial remote loads bounded while API/SSE responses remain uncompressed.
  - Served via loopback fallback delegation on `controller/http` in default local-only mode, or also on a dedicated fail-closed TCP listener (`server.web`) that never mounts `/mcp`, `/api/v1/hooks/*`, or unrelated Operator routes.
  - Location: `api/operator/webapi/`, `internal/controller/web/`, `web/`.
- **Driver Event Stream**:
  - Drivers publish `usecase/execution.DriverEvent` values on a session-scoped channel. `LaunchRequest` carries the handle epoch and attempt ID; `Input` identifies the attempt even on a reused handle.
  - The driver distinguishes a confirmed process exit (`ProcessExit`) from loss of the observation stream (`ObservationLost`). The event types are defined in `internal/usecase/execution/driver_event.go`.
  - Barrier requests carry a buffered `Ack chan error`. Authorization checks the handle epoch and attempt ID, not merely the presence of a handle. A failed commit cannot grant permission. The actor checks Stop and shutdown again before granting an effect.
  - Location: `internal/usecase/execution/`.

## Key Behavior

Each workflow request uses one immutable publication of definitions and grants. External clients share standalone runs. A delegated session owns at most one active run. The session reference alone scopes run access, including guarded writes: null selects standalone work. Start keys are unique across all standalone directories or within one delegated session. An exact retry reads the saved run before applying new-start grants or checking the directory. Changes require the active revision; a conditional update and any replacement commit together. Session workers obtain guidance before follow-ups and preserve accepted conversations if lookup fails.

Launch selection takes the target role and optional initial workflow from one catalog generation. Execution reserves the session and any assignment in one transaction. The first ordinary message carries the saved activation. Until acceptance commits, the session tracks the pending run for recovery. A terminal failure or stop before acceptance prevents delegated access and marks the assignment failed in the same commit, even without a current catalog. Execution reports transaction failures to the workflow error view with the original scope, even if reservation rolled back.

The bridge reads the optional global session ID once. Every internal request carries the fixed bridge marker and the same optional ID. SDK bearer middleware binds a nonempty user ID to the negotiated transport so later requests cannot change context. Only an unknown transport session permits reinitialization and a single retry before dispatch.

`usecase/orchestrator` resolves the delegated executor, origin and depth from SQLite for each privileged operation. A non-null committed turn start time proves first acceptance. A still-starting session can retry unless a live write fault invalidated its reservation. A native ID alone cannot authorize delegation or resume. An owner token is valid only in its original external context or its exact parent session. Changes to grants affect new discovery and launch, not existing ownership.

The worker gives the driver original input and extra context separately. Drivers preserve recognized native commands and use the composed ordinary message for submission and native echo matching. The actor journals the original input and preserves all fields of recorded tool calls and results, including during recovery.

Internal failures retain their causes until serialization. Operator responses and logs use the original diagnostic text. The MCP controller chooses advice from the action, refusal reason and delivery facts, independently of that text. The bridge distinguishes that advice from SDK errors raised before dispatch, which can quote raw arguments. It reports those diagnostics and transport failures on stderr, keeping the JSON-RPC response correlated with the caller's request.

- **Lazy execution actors and independent live observation**:
  - Restore reconciles saved attempts and retained resources before activating staged actors and watchers. Cold reads need no actor.
  - Wait subscribes to Live before reading batch state. Live also owns per-session history subscriptions. Neither subscription depends on a resident actor.
  - Execution orders command handoff and actor eviction under the same registry lock. It never holds that lock across driver I/O.
  - Start reserves its first attempt with the session. A follow-up commits a new attempt before slow resume or submission. The worker performs blocking I/O while the actor processes cancellation and events. Dispatch intent is not acceptance; refusal preserves the previous result. A retry is authorized against the running turn, not a newer steering candidate.
  - Retire late handles through the worker, not inline. An authorized tmux creation collects its pane identity under a bounded timeout even if cancelled, so cleanup can verify ownership without sending input.
  - Every launched `AgentHandle` has a daemon-local handle generation. While explicit stop drains the exact retiring handle, the actor may still apply its final observations, including natural settlement, unless a storage fault already detached it. It rejects new input from that handle and events from obsolete handles, replying `ErrStaleHandle` to rejected barriers. When an `AgentHandle` implementing `AttachableHandle` attaches, the actor records its `AttachHint()` in `usecase/live` and clears it on detach.
  - A live write fault matches both execution revision and attempt ID. A workflow commit can wake history readers but cannot clear the fault.
  - Outside shutdown, eviction requires no handle, worker job, pending release, queued command or unresolved storage fault.
- **Transactional dual-pool SQLite WAL**:
  - `repository/sqlite` initializes and migrates the writer `*sql.DB` first (`SetMaxOpenConns(1)`, `_txlock=immediate`, per-connection DSN `_pragma` ordered with `busy_timeout=5000` first, then `journal_mode=WAL`, `synchronous=NORMAL`, `foreign_keys=1`), and then opens the concurrent reader `*sql.DB` (`SetMaxOpenConns(N)`, per-connection DSN `_pragma` for `busy_timeout=5000`, `query_only=1`, `foreign_keys=1`, without write PRAGMAs).
  - Execution checks revision and attempt ID, committing state, results, events and activity together. `last_event_seq` is a reader cursor allocated from durable state, never an execution write predicate.
  - Workflow records each selected delegated activity reference in its own transaction, including initial assignment in the reservation transaction. Replacement contributes only the predecessor’s replacement; standalone runs contribute no session activity. Reference failure rolls back the mutation. A later presentation or notification failure cannot undo the commit.
- **SQLite initialization**:
  - The Goose library applies numbered, embedded SQL migrations from `internal/repository/sqlite/migrations/` before the daemon starts listening. Goose records each version in `goose_db_version` in the same transaction as the schema change. This table is the only version store. If the recorded version is higher than the highest embedded migration, startup fails without applying SQL or changing the schema. The daemon runs only forward migrations and needs no external migration command.
  - `launch_settings_json` and `driver_launch_json` are write-once immutable after session creation; driver-owned JSON blobs (`driver_launch_json`, `runtime_json`, `observation_json`) are opaque bytes decoded solely by the owning driver.
- **Unified operator read model and non-blocking SSE/JSONL streaming**:
  - Unscoped and project-scoped session listings execute against the SQLite reader pool, matching the Git common directory by exact equality when requested, performing nested-root deduplication (for `root == "/"`, matching `substr(physical_cwd, 1, 1) = '/'`; for all other normalized `root` values with trailing slashes stripped, `BINARY` range predicates `physical_cwd = ? OR (physical_cwd > root||'/' AND physical_cwd < root||'0')`) and exact initiator filtering in SQL *before* applying the 24-hour inspection window (`COALESCE(last_turn_at_ms, updated_at_ms)`) and `LIMIT 20` on inactive sessions, then merging the live overlay (`AttachHint` and any active write-fault states) from `SessionSource`.
  - The workflow repository applies the same scope to active and recently closed runs without reading private definitions. Joining the linked session for executor attribution does not limit runs to the session discovery window. The Operator API serves session listings, workflow runs, and recent workflow errors independently. Session history is addressed by ID and can resume from a sequence cursor even when the session is outside the discovery window. A live write fault belongs to the session summary because the failed write may have left no journal event.
  - JSONL history snapshots (`Accept: application/x-ndjson` or omitted/`*/*`) stream using HTTP/1.1 chunked transfer encoding over short keyset-paginated SQLite read transactions (`seq > ? AND seq <= max_seq LIMIT N`) so paused clients never pin WAL checkpoints.
  - SSE readers subscribe to a Live-owned non-blocking coalescing wakeup channel (`chan struct{}` capacity 1) on `usecase/operator.SessionSource`, reading committed rows from the SQLite reader pool (`WHERE session_id = ? AND seq > ?`) so a slow HTTP client never stalls a session actor.
- **Managed chat lifecycle**:
  - A top-level registration identifies a task. Only a managed task has a daemon-owned depth-zero conversation with a pinned launch configuration and physical workspace. A fresh bridge binding on reopen preserves the owner, delegated sessions and standalone workflow.
  - SQLite records command receipts separately from accepted turns. Execution serializes dispatch per conversation, advances the FIFO queue after normal completion and holds remaining items after interruption, failure or Stop. An ambiguous native write is not replayed automatically. The browser retains drafts and operation IDs for reconciliation.
- **Config reload and atomic managed-agent sweep**:
  - Reloads are serialized in `usecase/daemon`. The daemon validates the complete candidate, including driver-owned option conflicts, and materializes its managed definitions before publishing it. Validation does not probe executable availability. The terminal driver only prunes files the current daemon exclusively installed and can still identify as unchanged. It does not claim existing files, even when their names and bytes match. It compares retained targets by file identity so directory aliases do not break retention.
  - Execution registers each selection under the admission lock, then releases the lock before preparation. `SweepManagedAgents` snapshots pending selections, waits outside the lock for their references and reads durable references before pruning. This protects the handoff to storage, including cold resumable conversations. Drivers interpret their opaque bindings.
- **CLI version compatibility**:
  - Each versioned driver or profile owns an immutable `compat.Compatibility[T]` table mapping lower semantic-version boundaries to typed executable operation sets. Probing (`CheckAvailability`, `PrepareLaunch`, `PrepareResume`) selects the greatest boundary not above the installed CLI version (falling back to the oldest route below the lowest boundary when any configured minimum is satisfied) and logs a warning if the version is not in the route's verified list. Verification status never changes the operations or appears in availability responses. Drivers persist `(handler_id, installed_version)` in `sessions.handler_id` and `sessions.installed_version` on initial launch and on every relaunch before spawning the process, and resolve saved bindings by `handler_id` (`ValidateSaved`, `Launch`, `Recover`) so surviving resources restore with the exact operations that launched them. Live handles and protocol loops receive their resolved operation set before any background goroutine starts.
- **Ordered 4-phase graceful shutdown (orchestrated by `internal/app`)**:
  1. Phase 1: `app.Serve` calls `daemon.BeginShutdown()` to close reload and session-work admission, then `mcpController.BeginShutdown()` to close MCP admission and cancel in-flight tool handlers. `app.Serve` cancels the shared HTTP context to stop open SSE streams and other cancellable requests, and starts closing SDK sessions asynchronously. Admitted reload computation is detached from that context.
  2. Phase 2: stop accepting connections and drain ordinary HTTP requests for the usual grace period. If it expires, close remaining ordinary connections. On protected HTTP/1.x reload connections, wait for the server to flush or close the connection; `ConnState` signals that transition, not peer receipt. The write deadline starts at the headers, after the generated visitor has encoded the response.
  3. Phase 3: run a final close sweep of any `mcp.ServerSession` initialized just before Phase 2 and drain in-flight MCP handlers, then call `daemon.Close(ctx)` to wait for admitted reloads before draining resident actors and releasing resources retained by cold sessions. Catalog probes are joined by their request handlers.
  4. Phase 4: close SQLite reader and writer pools and flush `internal/infra/logging`.

## Configuration

- **Process/CLI environment variables**: `SUBFLEET_CONFIG` selects the configuration file. The bridge checks `SUBFLEET_SESSION_ID` separately so that absence selects external access and an empty value fails.
- **Daemon configuration** (loaded from reloadable YAML file via `internal/config` into `internal/domain/config`):
  - `server`: `host` (`127.0.0.1`), `port` (default `7337`), optional `web` (`host`, `port` defaulting to `7338` when a dedicated listener is configured), `state_dir`, `idle_ttl_seconds`, `auto_archive_after_days` (non-negative integer, default `30`; `0` disables background auto-archiving), `max_depth`, `log_level`, `log_max_size_mib` (positive integer, default `10`), `log_max_archives` (positive integer, default `3`), plus driver-owned server fields (`server.tmux_socket` validated by `infra/driver/tmux` even when no tmux backend is configured).
  - `backends`: driver `type`, optional `profile`, executable `bin`, `extra_args`, `env`, and driver/profile-specific backend settings validated by `DriverConfigDecoder` and carried as opaque JSON bytes.
  - `orchestrator`: optional top-level grants for roles and workflows (each defaulting to all configured targets), shared orchestrator profile settings (`agent_name`, `instructions`, `instructions_file`), named Workbench choices under `orchestrator.managed`, and strictly validated client-specific subsections under `orchestrator.clients.<client>` (`antigravity`, `claude`, `codex`, `pi`) validated by `OrchestratorClientConfigDecoder`.
  - `agents`: launchable roles with their own grants, each defaulting to none. Roles bind a backend with description, model, thinking/effort, instructions, YAML-relative `instructions_file`, tool filters, tags, optional `idle_ttl_seconds`, optional `memory_scope` (`none|current|workspace|all`), and driver-specific per-agent options validated against the selected backend and carried as opaque JSON bytes.
  - `memory`: optional hot-reloadable session memory settings (`enabled` defaulting to `true`, plus independent optional `embeddings` and `reranker` HTTP endpoints with `base_url`, `model`, `api_key_env`, and `timeout`; optional query and document prefixes apply only to `embeddings`).
  - `workflows_dir`: optional directory of workflow definitions. Validation and literal prompt expansion precede publication; omission disables workflow requests without changing saved runs.
- **Restore validation**: for records selected for recovery, `repository/execution` decodes `launch_settings_json`. `Driver.ValidateSaved` checks the prepared launch, including `driver_launch_json`, without applying YAML-only defaults or path normalization. When a retained resource exists, `RetainedDriver.Recover` decodes `runtime_json` and verifies ownership. Start with an empty state directory for a new installation; recovery applies to the same version.
- **Reload behavior**: listener address, `state_dir`, `worktrees_dir`, and log rotation limits remain fixed after startup; `POST /api/v1/reload` reads the startup YAML path and updates discovery, agent permissions, managed agents, the log level and settings for new launches, including the tmux socket. Existing conversations keep their saved launch settings. A request accepted before shutdown finishes independently of the connection. The `200` response with `{"applied":true}` confirms that the candidate was published, even if a later reload has already superseded it; if the sweep fails, the same response also includes `warning` with the original error, independently of log level. The daemon logs that error at warning severity under the active threshold. Validation and materialization failures log at error level and return `400` with the original error and leave the active snapshot unchanged. A valid local reload request dispatched after admission closes returns `503` with a JSON error.
  - **Access**: discovery and launch use the acting agent's current grants. Operator reads use the stored initiator and workspace, never current grants. Reload cannot invalidate an open stream. Reconnecting to Operator history after reload uses the same stored scope and honors the requested cursor.

## Non-Functional Considerations

- **Reliability**: Dual-pool SQLite WAL with per-connection `foreign_keys = 1` and `busy_timeout = 5000`; detached POSIX process groups (`Setpgid`) with escalating `SIGTERM` -> `SIGKILL` termination; explicit crash recovery and adoption.
- **Scaling and performance**: Daemon execution targets a single-machine workload (tens of concurrent subagent sessions): dedicated writer and reader pools allow unblocked operator/SSE reads during active session writes, and SQLite indexes on `physical_cwd`, `last_turn_at_ms`, and `(session_id, seq)` serve project-scoped queries and incremental history reads without archive scans. For direct remote Web UI access over constrained links without a compressing reverse proxy, static assets use build-time `.br`/`.gz` pre-compression, coarse vendor chunks, and lazy-loaded secondary modules (enforced by build-time startup budget checks), while initial API/SSE endpoints return bounded summaries and fetch full histories, diffs, and file contents on demand.
- **Security**: Loopback-only primary listener (`127.0.0.1`) with strict `Host` and `Origin` header validation for MCP, hooks, and Operator APIs; optional dedicated `server.web` listener is fail-closed (never mounting `/mcp`, `/api/v1/hooks/*`, or non-web Operator routes), enforces loopback IPv4/IPv6 authority checks in `local` mode and Go stdlib `http.NewCrossOriginProtection()` in `lan` mode, and serves all Web UI responses with strict CSP (`script-src 'self'`), `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, and DOMPurify Markdown sanitization; owner verification by SHA-256 digest and connection context; the public bridge marker and global session IDs do not authenticate local processes; `HOME` environment variable never overwritten. Logs and history are local operator data preserving original errors and recorded tool inputs/outputs.
- **Observability**: Global `log/slog` with context (`slog.InfoContext`, `slog.WarnContext`, `slog.ErrorContext`), constant log messages with structured attributes, rotating JSONL log file in `state_dir` via `internal/infra/logging` (omitting raw terminal screen snapshots), optional foreground stderr output, and hot-reloadable log severity via `*slog.LevelVar`.

## Architectural Decisions

- `DEC.01`: **Lazy two-level per-session actor + command worker with separate live registries and session-scoped discriminated `DriverEvent` channel**:
  - What: drivers emit concrete discriminated `usecase/execution.DriverEvent` structs (`Kind` checked by `exhaustive`, `HandleEpoch`, optional `Ack chan error`) into a session-scoped channel consumed by a lazily spawned session actor; long-running driver I/O runs in a serialized command worker; `subagent_wait` and SSE wakeup registries belong to `usecase/live`, separate from Execution’s atomic command handoff.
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
- **Mitigation**: Web Workbench and Operator HTTP endpoints provide full inspection without opening the database manually; `task generate` runs both `oapi-codegen` passes in one command.

## Assumptions

- `go.mod` pins `modernc.org/sqlite` and `github.com/modelcontextprotocol/go-sdk`. The final integration gate exercised SQLite and MCP on Linux.
- The Linux and macOS implementations rely on POSIX process groups (`Setpgid`) and `tmux` 3.x for terminal sessions. The [UNT.13 runtime evidence](specs/features/subfleet-runtime/plan.md#final-runtime-evidence) covers Linux Go processes, controlled CLI peers, and private PTYs. macOS arm64 was cross-built only; no native backend CLI, provider, or model turn was verified.

## Open Questions

No open questions.

## Standards Deviations

- `ifaceguard.cfg` excludes generated `oapi-codegen` files (`.*\.gen\.go$`) alongside generated mocks (`*_mock.go`) and test files (`*_test.go`), because generated wire packages declare interfaces and concrete stubs in the same package; all hand-written production code remains strictly checked with zero suppressions.

## References

- `AGENTS.md` (project-wide rules, verification commands, and guideline index)
- `docs/guidelines/go-backend.md` (Go backend tech stack, Clean Architecture boundaries, and coding rules)
- `docs/terms.md` (domain glossary)
- `ifaceguard.cfg` (interface ownership, assertion, and constructor linter configuration)
- `.golangci.yml` (static analysis and linter configuration)
