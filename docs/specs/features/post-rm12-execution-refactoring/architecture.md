# Architecture: Post-RM12 Managed Execution, Stop, and Driver Lifecycle Refactoring (RM26)

## Architectural Goals and Constraints

- Consolidate internal boundaries across execution lifecycle management, branch Stop policy, live fault projection, task ancestry queries, Stop attribution, ACP retry/evidence barriers, Pi identity/idle qualification, and managed instruction composition while preserving external APIs, wire protocols, and observable behavior.
- Source scope: [proposal.md](proposal.md). Every proposal item (`FND.18`, `FND.20`, `FND.28`, `FND.30`, `FND.31`, `FND.34`, `FND.37`, `FND.41`, `FND.43`) was audited against current code before design:
  - `FND.31` (queue availability and claim alignment) is **already resolved** in current code (`domain/chat/controls.go` routes `Claim(true)` through `CanResume()`, and `usecase/execution/chat_events.go` calls `Claim(false)` directly without redundant Stop rechecks) and is excluded from code changes.
  - `FND.30` and `FND.41` are **partially resolved / shifted**; their remaining duplication and SQLite writer scan gaps are scoped precisely below.
  - `FND.18`, `FND.20`, `FND.28`, `FND.34`, `FND.37`, and `FND.43` remain **active**.
- **Explicit observable corrections within `FND.28`** (replacing stale pre-commit or whole-state projections with the documented committed-state contract; all other external behaviors remain strictly identical):
  1. Same-version live fault projection overlays only fault-owned facts (`Status = Failed`, `Blocked = true`, `Diagnostic`), so independently persisted queue holds, controls, and Stop exclusions remain visible instead of being masked by an older fault snapshot.
  2. Applied stateless model refresh (`POST /api/v1/web/tasks/{id}/models/refresh`) returns the SQL-committed `chat.State` (with the incremented revision committed by `ChangeChat`) instead of the pre-increment snapshot captured inside the writer callback, matching the intended contract in [launch-controls solution.md](../web-workbench-launch-controls-and-workflow-descriptions/solution.md).
- Operating constraints:
  - Personal local single-developer daemon (`AGENTS.md`); keep boundaries proportional without multi-tenant or speculative abstractions.
  - Clean Architecture and `ifaceguard` rules (`docs/guidelines/go-backend.md`): interfaces and contract types belong to their consumer package, dependency direction stays acyclic, and driver/profile specifics stay inside `internal/infra/driver/`.
  - Backward compatibility of internal Go contracts, daemon config, and SQLite schema is not required, **except** preserving all existing session, conversation, history, and Stop data in SQLite through an in-place forward migration.

## Key definitions and abbreviations

- **Managed execution**: Web Workbench root orchestrator conversation (`chatActor`, `chat.State`, `managed_conversations`, `managed_attempts`).
- **Delegated execution**: Subagent session launched by an orchestrator (`actor`, `delegation.View`, `sessions`, `execution_attempts`).
- **Generation**: Exact unit of active work (`ID`, `Epoch`, `Attempt`, `Action`) independent of output revisions.
- **Stop exclusion (fence)**: Durable admission block (`stop_exclusions`) preventing new work across a reviewed subtree until all members of that Stop operation are neither `stopping` nor `retained`.
- **Fault-owned facts**: Live, unpersisted storage or force-close failure state (`Status = Failed`, `Blocked = true`, `Diagnostic`) pinned to one committed conversation `Version`.
- **Frozen instructions**: Immutable orchestrator instructions captured from configuration when a managed conversation is created.
- **Dynamic guidance**: Per-open or per-turn runtime guidance composed from managed tool instructions, active memory policy hint, and active workflow guidance.

## System Context

- **External consumers (preserved contracts)**:
  - Web Workbench SPA via Operator HTTP/REST (`api/operator/main.tsp`) and SSE stream.
  - External and managed orchestrators via MCP (`docs/mcp-contract.md`).
  - Operator CLI (`cmd/subfleet`).
- **External providers (unchanged wire protocols)**:
  - Pi RPC backend (`internal/infra/driver/pi`).
  - ACP / Antigravity backend (`internal/infra/driver/acp`).
  - Codex app-server backend (`internal/infra/driver/codex`).
- **Durable store**: Local SQLite database (`internal/repository/sqlite`) with forward Goose migrations and WAL single-writer / multi-reader concurrency.

## Solution Overview

The refactoring establishes single authoritative owners across eight active structural seams while preserving public contracts and existing SQLite data:

1. **Shared execution lifecycle primitives (`FND.18`)**:
   - Place only genuinely universal factual predicates and terminal classification in `internal/domain/execution`: `HasRetainedWork` (alongside existing `Attempt.Pending()` and `Attempt.HasActiveWork`) and `Settlement.Outcome()`. Remove managed execution's synthetic `execution.Reserve(...).BeginTurn().Settle(...)` fabrication while keeping managed-only delivery finalization (`chat.FinalizeDelivery`), managed unsolicited-`Stopped` failure, and delegated `State.Stop` distinct.
   - Consolidate shared `DriverEvent` classification and barrier acknowledgement (`Acknowledge`, `IsHandleLoss`, `IsTelemetry`, `IsInputBarrier`, `IsSetupBarrier`, `IsCommonDrainObservation`) plus one bounded handle interruption helper (`interruptHandle(ctx, handle)` owning `releaseTimeout`) inside `internal/usecase/execution`.
   - Keep `actor` (delegated) and `chatActor` (managed) loops, actor-specific effect/attempt authorization (delegated candidate vs accepted `turnAttempt` vs managed handle-scoped setup/single-slot attempt/steering revisions), post-commit cancellation checks, parent-stop handoff buffering, close ordering, drain replay loops, and worker retirement explicitly with their respective owners.
2. **Stop policy separated from transactional storage (`FND.20`)**:
   - Keep universal activity and cleanup facts with their owning domain models: `chat.State` (`StopPreparing`, `HasStoppableWork`, `NeedsRelease`, `RetainedCleared`) and `domain/execution` (`Attempt.Pending`, `Attempt.HasActiveWork`, `HasRetainedWork`).
   - Keep branch-wide Stop invariants in `internal/domain/branch` over projected `branch.Node` values (no scenario switches in `branch`):
     - `Review`, `Descendants`, `Covers`, `ApplyOperations`
     - `PlanFence(current Scope, alreadyStopping map[string]bool, holdRootQueue bool)` — pure calculation on an already-validated current scope: exclusions, persisted receipt members, newly dispatched members (skipping IDs already `Stopping`), and root queue hold flag.
     - `ClassifyOperation(memberDispositions)` — operation-level `Failed` vs `Completed` settlement once no `Stopping` member remains.
     - `CanReleaseExclusions(memberStatuses)` — true iff no member of that operation remains `Stopping` or `Retained`.
     - `CanClearStartupRetention(fact)` — combines retained-member identity with factual delegated (`!hasRuntime && hasOutcome && !phase.Pending()`) or managed (`retainedCleared`) cleanup evidence.
   - Preserve distinct admission preconditions across **both** transactional entry points while sharing `PlanFence` and one transaction-local fence writer (`writeStopAdmission`):
     - **Interactive Stop (`usecase/execution` via `StopRepository`)**: `StopRepository` provides raw-snapshot / transactional-callback ports (`ReadBranchSnapshot`, `TransactStop`, `FinishStopMember`, `ReconcileOutstandingStops`). `usecase/execution` owns the interactive admission preconditions (review validation, external lifecycle-guard check, `reviewed.Covers(current) && len(current.Members) > 0`, conflict scope) and invokes `branch.PlanFence`, `branch.ClassifyOperation`, `branch.CanReleaseExclusions`, and `branch.CanClearStartupRetention` inside the repository's writer transaction.
     - **Lifecycle Archive/Delete (`repository/lifecycle` -> `repository/execution` via existing `*sql.Tx` `lifecycle.StopStore` seam)**: `repository/lifecycle/archive.go` keeps its caller-owned transaction, root-guard acquisition, and batch confirmation/counting semantics (explicitly retained debt outside RM26), while `repository/execution/lifecycle.go` reuses the shared raw lineage reader, domain activity/retention predicates, `branch.Review`, owner-wide pre-existing Stop check, empty-scope no-op, `branch.PlanFence`, and `writeStopAdmission` on the caller's open `*sql.Tx` without re-entering the writer.
   - Keep checkout-only idle release (`repository/execution/checkout.go`) distinct while reusing domain activity/retention predicates where identical.
3. **Committed managed state and narrow live fault overlay (`FND.28`)**:
   - Update `ManagedRepository` (`usecase/execution/managed_interfaces.go`) so `ReserveChat` returns `ReserveResult{State, Receipt, Replayed, Registered}` (preserving **both** `Replayed` and workspace `Registered` facts) and `ChangeChat` returns `ChangeResult{State, Receipt, Replayed}`.
   - Define the committed `State` return guarantee precisely: on a non-replayed commit, `State` carries the SQL-committed conversation and controls state (`Version`, `Status`, `Delivery`, `Outcome`, `StoppedBy`, `Epoch`, `Controls` including committed `SteeringRevision`, `Capabilities`, `Queue`); on replay, `State` is empty/unused (receipt-only); on a no-op decision, `State` is the writer snapshot without implying a write. `State.Active` for newly admitted/edited corrections is **not** guaranteed to be reloaded after receipt insertion; actors continue using their authoritative `observeChat` writer read before steering preflight and preserve non-state fields of the chosen `Following`/`Record`.
   - Retire duplicate `chat.Receipt.CommittedSteeringRevision` (comparing committed `State.Controls.SteeringRevision` directly instead), remove local `Version.Revision++` prediction in `chatActor.publishCommit`, seed new actor fault coordinates from the committed open state (while keeping the actor's initial `observeChat` read), and return the committed `State` from `commitStatelessCatalog` on applied stateless refreshes (never publishing on discarded probes or failed transactions).
   - Replace `map[string]chat.State` in `ChatSignals` / `usecase/live` / `webmonitor.SessionSource` with a narrow `chat.Fault{ID, Version, Diagnostic}` value and `Fault.Overlay(chat.State) (chat.State, bool)` applying **only** `Status = Failed`, `Blocked = true`, and `Diagnostic` when a chat state is present and matches both `ID` and `Version`. Apply `Overlay` consistently in `usecase/webmonitor` (navigation, detail, SSE digest) and `usecase/execution/chat_commands.go` (command conflict `Current`).
4. **Consolidated relational task ancestry (`FND.30`)**:
   - Keep `internal/repository/taskroot` as the single SQL owner for task ancestry across both downward reads (`NavigationCTE`, `SingleRootCTE`, `ScopedOwnersCTE`, `TaskSessionTreeCTE`) and fast PK-indexed upward traversal (`SessionLineageCTE`, `OwnerLineageCTE`, `SessionRootOriginCTE`).
   - Switch the **three** hot execution/admission writer statements from fleet-wide `task_owners` traversal to PK-indexed `OwnerLineageCTE`: `internal/repository/activity/call.go`, `internal/repository/taskroot/guard.go` (`CheckOwnerGuard`), and `internal/repository/execution/checkout_guard.go` (`checkOwnerCheckout`), preserving `call.go`'s direct-root shortcut, nullable worktree handling, and error precedence. (Infrequent `registration/orchestrator.go` auto-restore and set-based `execution/checkout.go` remain outside this writer-path consolidation.)
   - Reuse `taskroot.SessionLineageCTE` in `internal/repository/activity/write.go`, `taskroot.TaskSessionTreeCTE` in `internal/repository/inspection/task_activity.go`, and `taskroot.SessionRootOriginCTE` in `internal/repository/inspection/webmonitor.go`.
5. **Single authoritative managed Stop attribution (`FND.34`)**:
   - Add **one** nullable column `managed_attempts.stopped_by TEXT` in forward migration `042_managed_stopped_by.sql` (backfilling `'user'` on existing `managed_attempts` rows with `outcome = 'stopped'` so historical managed projections remain unchanged without touching delegated rows or duplicating columns on `managed_events` or `managed_operations`).
   - Add `StoppedBy mo.Option[string]` to `chat.State`, persisted on `managed_attempts` (cleared when a new turn begins, returns, or settles with a non-stopped outcome).
   - Establish one source rule in `usecase/execution`: `stopChat` owns turn attribution (setting `StoppedBy = mo.Some(branch.User)` when settling an unfinished input as `execution.Stopped`); final Stop member attribution stays in `stopManaged`'s post-error, post-action-receipt branch, reading `StoppedBy` from the committed `chat.State` for a matching stopped input and using the Stop requester (`branch.User`) only for an actually stopped non-turn operation (preparing open or standalone action), never copying a prior turn's source into an action or a failed cleanup member.
   - Remove `'user'` inference from `controller/web/commands.go` (mapping `state.StoppedBy.ToPointer()` directly) and `repository/inspection/task_activity.go` (projecting `CASE WHEN m.outcome = 'stopped' THEN i.stopped_by ELSE json_extract(x.payload_json,'$.stopped_by') END` through the existing `managed_attempts` join so only stopped terminal events carry managed attribution).
6. **Distinct evidence-refresh barrier for managed ACP (`FND.37`)**:
   - Add `RefreshEvidence` to `DriverEventKind` for checking committed durable tool evidence without authorizing replay, keeping `RetryInput` exclusively for delegated replay authorization.
   - Managed ACP (`acp/submission/retry.go`) emits `RefreshEvidence` on retry-eligible silent failures without ever arming a timer or replaying; `chat_events.go` commits tool evidence if present and acknowledges `nil` (removing `errRetryDenied`), while rejecting `RetryInput` as `ErrStaleHandle`. Delegated `transitions.go` rejects `RefreshEvidence` as `ErrStaleHandle` and retains `RetryInput` authorization.
7. **Consolidated Pi session identity and `get_state` qualification (`FND.41`)**:
   - Share `resolveSessionID` inside `internal/infra/driver/pi/launch` across delegated `StartProcess` and managed `StartManaged` while preserving their unequal binding timing (`BackendSessionBound` before spawn vs provisional ID on `Extension`).
   - Share `Transport.getState` and common identity/persistence/idle invariants (`nativeState.checkIdle`) inside `internal/infra/driver/pi/submission/get_state.go` across delegated `ConfirmResume`, managed `Transport.idle`, and saved-history qualification while keeping managed-only checks (`!Compacting`, model/provider selection, window reset to 0 on decode failure) and saved-history checks (`Messages > 0`, absolute path, `verifyNativeHeader`) distinct.
8. **Single owner for managed instruction composition (`FND.43`)**:
   - Define one authoritative `ComposeGuidance(frozen, dynamic string) string` function in `internal/usecase/execution`.
   - Keep `ManagedOpen.Guidance` as a plain `string` already composed via `ComposeGuidance` (no split struct needed at open), and add `Frozen string` + `Input.CombinedGuidance() string` (calling `ComposeGuidance(in.Frozen, in.Context)`) on `Input` (leaving delegated `Input.Frozen` empty and `Input.Message(command)` untouched).
   - Remove duplicated `\n\n` concatenation and stored frozen text from `pi/launch/managed_bridge.go` (`Extension.Refresh` writes pre-composed text) and `acp/submission/managed.go` (non-native managed fallback calls `input.CombinedGuidance()`, while native ACP, delegated ACP, and Codex keep their split native channels).

## Components

- **`internal/domain/execution`**: Pure execution state, factual predicates (`Attempt.Pending`, `Attempt.HasActiveWork`, `HasRetainedWork`), and `Settlement.Outcome()`.
- **`internal/domain/branch`**: Pure branch Stop review (`Review`, `Descendants`, `Covers`, `ApplyOperations`), admission calculation (`PlanFence`), operation completion (`ClassifyOperation`), exclusion release (`CanReleaseExclusions`), and startup retention clearing (`CanClearStartupRetention`). Imports only `internal/domain/execution`.
- **`internal/domain/chat`**: Managed conversation `State` (adds `StoppedBy`), stop/release predicates (`StopPreparing`, `HasStoppableWork`, `NeedsRelease`, `RetainedCleared`), narrow `Fault` value with `Overlay`, and cleaned `Receipt` (retires `CommittedSteeringRevision`). Imports `internal/domain/branch` and `internal/domain/execution`.
- **`internal/usecase/execution`**: Owns `ManagedRepository`, `StopRepository`, `ChatSignals`, `DriverEvent` (`RefreshEvidence`), `ComposeGuidance`, `Input.CombinedGuidance`, bounded `interruptHandle`, interactive Stop decision callbacks, and single managed `StoppedBy` rule. Implements `fleet.Execution`, `workbench.Execution`, `lifecycle.Execution`, `mcp.Sessions`, and `webmonitor.RefreshCapability`.
- **`internal/usecase/workbench`**: Binds Stop token digests and routes Web commands to `fleet.Service` and `execution.Service`.
- **`internal/usecase/fleet`**: Thin branch-Stop fan-out coordinator delegating preview/fence/restore/member interruption to `usecase/execution`.
- **`internal/usecase/lifecycle`**: Orchestrates archive/delete admission (via `repository/lifecycle`) and parallel member release (via `usecase/execution`), called directly from `controller/web`.
- **`internal/usecase/live`**: Owns in-memory `map[string]chat.Fault`, implementing `execution.ChatSignals` and `webmonitor.SessionSource`.
- **`internal/usecase/webmonitor`**: Reads durable views via `SessionQueryRepository`, checks refresh capability via `RefreshCapability`, overlays `chat.Fault.Overlay` from `SessionSource` on task navigation, detail, and SSE digests without masking controls or Stop state.
- **`internal/repository/taskroot`**: Single SQL owner for downward (`NavigationCTE`, `SingleRootCTE`, `ScopedOwnersCTE`, `TaskSessionTreeCTE`) and upward (`SessionLineageCTE`, `OwnerLineageCTE`, `SessionRootOriginCTE`) task ancestry CTEs, plus PK-indexed `CheckOwnerGuard`.
- **`internal/repository/activity`**: Uses `taskroot.SessionLineageCTE` (`write.go`) and `taskroot.OwnerLineageCTE` (`call.go`).
- **`internal/repository/execution`**: Implements `execution.ManagedRepository`, `execution.StopRepository`, and `lifecycle.StopStore`; returns committed `ReserveResult`/`ChangeResult`, persists/reads `managed_attempts.stopped_by`, switches `checkOwnerCheckout` to `taskroot.OwnerLineageCTE`, executes Stop transactional callbacks, and shares raw lineage/fence persistence with transaction-local `lifecycle.go`.
- **`internal/repository/lifecycle`**: Retains archive/delete batch admission transaction (`archive.go`) calling `lifecycle.StopStore` on its open `*sql.Tx`.
- **`internal/repository/inspection`**: Implements `webmonitor.SessionQueryRepository`, scans persisted `managed_attempts.stopped_by`, projects managed timeline `stopped_by` via the existing attempt join, and consumes `taskroot.TaskSessionTreeCTE` and `taskroot.SessionRootOriginCTE`.
- **`internal/controller/web`**: Decodes and matches Stop tokens, calls `workbench`, `lifecycle`, and `webmonitor`, and maps persisted `chat.State.StoppedBy` directly into `WebChat.StoppedBy`.
- **`internal/infra/driver/acp`**: Emits `RefreshEvidence` in managed retry consultation and calls `input.CombinedGuidance()` for non-native managed fallback.
- **`internal/infra/driver/pi`**: Shares `resolveSessionID` in `launch`, removes instruction concatenation from `Extension.Refresh`, and consolidates `Transport.getState` + `checkIdle` in `submission/get_state.go`.

## Component diagram

### Runtime Call Flow (Consumer -> Provider Direction)

Solid arrows below represent **runtime calls across consumer-owned interfaces** (where Go compile-time imports invert from implementer -> consumer for strict `ifaceguard` assertions). Dashed arrows represent **direct Go imports** (domain value/rule packages and repository-internal SQL packages without interfaces).

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    subgraph controller["Controller Layer"]
        webctrl["`**controller/web**
        HTTP & SSE, token decode
        Maps persisted StoppedBy`"]
    end

    subgraph usecases["Usecase Layer"]
        workbench["`**usecase/workbench**
        Command & digest binding`"]
        fleet["`**usecase/fleet**
        Branch Stop fan-out`"]
        lifecycleuc["`**usecase/lifecycle**
        Archive & delete flow`"]
        execuc["`**usecase/execution**
        Actors, Stop callbacks,
        ComposeGuidance`"]
        monuc["`**usecase/webmonitor**
        Task views & Fault.Overlay`"]
        liveuc["`**usecase/live**
        chat.Fault registry & wakes`"]
    end

    subgraph domain["Domain Layer (Direct Imports)"]
        dchat["`**domain/chat**
        State, StoppedBy, Fault`"]
        dbranch["`**domain/branch**
        Stop review, PlanFence, release`"]
        dexec["`**domain/execution**
        Attempt, Settlement, retention`"]
    end

    subgraph adapters["Repository & Driver Layer"]
        repolc["`**repository/lifecycle**
        Archive/delete tx seam`"]
        repoexec["`**repository/execution**
        Managed & Stop tx persistence
        checkOwnerCheckout`"]
        repoinsp["`**repository/inspection**
        SessionQueryRepository
        & persisted stopped_by`"]
        repoact["`**repository/activity**
        Lineage writes & call effects`"]
        taskroot["`**repository/taskroot**
        Upward & downward ancestry CTEs
        CheckOwnerGuard`"]
        drivers["`**infra/driver/{pi,acp,codex}**
        RefreshEvidence, Pi ID/idle,
        native guidance delivery`"]
    end

    webctrl --> workbench
    webctrl --> lifecycleuc
    webctrl --> monuc
    workbench --> fleet
    workbench --> execuc
    fleet --> execuc
    lifecycleuc --> repolc
    lifecycleuc --> execuc
    monuc --> repoinsp
    monuc --> liveuc
    monuc --> execuc
    execuc --> liveuc
    execuc --> repoexec
    execuc --> drivers
    repolc --> repoexec

    repoexec -.-> repoact
    repoexec -.-> taskroot
    repoact -.-> taskroot
    repoinsp -.-> taskroot
    execuc -.-> dchat
    execuc -.-> dbranch
    execuc -.-> dexec
    dchat -.-> dbranch
    dchat -.-> dexec
    dbranch -.-> dexec
```

### Compile-Time Package Dependency Direction (Verified Acyclic Edges)

- New direct edges: `domain/branch -> domain/execution` and `repository/activity -> repository/taskroot` (verified acyclic across the full internal dependency graph).
- Consumer-owned interface assertions (`implementer -> consumer`):
  - `usecase/execution` asserts `fleet.Execution`, `workbench.Execution`, `lifecycle.Execution`, `mcp.Sessions`, and `webmonitor.RefreshCapability`.
  - `usecase/live` asserts `execution.ChatSignals` and `webmonitor.SessionSource`.
  - `repository/execution` asserts `execution.ManagedRepository`, `execution.StopRepository`, and `lifecycle.StopStore`.
  - `repository/inspection` asserts `webmonitor.SessionQueryRepository`.
  - `infra/driver/{pi,acp,codex}` assert driver interfaces owned by `usecase/execution`.

## Overengineering and Overspecification Considerations

- **Complexity**:
  - Keeping `actor` and `chatActor` loops, actor-specific effect/attempt authorizations, close ordering, and drain replay separate while sharing only factual domain predicates, event kinds, and bounded `interruptHandle` avoids artificial wrappers and prevents blurring distinct invariants.
  - Keeping `ManagedOpen.Guidance` as a plain pre-composed `string` avoids an unnecessary split open contract while `Input.Frozen` + `Input.CombinedGuidance()` covers split vs combined prompt delivery cleanly.
  - Using one single `managed_attempts.stopped_by` column (and reusing the existing `managed_attempts` join in `task_activity.go`) avoids redundant columns on `managed_events` and speculative columns on `managed_operations`.
  - Preserving `repository/lifecycle`'s transaction-local `*sql.Tx` seam via `lifecycle.StopStore` avoids rewriting out-of-scope archive batch orchestration or risking single-writer SQLite deadlocks.
  - Replacing `map[string]chat.State` with 3-field `chat.Fault` and retiring `Receipt.CommittedSteeringRevision` removes duplicate state rather than adding layers.
  - Dropping `FND.31` avoids modifying already-aligned queue code.
- **Overall assessment**: Every structural change directly resolves a verified defect, boundary leak, query-plan scan, or duplication (`DEC.01`–`DEC.09`) with net simplification across contracts and storage.
- **Specification boundary**:
  - Architecture fixes package ownership, consumer interface boundaries, dependency direction, domain models, and migration/data-preservation invariants.
  - Exact Go helper signatures, SQL CTE text, file layout within packages, and step-by-step commit order belong to the transition plan and implementation.

## Folder structure

No new top-level layers or catch-all packages are introduced. All changes stay inside existing packages:

```txt
- internal/domain/
  - execution/ - factual HasRetainedWork and Settlement.Outcome() alongside existing Attempt.Pending/HasActiveWork
  - branch/    - pure Stop review, ApplyOperations, PlanFence, ClassifyOperation, CanReleaseExclusions, CanClearStartupRetention
  - chat/      - StoppedBy field, narrow Fault overlay type, managed stop/release predicates, Receipt cleanup
- internal/usecase/
  - execution/ - RefreshEvidence event, ComposeGuidance, Input.CombinedGuidance, bounded interruptHandle, interactive Stop callbacks, single StoppedBy rule, committed-state adoption
  - live/      - chat.Fault storage and broadcast
  - webmonitor/ - narrow Fault.Overlay application
- internal/repository/
  - sqlite/migrations/ - 042_managed_stopped_by.sql forward migration adding managed_attempts.stopped_by with historical backfill
  - taskroot/  - consolidated downward & upward ancestry CTEs and PK-indexed CheckOwnerGuard
  - activity/  - upward lineage consumers (write.go, call.go)
  - execution/ - ReserveResult/ChangeResult returning committed chat.State, Stop transactional callbacks, shared transaction-local lifecycle helpers, PK-indexed checkOwnerCheckout, managed_attempts.stopped_by read/write
  - inspection/ - persisted managed_attempts.stopped_by projection and taskroot CTE consumers
- internal/controller/web/ - direct StoppedBy mapping
- internal/infra/driver/
  - acp/submission/ - RefreshEvidence barrier and Input.CombinedGuidance() fallback
  - pi/launch/      - shared resolveSessionID and composition-free Extension.Refresh
  - pi/submission/  - shared Transport.getState and checkIdle qualification helpers
```

## Data Models

- **`chat.State` (`internal/domain/chat`)**: Adds `StoppedBy mo.Option[string]`, set only when `Outcome == Some(execution.Stopped)` and cleared whenever a new turn begins, returns, or settles with another outcome.
- **`chat.Fault` (`internal/domain/chat`)**: Immutable value object (`ID`, `Version`, `Diagnostic`) representing live unpersisted fault facts only.
- **`chat.Receipt` (`internal/domain/chat`)**: Retires duplicate `CommittedSteeringRevision`; retains `InitialTitle` and all wire receipt fields.
- **`ReserveResult` / `ChangeResult` (`internal/usecase/execution`)**: Execution-owned return values pairing committed conversation/controls `State chat.State` and `Receipt chat.Receipt` with explicit `Replayed bool` (and `Registered bool` on `ReserveResult`).
- **SQLite schema (`042_managed_stopped_by.sql`)**:
  - `managed_attempts.stopped_by TEXT` (nullable; backfilled `'user'` where `outcome = 'stopped'`).

## Programming Interfaces

- **`ManagedRepository` (`internal/usecase/execution/managed_interfaces.go`)**:
  - `ReserveChat(...) (ReserveResult, error)` — preserves committed `State`, `Receipt`, `Replayed`, and `Registered`.
  - `ChangeChat(...) (ChangeResult, error)` — preserves committed `State`, `Receipt`, and `Replayed`.
  - Provider: `internal/repository/execution`.
- **`StopRepository` (`internal/usecase/execution/interfaces.go`)**:
  - Shifts interactive Stop storage to raw-snapshot / transactional-callback methods (`ReadBranchSnapshot`, `TransactStop`, `FinishStopMember`, `ReconcileOutstandingStops`), keeping `Fenced`, `ReserveLaunch`, and `ForgetLaunch`.
  - Provider: `internal/repository/execution`.
- **`lifecycle.StopStore` (`internal/repository/lifecycle/service.go`)**:
  - Retains its transaction-local `*sql.Tx` seam (`InspectLifecycleWork`, `FenceLifecycleWork`), implemented by `internal/repository/execution/lifecycle.go` using shared lineage readers, domain rules, `branch.PlanFence`, and transaction-local `writeStopAdmission`.
- **`ChatSignals` (`internal/usecase/execution/managed_interfaces.go`) & `SessionSource` (`internal/usecase/webmonitor/interfaces.go`)**:
  - Publish and read `chat.Fault` / `map[string]chat.Fault` on existing consumer ports without introducing a parallel fault-reader interface.
  - Provider: `internal/usecase/live`.
- **`DriverEvent` / `ManagedOpen` / `Input` (`internal/usecase/execution/`)**:
  - Adds `RefreshEvidence`; keeps `ManagedOpen.Guidance string` (already composed via `ComposeGuidance`); adds `Input.Frozen string` and `Input.CombinedGuidance() string`.
  - Providers/consumers: `internal/infra/driver/{pi,acp,codex}`.

## Contracts

- **Operator HTTP / OpenAPI / SSE (`api/operator/main.tsp`)**: Wire schema unchanged. `WebChat.stopped_by`, `WebTaskEvent.stopped_by`, Stop scope/receipt payloads, workspace registration invalidation events, conflict responses, and SSE event framing preserve existing formats, with the two documented committed-state corrections in `FND.28` (non-masking live fault overlay and committed revision returned by applied stateless model refresh).
- **MCP Tool Contract (`docs/mcp-contract.md`)**: Strictly unchanged.
- **Driver Wire Protocols (Pi RPC, ACP JSON-RPC, Codex app-server)**: Strictly unchanged.

## Key Behavior

- **Atomic Stop revalidation**: Scope loading, guard checks, validation, root queue hold, exclusion installation, and member insertion remain inside one serialized SQLite immediate transaction for both interactive Stop (`TransactStop`) and archive/delete (`FenceLifecycleWork`), each enforcing its own admission preconditions (`Covers` + non-empty + external guard vs self-acquired guard + owner-wide pre-existing Stop check + empty no-op).
- **Creation replay and registration semantics**: Replaying an already-admitted `ReserveChat` intent returns `Replayed: true` with the original receipt and empty `State`, without installing a second actor or firing workspace registration; fresh registration/promotion returns `Registered: true` so workspace SSE invalidation fires identically.
- **Committed state projection boundary**: `ChangeResult.State` provides committed conversation and controls fields (`Version`, `Status`, `Delivery`, `Outcome`, `StoppedBy`, `Epoch`, `Controls`, `Queue`) without promising a post-receipt reloaded correction head (`State.Active`); actors still perform their authoritative `observeChat` writer read before steering preflight.
- **Overlap and retention semantics**: `FinishStopMember` updates matching `stopping` rows by `(id, attempt, epoch)` and clears `retained=0` across retries when `!result.Retained` without altering earlier failed dispositions; exclusions are released only per operation when no member of that operation remains `stopping` or `retained`.
- **Managed replay prohibition**: `RefreshEvidence` is ordered after buffered output deltas, attempt-fenced, and commits tool-effect evidence when present, without ever scheduling a retry timer or granting replay. `RetryInput` is strictly rejected in managed mode (`ErrStaleHandle`).
- **Fault overlay isolation**: `chat.Fault.Overlay` matches only when a persisted `chat.State` is present and matches both `ID` and `Version`, overlaying only `Status = Failed`, `Blocked = true`, and `Diagnostic`.
- **Stop attribution precedence**: Natural terminal settlement (`Completed` or `Failed`) keeps `StoppedBy = None`; only a winning `Stopped` outcome persists `managed_attempts.stopped_by`. Final Stop member attribution runs post-error and post-action-receipt in `stopManaged`, taking committed `state.StoppedBy` for a matching stopped input and `branch.User` only for an actually stopped non-turn operation. Timeline projection emits managed `stopped_by` via the existing `managed_attempts` join strictly when `m.outcome = 'stopped'`.

## Configuration

No configuration schema or operator-facing configuration changes are required. Frozen orchestrator instruction resolution in `internal/config` remains unchanged.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

- **Hot writer-path ancestry elimination (`FND.30`)**: Switching the three hot execution/admission writer statements (`activity/call.go`, `taskroot/guard.go`, and `execution/checkout_guard.go`) from `task_owners` to PK-indexed upward `OwnerLineageCTE` eliminates `CO-ROUTINE owners` / `SCAN root` / `SCAN owners` fleet traversals on those statements (reducing work from $O(\text{total registrations})$ to $O(\text{nesting depth})$). Infrequent `registration/orchestrator.go` auto-restore and set-based `execution/checkout.go` remain outside this optimization boundary.
- **Query-plan verification**: `EXPLAIN QUERY PLAN` integration tests on the pinned SQLite driver (`modernc.org/sqlite`) will run on the writer connection (with temporary guard tables initialized) and verify base-table key seeding, PK-indexed recursive parent steps, and absence of materialized fleet scans (`CO-ROUTINE owners` / `SCAN root` / `SCAN owners`) across execution activity, call activity, owner guard, and checkout guard statements, alongside retaining existing scoped read-plan checks.
- **Test wall time**: `task check` duration must remain within the project baseline budget (<=10% growth).

### Security

No new trust boundaries are introduced. Subfleet remains a local single-owner daemon; Antigravity authentication isolation (`AGENTS.md`) and MCP bridge nonce/proof boundaries remain untouched.

### Reliability and Observability

- Eliminating local revision prediction and whole-state fault replacement prevents silent UI/SSE projection desynchronization when a storage fault coincides with Stop or stateless catalog refresh.
- Structured logging attributes and error chains in logs, durable storage, and raw Operator API diagnostics remain preserved.

## Evolution, Compatibility, and Transition

- **External compatibility**: Preserved across HTTP/OpenAPI/SSE, MCP, CLI, and driver wire protocols, with the two explicitly scoped committed-state corrections in `FND.28`.
- **Internal contracts**: Modified directly together with all in-scope consumers, mocks, and tests; no temporary adapters or compatibility shims retained.
- **Database evolution**: Forward Goose migration `042_managed_stopped_by.sql` upgrades existing SQLite databases in place without losing any existing session, conversation, history, work stage, or Stop data, backfilling `managed_attempts.stopped_by = 'user'` where `outcome = 'stopped'` so historical managed projections remain identical without touching delegated rows.

## Architectural Decisions

- **DEC.01 (Drop `FND.31`)**: Audited current code confirms `Claim(true)` already delegates directly to `CanResume()` and `settlementChange` calls `Claim(false)` without redundant Stop rechecks. Leaving already-aligned queue code untouched avoids needless churn.
- **DEC.02 (Factual shared primitives without artificial wrappers for `FND.18`)**: Share only genuinely universal domain predicates/terminal classification, `DriverEvent` classifications, and bounded `interruptHandle` while keeping `actor` and `chatActor` loops, actor-specific effect authorizations, close ordering, and drain replay loops with their own owners.
- **DEC.03 (Shared `PlanFence` with distinct admission preconditions for `FND.20`)**: Separate interactive Stop preconditions (`usecase/execution` via `StopRepository`) from archive/delete preconditions (`repository/lifecycle` -> `repository/execution/lifecycle.go` on caller's `*sql.Tx`), sharing pure `domain/branch` fence planning/settlement/release rules and one transaction-local fence writer (`writeStopAdmission`).
- **DEC.04 (`domain/branch` depends only on `domain/execution`)**: `domain/chat` already imports `domain/branch`. Placing managed chat stop predicates on `chat.State` and projecting into existing `branch.Node` values preserves acyclic domain dependencies cleanly.
- **DEC.05 (Committed `ReserveResult`/`ChangeResult` + narrow `chat.Fault` for `FND.28`)**: Preserve both `Replayed` and `Registered` on creation, define the exact conversation/controls commitment guarantee (excluding post-receipt correction-head reload), retire `Receipt.CommittedSteeringRevision`, and store only `{ID, Version, Diagnostic}` in `chat.Fault`.
- **DEC.06 (PK-indexed upward `OwnerLineageCTE` on the three hot writer statements for `FND.30`)**: Consolidate downward and upward ancestry CTEs in `taskroot` and switch `activity/call.go`, `taskroot/guard.go`, and `execution/checkout_guard.go` off fleet-wide `task_owners` traversal.
- **DEC.07 (Single authoritative `managed_attempts.stopped_by` column for `FND.34`)**: Persist winning managed turn attribution once on `managed_attempts`, assign final Stop member attribution post-error/post-action in `stopManaged`, and project timeline attribution through the existing `managed_attempts` join strictly when `m.outcome = 'stopped'`.
- **DEC.08 (Dedicated `RefreshEvidence` event for `FND.37`)**: Separating evidence refresh from `RetryInput` eliminates the inverted-meaning `errRetryDenied` protocol hack while keeping managed evidence checks attempt-fenced, ordered after output deltas, and strictly non-replaying.
- **DEC.09 (Single `ComposeGuidance` helper owned by `usecase/execution` for `FND.43`)**: Pass pre-composed `ManagedOpen.Guidance string` at open and expose `Input.CombinedGuidance()` (from `Input.Frozen` + `Input.Context`) for managed prompt delivery, keeping native split channels in ACP and Codex untouched.

## Architecture Risks

- **RSK.01 (HIGH)**: Subtle behavior drift in managed/delegated Stop or drain races during `FND.18` / `FND.20` extraction. **Mitigation**: Keep actor loops, active-attempt authorization, and drain ordering explicit; preserve all existing unit/integration/E2E assertions; run `task check` + `task check-race` plus independent behavioral review.
- **RSK.02 (MEDIUM)**: Query-plan regression in SQLite (`modernc.org/sqlite`) when consolidating ancestry CTEs (`FND.30`). **Mitigation**: Run `EXPLAIN QUERY PLAN` integration tests on the writer connection verifying base-table key seeding, PK `SEARCH` steps, and absence of materialized fleet scans (`CO-ROUTINE owners` / `SCAN root` / `SCAN owners`).
- **RSK.03 (MEDIUM)**: Existing database upgrade regression on `042_managed_stopped_by.sql` (`FND.34`). **Mitigation**: Add migration integration tests upgrading a pre-`042` populated database covering stopped, completed, failed, returned, child-only, and delegated rows.
- **RSK.04 (LOW)**: Missed `exhaustruct_v5` or `ifaceguard` rule on updated interfaces and struct literals (`chat.Fault`, `ReserveResult`, `ChangeResult`, `StopRepository`). **Mitigation**: Run `task lint` (`ifaceguard` and `golangci-lint` with and without `integration` tag) after each implementation slice.

## Trade-off/technical debt

- **Pros**: Clear Clean Architecture boundaries across execution, Stop, storage, and drivers; eliminates live-fault projection masking, stale stateless refresh revision, three fleet-wide SQL scans on hot writer statements, inverted retry-barrier semantics, and duplicated Pi/instruction logic; retires redundant `Receipt.CommittedSteeringRevision`.
- **Cons**: Internal repository, signal, and driver interfaces change across multiple packages, requiring coordinated updates to generated mocks and tests.
- **Accepted limits**:
  - Archive/delete batch confirmation, work counting, and root-guard orchestration remain in `repository/lifecycle/archive.go` behind its transaction-local `*sql.Tx` seam (`lifecycle.StopStore`), reusing domain Stop predicates, `branch.PlanFence`, and the shared fence writer without expanding RM26 into a full lifecycle repository redesign.
  - Infrequent `registration/orchestrator.go` auto-restore and set-based `execution/checkout.go` queries retain `task_owners` outside `FND.30`'s hot writer-path scope.
  - `domain/chat/correction.go`'s `FinalizeDelivery` stays distinct from `domain/execution/turn.go`'s `State.Stop` because stopping an unacknowledged `Dispatching` turn has intentionally different managed (`Uncertain`) vs delegated (`Canceled` + uncertain failure) semantics.
  - Delegated Pi `ConfirmResume` does not add managed-only `Compacting` or model/provider predicates, preserving existing delegated resume behavior.
  - `internal/repository/execution/checkout.go` keeps its checkout-specific idle-release condition distinct from Stop active-work eligibility while sharing domain predicates.

## Assumptions

- Existing persisted managed chats store matching frozen instructions in `managed_conversations.settings` and `prepared` snapshots (`PrepareManaged` copies `settings.Choice.Instructions`). Verified in current write paths; representative saved-launch byte equivalence (empty frozen instructions, native/fallback ACP resume, Pi refresh) will be covered during implementation.
- Historical managed `outcome = 'stopped'` attempts currently display `user` across chat and timeline projections; the migration backfill preserves that presentation without modifying delegated rows or inventing provenance for unknown delegated stops.

## Open Questions

No blocking open questions remain. Both observable committed-state corrections in `FND.28` are explicitly scoped above; all other external behaviors and existing SQLite session data are preserved.

## Standards Deviations

No deviations from `docs/guidelines/go-backend.md`, `docs/guidelines/go-testing.md`, or Clean Architecture dependency direction rules.

## References

- [proposal.md](proposal.md)
- [launch-controls solution.md](../web-workbench-launch-controls-and-workflow-descriptions/solution.md)
- [docs/arch.md](../../../arch.md)
- [docs/guidelines/go-backend.md](../../../guidelines/go-backend.md)
- [docs/guidelines/go-testing.md](../../../guidelines/go-testing.md)
- [docs/mcp-contract.md](../../../mcp-contract.md)
- [api/operator/main.tsp](../../../../api/operator/main.tsp)
