# Architecture: Post-RM12 Managed Execution, Stop, and Driver Lifecycle Refactoring (RM26)

## Architectural Goals and Constraints

- Consolidate internal boundaries across execution lifecycle management, branch Stop and archive/delete admission policy, live fault projection, task ancestry queries, Stop attribution, ACP retry/evidence barriers, Pi identity/idle qualification, and managed instruction composition while preserving external APIs, wire protocols, and existing SQLite session data.
- Source scope: [proposal.md](proposal.md), expanded by explicit follow-up approval (`Q3-O1`) to close the remaining architectural and operational gaps identified during verification:
  - `FND.31` (queue availability and claim alignment) is **already resolved** in current code (`domain/chat/controls.go` routes `Claim(true)` through `CanResume()`, and `usecase/execution/chat_events.go` calls `Claim(false)` directly without redundant Stop rechecks) and is excluded from code changes.
  - `FND.30` and `FND.41` are **partially resolved / shifted** and now include closing the `registration/orchestrator.go` external-MCP `task_owners` scan and sharing Pi's `!isCompacting` idle check across delegated `ConfirmResume`.
  - `FND.20` now covers separating **both** interactive Stop policy (`usecase/execution`) and batch archive/delete admission policy (`usecase/lifecycle`) from SQLite transactional storage.
  - `FND.18`, `FND.28`, `FND.34`, `FND.37`, and `FND.43` remain **active**.
- **Explicit observable corrections** (all other external APIs, wire protocols, and runtime behaviors remain preserved):
  1. (`FND.28`) Same-version live fault projection overlays only fault-owned facts (`Status = Failed`, `Blocked = true`, `Diagnostic`), so independently persisted queue holds, controls, and Stop exclusions remain visible instead of being masked by an older fault snapshot.
  2. (`FND.28`) Applied stateless model refresh (`POST /api/v1/web/tasks/{id}/models/refresh`) returns the SQL-committed `chat.State` (with the incremented revision committed by `ChangeChat`) instead of the pre-increment snapshot captured inside the writer callback, matching [launch-controls solution.md](../web-workbench-launch-controls-and-workflow-descriptions/solution.md).
  3. (`FND.41`) Delegated Pi cold resume (`ConfirmResume`) now rejects a session that reports `isCompacting: true` from `get_state` alongside `isStreaming` and queued pending work, sharing the same quiescence rule as managed Pi while keeping managed-only model/provider selection checks separate.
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
   - Consolidate package-local `DriverEvent` classification and barrier acknowledgement (`acknowledge`, `isHandleLoss`, `isTelemetry`, `isInputBarrier`, `isSetupBarrier`, `isCommonDrainObservation`) plus one bounded handle interruption helper (`interruptHandle(ctx, handle)` owning `releaseTimeout`) inside `internal/usecase/execution`.
   - Keep `actor` (delegated) and `chatActor` (managed) loops, actor-specific effect/attempt authorization, post-commit cancellation checks, parent-stop handoff buffering, close ordering, drain replay loops, and worker retirement with their respective owners.
2. **Stop and lifecycle admission policy separated from transactional storage (`FND.20`)**:
   - Keep universal activity and cleanup facts with their owning domain models: `chat.State` (`StopPreparing`, `HasStoppableWork`, `NeedsRelease`, `RetainedCleared`, `HoldForStop`) and `domain/execution` (`Attempt.Pending`, `Attempt.HasActiveWork`, `HasRetainedWork`).
   - Keep branch-wide Stop invariants and shared lineage facts in `internal/domain/branch`:
     - `LineageFact` (raw persisted node identity, status, phase, runtime, and retained-stop flags, shared cleanly across execution Stop and lifecycle admission without duplicate structs).
     - `Review`, `Descendants`, `Covers`, `(*Scope).ApplyOperations`.
     - `PlanFence(current Scope, alreadyStopping map[string]bool, holdRootQueue bool)` — pure calculation on an already-validated current scope: exclusions, persisted receipt members, newly dispatched members (skipping IDs already `Stopping`), and root queue hold flag.
     - `ClassifyOperation(memberDispositions)`, `CanReleaseExclusions(memberStatuses)`, and `CanClearStartupRetention(...)`.
   - Separate policy from transactional SQLite storage across **both** entry points using transactional decision callbacks (without re-entering the serialized SQLite writer):
     - **Interactive Stop (`usecase/execution` via `StopRepository`)**: `StopRepository` provides raw-snapshot / transactional-callback ports (`ReadBranchSnapshot`, `TransactStop`, `FinishStopMember`, `ReconcileOutstandingStops`). `usecase/execution` owns interactive preconditions (review validation, external lifecycle-guard check, `reviewed.Covers(current) && len(current.Members) > 0`, conflict scope) and invokes `branch.PlanFence`, `chat.State.HoldForStop`, `branch.ClassifyOperation`, `branch.CanReleaseExclusions`, and `branch.CanClearStartupRetention` inside the repository's writer transaction.
     - **Lifecycle Archive/Delete, Auto-Archive & Summary (`usecase/lifecycle` via `lifecycle.Store` -> `repository/lifecycle` -> `repository/execution` `*sql.Tx` seam)**:
       - `usecase/lifecycle` owns all lifecycle admission, finalization eligibility, confirmation, filtering, and work-classification policy (`classifyRootWork`, `decideAdmission`, `decideFinalizeArchive`, `decideFinalizeDelete`, `ReadSummary`):
         - Admission: scoped archived group filtering and `archivescope.Fingerprint` validation, empty-only project-deletion consent, applicable project/root guard checks, per-root active-work counting (`RunningChats`, `ActiveSubagents`, `ExternalActiveSessions`), `stop_active` confirmation (`ActiveWorkError`), owner-wide pre-existing stopping rejection (evaluated after confirmation, before empty-scope skip), and decided `branch.PlanFence` + `chat.State.HoldForStop()` values.
         - Finalization: for `FinalizeArchive`, checks `NeedsRelease` on surviving non-archived roots; for `FinalizeDelete`, rejects newly visible project history when deleting a project registry (before drain checks), otherwise narrows `admitted.IDs` against current archive state and `projectgroup.Filter.Matches` (never widening and never re-running fingerprint equality), and checks `NeedsRelease` only on surviving eligible roots.
         - Auto-archive: missing or no-longer-inactive candidates exit before mutations; guarded busy/fenced rejections return through `s.db.Transact` so rollback errors remain visible, and `usecase/lifecycle` interprets a clean (non-joined) `ActiveWorkError` / `branch.ErrFenced` as a skip only after the store transaction returns.
       - `repository/lifecycle` owns only SQLite transactions, raw root/group/guard reads, atomic guard installation (`taskroot.Guard`, `guardProjectDeletion`), fence persistence delegation, archive/delete/restore SQL writes, releasing **all** original admitted guards (including skipped IDs), and read-only project summary snapshot reads.
       - `repository/execution/lifecycle.go` (`lifecycle.StopStore`) narrows to two pure transaction-local `*sql.Tx` persistence helpers: `ReadLifecycleRoot` (loads raw `chat.State`, `branch.Generation`, `[]branch.LineageFact`, and `OwnerStopping bool`) and `WriteLifecycleFence` (allocates intent UUID and persists the already-decided `branch.FencePlan` and `prev`/`next` `chat.State` inside `changeTx` via `writeStopAdmission`).
   - Keep checkout-only idle release (`repository/execution/checkout.go`) distinct while reusing domain activity/retention predicates where identical.
3. **Committed managed state and narrow live fault overlay (`FND.28`)**:
   - Update `ManagedRepository` (`usecase/execution/managed_interfaces.go`) so `ReserveChat` returns `ReserveResult{State, Receipt, Replayed, Registered}` (preserving both `Replayed` and workspace `Registered` facts) and `ChangeChat` returns `ChangeResult{State, Receipt, Replayed}`.
   - Define the committed `State` return guarantee precisely: on a non-replayed commit, `State` carries the SQL-committed conversation and controls state (`Version`, `Status`, `Delivery`, `Outcome`, `StoppedBy`, `Epoch`, `Controls` including committed `SteeringRevision`, `Capabilities`, `Queue`); on replay, `State` is empty/unused (receipt-only); on a no-op decision, `State` is the writer snapshot without implying a write. `State.Active` for newly admitted/edited corrections is not guaranteed to be reloaded after receipt insertion; actors continue using their authoritative `observeChat` writer read before steering preflight and preserve non-state fields of the chosen `Following`/`Record`.
   - Retire duplicate `chat.Receipt.CommittedSteeringRevision`, remove local `Version.Revision++` prediction in `chatActor.publishCommit`, seed new actor fault coordinates from the committed open state (while keeping the actor's initial `observeChat` read), and return the committed `State` from `commitStatelessCatalog` on applied stateless refreshes.
   - Replace `map[string]chat.State` in `ChatSignals` / `usecase/live` / `webmonitor.SessionSource` with `chat.Fault{ID, Version, Diagnostic}` and `Fault.Overlay(chat.State) (chat.State, bool)` applying only `Status = Failed`, `Blocked = true`, and `Diagnostic` when a chat state is present and matches both `ID` and `Version`.
4. **Consolidated relational task ancestry (`FND.30`)**:
   - Keep `internal/repository/taskroot` as the single SQL owner for task ancestry across both downward reads (`NavigationCTE`, `SingleRootCTE`, `ScopedOwnersCTE`, `TaskSessionTreeCTE`) and fast PK-indexed upward traversal (`SessionLineageCTE`, `OwnerLineageCTE`, `SessionRootOriginCTE`).
   - Switch all **four** single-owner hot statements from fleet-wide `task_owners` traversal to PK-indexed `OwnerLineageCTE`:
     1. `internal/repository/activity/call.go` (`Call`, preserving direct-root shortcut),
     2. `internal/repository/taskroot/guard.go` (`CheckOwnerGuard`),
     3. `internal/repository/execution/checkout_guard.go` (`checkOwnerCheckout`),
     4. `internal/repository/registration/orchestrator.go` (`VerifyRegistration`, which runs on every external MCP authentication check as well as archived-root auto-restore, preserving exact outer-join semantics for managed roots and unauthenticated/missing verifiers).
   - Keep set-based `internal/repository/execution/checkout.go` outside single-owner upward traversal (runs only on manual checkout inspection/removal for a set of matched paths).
   - Reuse `taskroot.SessionLineageCTE` in `internal/repository/activity/write.go`, `taskroot.TaskSessionTreeCTE` in `internal/repository/inspection/task_activity.go`, and `taskroot.SessionRootOriginCTE` in `internal/repository/inspection/webmonitor.go`.
5. **Single authoritative managed Stop attribution (`FND.34`)**:
   - Add one nullable column `managed_attempts.stopped_by TEXT` in forward migration `042_managed_stopped_by.sql` (backfilling `'user'` on existing `managed_attempts` rows with `outcome = 'stopped'` without touching delegated rows or duplicating columns on `managed_events` or `managed_operations`).
   - Add `StoppedBy mo.Option[string]` to `chat.State`, persisted on `managed_attempts` (cleared when a new turn begins, returns, or settles with a non-stopped outcome).
   - Establish one source rule in `usecase/execution`: `stopChat` owns turn attribution (`StoppedBy = mo.Some(branch.User)` on winning `execution.Stopped`); final Stop member attribution runs post-error and post-action-receipt in `stopManaged`, propagating committed `state.StoppedBy` only for a matching stopped turn (`n.Action == "" && !n.Preparing && state.Outcome == Stopped`) and attributing handle-only / no-turn-outcome fallbacks, preparing opens, and stopped standalone actions to `branch.User`.
   - Remove `'user'` inference from `controller/web/commands.go` and `repository/inspection/task_activity.go` (projecting `CASE WHEN m.outcome = 'stopped' THEN i.stopped_by ELSE json_extract(x.payload_json,'$.stopped_by') END` via the existing `managed_attempts` join).
6. **Distinct evidence-refresh barrier for managed ACP (`FND.37`)**:
   - Add `RefreshEvidence` to `DriverEventKind` for checking committed durable tool evidence without authorizing replay, keeping `RetryInput` exclusively for delegated replay authorization.
   - Managed ACP (`acp/submission/retry.go`) emits `RefreshEvidence` on retry-eligible silent failures without ever arming a timer or replaying; `chat_events.go` commits tool evidence if present and acknowledges `nil` (removing `errRetryDenied`), while rejecting `RetryInput` as `ErrStaleHandle`. Delegated `transitions.go` rejects `RefreshEvidence` as `ErrStaleHandle` and retains `RetryInput` authorization.
7. **Consolidated Pi session identity and `get_state` qualification (`FND.41`)**:
   - Share `resolveSessionID` inside `internal/infra/driver/pi/launch` across delegated `StartProcess` and managed `StartManaged` while preserving their unequal binding timing (`BackendSessionBound` before spawn vs provisional ID on `Extension`).
   - Share `Transport.getState` and common identity/persistence/quiescence invariants (`nativeState.checkIdle`, rejecting mismatched ID, missing `sessionFile`, `isStreaming`, `isCompacting`, or non-zero `pendingMessageCount`) inside `internal/infra/driver/pi/submission/get_state.go` across delegated `ConfirmResume` and managed `Transport.idle`.
   - Keep managed-only checks (non-empty `Model.ID` and `Model.Provider`, resetting stored window to `0` on decode failure) in `Transport.idle` and saved-history checks (`Messages > 0`, absolute path, `verifyNativeHeader`) distinct without adding a second `get_state` RPC.
8. **Single owner for managed instruction composition (`FND.43`)**:
   - Define one authoritative `ComposeGuidance(frozen, dynamic string) string` function in `internal/usecase/execution`.
   - Keep `ManagedOpen.Guidance` as a plain `string` already composed via `ComposeGuidance`, and add `Frozen string` + `Input.CombinedGuidance() string` on `Input` (leaving delegated `Input.Frozen` empty and `Input.Message(command)` untouched).
   - Remove duplicated `\n\n` concatenation and stored frozen text from `pi/launch/managed_bridge.go` (`Extension.Refresh` writes pre-composed text) and `acp/submission/managed.go` (non-native managed fallback calls `input.CombinedGuidance()`, while native ACP, delegated ACP, and Codex keep their split native channels).

## Components

- **`internal/domain/execution`**: Pure execution state, factual predicates (`Attempt.Pending`, `Attempt.HasActiveWork`, `HasRetainedWork`), and `Settlement.Outcome()`.
- **`internal/domain/branch`**: Pure `LineageFact`, Stop review (`Review`, `Descendants`, `Covers`, `(*Scope).ApplyOperations`), admission calculation (`PlanFence`), operation completion (`ClassifyOperation`), exclusion release (`CanReleaseExclusions`), and startup retention clearing (`CanClearStartupRetention`). Imports only `internal/domain/execution`.
- **`internal/domain/chat`**: Managed conversation `State` (`StoppedBy`), stop/release predicates (`StopPreparing`, `HasStoppableWork`, `NeedsRelease`, `RetainedCleared`, `HoldForStop`), narrow `Fault` value with `Overlay`, and cleaned `Receipt`. Imports `internal/domain/branch` and `internal/domain/execution`.
- **`internal/usecase/execution`**: Owns `ManagedRepository`, `StopRepository`, `ChatSignals`, `DriverEvent` (`RefreshEvidence`), `ComposeGuidance`, `Input.CombinedGuidance`, bounded `interruptHandle`, interactive Stop decision callbacks, and single managed `StoppedBy` rule. Implements `fleet.Execution`, `workbench.Execution`, `lifecycle.Execution`, `mcp.Sessions`, and `webmonitor.RefreshCapability`.
- **`internal/usecase/workbench`**: Binds Stop token digests and routes Web commands to `fleet.Service` and `execution.Service`.
- **`internal/usecase/fleet`**: Thin branch-Stop fan-out coordinator delegating preview/fence/restore/member interruption to `usecase/execution`.
- **`internal/usecase/lifecycle`**: Owns archive/delete/auto-archive admission policy, active-work classification and confirmation (`ActiveWorkError`), drain verification (`NeedsRelease`), project summary aggregation, and parallel member release orchestration, calling `lifecycle.Store` transactional callbacks and `lifecycle.Execution`.
- **`internal/usecase/live`**: Owns in-memory `map[string]chat.Fault`, implementing `execution.ChatSignals` and `webmonitor.SessionSource`.
- **`internal/usecase/webmonitor`**: Reads durable views via `SessionQueryRepository`, checks refresh capability via `RefreshCapability`, overlays `chat.Fault.Overlay` from `SessionSource`.
- **`internal/repository/taskroot`**: Single SQL owner for downward (`NavigationCTE`, `SingleRootCTE`, `ScopedOwnersCTE`, `TaskSessionTreeCTE`) and upward (`SessionLineageCTE`, `OwnerLineageCTE`, `SessionRootOriginCTE`) task ancestry CTEs, plus PK-indexed `CheckOwnerGuard`.
- **`internal/repository/activity`**: Uses `taskroot.SessionLineageCTE` (`write.go`) and `taskroot.OwnerLineageCTE` (`call.go`).
- **`internal/repository/registration`**: Uses `taskroot.OwnerLineageCTE` in `VerifyRegistration` (`orchestrator.go`).
- **`internal/repository/execution`**: Implements `execution.ManagedRepository`, `execution.StopRepository`, and narrowed transaction-local `lifecycle.StopStore` (`ReadLifecycleRoot`, `WriteLifecycleFence`); returns committed `ReserveResult`/`ChangeResult`, persists/reads `managed_attempts.stopped_by`, switches `checkOwnerCheckout` to `taskroot.OwnerLineageCTE`, and executes Stop transactional callbacks.
- **`internal/repository/lifecycle`**: Thin transactional storage adapter implementing `lifecycle.Store` (raw root/group/guard reads, callback-driven atomic guard/fence installation, archive/delete/restore SQL, and read-only project summary snapshot).
- **`internal/repository/inspection`**: Implements `webmonitor.SessionQueryRepository`, scans persisted `managed_attempts.stopped_by`, projects managed timeline `stopped_by` via the existing attempt join, and consumes `taskroot.TaskSessionTreeCTE` and `taskroot.SessionRootOriginCTE`.
- **`internal/controller/web`**: Decodes and matches Stop tokens, calls `workbench`, `lifecycle`, and `webmonitor`, and maps persisted `chat.State.StoppedBy` directly into `WebChat.StoppedBy`.
- **`internal/infra/driver/acp`**: Emits `RefreshEvidence` in managed retry consultation and calls `input.CombinedGuidance()` for non-native managed fallback.
- **`internal/infra/driver/pi`**: Shares `resolveSessionID` in `launch`, removes instruction concatenation from `Extension.Refresh`, and consolidates `Transport.getState` + `checkIdle` (including `!isCompacting`) in `submission/get_state.go`.

## Component diagram

### Runtime Call Flow (Consumer -> Provider Direction)

Solid arrows represent **runtime calls across consumer-owned interfaces** (where Go compile-time imports invert from implementer -> consumer for strict `ifaceguard` assertions). Dashed arrows represent **direct Go imports** (domain value/rule packages and repository-internal SQL packages without interfaces).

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
        Archive/delete admission
        & summary policy`"]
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
        LineageFact, Review,
        PlanFence, release`"]
        dexec["`**domain/execution**
        Attempt, Settlement, retention`"]
    end

    subgraph adapters["Repository & Driver Layer"]
        repolc["`**repository/lifecycle**
        Archive/delete tx persistence`"]
        repoexec["`**repository/execution**
        Managed & Stop tx persistence
        ReadLifecycleRoot / WriteLifecycleFence`"]
        reporeg["`**repository/registration**
        Indexed VerifyRegistration`"]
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
    reporeg -.-> taskroot
    repoinsp -.-> taskroot
    repolc -.-> taskroot
    execuc -.-> dchat
    execuc -.-> dbranch
    execuc -.-> dexec
    lifecycleuc -.-> dchat
    lifecycleuc -.-> dbranch
    lifecycleuc -.-> dexec
    dchat -.-> dbranch
    dchat -.-> dexec
    dbranch -.-> dexec
```

### Compile-Time Package Dependency Direction (Verified Acyclic Edges)

- Direct edges: `domain/branch -> domain/execution`, `repository/activity -> repository/taskroot`, `repository/registration -> repository/taskroot` (already present), `usecase/lifecycle -> domain/{branch,chat,execution}` (all strictly acyclic across the internal dependency graph).
- Consumer-owned interface assertions (`implementer -> consumer`):
  - `usecase/execution` asserts `fleet.Execution`, `workbench.Execution`, `lifecycle.Execution`, `mcp.Sessions`, and `webmonitor.RefreshCapability`.
  - `usecase/live` asserts `execution.ChatSignals` and `webmonitor.SessionSource`.
  - `repository/execution` asserts `execution.ManagedRepository`, `execution.StopRepository`, and `lifecycle.StopStore`.
  - `repository/lifecycle` asserts `usecase/lifecycle.Store`.
  - `repository/inspection` asserts `webmonitor.SessionQueryRepository`.
  - `infra/driver/{pi,acp,codex}` assert driver interfaces owned by `usecase/execution`.

## Overengineering and Overspecification Considerations

- **Complexity**:
  - Keeping `actor` and `chatActor` loops, actor-specific effect/attempt authorizations, close ordering, and drain replay separate while sharing only factual domain predicates, event classifications, and bounded `interruptHandle` avoids artificial wrappers.
  - Extracting `usecase/lifecycle` admission policy via transactional callbacks reuses the exact established pattern of `ChangeChat` and `TransactStop` while eliminating duplicated active-work counting and confirmation logic from `repository/lifecycle` and `repository/execution/lifecycle.go`.
  - Sharing `branch.LineageFact` across `usecase/execution` and `usecase/lifecycle` avoids duplicating raw lineage DTOs across usecase packages.
  - Replacing `map[string]chat.State` with 3-field `chat.Fault` and retiring `Receipt.CommittedSteeringRevision` reduces state and complexity.
  - Dropping `FND.31` avoids modifying already-aligned queue code.
- **Overall assessment**: Every structural change directly resolves a verified defect, boundary violation, hot SQLite fleet scan, or duplication (`DEC.01`–`DEC.10`) with net simplification across contracts and storage.
- **Specification boundary**:
  - Architecture fixes package ownership, consumer interface boundaries, dependency direction, domain models, and migration/data-preservation invariants.
  - Exact Go helper names, SQL alias formatting, file splits, and commit order belong to the transition plan and implementation.

## Folder structure

No new top-level layers or catch-all packages are introduced. All changes stay inside existing packages:

```txt
- internal/domain/
  - execution/ - factual HasRetainedWork and Settlement.Outcome() alongside existing Attempt.Pending/HasActiveWork
  - branch/    - shared LineageFact, Stop review, (*Scope).ApplyOperations, PlanFence, ClassifyOperation, CanReleaseExclusions, CanClearStartupRetention
  - chat/      - StoppedBy field, narrow Fault overlay type, managed stop/release predicates including HoldForStop, Receipt cleanup
- internal/usecase/
  - execution/ - RefreshEvidence event, ComposeGuidance, Input.CombinedGuidance, bounded interruptHandle, interactive Stop callbacks, single StoppedBy rule, committed-state adoption
  - lifecycle/ - archive/delete/auto-archive admission policy, active-work classification, drain verification, project summary aggregation
  - live/      - chat.Fault storage and broadcast
  - webmonitor/ - narrow Fault.Overlay application
- internal/repository/
  - sqlite/migrations/ - 042_managed_stopped_by.sql forward migration adding managed_attempts.stopped_by with historical backfill
  - taskroot/  - consolidated downward & upward ancestry CTEs and PK-indexed CheckOwnerGuard
  - activity/  - upward lineage consumers (write.go, call.go)
  - registration/ - PK-indexed VerifyRegistration via taskroot.OwnerLineageCTE
  - execution/ - ReserveResult/ChangeResult returning committed chat.State, Stop transactional callbacks, narrowed ReadLifecycleRoot/WriteLifecycleFence, PK-indexed checkOwnerCheckout, managed_attempts.stopped_by read/write
  - lifecycle/ - thin transactional persistence adapter providing mutation callbacks and a read-only summary snapshot to usecase/lifecycle
  - inspection/ - persisted managed_attempts.stopped_by projection and taskroot CTE consumers
- internal/controller/web/ - direct StoppedBy mapping
- internal/infra/driver/
  - acp/submission/ - RefreshEvidence barrier and Input.CombinedGuidance() fallback
  - pi/launch/      - shared resolveSessionID and composition-free Extension.Refresh
  - pi/submission/  - shared Transport.getState and checkIdle (including !isCompacting) qualification helpers
```

## Data Models

- **`branch.LineageFact` (`internal/domain/branch`)**: Raw persisted node facts (`Node`, `Status`, `Phase`, `HasRuntime`, `HasRetainedStop`) with pure `HasActiveWork()` and `HasRetainedWork()` helpers, shared by `usecase/execution` and `usecase/lifecycle`.
- **`chat.State` (`internal/domain/chat`)**: Adds `StoppedBy mo.Option[string]`, set only when `Outcome == Some(execution.Stopped)` and cleared whenever a new turn begins, returns, or settles with another outcome.
- **`chat.Fault` (`internal/domain/chat`)**: Immutable value object (`ID`, `Version`, `Diagnostic`) representing live unpersisted fault facts only.
- **`chat.Receipt` (`internal/domain/chat`)**: Retires duplicate `CommittedSteeringRevision`; retains `InitialTitle` and all wire receipt fields.
- **`ReserveResult` / `ChangeResult` (`internal/usecase/execution`)**: Execution-owned return values pairing committed conversation/controls `State chat.State` and `Receipt chat.Receipt` with explicit `Replayed bool` (and `Registered bool` on `ReserveResult`).
- **`AdmissionSnapshot` / `AdmissionPlan` / `ProjectSummarySnapshot` (`internal/usecase/lifecycle`)**: Consumer-owned raw snapshots and validated admission plans exchanged across `lifecycle.Store` transactional callbacks.
- **SQLite schema (`042_managed_stopped_by.sql`)**:
  - `managed_attempts.stopped_by TEXT` (nullable; backfilled `'user'` where `outcome = 'stopped'`).

## Programming Interfaces

- **`ManagedRepository` (`internal/usecase/execution/managed_interfaces.go`)**:
  - `ReserveChat(...) (ReserveResult, error)` and `ChangeChat(...) (ChangeResult, error)`.
  - Provider: `internal/repository/execution`.
- **`StopRepository` (`internal/usecase/execution/interfaces.go`)**:
  - Raw-snapshot / transactional-callback methods (`ReadBranchSnapshot`, `TransactStop`, `FinishStopMember`, `ReconcileOutstandingStops`), keeping `Fenced`, `ReserveLaunch`, and `ForgetLaunch`.
  - Provider: `internal/repository/execution`.
- **`lifecycle.Store` (`internal/usecase/lifecycle/interfaces.go`)**:
  - Uses transactional callbacks for admission and drain verification (`Admit`, `AdmitAutoArchive`, `FinalizeArchive`, `FinalizeDelete`). `ReadProjectSummary` returns a consistent snapshot; `ReadSummary` aggregates it after the read transaction ends. `InactiveRootIDs`, `Abort`, and `Restore` are unchanged.
  - Provider: `internal/repository/lifecycle`.
- **`lifecycle.StopStore` (`internal/repository/lifecycle/service.go`)**:
  - Narrows its transaction-local `*sql.Tx` seam to pure persistence helpers (`ReadLifecycleRoot`, `WriteLifecycleFence`), moving work counting, `NeedsRelease`, owner-wide stopping conflict checks, empty-scope handling, `branch.Review`, `branch.PlanFence`, and `HoldForStop` into `usecase/lifecycle`.
  - Provider: `internal/repository/execution`.
- **`ChatSignals` (`internal/usecase/execution/managed_interfaces.go`) & `SessionSource` (`internal/usecase/webmonitor/interfaces.go`)**:
  - Publish and read `chat.Fault` / `map[string]chat.Fault` on existing consumer ports.
  - Provider: `internal/usecase/live`.
- **`DriverEvent` / `ManagedOpen` / `Input` (`internal/usecase/execution/`)**:
  - Adds `RefreshEvidence`; keeps `ManagedOpen.Guidance string` (composed via `ComposeGuidance`); adds `Input.Frozen string` and `Input.CombinedGuidance() string`.
  - Providers/consumers: `internal/infra/driver/{pi,acp,codex}`.

## Contracts

- **Operator HTTP / OpenAPI / SSE (`api/operator/main.tsp`)**: Wire schema unchanged. Existing formats and error semantics remain preserved, with the two documented committed-state corrections in `FND.28`.
- **MCP Tool Contract (`docs/mcp-contract.md`)**: Tool schemas and semantics preserved, with delegated Pi cold resume additionally refusing an actively compacting native session (`FND.41`).
- **Driver Wire Protocols (Pi RPC, ACP JSON-RPC, Codex app-server)**: Strictly unchanged.

## Key Behavior

- **Atomic Stop and lifecycle admission**: Both interactive Stop (`TransactStop`) and archive/delete/auto-archive admission (`lifecycle.Store.Admit` / `AdmitAutoArchive`) execute raw snapshot reads, decision callbacks, guard installation, root queue holds, exclusion installation, and member insertion atomically inside one serialized SQLite immediate transaction, preserving exact error precedence (`ErrArchiveScopeChanged` -> `ErrProjectMembershipChanged` -> guard errors -> `ActiveWorkError` -> owner-wide `ErrFenced`) and clean transaction rollback on any rejection.
- **Creation replay and registration semantics**: Replaying an already-admitted `ReserveChat` intent returns `Replayed: true` with the original receipt and empty `State`, without installing a second actor or firing workspace registration; fresh registration/promotion returns `Registered: true`.
- **Committed state projection boundary**: `ChangeResult.State` provides committed conversation and controls fields without promising a post-receipt reloaded correction head (`State.Active`); actors still perform their authoritative `observeChat` writer read before steering preflight.
- **Overlap and retention semantics**: `FinishStopMember` updates matching `stopping` rows by `(id, attempt, epoch)` and clears `retained=0` across retries when `!result.Retained` without altering earlier failed dispositions; exclusions are released only per operation when no member of that operation remains `stopping` or `retained`.
- **Managed replay prohibition**: `RefreshEvidence` is ordered after buffered output deltas, attempt-fenced, and commits tool-effect evidence when present, without ever scheduling a retry timer or granting replay. `RetryInput` is strictly rejected in managed mode (`ErrStaleHandle`).
- **Fault overlay isolation**: `chat.Fault.Overlay` matches only when a persisted `chat.State` is present and matches both `ID` and `Version`, overlaying only `Status = Failed`, `Blocked = true`, and `Diagnostic`.
- **Stop attribution precedence**: Natural terminal settlement keeps `StoppedBy = None`; only a winning `Stopped` outcome persists `managed_attempts.stopped_by`. Final Stop member attribution runs post-error and post-action-receipt in `stopManaged`, propagating committed `state.StoppedBy` for matching stopped turns and `branch.User` for actually stopped non-turn / handle-only fallbacks.
- **Pi cold quiescence**: Both managed `Transport.idle` and delegated `ConfirmResume` reject a Pi session reporting `isStreaming`, `isCompacting`, or non-zero `pendingMessageCount`.

## Configuration

No configuration schema or operator-facing configuration changes are required.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

- **Single-owner ancestry elimination (`FND.30`)**: Switching all four single-owner hot statements (`activity/call.go`, `taskroot/guard.go`, `execution/checkout_guard.go`, and `registration/orchestrator.go` `VerifyRegistration`) from `task_owners` to PK-indexed upward `OwnerLineageCTE` eliminates `CO-ROUTINE owners` / `MATERIALIZE owners` / `SCAN root` / `SCAN owners` fleet traversals on both every external MCP auth check and every hot execution/admission write (reducing work from $O(\text{total registrations})$ to $O(\text{nesting depth})$). Set-based `execution/checkout.go` remains outside this boundary.
- **Query-plan verification**: `EXPLAIN QUERY PLAN` integration tests on the pinned SQLite driver (`modernc.org/sqlite`) verify key seeding, PK-indexed recursive parent steps, and absence of materialized fleet scans across execution activity, call activity, owner guard, checkout guard, and `VerifyRegistration`.
- **Test wall time**: `task check` duration must remain within the project baseline budget (<=10% growth).

### Security

No new trust boundaries are introduced. Subfleet remains a local single-owner daemon; Antigravity authentication isolation (`AGENTS.md`) and MCP bridge nonce/proof boundaries remain untouched.

### Reliability and Observability

- Eliminating local revision prediction, whole-state fault replacement, and delegated Pi compacting-state resume prevents silent projection desynchronization and unsafe prompt writes during native compaction.
- Structured logging attributes and error chains in logs, durable storage, and raw Operator API diagnostics remain preserved.

## Evolution, Compatibility, and Transition

- **External compatibility**: Preserved across HTTP/OpenAPI/SSE, MCP, CLI, and driver wire protocols, with the two explicitly scoped `FND.28` committed-state corrections and delegated Pi `!isCompacting` guard (`FND.41`).
- **Internal contracts**: Modified directly together with all in-scope consumers, mocks, and tests; no temporary adapters or compatibility shims retained.
- **Database evolution**: Forward Goose migration `042_managed_stopped_by.sql` upgrades existing SQLite databases in place without losing any existing session, conversation, history, work stage, or Stop data, backfilling `managed_attempts.stopped_by = 'user'` where `outcome = 'stopped'`.

## Architectural Decisions

- **DEC.01 (Drop `FND.31`)**: Audited current code confirms `Claim(true)` already delegates directly to `CanResume()` and `settlementChange` calls `Claim(false)` without redundant Stop rechecks.
- **DEC.02 (Factual shared primitives without artificial wrappers for `FND.18`)**: Share universal domain predicates/terminal classification, package-local `DriverEvent` classifications, and bounded `interruptHandle` while keeping `actor` and `chatActor` loops, authorizations, close ordering, and drain replay separate.
- **DEC.03 (Transactional callbacks for both interactive Stop and archive/delete lifecycle under `FND.20`)**: Place interactive Stop policy in `usecase/execution` and archive/delete/auto-archive admission and finalization eligibility in `usecase/lifecycle`. Mutation decisions run via callbacks inside repository-owned SQLite transactions. `usecase/lifecycle` aggregates summaries after `ReadProjectSummary` closes the reader transaction. Narrow `repository/execution/lifecycle.go` to pure `*sql.Tx` persistence (`ReadLifecycleRoot`, `WriteLifecycleFence`) sharing `branch.LineageFact`, `branch.PlanFence`, `chat.State.HoldForStop`, and `writeStopAdmission`.
- **DEC.04 (`domain/branch` depends only on `domain/execution`)**: `domain/chat` already imports `domain/branch`. Keeping `LineageFact` and branch Stop rules in `domain/branch` and managed stop predicates on `chat.State` preserves acyclic domain dependencies cleanly.
- **DEC.05 (Committed `ReserveResult`/`ChangeResult` + narrow `chat.Fault` for `FND.28`)**: Preserve both `Replayed` and `Registered` on creation, define the exact conversation/controls commitment guarantee, retire `Receipt.CommittedSteeringRevision`, and store only `{ID, Version, Diagnostic}` in `chat.Fault`.
- **DEC.06 (PK-indexed upward `OwnerLineageCTE` across all four single-owner hot statements for `FND.30`)**: Consolidate downward and upward ancestry CTEs in `taskroot` and switch `activity/call.go`, `taskroot/guard.go`, `execution/checkout_guard.go`, and `registration/orchestrator.go` (`VerifyRegistration`) off fleet-wide `task_owners` traversal.
- **DEC.07 (Single authoritative `managed_attempts.stopped_by` column for `FND.34`)**: Persist winning managed turn attribution once on `managed_attempts`, assign final Stop member attribution post-error/post-action in `stopManaged`, and project timeline attribution through the existing `managed_attempts` join strictly when `m.outcome = 'stopped'`.
- **DEC.08 (Dedicated `RefreshEvidence` event for `FND.37`)**: Separating evidence refresh from `RetryInput` eliminates the inverted-meaning `errRetryDenied` protocol hack while keeping managed evidence checks attempt-fenced, ordered after output deltas, and strictly non-replaying.
- **DEC.09 (Single `ComposeGuidance` helper owned by `usecase/execution` for `FND.43`)**: Pass pre-composed `ManagedOpen.Guidance string` at open and expose `Input.CombinedGuidance()` (from `Input.Frozen` + `Input.Context`) for managed prompt delivery, keeping native split channels in ACP and Codex untouched.
- **DEC.10 (Shared `!isCompacting` guard in Pi `checkIdle` for `FND.41`)**: Rejecting compacting sessions on cold resume protects delegated Pi subagents from sending prompts into an active compaction, while keeping UI-driven `Model.ID`/`Provider` checks managed-only.

## Architecture Risks

- **RSK.01 (HIGH)**: Error-precedence or rollback drift when extracting archive/delete admission callbacks from `repository/lifecycle/archive.go` into `usecase/lifecycle`. **Mitigation**: Preserve exact check order (`ErrArchiveScopeChanged` -> `ErrProjectMembershipChanged` -> guard errors -> `ActiveWorkError` -> owner-wide `ErrFenced`) inside one `s.db.Transact` callback and verify via all existing lifecycle unit, integration, and E2E suites plus new callback policy unit tests.
- **RSK.02 (MEDIUM)**: Outer-join mismatch in `VerifyRegistration` for managed-root children or missing verifiers. **Mitigation**: Add both behavioral and `EXPLAIN QUERY PLAN` integration tests in `internal/repository/registration/` covering missing verifiers, direct external roots (active & archived), nested external roots, and children under managed roots.
- **RSK.03 (LOW)**: Missed `exhaustruct_v5` or `ifaceguard` rules on updated `lifecycle.Store` / `lifecycle.StopStore` interfaces and mocks. **Mitigation**: Regenerate mocks via `go generate` and run `task lint`, `task check`, and `task check-race`.

## Trade-off/technical debt

- **Pros**: Eliminates the remaining repository-layer lifecycle policy debt (`archive.go`), eliminates the per-MCP-call `task_owners` fleet scan in `VerifyRegistration`, protects delegated Pi resume against active compaction, and keeps Clean Architecture boundaries consistent across all execution and lifecycle packages.
- **Cons**: Requires updating `lifecycle.Store` mocks and integration tests that previously invoked `repository/lifecycle` admission methods without callbacks.
- **Accepted limits**:
  - Set-based `internal/repository/execution/checkout.go` retains `task_owners` for manual checkout inspection/removal across sets of paths.
  - `domain/chat/correction.go`'s `FinalizeDelivery` stays distinct from `domain/execution/turn.go`'s `State.Stop` because UI chat delivery uncertainty and MCP delegated canceled+uncertain reporting serve intentionally different contracts.
  - Delegated Pi `ConfirmResume` does not enforce managed-only `Model.ID`/`Provider` presence because delegated Pi profiles may omit model metadata in `get_state`.

## Assumptions

- `VerifyRegistration` `token_hash` uniquely matches at most one `orchestrators` row (`orchestrators.token_hash` UNIQUE constraint in `001_initial.sql`).
- Delegated Pi fixtures and real cold-resumed Pi sessions report `isCompacting: false` (or omit the field, decoding `false`) when idle and ready to accept prompts.

## Open Questions

No open questions remain.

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
