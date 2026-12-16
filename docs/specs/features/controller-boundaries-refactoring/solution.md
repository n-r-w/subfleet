# Technical Solution: Controller Boundaries Refactoring (`RM06`)

## Problem Statement
See [problem.md](problem.md). The refactoring separates business orchestration and outbound infrastructure/persistence out of `internal/controller/{setup,hook,watch,bridge,http,mcp}`, eliminates daemon-to-CLI-controller and cross-controller imports, deduplicates loopback HTTP and workflow-stage helpers, and relocates `internal/driver/` to `internal/infra/driver/` without changing any public behavior.

## Proposed Solution

### 1. Core Architectural Invariants
1. **Strict Clean Architecture layering across every controller under `internal/controller/`**:
   `controller` (inbound) -> `usecase` (application) -> `repository` | `infra` (outbound)
   - `internal/controller/*`: inbound transport/CLI/TUI adapters only (input reception, validation, conversion to/from internal structures, delegation to `usecase/*`). Zero business logic, zero cross-controller imports, zero direct `infra`/`repository` I/O calls.
   - `internal/usecase/*`: all business/application orchestration, state machines, and projections behind consumer-owned interfaces. Zero `infra/*`, `repository/*`, `api/operator`, `go-sdk/jsonrpc`, `x/ansi`, or `json`/`toml`/`yaml` struct tags.
   - `internal/infra/*` and `internal/repository/*`: outbound I/O, host-client adapters, wire codecs, execution drivers, and persistent local storage implementing consumer-owned interfaces with compile-time `ifaceguard` assertions.
2. **Strict Domain vs DTO vs Response Aggregate separation**:
   - External technical DTOs (`json`/`yaml`/`toml`/`db` tags, `api/operator`, `go-sdk/jsonrpc`) live exclusively at outer boundaries (`controller/*`, `repository/*`, `infra/*`).
   - `internal/domain/` holds only business entities, value objects, aggregates, and domain rules (no UI view-models, no SSE transport batches, no provider-specific client names).
   - Consumer-owned commands and response aggregates live next to their consumer interfaces (`controller/*/interfaces.go`, `controller/watch/viewdata`, `usecase/*/interfaces.go`).
3. **Canonical top-level `internal/` layout**:
   `internal/driver/` is relocated to `internal/infra/driver/` so top-level `internal/` contains only `app`, `config`, `controller`, `domain`, `infra`, `repository`, `usecase`, and `utils`.

### 2. Layer & Dependency Map

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TB
  subgraph CMD["cmd/subfleet (CLI composition roots)"]
    direction LR
    CServe["serve.go"]
    CSetup["setup.go"]
    CHook["hook.go"]
    CMCP["mcp.go"]
    CWatch["watch.go"]
  end

  subgraph APP["internal/app (Daemon composition root)"]
    AppSvc["service.go / config.go"]
  end

  subgraph CTRL["internal/controller (Thin inbound adapters)"]
    direction LR
    HTTP["http"]
    MCP["mcp"]
    SetupC["setup"]
    HookC["hook (+ antigravity, codex)"]
    BridgeC["bridge"]
    WatchC["watch (+ viewdata, render, theme)"]
  end

  subgraph UC["internal/usecase (Business orchestration)"]
    direction LR
    DaemonUC["daemon, catalog, orchestrator, status, session, workflow, hook, operator"]
    SetupUC["setup (+ antigravity, codex)"]
    ClientHookUC["clienthook"]
    BridgeUC["bridge"]
    WatchUC["watch"]
  end

  subgraph OUT["internal/infra & internal/repository (Outbound adapters)"]
    direction LR
    Drivers["infra/driver/* (33 pkgs)"]
    SharedInfra["infra/loopbackhttp, infra/mcpwire"]
    HostLeaf["infra/antigravity (+ config, checkpoint), infra/codex (+ config)"]
    SetupInfra["infra/setup (+ antigravity, codex)"]
    HookOut["infra/hookclient, repository/hookstate"]
    BridgeOut["infra/mcpbridge"]
    WatchOut["infra/operatorclient, infra/projectdir/watch"]
  end

  subgraph CFG["internal/config"]
    direction LR
    CfgRoot["config (+ env, fields)"]
    CfgWatch["config/watch"]
  end

  CServe --> AppSvc
  AppSvc --> HTTP & MCP & DaemonUC & Drivers & HostLeaf & SharedInfra
  CSetup --> SetupC & SetupUC & SetupInfra & AppSvc
  CHook --> HookC & ClientHookUC & HookOut & HostLeaf
  CMCP --> BridgeC & BridgeUC & BridgeOut
  CWatch --> WatchC & WatchUC & WatchOut & CfgWatch

  SetupUC --> SetupC
  SetupInfra --> SetupUC
  ClientHookUC --> HookC
  HookOut --> ClientHookUC
  BridgeUC --> BridgeC
  BridgeOut --> BridgeUC & SharedInfra
  WatchUC --> WatchC
  WatchOut --> WatchUC & SharedInfra
```

### 3. Component Architecture

#### 3.1 Domain & Shared Outbound Infrastructure
- **`internal/domain/config`**: owns `DefaultOrchestratorAgentName` (`"subfleet"`); contains no provider-specific client names.
- **`internal/domain/workflow`**: owns pure untagged `ActiveStageProjection(full bool) StageProjection` (including `FinalActive`) and `FinalStageGuidance` on the `workflow.Run` aggregate.
- **`internal/infra/loopbackhttp`**: shared loopback URL validation and proxy-free, redirect-rejecting `*http.Client` builder with explicit `Timeout`, `ResponseHeaderTimeout` (default `0` for long-lived bridge calls), and `IdleConnTimeout`.
- **`internal/infra/mcpwire`**: shared bridge-daemon wire constants (`Path`, `AuthorizationHeader`, `BridgeMarker`, `DelegatedSessionHeader`, `ManagedByHooksHeader`, `ManagedByHooksValue`, `ProtocolAdvice`).
- **`internal/infra/antigravity`**: stateless leaf package (Markdown frontmatter codec and Antigravity constants `ClientName`, `SubfleetServerKey`, `EventSessionStart`, `EventPostTool`, `EventPreInvocation`) with zero `config`, `usecase`, or `controller` imports.
  - **`internal/infra/antigravity/config`**: single source for `orchestrator.clients.antigravity` YAML schema (`NewConfigDecoder()`, `Settings`, `DecodeSettings`).
  - **`internal/infra/antigravity/checkpoint`**: CLI-hook-only JSONL transcript checkpoint reader implementing `usecase/clienthook.CheckpointReader`, wired only in `cmd/subfleet/hook.go`.
- **`internal/infra/codex`**: stateless leaf package for Codex constants (`ClientName`, `EventSessionStart`, `EventPostTool`).
  - **`internal/infra/codex/config`**: single source for `orchestrator.clients.codex` YAML schema (`NewConfigDecoder()`, `Settings`, `DecodeSettings`).

#### 3.2 `subfleet setup` (`controller/setup` -> `usecase/setup` -> `infra/setup`)
- **`internal/controller/setup`**: thin CLI controller owning consumer-owned `Usecase` interface (`Setup(ctx, Request) ([]Action, error)`, `Names() []string`), CLI input validation, `RunCommand` orchestrator option mapping, and stdout formatting.
- **`internal/usecase/setup`**: implements `controller/setup.Usecase`; owns `Installer` interface (`Name() string`, `Setup(ctx, Options) ([]Action, error)`) with untagged `Options` and `Action` types, and invokes an injected executable resolver on install.
  - **`internal/usecase/setup/antigravity`**: owns Antigravity setup rules, MCP/hook specs, ownership checks, agent materialization policy, and install/uninstall/dry-run planning behind an untagged consumer-owned `Store` interface (with host-client identifiers injected at construction).
  - **`internal/usecase/setup/codex`**: owns Codex setup rules, MCP/hook specs, profile validation, ownership checks, `hooks.state` diffing and uninstall index-shift re-keying, and rollback-on-RPC-failure policy behind untagged consumer-owned `Store` and `AppServer` interfaces (with `ClientSpec` and `SessionIDEnv` injected at construction).
- **`internal/infra/setup`**: shared filesystem/command helpers (`AtomicWriteFile`, `ShellQuoteCommand`, `ExpandHomePath`, `ResolveExecutablePath`).
  - **`internal/infra/setup/antigravity`**: implements `usecase/setup/antigravity.Store` (`json` structs, frontmatter rendering, `DecodeSettings`, atomic file I/O).
  - **`internal/infra/setup/codex`**: implements `usecase/setup/codex.Store` and `AppServer` (`json`/`toml` structs, `go-toml/v2`, `DecodeSettings`, `CODEX_HOME` with `~` expansion injected from `cmd/subfleet/setup.go`, temp dry-run dir management, and `codex app-server --stdio` NDJSON JSON-RPC).

#### 3.3 `subfleet hook` (`controller/hook` -> `usecase/clienthook` -> `infra/hookclient`, `repository/hookstate`, `infra/antigravity/checkpoint`)
- **`internal/controller/hook`**: thin fail-open CLI controller owning `EmptyHookReply`, `MaxHookPayload`, `Adapter`, `Service` (`New(runner, adapters...)`), `RunHook` (including fail-open handling of invalid `SUBFLEET_SESSION_ID`), `ExtractOrchestratorToken`, and consumer-owned `Runner`.
  - **`internal/controller/hook/antigravity`** & **`internal/controller/hook/codex`**: thin stdin/stdout JSON envelope codecs extracting tokens and delegating to `hook.Runner`.
- **`internal/usecase/clienthook`**: provider-neutral client-side hook orchestration implementing `controller/hook.Runner` (`SessionStart`, `RecordToken(conversationID, token)`, `Restore`, pseudo-XML formatting) over consumer-owned `DaemonClient`, `StateStore`, and optional `CheckpointReader` (zero `encoding/json/*` imports).
- **`internal/infra/hookclient`**: implements `usecase/clienthook.DaemonClient` via `infra/loopbackhttp` and `api/operator`, preserving strict fail-open behavior on malformed or non-loopback `--url`.
- **`internal/repository/hookstate`**: implements `usecase/clienthook.StateStore` (`syscall.Flock`-serialized atomic JSON file `<stateDir>/hook-state.json` + `.lock`).

#### 3.4 `subfleet mcp` (`controller/bridge` -> `usecase/bridge` -> `infra/mcpbridge`)
- **`internal/controller/bridge`**: thin stdio MCP controller (`mcp.Connection` framing, lossless conversion between `go-sdk/jsonrpc` and untagged comparable `CallID` / `Frame` DTOs, `Method` retention for error sanitization using `mcpwire.ProtocolAdvice`, consumer-owned `Usecase` interface). Zero `net/http`, zero SSE, zero `controller/mcp` import.
- **`internal/usecase/bridge`**: implements `controller/bridge.Usecase` with zero `go-sdk/jsonrpc` and zero `json` tags. Owns handshake sequencing, `pendingCalls`, admission gating, single-flight `ErrUnknownSession` recovery (`recoveryFlight`), disconnect teardown, and server-frame forwarding via `emit` callback over consumer-owned `Upstream` (with `usecase/bridge`-owned `CallID`/`FrameKind`/`RPCError`/`Frame` contract types and configurable `controlBudget` in `New`).
- **`internal/infra/mcpbridge`**: implements `usecase/bridge.Upstream` over `infra/loopbackhttp` (`ResponseHeaderTimeout: 0`) and `infra/mcpwire`, handling `go-sdk/jsonrpc` / `mcp.CancelledParams` wire framing, `protocolVersion` extraction, `ErrUnknownSession` detection, and SSE scanning.

#### 3.5 `subfleet watch` (`controller/watch` -> `usecase/watch` -> `infra/operatorclient`, `infra/projectdir/watch`, `config/watch`)
- **`internal/controller/watch/viewdata`**: leaf, untagged TUI view-model and response-aggregate types (`Entry`, `EntryKind`, `EntryStatus`, `SubagentCall`, `ToolArgument`, `Session`, `WorkflowRun`, `WorkflowError`, `WorkflowEvent`, `HistorySnapshot`) shared by `controller/watch`, `controller/watch/render`, and `usecase/watch`.
- **`internal/controller/watch`** (+ `watch/render`, `watch/theme`): pure `bubbletea/v2` TUI controller consuming `watch/viewdata` and `watch.{Usecase,Session,Journal,Subscription}` (with `Clean`/`SingleLine` in `watch/theme`), preserving the exact startup sequence (`term.IsTerminal` -> `os.Getwd()` -> `uc.Open(ctx, cwd)` -> `tea.NewProgram`).
- **`internal/usecase/watch`**: implements `controller/watch.{Usecase,Session,Journal,Subscription}` (`Open`, `ListSessions`, `ListRuns`, `ListErrors`, `OpenJournal`, `Snapshot`, `Subscribe`, and transcript `history` projection/correlation/subagent role learning/token redaction). Declares consumer-owned `ScopeResolver` (implemented by CLI-only `infra/projectdir/watch` so `internal/app` stays decoupled from `watch` and TUI packages) and `ClientOpener` / `OperatorClient` / `Subscription` with untagged DTOs (`Batch`, `Session`, `WorkflowRun`, `WorkflowError`, `HistoryEvent`, `RejectionError`), mapping snapshots to `controller/watch/viewdata`.
- **`internal/infra/operatorclient`**: implements `usecase/watch.OperatorClient` and `Subscription` over `infra/loopbackhttp` (`ResponseHeaderTimeout: 5s`, `IdleConnTimeout: 5s`) and `api/operator`, mapping `api/operator` types to `usecase/watch` DTOs and formatting `*url.Error` diagnostics internally.
- **`internal/config/watch`**: owns `ThemePreferences` and `LoadThemePreference` using `internal/config/env` and `internal/config/fields`.

#### 3.6 Daemon Inbound Controllers (`internal/controller/http` & `internal/controller/mcp`)
- **`internal/infra/mcpwire`** is consumed by `controller/mcp`, `controller/bridge`, `infra/mcpbridge`, and `internal/app/service.go` as the single source for bridge headers/path and `ProtocolAdvice` (zero `infra/*` imports in `controller/http`).
- **`internal/usecase/orchestrator`** owns `Initialize` / `InitializeForStartup` composition via a consumer-owned `Catalog` interface with its own `ToolAccess` and `Subagent` contract types (`WorkflowCatalog`, `DiscoveryToolAccess`, `DiscoverSubagents`), returning expanded `Initialization` (`{Token, Subagents, Workflows}`) to `controller/mcp`.
- **`internal/domain/workflow.Run`** owns `ActiveStageProjection(full bool) StageProjection` (including `FinalActive`) and `FinalStageGuidance`, removing duplicated stage-gating and guidance strings from `controller/http/hooks.go` and `controller/mcp/workflow_result.go`.

#### 3.7 Relocate `internal/driver/` -> `internal/infra/driver/`
- All 33 packages under `internal/driver/` are relocated to `internal/infra/driver/` with zero behavior changes, updating `//go:generate` mockgen directives (`acp/interfaces.go`, `tmux/interfaces.go`), regenerated mocks, `internal/app`, and `tests/`.

## Performance and Resource Considerations
This refactoring has no material impact on runtime latency, throughput, memory usage, or storage. Loopback HTTP timeouts (`ResponseHeaderTimeout: 0` for `mcpbridge`, `5s` for `operatorclient`), `flock` locking, and streaming behavior remain unchanged.

## Rollout and Data Migration
No data migration, schema change, or backward-compatibility shim is required. All CLI flags, exit codes, fail-open hook replies, on-disk JSON/TOML/Markdown/lock schemas, and HTTP/SSE/MCP protocols remain unchanged.

## Security Considerations
No change to trust boundaries or authentication. `internal/infra/loopbackhttp` centralizes loopback-only (`127.0.0.1`/`localhost`/`[::1]`) URL validation, proxy bypass, and redirect rejection across `hookclient`, `mcpbridge`, and `operatorclient`.

## Overengineering and Overspecification Considerations
- Introducing `controller/watch/viewdata` as a leaf untagged package avoids duplicating view-model structs between `usecase/watch` and `controller/watch/render` while keeping `internal/domain/` free of TUI types.
- Moving `internal/driver/` under `internal/infra/driver/` aligns the directory tree with Clean Architecture without altering internal driver subpackage boundaries.
- Internal implementation details (helper names, internal test organization) remain local to each package.

## Open Questions
No open questions.

## References
- [problem.md](problem.md) - Problem statement for `RM06`.
- [plan.md](plan.md) - Executed vertical-slice transition plan.
- [docs/arch.md](../../../arch.md) - Updated system architecture overview.
