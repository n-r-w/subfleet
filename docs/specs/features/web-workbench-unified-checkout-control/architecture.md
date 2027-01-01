# Architecture: Unified Live Worktree Control and Local-First Diff Baselines

## Architectural Goals and Constraints

- **Goals:** Resolve [PRM.01 / PRM.02](problem.md) and satisfy [FRQ.01-FRQ.07 and NRQ.01-NRQ.03](prd.md) together with the approved [Target UI mockup](mockup.html) and [critical scenarios](scenarios.md):
  1. Discover and inspect all live repository worktrees (excluding rollback-owned non-ready managed worktrees) in both Chat Inspector and Project View without manual registry import (`FRQ.01`, `FRQ.04`).
  2. Coordinate **Changes**, **Files**, and **Terminal** (plus diff/file previews, editing, Git blame, code navigation, and live monitoring) under one active checkout with a single Inspector checkout bar in Chat view (`FRQ.02`, `FRQ.03`, `FRQ.05`).
  3. Retire the misleading shared-worktree warning (`FRQ.06`).
  4. Resolve default `Committed` comparison bases locally first for branches and worktrees without a distinct recorded creation base while preserving unpushed visibility on the local default branch itself and remote-targeted Hosted Review (`FRQ.07`).
- **Constraints:**
  - Preserve Subfleet's Clean Architecture dependency direction (`docs/arch.md`, `docs/guidelines/go-backend.md`): interfaces and contract types belong to their consumers, `internal/domain` holds pure zero-I/O rules, no cross-usecase import cycles, and no `ifaceguard` suppressions.
  - Keep `internal/usecase/checkout` as the single read-only checkout authorization and verified live-worktree discovery boundary across all Workbench consumers (`NRQ.01`), without mutating durable worktree tables or deleting unregistered directories on disk.
  - Co-deployed Web Workbench assets ship embedded in the single Go daemon binary; `/api/v1/web/...` requires no legacy backward-compatibility adapters (browser `localStorage` comparison-base keys stay naturally compatible).
  - Do not introduce new external libraries, SQLite tables, or background polling loops.

## Key definitions and abbreviations

See [terms.md](terms.md), [Subfleet glossary](../../../terms.md), [Web Workbench worktrees glossary](../web-workbench-worktrees/terms.md), and [Project Workspace terminology](../web-workbench-project-workspace/terms.md).

- **Checkout selector**: The optional discriminator specifying which checkout within a task or project is targeted: omitted (owner's root/main checkout), `session_id` (task subagent origin, preserving exact recorded CWD), `worktree_id` (registered project worktree), or `worktree_path` (canonical top-level root of an admissible live repository checkout).
- **Live checkout eligibility**: Pure domain predicate over a Git worktree inventory entry determining admissibility for live inspection (non-bare, non-prunable, non-scratch; excluding `main` only when already represented as the owner's root) or explicit import (inspection-eligible, non-main, checked out on a named branch).
- **Guarded worktree**: A managed worktree path currently in provisioning (`creating`), active removal, or non-ready cleanup state (`repository/taskroot/guard.go`), excluded from live `worktree_path` discovery and direct access until published as `ready`.

## System Context

- **System / Domain:** Subfleet local daemon (`internal/`) and embedded React/TypeScript Web Workbench (`web/`), connected over the co-deployed Operator Web HTTP/SSE/WebSocket contract (`api/operator/main.tsp`).
- **External systems:** Host Git CLI (`git worktree list`, `git rev-parse`, `git status`, `git diff`, `git for-each-ref`), host filesystem and OS file watchers (`fsnotify` / Darwin FSEvents via `infra/fswatch` and `usecase/liveworkspace`), local PTY processes (`usecase/terminal`), and external hosting CLIs (`gh`/`glab` for Hosted Review).
- **Responsibility boundaries:**
  - Git owns the authoritative inventory of live linked worktrees for a repository.
  - SQLite (`repository/workspace`) owns only explicit operator registrations (`projects`, `managed` and `external` `worktrees`) and provisioning/removal guards, never unregistered live worktrees.
  - `usecase/checkout` owns read-only checkout resolution, authorization, and verified live repository worktree discovery for all Workbench consumers (`workbench`, `workspace`, `filebrowser`, `webfile`, `terminal`, `gitops`, `liveworkspace`).
  - `domain/gitops` owns pure local-first comparison-base precedence over validated refs; `infra/gitworktree` and `infra/gitops` perform Git I/O and ref validation.
  - `web/` owns active checkout UI coordination, URL/history state, dirty-guard transitions, and viewport-fitted switcher presentation.

## Solution Overview

The architecture unifies checkout addressing, live worktree discovery, live monitoring, and local-first base resolution around six coordinated decisions without adding new layers, SQLite tables, or import cycles:

1. **Unified checkout selector (`worktree_path`) & single verified discovery owner in `usecase/checkout` (`DEC.01`, `DEC.02`):**
   - Extend checkout targets across `controller/web`, `usecase/checkout`, `usecase/workbench`, `usecase/filebrowser`, `usecase/webfile`, `usecase/gitops`, `usecase/terminal`, `usecase/liveworkspace`, and `usecase/workspace` (row status/monitoring) to accept optional canonical `worktree_path` mutually exclusive with `session_id` (tasks) and `worktree_id` (projects); extend `filebrowser` and `webfile` to accept task `session_id` as well (retaining exact member CWD for `session_id` origins while using canonical checkout root for `worktree_path`).
   - `usecase/checkout` owns BOTH per-request `worktree_path` verification AND verified live-checkout discovery, consumed through narrow consumer-owned ports by `usecase/workbench` and `usecase/workspace` (wired cleanly in `internal/app` because `checkout` is already constructed before `workspace`, with Go import direction `checkout -> workspace` creating zero cycles).
   - Verification checks: anchor repository `GitCommonDir` -> `DirResolver.ResolveWorkingDirectory` (host path protection & symlink-hop checks) -> `CheckoutGuarded(ctx, physical)` exclusion (blocking `creating` / rollback-owned / cleanup-failed managed worktrees) -> `ListLinkedWorktrees` membership passing `domain/workspace` eligibility -> live `InspectCheckout` matching exact canonical root and `GitCommonDir` (allowing the repository's `main` checkout as an alternate when a chat itself runs in a linked worktree). For direct operation admission (Changes, Diff, Save, GitOps, Files, Terminal, and watches — not roster listing), `usecase/checkout` also verifies `RootReader.Worktree(ctx, physical) == physical` so a checkout redirected via per-worktree `core.worktree` cannot run Files/Terminal in one directory and Git in another.
2. **Dedicated Chat checkout roster & opt-in Project unregistered discovery (`DEC.03`):**
   - Add `GET /api/v1/web/tasks/{id}/checkouts` on `web.ReviewUsecase` (`workbench.Reviewer`) returning root identity, optional `initial_git_error`, and deduplicated checkout rows where grouped subagent rows expose `session_ids: string[]` (so any member opening Subagent Detail maps unambiguously to its checkout without a separate synchronized `session_count`). `GET /api/v1/web/tasks/{id}/changes` becomes a pure single-checkout read (dropping `selected_only`, embedded `workspaces`, `WebReviewWorkspace.shared`, and `WebReviewError.workspaces`).
   - Extend `GET /api/v1/web/projects/{projectKey}/worktrees` (`ListProjectWorktrees`) with opt-in `include_unregistered?: boolean = false` (set `true` only by Project View, keeping `New chat`, chat badges, and delete modals strictly registration-only and isolated from Git discovery failures). When `include_unregistered=true`, return `unregistered_worktrees` (including active unbound external chat counts attributed by matching canonical root, and optional `unregistered_error` on partial failure without dropping registered rows). Retire `GET /projects/{projectKey}/worktrees/discover` while keeping `POST /projects/{projectKey}/worktrees/import` with fresh `EligibleForImport` verification.
   - Extend `GET /api/v1/web/projects/{projectKey}/checkout-status` and `liveworkspace` `kind: 'row'` interest with optional `worktree_path` (mutually exclusive with `worktree_id`), so unregistered rows in Project settings -> Worktrees receive independent incremental status updates without colliding with `main` or computing removal-only diagnostics.
3. **Demand-driven live inventory, active-checkout identity, and deletion watching (`DEC.04`):**
   - Introduce two narrow, non-recursive monitor interest kinds in `api/operator/main.tsp`, `controller/web`, `usecase/liveworkspace`, and `infra/projectdir/git_monitor.go`:
     - **`MonitorWorktrees` (`kind: 'worktrees'`, owner-anchored to `task_id` or `project_key`):** Backed by `ResolveWorktreeInventoryWatch` (taking a verified live working-tree anchor root from `checkout`, never an untagged metadata directory), watching ONLY `<git-common-dir>/worktrees` (`WatchModeNarrowDir`, marked as an optional child binding) when present, or existing `<git-common-dir>` (`WatchModeNarrowDir` with a pure zero-I/O `Hint` reacting to `worktrees` / Darwin parent-only events) when absent. To prevent false coverage failures on last-worktree removal and close the absent-to-ready race, `liveworkspace` reconciles `WatchLoss`/`WatchUnavailable` on the optional child binding via `recheckBindings` *before* publishing a coverage warning (suppressing the warning only when transitioning cleanly to the verified absent parent, while preserving genuine native failure and backoff when the still-existing child or parent fails), runs one bounded post-`WatchReady` confirmation when arming the absent parent (and after uncertain recovery or reveal), and consumes pending `recheck` requests on non-`gitBatch` interests without emitting spurious `Dirty` on unchanged healthy absent-parent rechecks (Darwin).
     - **`MonitorCheckout` (`kind: 'checkout'`, scoped to the active checkout selector — root, `session_id`, `worktree_id`, or `worktree_path`):** Backed by `ResolveCheckoutIdentityWatch`, watching ONLY two narrow targets when no full unpinned `kind: 'git'` watch is active (such as on `Terminal`, `Files`, or pinned-commit `Changes`): (a) the active checkout's admitted directory (`WatchModeNarrowDir` with `IgnoreHint` on ordinary child file writes, reacting solely to directory removal/replacement) and (b) its private Git `HEAD` file (`WatchModeNarrowFile` resolved via `--git-path HEAD`, when in a Git repo). When unpinned `Changes` holds `kind: 'git'`, fresh `Changes` responses bridge active branch/detachment changes and classified disappearance back to the displayed identity and lightweight roster without refetching rosters on ordinary file edits. Together, these detect both direct `rm -rf` disappearance for *any* active alternate (`session_id` or `worktree_path`) and external `git switch`/`detach` branch changes across all checkout-scoped tabs.
   - Roster eligibility and grouping also refresh from their true non-filesystem sources: existing `workspace_changed` SSE invalidates `taskCheckouts` (surfacing newly `ready` managed worktrees after setup scripts complete) and `useTaskCheckouts` keys on task member session IDs.
4. **Unified frontend checkout coordination & transition continuity (`DEC.05`):**
   - Make `useReview` own explicit Inspector selection (`sessionId` | `worktreePath` | explicit `root` while inside Subagent Detail) separate from implicit Subagent Detail default, deriving ONE effective `WorkspaceTarget` in `MonitorShell` before issuing `Changes`, `Files`, `Terminal`, `Diff`, `FileViewer`, `CodeNav`, `Blame`, `HostedReview`, or `liveworkspace` side effects.
   - Render one `InspectorCheckoutBar` directly above `Changes`, `Files`, and `Terminal` in Chat View (omitted on `Activity` and when zero live alternates exist and root is active), removing duplicate switcher/return/heading controls and `Shared worktree` notice from `Changes`.
   - In Project View, keep the header switcher as the single checkout switcher (grouped, searchable, viewport-fitted height without artificial pixel cap, wider natural trigger width), show selected-checkout active chat count only when non-zero, render inline **Unregistered worktrees** in `ProjectWorktreesPanel`, promote `worktreePath -> worktreeId` in place only when that path is still selected after inline `Import`, isolate `worktree_path` from unrelated task-root `useCheckoutRemoval` aliases, distinguish `Forget` from disk deletion, and retain missing `worktree_path` selections with disabled editor actions and live 1-click return even at zero remaining alternates.
5. **Domain-owned local-first comparison base (`DEC.06`):**
   - Extend `infra/gitworktree.ObserveRefs` to report `LocalDefaultRef` and `RemoteDefaultRef` without changing `authoritativeDefault` semantics used by worktree creation pickers or branch-deletion checks.
   - Place the pure comparison-base precedence rule in `internal/domain/gitops` (`ResolveComparisonBase`), called by `infra/gitops.InspectState` after validating refs: valid explicit manual request -> valid non-self recorded managed creation base (treating an implicit self-ref from direct local checkout as non-comparative) -> local default branch on non-default branches or detached `HEAD` (remote default fallback, then first available local branch) -> remote default branch on the local default branch itself (local fallback, then first available local branch). Hosted Review continues remapping inferred target names to the selected remote's observed tracking ref.

**What stays unchanged:** SQLite schema (no migrations), `New chat` provisioning/existing-worktree picker, sidebar checkout filters, managed worktree removal/guard semantics, `Activity` tab, and browser `localStorage` comparison-base storage keys.

## Components

- **`internal/domain/workspace`**:
  - *Purpose:* Pure workspace domain entities and live checkout eligibility predicates (`EligibleForInspection`, `EligibleForImport`).
  - *Dependencies:* Standard library and `mo.Option` only (zero I/O).
- **`internal/domain/gitops`**:
  - *Purpose:* Pure comparison-base precedence rule (`ResolveComparisonBase`) over validated ref inputs, separating comparison policy from Git I/O and from creation/deletion defaults.
  - *Dependencies:* Standard library and `mo.Option` only.
- **`internal/infra/gitworktree`**:
  - *Purpose:* Git worktree listing (`ListLinkedWorktrees`), checkout inspection (`InspectCheckout`), and ref observation (`ObserveRefs` returning `LocalDefaultRef` and `RemoteDefaultRef` alongside existing `DefaultRef`).
- **`internal/infra/gitops`**:
  - *Purpose:* Validates Git refs and delegates comparison-base selection to `domain/gitops.ResolveComparisonBase`, keeping commit history, diff, and blame reads unchanged.
- **`internal/infra/projectdir`**:
  - *Purpose:* Host directory policy resolution, project tree browsing, and Git watch binding discovery (`ResolveGitWatch` for checkout-local Git state, `ResolveWorktreeInventoryWatch` for absent/present `.git/worktrees` lifecycle transitions, and `ResolveCheckoutIdentityWatch` for narrow active-checkout existence and private `HEAD` observation).
- **`internal/usecase/checkout`**:
  - *Purpose:* Single authoritative read-only checkout verifier and live worktree discovery engine for tasks (`root` | `session_id` | `worktree_path`) and projects (`main` | `worktree_id` | `worktree_path`), excluding guarded (`creating`/removal/cleanup-failed) managed worktrees and isolating individually inadmissible siblings from inventory failure.
  - *Consumes:* `Repository` (`repository/workspace`), `ReviewOrigins` (`repository/inspection`), `DirResolver` & `RootReader` (`infra/projectdir`), `GitInspector` (`infra/gitworktree`), and configured `AgentScratchPatterns` wired once by `internal/app`.
  - *Provides:* `workbench.WorkspaceCheckouts`, `workspace.LiveWorktrees`, `gitops.CheckoutAuthorizer`, `webfile.RootVerifier`, `filebrowser.Workspaces`, `terminal.DirectoryResolver`, `liveworkspace.ReviewOwnerResolver`.
- **`internal/usecase/workspace`**:
  - *Purpose:* Registered project/worktree lifecycle (`ListProjectWorktrees` with opt-in `includeUnregistered`, active unbound external chat attribution, and partial-failure preservation; `CheckoutStatus` and `liveworkspace` row monitoring extended with `worktree_path`; `ImportExternalWorktree` with fresh `EligibleForImport` recheck). Retires `DiscoverExternalWorktrees` HTTP surface.
  - *Consumes:* `LiveWorktrees` (`usecase/checkout`), plus existing dependencies.
- **`internal/usecase/workbench`**:
  - *Purpose:* `Reviewer` implements `web.ReviewUsecase` — adds `Checkouts(ctx, taskID)` (projecting root, grouped subagent rows with `session_ids`, verified live repository worktrees including `main` when the chat root is linked, and removed subagent rows without `Shared`) and simplifies `Changes` to a single-checkout read.
- **`internal/usecase/filebrowser`, `internal/usecase/webfile`, `internal/usecase/terminal`, `internal/usecase/liveworkspace`, `internal/usecase/gitops`**:
  - *Purpose:* Thread the discriminated checkout selector through to `usecase/checkout`. `webfile` records full selector provenance (`kind`, `owner_id`, `session_id`, `worktree_id`, `worktree_path`, pinned `root`) on grants and revalidates checkout authorization on token read/watch/save/codenav; `terminal` verifies `worktree_path` live before listing or creating (preserving `CheckLaunchGuarded` and ID-based close of already-open tabs); `liveworkspace` routes `worktree_path` across `git`, `browser`, `row`, and `checkout` watches and adds dedicated `worktrees` inventory watches cleanly separated from checkout dirtiness.
- **`internal/controller/web` & `api/operator/main.tsp`**:
  - *Purpose:* Validate mutually exclusive selectors (`session_id` vs `worktree_path`; `worktree_id` vs `worktree_path`), add `GET /tasks/{id}/checkouts`, add `include_unregistered` and `unregistered_worktrees` on `GET /projects/{projectKey}/worktrees`, add `worktree_path` on `GET /projects/{projectKey}/checkout-status` and all checkout-scoped routes, remove `WebReviewWorkspace.shared`, `WebChanges.workspaces`, `WebReviewError.workspaces`, `selected_only`, and `GET /projects/{projectKey}/worktrees/discover`.
- **`web/` (Web Workbench Frontend)**:
  - *Purpose:* Single effective checkout resolution in `useReview`/`MonitorShell` feeding `Changes`, `Files`, `Terminal`, center inspections, code navigation, blame, and `useLiveWorkspace`; `InspectorCheckoutBar` in Chat View; grouped Project View switcher and inline `Unregistered worktrees` in `ProjectWorktreesPanel` with discriminated row-status keys (`main` | `id:` | `path:`) and seamless post-import promotion.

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
    subgraph web_ui["Web Workbench (web/)"]
        direction TB
        Shell["`**MonitorShell & useReview**
        Single effective WorkspaceTarget`"]
        ChatBar["`**InspectorCheckoutBar**
        useTaskCheckouts & switcher`"]
        ProjView["`**ProjectWorkspace & Worktrees**
        Header switcher, row status, inline Import`"]
        Panes["`**Changes, Files, Terminal**
        Shared active checkout consumers`"]
        Shell --> ChatBar
        Shell --> ProjView
        Shell --> Panes
    end

    Ctrl["`**controller/web**
    HTTP, SSE & WS validation`"]

    subgraph usecases["Daemon Usecases (internal/usecase/)"]
        direction TB
        WB["`**workbench.Reviewer**
        Checkouts, Changes, Diff`"]
        WS["`**workspace**
        Project roster, row status, Import`"]
        FB["`**filebrowser & webfile**
        Files, grants, blame, codenav`"]
        Term["`**terminal**
        CWD-scoped PTY pools`"]
        Live["`**liveworkspace**
        FS, Git & row watches`"]
        GitUC["`**gitops**
        Mutations & Hosted Review`"]
        CO["`**checkout**
        Single auth & verified live discovery`"]

        WB -->|"WorkspaceCheckouts"| CO
        WS -->|"LiveWorktrees"| CO
        FB -->|"Workspaces / RootVerifier"| CO
        Term -->|"DirectoryResolver"| CO
        Live -->|"ReviewOwnerResolver"| CO
        GitUC -->|"CheckoutAuthorizer"| CO
        Live -->|"RowResolver"| WS
    end

    subgraph domains["Domain Rules (internal/domain/)"]
        direction LR
        DomWS["`**domain/workspace**
        EligibleForInspection / Import`"]
        DomGit["`**domain/gitops**
        ResolveComparisonBase`"]
    end

    subgraph infra["Infrastructure (internal/infra/)"]
        direction TB
        GWT["`**gitworktree**
        ListLinkedWorktrees, ObserveRefs`"]
        GOps["`**gitops**
        Git I/O & ref validation`"]
        PDir["`**projectdir**
        Host policy & absent/present worktrees watch`"]
    end

    web_ui -->|"Operator Web API"| Ctrl
    Ctrl -->|"ReviewUsecase"| WB
    Ctrl -->|"ProjectUsecase"| WS
    Ctrl -->|"File/Grant ports"| FB
    Ctrl -->|"TerminalUsecase"| Term
    Ctrl -->|"Monitor ports"| Live
    Ctrl -->|"GitOps ports"| GitUC

    CO -->|"eligibility"| DomWS
    WS -->|"eligibility"| DomWS
    GOps -->|"precedence"| DomGit
    CO -->|"GitInspector"| GWT
    CO -->|"DirResolver / RootReader"| PDir
    WS -->|"GitAdapter"| GWT
    WB -->|"GitInspector"| GOps
    GitUC -->|"GitExecutor"| GOps
    GOps --> GWT
    Live -->|"GitWatchResolver"| PDir
```

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *Dedicated `GET /tasks/{id}/checkouts` endpoint and `include_unregistered` flag on `GET /projects/{projectKey}/worktrees`:* Prevents unrelated views (`Files`, `Terminal`, `New chat`, chat badges) from running heavy `git status` or unneeded Git inventory reads, while eliminating `selected_only`, `mergeSelectedWorkspaces`, `WebReviewError.workspaces`, and `GET /projects/{projectKey}/worktrees/discover`. Net reduction in code and failure coupling.
  - *Dedicated `MonitorWorktrees` (`kind: 'worktrees'`) and `MonitorCheckout` (`kind: 'checkout'`) narrow watches:* Separating repository membership (`worktrees`) and active-checkout existence + private `HEAD` (`checkout`) from full recursive `MonitorGit` avoids installing a full recursive working-tree watch (`git ls-files` + `.gitignore` + thousands of directory descriptors) on `Terminal`-only views, keeps branch labels live when switching branches in `Terminal`, detects `rm -rf` disappearance uniformly for both `session_id` and `worktree_path`, avoids refetching checkout rosters on ordinary source edits in `main`, and avoids invalidating sibling `MonitorRow` watches when unrelated worktrees are added. Reconciling optional-child loss before publishing failure and running one bounded post-`Ready` confirmation on the absent parent keep ordinary single-checkout repos and present/absent transitions clean with zero retry storms.
  - *Guard exclusion (`CheckoutGuarded`) on live `worktree_path` discovery/access:* Reuses the existing SQLite provisioning/removal guard with zero new storage so edits cannot land in a rollback-owned `creating` tree.
  - *Pure comparison-base rule in `domain/gitops`:* Keeps comparison policy separate from Git adapter I/O and prevents coupling with creation picker or deletion-safety defaults.
  - *Rejected/omitted heavy mechanisms:* No synthetic SQLite worktree rows, no opaque server token map, no background polling daemon, no cross-process OS locking, and no persistent registry for disappeared path-only terminal tabs.
- **Overall assessment:** Every added mechanism closes a verified real-operation failure mode while deleting legacy complexity (`selected_only`, `shared`, `worktrees/discover`). Combined complexity is well-justified (`DEC.01`-`DEC.06`).
- **Specification boundary:**
  - *Deferred to `solution.md`:* Exact TypeSpec schemas/endpoints, URL query parameter encoding and `useReview` state transitions, exact Go interface method signatures and error mappings, `fswatch` Darwin/Linux parent-event filter details, `webfile` grant struct changes, and frontend component/hook decomposition.
  - *Left to the implementer:* Private helper layout, test fixture organization, and CSS implementation matching the approved [Target mockup](mockup.html).

## Folder structure

Existing layered repository layout is preserved with no new top-level packages or architectural layers:

```txt
- api/operator/                   - TypeSpec contract (`main.tsp`) and generated OpenAPI/Go types
- internal/domain/workspace/      - Pure live linked-worktree eligibility predicates
- internal/domain/gitops/         - Pure local-first comparison-base precedence (`ResolveComparisonBase`)
- internal/usecase/checkout/      - Single checkout selector verification and verified live discovery
- internal/usecase/workbench/     - `Reviewer.Checkouts` (with `session_ids`) and single-checkout `Changes`/`Diff`
- internal/usecase/workspace/     - `ListProjectWorktrees` (`include_unregistered`), path-scoped `CheckoutStatus`/row watch, unbound active chat counts, `Import`
- internal/usecase/filebrowser/   - Checkout-aware project browsing, search, and decorations (`session_id` and `worktree_path`)
- internal/usecase/webfile/       - Full selector provenance on file grants, save revalidation, blame, and codenav
- internal/usecase/terminal/      - Live-verified `worktree_path` terminal lookup/create with existing guards and ID-based close
- internal/usecase/liveworkspace/ - Watch resolution for `worktree_path` across `git`, `browser`, `row`, and `checkout` interests, plus dedicated `worktrees` inventory watches with loss/ready reconciliation
- internal/usecase/gitops/        - Checkout authorization forwarding for `worktree_path`
- internal/infra/gitworktree/     - Local and remote default ref observation (`LocalDefaultRef`, `RemoteDefaultRef`)
- internal/infra/gitops/          - Ref validation delegating base selection to `domain/gitops`
- internal/infra/projectdir/      - Absent/present `.git/worktrees` watch (`ResolveWorktreeInventoryWatch`) and narrow active-checkout existence + private `HEAD` watch (`ResolveCheckoutIdentityWatch`)
- internal/controller/web/        - HTTP/SSE/WS validation, `ReviewUsecase.Checkouts`, and response mapping
- internal/app/                   - Wiring `AgentScratchPatterns` into `checkout` and `checkout` into `workspace`
- web/src/                        - Unified `useReview`/`MonitorShell` target, `InspectorCheckoutBar`, grouped Project switcher, discriminated row status, inline Worktrees section
```

## Data Models

- **SQLite durable models (`projects`, `worktrees`, `orchestrators`, `sessions`):** Unchanged. Unregistered live worktrees are never stored in SQLite (`FRQ.01`).
- **Checkout target model (in-memory across controller, usecases, and frontend):** Discriminated owner (`task` | `project`) plus mutually exclusive optional checkout selector:
  - Task: omitted (chat root) | `session_id` (exact recorded member origin/CWD) | `worktree_path` (canonical verified repository checkout root).
  - Project: omitted (main checkout) | `worktree_id` (registered worktree) | `worktree_path` (canonical verified live checkout root).
- **Task checkout roster projection (transient, non-persisted):** Root branch/path, optional `initial_git_error`, and deduplicated checkout rows:
  - Root row (`root` / `branch` / `physical_cwd`),
  - Live subagent rows carrying `session_ids: string[]` (all member session IDs mapped to that root; UI derives `×N` from `session_ids.length`, and checks membership via `session_ids.includes(route.sessionId)`),
  - Live repository alternate rows carrying `worktree_path` / `root`, `branch` (or detached), and `is_main` when a linked-worktree chat lists the repository's main checkout,
  - Removed subagent rows grouped by `physical_cwd` with `session_ids` and `problem: missing_directory`.
- **Project worktree roster projection (transient read model over SQLite + live Git):** `main_checkout`, registered `worktrees` (`managed` | `external`), and (when `include_unregistered=true`) `unregistered_worktrees` (canonical path, branch or detached, `importable` boolean, `active_chat_count` / `running_count` from unbound active root chats matching that path, optional display-only Git status without removal-only diagnostics) plus optional `unregistered_error` on partial discovery failure.
- **File grant provenance (`usecase/webfile`):** Stores exact owner kind, owner ID, optional `session_id`, optional `worktree_id`, optional `worktree_path`, and pinned canonical checkout `root` for every checkout-scoped grant so reads, watches, saves, blame, and code navigation revalidate against the original authorization boundary.

## Programming Interfaces

- **`checkout.GitInspector` (`internal/usecase/checkout/interfaces.go`):** Consumed by `usecase/checkout`, provided by `infra/gitworktree`; extended with `ListLinkedWorktrees(ctx, repoRoot)`.
- **`workspace.LiveWorktrees` (`internal/usecase/workspace/interfaces.go`):** Narrow consumer-owned interface consumed by `usecase/workspace`, provided by `usecase/checkout` (Go import `checkout -> workspace`, already a transitive dependency; `checkout` constructed before `workspace` in `internal/app/service.go:287-300`); supplies verified live linked worktree candidates and single-path live checkout verification for `ListProjectWorktrees`, `CheckoutStatus`, row watch resolution, and `ImportExternalWorktree`.
- **`workbench.WorkspaceCheckouts` (`internal/usecase/workbench/interfaces.go`):** Consumed by `usecase/workbench`, provided by `usecase/checkout`; extended with verified live checkout listing for task anchors and `WorktreePath` on `ReviewSelection`.
- **`filebrowser.Workspaces` (`internal/usecase/filebrowser/interfaces.go`):** Consumed by `usecase/filebrowser`, provided by `usecase/checkout`; extended to resolve task checkout targets (`taskID`, optional `sessionID`, optional `worktreePath`) and project checkout targets (`projectKey`, optional `worktreeID`, optional `worktreePath`).
- **`terminal.DirectoryResolver` (`internal/usecase/terminal/interfaces.go`):** Consumed by `usecase/terminal`, provided by `usecase/checkout`; extended to verify live `worktree_path` targets for tasks and projects alongside recorded session/project scopes.
- **`webfile.RootVerifier` (`internal/usecase/webfile/interfaces.go`), `gitops.CheckoutAuthorizer` (`internal/usecase/gitops/interfaces.go`), `liveworkspace.ReviewOwnerResolver` (`internal/usecase/liveworkspace/interfaces.go`):** Consumed by their respective usecases, provided by `usecase/checkout`; extended with optional `WorktreePath` (and task `SessionID` on `webfile`).
- **`web.ReviewUsecase` (`internal/controller/web/checkout_interfaces.go`):** Consumed by `controller/web`, provided by `usecase/workbench.Reviewer`; adds `Checkouts(ctx, taskID)` and drops `selectedOnly` from `Changes`.
- **`web.ProjectUsecase` (`internal/controller/web/interfaces.go`):** Consumed by `controller/web`, provided by `usecase/workspace`; extends `ListProjectWorktrees` with `includeUnregistered`, extends `CheckoutStatus` with optional `worktreePath`, and drops `DiscoverExternalWorktrees`.

## Contracts

- **Operator Web HTTP/SSE/WS API (`api/operator/main.tsp`):** Co-deployed contract between Go daemon and embedded Web Workbench (`prd.md` Technical Supplement: clean breaking evolution, no legacy adapters):
  - *Added:* `GET /api/v1/web/tasks/{id}/checkouts` returning root identity, optional `initial_git_error`, and deduplicated checkout entries (`session_ids`, `worktree_path`, `root`, `branch`, `is_main`, `problem`).
  - *Updated:*
    - Task and project endpoints for **Changes**, **Diff**, **SaveDiffFile**, **GitOps**, **Hosted Review**, **Files** (tree, search, decorations, project open), **Code Navigation**, **Terminal** (list, create), and **Live Monitor Demand** (`git`, `browser`, `row`, plus new `worktrees` and `checkout` kinds) accept mutually exclusive `worktree_path` (and task `Files` accepts `session_id`; `worktrees` takes only `task_id` or `project_key`).
    - `GET /api/v1/web/projects/{projectKey}/worktrees` adds `include_unregistered?: boolean = false`, `unregistered_worktrees?: WebUnregisteredWorktree[]`, and `unregistered_error?: string`.
    - `GET /api/v1/web/projects/{projectKey}/checkout-status` accepts mutually exclusive `worktree_id` or `worktree_path` (neither = `main`).
    - `WebReviewWorkspace` drops `shared` and `session_count` (replaced by `session_ids`); `WebChanges` and `WebReviewError` drop embedded `workspaces`, `root_branch`, `root_path`, and `selected_only`.
  - *Removed:* `GET /api/v1/web/projects/{projectKey}/worktrees/discover` (`POST /projects/{projectKey}/worktrees/import` stays unchanged).
- **Browser `localStorage` comparison-base memory:** Existing key `subfleet.git.base:[root, branch]` remains unchanged and compatible across registered and unregistered worktrees.

## Key Behavior

- **Task checkout grouping & Subagent Detail coordination:**
  - Chat `Checkouts` deduplicates by canonical root with priority: (1) chat root, (2) live subagent roots with `session_ids` (preserving scratch directories when occupied by a subagent of the chat), (3) other verified live repository checkouts passing `EligibleForInspection` (including `main` when the chat itself runs in a linked worktree, sorted by named branch then path, with detached `HEAD` entries after named branches), (4) removed subagent origins grouped by physical CWD with `session_ids`.
  - Subagent Detail (`route.sessionId`) checks whether `route.sessionId` belongs to a qualifying alternate checkout (different live linked root of the same repository) using `session_ids`; when no explicit Inspector override is set, all three checkout-scoped tabs use that member's `session_id` (preserving exact recorded subdirectory CWD for `Files` and `Terminal` and Git top-level for `Changes`, matching existing subdirectory pool rules). Explicit Inspector selection (`worktree_path`, `session_id`, or explicit return-to-root while inside Subagent Detail) always overrides implicit Subagent Detail selection across all three tabs.
- **Inventory freshness, active branch updates & disappearance:**
  - Chat View (`useTaskCheckouts`, active whenever Inspector is visible on `Changes`, `Files`, or `Terminal` — including single-checkout quiet state and pinned-commit views) and Project View (`useProjectWorkspace`) keep an owner-anchored `kind: 'worktrees'` monitor demand (1 narrow OS target per repo) and also refresh on `workspace_changed` SSE (so newly `ready` managed worktrees appear immediately after setup completes) and task-member changes. `.git/worktrees` changes trigger lightweight roster invalidation without recursive working-tree watches, without firing on ordinary file edits in `main`, without false warnings on last-worktree removal, without missing a first worktree created during arming, and without rescanning sibling dirty statuses.
  - Whenever `Changes` is not holding an unpinned `kind: 'git'` watch on the active checkout (for example on `Terminal`, `Files`, or pinned-commit `Changes`), the shell holds a narrow `kind: 'checkout'` monitor demand for the active checkout (covering root, `session_id`, `worktree_id`, and `worktree_path` uniformly). Its directory binding ignores ordinary child writes and reacts only to removal/replacement (`rm -rf`), while its private `HEAD` binding refreshes active branch/detachment labels immediately on in-terminal `git switch`/`detach`. When unpinned `Changes` holds `kind: 'git'`, fresh `Changes` observations bridge branch/detachment changes and disappearance into the displayed active identity and lightweight roster without triggering roster refreshes on ordinary file edits.
  - When an implicit Subagent Detail checkout disappears on disk after already resolving to a qualifying alternate, Chat View retains that missing selection (showing unavailable states and 1-click return) until the operator explicitly switches checkout, clicks `←`, or exits Subagent Detail, rather than silently snapping to `main`.
  - Project View `Worktrees` tab registers discriminated `kind: 'row'` monitor demands (`main` | `id:` | `path:`) and refreshes single rows via `GET /projects/{projectKey}/checkout-status`, preventing main/unregistered collisions and avoiding full sibling rescans.
- **Selection continuity, `Import`, `Forget`, and missing-worktree recovery:**
  - Inline `Import` on a currently selected `worktree_path` in Project View reconciles the roster cache before promoting selection to the created `worktree_id` (`replace: true`) only if that same `worktree_path` is still active and no editor is dirty when the mutation resolves; while dirty or after a cross-tab import, `useProjectWorkspace` resolves the active `worktree_path` across both registered and unregistered live rows so open inspections and editor eligibility remain uninterrupted.
  - For `worktree_path` selections on tasks, `useCheckoutRemoval` does not bind to the task root's `worktree_id` so removing the task's own managed worktree cannot disable inspection of a separate `worktree_path`.
  - `Forget` removes only the `worktree_id` registration (resetting Project View to `main` per existing behavior); external disk deletion of a `worktree_path` retains the missing selection with contextual unavailable errors across `Changes`, `Files`, and `Terminal`, disables `Open in <Editor>` (never falling through to `main`), excludes the missing entry from the live alternate count, and keeps `InspectorCheckoutBar` / Project View switcher rendered for 1-click return even at zero remaining live alternates.
  - On terminal disappearance for `worktree_path`, `ListTerminals` and `CreateTerminal` refuse unverified paths (unavailable state), while already-rendered terminal tabs remain explicitly closable via their existing `terminal_id` without auto-killing shared PTYs on transient errors.
- **Provisioning safety:** Guarded managed worktrees (`creating`, active removal, non-ready cleanup diagnostics) are excluded from live discovery and rejected by `worktree_path` authorization across reads, writes, terminals, and watches until published `ready`.
- **Comparison-base resolution:** `domain/gitops.ResolveComparisonBase` selects: valid explicit manual request -> valid recorded managed base that is not an implicit self-ref to the current local branch -> local default branch on non-default branches or detached `HEAD` (remote default fallback, then first available local branch) -> remote default branch on the local default branch itself (local fallback, then first available local branch). Hosted Review continues remapping inferred target names to the selected remote's observed tracking ref.
- **Active chat count on unregistered worktrees:** `ListProjectWorktrees` attributes unbound active root chats matching a verified unregistered worktree path onto that row's `active_chat_count` / `running_count`, and Project View header metadata displays the selected checkout's own count only when non-zero.

## Configuration

No new configuration keys or flags are introduced. Existing `AgentScratchPatterns` wired in `internal/app/workspaces.go` is passed once into `checkout.New(...)` (replacing duplicate configuration in `workspace`), and existing host path protection and managed worktree storage settings remain unchanged.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

- `GET /api/v1/web/tasks/{id}/checkouts` performs one `git worktree list --porcelain -z` and lightweight checkout metadata checks (`InspectCheckout` inspects `.git`/`HEAD` without running `git status` or `git diff`).
- Registration-only callers (`New chat`, chat badges, delete modals) call `GET /projects/{projectKey}/worktrees` with `include_unregistered=false` under a separate cache key, adding no unregistered live-discovery work to those reads.
- Project View `Worktrees` tab keeps full `include_status=true` scans out of broad automatic `workspace_changed` invalidations (running full scans only on initial mount and manual refresh with the existing 4-worker pool and skipping removal-only diagnostics and redundant per-row worktree listings on unregistered rows) and relies on per-row `checkout-status` updates thereafter.
- Incremental monitoring added by this feature uses one narrow non-recursive logical target for `kind: 'worktrees'` (`<git-common-dir>/worktrees` or filtered `<git-common-dir>`) and two narrow logical targets for `kind: 'checkout'` when unpinned `Changes` is inactive — adding no recursive working-tree watches for inventory or `Terminal`-only identity tracking.

### Security

- Subfleet is a single-owner local tool (`ASM.01`). Host path protections remain strictly enforced: every `worktree_path` passes `DirResolver.ResolveWorkingDirectory` (lexical and symlink-hop denial), `CheckoutGuarded` exclusion, `ListLinkedWorktrees` live membership, `InspectCheckout` (`Root == physical` and matching `GitCommonDir`), and (on direct operation admission) `RootReader.Worktree(ctx, physical) == physical`.
- Paths outside the active repository's live worktree inventory, unrelated repositories, bare/prunable entries, rollback-owned `creating` trees, and protected directories are rejected across all read, write, file-grant, codenav, terminal, and live-watch paths (`NRQ.01`).
- Unregistered and imported external worktrees expose no disk deletion or `git worktree remove` code path.

### Reliability and Observability

- Structured `slog` diagnostics record checkout authorization failures and watch transitions per `docs/guidelines/go-backend.md`.
- Separating `GET /tasks/{id}/checkouts` from `GET /tasks/{id}/changes` and isolating `unregistered_error` from registered `worktrees` on `GET /projects/{projectKey}/worktrees` preserve navigable checkouts during partial failures (`NRQ.03`).
- Absent `<git-common-dir>/worktrees` uses a healthy filtered parent watch instead of triggering retry loops or false partial-coverage notices.
- Opening the checkout switcher popover also triggers an asynchronous refresh as a secondary safeguard if OS watch capacity is exhausted.

## Evolution, Compatibility, and Transition

- **Deployment model:** Single self-contained Go binary embedding compiled Web Workbench assets (`//go:embed dist`).
- **Contract evolution:** `/api/v1/web/...` evolves atomically with embedded `web/` (`task generate && task build-web`, per `prd.md` Technical Supplement), removing `WebReviewWorkspace.shared`, `WebReviewWorkspace.session_count`, `WebChanges.workspaces`, `WebReviewError.workspaces`, `selected_only`, and `GET /projects/{projectKey}/worktrees/discover` without legacy adapters.
- **Data compatibility:** Zero SQLite schema migrations; existing `localStorage` keys (`subfleet.git.base:[root, branch]`) continue working unchanged.

## Architectural Decisions

- **DEC.01 (Stateless `worktree_path` selector verified live by `usecase/checkout` with guard exclusion and effective top-level check):**
  - *What:* Address live repository worktrees by canonical `worktree_path` across all checkout-scoped consumers (mutually exclusive with `session_id` / `worktree_id`), verified exclusively by `usecase/checkout` via `DirResolver`, `CheckoutGuarded`, `ListLinkedWorktrees`, `InspectCheckout`, and (for direct operation admission, not roster listing) `RootReader.Worktree(ctx, physical) == physical`. Keep `session_id` preserving exact recorded member CWD (including subdirectories and scratch exceptions).
  - *Why:* Stateless across reloads and restarts, zero SQLite pollution, blocks rollback-owned `creating` trees and redirected `core.worktree` mismatches, preserves subdirectory terminal/file semantics, and allows linked-worktree chats to inspect the repo's `main` checkout.
  - *Alternatives:* Synthetic SQLite rows (rejected: violates registry isolation and introduces DB GC races); ephemeral server tokens (rejected: breaks reloads/deep links); Git-only check without `CheckoutGuarded` (rejected: risks losing saves during managed setup rollback).
- **DEC.02 (Shared verified live discovery in `usecase/checkout` behind a `workspace`-owned port + pure domain eligibility in `domain/workspace`):**
  - *What:* Keep pure entry predicates (`EligibleForInspection`, `EligibleForImport`) in `internal/domain/workspace`, and expose verified live discovery from `usecase/checkout` through narrow consumer interfaces in `usecase/workbench` and `usecase/workspace`.
  - *Why:* Single source of truth for host admission, identity, guard exclusion, and sibling-error isolation; `checkout -> workspace` matches existing transitive dependency and construction order (`internal/app/service.go:287-300`) with zero import cycles.
  - *Alternatives:* Duplicating live inspection in `workspace` (rejected: splits admission policy); adding a new shared discovery package (rejected: unnecessary indirection when `checkout` already owns verification).
- **DEC.03 (Dedicated `GET /tasks/{id}/checkouts` with `session_ids`, opt-in `include_unregistered` on `ListProjectWorktrees`, and path-scoped `checkout-status`):**
  - *What:* Separate lightweight Chat checkout inventory from single-checkout `Changes` (carrying `session_ids` per grouped subagent row), gate Project unregistered discovery behind `include_unregistered=true` (retiring `GET /worktrees/discover`), attribute unbound active root chats to unregistered rows, and extend `checkout-status` + `kind: 'row'` watch with `worktree_path`.
  - *Why:* Eliminates heavy Git I/O on `Files`/`Terminal`/`New chat`, resolves multi-member Subagent Detail matching, enables incremental row status without colliding with `main`, and reports accurate active chat counts.
  - *Alternatives:* Reusing `GET /tasks/{id}/changes` on all tabs (rejected: wasteful Git I/O and coupled failures); running live discovery unconditionally on `GET /worktrees` (rejected: couples `New chat` to Git inventory errors).
- **DEC.04 (Dedicated narrow `MonitorWorktrees` inventory watch + `MonitorCheckout` active-checkout identity/existence watch):**
  - *What:* Add two narrow non-recursive monitor interest kinds: (1) owner-anchored `worktrees` (`ResolveWorktreeInventoryWatch`) watching `<git-common-dir>/worktrees` as an optional child binding when present or `<git-common-dir>` with pure `worktrees` filtering when absent, reconciling optional-child loss before publishing coverage failures and running one bounded post-`Ready` confirmation on the absent parent, combined with `workspace_changed` SSE and task-member invalidation; and (2) `checkout` (`ResolveCheckoutIdentityWatch`) watching the active checkout's directory (ignoring ordinary child edits, reacting to removal/replacement) and private `HEAD` file whenever no unpinned `kind: 'git'` watch is active, covering root, `session_id`, `worktree_id`, and `worktree_path` uniformly.
  - *Why:* Prevents false partial-coverage notices on single-checkout repos and last-worktree removals, closes the arming race, keeps active branch labels live in `Terminal`/`Files`, detects direct `rm -rf` deletion uniformly across member-backed and path-backed alternates, and avoids recursive working-tree watches, noisy roster refetches on ordinary edits in `main`, and sibling `MonitorRow` invalidations.
  - *Alternatives:* Folding `.git/worktrees` into `MonitorGit` (`ResolveGitWatch`) (rejected: forces full recursive working-tree watches on `Terminal`-only views, refetches rosters on ordinary edits in `main`, and couples sibling `MonitorRow` watches); watching only `worktree_path` with `listing` (rejected: misses member-backed unregistered worktrees and in-terminal branch switches); client polling (rejected: unnecessary I/O).
- **DEC.05 (Single effective `WorkspaceTarget` in `useReview`/`MonitorShell`, shared `InspectorCheckoutBar`, and continuity-safe transitions):**
  - *What:* Derive one effective `WorkspaceTarget` (distinguishing explicit selection, explicit root in Subagent Detail, and implicit Subagent Detail default), share `InspectorCheckoutBar` across `Changes`/`Files`/`Terminal` in Chat View, use discriminated `main | id: | path:` row keys in Project View, isolate `worktree_path` from task-root `useCheckoutRemoval`, promote `worktreePath -> worktreeId` in place on matching inline `Import`, and retain missing `worktree_path` selections with 1-click return.
  - *Why:* Eliminates tab divergence (`PRB.02`), prevents wrong-checkout actions or lost edits on concurrent import/forget/removal, and keeps single-checkout chats at zero vertical overhead.
  - *Alternatives:* Per-pane selectors (rejected: inconsistent); auto-resetting missing `worktree_path` to `main` (rejected: hides why the worktree disappeared and risks acting on `main` unexpectedly).
- **DEC.06 (Pure local-first comparison base rule in `domain/gitops` fed by dual defaults from `infra/gitworktree`):**
  - *What:* Return `LocalDefaultRef` and `RemoteDefaultRef` from `ObserveRefs` and apply branch-aware precedence (including skipping implicit self-refs from direct local checkouts) in `domain/gitops.ResolveComparisonBase`.
  - *Why:* Solves `PRB.04` and direct-checkout self-ref hiding cleanly in the domain layer without affecting worktree creation pickers, branch deletion guards, or Hosted Review remote targeting.
  - *Alternatives:* Expanding policy inside `infra/gitops` (rejected: mixes product precedence with Git adapter I/O); graph/reflog heuristics (rejected: fragile across rebases).

## Architecture Risks

- **Inactive worktree relocated via `git worktree move`** (*Impact: LOW*): `git worktree move` updates metadata inside `.git/worktrees/<name>/gitdir` without touching `.git/worktrees` directory entries; watching every inactive worktree subdirectory continuously is disproportionate. *Mitigation:* On-open popover refresh and manual Refresh immediately pick up relocated inactive worktrees, while an active worktree's own `MonitorCheckout` / `MonitorGit` watch detects the move immediately.
- **Filesystem TOCTOU between live verification and subsequent Git/file operations** (*Impact: LOW*): Accepted limitation in this single-owner local tool (`internal/usecase/gitops/mutations.go` already serializes mutations per root; global cross-process OS locking is disproportionate). *Mitigation:* Per-request live re-verification and expected-hash checks on saves prevent silent corruption.
- **OS watch descriptor capacity exhaustion on macOS/Linux** (*Impact: LOW*): Accepted limitation (`infra/fswatch` already surfaces degraded coverage cleanly; a second polling subsystem is disproportionate). *Mitigation:* Existing compact coverage notice with manual retry plus on-demand refresh when opening the checkout switcher popover.
- **Unreachable retained shell tabs after external deletion of a `worktree_path`** (*Impact: LOW*): After `rm -rf`, new lists/launches refuse the unverified path while already-rendered tabs remain closable by `terminal_id`; a hidden tab from another browser session stays bounded by the existing 64-session pool and exits naturally when its shell closes or daemon stops. *Mitigation:* Avoids introducing a persistent terminal-owner registry for unregistered paths.

## Trade-off/technical debt

- **Pros:** Removes `selected_only`, `WebReviewWorkspace.shared`, `WebReviewWorkspace.session_count`, `WebChanges.workspaces`, `mergeSelectedWorkspaces`, and `GET /projects/{projectKey}/worktrees/discover`; unifies all Workbench checkout authorization and verified live discovery behind `usecase/checkout`; separates comparison-base policy into `domain/gitops`; zero SQLite migrations.
- **Cons:** Adds `GET /tasks/{id}/checkouts`, `include_unregistered` on `ListProjectWorktrees`, `worktree_path` across checkout-scoped endpoints/monitors, and two narrow monitor kinds (`worktrees`, `checkout`). Preserves the pre-existing `infra/gitops -> infra/gitworktree` peer-adapter composition rather than refactoring unrelated `gitops` adapter wiring across the codebase.
- **Mitigation:** Centralize checkout-selector parsing/validation in `controller/web` and encoding/keying in `web/src/api/{types,workspace}.ts` so every consumer stays uniform and tested through one contract.

## Assumptions

- **ASM.01:** `git rev-parse --path-format=absolute --git-path worktrees` resolves to the shared `<git-common-dir>/worktrees` path on both Linux (verified with Git 2.53.0) and macOS (standard Git worktree behavior).
- **ASM.02:** No independent external consumer depends on the retired `/api/v1/web/...` fields (`shared`, `selected_only`, `worktrees/discover`), per the approved co-deployed boundary (`prd.md` Technical Supplement).

## Open Questions

None.

## Standards Deviations

None. All decisions follow Clean Architecture, consumer-owned interfaces (`ifaceguard`), domain/adapter separation (`domain/workspace`, `domain/gitops`), TypeSpec-first OpenAPI generation, and Web Workbench UI guidelines.

## References

- [Problem Statement](problem.md)
- [Unified Checkout Control Terminology](terms.md)
- [Requirements (PRD)](prd.md)
- [Target UI Mockup](mockup.html)
- [Critical Scenarios](scenarios.md)
- [Subfleet Architecture Overview](../../../arch.md)
- [Go Backend Guidelines](../../../guidelines/go-backend.md)
- [Web Workbench UI Guidelines](../../../guidelines/web-ui.md)
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md)
