# Architecture: MCP Controller and Application Boundary Refactoring

## Architectural Goals and Constraints

- Remove business logic, authorization branching, catalog-generation snapshotting, and cross-usecase orchestration from `internal/controller/mcp`, keeping the controller focused on MCP Streamable HTTP transport, connection admission/drain, wire-format validation, and agent-facing presentation.
- Establish a single source of truth for business rules currently duplicated or split across layers:
  - the `init` capability requirement shared between MCP tool discovery and startup hooks;
  - layer-independent domain application errors for sessions and workflows;
  - MCP `init` catalog composition alongside all other MCP scenarios.
- Preserve external MCP wire contracts, HTTP admission behavior, tool/prompt schemas, error-hiding guarantees (`docs/mcp-contract.md`), disabled-catalog behavior for both `workflow_*` tools and `prompts/*`, catalog-generation reload consistency, progress notifications, and graceful shutdown/drain semantics.
- Strictly comply with `ifaceguard.cfg` (`ownership.enabled: true`, `requireassertions: true`, `requireassertionsstrict: true`, zero suppressions in production code), `.golangci.yml` (`exhaustruct_v5`, `gocyclo <= 15`, `gochecknoglobals`, etc.), and Clean Architecture dependency direction (zero import cycles, no serialization tags in `domain` or `usecase`).
- Keep changes proportional to a local developer tool: avoid artificial micro-packages and defer unrelated pre-existing cleanups.

## Key definitions and abbreviations

- **MCP controller (`internal/controller/mcp`)**: The transport and presentation adapter serving `/mcp` over Streamable HTTP via `modelcontextprotocol/go-sdk`.
- **MCP orchestrator use case (`internal/usecase/mcp`)**: The dedicated application-layer orchestrator coordinating all 16 MCP operations across lower-level domain use cases (`catalog`, `orchestrator`, `session`, `status`, `workflow`).
- **Consumer-owned contract**: Interfaces and command/result DTOs declared in the consuming package next to its interface, verified by compile-time assertions in the implementing package under `ifaceguard`.
- **Domain application error**: A layer-independent error type or sentinel in `internal/domain/<area>` expressing a business refusal or operation failure category without transport-specific wording or diagnostics formatting.
- **Catalog-generation consistency**: Evaluating workflow availability (`Enabled()`) and listing or activating workflows against one immutable `domain/config.WorkflowCatalog` snapshot within a single workflow tool request across concurrent configuration reloads.

## System Context

- **External consumers**: Local coding-agent host clients and delegated subagents connecting through `subfleet mcp` (stdio-to-Streamable-HTTP bridge) to `POST/GET/DELETE /mcp`.
- **Neighboring internal systems**:
  - `internal/controller/http` + `internal/usecase/hook`: Serves `/api/v1/hooks/{session-start,restore}` and shares the underlying `catalog`, `orchestrator`, `status`, and `workflow` use cases.
  - `internal/usecase/session`: Consumes `usecase/workflow` (`WorkflowSupport.Guidance`) for automatic workflow prompt injection into subagent turns.
  - `internal/app`: Composition root assembling concrete implementations across all layers.
- **Boundary invariant**: External contracts (`docs/mcp-contract.md`, HTTP admission headers, JSON-RPC `ProtocolAdvice` marker used by `controller/bridge`, MCP tool/prompt payloads, and Operator API behavior) remain unchanged. Internal interfaces between `controller/mcp`, `usecase/*`, and `domain/*` evolve together with their in-scope consumers.

## Solution Overview

### Core Idea

Introduce `internal/usecase/mcp` as the dedicated application-layer orchestrator for all MCP requests, mirroring the existing `internal/usecase/hook` orchestrator for `internal/controller/http` and the `controller/<x>` -> `usecase/<x>` pairing used by `bridge`, `watch`, and `setup`.

1. **Thin `internal/controller/mcp`**: Depends on a single consumer-owned `Usecase` interface (implemented by `internal/usecase/mcp.Service`). Retains HTTP admission, SDK server wiring, shutdown/drain, wire-schema parsing/validation, `tools/list` slice filtering, `prompts/list` cursor pagination, `prompts/get` preview formatting, `notifyWaitProgress`, and agent-facing error/result formatting (`presentation.go`, `workflow_error.go`, `workflow_result.go`). Removes all 5 lower-level usecase dependencies, `catalogKey{}` context smuggling, direct `config.WorkflowCatalog` calls, auth branching, `ReportIdentityFailure` wiring, and the duplicated `showInit` formula.
2. **Orchestrator `internal/usecase/mcp`**: Implements `controller/mcp.Usecase` and consumes narrow consumer-owned interfaces (`Catalog`, `Orchestrators`, `Sessions`, `Status`, `Workflows`) implemented by `usecase/{catalog,orchestrator,session,status,workflow}`. Owns all MCP cross-usecase sequencing: tool-discovery access resolution, `init` catalog composition, prompt preview resolution, delegated vs standalone workflow auth with identity-failure reporting, single-snapshot workflow catalog gating for the 6 `workflow_*` tools, and orchestrator verification before delegation/status operations.
3. **Narrowed `internal/usecase/orchestrator`**: Focuses strictly on caller identity verification and orchestrator token issuance. `Initialize(ctx, sessionID, cwd)` returns `(token string, actor session.Identity, err error)` (symmetric with `InitializeForStartup`), dropping `orchestrator.Catalog`, `catalog.DiscoveryToolAccess`, `catalog.DiscoverSubagents`, and the `usecase/catalog -> usecase/orchestrator` dependency edge.
4. **Single-source capability rule in `internal/usecase/catalog`**: `toolAccessFrom(cfg, actor)` computes `(subagents, workflows, initNeeded bool)` in one place (`initNeeded = subagents || (actor.SessionID.IsNone() && workflows)`), eliminating the duplicated `showInit`/`needInit` formula between `controller/mcp/prompts.go` and `usecase/hook/service.go`.
5. **Domain-owned application errors in `internal/domain/session` and `internal/domain/workflow`**: Move layer-independent `RejectionReason`/`RejectionError` from `controller/mcp` into `internal/domain/session` (next to `FailureError`), and move layer-independent `OperationError` and workflow refusal/operation sentinels (`ErrWorkflowsUnavailable`, `ErrWorkflowAccess`, `ErrWorkflowDirectory`, `ErrWorkflowRead`, `ErrWorkflowStart`, `ErrWorkflowSave`, `ErrRunUnavailable`, `ErrWorkflowForbidden`, `ErrRevisionChanged`, `ErrActiveRun`, `ErrSameWorkflow`) into `internal/domain/workflow` (next to `ErrBlankBasis`, `ErrUnavailableMove`, etc.). Keep all MCP-facing wording and JSON error payload formatting inside `internal/controller/mcp`.

### Primary Data Flow

1. Request arrives at `controller/mcp.Service.ServeHTTP`, passes bridge header/version admission and `admitTool` lifecycle tracking.
2. `controller/mcp` validates wire syntax and converts transport DTOs into consumer-owned command types on `controller/mcp.Usecase`, then makes a single call to `s.usecase.<Operation>(...)`.
3. `usecase/mcp.Service` orchestrates the scenario:
   - For the 6 `workflow_*` tools: snapshots `WorkflowCatalog` once, enforces `catalog.Enabled()`, authenticates the caller (reporting non-rejection identity failures to `Workflows.ReportIdentityFailure`), and invokes `catalog.List` or `Workflows.*`.
   - For `prompts/list` and `prompts/get`: authenticates via `workflowCaller` (reporting non-rejection identity failures) and queries `WorkflowCatalog` **without** gating on `!catalog.Enabled()`.
   - For `init`: calls `Orchestrators.Initialize`, then composes `ToolAccess`, `ListSubagents`, and `WorkflowCatalog.List` from one single-snapshot `InitCatalog` load in `usecase/mcp`.
   - For `tools/list`: calls `Orchestrators.IdentifyForDiscovery` and `Catalog.ToolAccess(actor)`.
   - For `subagent_*` tools: calls `Orchestrators.VerifyOrchestrator`, extracts `owner`, and delegates to `Catalog`, `Sessions`, or `Status`.
4. Lower-level use cases operate on `domain/*` models and return domain values or domain application errors (`session.RejectionError`, `session.FailureError`, `workflow.OperationError`, `workflow.Err*`).
5. `controller/mcp` formats the response DTO or translates domain/argument/SDK errors into sanitized MCP replies while preserving complete causes for operator logs.

### Failure Modes

- **Transport/admission failures**: Rejected in `controller/mcp` (HTTP 400/403/503 or JSON-RPC `ProtocolAdvice`) before invoking `usecase/mcp`.
- **Disabled workflow catalog (`workflow_*` tools only)**: `usecase/mcp` loads one `WorkflowCatalog` snapshot and returns plain `workflow.ErrWorkflowsUnavailable`; `controller/mcp` logs at `WARN` and maps `errors.Is(cause, workflow.ErrWorkflowsUnavailable)` to `"Workflows are unavailable."`.
- **Disabled workflow catalog (`prompts/list` and `prompts/get`)**: Not gated on `!catalog.Enabled()`. `ListWorkflowPreviews` returns an empty slice (`{"prompts": []}`); `GetWorkflowPreview` returns `mo.None[WorkflowPreview]()`, which `controller/mcp` maps to JSON-RPC `CodeInvalidParams` (`"Prompt unavailable..."`).
- **Delegation/identity rejections**: Returned as `session.RejectionError` (carrying `RejectionReason` + diagnostic/cause); `controller/mcp` maps the reason enum to agent-safe advice without exposing internal diagnostics.
- **Workflow identity infrastructure errors**: `usecase/mcp` forwards non-rejection identity errors to `Workflows.ReportIdentityFailure`, recording scoped operator diagnostics and returning `workflow.OperationError{Reason: workflow.ErrWorkflowAccess, Cause: err}`. For `prompts/*`, `controller/mcp` maps non-rejection errors to JSON-RPC `CodeInternalError` (`"Could not access workflow previews."`) without duplicate logging; for `tools/list`, `controller/mcp` logs `WARN` and returns JSON-RPC `CodeInternalError` (`"Could not list tools."`).
- **Workflow refusals and operational failures**: Returned as `workflow.OperationError` (with optional authorized current `workflow.Run`); `controller/mcp` skips duplicate `logToolFailure` (since `usecase/workflow` logs operational failures once) and formats the agent-safe refusal message with current stage/closed status when authorized.

## Components

- **`internal/domain/session`**:
  - Purpose: Pure session/delegation domain models and application errors (`Identity`, `Origin`, `Credentials`, `View`, `FailureError`, plus moved `RejectionReason` and `RejectionError`).
  - Dependencies: Standard library, `github.com/samber/mo`. Zero imports from `controller`, `usecase`, `repository`, or `infra`.
- **`internal/domain/workflow`**:
  - Purpose: Pure workflow domain models, invariants, and application errors (`Definition`, `Run`, `StageProjection`, `Event`, existing move/exit sentinels, plus moved `OperationError` and workflow refusal/operation sentinels including `ErrWorkflowsUnavailable`).
  - Dependencies: Standard library, `github.com/samber/mo`. Zero imports from `controller`, `usecase`, `repository`, or `infra`.
- **`internal/controller/mcp`**:
  - Purpose: Thin Streamable HTTP MCP transport, admission/drain lifecycle, wire-format validation, MCP protocol mechanics (`tools/list` filtering, `prompts/list` cursor pagination, `prompts/get` preview rendering, `subagent_wait` progress notifications), and agent-facing presentation/error translation (`presentation.go`, `workflow_error.go`, `workflow_result.go` including `FormatActivation`/`FormatFollowUp`).
  - Interfaces consumed: Single `Usecase` interface in `internal/controller/mcp/interfaces.go`.
  - Interfaces produced: `http.Handler` (mounted on `/mcp` by `internal/app`), plus concrete lifecycle methods (`BeginShutdown`, `CloseSessions`, `Drain`) and formatting callbacks (`FormatActivation`, `FormatFollowUp`) wired by `internal/app`.
  - Dependencies: `domain/{config,session,workflow}`, `infra/mcpwire`, `modelcontextprotocol/go-sdk`, `github.com/samber/mo`. Zero imports of `usecase/*`.
- **`internal/usecase/mcp`** *(new)*:
  - Purpose: Application-layer orchestrator for all 16 MCP operations (discovery/init/previews, delegation tools, workflow tools), enforcing caller auth selection, single-snapshot catalog consistency, and workflow identity-failure attribution.
  - Interfaces produced: Implements `internal/controller/mcp.Usecase`.
  - Interfaces consumed: `Catalog`, `Orchestrators`, `Sessions`, `Status`, `Workflows` (declared in `internal/usecase/mcp/interfaces.go`).
  - Dependencies: `internal/controller/mcp`, `internal/domain/{config,session,workflow}`, `github.com/samber/mo`. Zero imports of other `usecase/*`, `repository/*`, or `infra/*` packages.
- **`internal/usecase/catalog`**:
  - Purpose: Atomic owner of active `domain/config.Config` snapshot and single-source evaluator of `toolAccessFrom(cfg, actor)` returning `(subagents, workflows, initNeeded)`, exposing single-snapshot `StartupCatalog` (for hooks) and `InitCatalog` (for MCP `init`).
  - Interfaces produced: Implements `usecase/mcp.Catalog` (replacing `controller/mcp.CatalogUsecase`), `usecase/hook.Catalog`, `usecase/workflow.Catalog`, `usecase/session.CatalogPolicy`, `usecase/daemon.CatalogLifecycle`, `controller/http.CatalogUsecase`. Removes `usecase/orchestrator.Catalog` (`DiscoveryToolAccess`, `DiscoverSubagents`).
  - Dependencies: Drops both `internal/controller/mcp` and `internal/usecase/orchestrator`; imports `internal/usecase/mcp`.
- **`internal/usecase/orchestrator`**:
  - Purpose: Owns caller identification (`Identify`, `IdentifyForDiscovery`), orchestrator credential issuance (`Initialize`, `InitializeForStartup`), and credential verification (`VerifyOrchestrator`).
  - Interfaces produced: Implements `usecase/mcp.Orchestrators` (replacing `controller/mcp.OrchestratorUsecase`) and `usecase/hook.Orchestrators`.
  - Dependencies: Drops `internal/controller/mcp` and `orchestrator.Catalog`; imports `internal/usecase/mcp`, uses `domain/session.RejectionReason`.
- **`internal/usecase/session`**:
  - Purpose: Owns session execution, actor lifecycle, turn submission, and steering.
  - Interfaces produced: Implements `usecase/mcp.Sessions` (replacing `controller/mcp.SessionUsecase`) and existing non-MCP ports.
  - Dependencies: Drops `internal/controller/mcp`; imports `internal/usecase/mcp`, uses `domain/session.RejectionReason`.
- **`internal/usecase/status`**:
  - Purpose: Owns owner-scoped session status queries and long-poll wait observation.
  - Interfaces produced: Implements `usecase/mcp.Status` (replacing `controller/mcp.StatusUsecase`) and `usecase/hook.SessionStatus`.
  - Dependencies: Drops `internal/controller/mcp`; imports `internal/usecase/mcp`, uses `domain/session.RejectionReason`.
- **`internal/usecase/workflow`**:
  - Purpose: Owns workflow activation, replacement, lookup, transitions, exit, guidance formatting hook (`ActivationText`), and failure diagnostics.
  - Interfaces produced: Implements `usecase/mcp.Workflows` (replacing `controller/mcp.WorkflowUsecase`) and existing non-MCP ports (`hook.Workflows`, `session.WorkflowSupport`, `operator.WorkflowDiagnostics`).
  - Dependencies: Drops `internal/controller/mcp`; imports `internal/usecase/mcp`, uses `domain/workflow.OperationError` and `domain/workflow.Err*`.
- **`internal/usecase/hook`**:
  - Purpose: Orchestrates daemon-side HTTP hooks (`SessionStart`, `Restore`). Consumes `Init bool` from `hook.ToolAccess` instead of duplicating `needInit`.
- **`internal/app`**:
  - Purpose: Composition root constructing `orchestrator.New(repo, dirs, sessions, time.Now)` (without `catalog`), `usecase/mcp.New(catalogs, orchestrators, status, sessions, workflows)`, and `controller/mcp.New(mcpUsecase, version)`. Retains wiring of `controller/mcp.FormatActivation` / `FormatFollowUp` into `workflow.New`.

## Component diagram

```mermaid
flowchart TD
    Bridge["subfleet mcp (Bridge)"] -->|"Streamable HTTP /mcp (MCP Contract)"| CtrlMCP["controller/mcp"]
    HTTPClient["subfleet hook (CLI)"] -->|"HTTP /api/v1/hooks/*"| CtrlHTTP["controller/http"]

    CtrlMCP -->|"controller/mcp.Usecase"| UCMCP["usecase/mcp"]
    CtrlHTTP -->|"controller/http.HookUsecase"| UCHook["usecase/hook"]

    UCMCP -->|"usecase/mcp.Catalog"| UCCatalog["usecase/catalog"]
    UCMCP -->|"usecase/mcp.Orchestrators"| UCOrch["usecase/orchestrator"]
    UCMCP -->|"usecase/mcp.Sessions"| UCSess["usecase/session"]
    UCMCP -->|"usecase/mcp.Status"| UCStat["usecase/status"]
    UCMCP -->|"usecase/mcp.Workflows"| UCWf["usecase/workflow"]

    UCHook -->|"usecase/hook.Catalog"| UCCatalog
    UCHook -->|"usecase/hook.Orchestrators"| UCOrch
    UCHook -->|"usecase/hook.SessionStatus"| UCStat
    UCHook -->|"usecase/hook.Workflows"| UCWf

    UCOrch -->|"usecase/orchestrator.WriteFaultReader"| UCSess
    UCSess -->|"usecase/session.CatalogPolicy"| UCCatalog
    UCSess -->|"usecase/session.WorkflowSupport"| UCWf
    UCStat -->|"usecase/status.LiveObserver"| UCSess
    UCWf -->|"usecase/workflow.Catalog"| UCCatalog

    UCWf -.->|"ActivationText callback (wired by app)"| CtrlMCP

    CtrlMCP --> Dom["domain/{config,session,workflow}"]
    UCMCP --> Dom
    UCCatalog --> Dom
    UCOrch --> Dom
    UCSess --> Dom
    UCStat --> Dom
    UCWf --> Dom
```

*Note on Go import direction:* Under consumer-owned interfaces (`ifaceguard`), implementing packages import the package declaring the interface (`usecase/mcp` imports `controller/mcp`; `usecase/{catalog,orchestrator,session,status,workflow}` import `usecase/mcp`). Removing `orchestrator.Catalog` also removes the previous `usecase/catalog -> usecase/orchestrator` edge. All arrows form a strict DAG with zero import cycles. The dotted edge (`ActivationText`) is a function-value callback injected by `internal/app` without `usecase/workflow` importing `controller/mcp`.

## Overengineering and Overspecification Considerations

- **Why `internal/usecase/mcp` is necessary (not overengineering)**:
  - The existing leaf use cases have a dependency chain `usecase/workflow` -> `usecase/session` -> `usecase/orchestrator` (via `session.WorkflowSupport` and `orchestrator.WriteFaultReader`). Because `ifaceguard` requires compile-time assertions in implementing packages, neither `usecase/workflow` nor `usecase/session` can call `usecase/orchestrator` directly without creating a compile-time import cycle (`workflow -> session -> orchestrator -> workflow`).
  - Modeling cross-usecase orchestration in a dedicated orchestrator package above the 5 leaf use cases avoids import cycles, eliminates all pass-throughs (once `init` catalog composition moves out of `usecase/orchestrator`), and aligns with `usecase/hook` for `controller/http`.
- **What was deliberately NOT added or changed**:
  - **No split into 3 separate MCP orchestrator packages**: discovery, delegation, and workflow MCP scenarios share `Orchestrators`, `Catalog`, and `Workflows` dependencies and common auth helpers; splitting would triple consumer interfaces and duplicate methods on leaf use cases.
  - **No separate `WorkflowFormatter` adapter package**: `FormatActivation` / `FormatFollowUp` serialize the exact MCP `runOutput` JSON DTO. Keeping them in `controller/mcp` and wiring them via `workflow.ActivationText` in `internal/app` keeps JSON tags out of `usecase`/`domain` and keeps a single source of truth for `runOutput`.
  - **Pre-existing low-impact debt deferred**: `usecase/session.LaunchRejectionReason` remains untouched to avoid unnecessary churn in `usecase/session` and `usecase/catalog` tests.
- **Overspecification (left to implementation)**:
  - Exact internal helper decomposition inside `internal/usecase/mcp` (beyond grouping by scenario in small files < 500 LOC).
  - Exact test structure for `internal/usecase/mcp` (combination of `mockgen` unit tests and in-process integration tests).

## Folder structure

```txt
- internal/domain/session (existing) - Pure session/delegation domain models and errors
  - Add layer-independent RejectionReason and RejectionError (moved from controller/mcp/request_errors.go)
- internal/domain/workflow (existing) - Pure workflow domain models and errors
  - Add layer-independent OperationError (with neutral fallback Error() and multi-error Unwrap() []error) and workflow refusal/operation sentinels including ErrWorkflowsUnavailable (moved from controller/mcp/workflow_error.go)
- internal/usecase/mcp (new) - Dedicated MCP application-scenario orchestrator
  - Owns consumer interfaces (Catalog, Orchestrators, Sessions, Status, Workflows), service constructor, and discovery/delegation/workflow orchestration scenarios
- internal/controller/mcp (existing) - Thin Streamable HTTP MCP transport and presentation adapter
  - Narrow to single Usecase interface; remove cross-usecase orchestration, catalogKey{} snapshotting, direct WorkflowCatalog calls, showInit formula, and domain error declarations; retain transport admission, shutdown/drain, wire validation, cursor pagination, progress notifications, and agent-facing error/result formatting (including explicit ErrWorkflowsUnavailable translation)
- internal/usecase/catalog (existing) - Active config snapshot and capability policy owner
  - Compute Init capability in single toolAccessFrom() helper; add single-snapshot InitCatalog; implement usecase/mcp.Catalog instead of controller/mcp.CatalogUsecase; remove orchestrator.Catalog (DiscoveryToolAccess, DiscoverSubagents)
- internal/usecase/orchestrator (existing) - Caller identification and orchestrator token management
  - Narrow Initialize to return (token, actor, err) without catalog composition; drop orchestrator.Catalog; implement usecase/mcp.Orchestrators instead of controller/mcp.OrchestratorUsecase; use domain/session.RejectionReason
- internal/usecase/session (existing) - Session actor lifecycle and turn execution
  - Implement usecase/mcp.Sessions instead of controller/mcp.SessionUsecase; use domain/session.RejectionReason
- internal/usecase/status (existing) - Session status and wait observation
  - Implement usecase/mcp.Status instead of controller/mcp.StatusUsecase; use domain/session.RejectionReason
- internal/usecase/workflow (existing) - Workflow run lifecycle and failure diagnostics
  - Implement usecase/mcp.Workflows instead of controller/mcp.WorkflowUsecase; use domain/workflow.OperationError and sentinels
- internal/usecase/hook (existing) - Daemon-side HTTP hook orchestrator
  - Consume Init flag from hook.ToolAccess instead of duplicating needInit formula
- internal/app (existing) - Application composition root
  - Update orchestrator.New call (drop catalog arg), construct usecase/mcp.Service, and inject it into controller/mcp.New
```

## Data Models

- **`domain/session.RejectionReason` & `domain/session.RejectionError`**:
  - Fields: `RejectionReason` (`uint8` enum of 16 business rejection/uncertainty reasons: `InvalidOrchestratorToken`, `InvalidSession`, `PendingSession`, `UnknownSession`, `UnavailableRole`, `DelegationDepthExceeded`, `InvalidWorkingDirectory`, `BlankDescription`, `BlankPrompt`, `BlankSessionID`, `BlankMessage`, `SessionNotResumable`, `PreviousMessagePending`, `SendDeliveryUnknown`, `StartOutcomeUnknown`, `StopOutcomeUnknown`); `RejectionError` holds `reason RejectionReason`, `diagnostic string`, `cause error`, exposing `Reason() RejectionReason`, `Error() string`, `Unwrap() error`.
  - Ownership: `internal/domain/session` (no serialization tags, no MCP wording).
- **`domain/workflow.OperationError` & sentinels**:
  - Fields: `Reason error`, `Cause error`, `Current mo.Option[Run]`.
  - Methods:
    - `Error() string`: returns `e.Cause.Error()` when `e.Cause != nil`, else `e.Reason.Error()` when `e.Reason != nil`, else neutral `"workflow operation failed"` (never MCP's `callFailed`).
    - `Unwrap() []error`: returns the non-nil subset of `[e.Cause, e.Reason]` so `errors.Is` matches both sentinel `Reason` and underlying `Cause`.
  - Sentinels: `ErrWorkflowsUnavailable`, `ErrWorkflowAccess`, `ErrWorkflowDirectory`, `ErrWorkflowRead`, `ErrWorkflowStart`, `ErrWorkflowSave`, `ErrRunUnavailable`, `ErrWorkflowForbidden`, `ErrRevisionChanged`, `ErrActiveRun`, `ErrSameWorkflow` (complementing existing `ErrBlankBasis`, `ErrUnavailableMove`, `ErrMissingGround`, `ErrUnexpectedGround`, `ErrUnknownGround`, `ErrBlankReason`).
  - Ownership: `internal/domain/workflow` (no serialization tags, no MCP wording).
- **Consumer contract DTOs in `internal/controller/mcp/interfaces.go`** (untagged, consumed by `controller/mcp`, produced by `usecase/mcp`):
  - `ToolAccess{Subagents, Workflows, Init bool}`
  - `Initialization{Token string, Subagents []Subagent, Workflows []workflow.Definition}`
  - `Subagent{Name, Description string}`
  - `WorkflowPreview{Definition workflow.Definition, Delegated bool}`
  - `StartRequest{Agent, CWD, Description, Prompt string}`
  - `WaitRequest{LocalIDs []string, Any bool, Timeout time.Duration}`
  - `WaitProgress{Settled, Total int}`
  - `WaitResult{TimedOut bool, Results []session.View}`
  - `Activation{WorkflowID string, CWD, Description mo.Option[string], Replace mo.Option[Selection]}` *(no `Catalog` field)*
  - `Selection{ID string, Revision int64}`
  - `Move{Run Selection, To, Basis string, Ground mo.Option[string]}`
  - `Candidate{ID, WorkflowID, StageID, CWD, Description string, UpdatedAt time.Time}`
- **Consumer contract DTOs in `internal/usecase/mcp/interfaces.go`** (untagged, consumed by `usecase/mcp`, produced by leaf use cases):
  - `ToolAccess{Subagents, Workflows, Init bool}`, `Subagent`, `CatalogSnapshot{Access ToolAccess, Workflows config.WorkflowCatalog, Subagents []Subagent}`, `StartRequest`, `WaitRequest`, `WaitProgress`, `WaitResult`, `Activation` *(retains `Catalog config.WorkflowCatalog`)*, `Selection`, `Move`, `Candidate`. *(No `Initialization` DTO needed: `Orchestrators.Initialize` returns `(string, session.Identity, error)` directly.)*
- **Updated `internal/usecase/hook/interfaces.go`**:
  - `ToolAccess{Subagents, Workflows, Init bool}`.

## Programming Interfaces

- **`controller/mcp.Usecase`**:
  - Location: `internal/controller/mcp/interfaces.go`
  - Consumer: `internal/controller/mcp`
  - Provider: `internal/usecase/mcp.Service`
  - Methods:
    - Discovery & previews:
      - `ToolAccess(ctx context.Context, sessionID mo.Option[string]) (ToolAccess, error)`
      - `Initialize(ctx context.Context, sessionID, cwd mo.Option[string]) (Initialization, error)`
      - `ListWorkflowPreviews(ctx context.Context, sessionID mo.Option[string]) ([]workflow.Definition, error)`
      - `GetWorkflowPreview(ctx context.Context, sessionID mo.Option[string], workflowID string) (mo.Option[WorkflowPreview], error)`
    - Delegation:
      - `ListSubagents(ctx context.Context, creds session.Credentials) ([]Subagent, error)`
      - `StartSubagent(ctx context.Context, creds session.Credentials, req StartRequest) (string, error)`
      - `SendSubagent(ctx context.Context, creds session.Credentials, localID, message string) error`
      - `StopSubagent(ctx context.Context, creds session.Credentials, localID string) (session.Outcome, error)`
      - `SubagentStatus(ctx context.Context, creds session.Credentials, localID string) ([]session.View, error)`
      - `WaitSubagents(ctx context.Context, creds session.Credentials, req WaitRequest, onProgress func(context.Context, WaitProgress)) (WaitResult, error)`
    - Workflows:
      - `ListWorkflows(ctx context.Context, sessionID mo.Option[string]) ([]workflow.Definition, error)`
      - `ActivateWorkflow(ctx context.Context, creds session.Credentials, req Activation) (workflow.Run, error)`
      - `FindWorkflows(ctx context.Context, creds session.Credentials, cwd string) ([]Candidate, error)`
      - `InspectWorkflow(ctx context.Context, creds session.Credentials, runID string) (workflow.Run, error)`
      - `TransitionWorkflow(ctx context.Context, creds session.Credentials, req Move) (workflow.Run, bool, error)`
      - `ExitWorkflow(ctx context.Context, creds session.Credentials, run Selection, reason string) (workflow.Run, error)`
- **`usecase/mcp.Catalog`**:
  - Location: `internal/usecase/mcp/interfaces.go`
  - Consumer: `internal/usecase/mcp`
  - Provider: `internal/usecase/catalog.Service`
  - Methods: `WorkflowCatalog() config.WorkflowCatalog`, `ToolAccess(actor session.Identity) ToolAccess`, `InitCatalog(ctx, actor) (CatalogSnapshot, error)`, `ListSubagents(ctx, actor) ([]Subagent, error)`
- **`usecase/mcp.Orchestrators`**:
  - Location: `internal/usecase/mcp/interfaces.go`
  - Consumer: `internal/usecase/mcp`
  - Provider: `internal/usecase/orchestrator.Service`
  - Methods: `Identify(ctx, sessionID) (session.Identity, error)`, `IdentifyForDiscovery(ctx, sessionID) (session.Identity, error)`, `Initialize(ctx, sessionID, cwd) (string, session.Identity, error)`, `VerifyOrchestrator(ctx, creds) (session.Identity, error)`
- **`usecase/mcp.Sessions`**:
  - Location: `internal/usecase/mcp/interfaces.go`
  - Consumer: `internal/usecase/mcp`
  - Provider: `internal/usecase/session.Service`
  - Methods: `Start(ctx, owner, actor, req) (string, error)`, `Send(ctx, owner, localID, message) error`, `Stop(ctx, owner, localID) (session.Outcome, error)`
- **`usecase/mcp.Status`**:
  - Location: `internal/usecase/mcp/interfaces.go`
  - Consumer: `internal/usecase/mcp`
  - Provider: `internal/usecase/status.Service`
  - Methods: `Status(ctx, owner, localID) ([]session.View, error)`, `Wait(ctx, owner, req, onProgress) (WaitResult, error)`
- **`usecase/mcp.Workflows`**:
  - Location: `internal/usecase/mcp/interfaces.go`
  - Consumer: `internal/usecase/mcp`
  - Provider: `internal/usecase/workflow.Service`
  - Methods: `Activate(ctx, actor, req) (workflow.Run, error)`, `Find(ctx, actor, cwd) ([]Candidate, error)`, `Inspect(ctx, actor, runID) (workflow.Run, error)`, `Transition(ctx, actor, req) (workflow.Run, bool, error)`, `Exit(ctx, actor, run, reason) (workflow.Run, error)`, `ReportIdentityFailure(ctx, cause) error`

## Contracts

- **MCP Streamable HTTP contract (`docs/mcp-contract.md`)**: Unchanged. Same endpoint (`/mcp`), bridge headers (`Authorization`, `X-Subfleet-Session-Id`, `X-Subfleet-Managed-By-Hooks`, `Mcp-Protocol-Version`), 13 tools, schemas, `tools/list` filtering, `prompts/list` cursor pagination (including `{"prompts": []}` when workflows are disabled), `prompts/get` preview messages, `subagent_wait` progress notifications, and agent-safe error payloads.
- **Bridge protocol advice marker (`internal/infra/mcpwire.ProtocolAdvice`)**: Unchanged. JSON-RPC errors emitted by `controller/mcp` carry the exact same `Data` marker so `controller/bridge` preserves curated advice.
- **Operator REST API (`api/operator/main.tsp`)**: Unchanged. Hook endpoints (`/api/v1/hooks/{session-start,restore}`) and workflow error diagnostics (`/api/v1/workflow-errors`) keep identical behavior.

## Key Behavior

- **Admission before usecase execution**: All 13 MCP tools and all prompt/tool-list requests execute `admitTool` in `controller/mcp` before calling `usecase/mcp`, uniformly tracking every in-flight usecase call in `Drain()` and `BeginShutdown()`.
- **Single-snapshot catalog consistency**:
  - Each of the 6 `workflow_*` tool handlers in `usecase/mcp` loads `catalog := s.catalog.WorkflowCatalog()` once in a local variable, checks `catalog.Enabled()` (returning `workflow.ErrWorkflowsUnavailable` when disabled), and uses that exact snapshot for `catalog.List(actor.Agent)` (`ListWorkflows`) or `workflows.Activate(..., catalog)` (`ActivateWorkflow`). `catalogKey{}` context smuggling is removed completely.
  - `usecase/mcp.Initialize` loads `InitCatalog(ctx, actor)` once against a single atomic `config.Config` snapshot in `usecase/catalog`.
- **Preview operations (`prompts/list` and `prompts/get`)**:
  - Do **not** check `!catalog.Enabled()`.
  - `ListWorkflowPreviews` authenticates via `workflowCaller`, loads `WorkflowCatalog()`, and returns `catalog.List(actor.Agent)` (empty slice when disabled).
  - `GetWorkflowPreview` authenticates via `workflowCaller`, loads `WorkflowCatalog()`, and returns `mo.Some(WorkflowPreview{Definition, Delegated})` on hit or `mo.None[WorkflowPreview]()` when disabled/ungranted/absent. In `controller/mcp`, `session.RejectionError` maps to `CodeInvalidParams` (`agentAdvice`), any other error maps to `CodeInternalError` (`"Could not access workflow previews."`) without duplicate logging, and `!preview.IsSome() || len(params.Arguments) != 0` maps to `CodeInvalidParams` (`"Prompt unavailable..."`).
- **Validation boundary rule**:
  - Wire-shape decoding and pre-auth format checks (`statusInput` blank `session_id`, `waitInput.validate()`, `activateInput` blank `workflow_id` and `run_id`/`revision` union-mode pairing) run pre-auth in `controller/mcp`.
  - Domain/entity invariants requiring loaded state or authorization (`subagent_start`/`send`/`stop` checks in `usecase/session`, `workflow_transition` blank `basis` and `workflow_exit` blank `reason` in `domain/workflow.Run` so authorized refusals include current stage/revision per `docs/mcp-contract.md`) run post-auth in `usecase`/`domain`.
- **Error separation & logging**:
  - `controller/mcp.toolErrorMessage` explicitly maps `errors.Is(cause, workflow.ErrWorkflowsUnavailable)` to `"Workflows are unavailable."` while `reportToolFailure` logs it at `WARN` (preserving existing behavior).
  - `workflow.OperationError` continues bypassing `logToolFailure` in `controller/mcp` because `usecase/workflow` logs operational failures once via `ReportWorkflowFailure`.
  - `controller/mcp.listTools` continues logging `WARN` on non-rejection `ToolAccess` errors.
  - `session.RejectionError` maps via `RejectionReason` to curated agent advice in `controller/mcp/presentation.go` while retaining complete causes on `CallToolResult.GetError()` and structured operator logs.
- **Non-MCP callers remain decoupled from `controller/mcp`**: `usecase/hook` and `usecase/session` receive domain errors (`domain/session.RejectionError`, `domain/workflow.ErrRunUnavailable`) rather than errors defined in `internal/controller/mcp`.

## Configuration

No configuration schema changes. Existing YAML settings (`workflows_dir`, `max_depth`, agent/workflow permissions, hot reload via `/api/v1/reload`) continue to drive `usecase/catalog` identically.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

No material performance change. Adding `usecase/mcp` introduces one in-process Go method call and small flat struct conversion per MCP request (nanoseconds against SQLite and backend I/O). Removing `context.WithValue(catalogKey{})` eliminates per-request context allocations on `workflow_*` calls.

### Security

Trust boundaries remain unchanged:
- Bridge marker and optional `X-Subfleet-Session-Id` pinning stay at the HTTP admission boundary (`controller/mcp.ServeHTTP` + `auth.RequireBearerToken`).
- Orchestrator token verification and delegated vs standalone authorization rules live centrally in `internal/usecase/mcp`.
- Agent-facing error sanitization stays in `internal/controller/mcp/presentation.go`, preventing internal causes, tokens, session IDs, or quoted arguments from leaking to agents.

### Reliability and Observability

- Shutdown/drain coverage becomes strictly more uniform because `admitTool` runs before `!catalog.Enabled()` on all workflow tools.
- Operator logs (`MCP tool call`, `MCP tool call failed`, `ReportWorkflowFailure` / `RecentFailures`) retain identical attribution, sanitized fields, and severity levels.

## Evolution, Compatibility, and Transition

- No backwards compatibility constraints for internal Go packages (`AGENTS.md`).
- Transition executes in verifiable atomic increments: (1) domain error types in `domain/{session,workflow}` + single-source `Init` in `usecase/catalog` & `usecase/hook`, (2) narrowed `usecase/orchestrator` + new `usecase/mcp` orchestrator + leaf usecase interface bindings + slimmed `controller/mcp` + `internal/app` wiring + mock/test migration + `docs/arch.md` update.
- External MCP and Operator HTTP contracts remain unchanged throughout, verified by unit tests, integration tests, E2E `itestkit` suites, `task lint` (`ifaceguard` + `golangci-lint`), and `task check`.

## Architectural Decisions

- `DEC.01`: **Introduce `internal/usecase/mcp` as a dedicated MCP orchestrator use case**
  - What: Create `internal/usecase/mcp` implementing `controller/mcp.Usecase` and consuming narrow interfaces over `catalog`, `orchestrator`, `session`, `status`, and `workflow`.
  - Why: Removes cross-usecase orchestration, auth branching, and catalog snapshotting from `controller/mcp` while respecting the existing `workflow -> session -> orchestrator` dependency DAG without import cycles. Aligns `controller/mcp` with `controller/http` (`usecase/hook`) and `controller/{bridge,watch,setup}`.
  - Alternatives: (a) Push `VerifyOrchestrator`/`Identify` into `usecase/workflow` and `usecase/session`: impossible because `workflow -> session -> orchestrator` creates compile-time import cycles under `ifaceguard`. (b) Extract only workflow orchestration while leaving delegation auth in `controller/mcp`: leaves 4 leaf use cases importing `controller/mcp` and keeps cross-usecase orchestration in the controller.
- `DEC.02`: **Move `init` catalog composition from `usecase/orchestrator` into `usecase/mcp`**
  - What: Narrow `usecase/orchestrator.Initialize` to return `(token string, actor session.Identity, err error)` and compose `ToolAccess`, `ListSubagents`, and `WorkflowCatalog.List` via single-snapshot `InitCatalog` in `usecase/mcp.Initialize`; delete `orchestrator.Catalog`, `catalog.DiscoveryToolAccess`, `catalog.DiscoverSubagents`, and the `usecase/catalog -> usecase/orchestrator` import edge.
  - Why: Unifies all 16 MCP operations in `usecase/mcp` with zero pass-through wrappers, eliminates a mirrored `Initialization` DTO and a third duplicated catalog method pair, and makes `usecase/orchestrator` cohesive around identity and token lifecycle (matching `InitializeForStartup`).
  - Alternatives: Leave `init` composition inside `usecase/orchestrator`: keeps a redundant `usecase/catalog -> usecase/orchestrator` edge, two duplicate catalog methods, and a pass-through `usecase/mcp.Initialize`.
- `DEC.03`: **Single `Usecase` interface in `controller/mcp/interfaces.go`**
  - What: Expose one `Usecase` interface (16 methods grouped into discovery/previews, delegation, and workflows) rather than 3 separate interfaces implemented by the same `usecase/mcp.Service`.
  - Why: `controller/mcp.Service` always registers all MCP capabilities together; splitting into 3 interfaces implemented by one struct would pass the same service 3 times in `internal/app` with zero real decoupling. Matches `controller/{bridge,watch,setup}`.
  - Alternatives: 3 separate interfaces (`DiscoveryUsecase`, `DelegationUsecase`, `WorkflowUsecase`): rejected due to redundant constructor wiring in `internal/app` without decoupling.
- `DEC.04`: **Move `RejectionReason`/`RejectionError` to `domain/session` and `OperationError`/`ErrWorkflow*` to `domain/workflow`**
  - What: Move layer-independent application error types/sentinels out of `controller/mcp` into their owning domain packages (with neutral `OperationError.Error()` fallback and multi-error `Unwrap() []error`), leaving all MCP wording/advice maps inside `controller/mcp`.
  - Why: Eliminates layer inversion where 5 leaf use cases (and non-MCP paths like `usecase/hook` and `usecase/session` -> `workflow.Guidance`) imported or returned error types owned by `controller/mcp`, and fixes `errors.Is(err, workflow.ErrWorkflow*)` when `Cause != nil`.
  - Alternatives: Keeping errors in `controller/mcp` or moving them to `usecase/mcp`: rejected because non-MCP callers traverse `usecase/orchestrator` and `usecase/workflow`, and keeping them in `controller/mcp` forces all 5 leaf use cases to import `controller/mcp`.
- `DEC.05`: **Compute `Init` capability once in `usecase/catalog.toolAccessFrom`**
  - What: Extend `toolAccessFrom(cfg, actor)` to return `(subagents, workflows, initNeeded bool)` and expose `Init bool` on `usecase/mcp.ToolAccess`, `controller/mcp.ToolAccess`, and `usecase/hook.ToolAccess`.
  - Why: Single source of truth for `subagents || (topLevel && workflows)`, removing duplication between `controller/mcp/prompts.go` and `usecase/hook/service.go` without pushing an MCP/hook-oriented flag into `domain/config`.
  - Alternatives: Adding a capability struct to `domain/config`: unnecessary domain expansion when `usecase/catalog` already owns capability evaluation.
- `DEC.06`: **Keep `FormatActivation` and `FormatFollowUp` in `controller/mcp` (wired via `workflow.ActivationText` in `internal/app`)**
  - What: Retain `describeRun`, JSON-tagged `runOutput` DTOs, `FormatActivation`, and `FormatFollowUp` in `internal/controller/mcp/workflow_result.go`.
  - Why: `FormatActivation` marshals the exact MCP `runOutput` JSON schema required for subagent auto-activation; serialization tags are forbidden in `usecase` and `domain`, and `usecase/workflow` is already decoupled via the `ActivationText` callback wired by `internal/app`.
  - Alternatives: Moving JSON formatting to `usecase/workflow` (violates no-serialization-tags-in-usecase rule) or creating `internal/infra/workflowformat` (splits `runOutput` away from `controller/mcp` for no reuse gain).

## Architecture Risks

- **Struct conversion glue between `controller/mcp` and `usecase/mcp` contracts** (impact: LOW): Both `controller/mcp` and `usecase/mcp` own small untagged consumer DTOs (`ToolAccess`, `Subagent`, `StartRequest`, `WaitRequest`, `WaitProgress`, `WaitResult`, `Activation`, `Selection`, `Move`, `Candidate`) under `ifaceguard.cfg`. Mitigation: types are tiny 2-5 field structs and domain entities (`session.Credentials`, `session.View`, `session.Outcome`, `workflow.Run`, `workflow.Definition`) pass directly without conversion; removing `usecase/mcp.Initialization` per `DEC.02` removes one pair completely.
- **Pre-auth validation precedence on `workflow_activate` when workflows are disabled** (impact: LOW): Checking blank `workflow_id` and `run_id`/`revision` pairing in `controller/mcp` before `usecase/mcp` changes the error message only when a caller sends a malformed `workflow_activate` request while workflows are disabled (`RARE`). Mitigation: consistent with JSON schema validation, `subagent_status`, and `subagent_wait`; verified against existing E2E suites.
- **Test and mock migration scope across `controller/mcp` and 5 leaf use cases** (impact: MEDIUM): Existing tests in `controller/mcp` mock 5 interfaces, and tests in `usecase/{orchestrator,session,status,workflow}` and `tests/session_diagnostics_test.go` reference `mcp.*` errors/types or `orchestrator.New` / `orchestrator.Initialize`. Mitigation: mechanical compiler-guided updates plus dedicated `usecase/mcp` tests covering catalog-generation reload consistency, disabled-catalog `prompts/*` vs `workflow_*`, auth branching, and identity-failure attribution.

## Trade-off/technical debt

- **Pros**: Single-responsibility `controller/mcp`; zero leaf use cases importing `controller/mcp`; removal of `usecase/catalog -> usecase/orchestrator` edge and 2 redundant catalog methods; zero pass-through methods in `usecase/mcp`; zero duplicated `needInit`/`showInit` policy; elimination of `catalogKey{}` context smuggling; uniform admission/drain across all 13 tools; unified domain errors with `errors.Is`-compatible `OperationError.Unwrap()`.
- **Cons**: One additional orchestrator package (`internal/usecase/mcp`) with small flat DTO conversions; `usecase/workflow.Activate` continues to accept an explicit `WorkflowCatalog` snapshot from `usecase/mcp` to preserve reload consistency with `Enabled()`.
- **Deferred pre-existing debt (out of scope)**: `usecase/session.LaunchRejectionReason` indirection.

## Assumptions

- Rejecting blank `workflow_id` or partial `run_id`/`revision` before disabled-catalog/auth checks on `workflow_activate` does not break any test or expected workflow behavior (verified in implementation via `task check`).
- Executing `admitTool` before `!catalog.Enabled()` on workflow tools does not violate any shutdown or reload test (verified in implementation via `task check`).

## Open Questions

No open questions.

## Standards Deviations

No standards deviations. All changes conform strictly to `AGENTS.md`, `ifaceguard.cfg`, `.golangci.yml`, and Clean Architecture layer boundaries with zero linter suppressions.

## References

- `internal/controller/mcp/` (`service.go`, `interfaces.go`, `prompts.go`, `workflows.go`, `workflow_error.go`, `workflow_result.go`, `turns.go`, `controls.go`, `discovery.go`, `presentation.go`, `request_errors.go`)
- `internal/usecase/{catalog,orchestrator,session,status,workflow,hook}/`
- `internal/domain/{config,session,workflow}/`
- `internal/app/service.go`
- `docs/arch.md`
- `docs/mcp-contract.md`
- `ifaceguard.cfg`, `.golangci.yml`, `AGENTS.md`
