# Architecture: subfleet-go

## Architectural Goals and Constraints

- Provide a single local Go binary (`subfleet`) supporting three modes: loopback daemon (`serve`), MCP stdio-to-HTTP bridge (`mcp`), and interactive terminal monitor (`watch`).
- Decouple business rules from transports (HTTP, MCP, TUI), storage (SQLite), logging infrastructure, and backend CLIs (`pi_rpc`, `codex_app_server`, `tmux_session` with `antigravity` profile) using Clean Architecture.
- Enforce strict consumer-owned interfaces and compile-time implementation assertions (`ifaceguard`) with zero import cycles. Go interfaces are strictly behavioral ports (Dependency Inversion); multi-variant data structures use concrete discriminated structs, never sealed interfaces.
- Guarantee atomic durability and forward-compatible storage evolution in SQLite so adding new fields, drivers, or event kinds does not break existing local databases.
- Support future expansion of the Operator HTTP API (for example, a Web UI and richer management endpoints) through a versioned (`/api/v1/...`) strict OpenAPI contract while keeping streaming endpoints clean and unbuffered.
- Keep the design focused on a trusted local developer environment: loopback-only binding (`127.0.0.1`), no remote multi-tenant authentication, and no overengineering.
- Preserve original error text and root causes across every layer and public contract; structured metadata supplements error text rather than replacing it.

## Key definitions and abbreviations

See `docs/terms.md` for the full domain glossary. Key terms used in this document:

- **MCP**: Model Context Protocol served over Streamable HTTP (`/mcp`) and adapted to stdio via `subfleet mcp`.
- **Session actor**: Lazily spawned per-session goroutine that owns mutable session state, consumes driver events, commits SQLite transactions, and coordinates a serialized command worker for long-running driver I/O.
- **Driver event**: Concrete discriminated struct (`usecase/session.DriverEvent`) sent by a driver to a session actor over a session-scoped channel, with `HandleEpoch` and an optional `Ack` channel for durability barriers.
- **WAL**: SQLite Write-Ahead Logging mode enabling concurrent reads alongside a single active write transaction.

## System Context

- **System boundary**: `subfleet` runs on the developer's local machine as one daemon process (`subfleet serve`) plus short-lived CLI clients (`subfleet mcp`, `subfleet watch`).
- **External consumers**:
  - Local host agents (IDEs, CLI coding agents) connecting over MCP Streamable HTTP (`/mcp`) or `subfleet mcp` stdio bridge.
  - Human operators inspecting sessions, reloading configuration, or running `subfleet watch` over the loopback Operator HTTP API (`/health`, `/api/v1/...`).
- **Neighbor systems**:
  - Backend CLI executables (`pi`, `codex`, `antigravity` via `tmux`) launched as detached POSIX process groups.
  - Local filesystem for YAML configuration, rotating structured logs, managed agent definition files, and the SQLite database file in `state_dir`.

## Solution Overview

- **Core idea**: Host agents interact with one local MCP surface (`init`, `list_subagents`, `start`, `send`, `wait`, `stop`, `status`), while the daemon owns session continuity, backend process lifecycles, caller policy, and durable history.
- **Primary data flow**:
  1. External requests enter through `controller/mcp` or `controller/http`, which validate transport inputs and call their consumer-owned use-case interfaces.
  2. `usecase/session` routes session commands to a lazily created session actor goroutine.
  3. The session actor queues long-running driver I/O (`Launch`, `Send`, `Interrupt`, `Recover`, `Close`) in a non-blocking in-actor queue fed to a single serialized command-worker goroutine per session, while the actor goroutine continuously pumps `DriverEvent` values from its session-scoped `events` channel.
  4. When a driver requires a durability barrier before an irreversible side effect (for example, persisting a tmux target before spawning `tmux new-session`, or committing turn acceptance before prompt input), the `DriverEvent` carries an `Ack chan error`; the session actor commits the change atomically in SQLite via `repository/session` and replies on `Ack`.
  5. After each committed state change or event batch, the session actor notifies active `wait` callers and signals operator SSE subscribers via a non-blocking coalescing wakeup channel so readers query committed rows from the SQLite reader pool independently of actor throughput.
- **Failure modes**:
  - Backend process exit or crash: the driver emits `ProcessExit`; if its `HandleEpoch` matches the active handle, the session actor settles any pending turn as `failed` with preserved stderr, exit status, and failure facts.
  - Mid-turn SQLite write fault: the session actor replies with the storage error on `ev.Ack`, detaches the active handle (bumping `handleEpoch`, canceling the handle context, and dispatching `Close` to the command worker), settles the active turn as `failed` in memory, and exposes that state through the in-memory write-fault overlay so both MCP and Operator reads stay consistent.
  - Daemon crash or restart: on startup, `usecase/daemon` restores sessions from SQLite after driver `ValidateSaved` checks; backends that survived (such as tmux sessions) are adopted in place without resubmitting prompts, while unrecoverable turns are marked failed explicitly.
  - Invalid config on reload: `usecase/daemon` rejects the candidate before publishing it, keeping the active configuration and running sessions intact.

## Components

- `cmd/subfleet`:
  - Purpose: minimal CLI entry point dispatching `serve`, `mcp`, and `watch`, loading CLI/process env vars (`SUBFLEET_CONFIG`, `SUBFLEET_CALLER`, `SUBFLEET_DEPTH`) via `caarlos0/env/v11`.
  - Dependencies: `internal/app`, `internal/config`.
- `internal/app`:
  - Purpose: composition root wiring concrete implementations across all layers, configuring `internal/infra/logging` with a shared `*slog.LevelVar` (injected directly into `usecase/daemon`), registering drivers and driver config decoders, passing the MCP `http.Handler` into `controller/http`, and managing process startup and ordered graceful shutdown.
  - Interfaces: none (uses concrete types only).
- `internal/config`:
  - Purpose: loads and validates reloadable YAML daemon configuration and CLI/process env vars (`caarlos0/env/v11`), owns `DriverConfigDecoder` implemented by `driver/*` (for `server.tmux_socket`, `backends.<name>`, `agents.<name>` cross-field checks, and YAML-relative `instructions_file` resolution), and implements `usecase/daemon.ConfigLoader` returning `internal/domain/config` types with driver settings carried as canonical opaque JSON bytes.
  - Contracts: YAML config file, process environment variables (`SUBFLEET_CONFIG`, `SUBFLEET_CALLER`, `SUBFLEET_DEPTH`).
- `internal/domain`:
  - Purpose: pure business models and rules with zero external dependencies and no serialization tags (`config`, `identity`, `session`, `catalog`, `driver`).
- `internal/usecase/daemon`:
  - Purpose: orchestrates startup restore, serialized configuration reload, atomic managed-agent materialization and pruning sweeps (tracking known managed directories across reloads), dynamic log-level updates via `*slog.LevelVar`, health aggregation, and ordered graceful shutdown.
  - Consumes: `SessionLifecycle`, `OperatorLifecycle`, `CatalogLifecycle`, `ManagedAgentManager`, `ConfigLoader`, plus concrete `*slog.LevelVar` from `log/slog`.
  - Provides: `controller/http.DaemonUsecase`.
- `internal/usecase/catalog`:
  - Purpose: resolves caller policies, filters visible agents, and tracks asynchronous backend availability probes.
  - Consumes: `AvailabilityChecker`.
  - Provides: `controller/mcp.CatalogUsecase`, `controller/http.CatalogUsecase`, `usecase/daemon.CatalogLifecycle`, `usecase/session.CatalogPolicy`, `usecase/operator.CallerPolicy`.
- `internal/usecase/session`:
  - Purpose: owns orchestrator authentication, owner-local and global session ID resolution, lazy session actors and serialized command workers, handle-epoch isolation, turn ordering, `wait` batching with progress cadence, idle TTL release, atomic managed-agent sweep gating during reloads, write-fault overlay tracking, and startup recovery.
  - Consumes: `SessionRepository`, `ProjectDirResolver`, `Driver` (per driver kind), `CatalogPolicy`.
  - Provides: `controller/mcp.DelegationUsecase`, `usecase/daemon.SessionLifecycle`, `usecase/operator.SessionSource`.
- `internal/usecase/operator`:
  - Purpose: queries SQLite reader pool for unscoped session lists, project-scoped watch queries (applying nested-root deduplication and caller visibility in SQL before the 24-hour window and `LIMIT 20` on inactive sessions), merges any active in-memory write-fault overlay from `SessionSource`, and serves committed history streams with reload policy invalidation and non-blocking wakeup subscriptions.
  - Consumes: `SessionSource`, `SessionQueryRepository`, `ProjectDirResolver`, `CallerPolicy`.
  - Provides: `controller/http.OperatorUsecase`, `usecase/daemon.OperatorLifecycle`.
- `internal/controller/http`:
  - Purpose: enforces loopback-only `Host`/`Origin` checks, implements `api/operator.StrictServerInterface` for JSON REST routes (`/health`, `/api/v1/agents`, `/api/v1/sessions`, `/api/v1/reload`, and future Web UI/management routes), mounts a dedicated `http.Handler` on the same `http.ServeMux` for streaming `GET /api/v1/sessions/{id}/events` (chunked JSONL snapshot or live SSE with keepalives, backpressure, pre-header auth errors, and disconnect handling), and mounts `/mcp` as a standard-library `http.Handler` supplied by `internal/app`.
- `internal/controller/mcp`:
  - Purpose: exposes the 7 MCP tools over `github.com/modelcontextprotocol/go-sdk` Streamable HTTP wrapped in an HTTP middleware that validates `(caller, depth)` on `initialize` (returning HTTP 403 on unknown strict callers before reaching the SDK) and binds that immutable pair for the MCP session lifetime; formats model-facing responses, strips raw terminal screen snapshots from MCP replies, and adds retry guidance derived from structured `FailureFacts`.
- `internal/controller/bridge`:
  - Purpose: implements `subfleet mcp` as a transport-level JSON-RPC proxy between `mcp.StdioTransport` and `mcp.StreamableClientTransport`, forwarding `X-Subfleet-Caller` and `X-Subfleet-Depth` headers transparently without re-registering tool schemas.
- `internal/controller/watch`:
  - Purpose: implements `subfleet watch` terminal UI on `bubbletea/v2`, performs startup Git worktree root discovery to populate repeatable `project` query parameters, uses `api/operator` `ClientWithResponses` for JSON endpoints, and uses raw `Client` (`*http.Response`) with an SSE reader for `GET /api/v1/sessions/{id}/events`.
- `internal/repository/session`:
  - Purpose: SQLite persistence (`modernc.org/sqlite`) with dual WAL pools (dedicated writer pool initialized and migrated first, then concurrent `query_only` reader pool), per-connection DSN PRAGMAs, embedded forward-only SQL migrations in `internal/repository/session/migrations/` (`PRAGMA user_version`), monotonic sequence allocation, and atomic transactions for orchestrators, sessions, turn results, and event history.
- `internal/repository/projectdir`:
  - Purpose: validates working directories and resolves physical filesystem paths (symlinks) for project scoping.
- `internal/driver`:
  - Purpose: backend-specific adapters (`pi`, `codex`, `tmux` + `tmux/antigravity`) and shared OS/stream primitives (`common`: detached POSIX process groups, bounded stderr capture, LF/CRLF scanning, executable lookup). Each driver owns its CLI version compatibility table, stable `handler_id` bindings, authored config decoder, and `ValidateSaved` restore validator. `driver/tmux` owns `HandleEpoch` stamping and `DriverEvent` emission while `driver/tmux/antigravity` emits pure profile observations without importing `internal/usecase/session`. Only `driver/tmux` implements `usecase/daemon.ManagedAgentManager`.
- `internal/infra/logging`:
  - Purpose: stateful I/O observability adapter implementing the rotating JSONL `log/slog` handler in `state_dir` (stripping raw terminal screen snapshots from JSONL logs) plus optional foreground stderr output, controlled via a shared `*slog.LevelVar` wired by `internal/app`.
- `internal/utils`:
  - Purpose: stateless leaf helpers (importing only standard library or `internal/domain/*`, never `usecase/*` or `controller/*`); created only when a genuine shared helper is needed.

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
    Operator["`**Operator / Watch**
    HTTP and TUI`"]
    CLIs["`**Backend CLIs**
    pi, codex, tmux/antigravity`"]
    DB[("`**SQLite WAL**
    state_dir/subfleet.db`")]

    subgraph controllers["Controllers"]
        direction LR
        Bridge["`**controller/bridge**
        JSON-RPC stdio proxy`"]
        MCP["`**controller/mcp**
        Streamable HTTP handler`"]
        HTTP["`**controller/http**
        Strict REST + SSE + /mcp mount`"]
        Watch["`**controller/watch**
        bubbletea/v2 TUI`"]
    end

    subgraph usecases["Use Cases"]
        direction LR
        DaemonUC["`**usecase/daemon**
        lifecycle + reload`"]
        CatalogUC["`**usecase/catalog**
        policy + probes`"]
        SessionUC["`**usecase/session**
        actors + workers + wait`"]
        OperatorUC["`**usecase/operator**
        views + history`"]
    end

    subgraph infra["Repositories, Config, and Drivers"]
        direction LR
        Config["`**internal/config**
        YAML + env loader`"]
        Repo["`**repository/session**
        SQLite dual-pool WAL`"]
        Drivers["`**driver/**
        pi, codex, tmux`"]
    end

    Host -->|MCP stdio| Bridge
    Bridge -->|MCP HTTP| HTTP
    Host -->|MCP HTTP| HTTP
    Operator -->|TUI| Watch
    Watch -->|Operator HTTP and SSE| HTTP
    Operator -->|Operator HTTP and SSE| HTTP

    HTTP -->|http.Handler wired by app| MCP
    HTTP -->|DaemonUsecase| DaemonUC
    HTTP -->|CatalogUsecase| CatalogUC
    HTTP -->|OperatorUsecase| OperatorUC
    MCP -->|DelegationUsecase| SessionUC
    MCP -->|CatalogUsecase| CatalogUC

    DaemonUC -->|ConfigLoader| Config
    DaemonUC -->|SessionLifecycle| SessionUC
    DaemonUC -->|OperatorLifecycle| OperatorUC
    DaemonUC -->|CatalogLifecycle| CatalogUC
    DaemonUC -->|ManagedAgentManager| Drivers
    OperatorUC -->|SessionSource| SessionUC
    OperatorUC -->|CallerPolicy| CatalogUC
    SessionUC -->|CatalogPolicy| CatalogUC
    SessionUC -->|SessionRepository| Repo
    OperatorUC -->|SessionQueryRepository| Repo
    SessionUC -->|Driver + DriverEvent chan| Drivers
    CatalogUC -->|AvailabilityChecker| Drivers

    Repo -->|Writer + Reader WAL| DB
    Drivers -->|stdio / tmux| CLIs
```

## Overengineering and Overspecification Considerations

- **Overengineering check**:
  - Two-level per-session concurrency (lazy actor goroutine + serialized command-worker goroutine with non-blocking in-actor queue) + single session-scoped `DriverEvent` channel with `Ack chan error`: justified as the minimal deadlock-free mechanism keeping SQLite commits and state transitions single-threaded per session while drivers execute synchronous durability barriers mid-call (`Launch`, `Send`, `Interrupt`).
  - Dual-pool SQLite WAL (`writer` `SetMaxOpenConns(1)` + `reader` `query_only=1`) with embedded `PRAGMA user_version` migrations and hybrid JSON columns: justified to eliminate `SQLITE_BUSY` write-upgrade failures, enforce per-connection `foreign_keys`, allow concurrent SSE/operator reads, and guarantee forward-compatible schema evolution without external migration frameworks.
  - Split `oapi-codegen` passes (full spec for `types`/`client`; `exclude-tags: [streaming]` for `strict-server`): justified by future Operator API growth (Web UI, management endpoints) paired with unbuffered SSE/JSONL streaming on the same `http.ServeMux`.
  - Direct injection of stdlib `*slog.LevelVar` into `usecase/daemon` instead of a custom `LogLevelSetter` interface: avoids unnecessary wrapper interfaces and reverse dependencies on `internal/infra/logging`.
  - `ManagedAgentManager` implemented only by `driver/tmux`: avoids no-op boilerplate on `driver/pi` and `driver/codex`.
  - No distributed locks, message brokers, write-behind event caches, multi-tier write-fault fallback journals, or remote auth are included because `subfleet` is a local single-daemon developer tool.
- **Overspecification boundaries left to implementers**:
  - Exact SQLite table DDL, column lengths, and secondary index definitions inside `internal/repository/session/migrations/`.
  - Exact TypeSpec file organization under `api/operator/`.
  - Internal channel buffer sizes, backoff timings, and polling intervals inside each driver.
  - Visual layout, keybindings, and styling of the `bubbletea/v2` TUI in `controller/watch`.

## Folder structure

```txt
- cmd/ - new; process entry points with minimal wiring code
  - subfleet/ - new; CLI argument parsing, process env loading, and dispatch to serve, mcp, or watch
- api/ - new; external API specifications and generated wire code (`*.gen.go`)
  - operator/ - new; TypeSpec definitions, OpenAPI spec, `types.gen.go`, `client.gen.go`, and `server.gen.go` (`exclude-tags: [streaming]`)
- internal/ - new; private application packages
  - app/ - new; dependency wiring, driver and config-decoder registry, `internal/infra/logging` setup, startup and ordered graceful shutdown
  - config/ - new; YAML and process env loader, common validation, and `DriverConfigDecoder` contract
  - domain/ - new; pure domain models, value objects, and domain errors (zero serialization tags)
    - config/ - new; immutable runtime configuration model with opaque JSON bytes for driver settings
    - identity/ - new; sf-N, orch-N, and token hash value objects
    - session/ - new; session status, turns, settlements, failure facts, and persisted `SessionEvent` discriminated struct
    - catalog/ - new; caller policy, agent descriptors, availability states
    - driver/ - new; driver kind, version binding, managed agent snapshot, process exit, opaque driver state value objects
  - usecase/ - new; business scenarios and consumer-owned dependency interfaces
    - daemon/ - new; startup restore, serialized reload, managed-agent sweep, log-level reload, shutdown
    - catalog/ - new; caller resolution, agent discovery, availability probing
    - session/ - new; orchestrator auth, lazy session actors + command workers, `DriverEvent`, turn execution, wait, idle TTL, write-fault overlay, recovery
    - operator/ - new; operator session projections, SQLite project watch queries + write-fault overlay merge, history streaming
  - controller/ - new; external input/output adapters and transport validation
    - http/ - new; loopback HTTP server, strict `/api/v1/...` + `/health` handlers, dedicated streaming handler for `/api/v1/sessions/{id}/events`, `/mcp` handler mount
    - mcp/ - new; MCP Streamable HTTP handler with caller/depth session-binding middleware and 7 tool handlers
    - bridge/ - new; transport-level MCP stdio-to-HTTP JSON-RPC bridge
    - watch/ - new; bubbletea/v2 interactive terminal monitor and Git worktree root discovery
  - repository/ - new; persistence and filesystem adapters
    - session/ - new; dual-pool SQLite WAL storage and transactional migration runner
      - migrations/ - new; embedded forward-only SQL migrations (`//go:embed migrations/*.sql`)
    - projectdir/ - new; working directory validation and physical path resolution
  - infra/ - new; infrastructure I/O adapters
    - logging/ - new; rotating JSONL `slog.Handler` (stripping screen snapshots) and stderr foreground output
  - driver/ - new; backend CLI wrappers
    - common/ - new; POSIX process groups, bounded stderr, line scanning, executable lookup
    - pi/ - new; pi_rpc driver and config decoder
    - codex/ - new; codex_app_server driver and config decoder
    - tmux/ - new; tmux_session driver, managed-agent manager, config decoder, and profile contract
      - antigravity/ - new; antigravity profile (no `usecase/session` import), version table, managed agents, transcript reader
  - utils/ - new; stateless leaf helpers (only if needed; no I/O or usecase/controller imports)
- tests/ - new; end-to-end integration tests built with itestkit
```

## Data Models

All durable data is stored in a single SQLite database (`state_dir/subfleet.db`) using typed columns for indexed/queried attributes, `INTEGER` UTC timestamps (milliseconds or nanoseconds) for exact ordering, and JSON columns (`encoding/json/v2`) for extensible or driver-owned payloads:

- `sequences` (owned by `repository/session`):
  - `name` (TEXT PK, e.g. `orchestrator`, `session`), `last_value` (INTEGER) for atomic monotonic allocation of `orch-N` and global `sf-N` without lexicographical `MAX(id)` bugs.
- `orchestrators` (owned by `repository/session`):
  - `id` (TEXT PK, `orch-N`), `token_hash` (TEXT UNIQUE, SHA-256 verifier), `initialized_at_ms` (INTEGER), `last_local_seq` (INTEGER).
- `sessions` (owned by `repository/session`):
  - `id` (TEXT PK, global `sf-N`), `orchestrator_id` (TEXT FK -> `orchestrators.id`), `local_session_id` (TEXT, owner-local `sf-N`), `session_uuid` (TEXT UNIQUE), `agent` (TEXT), `backend` (TEXT), `driver` (TEXT), `caller_id` (TEXT), `cwd` (TEXT), `physical_cwd` (TEXT), `description` (TEXT NOT NULL DEFAULT `''`), `status` (TEXT: `starting|running|idle|suspended|error`), `outcome` (TEXT NULL: `completed|failed|stopped`), `prompt_number` (INTEGER), `last_event_seq` (INTEGER NOT NULL DEFAULT 0), `backend_session_id` (TEXT NULL), `created_at_ms` (INTEGER), `updated_at_ms` (INTEGER), `last_activity_at_ms` (INTEGER), `turn_started_at_ms` (INTEGER), `last_turn_at_ms` (INTEGER, completion time of last settled turn or `turn_started_at_ms`, used for the 24-hour watch window).
  - Constraints: `UNIQUE (orchestrator_id, local_session_id)`.
  - Extensible opaque JSON columns: `launch_json` (write-once immutable resolved launch settings, version binding, managed agent snapshot, driver snapshot), `runtime_json` (retained backend resource state), `observation_json` (driver observation checkpoint), `last_failure_json` (structured `FailureFacts`).
  - Relationships: belongs to one `orchestrators` row; owns many `turn_results` and `session_events`.
- `turn_results` (owned by `repository/session`):
  - `session_id` (TEXT FK -> `sessions.id`), `prompt_number` (INTEGER), `outcome` (TEXT), `response` (TEXT NULL), `failure_json` (TEXT NULL), `completed_at_ms` (INTEGER), `duration_ms` (INTEGER).
  - Primary key: `(session_id, prompt_number)`.
- `session_events` (owned by `repository/session`):
  - `session_id` (TEXT FK -> `sessions.id`), `seq` (INTEGER), `prompt_number` (INTEGER), `kind` (TEXT), `payload_json` (TEXT), `created_at_ms` (INTEGER).
  - Primary key: `(session_id, seq)`.

## Programming Interfaces

Interfaces and their command/response types are owned by the consuming package and verified with compile-time assertions in implementing packages. When one provider satisfies multiple consumer interfaces (`usecase/catalog`, `repository/projectdir`), consumers either use distinct method names for distinct views or share `internal/domain/*` / standard-library types to avoid Go method-name collisions:

- `controller/mcp.DelegationUsecase` (with `onProgress` callback on `Wait`), `controller/mcp.CatalogUsecase`:
  - Location: `internal/controller/mcp/interfaces.go`
  - Consumer: `controller/mcp`; Providers: `usecase/session`, `usecase/catalog`.
- `controller/http.DaemonUsecase`, `controller/http.CatalogUsecase`, `controller/http.OperatorUsecase`:
  - Location: `internal/controller/http/interfaces.go`
  - Consumer: `controller/http`; Providers: `usecase/daemon`, `usecase/catalog`, `usecase/operator`.
- `usecase/daemon.SessionLifecycle` (`Restore`, atomic `SweepManagedAgents(ctx, prune func(ctx, retained) error) error`, `BeginShutdown`, `Close`), `OperatorLifecycle` (`PolicyChanged`, `DrainProjectReads`), `CatalogLifecycle` (`Reload`, `CheckHealth`, `DrainProbes`), `ManagedAgentManager`, `ConfigLoader`:
  - Location: `internal/usecase/daemon/interfaces.go`
  - Consumer: `usecase/daemon`; Providers: `usecase/session`, `usecase/operator`, `usecase/catalog`, `driver/tmux`, `internal/config`.
  - Note: `usecase/daemon` receives concrete `*slog.LevelVar` directly in its constructor (no custom logging interface).
- `usecase/operator.SessionSource` (non-blocking coalescing wakeup subscriptions + in-memory write-fault overlay lookup), `SessionQueryRepository` (unscoped listings, SQL project watch queries, committed event history reads), `ProjectDirResolver`, `CallerPolicy`:
  - Location: `internal/usecase/operator/interfaces.go`
  - Consumer: `usecase/operator`; Providers: `usecase/session`, `repository/session`, `repository/projectdir`, `usecase/catalog`.
- `usecase/session.Driver` (`PrepareLaunch`, `CaptureLaunch`, `ValidateSaved`, `DescribeResource`, `Recover`), `AgentHandle`, `SessionRepository`, `ProjectDirResolver`, `CatalogPolicy` (includes caller visibility and backend availability check on `start`):
  - Location: `internal/usecase/session/interfaces.go`
  - Consumer: `usecase/session`; Providers: `driver/*`, `repository/session`, `repository/projectdir`, `usecase/catalog`.
- `usecase/catalog.AvailabilityChecker`:
  - Location: `internal/usecase/catalog/interfaces.go`
  - Consumer: `usecase/catalog`; Provider: `driver/*` (via registry wired in `internal/app`).
- `internal/config.DriverConfigDecoder`:
  - Location: `internal/config/interfaces.go`
  - Consumer: `internal/config`; Providers: `driver/pi`, `driver/codex`, `driver/tmux`.
- `driver/tmux.Profile`, `driver/tmux.ProfileResolver`:
  - Location: `internal/driver/tmux/interfaces.go`
  - Consumer: `driver/tmux`; Provider: `driver/tmux/antigravity`.

## Contracts

- **MCP Tool Contract**:
  - Type: MCP over Streamable HTTP (`/mcp`) and transport-level stdio bridge (`subfleet mcp`).
  - Operations: `init`, `list_subagents`, `start`, `send`, `wait`, `stop`, `status`.
  - Vocabulary: uses `subagent` in public MCP schema; bearer `orchestrator_token` required on all tools except `init`; structured JSON tool replies with full error text, failure-based retry guidance, and raw terminal screen snapshots omitted.
  - Location: `internal/controller/mcp/`.
- **Operator HTTP API**:
  - Type: REST (strict `oapi-codegen`) + dedicated streaming SSE/JSONL over loopback HTTP (`127.0.0.1`).
  - JSON REST endpoints (`server.gen.go` `StrictServerInterface` with `exclude-tags: [streaming]`; `client.gen.go` `ClientWithResponses`): `GET /health`, `GET /api/v1/agents`, `GET /api/v1/sessions` (optional `caller` and repeatable `project` query parameters), `POST /api/v1/reload`, plus future Web UI/management routes.
  - Streaming endpoint (dedicated `http.Handler` in `controller/http`; raw `Client` from `client.gen.go` in `controller/watch`): `GET /api/v1/sessions/{id}/events` (`Accept: application/x-ndjson` bounded chunked JSONL snapshot, or `Accept: text/event-stream` live SSE stream).
  - Location: `api/operator/` (TypeSpec -> OpenAPI -> `oapi-codegen` `types.gen.go`, `client.gen.go`, `server.gen.go`).
- **Driver Event Stream**:
  - Type: in-process unidirectional session-scoped channel (`chan<- DriverEvent`) carrying concrete discriminated `usecase/session.DriverEvent` structs (`Kind DriverEventKind` checked by `exhaustive`, `HandleEpoch uint64`, `mo.Option[...]` payloads, constructed via variant constructors such as `NewTurnAcceptedEvent` for `exhaustruct_v5` ergonomics).
  - Variants: `BackendSessionBound`, `RuntimeStateChanged`, `InputSent`, `TurnAccepted`, `Observation`, `Output`, `TurnSettled`, `ProcessExit`.
  - Durability-critical variants carry `Ack chan error` (buffer 1) so the driver waits on `<-ev.Ack` or `<-ctx.Done()` until the session actor commits to SQLite (or receives `ErrStaleHandle` if the handle epoch is stale).
  - Location: `internal/usecase/session/`.

## Key Behavior

- **Deadlock-free lazy session actor and serialized command worker**:
  - Actors are spawned lazily on `start`, `send`, or startup adoption/recovery of an active or retained-resource session; cold `suspended`/`error` sessions are read directly from SQLite for `status`/`wait`.
  - Each active session runs one actor goroutine (sole owner of mutable state, SQLite commits, and `events chan DriverEvent` pumping) and one serialized command-worker goroutine executing long-running driver I/O (`Launch`, `Send`, `Interrupt`, `Recover`, `Close`) with a cancellable `context.Context`.
  - Commands flow from the actor to the command worker through a non-blocking in-actor pending queue plus a worker-idle signal in the actor's `select` loop, eliminating actor <-> worker channel deadlocks. If `stop` or shutdown cancels an in-flight `Launch` or `Send` after `RuntimeStateChanged` committed, the worker cleans up or releases the retained resource before settling.
  - Every launched `AgentHandle` is tagged with a monotonic `handleEpoch`; stale-epoch events are discarded immediately, replying `ErrStaleHandle` on non-nil `ev.Ack` so closing driver goroutines never block.
  - On a mid-turn SQLite write fault, the actor returns the error on `ev.Ack`, detaches the active handle (bumping `handleEpoch`, canceling its context, and dispatching `Close` to the command worker), settles the turn as `failed` in memory, and pins the actor in memory (exposing the failed state via the write-fault overlay) until a subsequent durable write succeeds or daemon shutdown.
  - An actor is evicted under the manager mutex only when it has no live handle, no pending commands, no active waiters, and no uncommitted write-fault state.
- **Transactional dual-pool SQLite WAL**:
  - `repository/session` initializes and migrates the writer `*sql.DB` first (`SetMaxOpenConns(1)`, `_txlock=immediate`, per-connection DSN `_pragma` for `journal_mode=WAL`, `synchronous=NORMAL`, `foreign_keys=1`, `busy_timeout=5000`), and then opens the concurrent reader `*sql.DB` (`SetMaxOpenConns(N)`, per-connection DSN `_pragma` for `query_only=1`, `foreign_keys=1`, `busy_timeout=5000`, without write PRAGMAs).
  - Session metadata updates, `last_event_seq` increments, turn results, and event inserts commit in one atomic transaction.
- **Forward-compatible SQLite evolution**:
  - Schema changes use numbered forward-only SQL migrations in `internal/repository/session/migrations/` executed atomically alongside `PRAGMA user_version = N`. Startup fails fast if the database `user_version` exceeds the binary's known version.
  - Driver-owned snapshots (`launch_json`, `runtime_json`, `observation_json`) are stored as opaque JSON bytes owned exclusively by each driver; `launch_json` is write-once immutable after session creation so unknown fields written by newer versions are preserved.
- **Unified operator read model and non-blocking SSE streaming**:
  - Unscoped and project-scoped session listings execute against the SQLite reader pool, performing nested-root deduplication (`BINARY` range predicates `physical_cwd = ? OR (physical_cwd > root||'/' AND physical_cwd < root||'0')` with `/` root handling) and caller visibility filtering in SQL *before* applying the 24-hour watch window (`last_turn_at_ms`) and `LIMIT 20` on inactive sessions, then merging any active write-fault overlay from `SessionSource`.
  - JSONL history snapshots (`Accept: application/x-ndjson`) stream directly from one SQLite read-transaction cursor bounded by `max_seq` using HTTP/1.1 chunked transfer encoding.
  - SSE readers subscribe to a non-blocking coalescing wakeup channel (`chan struct{}` capacity 1) on `usecase/operator.SessionSource` and read committed rows from the SQLite reader pool (`WHERE session_id = ? AND seq > ?`), so a slow `watch` terminal never stalls a session actor.
- **Config reload and atomic managed-agent sweep**:
  - Reloads are serialized in `usecase/daemon`. Candidate config is validated and managed agent files are materialized before publication.
  - `SweepManagedAgents(ctx, prune)` holds the selection gate (blocking only new role selections, never backend launches) across both snapshotting durable+in-flight references and executing `prune` across all known managed directories.
- **CLI version compatibility**:
  - Each driver selects a `handler_id` from its compatibility table based on the probed executable version and stores that binding in `launch_json`. Adoption preserves the saved binding; relaunch probes the executable again.
- **Ordered graceful shutdown**:
  1. Cancel the admission/stream context to stop admitting new work and immediately cancel open SSE streams and MCP `wait` calls.
  2. Call `http.Server.Shutdown` so the listener stops accepting new connections and already-admitted `POST /api/v1/reload` handlers (running on a detached context) finish and flush their replies.
  3. Release or detach active backend sessions through `SessionLifecycle.Close`.
  4. Drain in-flight catalog availability probes (`CatalogLifecycle.DrainProbes`) and admitted operator project reads (`OperatorLifecycle.DrainProjectReads`).
  5. Close SQLite reader and writer pools and flush `internal/infra/logging`.

## Configuration

- **Process/CLI environment variables** (loaded once at startup via `caarlos0/env/v11`): `SUBFLEET_CONFIG`, `SUBFLEET_CALLER`, `SUBFLEET_DEPTH`.
- **Daemon configuration** (loaded from reloadable YAML file via `internal/config` into `internal/domain/config`):
  - `server`: `host` (`127.0.0.1`), `port` (default `7337`), `state_dir`, `idle_ttl_seconds`, `max_depth`, `default_caller`, `strict_callers`, `log_level`, `log_max_bytes`, `log_max_archives`, plus driver-owned server fields (`server.tmux_socket` validated by `driver/tmux` even when no tmux backend is configured).
  - `callers`: per-caller `allowed_agents` (`*` or list) and `can_view_all_sessions`.
  - `backends`: driver kind, executable `bin`, `extra_args`, `env`, and driver-specific backend settings validated by `DriverConfigDecoder` and carried as canonical opaque JSON bytes.
  - `agents`: role definitions binding a backend with description, model, thinking/effort, instructions, YAML-relative `instructions_file`, tool filters, tags, optional `idle_ttl_seconds`, and driver-specific per-agent options validated against the selected backend and carried as canonical opaque JSON bytes.
- **Restore validation**: persisted `launch_json` and `runtime_json` are validated on startup via `Driver.ValidateSaved` without applying YAML-only defaults or path normalization.
- **Reload behavior**: listener address, `state_dir`, and log rotation limits remain fixed after startup; `POST /api/v1/reload` updates discovery, caller policies, new-session settings, managed agents, and the shared `*slog.LevelVar`.

## Non-Functional Considerations

- **Reliability**: Dual-pool SQLite WAL with per-connection `foreign_keys = 1` and `busy_timeout = 5000`; detached POSIX process groups (`Setpgid`) with escalating `SIGTERM` -> `SIGKILL` termination; explicit crash recovery and adoption.
- **Scaling and performance**: Local single-machine workload (tens of concurrent subagent sessions). Dedicated writer and reader pools allow unblocked operator/SSE reads during active session writes; SQLite indexes on `physical_cwd`, `last_turn_at_ms`, and `(session_id, seq)` serve project watch queries and incremental history reads without archive scans.
- **Security**: Loopback-only listener (`127.0.0.1`) with strict `Host` and `Origin` header validation; orchestrator bearer tokens stored only as SHA-256 hashes; `HOME` environment variable never overwritten; secrets omitted from structured logs.
- **Observability**: Global `log/slog` with context (`slog.InfoContext`, `slog.WarnContext`, `slog.ErrorContext`), constant log messages with structured attributes, rotating JSONL log file in `state_dir` via `internal/infra/logging` (omitting raw terminal screen snapshots), optional foreground stderr output, and hot-reloadable log severity via `*slog.LevelVar`.

## Architectural Decisions

- `DEC.01`: **Lazy two-level per-session actor + command worker with session-scoped discriminated `DriverEvent` channel**:
  - What: drivers emit concrete discriminated `usecase/session.DriverEvent` structs (`Kind` checked by `exhaustive`, `HandleEpoch`, optional `Ack chan error`) into a session-scoped channel consumed by a lazily spawned session actor, while long-running driver I/O runs in a serialized command worker fed from a non-blocking in-actor queue.
  - Why: preserves strict FIFO causal ordering and deadlock-free durability barriers, enforces Dependency Inversion (Go interfaces remain behavioral ports, not data unions), avoids goroutine leaks on cold historical sessions, and eliminates complex multi-method mocks.
  - Alternatives: porting TS's 7-method `DriverEventSink` (rejected due to lock re-entrancy and coupling), running driver I/O directly inside the actor goroutine (rejected due to deterministic `Ack` self-deadlock), or using a `gochecksumtype` sealed interface (rejected because it conflates DIP ports with data unions and violates `ifaceguard`).
- `DEC.02`: **Dual-pool SQLite WAL with embedded `internal/repository/session/migrations/` and opaque JSON driver payloads**:
  - What: persist sequences, orchestrators, sessions, turn results, and events in `state_dir/subfleet.db` using `modernc.org/sqlite` with separate writer (`SetMaxOpenConns(1)`, `_txlock=immediate`, `journal_mode=WAL`, `synchronous=NORMAL`) and reader (`query_only=1`) pools, per-connection DSN `_pragma` settings, transactional `PRAGMA user_version` migrations, and write-once opaque `launch_json`.
  - Why: eliminates manual byte-offset journal boundaries and crash reconciliation across three files, prevents `SQLITE_BUSY` write-upgrade errors, keeps `//go:embed` private to `repository/session`, and supports non-breaking schema evolution.
  - Alternatives: porting the TS multi-file JSON/JSONL store (rejected due to recovery complexity) or a single shared SQLite pool (rejected due to `DEFERRED` write-upgrade contention and blocked reads).
- `DEC.03`: **Versioned `/api/v1/...` Operator HTTP API with split `oapi-codegen` passes (`StrictServerInterface` + dedicated streaming handler) and `*.gen.go` excluded in `ifaceguard.cfg`**:
  - What: generate `types.gen.go` and `client.gen.go` from the full TypeSpec-emitted OpenAPI spec (including `streaming`-tagged `GET /api/v1/sessions/{id}/events`), generate `server.gen.go` (`StrictServerInterface`) with `exclude-tags: [streaming]`, mount a dedicated streaming `http.Handler` in `controller/http`, and serve MCP at `/mcp` via `github.com/modelcontextprotocol/go-sdk`.
  - Why: provides compile-time safety on request bodies, statuses, and DTOs as the Operator API expands (for example, for a future Web UI), avoids duplicate `http.ServeMux` routes or dead strict-server methods, and preserves unbuffered SSE/JSONL streaming.
  - Alternatives: non-strict `ServerInterface` everywhere (simpler for 5 routes, loses compile-time request/response checks as API grows) or one combined `oapi-codegen` pass (causes dead strict-server methods and duplicate-route panics).
- `DEC.04`: **Pure runtime configuration model in `internal/domain/config` and direct `*slog.LevelVar` injection with `internal/infra/logging`**:
  - What: place immutable runtime config structs (with opaque JSON bytes for driver settings) in `internal/domain/config`, keep `internal/config` strictly as the loader/validator, place the rotating `slog.Handler` in `internal/infra/logging`, and pass `*slog.LevelVar` directly into `usecase/daemon`.
  - Why: eliminates `internal/config <-> usecase/daemon` and `internal/utils <-> usecase/daemon` import cycles while avoiding unnecessary wrapper interfaces over `log/slog`.
  - Alternatives: putting config structs in `internal/config` or the rotating logger in `internal/utils` (causes compile-time import cycles and mixes stateful I/O adapters with stateless utilities).

## Architecture Risks

- **SQLite write contention under heavy event bursts** (impact: LOW): multiple active sessions emitting rapid tool/text events share one writer pool. Mitigation: batch event inserts per observation tick in the session actor and configure `_txlock=immediate` + `busy_timeout=5000`.
- **Driver goroutine leak on canceled durability barrier or stale handle** (impact: MEDIUM): if a session stops, shuts down, or replaces a handle while a driver waits on `<-ev.Ack`, the driver goroutine could block forever. Mitigation: every send to `events` and every wait on `ev.Ack` selects on `<-ctx.Done()`, and the actor replies `ErrStaleHandle` on non-nil `ev.Ack` for stale-epoch events.
- **Multi-consumer interface collisions under `ifaceguard`** (impact: MEDIUM): providers serving multiple consumers (`usecase/catalog`, `repository/projectdir`) cannot declare identical method names with differing consumer-owned types. Mitigation: use distinct consumer-oriented method names per view or share `internal/domain/*` types for identical queries.

## Trade-off/technical debt

- **Pros**: idiomatic deadlock-free Go concurrency, lazy actor lifecycle, atomic persistence with zero CGo, unified SQLite operator read model, forward-compatible storage evolution, versioned strict REST contract ready for Web UI expansion, and strict architectural boundaries enforced by `ifaceguard`.
- **Cons**: SQLite database files are binary (require `sqlite3` CLI for manual inspection); maintaining two `oapi-codegen` config files for `api/operator` adds a minor codegen step; `modernc.org/sqlite` increases binary size compared to plain file I/O.
- **Mitigation**: `subfleet watch` and Operator HTTP endpoints provide full inspection without opening the database manually; `task generate` runs both `oapi-codegen` passes in one command.

## Assumptions

- `modernc.org/sqlite` provides sufficient throughput for local single-developer concurrency (tens of concurrent sessions); exact DSN `_pragma`/`_txlock` syntax and `go-sdk` `StreamableClientTransport` APIs will be verified when dependencies are added and exercised under `task check`.
- Target platforms are POSIX-compatible (Linux/macOS) for detached process groups (`Setpgid`) and `tmux` support; verified by integration tests.

## Open Questions

No open questions.

## Standards Deviations

- `ifaceguard.cfg` excludes generated `oapi-codegen` files (`.*\.gen\.go$`) alongside generated mocks (`*_mock.go`) and test files (`*_test.go`), because generated wire packages declare interfaces and concrete stubs in the same package; all hand-written production code remains strictly checked with zero suppressions.

## References

- `AGENTS.md` (project rules, tech stack, and module layout)
- `docs/terms.md` (domain glossary)
- `ifaceguard.cfg` (interface ownership, assertion, and constructor linter configuration)
- `.golangci.yml` (static analysis and linter configuration)
