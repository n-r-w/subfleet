# Delivery Plan: MCP Controller and Application Boundary Refactoring

Refactor `internal/controller/mcp` and neighboring daemon use cases to the approved target architecture ([architecture.md](architecture.md)) against repository `HEAD` (`0a702250`), preserving all external MCP and Operator HTTP contracts while eliminating cross-usecase orchestration, duplicated capability rules, and layer-inverted error types from `internal/controller/mcp`.

## Key definitions and abbreviations

See [architecture.md](architecture.md#key-definitions-and-abbreviations).

- **Baseline check**: Full `task check` (unit + integration + E2E with race detector and coverage) and `task lint` run before edits to establish pass status and reference wall time.
- **Single-snapshot catalog load**: Evaluating `ToolAccess`, `WorkflowCatalog`, and available subagents against one atomic `s.active.Load()` in `internal/usecase/catalog` (matching `StartupCatalog` introduced in `0a702250`).

## Delivery Strategy

See [architecture.md](architecture.md#evolution-compatibility-and-transition). All units ship together as one delivery with zero external API, configuration, or database schema changes.

## Main Changes

1. Move layer-independent session rejection errors (`RejectionReason`, `RejectionError`) into `internal/domain/session` and workflow operation/refusal errors (`OperationError`, `ErrWorkflowsUnavailable`, `ErrWorkflow*`) into `internal/domain/workflow` (with neutral `Error()` fallback and multi-error `Unwrap() []error`).
2. Single-source the `Init` capability rule (`subagents || (actor.SessionID.IsNone() && workflows)`) in `internal/usecase/catalog` (`toolAccessFrom`), consuming it in both `internal/usecase/hook` and `internal/controller/mcp` / `internal/usecase/mcp`.
3. Introduce `internal/usecase/mcp` implementing `internal/controller/mcp.Usecase` across all 16 MCP operations, consuming narrow consumer-owned interfaces over `catalog`, `orchestrator`, `session`, `status`, and `workflow`.
4. Narrow `internal/usecase/orchestrator` to identity and token issuance (`Initialize` returning `(string, session.Identity, error)`), removing `orchestrator.Catalog`, `catalog.{DiscoveryToolAccess,DiscoverSubagents}`, and the `usecase/catalog -> usecase/orchestrator` dependency edge; add single-snapshot `InitCatalog` in `internal/usecase/catalog` for `usecase/mcp.Initialize`.
5. Slim `internal/controller/mcp` to transport admission, drain/shutdown, wire-format validation, MCP protocol mechanics (`tools/list`, `prompts/*`, `notifyWaitProgress`), and agent-facing presentation/error translation (`presentation.go`, `workflow_error.go`, `workflow_result.go`), eliminating all 5 leaf usecase dependencies, `catalogKey{}` context smuggling, and direct `WorkflowCatalog` calls.
6. Update `internal/app/service.go`, regenerated mocks, unit/integration tests, and `docs/arch.md`.

## Entities and Invariants

See [architecture.md](architecture.md#data-models) and [Key Behavior](architecture.md#key-behavior).

Note on baseline `HEAD` (`0a702250`): the previously noted out-of-scope items (`docs/mcp-contract.md` `init` `cwd`, `domain/workflow.FinalStageGuidance` moved to controllers, `usecase/hook` single-snapshot `StartupCatalog`, and `LaunchRejectionReason` nil-cause safety) are already resolved on `master` and must be preserved.

## New Folders and Components

See [architecture.md](architecture.md#folder-structure). Only one new package is created: `internal/usecase/mcp`.

## Backward Compatibility

No backward compatibility for internal Go packages (`AGENTS.md`). External MCP Streamable HTTP wire contracts (`docs/mcp-contract.md`), bridge `ProtocolAdvice` markers, and Operator HTTP/hook contracts remain 100% compatible.

## Order of Work

Work proceeds in two strictly sequential, independently compiling and green units (no parallel file-editing branches because Unit 2 builds directly on the domain error types and `Init` capability established in Unit 1):

1. **Baseline verification (pre-edit)**: Run `task lint` and `task check` on `HEAD` (`0a702250`) and record baseline wall time.
2. **Step 1 (`UNT.01` — Domain Error Ownership & Single-Source `Init` Capability)**: Move session/workflow application errors to `internal/domain/{session,workflow}`, add `Init` to `catalog.toolAccessFrom`, switch `usecase/hook` and `controller/mcp` to consume `Access.Init`, update all producers/consumers and tests, and verify green build, `task lint`, and unit/integration tests for affected packages.
3. **Step 2 (`UNT.02` — `internal/usecase/mcp` Orchestrator, Narrowed `usecase/orchestrator`, Slimmed `internal/controller/mcp`, Wiring & Docs)**: Create `internal/usecase/mcp`, add single-snapshot `InitCatalog` in `usecase/catalog`, narrow `usecase/orchestrator`, switch all 5 leaf use cases to `usecase/mcp` consumer interfaces (removing every `internal/controller/mcp` import from leaf use cases), slim `internal/controller/mcp` to its single `Usecase` interface, wire in `internal/app/service.go`, add `usecase/mcp` tests, migrate all affected test call sites/mocks, and update `docs/arch.md`.
4. **Combined verification**: Run `task fmt`, `task fix_dry_run` (review before applying), `task lint` (`ifaceguard` + `golangci-lint`), full `task check` (comparing wall time against baseline), and independent behavioral and structural/quality reviews on the combined diff.

### Delivery Boundaries

Single delivery unit encompassing `UNT.01` and `UNT.02`. Splitting delivery is unnecessary because there are no staged deployment constraints; both units together deliver the complete target architecture while keeping each intermediate state compilable and testable.

## Overengineering and Overspecification Considerations

See [architecture.md](architecture.md#overengineering-and-overspecification-considerations).

- **Justified addition beyond initial draft**: Adding `InitCatalog(ctx, actor) (mcpuc.CatalogSnapshot, error)` in `internal/usecase/catalog/discovery.go` reuses the `toolAccessFrom` and `availableSubagentNamesFrom` helpers introduced in commit `0a702250`, giving `usecase/mcp.Initialize` atomic single-snapshot consistency at ~15 LOC with zero added complexity.
- **Left to the implementer**: Exact internal helper breakdown inside `internal/usecase/mcp/{service,discovery,delegation,workflows}.go`, exact test table organization in `internal/usecase/mcp/*_test.go`, and whether `domain/session.RejectionError` uses value or pointer receiver (provided `errors.AsType[session.RejectionError]` works consistently across all call sites).

## Deliveries

### Unit `UNT.01`: Domain Error Ownership & Single-Source `Init` Capability

#### Goal
Move layer-independent session and workflow application errors out of `internal/controller/mcp` into `internal/domain/{session,workflow}` and compute the `Init` capability rule once in `internal/usecase/catalog` (`DEC.04`, `DEC.05` in [architecture.md](architecture.md)).

#### Behavior
- **MCP `tools/list`**: Advertises `init` based on `access.Init` (computed by `usecase/catalog.toolAccessFrom`) and `!managedByHooks`; observable tool lists remain byte-for-byte identical across all roles, depths, and `X-Subfleet-Managed-By-Hooks` settings.
- **HTTP `/api/v1/hooks/session-start`**: Decides `needInit` from `snapshot.Access.Init` instead of recomputing `Subagents || (!delegated && Workflows)`; observable hook responses remain identical.
- **MCP tool & prompt errors**: Identical agent-facing messages, JSON `{error}` payloads, `ProtocolAdvice` markers, and structured operator logs; `domain/workflow.OperationError` now supports `errors.Is` against both `Cause` and `Reason` and uses a neutral domain fallback string when both are nil; `controller/mcp.toolErrorMessage` explicitly translates `workflow.ErrWorkflowsUnavailable` to `"Workflows are unavailable."`.
- **Non-MCP callers (`usecase/hook`, `usecase/session` -> `workflow.Guidance`)**: Receive `domain/session.RejectionError` and `domain/workflow.ErrRunUnavailable` instead of errors typed in `internal/controller/mcp`.

#### Work
1. **Domain session rejection errors (`internal/domain/session/rejection.go`)**:
   - Move `RejectionReason` (all 16 constants), `WithCause`, `WithDiagnostic`, and exported `RejectionError` (with `Reason() RejectionReason`, `Error() string`, `Unwrap() error`) from `internal/controller/mcp/request_errors.go` to `internal/domain/session/rejection.go`.
   - Keep `invalidToolArgumentError` inside `internal/controller/mcp/request_errors.go`.
   - Update producers (`internal/usecase/orchestrator/verification.go`, `internal/usecase/session/{start,control,runtime}.go`, `internal/usecase/status/read.go`) and consumers (`internal/controller/mcp/{presentation,prompts,workflows}.go`) to use `domain/session.RejectionReason` / `domain/session.RejectionError`.
   - Update unit/integration tests referencing `mcp.*` rejection constants (`internal/controller/mcp/presentation_test.go`, `internal/usecase/orchestrator/service_test.go`, `internal/usecase/session/{actor,control,start,steering}_test.go`, `internal/usecase/status/wait_test.go`).
2. **Domain workflow operation errors (`internal/domain/workflow/errors.go`)**:
   - Move the 10 workflow sentinels (`ErrWorkflowAccess`, `ErrWorkflowDirectory`, `ErrWorkflowRead`, `ErrWorkflowStart`, `ErrWorkflowSave`, `ErrRunUnavailable`, `ErrWorkflowForbidden`, `ErrRevisionChanged`, `ErrActiveRun`, `ErrSameWorkflow`), add `ErrWorkflowsUnavailable`, and move `OperationError{Reason, Cause, Current}` from `internal/controller/mcp/workflow_error.go` into `internal/domain/workflow/errors.go`.
   - Implement neutral fallback `"workflow operation failed"` in `OperationError.Error()` and multi-error `Unwrap() []error` returning the non-nil subset of `[e.Cause, e.Reason]`.
   - Add unit tests in `internal/domain/workflow/` verifying `OperationError.Error()` (cause, reason-only, nil fallback) and `errors.Is` matching both `Cause` and `Reason`.
   - Keep MCP translation functions (`workflowAgentAdvice`, `workflowErrorMessage`) in `internal/controller/mcp/workflow_error.go`; add explicit `errors.Is(cause, workflow.ErrWorkflowsUnavailable)` mapping to `"Workflows are unavailable."` in `internal/controller/mcp/presentation.go` (`toolErrorMessage`), keeping `reportToolFailure` logging plain `ErrWorkflowsUnavailable` at `WARN` and bypassing `logToolFailure` for `workflow.OperationError`.
   - Update `internal/usecase/workflow/{activate,change,errors,read}.go` and tests (`internal/usecase/workflow/errors_test.go`, `internal/repository/workflow/concurrency_integration_test.go`, `internal/controller/mcp/presentation_test.go`).
3. **Single-source `Init` capability (`usecase/catalog`, `usecase/hook`, `controller/mcp`)**:
   - Update `toolAccessFrom(cfg, actor)` in `internal/usecase/catalog/service.go` to return `(subagents, workflows, initNeeded bool)` where `initNeeded = subagents || (actor.SessionID.IsNone() && workflows)`.
   - Add `Init bool` to `internal/controller/mcp/interfaces.go` (`ToolAccess`) and `internal/usecase/hook/interfaces.go` (`ToolAccess`); populate `Init` in `catalog.Service.ToolAccess` and `catalog.Service.StartupCatalog` (`internal/usecase/catalog/discovery.go`).
   - Update `internal/usecase/hook/service.go:50` to `needInit := snapshot.Access.Init` and `internal/controller/mcp/prompts.go` (`filterTools`) to `showInit := !hideDiscovery && access.Init` (dropping `topLevel` parameter).
   - Update affected tests in `internal/usecase/catalog/{service,reload}_test.go`, `internal/usecase/hook/service_test.go`, and `internal/controller/mcp/tools_list_integration_test.go`.

#### Requirements for the performer
- Proficiency with Go error wrapping (`errors.Is`, `errors.AsType`, multi-error `Unwrap() []error`), `exhaustruct_v5`, and `ifaceguard` rules.
- Must strictly preserve operator diagnostics (`Error()` string values) and agent-facing error texts (`docs/mcp-contract.md`).

#### Verification
- Unit and integration tests on `internal/domain/{session,workflow}`, `internal/usecase/{catalog,hook,orchestrator,session,status,workflow}`, `internal/controller/mcp`, and `internal/repository/workflow`.
- `task lint` (confirming `ifaceguard` and `golangci-lint` pass with zero suppressions).

#### Exit criteria
- Zero references to `mcp.RejectionReason`, `mcp.WorkflowError`, or `mcp.ErrWorkflow*` remain anywhere in the repository.
- `needInit` / `showInit` formula exists in exactly one place (`internal/usecase/catalog/service.go`).
- `domain/workflow.OperationError` unit tests verify neutral fallback and `errors.Is` on both `Cause` and `Reason`.
- Affected package tests and `task lint` pass cleanly.

#### Relation
- Prerequisite for `UNT.02` (edits and checks). Must complete before `UNT.02` starts.

#### Risks
- **Unintentional change in `WorkflowError` / `RejectionError` `Error()` output or `logToolFailure` behavior** (impact: MEDIUM): Mitigated by keeping `OperationError.Error()` prioritizing `e.Cause.Error()` over `e.Reason.Error()` and preserving `presentation_test.go` assertions for both `WorkflowError` and `RejectionError`.
- **Missing `Init: true/false` field in struct literals under `exhaustruct_v5`** (impact: LOW): Caught immediately at compile/lint time by `task lint`.

---

### Unit `UNT.02`: `internal/usecase/mcp` Orchestrator, Narrowed `usecase/orchestrator`, Slimmed `internal/controller/mcp`, Wiring & Docs

#### Goal
Move all MCP cross-usecase orchestration, auth branching, workflow identity-failure attribution, single-snapshot catalog management, and `init` catalog composition into new `internal/usecase/mcp`, slim `internal/controller/mcp` to a single `Usecase` interface, decouple all 5 leaf use cases from `internal/controller/mcp`, and synchronize `docs/arch.md` (`DEC.01`–`DEC.03`, `DEC.06` in [architecture.md](architecture.md)).

#### Behavior
- **`tools/list`**: `controller/mcp.listTools` calls `admitTool` -> `s.usecase.ToolAccess(admitted, boundSession(admitted))` -> `filterTools(tools, access, managedByHooks)`. Non-rejection errors log at `WARN` and return `CodeInternalError` (`"Could not list tools."`).
- **`prompts/list` & `prompts/get`**: `controller/mcp` calls `admitTool` -> `s.usecase.ListWorkflowPreviews` / `GetWorkflowPreview`. Neither gates on `!catalog.Enabled()`. When disabled, `prompts/list` returns `{"prompts": []}` and `prompts/get` returns `CodeInvalidParams` (`"Prompt unavailable..."`). `GetWorkflowPreview` returns `mo.Option[WorkflowPreview]`; `controller/mcp` maps `session.RejectionError` -> `CodeInvalidParams` (`agentAdvice`), any other error -> `CodeInternalError` (`"Could not access workflow previews."`) without duplicate logging, and `!preview.IsSome() || len(params.Arguments) != 0` -> `CodeInvalidParams`.
- **`init`**: `controller/mcp.initialize` calls `admitTool` -> `s.usecase.Initialize(ctx, boundSession, cwd)`. `usecase/mcp.Initialize` calls `orchestrators.Initialize` -> `catalog.InitCatalog(ctx, actor)` (single atomic config snapshot) -> assembles `Initialization`.
- **`subagent_{list,start,send,stop,status,wait}`**: `controller/mcp` runs `admitTool` -> wire-format validation (`statusInput` blank `session_id`, `waitInput.validate()`) -> single `s.usecase.*` call. `usecase/mcp` calls `orchestrators.VerifyOrchestrator`, extracts `owner`, and delegates to `catalog`/`sessions`/`status`.
- **`workflow_{list,activate,find,inspect,transition,exit}`**: `controller/mcp` runs `admitTool` -> wire-format validation (`activateInput` blank `workflow_id` & `run_id`/`revision` pairing) -> single `s.usecase.*` call -> formats `runOutput`/`findOutput`/`workflowListOutput`. `usecase/mcp` loads one `WorkflowCatalog` snapshot, rejects `!catalog.Enabled()` with `workflow.ErrWorkflowsUnavailable`, resolves caller (`workflowCaller` for `ListWorkflows`, `workflowAuthorizedCaller` for privileged ops, forwarding non-rejection infra errors to `workflows.ReportIdentityFailure`), and invokes `catalog.List` or `workflows.*` (passing the same catalog snapshot to `workflows.Activate`).

#### Work
1. **Narrow `internal/usecase/orchestrator`**:
   - Remove `Catalog`, `ToolAccess`, `Subagent` from `internal/usecase/orchestrator/interfaces.go`, regenerate `interfaces_mock_test.go`.
   - Remove `catalog` field from `orchestrator.Service` and parameter from `orchestrator.New(repo, dirs, faults, now)`.
   - Change `Initialize(ctx, sessionID, cwd)` to return `(string, state.Identity, error)` (matching `InitializeForStartup` without catalog composition).
   - Switch compile-time assertion from `controller/mcp.OrchestratorUsecase` to `usecase/mcp.Orchestrators` (dropping `internal/controller/mcp` import).
2. **Update `internal/usecase/catalog`**:
   - Remove `DiscoveryToolAccess`, `DiscoverSubagents`, and the `internal/usecase/orchestrator` import/assertion from `internal/usecase/catalog/{service,discovery}.go`.
   - Switch `controller/mcp.CatalogUsecase` assertion/types to `usecase/mcp.Catalog` (dropping `internal/controller/mcp` import).
   - Add `InitCatalog(ctx, actor) (mcpuc.CatalogSnapshot, error)` reusing `toolAccessFrom` and `availableSubagentNamesFrom` for single-snapshot `init` composition.
3. **Create `internal/usecase/mcp`**:
   - `interfaces.go`: declare consumer-owned interfaces `Catalog`, `Orchestrators`, `Sessions`, `Status`, `Workflows` and untagged DTOs (`ToolAccess`, `Subagent`, `CatalogSnapshot`, `StartRequest`, `WaitRequest`, `WaitProgress`, `WaitResult`, `Activation`, `Selection`, `Move`, `Candidate`) + `//go:generate` for `interfaces_mock_test.go`.
   - `service.go`: `Service`, `New(catalog, orchestrators, status, sessions, workflows)`, compile-time assertion `var _ mcpcontroller.Usecase = (*Service)(nil)`.
   - `discovery.go`: `ToolAccess`, `Initialize`, `ListWorkflowPreviews`, `GetWorkflowPreview`.
   - `delegation.go`: `ListSubagents`, `StartSubagent`, `SendSubagent`, `StopSubagent`, `SubagentStatus`, `WaitSubagents`.
   - `workflows.go`: `requireWorkflowCatalog`, `workflowCaller`, `workflowAuthorizedCaller`, `ListWorkflows`, `ActivateWorkflow`, `FindWorkflows`, `InspectWorkflow`, `TransitionWorkflow`, `ExitWorkflow`.
   - Add dedicated unit/in-process tests (`internal/usecase/mcp/*_test.go`) covering: single-snapshot catalog consistency (`workflow_list`, `workflow_activate`, `init`), disabled catalog gating (`workflow_*` returns `workflow.ErrWorkflowsUnavailable`, `prompts/*` does NOT gate), `GetWorkflowPreview` `mo.Option` vs rejection vs `ReportIdentityFailure`, delegated vs standalone auth branching, and `subagent_*` owner extraction & delegation.
4. **Rebind `internal/usecase/{session,status,workflow}`**:
   - Switch compile-time assertions and contract DTO imports from `internal/controller/mcp` to `internal/usecase/mcp` across `internal/usecase/session/{service,start}.go`, `internal/usecase/status/{service,read}.go`, and `internal/usecase/workflow/{service,activate,change,read}.go`.
   - Verify **zero** non-test imports of `internal/controller/mcp` remain in `internal/usecase/{catalog,orchestrator,session,status,workflow}`.
5. **Slim `internal/controller/mcp`**:
   - `interfaces.go`: replace the 5 usecase interfaces with single `Usecase` (16 methods), add `WorkflowPreview`, drop `Activation.Catalog`, regenerate `interfaces_mock_test.go`.
   - `service.go`: narrow `Service` to hold `usecase Usecase` (+ transport/drain state); update `New(usecase Usecase, serverVersion string)` and `initialize`.
   - `prompts.go`: remove `catalogKey{}` and `case *mcp.CallToolRequest:`; route `listTools`, `listPrompts`, `getPrompt` through `s.usecase.*`.
   - `workflows.go`: remove `workflowAuthorizedCaller`, `workflowCaller`, `catalogKey{}` extraction, `!catalog.Enabled()` check, `listWorkflowOutputs`; keep `admitTool`, `activate` wire validation, `s.usecase.*` dispatch, and response mapping.
   - `turns.go`, `controls.go`, `discovery.go`: remove `VerifyOrchestrator` calls; keep `admitTool`, wire validation, `notifyWaitProgress`, `s.usecase.*` dispatch, and response mapping.
   - Retain `workflow_result.go` (`FormatActivation`, `FormatFollowUp`, `describeRun`) and `presentation.go`/`workflow_error.go` error translation.
6. **Composition wiring, test migration, and docs**:
   - `internal/app/service.go`: update `orchestrator.New` (4 args), construct `mcpuc.New(agents, orchestrators, statuses, sessions, workflows)`, and pass it to `mcpcontroller.New(mcpUsecase, appVersion)`.
   - Migrate tests:
     - `internal/controller/mcp/{admission,connection,init_integration,presentation,prompts_integration,shutdown,tools_list_integration,turns}_test.go` (single `MockUsecase` / real `usecase/mcp` in integration tests).
     - `internal/usecase/catalog/{service,reload}_test.go` and `internal/usecase/orchestrator/service_test.go` (remove `DiscoveryToolAccess`/`DiscoverSubagents` tests, test narrowed `orchestrator.Initialize`, move `init` catalog composition tests to `usecase/mcp`).
     - `internal/usecase/{session,status}/*_test.go` (`mcp.*` DTO imports -> `mcpuc.*`).
     - `internal/app/reload_integration_test.go`, `internal/controller/hook/{antigravity,claude,codex,pi}/hook_integration_test.go`, `internal/repository/session/migrate_integration_test.go`, `tests/session_diagnostics_test.go` (update `orchestrator.New`, `orchestrator.Initialize`, and `mcpuc.StartRequest` call sites).
   - Update `docs/arch.md` (`Components`, `Component diagram`, `Folder structure`, `Programming Interfaces`) to document `internal/usecase/mcp`, narrowed `internal/usecase/orchestrator`, and thin `internal/controller/mcp`.

#### Requirements for the performer
- Strong familiarity with Go `gomock` (`go generate`), `ifaceguard` strict consumer-owned assertions, `exhaustruct_v5`, `gocyclo <= 15`, and `//go:build integration` vs `!integration` test separation (`AGENTS.md`).
- Must preserve exact error-code precedence for `prompts/list`, `prompts/get`, `tools/list`, `workflow_*`, and `subagent_*`, and verify zero `internal/controller/mcp` imports in the 5 leaf usecase packages.

#### Verification
- Package unit & integration tests across `internal/usecase/mcp`, `internal/controller/mcp`, `internal/usecase/{catalog,orchestrator,session,status,workflow,hook}`, `internal/app`, `internal/controller/hook/*`, `internal/repository/*`.
- Static verification: `rg 'internal/controller/mcp' internal/usecase/` returns ONLY `internal/usecase/mcp/` files; `rg 'internal/usecase/orchestrator' internal/usecase/catalog/` returns nothing.
- Full repository checks on combined state: `task fmt`, `task fix_dry_run`, `task lint`, and `task check` (unit + integration + E2E `itestkit` suite with race detector, coverage, and wall-time comparison against baseline).

#### Exit criteria
- `internal/controller/mcp` depends on a single `Usecase` interface and contains zero cross-usecase orchestration, zero `catalogKey{}`, zero direct `config.WorkflowCatalog` calls, and zero duplicated `showInit` logic.
- None of `internal/usecase/{catalog,orchestrator,session,status,workflow}` import `internal/controller/mcp`.
- `internal/usecase/catalog` does not import `internal/usecase/orchestrator`.
- `docs/arch.md` accurately reflects the updated component boundaries and dependency graph.
- `task fmt`, `task lint`, and `task check` pass with zero linter suppressions and no unjustified wall-time regression (> 10%).

#### Relation
- Depends on `UNT.01` (requires domain error types and `Init` capability in `usecase/catalog`).
- Conflicts with any concurrent edits in `internal/controller/mcp`, `internal/usecase/*`, `internal/app`, or shared test harnesses.

#### Risks
- **Subtle behavioral drift in `prompts/*` or `workflow_*` error precedence / logging** (impact: HIGH): Mitigated by explicit contract rules in [architecture.md](architecture.md#key-behavior), new `usecase/mcp` tests, full E2E `itestkit` run (`tests/cases/workflows/*`, `tests/cases/mcp/*`), and independent behavioral review.
- **Large mock/test migration across ~25 files causing missed assertions** (impact: MEDIUM): Mitigated by regenerating all mocks via `go generate` and preserving every existing test scenario rather than weakening or deleting assertions.
- **`gocyclo` / `exhaustruct_v5` / `ifaceguard` violations in new `usecase/mcp` files** (impact: LOW): Mitigated by scenario-grouped small files and mandatory `task lint` gate.

## Test Strategy

1. **In-process / package tests (`//go:build !integration` & `//go:build integration`)**:
   - `internal/domain/workflow`: verify `OperationError.Error()` (cause, reason, neutral fallback) and `errors.Is` matching both `Cause` and `Reason`.
   - `internal/usecase/mcp`: verify all 16 orchestration paths with `mockgen` mocks (single-snapshot reload consistency on `workflow_list`/`workflow_activate`/`init`, disabled-catalog distinction between `workflow_*` and `prompts/*`, `GetWorkflowPreview` `mo.Option` vs rejection vs `ReportIdentityFailure`, delegated vs standalone auth branching, `subagent_*` owner extraction).
   - `internal/controller/mcp`: preserve all existing admission, connection, init, presentation, prompts, shutdown, tools_list, and turns tests migrated onto `MockUsecase` / real `usecase/mcp`.
   - `internal/usecase/{catalog,hook,orchestrator,session,status,workflow}`: preserve existing unit tests updated for domain errors, `ToolAccess.Init`, `InitCatalog`, and narrowed `orchestrator.Initialize`.
2. **End-to-end tests (`task check` / `itestkit`)**:
   - Exercises real daemon wiring (`internal/app`), SQLite, bridge, MCP tools/prompts, reload consistency, and HTTP hooks across `tests/cases/mcp/*`, `tests/cases/workflows/*`, `tests/cases/hooks/*`, and `tests/session_diagnostics_test.go`.
   - Compare `task check` wall time against pre-edit baseline per `AGENTS.md` Testing rule #10.
3. **Static & independent checks**:
   - `task fmt`, `task fix_dry_run`, `task lint` (`ifaceguard` + `golangci-lint`).
   - Independent behavioral verification covering external MCP & hook contracts on the combined diff, followed by independent structural/code-quality verification on the finished block.

## Dependencies and Resourcing

No external dependencies or package additions. Uses existing `go tool mockgen`, `task fmt`, `task fix_dry_run`, `task lint`, and `task check`.

## Project Definition of Done

- All planned structural changes in `UNT.01` and `UNT.02` implemented cleanly without `//nolint:ifaceguard` or prohibited `//nolint:exhaustruct_v5` suppressions.
- `docs/arch.md` updated to match the final component diagram, folder structure, and interfaces.
- `task fmt`, `task fix_dry_run` (reviewed), `task lint`, and `task check` pass with race detector and coverage gate green, and wall time within 10% of baseline.
- Independent behavioral and code-quality checks completed with all accepted findings resolved.

## Assumptions

- Commit `0a702250` is the clean base state on `master`; no concurrent uncommitted edits exist in the workspace.
- Existing E2E tests in `tests/cases/workflows/*` and `tests/cases/mcp/*` cover the observable external contracts for disabled workflows, reload consistency, and error formatting; any behavioral nuance not covered by E2E is verified by targeted package tests in `internal/usecase/mcp` and `internal/controller/mcp`.

## Open Questions

No open questions.

## Standards Deviations

No standards deviations.

## References

- [architecture.md](architecture.md) - Approved target architecture and architectural decisions (`DEC.01`–`DEC.06`).
- `docs/arch.md` - Repository architecture overview to synchronize in `UNT.02`.
- `docs/mcp-contract.md` - Agent-facing MCP contract invariants.
- `ifaceguard.cfg`, `.golangci.yml`, `AGENTS.md` - Project architectural, lint, and testing rules.
