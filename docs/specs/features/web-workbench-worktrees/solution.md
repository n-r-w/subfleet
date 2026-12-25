# Technical Solution: First-Class Projects and Project-Scoped Git Worktrees in Web Workbench

## Problem Statement

See [problem.md](problem.md), [prd.md](prd.md), [scenarios.md](scenarios.md), [terms.md](terms.md), and the conceptual UI mockup [mockup.html](mockup.html).

Subfleet Web Workbench currently derives projects transiently from active chats, accepts only pre-existing host directories at chat launch, renders main-checkout and linked-worktree chats identically under project grouping, leaks deleted temporary subagent worktrees into recent directory lists, and lacks safe per-worktree provisioning, discovery, and disk removal. The technical solution must:

- Promote projects to lightweight first-class persisted entities (`FRQ.09`) so operators can register repositories ahead of their first chat, configure project-level settings and worktrees independently of **New chat**, retain sidebar access at zero active chats, and remove unused projects without touching disk or stranding managed worktrees.
- Provide project-scoped Git worktree management (`FRQ.01`-`FRQ.08`, `NRQ.01`-`NRQ.03`): remote-first branch discovery and fetching, asynchronous managed worktree provisioning with multiline shell setup scripts, explicit on-demand external worktree import, strict isolation of ephemeral agent worktrees, live Git `HEAD` branch sync, deduplicated **Changes** subagent checkouts with dynamic root checkout labels, guarded disk removal of managed worktrees, read-only historical chats after removal, and real-time multi-tab synchronization.
- Preserve Subfleet's Clean Architecture boundaries, strict TypeSpec/OpenAPI contract generation, zero-jump modal geometry, and clean compatibility with planned roadmap features (`RM13`, `RM14`, `RM20`, `RM31`, `RM32`, `RM33`).

## Proposed Solution

The solution introduces a dedicated workspace slice (`internal/domain/workspace`, `internal/usecase/workspace`, `internal/repository/workspace`, and `internal/infra/gitworktree`) backed by two new SQLite tables (`projects` and `worktrees`), a nullable `orchestrators.worktree_id` foreign key, and a nullable `launch_reservations.physical_cwd` column so active-work and creating-worktree guards are checkout-scoped across roots, subdirectories, and delegated subagents. Managed worktree creation runs asynchronously as a two-step boundary (asynchronous provisioning with untruncated per-operation output files, observed-Git-state rollback, and graceful daemon shutdown ownership, followed by standard idempotent chat creation) so slow remote fetches and multiline shell setup scripts never block unrelated daemon requests or leave dangling chats on failure; read-only folder inspection handles newly browsed folders without premature project registration. Guarded disk removal enforces reversible preflight before irreversible teardown, drains detached removals before closing SQLite, delegates `.git/worktrees` administration and lock enforcement strictly to Git, separates disk removal finalization from optional atomic CAS branch deletion (`git update-ref -d`), enforces read-only history across all execution-producing writer transitions (including `Resume` and `CancelEdit`), and synchronizes open tabs via an explicit query-key refresh matrix.

### 1. Package Boundaries and Dependency Direction

All new Go code follows Subfleet's Clean Architecture and consumer-owned interface rules (`docs/arch.md`), verified acyclic against the existing package graph:

- **`internal/domain/workspace`** (new, zero `internal/*` imports, pure universal domain models and invariants only; no serialization tags, no UI/sidebar projection rules, no port request/response aggregates):
  - Domain entities and value objects: `Project`, `Worktree`, `Ownership` (`managed` | `external`), `WorktreeStatus` (`creating` | `ready` | `removed`), `GitRef`, `BranchOccupancy`, `WorktreeGitStatus`, `ProvisionPhase`.
  - Pure domain invariants:
    - `Project.IsGit() bool` derived solely from `GitCommonDir.IsSome()` (no duplicate stored flag).
    - Branch prefix and Git ref validation (`ValidateBranchPrefix`).
    - Canonical storage-root strict containment check on already-resolved paths (`IsStrictlyInside(target, storageRoot string) bool`) and repository-separation check (`DisjointDirectories(a, b string) bool`).
    - Branch deletion eligibility invariant (`CanDeleteBranch(branch, defaultBranch string, merged, occupiedElsewhere bool) bool`).
  - Sentinel and typed domain errors (`ErrProjectNotFound`, `ErrProjectAlreadyExists`, `ErrProjectHasManagedWorktrees`, `ErrProjectDeleting`, `ErrBareRepositoryUnsupported`, `ErrNotGitProject`, `ErrWorktreeNotFound`, `ErrWorktreeNotManaged`, `ErrWorktreeNotExternal`, `ErrWorktreeBusy`, `ErrWorktreeLocked`, `ErrWorktreeActiveWork`, `ErrWorktreeDirty`, `ErrWorktreeContainsNestedCheckout`, `ErrWorktreeStatusRestricted`, `ErrWorktreeBranchChanged`, `ErrWorktreeBranchUnmerged`, `ErrWorktreeBranchProtected`, `ErrWorktreeOutsideStorageRoot`, `ErrWorktreeRemoved`, `ErrBranchAlreadyCheckedOut`, `ErrBranchAlreadyExists`, `ErrLocalBranchExists`, `ErrImportNotEligible`, `ErrOperationNotFound`, `ErrDaemonShuttingDown`).
- **`internal/controller/web`** (extended):
  - Declares consumer-owned `ProjectUsecase` interface in `internal/controller/web/interfaces.go` alongside its controller-owned request/response contract types and error mappings, with handlers in `projects.go` and `worktrees.go`.
  - Extends `DirectoryListing` (`CheckProjects` option and `AlreadyAdded` flag), `LifecycleUsecase` (`LifecycleSummary` worktree counts and typed project-deletion conflicts), `WorkbenchUsecase` (optional `WorktreeID` on `Workspace` / `Command`), `MonitorUsecase` (`Checkout` filter on `TasksQuery`, optional `Worktree` info on `Task`, and `StreamEventWorkspaceChanged` SSE frame), `ReviewUsecase` (`RootBranch` / `RootPath` and deduplicated display workspaces), and `commands.go` / `controls.go` capability projection (deriving disabled `can_send`, `can_open`, `can_queue`, `can_steer`, and `can_select_workflow` from `worktree.Removed`).
- **`internal/usecase/workspace`** (new):
  - Implements `controller/web.ProjectUsecase` and `usecase/workbench.Workspaces` (compile-time assertions directly under `Service`).
  - Owns first-class project registration, read-only path inspection, setup script persistence, per-`(repo, remote)` single-flight Git ref discovery and fetching, occupancy classification (joining raw Git worktree paths from `GitAdapter` with registered rows from `Repository`), asynchronous managed worktree provisioning/cancellation/output retention, unified daemon shutdown draining (`BeginShutdown` + `Close` covering BOTH active provisions and admitted Phase-3 removals), authoritative import eligibility (using injected known external-agent scratch patterns from `internal/app`), external `Forget`, external deletion reconciliation, and guarded managed-worktree removal.
  - Declares consumer-owned interfaces in `internal/usecase/workspace/interfaces.go`: `Repository`, `GitAdapter`, `DirResolver`, `CatalogConfig`, `ExecutionReleaser`, and `LiveNotifier`.
- **`internal/usecase/workbench`** (extended):
  - Declares a narrow `Workspaces` consumer interface (`ValidateWorktreeForLaunch`, `WorktreeRemovedForTask`) implemented by `usecase/workspace`, adds `FilterExistingDirectories` to its `DirResolver` consumer port (keeping all filesystem liveness I/O inside `infra/projectdir`), and declares a narrow `RootCheckoutReader` port implemented by `internal/infra/gitworktree` so `Reviewer.Changes` keeps `internal/infra/projectdir.Review` as sole owner of `ReviewFiles` (preserving protected-path exclusions) while adding root branch lookup without depending on `webmonitor`.
  - Updates `ResolveWorkspace` and `create` to validate optional `WorktreeID` and pass it into `execution.Service.CreateChat`.
  - Guards execution-producing managed commands (`Open`, `Send`, `Queue`, `Steer`, `Native`, `Resume`, `Edit` claiming/releasing queued input, `CancelEdit`, and workflow changes) after `ReadReceipt` replay when a task's checkout is removed (`ErrWorktreeRemoved`).
- **`internal/usecase/webmonitor`** (extended):
  - Owns the sidebar zero-chat visibility predicate (`p.Explicit || readyWorktrees > 0 || p.SetupScript.IsSome()`), keeping view policy out of `internal/domain/workspace`.
  - Reads persisted projects and worktree records via its existing read-only `SessionQueryRepository` (`internal/repository/inspection`), declares a narrow `CheckoutInspector` interface implemented by `internal/infra/gitworktree`, and declares a narrow `BranchObservationStore` write port implemented by `internal/repository/workspace` to persist observed `last_known_branch` updates strictly after the read snapshot closes (keeping `repository/inspection` strictly query-only).
  - Merges true zero-chat visible projects into `WebTasksResponse.groups` and `WebTasksResponse.projects` in the active view and adds cursor-free `StreamEventWorkspaceChanged` emission to `transcriptStream`.
- **`internal/usecase/lifecycle` & `internal/repository/lifecycle`** (extended):
  - `ProjectSummary` reads both `navigation_roots` and `projects` plus `worktrees` counts (succeeding for zero-chat persisted projects).
  - `Admission` carries `ProjectKey mo.Option[string]` and `DeleteProjectRecord bool` (`scope=all` vs `scope=archived` / `EmptyArchive`).
  - `AdmitDelete` (`scope=all`) allows zero roots when the project exists in `projects`, rejects if any managed worktree is `creating`/`ready`, and acquires TEMP `project_deletion_guards` (released on both `FinalizeDelete` and `Abort`).
  - `FinalizeDelete` revalidates zero unadmitted tasks and zero managed worktrees, deletes task closure (if any), calls the single SQL registry helper `workspace.DeleteProjectRegistryTx` inside the same writer transaction, releases the guard, and returns `Deleted.ProjectDeleted` so `usecase/lifecycle` calls `live.NotifyWorkspaceChanged()` AFTER commit even when `len(deleted.TaskIDs) == 0`.
- **`internal/usecase/execution` & `internal/repository/execution`** (extended):
  - `execution.Service` implements `usecase/workspace.ExecutionReleaser` (releasing only the checkout's own idle `Ready` handles and retained-but-inactive delegated sessions), resolves `physicalCWD` before `ReserveLaunch` in `start.go`, and checks missing/removed checkouts before startup recovery or dispatch without faking `chat.Failed`.
  - `repository/execution.Service`:
    - Uses `repository/workspace`'s transaction helpers (`UpsertManagedProjectTx`, `ValidateReadyWorktreeTx`, matching the existing `repository/registration` transaction-helper precedent with zero reciprocal repository import) inside `ReserveChat` so managed launches atomically upsert `projects` (`explicit = 1`, rejecting if `project_deletion_guards` is held), validate optional `worktree_id`, verify `taskroot.CheckCheckoutGuarded` (covering both `worktree_removal_guards` and `creating` worktree paths), and insert `orchestrators.worktree_id`.
    - Checks `taskroot.CheckCheckoutGuarded` AND durable `worktrees.status != 'removed'` on the SQLite writer inside all real execution-transition writers (`ReserveChat`, `ChangeChat` for execution-producing transitions including `Resume`/`Edit`/`CancelEdit`, `ReserveLaunch`, `CreateSession`, and `AdmitAttempt`).
    - Implements `repository/workspace.CheckoutWorkStore` via dedicated methods `InspectCheckoutWork` and `AdmitCheckoutDrain` (separate from `repository/lifecycle.StopStore`).
- **`internal/usecase/live`** (extended):
  - Implements `usecase/workspace.LiveNotifier` and `usecase/lifecycle.Live`: adds monotonic `workspaceRev` and `workspaceWake` signaled by `NotifyWorkspaceChanged()`, strictly independent of `fleet_changed`.
- **`internal/repository/taskroot`** (extended):
  - Owns `InitWorktreeGuardSQL` (`worktree_removal_guards(worktree_id, path)`), `InitProjectDeletionGuardSQL` (`project_deletion_guards(project_key)`), and shared writer helpers (`CheckCheckoutGuarded` checking both `worktree_removal_guards` AND `worktrees WHERE status = 'creating'`, and `CheckProjectDeleting`) initialized in `sqlite.New` alongside `InitGuardSQL` (zero import cycle with `repository/workspace`).
- **`internal/repository/workspace`** (new):
  - Single SQL owner for `projects` and `worktrees` tables (exposing both `usecase/workspace.Repository` / `usecase/webmonitor.BranchObservationStore` methods and transaction helpers `UpsertManagedProjectTx`, `ValidateReadyWorktreeTx`, `DeleteProjectRegistryTx` callable on a shared `*sql.Tx` by `repository/execution` and `repository/lifecycle` per existing `repository/registration` precedent), plus startup backfill and interrupted-worktree queries.
- **`internal/infra/gitworktree`** (new):
  - Owns all Git worktree subprocess operations, unified `.git` + `<gitdir>/commondir` + `<gitdir>/HEAD` inspection, sanitized Git execution environment, per-remote bounded fetch, raw Git worktree enumeration (zero SQL, zero provider scratch list), cleanliness/ignored/submodule/unpushed/merged/detached-commit preflight inspection (accepting the shared `hostfile` protected-path checker from `internal/app`), targeted Git removal (delegating lock and `.git/worktrees` administration strictly to Git) + atomic CAS `git update-ref -d`, and multiline shell setup script execution with untruncated per-operation temp output files and detached POSIX process-group teardown. Implements `usecase/workspace.GitAdapter`, `usecase/webmonitor.CheckoutInspector`, and `usecase/workbench.RootCheckoutReader`.
- **`internal/app`** (extended):
  - Wires concrete `workspaceRepo`, `gitWorktree` (sharing `hostFiles` protected-path awareness), and `workspaceUC` (with injected known external-agent scratch path patterns and canonical `worktrees_dir`), runs startup project backfill, interrupted `creating`-worktree sweep, and stale `<state_dir>/tmp/worktree-ops/` cleanup after `sqlite.New` and both listener binds succeed (before serving HTTP), and wires `workspaceUC.BeginShutdown()` / `workspaceUC.Close(ctx)` into the 4-phase graceful shutdown sequence BEFORE `db.Close()`.

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    WebCtrl["`**controller/web**
    HTTP handlers and SSE`"]
    DomainWS["`**domain/workspace**
    Pure entities and invariants`"]

    subgraph usecases["Use Cases"]
        direction LR
        WSUC["`**usecase/workspace**
        Projects, refs, provision, remove`"]
        WBUC["`**usecase/workbench**
        Launch, commands, review`"]
        WMUC["`**usecase/webmonitor**
        Tasks, detail, stream`"]
        LCUC["`**usecase/lifecycle**
        Archive and delete`"]
        ExecUC["`**usecase/execution**
        Actors and checkout drain`"]
        LiveUC["`**usecase/live**
        Fleet and workspace signals`"]
        CatUC["`**usecase/catalog**
        Runtime config snapshot`"]
    end

    subgraph adapters["Repositories and Infra"]
        direction LR
        WSRepo["`**repository/workspace**
        projects and worktrees SQL`"]
        InspRepo["`**repository/inspection**
        Query-only task and project reads`"]
        LCRepo["`**repository/lifecycle**
        Project delete and guards`"]
        ExecRepo["`**repository/execution**
        ReserveChat and checkout work`"]
        TaskRoot["`**repository/taskroot**
        Shared CTEs and TEMP guards`"]
        GitAdapter["`**infra/gitworktree**
        HEAD, refs, add, remove, setup`"]
        ProjDir["`**infra/projectdir**
        Physical path, dir browser, review`"]
    end

    WebCtrl -->|ProjectUsecase| WSUC
    WebCtrl -->|WorkbenchUsecase| WBUC
    WebCtrl -->|MonitorUsecase| WMUC
    WebCtrl -->|LifecycleUsecase| LCUC

    WBUC -->|Workspaces| WSUC
    WBUC -->|Executor| ExecUC
    WBUC -->|ReviewFiles| ProjDir
    WBUC -->|RootCheckoutReader| GitAdapter
    WSUC -->|ExecutionReleaser| ExecUC
    WSUC -->|LiveNotifier| LiveUC
    WSUC -->|CatalogConfig| CatUC
    WSUC -->|Repository| WSRepo
    WSUC -->|GitAdapter| GitAdapter
    WSUC -->|DirResolver| ProjDir

    WMUC -->|SessionQueryRepository| InspRepo
    WMUC -->|BranchObservationStore| WSRepo
    WMUC -->|CheckoutInspector| GitAdapter
    WMUC -->|SessionSource| LiveUC

    LCUC -->|Store| LCRepo
    LCUC -->|Execution| ExecUC
    LCUC -->|Live| LiveUC

    WSRepo -->|CheckoutWorkStore| ExecRepo
    LCRepo -->|StopStore| ExecRepo
    WSRepo --> TaskRoot
    LCRepo --> TaskRoot
    ExecRepo --> TaskRoot

    WSUC -.-> DomainWS
    WebCtrl -.-> DomainWS
    GitAdapter -.-> DomainWS
    WSRepo -.-> DomainWS
```

*Go import acyclicity & transaction-helper boundary:* Every labeled interface arrow is a runtime call where the implementing package imports the consumer package. Peer SQL transaction helpers (`UpsertManagedProjectTx`, `ValidateReadyWorktreeTx`, `DeleteProjectRegistryTx`) live in a tiny leaf SQL helper subpackage `internal/repository/workspace/workspacetx` (zero imports of `repository/execution` or `repository/lifecycle`, importing only `database/sql` and `repository/taskroot`) so `repository/execution`, `repository/lifecycle`, and `repository/workspace` all import `workspacetx` without any reciprocal repository import cycle (`repository/execution` -> `repository/workspace` -> `usecase/workspace` stays strictly one-way!). Under `internal/`, `usecase/execution` imports `usecase/{workspace,workbench,lifecycle}`; `usecase/workspace` imports `controller/web`, `usecase/workbench`, and `domain/workspace`; `repository/sqlite` imports only `repository/taskroot`. The complete graph is strictly acyclic.

### 2. Daemon Configuration (`server.worktrees_dir` and `server.worktree_branch_prefix`)

Extend `internal/domain/config.Config` and `internal/config/service.go` (`server:` section) with two optional keys while preserving strict rejection of unknown `server.*` keys:

1. **`server.worktrees_dir`** (optional string):
   - Defaults to `filepath.Join(cfg.StateDir, "worktrees")`.
   - When explicitly set, must be non-blank and is resolved via `env.ResolvePath(raw, configDir)` (`~/` expansion or config-file-relative path) and cleaned.
   - **Startup-bound**: preserved across live reload in `usecase/daemon.Service` alongside `StateDir`, `Port`, `Web`, `LogMaxSizeMiB`, and `LogMaxArchives`. Keeping the storage root fixed per daemon lifetime guarantees stable canonical containment checks (`NRQ.03`) and aligns with `RM33`'s startup-bound field policy.
   - At startup (`app.New`, before publishing the initial catalog), the daemon creates `worktrees_dir` (`0o700` if missing) and resolves its canonical path via `filepath.EvalSymlinks`.
2. **`server.worktree_branch_prefix`** (optional string):
   - Defaults to `"wt/"`.
   - When explicitly set, validated via `domain/workspace.ValidateBranchPrefix` (non-empty after trim, valid Git ref prefix characters, no `..`, leading `/`, control characters, or `.lock` suffix; final generated branch name is also validated via `git check-ref-format --branch`).
   - **Live-reloadable** through `usecase/catalog` (`usecase/workspace.CatalogConfig` reads the active prefix on each auto-generated branch).

### 3. SQLite Schema, Startup Backfill, and `RM20` Migration Coordination

Add the next sequential forward Goose migration under `internal/repository/sqlite/migrations/` (numbered `024_projects_and_worktrees.sql`, or `025_projects_and_worktrees.sql` if `RM20`'s `024_managed_orchestrator_state.sql` merges first; the two migrations modify disjoint tables and are order-independent):

```sql
-- +goose Up

CREATE TABLE projects (
    key TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL,
    root_path TEXT NOT NULL,
    git_common_dir TEXT,
    explicit INTEGER NOT NULL DEFAULT 0,
    setup_script TEXT,
    created_at_ms INTEGER NOT NULL,
    updated_at_ms INTEGER NOT NULL,
    CHECK (explicit IN (0, 1)),
    CHECK (git_common_dir IS NULL OR git_common_dir <> '')
);

CREATE UNIQUE INDEX projects_git_common_dir
    ON projects(git_common_dir) WHERE git_common_dir IS NOT NULL;
CREATE INDEX projects_root_path
    ON projects(root_path COLLATE BINARY);

CREATE TABLE worktrees (
    id TEXT PRIMARY KEY NOT NULL,
    project_key TEXT NOT NULL REFERENCES projects(key),
    path TEXT NOT NULL,
    ownership TEXT NOT NULL CHECK (ownership IN ('managed', 'external')),
    base_ref TEXT,
    last_known_branch TEXT,
    status TEXT NOT NULL CHECK (status IN ('creating', 'ready', 'removed')),
    created_branch TEXT,
    created_branch_oid TEXT,
    cleanup_diagnostic TEXT,
    created_at_ms INTEGER NOT NULL,
    updated_at_ms INTEGER NOT NULL,
    removed_at_ms INTEGER,
    CHECK ((status = 'removed') = (removed_at_ms IS NOT NULL))
);

CREATE INDEX worktrees_project_status ON worktrees(project_key, status);
CREATE UNIQUE INDEX worktrees_active_path
    ON worktrees(path COLLATE BINARY) WHERE status IN ('creating', 'ready');

ALTER TABLE orchestrators
    ADD COLUMN worktree_id TEXT REFERENCES worktrees(id) ON DELETE SET NULL;

CREATE INDEX orchestrators_worktree_id
    ON orchestrators(worktree_id) WHERE worktree_id IS NOT NULL;
CREATE INDEX orchestrators_git_common_dir
    ON orchestrators(git_common_dir)
    WHERE git_common_dir IS NOT NULL AND parent_session_id IS NULL;

ALTER TABLE launch_reservations
    ADD COLUMN physical_cwd TEXT;
```

Key persistence invariants:

- **Single source of `is_git` (`git_common_dir IS NOT NULL`)**: No duplicate `is_git` column is persisted; `Project.IsGit()` is derived strictly from `git_common_dir`.
- **Project-identity-level Go startup backfill**: Because SQLite lacks SHA-256 and multiple checkouts/subdirectories can map to one `project_key`, `app.New` executes an idempotent Go backfill right after `sqlite.New` and before serving HTTP:
  1. Reads `(origin_git_common_dir, origin_physical_cwd, configuration IS NOT NULL AS is_managed, initialized_at_ms)` from `taskroot.NavigationCTE` (including archived roots) where `origin_physical_cwd <> ''`, outside the writer transaction.
  2. Reduces rows in Go **by canonical `key := projectid.Key(gitDir, dir)` FIRST**:
     - `explicit = explicit || is_managed` (so mixed external + managed history in one repo always preserves `explicit = 1` regardless of row order!).
     - `created_at_ms = min(initialized_at_ms)`.
     - For Git repositories where at least one live origin exists on disk, resolves canonical main checkout `root_path` via `gitworktree.ResolveMainCheckout` (handling `git init --separate-git-dir` accurately instead of pointing `root_path` at `.git` metadata!), falling back to `projectid.Identity(gitDir, dir).Path` only when no live origin exists on disk (keeping historical archived tasks readable). Normalizes empty `git_common_dir` to SQL `NULL`.
  3. Commits reduced project rows in one writer transaction using `INSERT INTO projects(...) VALUES(...) ON CONFLICT(key) DO UPDATE SET explicit = MAX(projects.explicit, excluded.explicit)` (preserving existing `setup_script` and explicit settings across restarts).
- **Writer-side temporary guard tables in `internal/repository/taskroot/guard.go`**: Initialized on the single writer connection in `sqlite.New` alongside `task_lifecycle_guards`:
  ```sql
  CREATE TEMP TABLE IF NOT EXISTS worktree_removal_guards (
      worktree_id TEXT PRIMARY KEY NOT NULL,
      path TEXT NOT NULL
  );
  CREATE TEMP TABLE IF NOT EXISTS project_deletion_guards (
      project_key TEXT PRIMARY KEY NOT NULL
  );
  ```
  `taskroot.CheckCheckoutGuarded(ctx, tx, physicalCWD, worktreeID)` checks BOTH `worktree_removal_guards` AND `worktrees WHERE status = 'creating'` (by ID or canonical path prefix), blocking raw-path chat and delegated subagent launches into a worktree while it is being provisioned or removed.
- **`ON DELETE SET NULL` on `orchestrators.worktree_id`**: Forgetting an `external` worktree deletes its `worktrees` row cleanly without failing foreign-key checks or breaking historical chats. Removing a `managed` worktree sets `status = 'removed'`, `removed_at_ms = now`, and retains the row so historical chats preserve `last_known_branch` and read-only status.
- **Unified observed-Git-state rollback & startup sweep**: During `app.New` (after `sqlite.New` and both listener binds succeed, before serving HTTP), `workspaceUC.SweepInterruptedWorktrees(ctx)` cleans stale files under `<state_dir>/tmp/worktree-ops/` and reconciles every row in `worktrees WHERE status = 'creating'` using the **same** observed-Git-state reconciliation rule used by provisioning failure/cancellation (Section 6.4): inspect live `git worktree list --porcelain -z` rather than trusting whether an earlier command returned 0, never touch unowned directories, never delete a ref while still checked out, and retain the row with `cleanup_diagnostic` if removing a verified owned checkout fails so it is never silently orphaned out of UI reach.

### 4. First-Class Project Lifecycle, Read-Only Pre-Launch Inspection, and Zero-Chat Sidebar Persistence (`FRQ.09`)

- **Read-only folder inspection (`POST /api/v1/web/projects/inspect`)**:
  - **Add project** can inspect the chosen folder. A **New chat** preset from an unregistered external CLI project can inspect that project's path without offering a folder browser.
  - Resolves canonical path via `projectdir.ResolveWorkingDirectory`, runs `projectdir.ResolveGitCommonDir` and `gitworktree.ResolveMainCheckout` (rejecting bare Git repositories cleanly with `422 bare_repository_unsupported`), computes canonical `key`, `name`, `root_path`, `is_git`, and looks up any existing `projects` row by `key` (returning `registered`, `has_setup_script`, `ready_worktrees_count`).
  - Performs **zero database writes**. Canceling **New chat** leaves no project record behind.
  - For an unregistered Git project targeted by **New chat**, ref listing and manual fetch call `POST /api/v1/web/git/refs` and `POST /api/v1/web/git/fetch` with `{ path: root_path }` (read-only). Persistence occurs ONLY upon the first committed action (`Add project`, `Start chat` in Main checkout, `CreateWorktree`, `UpdateSetupScript`, or `ImportExternalWorktree`).
- **Explicit registration (**Add project**, `POST /api/v1/web/projects`)**:
  1. Runs the same canonical resolution (`ResolveWorkingDirectory` -> `ResolveGitCommonDir` -> `ResolveMainCheckout`; rejects bare Git repositories with `422 bare_repository_unsupported`). Selecting a linked worktree or subdirectory resolves to the repository's canonical main checkout root.
  2. Checks `projects` on the writer: if already present with `explicit = 1`, returns `409 Conflict` (`project_already_exists` carrying `existing_project`); if present with `explicit = 0`, promotes `explicit = 1`; otherwise inserts a new row (`explicit = 1`). Calls `live.NotifyWorkspaceChanged()`.
  3. `GET /api/v1/web/directories?check_projects=true` threads `checkProjects` from `controller/web/directories.go` through `usecase/workbench/directories.go` to mark child entries whose canonical path or Git common dir matches an `explicit = 1` project with `already_added: true`.
- **Automatic registration on **New chat** and settings mutations**:
  - Managed chat launch (`ReserveChat`) atomically upserts `projects` (`explicit = 1`) via `workspacetx.UpsertManagedProjectTx` inside the same SQLite writer transaction as `orchestrators` creation (failing with `409 project_deleting` if `project_deletion_guards` is held).
  - External orchestrator registration (`usecase/orchestrator.Initialize`) remains unchanged so ephemeral ad-hoc external CLI folders never auto-pin.
  - `UpdateProjectSetupScript`, `CreateWorktree` (accepting either `project_key` or `project_path`), and `ImportExternalWorktree` resolve an active external-CLI project from `projects` or `navigation_roots` (or `project_path` for provisioning) and atomically upsert `projects` (`explicit = 1`) in their mutation transaction before writing worktrees or scripts.
- **Sidebar projection and pagination (`usecase/webmonitor.ListTasks`, `web/src/components/chats/useChatList.ts`)**:
  - When `query.Archived == false`:
    - Loads active task cards plus all persisted `projects` rows and each project's `ready_worktrees_count` (excluding `missing_on_disk` rows from ready counts) and `active_chats_count`/`archived_chats_count`.
    - Includes every persisted project satisfying `explicit || ready_worktrees_count > 0 || setup_script != ""` in `WebTasksResponse.projects`. Emits true zero-chat projects as `WebTaskGroup{ Key: p.Key, Count: 0 }` under either sort when active-workflow and checkout filtering are off and the project and text filters match the project.
  - Both active and archived views group by canonical project key, sort chats by `created_at DESC` then ID descending, and apply project sort before pagination. `latest_chat` ranks populated sections by newest matched creation time (ties: case-insensitive name, then key) and puts the rest below in canonical order. `name` uses that canonical order for all projects: path-bearing first, then case-insensitive name and key. Unfiltered `WebTasksResponse.projects` choices use the same sort as `groups`.
  - Frontend `useChatList.ts` constructs `Project` sections by merging `groups` + `projects` metadata with loaded task cards: rendering `count === 0` sections immediately with `No chats yet`, keeping later-page `count > 0` sections unloaded until paginated (`Load more`), and gating `Chats.tsx`'s global empty/no-match panels on `groups.length === 0`.
  - Plain non-Git directories (`!project.is_git`) omit Git-only **Project settings** (`Worktrees` / `Setup script`) in their `⋯` menu, matching [mockup.html](mockup.html).
- **Project removal (`Remove project` vs `Delete project permanently`)**:
  - `GET /api/v1/web/projects/{projectKey}/summary` queries both `navigation_roots` and `projects` plus `worktrees` counts (`managed_worktrees_count` counting `creating`/`ready`, `external_worktrees_count`), succeeding cleanly for zero-chat persisted projects.
  - `DELETE /api/v1/web/projects/{projectKey}?scope=all&stop_active=...`:
    - `AdmitDelete` sets `Admission.ProjectKey = mo.Some(projectKey)` and `Admission.DeleteProjectRecord = true`, allows zero matched roots when `projectKey` exists in `projects` (never indexing empty slices), rejects with `409 managed_worktrees_remaining` (`managed_worktrees_count`) if any managed worktree is `creating`/`ready`, and inserts `projectKey` into TEMP `project_deletion_guards` (released on BOTH `FinalizeDelete` and `Abort`).
    - After draining any admitted tasks, `FinalizeDelete` revalidates on the writer that no new unadmitted tasks or managed worktrees appeared (returning `409` rather than deleting unreviewed additions), deletes task closure (if any), calls `workspacetx.DeleteProjectRegistryTx` to delete remaining `external`/`removed` `worktrees` rows and the `projects` row, releases `project_deletion_guards`, and returns `Deleted{ ProjectDeleted: mo.Some(projectKey), ... }`.
    - `usecase/lifecycle.DeleteProject` calls `live.NotifyWorkspaceChanged()` AFTER commit even when `len(deleted.TaskIDs) == 0` (and `NotifyTasksDeleted` when tasks existed). Frontend `useTaskLifecycle.ts` and `MonitorShell.tsx` accept `deleted_ids: []` with `project_deleted: true` cleanly.
  - `DELETE /api/v1/web/projects/{projectKey}?scope=archived` deletes only archived tasks and never deletes the `projects` row or blocks on managed worktrees.

### 5. Git Infrastructure Adapter, Unified Checkout Interpretation, and External Discovery (`FRQ.01`, `FRQ.02`, `FRQ.04`)

`internal/infra/gitworktree` is the single authoritative infrastructure owner for Git checkout inspection, ref discovery, fetching, worktree add/remove, and setup script execution (strictly pure Git/filesystem facts; zero SQL queries, zero hardcoded provider lists):

- **Sanitized subprocess execution**: Every `git` invocation uses `exec.CommandContext` with explicit argument slices (never shell interpolation), `--` end-of-options separators before branch names and paths, stripped `GIT_*` env vars, `GIT_OPTIONAL_LOCKS=0`, `LC_ALL=C`, `GIT_TERMINAL_PROMPT=0`, `Stdin = nil`, `--no-pager -c core.fsmonitor=false`, and explicit timeouts (`3s` local reads/status, `30s` remote fetch, `15s` worktree add/remove).
- **Single checkout interpretation (`InspectCheckout`)**:
  - Used consistently across `webmonitor.ListTasks`, `webmonitor.GetTask`, `workspace.ListWorktrees`, and `workbench.Reviewer` (via `RootCheckoutReader`), replacing legacy client-side `useBranches()` caching in `Changes.tsx`/`Chats.tsx`.
  - Checks `os.Stat(physicalCWD)`: if `os.ErrNotExist`, immediately reports `MissingOnDisk = true` without spawning `git`.
  - Walks upward from `physicalCWD` via `os.Lstat` to the nearest `.git` entry:
    - If `.git` is a regular file (`gitdir: <target>`): resolves `<target>` relative to the `.git` file's parent and checks whether `<target>/commondir` exists (standard Git linked-worktree invariant: `git init --separate-git-dir` and submodules do NOT share `project.git_common_dir` via a worktree `commondir`). Resolves `<commondir>` and compares canonically with `project.GitCommonDir` to classify **linked worktree** (`IsLinked = true`, `Root = dirOfDotGit`) vs **main checkout** (`IsLinked = false`, `Root = dirOfDotGit`).
    - If `.git` is a directory: classifies **main checkout** (`IsLinked = false`, `Root = dirOfDotGit`).
  - Reads `<gitdir>/HEAD` directly:
    - `ref: refs/heads/<branch>` -> live `Branch = Some(branch)`, `Detached = false`.
    - `ref: refs/heads/.invalid` (`reftable` storage stub) or ambiguous layout -> falls back to `git -C <root> symbolic-ref --short HEAD` / `rev-parse --abbrev-ref HEAD`.
    - Raw commit OID -> `Detached = true`, `Branch = None`.
  - `BranchAvailability(ctx, gitCommonDir, branch)` runs only on `GetTask` when `worktree.Removed == true && branch != ""`: checks `git --git-dir=<gitCommonDir> show-ref --verify --quiet refs/heads/<branch>` AND `git worktree list --porcelain -z` occupancy (including prunable entries) to return `{ Exists, Occupied }`.
- **Unified task-to-checkout association rule** (one shared pure helper used across `ListTasks`, `GetTask`, `?checkout=` filter, `Project settings -> Worktrees` counts, and `New chat -> Existing` counts):
  1. If `orchestrators.worktree_id IS NOT NULL`, the task binds permanently to that `worktrees` row (never rebound by path to another registration).
  2. Otherwise (`worktree_id IS NULL`: pre-upgrade chats, external sessions, forgotten external worktrees), resolve canonical checkout root via `InspectCheckout`:
     - Matches `project.root_path` -> **Main checkout** (`is_linked = false`).
     - Matches a live `ready` registered `worktrees.path` of the same `project_key` -> associated for observation, counts, and `?checkout=<worktree_id>` filtering without mutating `orchestrators.worktree_id` or auto-importing unregistered checkouts.
     - Matches another linked worktree of the same repository -> unregistered linked worktree (`is_linked = true`, `id = None`, `ownership = None`), displaying its live branch on the sidebar card while staying out of **Project settings -> Worktrees** and **New chat -> Existing**. (Per `FRQ.02` and `FRQ.04`, **New chat in this worktree** is omitted on unregistered linked worktrees until the operator explicitly imports them via **Project settings -> Worktrees**; clicking `+` on the chat opens **New chat** for the project rather than silently substituting Main checkout or auto-importing.)
  3. Distinguish missing subfolder vs missing linked worktree vs missing Main checkout: when `worktree_id IS NULL` and `physical_cwd` is missing on disk while `project.root_path` still exists and `physical_cwd` is lexically inside `project.root_path`, classify as a missing working directory (`removed = true`, `is_linked = false`, `branch_exists = false`) rather than a removed linked worktree.
  4. When `GetTask` observes a live branch on a registered `ready` worktree differing from `worktrees.last_known_branch`, `webmonitor` calls its narrow `BranchObservationStore.UpdateLastKnownBranch(ctx, worktreeID, branch)` port **after** the read snapshot closes (updating only while `status = 'ready'`, keeping `repository/inspection` strictly query-only). Stale `last_known_branch` is display/recovery evidence only and never authorizes branch deletion.
- **Per-`(repo, remote)` ref discovery and bounded fetch (`ListRefs` & `Fetch`)**:
  - `gitworktree.ListRefs` returns raw Git ref and raw checkout-occupancy facts (`git remote`, authoritative default branch resolution, single `git for-each-ref`, and NUL-delimited `git worktree list --porcelain -z`); `usecase/workspace` joins those raw occupancy paths against `repository/workspace` rows to classify `main_checkout`, `registered_worktree` (with `worktree_id`), or `external_worktree` (including `prunable` state).
  - **Authoritative default branch & merge target policy** (shared identically by ref listing, `Worktrees` preview, and removal admission):
    - Prefer remote `origin` if configured (else first sorted remote when remotes exist).
    - Resolve remote default branch strictly from `git symbolic-ref --short refs/remotes/<defaultRemote>/HEAD`, falling back only to explicit `<defaultRemote>/main` or `<defaultRemote>/master` when present. When `!has_remote`, check local `main` or `master` (or main checkout's current branch for picker default only, NOT as a guessed merge target unless `main`/`master` or explicit `base_ref`!).
    - Never use an arbitrary first ref as an authoritative default branch for branch-deletion eligibility; when no authoritative distinct merge target can be proven, `merged` and `can_delete_branch` stay `false`.
  - `Fetch` coalesces in-flight calls by **`(canonicalRepoRoot, remoteName)`**, executing `git -C <root> fetch --prune -- <remoteName>` with a `30s` timeout. Manual `↻` refreshes the preferred remote (or the currently selected remote ref's owning remote); provisioning fetches the exact owning remote of the selected `base_ref`.
  - On fetch failure, returns `502` with complete original Git stderr (untruncated) alongside `cached_refs: WebProjectGitRefs` so the UI shows the full error + Retry while allowing creation from cached refs (`fetch_before_create: false`).
- **Single authoritative external worktree import eligibility (`FRQ.04`, `FRQ.02`)**:
  - `gitworktree.ListLinkedWorktrees(ctx, repoRoot)` parses `git worktree list --porcelain -z` and returns raw linked worktree entries (`path`, `branch`, `detached`, `bare`, `prunable`, `locked`, `is_main`).
  - `repository/workspace` supplies active registered paths (`creating`/`ready`).
  - Known external-agent scratch path patterns (`/.claude/worktrees/`, `/.codex/worktrees/`, `/.cursor/worktrees/`, `/.opencode/worktrees/`, `/.gemini/worktrees/`) are injected into `usecase/workspace` from `internal/app` (`AGENTS.md` Principle 4).
  - `usecase/workspace` owns **one** `isImportEligible(...)` predicate evaluated identically by BOTH `DiscoverExternalWorktrees` AND `ImportExternalWorktree` (re-running live Git inspection at import time before writer `INSERT`):
    - Must be a linked worktree (`!is_main`, `!bare`, `!prunable`, `!detached`, non-empty `branch`, exists on disk, shares `project.git_common_dir`).
    - Must not match any `creating` or `ready` `worktrees.path`.
    - Must not match any injected known agent scratch path pattern.
  - Historical delegated subagent execution (`sessions.physical_cwd`) is intentionally **not** a permanent import veto: a subagent may legitimately work inside an operator's existing external worktree (or an imported worktree that is later forgotten and re-imported). Delegated-session exclusion remains strictly on **Recent** directory choices (`KnownDirectories`), while **Import external worktree** is an explicit operator selection filtered by live Git state, registration status, and known scratch locations.
  - Per `FRQ.02` and `FRQ.04`, import runs exclusively from **Project settings -> Worktrees**; **New chat** contains no import mutation or jump to **Project settings**.

### 6. Asynchronous Worktree Provisioning, Multiline Setup Scripts, and Launch Integration (`FRQ.02`, `FRQ.03`)

Worktree provisioning is decoupled from chat creation at the API boundary so slow fetches and multiline setup scripts run asynchronously, remain cancelable, retain complete failure diagnostics, and never create dangling chats on failure:

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
sequenceDiagram
    participant UI as New chat modal
    participant Web as controller/web
    participant WS as usecase/workspace
    participant Git as infra/gitworktree
    participant DB as SQLite
    participant WB as usecase/workbench

    UI->>Web: POST /api/v1/web/worktrees (operation_id, project, base_ref, ...)
    Web->>WS: StartProvision(req)
    WS->>DB: Upsert project (explicit=1) and insert creating row (unique path + intent)
    WS-->>Web: 202 Accepted (operation_id, phase=fetching)
    Web-->>UI: 202 Accepted

    par Async worker tracked in workspace shutdown WG
        opt fetch_before_create and remote ref
            WS->>Git: git fetch --prune <selected_remote>
        end
        WS->>Git: Resolve base OID, verify disjoint root, git worktree add
        opt run_setup_script and script configured
            WS->>Git: /bin/sh -c <script> (SUBFLEET_* env, pgid, full temp log)
        end
        alt Provisioning succeeds
            WS->>DB: UPDATE worktrees SET status=ready, clear creation fields
            WS->>Web: SSE workspace_changed (rev only)
        else Fetch, add, setup, cancel, or shutdown fails
            WS->>Git: Observe git worktree list; targeted remove if owned; CAS ref rollback after checkout gone
            WS->>DB: Delete creating row (or record cleanup_diagnostic if owned remove failed)
            WS->>Web: SSE workspace_changed (rev only)
        end
    and Polling and on-demand log read
        UI->>Web: GET /api/v1/web/worktree-operations/{opId}
        Web-->>UI: phase, status, worktree or error + has_output
        opt Failed with output
            UI->>Web: GET /api/v1/web/worktree-operations/{opId}/output
            Web-->>UI: Complete untruncated text/plain output
        end
    end

    opt Provisioning succeeded (retained in modal state for Step-2 retry)
        UI->>Web: POST /api/v1/web/tasks (worktree_id, physical_cwd, ...)
        Web->>WB: Execute(Create)
        WB->>DB: ReserveChat (verifies worktree ready and unguarded, writes worktree_id)
        WB-->>UI: 202 Accepted (WebReceipt)
    end
```

Detailed provisioning behavior:

1. **Idempotency, unified daemon shutdown ownership, and complete failure diagnostics**:
   - `StartProvision` requires a client-generated `operation_id`. Identical retries return the existing `ProvisionOperation`; conflicting payloads return `409 Conflict`.
   - `usecase/workspace.Service` owns an admission mutex, `shuttingDown` flag, active provisioning `cancel` map, and ONE shared `sync.WaitGroup` tracking **both** active provisioning goroutines and admitted Phase-3 detached worktree removals. During daemon shutdown (`internal/app/service.go`), `workspaceUC.BeginShutdown()` rejects new provisioning and removal operations (`503` / `ErrDaemonShuttingDown`) and cancels active provisioning contexts (killing running setup script POSIX process groups and awaiting exit), and `workspaceUC.Close(ctx)` waits for all provisioning rollbacks AND in-flight Phase-3 removals to finish SQLite finalization BEFORE `db.Close()`.
   - Complete combined stdout/stderr of setup scripts (and full fetch stderr when large) is streamed to `<state_dir>/tmp/worktree-ops/<operation_id>.log` (mode `0o600`, no truncation), served on demand via `GET /api/v1/web/worktree-operations/{operationId}/output` while `GET /api/v1/web/worktree-operations/{operationId}` stays compact (`phase`, `status`, `worktree?`, `error?`, `error_code?`, `has_output`, `output_bytes`, `output_preview?`). Terminal operations and their temp output files are evicted after a 15-minute TTL (returning `404 operation_not_found` after expiry).
2. **Storage containment, unique non-reusable path, and branch creation (`FRQ.01`, `FRQ.02`)**:
   - Before `git worktree add`, verify `DisjointDirectories(storageRootCanonical, projectRootCanonical)` and `DisjointDirectories(storageRootCanonical, gitCommonDirCanonical)`, create `<storageRootCanonical>/<project-slug>-<key-suffix>`, verify its canonical `ResolveWorkingDirectory` path is strictly inside `storageRootCanonical`, generate a high-entropy `worktreeID` (`wt_` + 16 hex chars from `crypto/rand`), construct `targetPath = filepath.Join(projectParent, fmt.Sprintf("%s-%s", branchSlug, worktreeID))`, and confirm `os.Lstat(targetPath)` returns `os.ErrNotExist`.
   - Insert the `worktrees` row (`status = 'creating'`, `path = targetPath`, plus `created_branch` when creating a new branch) BEFORE invoking Git! Because `taskroot.CheckCheckoutGuarded` excludes `status = 'creating'` paths and their descendants, no concurrent raw-path chat or delegated subagent can enter `targetPath` while setup is running.
   - **New branch mode** (`checkout_directly == false`, default):
     - Blank `branch_name` auto-generates `<prefix><short-id>` verified unused in local refs; explicit `branch_name` is validated via `git check-ref-format --branch` and rejected synchronously (`409 branch_already_exists`) if a local branch already exists.
     - Resolves the exact `<baseRef>` commit OID, records `created_branch` and `created_branch_oid` on the `creating` row before `git worktree add`, and runs `git -C <root> worktree add --no-track -b <newBranch> -- <targetPath> <resolvedBaseRef>`.
   - **Direct checkout mode** (`checkout_directly == true`, non-default branches only):
     - **Evaluate occupancy FIRST** for BOTH remote and local selections: if the branch's short local name is already checked out anywhere (Main checkout, registered worktree, or unregistered external worktree, including prunable entries), reject synchronously with `409 branch_already_checked_out` carrying `occupancy: WebBranchOccupancy` so **New chat** always renders the approved occupied-branch recovery actions (matching [mockup.html](mockup.html))!
     - Only when the branch is **unoccupied**:
       - For a remote-only ref (`<remote>/<short>` with `has_local == false`): runs `git -C <root> worktree add --track -b <short> -- <targetPath> refs/remotes/<remote>/<short>`.
       - For a remote ref whose short name already exists as an **unoccupied** local branch (`has_local == true`): rejects with `409 local_branch_exists` (explaining clearly to select that branch under `Local` or create a new branch off the remote ref so local work is never silently reset or checked out stale).
       - For an unoccupied local branch: passes the validated short local branch name (never `refs/heads/<name>`, which detaches `HEAD`) to `git -C <root> worktree add -- <targetPath> <localBranch>`.
3. **Multiline shell setup script execution (`FRQ.03`)**:
   - Executes `/bin/sh -c <setup_script>` directly (no trust prompts) inside `targetPath` when the project has a non-empty `setup_script` and `run_setup_script != false`, with `SUBFLEET_ROOT_PATH=<project.RootPath>`, `SUBFLEET_WORKTREE_PATH=<targetPath>`, `SUBFLEET_BRANCH=<branch>`, `SUBFLEET_PROJECT_NAME=<project.Name>`, stripped `GIT_*` vars, `SysProcAttr{Setpgid: true}`, and a `5m` timeout.
   - Cancellation (`DELETE /api/v1/web/worktree-operations/{operationId}`), timeout, or daemon shutdown kills `-pgid` and waits for child exit before starting cleanup.
4. **Unified observed-Git-state rollback (`FRQ.03`)**:
   - Shared across fetch/add/setup failure, cancellation, and startup `SweepInterruptedWorktrees`:
     1. Inspect live `git worktree list --porcelain -z` for `project.RootPath` (do NOT trust whether `git worktree add` returned exit 0, because a failing `post-checkout` hook can return exit 1 while still leaving a registered worktree and branch!).
     2. If `targetPath` is positively listed as a linked worktree of `project.git_common_dir`:
        - Verify `IsStrictlyInside(physical(targetPath), storageRootCanonical)` AND verify no other checkout root (from Git list or live registered `worktrees`) is nested strictly inside `targetPath`.
        - Run targeted `git -C <root> worktree remove -f -- <targetPath>` (single `-f`, never `-f -f`).
        - If removal fails: **retain** the `creating` row with `cleanup_diagnostic` set (and surface the cleanup error alongside the primary error) so the owned worktree is never silently orphaned out of UI/project-deletion visibility!
     3. If `targetPath` is NOT listed as a linked worktree of `project.git_common_dir`: touch ZERO files on disk (preserving any unrelated/foreign directory).
     4. Only AFTER confirming `targetPath` is absent from `git worktree list --porcelain -z` and `created_branch` is not checked out in any worktree: if `created_branch != ""` and `created_branch_oid != ""`, run atomic CAS `git -C <root> update-ref -d refs/heads/<created_branch> <created_branch_oid>` (preserving commits if the setup script advanced the branch before failing!).
     5. Delete the `creating` row once verified clean (or when never registered in Git).
5. **Two-step launch & Step-2 retry boundary (`usecase/workbench`, `Launch.tsx`)**:
   - `WebWorkspace` (and `WebCreateTask`, which extends `WebWorkspace`) carries optional `worktree_id?: string` (hashed into `workbench.intent`).
   - `Launch.tsx` retains `{ provisionedWorktree }` in modal state once provisioning reaches `succeeded`: if `POST /api/v1/web/tasks` fails (for example, stale catalog revision), retrying submits ONLY `POST /api/v1/web/tasks` for that `worktree_id` without re-creating the worktree or re-running the setup script.

### 7. Guarded Managed-Worktree Removal, Forget, and Read-Only Historical Chats (`FRQ.07`, `NRQ.03`)

- **`Forget` for `external` worktrees (`POST /api/v1/web/projects/{projectKey}/worktrees/{worktreeId}/forget`)**:
  - Synchronous `200 OK` returning `{ worktree_id, forgotten: true }`. Verifies `ownership == 'external'` (`409 worktree_not_external` otherwise), deletes the `worktrees` row (`orchestrators.worktree_id` becomes `NULL` via `ON DELETE SET NULL`), touches zero files and runs zero Git commands, and calls `live.NotifyWorkspaceChanged()` + `live.NotifyTasksChanged(affectedTaskIDs)`.
- **Guarded disk removal for `managed` worktrees (`DELETE /api/v1/web/projects/{projectKey}/worktrees/{worktreeId}`)**:
  - Query parameters: `force_discard_uncommitted?: boolean`, `delete_branch_name?: string`, `expected_branch_oid?: string` (binding branch-deletion consent to the exact reviewed branch name and tip SHA).
  - **Phase 1 — Reversible writer admission (`repository/workspace.AdmitWorktreeRemoval`)**:
    - Checks `shuttingDown` first (`503` if shutting down).
    - Inside one SQLite writer transaction:
      - Verifies `worktrees` row exists for `projectKey`, `ownership == 'managed'`, `status == 'ready'` (also permits retrying cleanup on a failed `creating` row that has `cleanup_diagnostic`!).
      - Calls `CheckoutWorkStore.InspectCheckoutWork(ctx, tx, wt.Path, wt.ID)` matching by canonical checkout path prefix (`path == wt.Path || strings.HasPrefix(path, wt.Path + sep)`) across `orchestrators`, ALL `sessions` (regardless of owning root), and `launch_reservations.physical_cwd`:
        - If ANY managed chat has `HasWork()`, ANY delegated session is `starting`/`running`/pending phase, OR ANY `launch_reservations` targets `wt.Path` -> rolls back and returns `409 worktree_active_work` (`{ running_chats, active_subagents }`).
      - Checks no active `task_lifecycle_guards` or running `branch.Stop` conflicts with the matched idle roots; inserts `(wt.ID, wt.Path)` into TEMP `worktree_removal_guards` (`409 worktree_busy` if already guarded). Writes NO durable stop receipts in Phase 1.
      - Registers a `defer` using `context.WithoutCancel(ctx)` to release `worktree_removal_guards` on any Phase-2 error return.
  - **Phase 2 — Fallible Git preflight (holding ONLY reversible TEMP guard)**:
    - Verifies canonical containment: `wt.Path` is strictly inside `storageRootCanonical` and disjoint from `project.RootPath` and `project.GitCommonDir`. When `wt.Path` exists on disk, resolves kernel physical path via `ResolveWorkingDirectory(wt.Path)` and requires `physical == wt.Path` AND `IsStrictlyInside(physical, storageRootCanonical)` (`403 worktree_outside_storage_root` otherwise).
    - Inspects `git worktree list --porcelain -z` for `project.RootPath` AND live `ready`/`creating` `worktrees.path` across all projects:
      - **Nested checkout guard**: rejects with `409 worktree_contains_nested_checkout` if ANY other Git worktree or live registered checkout root lies strictly inside `wt.Path` (`IsStrictlyInside(otherRoot, wt.Path)`), guaranteeing parent removal can never erase a nested external checkout even under an ignored directory!
      - If `wt.Path` exists on disk: requires positive linked-worktree registration (`!is_main`, `!bare`, matching canonical path) and rejects `locked` worktrees with `409 worktree_locked`.
      - Runs `gitworktree.InspectWorktreeStatus` (respecting `hostfile` protected-path policy; rejects `409 worktree_status_restricted` if protected exclusions prevent proving cleanliness):
        - Standard Git cleanliness gate (`FRQ.07`): `modified_count` (tracked edits/conflicts), `untracked_count` (non-ignored untracked files), and `dirty_submodules` require `force_discard_uncommitted == true` (`409 worktree_dirty` carrying exact counts otherwise).
        - Ignored local files (e.g. `.env`, `node_modules/`, `dist/`): surfaced via `ignored_present: boolean` (`git status --ignored=matching` summary) for a quiet informational reminder in the Remove confirmation dialog without requiring a dirty-discard checkbox.
        - Unpushed commits (`unpushed_count`) and detached unreferenced commits (`detached_unreferenced_commits`): computed per Section 5's authoritative branch policy and surfaced in the Remove confirmation dialog.
      - If `wt.Path` is already missing on disk (external `rm -rf` or external `git worktree remove`): skips cleanliness checks and marks reconciliation mode (targeted `git worktree remove` if Git still lists a prunable entry, or DB-only reconciliation if Git already unregistered it).
    - If `delete_branch_name` is supplied (requires non-empty `expected_branch_oid`):
      - Verifies live `HEAD` of `wt.Path` (only when `wt.Path` exists on disk; stale `last_known_branch` alone never authorizes branch deletion) is `refs/heads/<delete_branch_name>` at `<expected_branch_oid>` (`409 worktree_branch_changed` if switched/committed since preview).
      - Applies Section 5's single authoritative merge & default-branch policy: requires a distinct authoritative `<mergeTargetRef>` (never `refs/heads/<delete_branch_name>` itself!), verifies `CanDeleteBranch(delete_branch_name, defaultBranch, merged, occupiedElsewhere)` via `git merge-base --is-ancestor <expected_branch_oid> <mergeTargetRef>` (`409 branch_protected` or `409 branch_not_merged` otherwise).
  - **Phase 3 — Irreversible teardown and commit (registered in `workspace` shutdown WaitGroup and detached via `context.WithoutCancel(ctx)`)**:
    - If any matched idle `Ready` managed chat handles or retained-but-inactive delegated sessions exist in `wt.Path`, admits their drain via `CheckoutWorkStore.AdmitCheckoutDrain`, calls `ExecutionReleaser.ReleaseTasks` strictly for those checkout-local members (never unrelated siblings in other checkouts), and re-verifies zero active/retained handles remain on the writer before touching disk.
    - Executes targeted Git removal strictly through Git (no global `git worktree prune`, no `-f -f` bypassing locks, no manual deletion of `.git/worktrees/*` private metadata):
      - Existing clean directory: runs `git -C <project.RootPath> worktree remove -- <wt.Path>`.
      - Existing dirty directory (with `force_discard_uncommitted == true`): runs `git -C <project.RootPath> worktree remove -f -- <wt.Path>` (single `-f` discards dirty changes while still respecting Git locks; any Git lock or submodule refusal surfaces cleanly with its original Git stderr, leaving registry and branch intact!).
      - Missing directory with stale prunable Git entry: runs targeted `git -C <project.RootPath> worktree remove -- <wt.Path>` (verified on Git 2.53.0 to remove only that stale entry without pruning unrelated entries and while still respecting locks).
      - Missing directory already unregistered in Git: skips Git removal cleanly.
    - **Immediate registry commit**: Inside one SQLite writer transaction (`FinalizeWorktreeRemoval`), sets `worktrees.status = 'removed'`, `removed_at_ms = now`, updates `last_known_branch`, and releases `worktree_removal_guards` + any drain guards. Immediately calls `live.NotifyWorkspaceChanged()` and `live.NotifyTasksChanged(affectedTaskIDs)`.
    - **Separate optional branch deletion**: Only AFTER registry finalization commits and after re-verifying `<delete_branch_name>` is not checked out in any remaining worktree, runs atomic CAS `git -C <project.RootPath> update-ref -d refs/heads/<delete_branch_name> <expected_branch_oid>`. If this succeeds, emits a follow-up `live.NotifyWorkspaceChanged()` + `live.NotifyTasksChanged(affectedTaskIDs)` so open tabs immediately remove the `New chat on <branch>` shortcut; if it fails, returns `200 OK` `{ worktree_id, removed: true, branch_deleted: false, branch_delete_error: "<complete git stderr>" }` so disk state, DB state, and UI tabs never diverge.
- **Authoritative read-only history across all execution transitions (`FRQ.07`)**:
  - **Single execution-transition gate**: Applies to `Open`, `Send`, `Queue`, `Steer`, `Native`, `Resume`, `Edit` (when releasing/claiming queued input), `CancelEdit` (which can release an edit hold and claim queued input!), and workflow activation/change on a removed checkout.
    - Checked in `workbench.Execute` (strictly AFTER `ReadReceipt` replay so idempotent retries still replay!) AND enforced authoritatively on the SQLite writer inside `repository/execution` (`ReserveChat`, `ChangeChat`, `ReserveLaunch`, `CreateSession`, `AdmitAttempt`), checking durable `worktrees.status == 'removed'`, TEMP `worktree_removal_guards`, and `worktrees.status == 'creating'`, plus physical missing-directory verification in the execution/workspace boundary before spawning a process or startup recovery (preserving readable history without faking `chat.Failed`).
    - Non-executing reads and lifecycle actions (transcript reads, `Stop`, `Archive`, `Restore`, `Delete permanently`) remain fully allowed.
  - **Capability projection**: `controller/web/commands.go` and `controls.go` derive `can_send = false`, `can_open = false`, `can_queue = false`, `can_steer = false`, and `can_select_workflow = false` from the single `worktree.Removed` fact, and `TaskActivity.tsx` renders `RemovedWorktreeBar` (for both managed and external removed-worktree chats; when archived, `ArchivedBar` takes precedence with removed context). When `worktree.branch_exists` is true, `RemovedWorktreeBar` renders **`New chat on <branch>`** opening `Launch.tsx` pre-filled via `LaunchPreset` (setting `checkoutDirectly: !worktree.branch_occupied`).

### 8. Review Panel Deduplication, Dynamic Checkout Labels, and Recent Directories (`FRQ.04`, `FRQ.06`)

- **Review panel (`internal/usecase/workbench/review.go`, `web/src/components/changes/Changes.tsx`)**:
  - `Reviewer.Changes` authorizes and resolves `selected := origins[i]` **first** (preserving exact index and `session_id` authorization on both success and error paths, and keeping `GetDiff`'s `expectedRoot` precondition intact).
  - Resolves the root checkout's branch label (`root_branch`) and path (`root_path`) via `workbench.RootCheckoutReader` (implemented by `internal/infra/gitworktree`) while keeping `projectdir.Review` as sole owner of `workbench.ReviewFiles` (preserving protected-path exclusions), returning `root_branch` and `root_path` on `WebChanges` and `WebReviewError`.
  - Deduplicates **display rows only** in `result.Workspaces` (always preserving the selected origin's entry when inspecting an alternate checkout):
    - Live subagent origins whose canonical `root` equals the root task's `root` are excluded from alternate checkouts.
    - Distinct alternate live checkout roots collapse to one `WebReviewWorkspace` per unique canonical `root`, retaining one representative `session_id`, `branch`, `shared: count > 1`, and `session_count`.
    - Missing-directory subagent origins (`ErrMissingDirectory`) collapse best-effort by unique `physical_cwd` under collapsible **Removed subagent checkouts**.
  - `Changes.tsx` renders **Subagent checkouts** and **Removed subagent checkouts**, labels the return button `Back to <root_branch>` (falling back to the root checkout basename when detached or non-Git, never hardcoded `"Main repo"`), and removes the legacy client-side `useBranches()` cache.
- **Clean `KnownDirectories` (`internal/repository/inspection/workbench.go`, `internal/usecase/workbench/service.go`)**:
  - Restricts SQL to top-level `orchestrators WHERE parent_session_id IS NULL`, ownerless standalone `workflow_runs WHERE session_id IS NULL AND orchestrator_id IS NULL`, and `projects.root_path` (excluding all delegated `sessions` and child `orchestrators`).
  - `workbench.LaunchOptions` filters out missing paths via `DirResolver.FilterExistingDirectories` implemented in `internal/infra/projectdir`.

### 9. Real-Time Multi-Tab Synchronization (`FRQ.08`)

- **`internal/usecase/live` & `internal/usecase/webmonitor/stream.go`**:
  - Adds a cursor-free global workspace invalidation channel (`workspaceRev int64`, `workspaceWake chan struct{}`) updated by `NotifyWorkspaceChanged()` on every project or worktree registry mutation (add/remove project, save setup script, worktree ready/failed/imported/forgotten/removed, and optional post-removal branch deletion).
  - `transcriptStream` emits `event: workspace_changed` with payload `{"rev": <int64>}` (never carrying operation output).
  - For worktree removal (after disk commit, and again if optional branch deletion succeeds) and `Forget`, the use case also calls `live.NotifyTasksChanged(affectedTaskIDs)` so any tab viewing an affected chat receives `task_changed` immediately.
- **`web/src/state/fleetRefresh.ts` & `web/src/state/useWebStream.ts`**:
  - Defines ONE explicit query-family refresh matrix inside `FleetRefreshCoalescer` using the real query keys:
    - **`fleet_changed`** invalidates: `['tasks', 'task', 'outcomes', 'stopScope', 'worktreeCounts']` (where `'worktreeCounts'` queries `?include_status=false` ONLY — NEVER `?include_status=true`!).
    - **`workspace_changed`** invalidates: `['projects', 'project', 'worktrees', 'worktreeCounts', 'allWorktrees', 'directories', 'launch-options', 'gitRefs', 'changes', 'tasks', 'task', 'projectSummary']` (preserving unsaved dirty edits in **Setup script**!).
    - **SSE `onopen` reconnect** invalidates BOTH sets.
  - **Live counts inside **Project settings -> Worktrees****: the Worktrees tab subscribes to both `['worktrees', projectKey, 'status']` (heavy Git status, refreshed only on open, explicit Refresh, or `workspace_changed`) and `['worktreeCounts', projectKey]` (lightweight `?include_status=false`, refreshed on both `fleet_changed` and `workspace_changed`), overlaying live `chat_count` and `running_count` cleanly without triggering `git status` probes on chat streaming bursts.
  - `ProjectSummary` in `useTaskLifecycle.ts` refreshes on menu open and subscribes to `projectSummary` invalidation on `workspace_changed`.

### 10. Operator Web API Contract (`api/operator/main.tsp`)

All new and modified routes live in `api/operator/main.tsp` under `/api/v1/web/` with `@tag("web")` and generate Go server/client types and TypeScript schemas via `task generate`:

| Method & Route | Operation ID | Purpose & Key Responses |
|---|---|---|
| `GET /api/v1/web/projects` | `GetProjects` | List visible/persisted projects (`key`, `name`, `root_path`, `is_git`, `explicit`, `has_setup_script`, counts; omits `setup_script` body). |
| `POST /api/v1/web/projects/inspect` | `InspectProjectPath` | Read-only canonical folder inspection (`{ path }` -> `200 WebProjectInspection` \| `400` \| `422 bare_repository_unsupported`); zero DB writes. |
| `POST /api/v1/web/projects` | `AddProject` | Register host folder (`{ path }` -> `201 WebProject` \| `400` \| `409 project_already_exists` \| `422 bare_repository_unsupported`). |
| `GET /api/v1/web/projects/{projectKey}` | `GetProject` | Fetch full project detail including `setup_script?: string` for **Project settings**. |
| `PUT /api/v1/web/projects/{projectKey}/setup-script` | `UpdateProjectSetupScript` | Save or clear multiline shell setup script (`{ setup_script }` -> `200 WebProjectDetail` \| `404` \| `409 project_deleting`). |
| `GET /api/v1/web/projects/{projectKey}/git-refs` | `GetProjectGitRefs` | Grouped `remote_branches`, `local_branches`, `default_ref`, `has_remote`, `main_checkout_branch`, behind counts, and branch occupancy map. |
| `POST /api/v1/web/projects/{projectKey}/git-fetch` | `FetchProjectGitRefs` | Per-remote single-flight bounded fetch (`{ remote? }` -> `200 WebProjectGitRefs` \| `502` `WebGitFetchError` carrying full stderr + `cached_refs`). |
| `POST /api/v1/web/git/refs` | `InspectGitRefsByPath` | Read-only ref discovery for an unregistered Git project (`{ path }` -> `200 WebProjectGitRefs` \| `400` \| `422`). |
| `POST /api/v1/web/git/fetch` | `FetchGitRefsByPath` | Read-only per-remote fetch for an unregistered Git project (`{ path, remote? }` -> `200 WebProjectGitRefs` \| `502` `WebGitFetchError`). |
| `GET /api/v1/web/worktrees` | `ListAllWorktrees` | Lightweight list of all ready live registered worktrees across projects (`{ id, project_key, branch, path, ownership }`, zero `git status`) for sidebar **Filters -> Checkout**. |
| `GET /api/v1/web/projects/{projectKey}/worktrees` | `GetProjectWorktrees` | Query `?include_status=false\|true`; returns `main_checkout` + registered `worktrees` (live `HEAD`, `missing_on_disk`, `cleanup_diagnostic?`, `chat_count`, `running_count`, and optional `status` including `ignored_present`, `unpushed_count?`, `detached_unreferenced_commits`, `locked`, `head_oid`, `merged`, `can_delete_branch`). |
| `POST /api/v1/web/worktrees` | `CreateWorktree` | Start async provisioning (`operation_id`, `project_key?` \| `project_path?`, `base_ref`, `branch_name?`, `checkout_directly?`, `run_setup_script?`, `fetch_before_create?` -> `202 WebWorktreeProvisionOperation` \| `400` \| `409` \| `422` \| `503`). |
| `GET /api/v1/web/worktree-operations/{operationId}` | `GetWorktreeOperation` | Poll async provisioning progress (`phase`, `status`, `worktree?`, `error?`, `error_code?`, `has_output`, `output_bytes`, `output_preview?` \| `404 operation_not_found`). |
| `GET /api/v1/web/worktree-operations/{operationId}/output` | `GetWorktreeOperationOutput` | Fetch complete untruncated setup/fetch output (`text/plain; charset=utf-8` \| `404`). |
| `DELETE /api/v1/web/worktree-operations/{operationId}` | `CancelWorktreeOperation` | Cancel in-flight provisioning and trigger observed-state cleanup (`200 WebWorktreeProvisionOperation` \| `404`). |
| `GET /api/v1/web/projects/{projectKey}/worktrees/discover` | `DiscoverExternalWorktrees` | On-demand filtered external Git worktree candidates (`candidates: [{ path, branch }]`). |
| `POST /api/v1/web/projects/{projectKey}/worktrees/import` | `ImportExternalWorktree` | Register an external worktree after re-verifying full server eligibility (`{ path }` -> `201 WebWorktree` \| `400` \| `409` \| `422`). |
| `POST /api/v1/web/projects/{projectKey}/worktrees/{worktreeId}/forget` | `ForgetExternalWorktree` | Unregister an `external` worktree without touching disk (`200 { worktree_id, forgotten: true }` \| `404` \| `409`). |
| `DELETE /api/v1/web/projects/{projectKey}/worktrees/{worktreeId}` | `RemoveManagedWorktree` | Guarded disk removal (`?force_discard_uncommitted&delete_branch_name&expected_branch_oid` -> `200 WebWorktreeRemoveResult { worktree_id, removed: true, branch_deleted, branch_delete_error?, affected_task_ids }` \| `403` \| `404` \| `409` `WebWorkspaceError` \| `503`). |

Structured error contracts and existing model updates:
- **`WebWorkspaceError`**: explicit typed error model (`code`, `error`, plus optional typed fields `managed_worktrees_count?`, `running_chats?`, `active_subagents?`, `modified_count?`, `untracked_count?`, `dirty_submodules?`, `ignored_present?`, `nested_checkout_path?`, `occupancy?`, `existing_project?`), decoded cleanly in `web/src/api/client.ts` separately from `WebReviewError` and `WebActiveWorkConflict`.
- **`WebGitFetchError`**: `502` payload carrying `{ code: "git_fetch_failed", error: string, cached_refs: WebProjectGitRefs }`.
- **`GET /api/v1/web/directories`**: adds optional `@query check_projects?: boolean` and optional `already_added?: boolean` on `WebDirectoryEntry`.
- **`WebTaskProject`**: adds `is_git: boolean` and `registered: boolean`.
- **`WebTask`**: adds optional `worktree?: WebTaskWorktree` (`id?`, `path`, `branch?`, `is_linked`, `ownership?`, `chat_count`, `removed`, `branch_exists?`, `branch_occupied?`).
- **`GET /api/v1/web/tasks`**: accepts optional `checkout` (`main` or a worktree ID) and `project_sort` (`latest_chat` by default, or `name`). `WebTaskGroup.key` and `WebTaskCard.group_key` are always canonical project keys.
- **`WebProjectSummary`**: adds `registered: boolean`, `managed_worktrees_count: integer`, `external_worktrees_count: integer`.
- **`DELETE /api/v1/web/projects/{projectKey}`**: returns `WebTaskDeleteResult` augmented with `project_deleted?: boolean`, and extends `409` with `WebWorkspaceError` for `managed_worktrees_remaining` / `project_deleting`.
- **`WebWorkspace` & `WebCreateTask`**: add optional `worktree_id?: string` (cleanly orthogonal to `RM20`'s planned `model?`/`thinking?` fields).
- **`WebChanges` / `WebReviewError`**: add `root_branch?: string`, `root_path?: string`, and optional `branch?: string` + `session_count?: integer` on `WebReviewWorkspace`.
- **`GET /api/v1/web/stream`**: documents and emits cursor-free `workspace_changed` (`WebStreamWorkspaceChanged { rev: int64 }`).

### 11. Web Workbench UI Architecture and Roadmap Compatibility (`FRQ.05`, `NRQ.01`, `NRQ.02`)

The implementation adapts the interaction model and zero-jump layout proven in [mockup.html](mockup.html) to Subfleet's live React + TanStack Query + Ant Design / `workbench.css` component stack while following [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md) and [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md):

- **Three separate, top-anchored dialogs** with uniform control heights:
  1. **`AddProjectModal.tsx`** (opened from `Folder+` beside the chat search field): reuses `GET /api/v1/web/directories?check_projects=true`, displaying `git` and `added` badges, disabling duplicate confirmation, and revealing the newly added project in the sidebar on success.
  2. **`ProjectSettingsModal.tsx`** (opened from project header `⋮ -> Project settings`; omitted for non-Git directories): zero cross-dialog links to **New chat**:
     - **`Worktrees` tab**: loads `GET .../worktrees?include_status=true` (delayed loading indicator for temporal stability) overlaid with live `worktreeCounts` (`?include_status=false`), includes an **instant search input** for 25+ worktrees (`NRQ.02`), pins Main checkout first without deletion controls, renders ready, `Missing on disk`, and any cleanup-failed managed/imported (`External` badge) worktrees in a bounded scrollable list with live branch, abbreviated path, chat/running counts, merged state, and cleanliness counts; provides inline **Import external worktree** sub-view (`←` back arrow, calling `GET .../discover` and `POST .../import`), **Forget** for external worktrees, and a dedicated **Remove worktree** confirmation dialog (matching [mockup.html](mockup.html) so the underlying **Project settings** modal geometry never shifts) displaying active-work block, dirty-files discard checkbox (for tracked/untracked/dirty-submodule changes), quiet informational note when `ignored_present` is true (`FRQ.07`), warning if detached unreferenced commits exist, and merged-only opt-in branch deletion checkbox bound to `(branch, head_oid)`.
     - **`Setup script` tab**: loads `GET .../projects/{key}`, provides a multiline monospace `<textarea>` preserving unsaved dirty drafts across background `workspace_changed` refreshes, documents `SUBFLEET_ROOT_PATH`, `SUBFLEET_WORKTREE_PATH`, `SUBFLEET_BRANCH`, and `SUBFLEET_PROJECT_NAME`, and provides explicit **Save**.
  3. **Updated `Launch.tsx` (**New chat**)**: pure chat launcher driven by a structured `LaunchPreset { projectKey?, cwd?, mode?, worktreeId?, baseRef?, checkoutDirectly? }` (replacing path-only `work.launchIn` across `useWorkbench.ts`, `MonitorShell.tsx`, and `Launch.tsx`), with zero worktree deletion, zero external import (`FRQ.02`), and zero script editor:
     - Static `New chat · <folder icon> <project name>` header from the launch preset; folder browsing belongs to **Add project**.
     - Single workspace mode segmented control (`Main checkout` | `New worktree` | `Existing (N)`) rendered only for Git repositories (omitted completely for non-Git directories).
     - Content-sized workspace at `top: clamp(14px, 8vh, 60px)`. Header, Orchestrator controls, and mode tabs stay pinned across mode changes. Main checkout and non-Git launch do not reserve unused space:
       - `Main checkout`: shows current main checkout branch and path without changing Git state.
       - `New worktree`: bounded searchable grouped branch combobox (`Remote` above `Local`, instant search across 100+ branches), quiet manual `↻` refresh button beside it (omitted when `!has_remote`), optional **New branch name** input that stays mounted and becomes disabled during direct checkout, calm stale-local warning with one-click switch to upstream remote ref, single `Check out <branch> directly` checkbox for non-default branches (evaluating **occupancy FIRST** on both remote and local selections so occupied remote refs display `Use Main checkout` / `Use existing worktree` / `Create new branch instead`, or path + guidance to import via **Project settings -> Worktrees** for an unregistered external checkout per `FRQ.02`; showing the `local_branch_exists` guidance only when a same-name local branch exists and is unoccupied), and a single `Run project setup script` checkbox (checked by default) shown only when `has_setup_script === true`. Clicking **Start chat** runs async provisioning with inline progress in the workspace body, fetches complete untruncated failure output on demand if setup fails, and preserves `provisionedWorktree` for Step-2 task-creation retry if `POST /api/v1/web/tasks` fails.
       - `Existing`: bounded **searchable** list (`NRQ.02`) of live ready registered worktrees (`worktreeCounts` `?include_status=false`, excluding `missing_on_disk`), showing branch, path, `External` badge, chat count, and running count.
- **Sidebar (`Chats.tsx`, `ChatListControls.tsx`, `useChatList.ts`, `TaskLifecycleMenu.tsx`)**:
  - Uses server-ordered project sections in Chats and Archive. The **Sort projects** selector persists the chosen `project_sort` through `usePreference`. Search and **Add project** are the only controls in the active search row; the project header has fixed, quiet ghost slots for `+` and `⋮`.
  - Orchestrator cards use the shared `formatDateTime` and `formatFullDateTime` helpers for their creation-only timestamp and tooltip. Subagent timing remains unchanged.
  - Linked-worktree cards (`task.worktree?.is_linked`) render the branch name on its own dedicated full-width line directly below the title (struck-through muted style when `task.worktree.removed`), never colliding with workflow badges or future `RM31` stage chips; main-checkout cards omit checkout tags.
  - Text search matches `task.worktree.branch`; collapsible **Filters** drawer adds a searchable **Checkout** filter populated from `GET /api/v1/web/worktrees` (`All checkouts`, `Main checkout only`, or a specific registered worktree, scoped cleanly when a project filter is active).
  - Empty visible registered projects render `No chats yet` with `+` and `⋯` (`Project settings` for Git projects, `Remove project`); projects with chats show **Delete project permanently** and explain/disable deletion while `managed_worktrees_count > 0`.
  - Chat card `⋯` menu adds **New chat in this worktree** (only for live registered linked worktrees) or **New chat in Main checkout** (for main-checkout chats); unregistered linked worktrees omit **New chat in this worktree** until imported via **Project settings -> Worktrees**.
- **Open chat (`TaskHeader.tsx`, `TaskActivity.tsx`, `RemovedWorktreeBar.tsx`, `Changes.tsx`)**:
  - `TaskHeader` displays linked-worktree branch text as plain metadata (`<branch> · <configuration> · <path>`), with full branch and path in the tooltip and a strikethrough when removed. The path truncates first. No branch chip or chat count is rendered. The separate quick `+` still opens **New chat** for the current checkout (or project for unregistered linked checkouts).
  - `TaskActivity`: renders `RemovedWorktreeBar` in place of `Composer` (and on external removed-worktree chats, respecting `ArchivedBar`) whenever `task.worktree?.removed` is true, showing `Worktree removed from disk · read-only` and (when `task.worktree.branch_exists`) a secondary `New chat on <branch>` shortcut.
- **Scrollbars**: use thin scrollbars with transparent tracks and rounded thumbs on bounded sidebar and dialog lists, including Existing, Project settings, Import external worktree, and DirectoryBrowser.
- **Roadmap compatibility**:
  - **`RM20`**: `Launch.tsx`'s `28px` fixed-height Model/Thinking bar sits cleanly beneath Orchestrator above the content-sized workspace; `WebCreateTask.worktree_id` is orthogonal to `RM20`'s `model`/`thinking` fields.
  - **`RM31`**: Single-level `Project -> Chat` grouping and the dedicated branch row avoid collisions with work stage chips and 2D project swimlanes.
  - **`RM32`**: Auto-archive touches only DB archive flags; registered and worktree-bearing projects remain reachable at `0` active chats.
  - **`RM33`**: `server.worktrees_dir` is startup-bound alongside `server.state_dir`, `server.worktree_branch_prefix` is live-reloadable in `config.yaml`, and reusable setup templates can later populate **Project settings -> Setup script**.
  - **`RM13` / `RM14`**: Anchor cleanly to `task.worktree.path` / `physical_cwd`, and future `RM13` PTY checks can plug into `usecase/workspace`'s removal preflight through a consumer interface.

### 12. Verification Strategy

- **Unit tests (`//go:build !integration`)**:
  - `internal/domain/workspace`: branch prefix validation, containment & disjoint-directory edge cases (`..`, `/wt` vs `/wt-2`, exact root match), and branch-deletion eligibility.
  - `internal/usecase/workspace`, `internal/usecase/workbench`, `internal/usecase/webmonitor`, `internal/usecase/lifecycle`: mockgen-generated consumer mocks verifying read-only inspect, async provisioning/cancellation/shutdown/observed-state rollback, Step-2 retry preservation, reversible removal preflight vs durable drain, nested-checkout refusal, partial removal success on CAS branch failure, external deletion reconciliation, authoritative import eligibility (including import -> subagent use -> Forget -> re-import), read-only history rejection (including `Resume`, held-queue `Edit`, and `CancelEdit`), zero-chat sidebar projection, and `Reviewer.Changes` selection safety.
  - `internal/controller/web`: HTTP status and structured `WebWorkspaceError` / `WebGitFetchError` mapping, `check_projects` directory forwarding, capability flag projection (`can_send`, `can_open`, `can_queue`, `can_steer`, `can_select_workflow`), and `workspace_changed` SSE wire encoding.
- **Integration tests (`//go:build integration`)**:
  - `internal/infra/gitworktree`: real local Git + multi-remote bare fixtures verifying `.git`/`commondir`/`HEAD` inspection (including `git branch -m`, detached HEAD, `git init --separate-git-dir`, submodules), `git worktree list --porcelain -z` with spaces/special chars, per-remote fetch coalescing across two remotes, remote-only tracking checkout, `--no-track` creation when local default lags `origin/master`, failing `post-checkout` hook rollback leaving zero orphaned worktrees/branches, offline fetch error preservation, multiline setup script with >64 KiB output (distinct start/end markers) + process-group kill on cancel + CAS branch rollback preserving commits, ignored `.env` + locked worktree refusal + nested external checkout refusal, authoritative distinct merge target (direct local checkout never self-merges, detached unreferenced commits detected), CAS `update-ref -d` when Main checkout is on a divergent feature branch, targeted missing-worktree unregistration preserving unrelated `.git/worktrees/*` prunable entries, and canonical storage-root / outside-repo refusal.
  - `internal/repository/workspace`, `internal/repository/execution` (including updating `internal/repository/execution/migrate_integration_test.go` for the new migration version), and `internal/app`: populated upgrade backfill (mixed external + managed history in both orders, archived roots, separate gitdir, non-Git), checkout-path-scoped admission interleaving (`ReserveChat`, subdirectory chat, main-root delegated subagent into `creating` and removing worktrees, `Resume` and `CancelEdit` after guard release), `project_deletion_guards` vs concurrent launch/provision during drain + `Abort` guard release, graceful shutdown draining both active setup scripts and detached Phase-3 removals before DB close, startup sweep of interrupted `creating` worktrees, and live multi-tab `workspace_changed` + `task_changed` SSE delivery (including post-branch-delete update).
- **End-to-end tests (`tests/` via `itestkit`)**:
  - Full request-to-persistence scenarios covering `FRQ.01`-`FRQ.09` and `NRQ.03` against local Git fixtures and controlled bare remotes (zero external network or real LLM keys).
- **Frontend tests (`web/`)**:
  - Vitest tests for the explicit refresh matrix (proving token streaming triggers zero `include_status=true` calls while updating live `worktreeCounts` in Settings, and `workspace_changed` refreshes open `Existing`, `Settings`, `launch-options`, `directories`, `Changes`, and `ProjectSummary` while preserving dirty Setup script drafts), `Launch.tsx` modes/Step-2-retry/remote-occupied-shortcuts/unoccupied-same-name-local/remote-less/non-Git states, `ProjectSettingsModal` instant search + Remove dialog + `ignored_present` note, `Chats.tsx` zero-chat pagination + project sort + creation timestamps + branch row + all-project checkout filter, `RemovedWorktreeBar`, and `Changes.tsx` deduplication + dynamic return label.
  - Real browser Playwright verification measuring `getBoundingClientRect()` (stable header, Orchestrator and tab coordinates, natural **New chat** height, uniform controls and no unexpected overflow) across **New chat** and **Project settings** transitions at `1400px` and `1080px` in dark and light themes with 120+ branches and 25+ worktrees (`NRQ.01`, `NRQ.02`).
- **Out-of-scope defect noted during inspection**: `GetWebSession` (`internal/repository/inspection/webmonitor.go:18-45`) computes `project_key` from the top-level `sessions` row instead of the root `orchestrators` row; it is unrelated to worktree management and left unchanged.

## Performance and Resource Considerations

- **Navigation & sidebar reads (`GET /api/v1/web/tasks`)**: Live branch sync and missing-directory detection read `.git` / `<gitdir>/commondir` / `<gitdir>/HEAD` directly per unique checkout root (deduplicated across tasks sharing one worktree and performed outside the SQLite read snapshot), avoiding per-worktree Git subprocess spawning on every fleet refresh (falling back to `git` only on rare `reftable` or ambiguous layouts). `BranchAvailability` runs only on `GetTask` when `removed == true`. Performance at 25+ worktrees will be verified via integration benchmarks during implementation.
- **High-scale Git repositories (100+ branches, 25+ worktrees)**:
  - `GET /api/v1/web/worktrees` and `GET .../worktrees?include_status=false` skip `git status` entirely.
  - `GET .../worktrees?include_status=true` (fetched only while **Project settings -> Worktrees** is open) bounds parallel Git status probes (`4` workers, `3s` per-worktree timeout).
  - Explicit refresh separation keeps live `worktreeCounts` (`?include_status=false`) up to date during execution without re-running `git status` probes on chat streaming bursts.
  - Per-`(repo, remote)` single-flight fetch coalescing with a `30s` timeout prevents duplicate concurrent remote fetches.
- **Payload & bundle budgets (`AGENTS.md` Architecture Decision #8)**:
  - `GET /api/v1/web/projects` omits `setup_script` bodies, and `GET /api/v1/web/worktree-operations/{opId}` omits full command logs; both are fetched on demand.
  - `AddProjectModal` and `ProjectSettingsModal` can be lazy-loaded via `React.lazy` with `ChunkErrorBoundary` if needed to stay within the `task build-web` startup bundle budget.
- **Disk & process lifecycle**: Setup scripts run in detached POSIX process groups (`5m` timeout) and stream untruncated output to bounded-lifetime temp files under `<state_dir>/tmp/worktree-ops/` (swept on 15-minute TTL and daemon startup). Daemon shutdown cancels active scripts, kills process groups, and joins both provisioning rollbacks and admitted Phase-3 removals cleanly before closing SQLite.

## Rollout and Data Migration

- **Forward SQLite migration**: Adding `projects`, `worktrees`, `orchestrators.worktree_id`, and `launch_reservations.physical_cwd` is purely additive on existing `subfleet.db` files.
- **Automatic startup backfill**: On first startup after upgrade, Go startup backfill reduces all pre-existing `navigation_roots` by canonical `projectid.Key` and idempotently populates `projects` (`explicit = 1` whenever a project has any managed chat, `explicit = 0` for external-only projects) while resolving live main checkout paths cleanly and preserving ad-hoc external disappearance once archived/deleted.
- **Configuration compatibility**: `server.worktrees_dir` and `server.worktree_branch_prefix` are optional with safe defaults (`<state_dir>/worktrees` and `"wt/"`), requiring zero manual changes to existing `config.yaml` files.
- **Rollback**: Because Subfleet does not maintain backwards schema compatibility (`AGENTS.md` Architecture Decision #1) and Goose checks `current > target` at startup (`internal/repository/sqlite/migrate.go`), downgrading a migrated database requires restoring a pre-upgrade `subfleet.db` backup; worktree directories and Git branches on disk are standard Git linked worktrees that remain fully usable via Git CLI independently of Subfleet.

## Security Considerations

- **Filesystem deletion boundary (`NRQ.03`)**: Managed worktree disk deletion fails closed unless ALL checks hold:
  1. Database record confirms `ownership == 'managed'` and `status == 'ready'` (or failed `creating` with `cleanup_diagnostic`).
  2. Canonical physical path (verified via `O_PATH`/`O_DIRECTORY` kernel resolution when present, and lexical canonical containment when missing) is strictly inside canonical `server.worktrees_dir` and disjoint from `project.RootPath` and `project.GitCommonDir`.
  3. No other Git worktree or live registered checkout root lies strictly inside the target path (preventing recursive deletion of nested external checkouts).
  4. When present on disk, `git worktree list --porcelain -z` positively proves linked-worktree registration in `project.GitCommonDir` (`!is_main`, `!bare`, `!locked`).
  5. `external` worktrees and main checkouts have no disk deletion code path; `Forget` touches SQLite only.
  6. Git retains sole ownership of `.git/worktrees` administration and lock enforcement (no `-f -f`, no manual private metadata deletion), and branch deletion uses atomic CAS `git update-ref -d refs/heads/<branch> <expected_oid>` strictly after confirming the checkout is removed and the ref is unoccupied.
- **Setup script execution model**: Per [problem.md](problem.md) (`ASM.01`), Subfleet is a single-owner local developer tool; setup scripts are saved by the local operator in SQLite and execute directly as the daemon user without multi-user trust dialogs. Existing `server.web` transport protections (`ProtectWebHandler`) govern all new `/api/v1/web/...` endpoints.
- **Git command injection & environment isolation**: Every Git invocation uses explicit `exec.CommandContext` argument slices with `--` separators, `git check-ref-format --branch` validation, stripped `GIT_*` env vars, `GIT_TERMINAL_PROMPT=0`, and `Stdin = nil`.
- **Host file & credential boundaries**: Existing Antigravity protected-path deniers (`antigravity.NewAuthPathDenier`) apply to both `Review` and worktree cleanliness inspection (failing closed on restricted status rather than reporting clean); `Changes` / `Diff` continue authorizing alternate checkouts exclusively by server-resolved `session_id`.

## Overengineering and Overspecification Considerations

Every structural addition beyond the smallest change is weighed against real-operation harm and complexity:

- **Dedicated `projects` table + Go startup backfill**: Required by `FRQ.09` so projects own `setup_script` and survive `0` active chats without disappearing on archive; Go backfill is required because SQLite lacks SHA-256 to compute `projectid.Key`.
- **Checkout-path-aware `worktree_removal_guards`, `project_deletion_guards`, `creating`-path exclusion, and `launch_reservations.physical_cwd`**: Minimal additions (two tiny TEMP tables in `taskroot/guard.go` mirroring `task_lifecycle_guards` plus one nullable column on `launch_reservations`) preventing real concurrent races (subdirectory launches, main-root delegated subagents entering a worktree mid-setup or mid-removal, or concurrent project deletion) without introducing distributed locking or a 4th persistent worktree status.
- **Leaf `repository/workspace/workspacetx` SQL helpers**: Keeps peer transactional SQL writes (`ReserveChat` project upsert, `FinalizeDelete` project registry deletion) under one SQL owner with zero reciprocal repository imports, matching `repository/registration` precedent without a broader lifecycle refactor.
- **Atomic CAS `git update-ref -d` + separated disk/branch finalization**: Replaces `git branch -d` (which fails in ordinary parallel workflows when Main checkout is on a different branch) and avoids blind `git branch -D` while preventing split-brain registry state if branch deletion fails after disk removal.
- **Temp output file for untruncated provisioning logs**: Small per-operation file under `<state_dir>/tmp/worktree-ops/` with 15-minute TTL, avoiding both a durable log storage subsystem and silent truncation of root setup errors (`AGENTS.md` #4.2).
- **Explicit SSE query-family refresh matrix + lightweight `worktreeCounts` overlay**: Keeps live chat/running counts fresh in **Project settings -> Worktrees** without re-running `git status` on every streaming turn and without inventing a second streaming transport.
- **Explicitly omitted / accepted limitations**:
  - **Bare Git repositories**: Rejected with `422 bare_repository_unsupported` rather than adding a parallel `has_main_checkout` mode across projects, UI tabs, and `$SUBFLEET_ROOT_PATH` setup contracts.
  - **Unknown-origin external worktrees outside known agent scratch directories**: Because Git metadata does not record which tool created an arbitrary external worktree outside known scratch directories (`.claude/worktrees`, `.codex/worktrees`, etc.), Subfleet does not add an off-daemon creator-tracking mechanism or ban checkouts merely because a subagent worked inside them; **Import external worktree** relies on explicit operator selection after live Git, registration, and scratch-path filtering.
  - **Unregistered live linked checkouts**: **New chat in this worktree** is omitted until the checkout is explicitly imported via **Project settings -> Worktrees** rather than adding a 4th ad-hoc checkout launch mode or silently targeting Main checkout.
  - **Synchronous fast mutations vs async provisioning**: Only `CreateWorktree` (network fetch + arbitrary user shell script) uses `202 Accepted` + pollable operations; `RemoveManagedWorktree` uses `context.WithoutCancel` post-admission (tracked in `workspace`'s shutdown WaitGroup, matching `lifecycle.DeleteProject`), and fast DB/local calls (`AddProject`, `UpdateSetupScript`, `ImportExternalWorktree`, `ForgetExternalWorktree`) complete directly in one request.
  - **No filesystem watchers (`fsnotify`)**: External branch renames and deletions reflect on the next navigation/settings read or refresh (`scenarios.md` `FRQ.01`).
  - **Transient in-memory operation status (15-minute TTL)**: Once provisioning succeeds, the `worktrees` row is durable in SQLite; after daemon restart or TTL expiry, polling returns `404 operation_not_found` and the operator reconciles via the durable worktree list.
  - **No automatic `project_key` migration after `git init`**: A plain non-Git directory that later runs `git init` receives its canonical `git:` key per `projectid.Key`; the operator can add the Git project and remove the old non-Git entry.
  - **Squash-merged remote branches**: Cannot be proven merged via local `git merge-base --is-ancestor`, so Subfleet conservatively keeps the local branch by default (`FRQ.07`) rather than querying external Git hosting APIs.
- **Details intentionally left to the implementer**:
  - Exact internal file/helper decomposition inside `internal/usecase/workspace`, `internal/repository/workspace`, and `internal/infra/gitworktree` (keeping files under 500 lines per `AGENTS.md`).
  - Exact CSS class names, pixel heights, and Ant Design / existing primitive composition inside `AddProjectModal`, `ProjectSettingsModal`, `Launch.tsx`, and `RemovedWorktreeBar` as long as the anchored controls, natural launch height, uniform control heights, live chrome parity, and UI guidelines are verified in a real browser.
  - Exact provisioning polling interval (`300ms`-`500ms` backoff) and preview byte size on poll responses.

## Open Questions

No open questions.

## References

- [Problem Statement](problem.md) - Observed problems (`PRB.01`-`PRB.04`), evidence, and boundaries.
- [Requirements](prd.md) - Approved functional (`FRQ.01`-`FRQ.09`) and non-functional (`NRQ.01`-`NRQ.03`) requirements.
- [Test Scenarios](scenarios.md) - Observable end-to-end verification scenarios.
- [Glossary](terms.md) - Worktree and registered project terminology.
- [Conceptual UI Mockup](mockup.html) - Original visual reference; the requirements and UI architecture above define the refined sidebar and launch behavior.
- [Subfleet Architecture](../../../arch.md) - Clean Architecture layer rules, dependency direction, and component map.
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md) - Shared Web Workbench controls and navigation conventions.
- [UI Time and Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md) - Shared formatting, icons, disclosure rows, and metadata strip conventions.
- [Web Workbench Launch Controls Solution (RM20)](../web-workbench-launch-controls-and-workflow-descriptions/solution.md) - Coordinated `Launch.tsx`, `WebLaunchOptions`, `WebCreateTask`, and SQLite migration design.
- [Web Workbench Work Stages PRD (RM31)](../web-workbench-work-stages/prd.md) - Single-level `Project -> Chat` sidebar and 2D board compatibility constraints.
- [Web Workbench Configuration Problem Statement (RM33)](../web-workbench-configuration/problem.md) - Startup-bound config keys and future reusable worktree setup script templates.
