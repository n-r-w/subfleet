# Architecture: Subfleet Go Backend Architectural Refactoring (Tiers 1 and 2)

## Architectural Goals and Constraints

- Eliminate the 14 confirmed Tier 1 and Tier 2 structural boundary, provider-isolation, and rule-duplication findings from the `2f15f618` architectural audit ([audit.md](audit.md)) across `cmd/`, `internal/`, and `api/`.
- Align shared pure non-domain packages with layered Go service conventions by replacing `internal/utils/` with `internal/pkg/` (updating [AGENTS.md](../../../../AGENTS.md) and [docs/arch.md](../../../arch.md)) and separating the test-only filesystem fixture helper `testfs` into `internal/testutil/testfs`.
- Preserve 100% of external observable behavior: CLI flags and output, MCP responses, Operator REST API, Web REST/SSE wire contracts, host-client configuration/hook files, operator error diagnostics, and SQLite schema/migrations.
- Maintain Clean Architecture, consumer-owned Go interfaces with compile-time assertions, zero Go import cycles, and strict proportionality (no speculative abstractions).
- Out of scope (deferred Tier 3 items and unrelated moves): #6 `jsontext.Value` codec replacement, #7 part 2 removing `AttachHint` from `domain/session` and Operator API, #8 removing Antigravity wrapper fallbacks from `usecase/transcript`, #9 decentralizing driver/profile config rules and `domain/config` socket derivation, #10 Antigravity ACP per-operation launch package, and moving `internal/usecase/transcript`.

## Key definitions and abbreviations

- **Primary listener:** The daemon's loopback-only HTTP listener serving `/mcp`, Operator API (`/api/v1/...`), hooks, and fallback Web Monitor routes.
- **Dedicated web listener:** The optional separate TCP listener serving only the Web Monitor SPA, Web API, and `/api/v1/reload` in loopback or LAN mode.
- **Delegated workflow run:** A workflow run owned by a subagent session (`actor.SessionID` present), whose committed lifecycle events are mirrored into the session's durable history journal.
- **Assignment disposition:** The explicit business decision governing how a committed turn event updates a session's `pending_run_id` and `deferred_run_id` workflow guidance obligations.
- **Live write fault:** An in-memory session error view held by the session runtime after a failed SQLite commit, reconciled against the last committed `domain/session.View` at the matching `LastSeq`.
- **SSE:** Server-Sent Events; HTTP framing and JSON payload schema have separate owners.

## System Context

- **System:** `subfleet` local MCP daemon and CLI (`cmd/subfleet`, `internal/...`, `api/operator/...`).
- **External consumers (outside refactoring scope):**
  - Web Monitor SPA (`web/`) consuming Web REST endpoints, `/api/v1/web/stream` SSE, and host file grants.
  - Host coding CLIs (`antigravity`, `claude`, `codex`, `pi`) invoking `subfleet hook` and `subfleet mcp`, and configured by `subfleet setup`.
  - Terminal monitor (`subfleet watch`) and external scripts calling the Operator HTTP API.
  - End-to-end test suite (`tests/`).
- **Compatibility boundary:** External wire schemas, CLI commands/flags/output, hook JSON envelopes, and SQLite tables remain unchanged; internal layer contracts evolve together with their in-scope consumers and providers.

## Solution Overview

The target architecture realigns four orthogonal subsystem boundaries without introducing new layers, registries, or event buses:

1. **HTTP admission, Web SSE schema, `internal/utils -> internal/pkg` migration, pure `fileref`, and minimal ACP/hook contracts:**
   - All HTTP `Host`/`Origin` admission checks (primary and dedicated web listeners) live in `internal/controller/http`; `internal/app` handles only listener selection, binding, and wiring.
   - `api/operator/main.tsp` + `oapi-codegen` (`api/operator/webapi`) becomes the single schema source for Web SSE payload types, removing handwritten wire structs from `controller/web`.
   - `internal/utils/` is retired: pure production packages move to `internal/pkg/fileref` and `internal/pkg/jsonopts`, while the test-only I/O fixture helper moves to `internal/testutil/testfs`. [AGENTS.md](../../../../AGENTS.md) and [docs/arch.md](../../../arch.md) are updated accordingly.
   - `internal/pkg/fileref` takes an explicit `homeDir` value instead of calling `os.UserHomeDir()`, resolved once in `internal/app` and passed through `usecase/webmonitor` and `usecase/webfile`.
   - Unused `Profile.IgnoreUpdate` is removed from the ACP base contract, and redundant `FallbackToSessionStart` is removed from `controller/hook.RestoreInput`.
2. **Single-source rules for `setup` and `hook`:**
   - A new pure stdlib-only leaf package `internal/pkg/codexpolicy` owns the Codex async user-messaging tools disallowed in delegated sessions, supplying both the installation matcher for `usecase/setup/codex` and the tool-name check for `controller/hook/codex`.
   - A setup-owned `HookSubcommand` value type with `Matches(command string) bool` in `internal/usecase/setup` replaces the three copies of `commandHasSubcommand` across `usecase/setup/codex`, `infra/setup/codex`, and `infra/setup/claude`.
   - `cmd/subfleet` performs configuration loading and orchestrator instruction resolution as separate sequential steps (preserving distinct error contexts and the explicit `pi --uninstall` config-load bypass) and normalizes the client key once for the bypass, settings selection and installer dispatch. Only selected settings cross the setup port; preserve original client spelling for diagnostics.
3. **Monitoring projection and Watch boundaries:**
   - `usecase/webmonitor` narrows its `SessionSource` port to faults-only snapshots (`InspectLiveFaults`), avoiding `AttachHint` cloning/discarding; unused `AttachHint` fields and mappings are removed from `infra/operatorclient`, `usecase/watch`, and `controller/watch` (including the synthetic session in `controller/watch/model.go`).
   - HTTP `403`/`404` classification moves into `infra/operatorclient` via a `usecase/watch`-owned semantic sentinel (`watch.ErrScopeDenied`) without altering the `"HTTP %d: %s"` diagnostic string.
   - `infra/operatorclient` maps wire history events directly to `domain/session.HistoryEvent`, removing `usecase/watch`'s duplicate history model hierarchy.
   - The shared monitoring read projection for overlaying a `LastSeq`-matched live write fault onto `domain/session.View` moves to `internal/pkg/projection/session` (kept out of `domain/session` because `usecase/status` and `usecase/orchestrator` intentionally apply different live-fault rules), invoked solely by `usecase/operator` and `usecase/webmonitor`.
4. **Acyclic Workflow and Session ownership:**
   - Workflow assignment disposition (`Keep`, `ClearPending`, `DeferPending`, `Delivered`) is computed per `TurnUpdate` in `usecase/session` instead of being inferred from `WithContext` and terminal flags inside SQL; `repository/session` executes the explicit disposition atomically in `advanceSession`.
   - Post-construction `ObserveSessionEvents` registration is removed from `usecase/workflow` and `internal/app`. `usecase/workflow` returns committed `workflow.Event` values alongside `workflow.Run` on `usecase/mcp.Workflows` mutation ports, and `usecase/mcp` invokes `Sessions.RecordWorkflowEvent` once for delegated callers.

## Components

- **`internal/app` (Composition root):** Resolves process `homeDir` once, binds listeners, wires all services in a single acyclic phase (no `ObserveSessionEvents`), and wraps the dedicated web listener via `controller/http.ProtectWebHandler`.
- **`internal/controller/http`:** Owns HTTP admission for both primary and dedicated web listeners, sharing `Host`/`Origin` request validation with distinct listener authority predicates plus `http.NewCrossOriginProtection` for LAN mode.
- **`api/operator/webapi` and `internal/controller/web`:** `webapi` retains TypeSpec-generated SSE payload models while registering only the same 5 `[web, reload]` routes (excluding `[streaming]`); `controller/web` owns SSE framing and encodes directly with generated `webapi` structs.
- **`internal/pkg/fileref` and `internal/pkg/jsonopts` (moved from `internal/utils/`):** Pure in-memory shared packages with no I/O or ports; `fileref` accepts explicit `homeDir` rather than reading `os.UserHomeDir()`.
- **`internal/testutil/testfs` (moved from `internal/utils/testfs`):** Integration and end-to-end executable fixture helper with zero production callers.
- **`internal/infra/driver/acp` (`generic`, `antigravity`, `updates`):** Base `Profile` interface contains only active operations (no `IgnoreUpdate`).
- **`internal/controller/hook` (`antigravity`, `claude`, `codex`, `pi`) and `internal/usecase/clienthook`:** Adapters decode host envelopes and provide host capability flags; `usecase/clienthook` intrinsically applies top-level `SessionStart` fallback in `restoreDirect` without `FallbackToSessionStart`.
- **`internal/pkg/codexpolicy` (new pure leaf package):** Standard-library-only package owning the list of Codex async user-messaging tools blocked in delegated sessions, deriving the anchored matcher regex and membership check. Consumed solely by `usecase/setup/codex` and `controller/hook/codex`.
- **`internal/usecase/setup` (`codex`, `claude`) and `internal/infra/setup/{codex,claude}`:** `usecase/setup` owns `HookSubcommand` (`Matches(command)`) and dispatches by the normalized client key; `controller/setup` validates CLI input and formats action lines without I/O callbacks.
- **`cmd/subfleet` (setup entry point):** Preserves the explicit `pi --uninstall` config-load skip and separates config loading from instructions-body resolution so existing error contexts stay intact, passing a resolved agent with only the selected client's settings.
- **`internal/pkg/projection/session` (new domain-dependent pure package):** Pure monitoring read projection overlaying a live write fault matching `ID` and `LastSeq` onto committed `domain/session.View` while preserving committed `Failure` and `Outcome`. Consumed solely by `usecase/operator` and `usecase/webmonitor`.
- **`internal/usecase/session` and `internal/repository/session`:** `usecase/session` derives explicit `AssignmentDisposition` per ordered `TurnUpdate`, exposes `InspectLiveFaults` for `webmonitor` (retaining `InspectLiveSessions` for `operator`), and implements `RecordWorkflowEvent` on `usecase/mcp.Sessions`. `repository/session` executes `AssignmentDisposition` atomically in SQL.
- **`internal/usecase/workflow` and `internal/usecase/mcp`:** `usecase/workflow` (keeping `mu` for `RecentFailures`) returns committed `workflow.Event` on `Activate`, `Transition`, and `Exit` without observer callbacks. `usecase/mcp` mirrors delegated workflow events via `Sessions.RecordWorkflowEvent`.
- **`internal/usecase/watch`, `internal/infra/operatorclient`, `internal/controller/watch`:** `operatorclient` (`Client` and `Subscription`) maps history straight to `domain/session.HistoryEvent`, wraps HTTP `403`/`404` with `watch.ErrScopeDenied` preserving `"HTTP %d: %s"`, and drops unused `AttachHint` from `watch.Session` and `viewdata.Session` (including `controller/watch/model.go`).

## Component diagram

### View 1: HTTP Admission, Web Monitor, Watch, and Shared Pure Packages

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    App["`**internal/app**
    Composition root, resolves homeDir once`"]
    HttpCtrl["`**controller/http**
    Primary + dedicated web admission`"]
    WebCtrl["`**controller/web**
    Web REST + SSE framing`"]
    WebAPI["`**api/operator/webapi**
    Generated REST + SSE models`"]
    FileRef["`**internal/pkg/fileref**
    Pure resolver with explicit homeDir`"]
    SessionProj["`**internal/pkg/projection/session**
    Monitoring write-fault overlay`"]
    OperatorUC["`**usecase/operator**
    Operator listing and history`"]
    WebMonUC["`**usecase/webmonitor**
    Fleet summaries and SSE stream`"]
    WebFileUC["`**usecase/webfile**
    Host file grants`"]
    WatchUC["`**usecase/watch**
    domain HistoryEvent, ErrScopeDenied`"]
    OpClient["`**infra/operatorclient**
    HTTP 403/404 classification, domain mapping`"]

    App -->|wires listener guard| HttpCtrl
    App -->|injects homeDir| WebMonUC
    App -->|injects homeDir| WebFileUC
    HttpCtrl -->|wraps dedicated listener| WebCtrl
    WebCtrl -->|encodes SSE and REST| WebAPI
    WebMonUC -->|resolves links| FileRef
    WebFileUC -->|resolves grants| FileRef
    OperatorUC -->|overlays live faults| SessionProj
    WebMonUC -->|overlays live faults| SessionProj
    WatchUC -->|OperatorClient and Subscription| OpClient
```

### View 2: Acyclic Workflow/Session Ownership and Setup/Hook Policies

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    subgraph wf["Workflow and Session Boundaries"]
        direction TB
        MCPUC["`**usecase/mcp**
        Application orchestrator`"]
        WorkflowUC["`**usecase/workflow**
        Returns Run and committed Event`"]
        SessionUC["`**usecase/session**
        AssignmentDisposition, InspectLiveFaults`"]
        SessionRepo["`**repository/session**
        Atomic SQL execution`"]

        MCPUC -->|Workflows port| WorkflowUC
        MCPUC -->|Sessions RecordWorkflowEvent| SessionUC
        SessionUC -->|WorkflowSupport Guidance| WorkflowUC
        SessionUC -->|explicit disposition| SessionRepo
    end

    subgraph sh["Setup and Hook Single-Source Rules"]
        direction TB
        CodexPolicy["`**internal/pkg/codexpolicy**
        Delegated blocked Codex tools`"]
        SetupCodex["`**usecase/setup/codex**
        Codex installer rules`"]
        HookCodex["`**controller/hook/codex**
        Codex PreToolUse handler`"]
        SetupRoot["`**usecase/setup**
        HookSubcommand, client selection`"]
        InfraSetup["`**infra/setup/{codex,claude}**
        Hook JSON file editors`"]

        SetupCodex -->|PreToolMatcher| CodexPolicy
        HookCodex -->|IsBlockedDelegatedTool| CodexPolicy
        SetupCodex -->|HookSubcommand| SetupRoot
        InfraSetup -->|HookSubcommand.Matches| SetupRoot
    end
```

*(Arrows represent runtime call/usage direction; in Go, port implementations import consumer packages for compile-time interface assertions.)*

## Overengineering and Overspecification Considerations

- **Justified additions and moves:**
  - `internal/pkg/` replacing `internal/utils/` plus `internal/testutil/testfs`: aligns repository layout with layered Go service standards and cleanly separates pure in-memory production packages (`fileref`, `jsonopts`, `codexpolicy`, `projection/session`) from the test-only I/O helper (`testfs`).
  - `internal/pkg/codexpolicy` (~25 lines, stdlib only): smallest cycle-free location shared by `usecase/setup/codex` and `controller/hook/codex` without putting Codex tool names in `domain/*` or provider-neutral `usecase/clienthook`.
  - `internal/pkg/projection/session` (~25 lines, depends only on `domain/session` and `mo`): eliminates monitoring projection duplication without placing a monitoring-specific rule onto `domain/session.View` where `usecase/status` and `usecase/orchestrator` use incompatible live-fault semantics.
  - `usecase/setup.HookSubcommand`: value type in the existing parent package replacing three copies of `commandHasSubcommand` with zero new packages or interfaces.
  - `usecase/session.AssignmentDisposition`: explicit 4-value enum replacing an implicit 3-boolean SQL rule while preserving the single atomic `UPDATE`.
  - `InspectLiveFaults()` on `usecase/session.Service`: 5-line method avoiding unneeded `AttachHint` cloning and contract exposure in `webmonitor`.
- **Intentionally avoided:** No event bus for workflow journaling; no new config loader hierarchy for `setup`; no generic hook permission framework; no abstract multi-driver attach hierarchy; no `jsontext.Value` replacement in `HistoryFacts.ToolArgs`; no relocation of `internal/usecase/transcript`.
- **Left to implementer:** Exact private helper names, internal file splits within packages, and unit/integration test organization.

## Folder structure

```txt
- AGENTS.md, docs/arch.md - Existing. Goal: replace internal/utils with internal/pkg (shared pure in-memory packages using stdlib, pure value/parser libraries, and optionally internal/domain/*) and reflect updated boundaries.
- api/operator/webapi/ - Existing. Goal: retain TypeSpec-generated Web SSE payload models (skip-prune: true) while keeping the exact 5 [web, reload] routes (excluding [streaming]).
- cmd/subfleet/ - Existing. Goal: keep config loading and instructions-body resolution separate in setup preparation (preserving pi --uninstall skip and existing error wrappers); update testfs imports.
- internal/app/ - Existing. Goal: remove web_admission.go (delegate to controller/http), remove ObserveSessionEvents call, resolve homeDir once and inject into webfile/webmonitor.
- internal/controller/http/ - Existing. Goal: absorb dedicated web listener admission guard and share Host/Origin checks with distinct listener authority predicates.
- internal/controller/web/ - Existing. Goal: replace handwritten SSE wire frame structs with generated api/operator/webapi models.
- internal/controller/setup/ - Existing. Goal: remove ResolveBody callback and move client-settings lookup to cmd/subfleet; keep CLI validation and output formatting.
- internal/controller/hook/ (and antigravity/, claude/, codex/, pi/) - Existing. Goal: remove FallbackToSessionStart flag; delegate Codex blocked-tool check to internal/pkg/codexpolicy.
- internal/controller/watch/ (and viewdata/) - Existing. Goal: remove unused AttachHint from viewdata.Session and synthetic session construction in model.go.
- internal/infra/driver/acp/ (and generic/, antigravity/, updates/) - Existing. Goal: remove no-op Profile.IgnoreUpdate and its plumbing.
- internal/infra/operatorclient/ - Existing. Goal: map wire history directly to domain/session.HistoryEvent, mark HTTP 403/404 with watch.ErrScopeDenied, remove unused AttachHint mapping; update jsonopts import.
- internal/infra/setup/ (codex/, claude/) - Existing. Goal: replace local commandHasSubcommand copies with setup.HookSubcommand.Matches (adding direct import of internal/usecase/setup).
- internal/pkg/ - New (replaces internal/utils/):
  - internal/pkg/fileref/ - Moved from internal/utils/fileref; accepts explicit homeDir instead of calling os.UserHomeDir.
  - internal/pkg/jsonopts/ - Moved from internal/utils/jsonopts unchanged.
  - internal/pkg/codexpolicy/ - New. Pure stdlib-only leaf package owning Codex delegated blocked async user-messaging tools.
  - internal/pkg/projection/session/ - New. Pure monitoring read projection overlaying live write faults onto domain/session.View (called only by usecase/operator and usecase/webmonitor).
- internal/testutil/testfs/ - New (moved from internal/utils/testfs). Executable fixture helper for integration and end-to-end tests.
- internal/utils/ - Removed after moving all 3 subpackages.
- internal/repository/session/ - Existing. Goal: execute explicit AssignmentDisposition in advanceSession SQL; update jsonopts import.
- internal/usecase/clienthook/ - Existing. Goal: make top-level SessionStart fallback intrinsic to restoreDirect.
- internal/usecase/mcp/ - Existing. Goal: receive committed workflow.Event from Workflows port and mirror delegated events via Sessions.RecordWorkflowEvent.
- internal/usecase/operator/ - Existing. Goal: call internal/pkg/projection/session for live write-fault overlay.
- internal/usecase/session/ - Existing. Goal: compute explicit AssignmentDisposition per TurnUpdate; expose InspectLiveFaults for webmonitor.
- internal/usecase/setup/ (and codex/, claude/) - Existing. Goal: define HookSubcommand; dispatch using the same normalized key used for settings selection; use internal/pkg/codexpolicy for Codex pre-tool matcher.
- internal/usecase/watch/ - Existing. Goal: replace RejectionError with ErrScopeDenied; consume []domain/session.HistoryEvent directly; remove duplicate HistoryEvent types and AttachHint.
- internal/usecase/webfile/ - Existing. Goal: accept injected homeDir and pass to internal/pkg/fileref.
- internal/usecase/webmonitor/ - Existing. Goal: consume InspectLiveFaults only, accept injected homeDir, use internal/pkg/fileref and internal/pkg/projection/session.
- internal/usecase/workflow/ - Existing. Goal: remove SessionEventObserver/ObserveSessionEvents/emitSessionEvent; return committed workflow.Event on Activate/Transition/Exit (keeping mu for RecentFailures).
- tests/internal/ - Existing. Goal: update testfs import path from internal/utils/testfs to internal/testutil/testfs.
```

## Data Models

- **`usecase/session.TurnUpdate` (modified internal contract):** Replaces `WithContext bool` with `Assignment AssignmentDisposition` (`AssignmentKeep`, `AssignmentClearPending`, `AssignmentDeferPending`, `AssignmentDelivered`).
- **`usecase/mcp.WorkflowChange` / `WorkflowTransition` (new consumer contract types):** Carry committed `workflow.Event` alongside updated `workflow.Run` (plus `FirstVisit bool` for transitions).
- **`usecase/setup.HookSubcommand` (new consumer value type):** Encapsulates a Subfleet hook subcommand fragment with `Matches(command string) bool`.
- **`controller/setup.Request` (simplified):** Retains `mo.Option[OrchestratorAgent]` with resolved body, independent `HasInstructions` and selected `ClientSettings` only. No resolver callback or all-client map crosses the port.
- **`usecase/watch.Batch`, `watch.Session`, `viewdata.Session` (simplified):** `Batch.Events` uses `[]domain/session.HistoryEvent`; duplicate watch history types and `AttachHint` are removed (failure and workflow summary models remain intact).
- **`controller/hook.RestoreInput` (simplified):** Drops `FallbackToSessionStart bool`.

## Programming Interfaces

- **`usecase/mcp.Workflows`:** `internal/usecase/mcp/interfaces.go`; consumer `usecase/mcp`; provider `usecase/workflow.Service`. `Activate`, `Transition`, and `Exit` return the actual committed `workflow.Event` (e.g., replacement event on replace) alongside `workflow.Run`.
- **`usecase/mcp.Sessions`:** `internal/usecase/mcp/interfaces.go`; consumer `usecase/mcp`; provider `usecase/session.Service`. Adds `RecordWorkflowEvent(ctx context.Context, sessionID string, event workflow.Event)`.
- **`usecase/webmonitor.SessionSource`:** `internal/usecase/webmonitor/interfaces.go`; consumer `usecase/webmonitor`; provider `usecase/session.Service`. Replaces `InspectLiveSessions()` with `InspectLiveFaults() map[string]session.View` (retaining event subscriptions).
- **`usecase/watch.OperatorClient` and `usecase/watch.Subscription`:** `internal/usecase/watch/interfaces.go`; consumer `usecase/watch`; providers `infra/operatorclient.Client` and `infra/operatorclient.Subscription`. Return `[]domain/session.HistoryEvent` batches and mark HTTP `403`/`404` with `watch.ErrScopeDenied` while preserving `"HTTP %d: %s"`.
- **`infra/driver/acp.Profile`:** `internal/infra/driver/acp/interfaces.go`; consumer `infra/driver/acp` (session consumes its own driver port); providers `acp/generic`, `acp/antigravity`. Removes `IgnoreUpdate`.
- **`controller/http.ProtectWebHandler`:** Plain function in `internal/controller/http`; caller `internal/app`. Signature `(webMode, webPort string, web http.Handler) http.Handler`.
- **`controller/setup.Usecase`:** `internal/controller/setup/interfaces.go`; consumer `controller/setup`; provider `usecase/setup.Service`. Accepts `Request` with the selected optional agent.

## Contracts

- **Web SSE API (`GET /api/v1/web/stream`):** Models `WebStreamFleetChanged`, `WebStreamSessionMissing`, `TranscriptPatchOp`, `TranscriptPatch`, `WebStreamTranscriptPatches` are defined in [api/operator/main.tsp](../../../../api/operator/main.tsp) and generated into `api/operator/webapi`. JSON semantics and SSE framing are preserved.
- **Operator REST API, MCP protocol, CLI flags/output, Host hook envelopes, SQLite schema:** Strictly unchanged.

## Key Behavior

- **Delegated workflow event mirroring (#1):** For creation, `usecase/workflow` constructs one activation event and passes it to `Repository.Create` for atomic persistence with the run. After each successful `Activate` (create or replace), `Transition`, or `Exit` for a delegated caller (`actor.SessionID` present), `usecase/mcp` invokes `Sessions.RecordWorkflowEvent` once with the actual committed `workflow.Event` (replacement event for replace, not synthesized from the successor). Refusals, lost races, and standalone runs trigger zero invocations. Existing best-effort post-commit semantics are preserved: mirror failures are logged and do not fail the already-committed workflow mutation. Initial assignment during `subagent_start` remains atomic in `repository/session` and is not mirrored again.
- **Assignment disposition (#2):** Computed per ordered `TurnUpdate` (not once per transaction):
  - `TurnAccepted` or `TurnSteered` with delivered workflow context (`withContext == true`): `AssignmentDelivered` (clears both `pending_run_id` and `deferred_run_id`).
  - `TurnAccepted` or `TurnSteered` without workflow context: `AssignmentDeferPending` (transfers `pending_run_id` to `deferred_run_id` via `COALESCE(pending_run_id, deferred_run_id)` and clears `pending_run_id`).
  - `TurnFinished` or `SteeringFailed` regardless of earlier acceptance: `AssignmentClearPending` (clears `pending_run_id`, preserves `deferred_run_id`).
  - All other updates: `AssignmentKeep`.
  - Separate `FailedAssignment`/`FailAssignment` closure and turn timestamps remain independent of disposition.
- **HTTP admission (#3):** Primary listener continues accepting only `127.0.0.1` and `localhost` on primary port (retaining `net.SplitHostPort` behavior) and delegates unmatched non-legacy routes to the unwrapped `webCtrl`; dedicated local web listener accepts `localhost` and any loopback IPv4/IPv6 on its bound port; LAN mode uses `http.NewCrossOriginProtection()`.
- **Setup preparation (#5):** `pi --uninstall` continues skipping config loading; config-load errors and instruction-read errors keep their existing separate error prefixes; absent agent, empty body with `HasInstructions: true`, and present-but-empty client settings remain distinct.
- **Home directory expansion in `fileref` (#17):** Missing or non-absolute `homeDir` is not a startup error and suppresses `~/` expansion identically to current `os.UserHomeDir` failure behavior.
- **Direct hook restore fallback (#18):** Checkpoint-gated restore (`RequireCheckpoint: true`) never falls back to `SessionStart`; `restoreDirect` always falls back for unbound sessions with no prior token or empty formatted message (checked before adding instructions).
- **Watch diagnostics and clearing (#4):** `403`/`404` responses preserve exact `"HTTP %d: %s"` text (without prepending sentinel text) and trigger existing state-clearing behavior in `controller/watch`; other errors preserve cached state and original diagnostics.

## Configuration

No configuration schema, YAML keys, environment variables, or CLI flags change.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

No negative performance or resource impact (eliminates unused `AttachHint` cloning under lock in `webmonitor`, redundant history conversion in `watch`, and a no-op callback check on every ACP update).

### Security

Consolidating HTTP `Host`/`Origin` validation in `internal/controller/http` reduces the risk of security drift between primary and dedicated local web listeners. Preserving separate authority predicates prevents unintentional broadening of the primary listener.

### Reliability and Observability

Acyclic single-phase construction eliminates partially wired `workflow.Service` states. All structured logs, error causes, and operator diagnostics are preserved.

## Evolution, Compatibility, and Transition

All changes are strictly internal with 100% external compatibility. See the [delivery plan](plan.md) for ordering and checks, including `task fmt`, `task fix_dry_run`, `task lint`, `task generate` (for Web SSE), and `task check`.

## Architectural Decisions

- **DEC.01 (Workflow event mirroring via `usecase/mcp`):** Return committed `workflow.Event` from `usecase/workflow` to `usecase/mcp`, which already holds both `Workflows` and `Sessions` ports and is the sole production caller of workflow mutations. Rejected: event bus (disproportionate) or reverse import from `session` into `workflow` (import cycle).
- **DEC.02 (`internal/pkg/codexpolicy`):** Place the Codex delegated blocked tool list in a dedicated stdlib-only package under `internal/pkg` consumed exclusively by `usecase/setup/codex` and `controller/hook/codex`, keeping provider tool names out of `domain/*` and `usecase/clienthook`.
- **DEC.03 (`HookSubcommand` in `internal/usecase/setup`):** Place hook ownership matching in the existing `usecase/setup` parent package, which imports no child installers. `infra/setup/{codex,claude}` add a direct import of `internal/usecase/setup` (matching `infra/setup/pi`).
- **DEC.04 (`internal/pkg/projection/session` instead of `domain/session.View`):** Keep the monitoring write-fault overlay out of `domain/session.View` because `usecase/status` and `usecase/orchestrator` apply different live-fault semantics; place it in a domain-dependent pure projection package called only by `usecase/operator` and `usecase/webmonitor`.
- **DEC.05 (Generated SSE models in `api/operator/webapi`):** Enable `skip-prune: true` in `api/operator/webapi/server.codegen.yaml` while keeping `include-tags: [web, reload]` and `exclude-tags: [streaming]`. Verified in isolation with `oapi-codegen` v2.9.0: emits the exact same 5 routes and compiles with all SSE models, avoiding cross-package `TranscriptEntry` converters.
- **DEC.06 (`internal/utils -> internal/pkg` and `internal/testutil/testfs`):** Retire `internal/utils/` by moving pure production packages (`fileref`, `jsonopts`) into `internal/pkg/`, placing `codexpolicy` and `projection/session` under `internal/pkg/`, moving test-only `testfs` into `internal/testutil/testfs`, and updating [AGENTS.md](../../../../AGENTS.md) and [docs/arch.md](../../../arch.md).

## Architecture Risks

- **Risk:** Incorrect `AssignmentDisposition` on edge-case turn events (steering, overlap, failed start, stop, recovery) could suppress or duplicate workflow guidance. Impact: MEDIUM. Mitigation: match all 4 branches of the existing SQL per `TurnUpdate` and verify across session/workflow unit and integration tests.
- **Risk:** Consolidating HTTP admission in `controller/http` could unintentionally alter IPv6/bracket/port handling on the primary listener. Impact: MEDIUM. Mitigation: retain distinct authority predicates for primary vs dedicated web listeners and verify both admission test suites.
- **Risk:** Adjusting CLI setup loading could alter the `pi --uninstall` bypass or instruction-read error prefixes. Impact: LOW. Mitigation: keep config load and instruction resolution sequential and explicit, testing every branch.

## Trade-off/technical debt

- **Pros:** Closes all 14 Tier 1 and Tier 2 architectural findings and aligns shared pure packages with `internal/pkg` while preserving all external contracts.
- **Cons:** `api/operator/webapi/server.gen.go` grows by ~560 lines of unused generated types due to `skip-prune: true` (no extra routes or runtime code); 5 Tier 3 findings and moving `internal/usecase/transcript` remain outside scope; the documented non-atomic post-commit workflow mirror window remains.
- **Mitigation:** Extra generated types carry zero runtime overhead; Tier 3 return triggers are documented in [audit.md](audit.md).

## Assumptions

- `usecase/mcp` is the sole production caller of `workflow.Service` mutations (`Activate`, `Transition`, `Exit`) at `2f15f618` (verified via reference search).
- Web SSE wire compatibility is defined by JSON semantics and SSE framing, not JSON object key ordering.
- No production Go consumer reads `controller/watch/viewdata.Session.AttachHint` (verified via reference search; only constructors and tests reference it).

## Open Questions

None. All scope boundaries, compatibility constraints, and placement decisions are settled.

## Standards Deviations

None. Replacing `internal/utils` with `internal/pkg` (allowing stdlib, pure value/parser libraries, and optionally `internal/domain/*`) and moving `testfs` to `internal/testutil/testfs` brings the repository into full alignment with layered Go architecture standards and updated project documentation.

## References

- Audit report: [audit.md](audit.md)
- Project rules: [AGENTS.md](../../../../AGENTS.md)
- Architecture overview: [docs/arch.md](../../../arch.md)
- Workflow PRD: [docs/specs/features/workflows/prd.md](../workflows/prd.md)
