# Technical Solution: Unified Live Worktree Control and Local-First Diff Baselines

## Problem Statement

See [Problem Statement](problem.md) (`PRM.01`, `PRM.02`; `PRB.01`-`PRB.04`) and [Unified Checkout Control Terminology](terms.md).

Approved upstream inputs governing this technical solution:

- [Requirements (PRD)](prd.md) (`FRQ.01`-`FRQ.07`, `NRQ.01`-`NRQ.03`, and the co-deployed API Technical Supplement)
- [Target UI Mockup](mockup.html) (visual and interaction specification across dark/light themes and desktop/narrow/mobile viewports; clarified where illustrative shortcuts differ from production layout guidelines)
- [Critical Scenarios](scenarios.md) (end-to-end verification scenarios for `FRQ.01`-`FRQ.07` and `NRQ.01`-`NRQ.03`)
- [Architecture](architecture.md) (finalized decisions `DEC.01`-`DEC.06`, layer boundaries, and import-graph audit)

## Proposed Solution

This solution implements `DEC.01`-`DEC.06` across six coordinated subsystems without introducing SQLite migrations, background polling loops, new external dependencies, or import cycles:

1. **Pure domain rules (`DEC.02`, `DEC.06`):** Add live linked-worktree admission predicates (`EligibleForInspection`, `EligibleForImport`) to `internal/domain/workspace` and the pure comparison-base precedence rule (`ResolveComparisonBase` on `ComparisonBaseInput`) to `internal/domain/gitops`, fed by `LocalDefaultRef` and `RemoteDefaultRef` from `internal/infra/gitworktree.ObserveRefs` without altering creation-picker or branch-deletion defaults.
2. **Centralized checkout authorization and verified live discovery (`DEC.01`, `DEC.02`):** Extend `internal/usecase/checkout` as the single read-only verifier and live worktree discovery owner across all Workbench consumers (`workbench`, `workspace`, `filebrowser`, `webfile`, `terminal`, `gitops`, `liveworkspace`). Support mutually exclusive canonical `worktree_path` (and task `session_id` on Files/WebFile), enforcing verified live repository anchor resolution, host path protection, SQLite provisioning/removal guard exclusion (`CheckoutGuarded`), live Git worktree membership, canonical checkout identity (`MatchesMain` / `MatchesLinked`), and (unconditionally on direct operation admission) effective Git top-level equality (`RootReader.Worktree`).
3. **Separated lightweight rosters and path-scoped operations (`DEC.03`):** Add `GET /api/v1/web/tasks/{id}/checkouts` on `web.ReviewUsecase` (`workbench.Reviewer`) with `session_ids` per grouped subagent row; simplify `GET /api/v1/web/tasks/{id}/changes` to a single-checkout read (removing `selected_only`, embedded `workspaces`, `WebReviewWorkspace.shared`, `WebReviewWorkspace.session_count`, and `WebReviewError.workspaces`); add opt-in `include_unregistered?: boolean = false` to `GET /api/v1/web/projects/{projectKey}/worktrees` (attributing unbound active root chats, returning `unregistered_worktrees` with lightweight display-only status and optional `unregistered_error`); extend `GET /api/v1/web/projects/{projectKey}/checkout-status` with `worktree_path`; and retire `GET /api/v1/web/projects/{projectKey}/worktrees/discover`.
4. **Narrow, demand-driven inventory and checkout-identity watching (`DEC.04`):** Add two non-recursive `liveworkspace` monitor interest kinds backed by `infra/projectdir/git_monitor.go`: `worktrees` (owner-anchored watch on `<git-common-dir>/worktrees` when present or filtered `<git-common-dir>` when absent, reconciling optional-child loss before publishing a failure and running one bounded post-`Ready` confirmation on the absent parent) and `checkout` (active-checkout directory existence watch ignoring ordinary child edits plus private `HEAD` file watch when no unpinned `git` watch is active, paired with a `Changes`-to-identity bridge when unpinned `Changes` holds `git`). Extend `git`, `browser`, and `row` watches plus automatic Git scheduling with `worktree_path` and task `session_id`.
5. **Co-deployed Operator Web API & controller validation (`DEC.01`, `DEC.03`):** Update `api/operator/main.tsp` and `internal/controller/web` to validate declared mutually exclusive selectors (`session_id` vs `worktree_path` on tasks; `worktree_id` vs `worktree_path` on projects), add `unknown_session` to file/browser error enums with aligned `x-enum-varnames`, classify workspace checkout sentinels (`protected_path`, `stale_checkout`, `missing_directory`), and return structured `403`/`409`/`422` responses when `worktree_path` fails live verification on `ListWebTerminals`, `ListWebProjectTerminals`, and `GetCheckoutStatus`.
6. **Unified Web Workbench coordination & UI (`DEC.05`):** Make `useReview` and `MonitorShell` derive one effective `WorkspaceTarget` and `activeBase` across **Changes**, **Files**, **Terminal**, center-stage inspections, blame, code navigation, and live monitoring; render one `InspectorCheckoutBar` above checkout-scoped tabs in Chat View; remove duplicate controls and the shared-worktree warning from `Changes`; provide grouped viewport-fitted popovers without artificial fixed pixel caps; separate registration-only and opt-in Project roster caches; and add inline **Unregistered worktrees** with discriminated `main | id: | path:` row status and continuity-safe inline **Import** promotion in Project View.

### Request and Verification Flow

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    Req["`**Web Request**
    Task or Project + optional
    session_id / worktree_id / worktree_path`"]
    Val["`**controller/web**
    Reject blank, relative, NUL, or
    mutually exclusive selectors (400)`"]
    Anchor["`**usecase/checkout**
    Resolve verified live working-tree
    anchor and GitCommonDir`"]
    Host["`**DirResolver**
    Canonical host-policy check
    (physical == requested)`"]
    Guard["`**Repository.CheckoutGuarded**
    Reject creating, removing,
    and failed-cleanup trees`"]
    List["`**GitInspector.ListLinkedWorktrees**
    Verify live membership and
    domain EligibleForInspection`"]
    Meta["`**GitInspector.InspectCheckout**
    Verify MatchesLinked / MatchesMain
    against anchor GitCommonDir`"]
    Top["`**RootReader.Worktree**
    Direct ops: confirm effective
    Git top-level == physical`"]
    Op["`**Authorized Operation**
    Changes, Files, WebFile,
    Terminal, GitOps, or Watch`"]

    Req --> Val --> Anchor --> Host --> Guard --> List --> Meta
    Meta -->|"Roster discovery"| Op
    Meta -->|"Direct operation admission"| Top --> Op
```

### Live Monitoring Lifecycle

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    subgraph inv["Inventory Watch (kind: worktrees)"]
        direction TB
        InvOwn["`**Verified Live Anchor Root**
        Task or Project working tree`"]
        CheckDir{"`Does commonDir/worktrees
        exist as directory?`"}
        WatchChild["`**WatchModeNarrowDir**
        commonDir/worktrees
        OptionalChild`"]
        WatchParent["`**WatchModeNarrowDir**
        commonDir (filtered Hint for
        worktrees / Darwin parent)`"]
        PostReady["`**Post-Ready Confirm**
        1 bounded recheck on
        initial parent Ready`"]
        LossRec["`**Loss / Unavailable**
        Reconcile via recheckBindings
        before publishing warning`"]
        FailKeep["`**Same Child Still Exists**
        Publish genuine failure
        and bounded backoff retry`"]

        InvOwn --> CheckDir
        CheckDir -->|"Present"| WatchChild
        CheckDir -->|"Absent"| WatchParent
        WatchParent --> PostReady
        PostReady -->|"Child appeared"| WatchChild
        WatchChild -->|"Loss or Unavailable"| LossRec
        LossRec -->|"Child gone"| WatchParent
        LossRec -->|"Child still present"| FailKeep
    end

    subgraph active["Active Checkout Identity"]
        direction TB
        Mode{"`Is unpinned Changes
        holding kind: git?`"}
        GitBridge["`**Changes-to-Identity Bridge**
        Project verified branch and
        disappearance into bar and roster`"]
        ActDir["`**MonitorCheckout: Dir**
        WatchModeNarrowDir
        IgnoreHint on child edits`"]
        ActHead["`**MonitorCheckout: HEAD**
        WatchModeNarrowFile
        private --git-path HEAD`"]

        Mode -->|"Yes"| GitBridge
        Mode -->|"No (Terminal / Files / Pinned)"| ActDir
        Mode -->|"No (Terminal / Files / Pinned)"| ActHead
    end
```

### Folder structure

Existing layered repository layout is preserved with no new top-level packages or architectural layers:

```txt
api/operator/
  main.tsp                                 [modified] New GET /tasks/{id}/checkouts, worktree_path & task session_id selectors, include_unregistered, worktrees/checkout monitor kinds, error enums, retired fields & discover route
  openapi.yaml, *.gen.go, webapi/*.gen.go  [regenerated] Generated via `go generate ./api/operator` (invoked by `task generate`)

internal/domain/
  workspace/git.go                         [modified] EligibleForInspection and EligibleForImport methods on LinkedWorktreeEntry
  gitops/state.go                          [modified] ComparisonBaseInput, ComparisonBaseResolution, and ResolveComparisonBase method/rule

internal/repository/
  inspection/review.go                     [modified] Deterministic root-first, chronological member ordering (`ORDER BY sort_kind, created_at_ms, session_id`) in ReviewDirectories

internal/infra/
  gitworktree/refs.go                      [modified] LocalDefaultRef and RemoteDefaultRef on RefObservation (DefaultRef/authoritativeDefault untouched)
  gitworktree/status.go                    [modified] DisplayLocked fast path skipping second ListLinkedWorktrees and removal-only checks
  gitops/inspect.go                        [modified] Delegate comparison-base precedence in applyBase to domain/gitops
  projectdir/git_monitor.go                [modified] ResolveWorktreeInventoryWatch and ResolveCheckoutIdentityWatch alongside unchanged ResolveGitWatch

internal/usecase/
  checkout/
    interfaces.go                          [modified] Add ListLinkedWorktrees to GitInspector
    service.go                             [modified] Accept agentScratchPatterns, assert workspace.LiveWorktrees, extend ProjectCheckoutScope / ResolveProjectCheckoutDirectory
    review.go                              [modified] Extend selection, discoverRoot, verifyRoot, ResolveReviewWatch, ResolveWorktreeInventoryRoot, ResolveCheckoutIdentityDir
    task_directory.go                      [modified] Extend task checkout directory resolution with optional sessionID and worktreePath
    live_worktrees.go                      [new] Shared repo anchor resolution, verified live worktree discovery, and unconditional direct worktree_path verification
  workbench/
    interfaces.go, review_selection.go     [modified] Extend ReviewSelection and WorkspaceCheckouts with WorktreePath and live discovery
    review.go, project_review.go,          [modified] Add Reviewer.Checkouts(ctx, taskID); simplify Reviewer.Changes to single-checkout read; pass verified CheckoutInfo/BaseRef into history
    review_history.go
  workspace/
    interfaces.go, git.go                  [modified] Add narrow LiveWorktrees port, DisplayLocked on StatusParams
    service.go                             [modified] Inject LiveWorktrees, remove AgentScratchPatterns from Options
    worktrees.go                           [modified] Opt-in includeUnregistered on ListProjectWorktrees, unbound active root chat attribution, partial-failure unregistered_error
    monitor.go                             [modified] Path-scoped CheckoutStatus and ResolveCheckoutWatch
    import.go                              [modified] Remove DiscoverExternalWorktrees; reuse LiveWorktrees + EligibleForImport in ImportExternalWorktree
  filebrowser/
    interfaces.go, service.go, monitor.go  [modified] Support task session_id and task/project worktree_path
  webfile/
    interfaces.go, grants.go, browser.go,  [modified] Separate grantAdmission from isReadOnly (keeping readOnly() method) on grantKey; store sessionID & worktreePath; revalidate across open, watch, save, blame, and codenav; update service.go IssueGrant preserving Markdown self-links
    monitor.go, save.go, navigation.go,
    service.go
  codenav/
    interfaces.go, navigation.go           [modified] Thread WorktreePath on codenav.Selection
  terminal/
    interfaces.go, scope.go, service.go    [modified] Live worktree_path verification before pool lookup/create; preserve CheckLaunchGuarded and ID-based close
  gitops/
    interfaces.go, service.go              [modified] Thread WorktreePath on CheckoutAuthTarget
  liveworkspace/
    interfaces.go, service.go,             [modified] Add MonitorWorktrees & MonitorCheckout dispatch, WatchInventoryRole handling, non-gitBatch state.recheck consumption & post-Ready confirmation, WorktreePath on ReviewOwner & git_scheduler
    registrations.go, git_scheduler.go

internal/controller/web/
  checkout_interfaces.go, review_types.go, [modified] Checkouts on ReviewUsecase, drop selectedOnly/Shared/SessionCount/Workspaces, validate declared selectors (including gitops_types.go shared helpers), map workspace & file/browser error codes
  review.go, project_review.go, files.go,
  file_browser.go, file_browser_types.go,
  project_file_browser.go, file_save.go,
  codenav.go, gitops_types.go, gitops.go,
  project_gitops.go, terminal.go,
  project_terminal.go, monitor_types.go,
  monitor_demand.go, automatic_git.go,
  scoped_workspace_reads.go, interfaces.go,
  worktrees.go, workspace_mapping.go,
  workspace_errors.go

internal/app/
  service.go, workspaces.go                [modified] Pass agentScratchPatterns once into checkout.New; pass checkouts into workspaceuc.New

web/src/
  api/schema.gen.ts                        [regenerated] Generated via `task generate-web-api` / `task build-web`
  api/types.ts, workspace.ts,              [modified] WorkspaceTarget with worktreePath, discriminated workspaceTargetKey, fetchTaskCheckouts, includeUnregistered param, path-scoped API encoders, remove discoverExternalWorktrees & candidate alias
  client.ts, git.ts
  state/navigationHistory.ts, useReview.ts,[modified] Tagged ownerKey & normalized taskCheckoutKey on TrailEntry, workspaceParams retaining worktree_path, explicit worktreePath & checkout=root URL state with selector-compatible Close & chronological Back, taskCheckouts in fleetRefresh, discriminated scope keys & rekeyScope in useFileBrowser, worktrees/checkout interests & selected row priority in useLiveWorkspace, dual-group path resolution & cache-reconciled Import promotion in useProjectWorkspace
  diffRoute.ts, fleetRefresh.ts,
  useFileBrowser.ts, useLiveWorkspace.tsx,
  useProjectWorkspace.ts
  components/
    changes/
      useTaskCheckouts.ts                  [new] Dedicated Chat checkout roster hook (stable query key, member-ID refetch trigger, settled member signature, worktrees monitor, stale/retry retention)
      InspectorCheckoutBar.tsx             [new] Unified Chat Inspector checkout context bar (back button, identity-based icon/label, switcher trigger; imports checkout-switcher.css)
      CheckoutSwitcher.tsx                 [modified] Grouped Chat switcher (Chat checkout, Subagent checkouts with ×N from session_ids.length, Other worktrees without External badge, Removed disclosure), viewport-fitted height without fixed cap, on-open refresh
      CheckoutIdentity.tsx, ChangesPanel.tsx,
      ChangesToolbar.tsx, useCheckout.ts,
      useCheckoutRemoval.ts, DiffView.tsx,
      DiffViewerPage.tsx                   [modified] Remove duplicate switcher/back/shared warning/mergeSelectedWorkspaces; preserve .sf-git-scope-label truncation; receive removedWorkspaces from roster; isolate worktreePath from task-root removal; parse worktree_path on standalone /diff
    projects/
      ProjectCheckoutSwitcher.tsx          [new] Grouped searchable Project View header switcher popover with dynamic viewport-fitted height, wider natural trigger width, and on-open refresh
      ProjectWorkspace.tsx,
      ProjectSettings.tsx,
      ProjectWorktreesPanel.tsx,
      worktreeOverview.ts                  [modified] Separate registered/all counts keys (keeping DeleteTaskWorktreeModal's worktreeDeletePreview isolated), dedicated worktreeInitialStatus key gated on Worktrees tab exposure, discriminated row keys (main | id: | path:), retained stale unregistered rows on partial failure, remove discovery mode from ProjectSettings, inline Unregistered worktrees section with aligned actions and quiet-chrome Import
    files/
      FilesPane.tsx, ProjectTree.tsx,      [modified] Clear all checkout selectors on host-scope demands; allow active worktree_path to surface structured missing-directory errors
      HostBrowser.tsx
    fileviewer/
      CenterInspectionStage.tsx,           [modified] Carry explicit task member on standalone Diff open; add unknown_session error title; clear checkout selectors on host-scope & token demands; propagate effective selector to blame/coverage
      FileViewer.tsx, FileViewerBody.tsx,
      useFileBlame.ts
    terminal/TerminalPane.tsx              [modified] Disable launch and surface unavailable banner on query.isError while keeping retained tabs closable; optimistically remove closed tab IDs from cache
    shell/MonitorShell.tsx                 [modified] Single effective WorkspaceTarget & activeBase derivation, unresolved Detail hold, Changes-to-identity bridge, mount InspectorCheckoutBar above Changes/Files/Terminal, register kind:'checkout' watch when unpinned Changes git watch inactive
    ui/popupAlign.ts                       [modified] Viewport-relative available-height helper for checkout switchers without artificial fixed pixel caps
```

### Data Models

- **SQLite durable models (`projects`, `worktrees`, `orchestrators`, `sessions`):** Unchanged. Unregistered live worktrees are never inserted into SQLite (`FRQ.01`).
- **`domain/workspace.LinkedWorktreeEntry` (`internal/domain/workspace/git.go`):** Existing fields unchanged; gains two pure zero-I/O methods:
  - `EligibleForInspection(scratchPatterns []string, allowMain bool) bool`: returns `true` iff `!e.Bare && !e.Prunable && e.Path != "" && (allowMain || !e.IsMain)` and `e.Path + "/"` contains no non-empty substring in `scratchPatterns`.
  - `EligibleForImport(scratchPatterns []string) bool`: returns `e.EligibleForInspection(scratchPatterns, false) && !e.Detached && e.Branch.OrEmpty() != ""`.
- **`domain/gitops.ComparisonBaseInput` and `ComparisonBaseResolution` (`internal/domain/gitops/state.go`):**
  - `ComparisonBaseInput`:
    - `CurrentBranch mo.Option[string]` (absent on detached `HEAD` or unborn without branch)
    - `Detached bool`
    - `RequestedBase mo.Option[string]` (validated commit ref; absent when omitted or stale/unresolvable)
    - `WorktreeBase mo.Option[string]` (validated recorded managed creation base; absent when omitted or stale/unresolvable)
    - `LocalDefaultRef mo.Option[string]` (full ref such as `refs/heads/master`)
    - `RemoteDefaultRef mo.Option[string]` (full ref such as `refs/remotes/origin/master`)
    - `FirstLocalRef mo.Option[string]` (first available local branch full ref)
  - `ComparisonBaseResolution`: `{ DefaultBaseRef mo.Option[string], BaseRef mo.Option[string] }`.
  - Method `(in ComparisonBaseInput) ResolveComparisonBase() ComparisonBaseResolution` holds the pure precedence rule with its value type.
- **`infra/gitworktree.RefObservation` (`internal/infra/gitworktree/refs.go`):** Adds `LocalDefaultRef mo.Option[string]` and `RemoteDefaultRef mo.Option[string]`. Existing `DefaultRef` keeps its exact `authoritativeDefault` value so `ListRefs` (creation picker) and `status.go` (branch-deletion safety) remain unaffected.
- **Checkout selector and roster models (`internal/controller/web/`):**
  - `web.ReviewTarget` (`review_types.go`): adds `WorktreePath mo.Option[string]` (mutually exclusive with `SessionID` on tasks and with `WorktreeID` on projects).
  - `web.FileBrowserTarget` (`file_browser_types.go`): adds `SessionID mo.Option[string]` and `WorktreePath mo.Option[string]`.
  - `web.TaskCheckouts` (`review_types.go`): `{ RootBranch mo.Option[string], RootPath string, InitialGitError mo.Option[string], Workspaces []ReviewWorkspace }`.
  - `web.ReviewWorkspace` (`review_types.go`): replaces `SessionID`, `SessionCount`, `Shared` with `SessionIDs []string` (non-empty for subagent rows), `WorktreePath mo.Option[string]` (set for repository alternate rows including `main` when chat root is linked), and `IsMain bool` (set from checkout identity `!info.IsLinked`, never from slice position), keeping `PhysicalCWD`, `Root`, `Branch`, `Removed`, and `Err`.
  - `web.Changes` (`review_types.go`): drops `Workspaces`, `RootBranch`, and `RootPath`.
  - `web.UnregisteredWorktreeView` (`interfaces.go`, alongside `WorktreeView` and `ProjectWorktrees`): `{ ProjectKey string, Path string, Branch mo.Option[string], Detached bool, Importable bool, ActiveChatCount int, RunningCount int, GitStatus mo.Option[workspace.WorktreeGitStatus] }` (omitting unused `ChatCount` and `MissingOnDisk` because unregistered rows are live-only and archived totals have no operator action).
  - `web.ProjectWorktrees` (`interfaces.go`): adds `Unregistered []UnregisteredWorktreeView` and `UnregisteredError mo.Option[string]`.
  - `web.WorktreeView` (`interfaces.go`): unchanged embedded `workspace.Worktree` (`Path`, `ID`, `ProjectKey` live inside the embedded `Worktree` value).
  - `web.MonitorInterest` (`monitor_types.go`): adds `WorktreePath string` and `MonitorInterestKind` constants `MonitorWorktrees = "worktrees"` and `MonitorCheckout = "checkout"`.
- **File grant provenance (`internal/usecase/webfile/interfaces.go`, `grants.go`):**
  - `BrowserOpenOwner` (`interfaces.go`): adds `SessionID mo.Option[string]` and `WorktreePath mo.Option[string]`.
  - `FileCheckout` (`interfaces.go`): adds `WorktreePath mo.Option[string]`.
  - `grantKey` (`grants.go`): separates original admission route (`admission: grantAdmissionHost | grantAdmissionProject | grantAdmissionReview`) from derived read-only capability (`isReadOnly: bool`, keeping existing method `readOnly() bool`), and adds `worktreePath mo.Option[string]` alongside `origin`, `sessionID`, `path`, `root`, `checkoutID`, and `relativePath`. Revalidation always dispatches strictly on `key.admission` without trying a second verifier.
- **Live watch binding metadata (`internal/usecase/liveworkspace/interfaces.go`, `registrations.go`):**
  - `WatchBinding` (and retained `registration` entries) adds `InventoryRole WatchInventoryRole` (`WatchInventoryNone`, `WatchInventoryOptionalChild`, `WatchInventoryAbsentParent`, `WatchInventoryCheckoutDir`) so `liveworkspace` distinguishes optional `<git-common-dir>/worktrees` child loss reconciliation, absent `<git-common-dir>` post-`Ready` confirmation, and `MonitorCheckout` directory disappearance from ordinary watches and from Darwin atomic `HEAD` file replacement without altering `fswatch`.
- **Frontend checkout target, navigation identity, and row identity (`web/src/api/types.ts`, `web/src/state/navigationHistory.ts`, `web/src/components/projects/worktreeOverview.ts`):**
  - `WorkspaceTarget`:
    ```ts
    export type WorkspaceTarget =
      | { kind: 'task'; taskId: string; sessionId?: string; worktreePath?: string }
      | { kind: 'project'; projectKey: string; worktreeId?: string; worktreePath?: string };
    ```
  - `workspaceTargetKey(target)` uses explicit selector-kind discriminators:
    - Task root: `task:${enc(taskId)}`
    - Task subagent: `task:${enc(taskId)}:session:${enc(sessionId)}`
    - Task path: `task:${enc(taskId)}:path:${enc(worktreePath)}`
    - Project main: `project:${enc(projectKey)}`
    - Project registered: `project:${enc(projectKey)}:id:${enc(worktreeId)}`
    - Project path: `project:${enc(projectKey)}:path:${enc(worktreePath)}`
  - `matchesRemovedWorkspace` (`web/src/state/useFileBrowser.ts`) splits `const [kind, , selectorKind, selectorValue] = key.split(':')` so `member` removals match `(kind === 'task' && selectorKind === 'session' && selectorValue === enc(sessionId)) || key === 'member:' + enc(sessionId)` (preserving synthetic `webFile` session-origin matches while never colliding with `:path:`), `checkout` removals match ONLY `:id:<worktreeId>`, and `task`/`project` removals match the owner prefix (`key === owner || key.startsWith(owner + ':')`). Add `'webTerminals'` to `workspaceFamilies` so disappearance invalidations clear terminal lists for the affected checkout.
  - `navigationHistory.ts` uses tagged `ownerKey(pathname, p)` (`${pathname}::main` | `::id:<id>` | `::path:<path>` on projects; `${pathname}::default` | `::root` | `::session:<id>` | `::path:<path>` on tasks), adds normalized `taskCheckoutKey` (`default` for omitted and `checkout=root`, `session:<id>`, `path:<path>`) on `TrailEntry`, and adds `'worktree_path'` to `workspaceParams`.
  - Discriminated Project View row key (`WorktreeRowKey`): `'main'` | `` `id:${worktreeId}` `` | `` `path:${worktreePath}` ``.

### Programming Interfaces

All Go interfaces remain consumer-owned with compile-time assertions directly below the implementing struct (`docs/guidelines/go-backend.md`, `ifaceguard` clean, zero import cycles):

- **`checkout.GitInspector` (`internal/usecase/checkout/interfaces.go`):**
  - *Consumer:* `usecase/checkout`; *Provider:* `infra/gitworktree.Service` (existing assertion).
  - *Change:* Add `ListLinkedWorktrees(ctx context.Context, repoRoot string) ([]workspace.LinkedWorktreeEntry, error)`.
- **`checkout.New(...)` (`internal/usecase/checkout/service.go`):**
  - *Change:* Accept `agentScratchPatterns []string` from `internal/app/workspaces.go` (single owner of scratch patterns) and assert `_ workspaceuc.LiveWorktrees = (*Service)(nil)`.
- **`workspace.LiveWorktrees` (`internal/usecase/workspace/interfaces.go`):**
  - *Consumer:* `usecase/workspace`; *Provider:* `usecase/checkout.Service` (Go import `checkout -> workspace`, already transitive via `terminal`; `checkout` constructed before `workspace` in `internal/app/service.go:287-300`).
  - *Consumer-owned value:* `workspace.LiveWorktree{ Entry workspace.LinkedWorktreeEntry, Info workspace.CheckoutInfo, PhysicalPath string }`.
  - *Methods:*
    - `ListProjectLiveWorktrees(ctx context.Context, projectKey string) ([]LiveWorktree, error)` — resolves the verified live project anchor (`resolveProjectAnchor`: registered project + live `MatchesMain` + `RootReader.Worktree == physical`) and returns verified live linked worktrees (excluding main, bare, prunable, scratch, guarded, and inaccessible siblings; returning an error if anchor verification, `ListLinkedWorktrees`, `CheckoutGuarded`, or context fails).
    - `VerifyProjectWorktreePath(ctx context.Context, projectKey, worktreePath string) (LiveWorktree, error)` — unconditionally verifies the registered project anchor, host policy, strict canonical path equality, `!CheckoutGuarded`, live membership, `MatchesLinked`, and effective Git top-level equality (`RootReader.Worktree`).
    - `VerifyImportCandidate(ctx context.Context, repoRoot, gitCommonDir, physicalPath string) (LiveWorktree, error)` — verifies a canonicalized path against a resolved Git project's live worktree inventory (`!CheckoutGuarded`, `EligibleForImport`, `MatchesLinked`, `Info.Branch == Entry.Branch`, `RootReader.Worktree == physical`), mapping ineligible/main/scratch/foreign cases to `workspace.ErrImportNotEligible` (`422`) while preserving protected/missing/context errors.
- **`workbench.WorkspaceCheckouts` (`internal/usecase/workbench/interfaces.go`, `review_selection.go`):**
  - *Consumer:* `usecase/workbench`; *Provider:* `usecase/checkout.Service`.
  - *Consumer-owned values:* `workbench.LiveWorktree{ Info workspace.CheckoutInfo, PhysicalPath string }` and `workbench.TaskRepoAnchor{ Root string, GitCommonDir string, AllowMain bool }`.
  - *Change:*
    - `ReviewSelection` (`review_selection.go`) adds `WorktreePath mo.Option[string]`.
    - `ReviewRoot` carries `Checkout mo.Option[workspace.CheckoutInfo]` (the just-verified `CheckoutInfo` from `ResolveReviewRoot`) plus resolved `BaseRef`, eliminating redundant downstream `InspectReviewCheckout` calls on task/project `worktree_path` reads.
    - Add `ResolveTaskAnchor(ctx context.Context, origins []ReviewOrigin) (TaskRepoAnchor, RootObservation, error)` (accepting the already-fetched ordered origins so `Reviewer.Checkouts` reads `ReviewDirectories` once), `ListTaskLiveWorktrees(ctx context.Context, anchor TaskRepoAnchor, launchRoot mo.Option[string]) ([]LiveWorktree, error)`, and `CheckoutGuarded(ctx context.Context, path string) (bool, error)` (for Priority 2 member guard exclusion).
- **`filebrowser.Workspaces` (`internal/usecase/filebrowser/interfaces.go`):**
  - *Consumer:* `usecase/filebrowser`; *Provider:* `usecase/checkout.Service`.
  - *Change:*
    - Add `ResolveTaskCheckoutDirectory(ctx context.Context, taskID string, sessionID, worktreePath mo.Option[string]) (string, error)` (leaving `ResolveTaskDirectory` intact for non-browser callers like `TaskMentionDirectory`).
    - Extend `ResolveProjectCheckoutDirectory(ctx context.Context, projectKey string, worktreeID, worktreePath mo.Option[string]) (string, error)`.
- **`webfile.RootVerifier` (`internal/usecase/webfile/interfaces.go`):**
  - *Consumer:* `usecase/webfile`; *Provider:* `usecase/checkout.Service`.
  - *Change:* `FileCheckout` adds `WorktreePath mo.Option[string]`; `VerifyFileRoot` validates `session_id`, `worktree_id`, or `worktree_path` against `ExpectedRoot` (and enforces `!CheckoutGuarded` for member and `worktree_path` targets).
- **`terminal.DirectoryResolver` (`internal/usecase/terminal/interfaces.go`):**
  - *Consumer:* `usecase/terminal`; *Provider:* `usecase/checkout.Service`.
  - *Change:* Add `ResolveTaskWorktreePath(ctx context.Context, taskID, worktreePath string) (string, error)` and extend `ResolveProjectCheckoutDirectory` with `worktreePath mo.Option[string]` (performing live verification including guard exclusion and effective top-level equality; `ProjectCheckoutScope` stays recorded-only for `main`/`worktree_id`).
- **`gitops.CheckoutAuthorizer` (`internal/usecase/gitops/interfaces.go`):**
  - *Consumer:* `usecase/gitops`; *Provider:* `usecase/checkout.Service`.
  - *Change:* Add `WorktreePath mo.Option[string]` to `CheckoutAuthTarget`; `AuthorizeCheckout` resolves and verifies `worktree_path` and enriches `ProjectKey` and `WorktreeBaseRef` from the verified `CheckoutInfo` via `ResolveCheckoutBinding`.
- **`liveworkspace.ReviewOwnerResolver` & `liveworkspace.GitMetadataResolver` (`internal/usecase/liveworkspace/interfaces.go`):**
  - *Consumers:* `usecase/liveworkspace`; *Providers:* `usecase/checkout.Service` and `infra/projectdir.Review`.
  - *Change:*
    - `ReviewOwner` adds `WorktreePath mo.Option[string]`.
    - `ReviewOwnerResolver` adds:
      - `ResolveWorktreeInventoryRoot(ctx context.Context, owner ReviewOwner) (string, error)` — **always** returns a verified live working-tree root (never an untagged `.git` metadata directory), verifying stored `GitCommonDir` equality for registered projects and applying the shared task anchor fallback when a task's own root is missing.
      - `ResolveCheckoutIdentityDir(ctx context.Context, owner ReviewOwner) (string, error)` — authorizes any active checkout selector (root, `session_id`, `worktree_id`, or `worktree_path`) and returns its verified physical directory.
    - `GitMetadataResolver` adds `ResolveWorktreeInventoryWatch(ctx context.Context, workingTreeRoot string) (WatchBinding, error)` and `ResolveCheckoutIdentityWatch(ctx context.Context, dir string) ([]WatchBinding, error)`.
- **`web.ReviewUsecase` (`internal/controller/web/checkout_interfaces.go`):**
  - *Consumer:* `controller/web`; *Provider:* `usecase/workbench.Reviewer`.
  - *Change:* Add `Checkouts(ctx context.Context, taskID string) (TaskCheckouts, error)` and drop `selectedOnly bool` from `Changes`.
- **`web.ProjectUsecase` & `web.CheckoutStatusUsecase` (`internal/controller/web/interfaces.go`, `scoped_workspace_reads.go`):**
  - *Consumer:* `controller/web`; *Provider:* `usecase/workspace.Service`.
  - *Change:*
    - `ListProjectWorktrees(ctx context.Context, projectKey string, includeStatus, includeUnregistered bool) (ProjectWorktrees, error)`
    - `CheckoutStatus(ctx context.Context, projectKey string, worktreeID, worktreePath mo.Option[string]) (WorktreeView, error)`
    - Remove `DiscoverExternalWorktrees`.
- **`workspace.StatusParams` (`internal/usecase/workspace/git.go`):**
  - *Change:* Add `DisplayLocked mo.Option[bool]` (`Some(locked)` for verified display rows, `None` for full removal checks) so `infra/gitworktree.InspectWorktreeStatus` skips redundant `ListLinkedWorktrees` and removal-only Git calls on unregistered rows while preserving locked/dirty/unpushed facts.

### Contracts

#### Operator Web HTTP / SSE / WebSocket Contract (`api/operator/main.tsp`)

Co-deployed atomically with embedded `web/` assets (per `prd.md` Technical Supplement; no legacy adapters):

- **Added endpoint:**
  - `GET /api/v1/web/tasks/{id}/checkouts` (`operationId: GetTaskCheckouts`):
    - Response `200`: `WebTaskCheckouts`:
      ```tsp
      model WebReviewWorkspace {
        session_ids?: string[];
        worktree_path?: string;
        physical_cwd: string;
        root?: string;
        branch?: string;
        is_main?: boolean;
        problem?: WebReviewProblem;
      }

      model WebTaskCheckouts {
        root_branch?: string;
        root_path?: string;
        initial_git_error?: string;
        workspaces: WebReviewWorkspace[];
      }
      ```
    - Errors: `WebReviewFailure` (`403`, `404`, `409`, `422`, `500`, `503`).
- **Modified endpoints and models:**
  - `GET /api/v1/web/tasks/{id}/changes` (`GetChanges`): remove `@query selected_only`; add `@query worktree_path?: string`; add `400 ErrorDetail` response. `WebChanges` drops `workspaces`, `root_branch`, `root_path`; `WebReviewError` drops `workspaces`, `root_branch`, `root_path` (retaining `code`, `error`, `initial_git_error`).
  - `GET /api/v1/web/projects/{projectKey}/changes` (`GetProjectChanges`): add `@query worktree_path?: string`.
  - `GET /api/v1/web/tasks/{id}/diff` (`GetDiff`) and `GET /api/v1/web/projects/{projectKey}/diff` (`GetProjectDiff`): add `@query worktree_path?: string`.
  - `PUT /api/v1/web/tasks/{id}/diff/file` (`SaveTaskDiffFile`) and `PUT /api/v1/web/projects/{projectKey}/diff/file` (`SaveProjectDiffFile`): add `worktree_path?: string` to `WebDiffFileSaveRequest`.
  - All task and project GitOps routes (`WebGitCheckoutTarget`, `WebProjectGitCheckoutTarget`, `GitReviewStatus`, `ProjectGitReviewStatus`): add `worktree_path?: string`.
  - `GET /api/v1/web/tasks/{id}/files/tree`, `GET /api/v1/web/tasks/{id}/files/search`, `POST /api/v1/web/tasks/{id}/file-decorations`: add `@query session_id?: string` and `@query worktree_path?: string`.
  - `GET /api/v1/web/projects/{projectKey}/files/tree`, `GET /api/v1/web/projects/{projectKey}/files/search`, `POST /api/v1/web/projects/{projectKey}/file-decorations`: add `@query worktree_path?: string`.
  - `POST /api/v1/web/files/open` (`WebOpenFileRequest`): add `session_id?: string` and `worktree_path?: string` (allowed only with `scope: "project"` and matching owner).
  - `POST /api/v1/web/code/definition` and `POST /api/v1/web/code/references` (`WebCodeNavigationRequest`): add `worktree_path?: string` (body extension on existing `/api/v1/web/code/{definition,references}` routes; exclusive of `token`).
  - `GET/POST /api/v1/web/tasks/{id}/terminals` and `GET/POST /api/v1/web/projects/{projectKey}/terminals` (`WebTerminalCreateRequest`, `WebProjectTerminalCreateRequest`, `ListWebTerminals`, `ListWebProjectTerminals`): add `worktree_path?: string`; add `403`, `409`, `422` `WebTerminalError` responses to `ListWebTerminals` and `ListWebProjectTerminals` for unverified `worktree_path` rejection.
  - `GET /api/v1/web/projects/{projectKey}/worktrees` (`GetProjectWorktrees`): add `@query include_unregistered?: boolean = false`; extend `WebProjectWorktrees` with `unregistered_worktrees?: WebUnregisteredWorktree[]` and `unregistered_error?: string`:
    ```tsp
    model WebUnregisteredWorktree {
      project_key: string;
      path: string;
      branch?: string;
      detached: boolean;
      importable: boolean;
      active_chat_count: int32;
      running_count: int32;
      status?: WebWorktreeGitStatus;
    }
    ```
  - `GET /api/v1/web/projects/{projectKey}/checkout-status` (`GetCheckoutStatus`): add `@query worktree_path?: string`; add `WebWorkspaceForbidden` (`403`) and `WebWorkspaceUnprocessable` (`422`).
  - `PUT /api/v1/web/monitor/demand` (`WebMonitorInterest`, `WebMonitorInterestKind`): add `worktrees` and `checkout` to `WebMonitorInterestKind`, and add `worktree_path?: string` to `WebMonitorInterest`.
  - Error enums (keeping enum members and positional `x-enum-varnames` strictly aligned):
    - Append `unknown_session` / `"WebFileBrowserErrorUnknownSession"` to `WebFileBrowserErrorCode`.
    - Append `unknown_session` / `"WebFileErrorUnknownSession"` to `WebFileErrorCode`.
- **Removed endpoint and models:**
  - Remove `GET /api/v1/web/projects/{projectKey}/worktrees/discover` (`DiscoverExternalWorktrees`), `WebExternalWorktreeCandidates`, and `WebExternalWorktreeCandidate`. (`POST /api/v1/web/projects/{projectKey}/worktrees/import` stays unchanged.)
- **Unchanged endpoints and `webmonitor` boundary:** `GET /api/v1/web/tasks/{id}/mentions` (composer mentions remain conversation-scoped), `GET /api/v1/web/tasks/{id}/checkout-observation`, `GET /api/v1/web/files/{token}/availability`, `DELETE /api/v1/web/terminals/{id}`, `internal/usecase/webmonitor` (sidebar/board navigation cards, task stream `workspace_changed`/`task_changed`, and monitor feed transport require no new checkout-roster endpoints or `worktree_path` parameters), and all MCP tools.

#### Selector Validation and Error Classification (`controller/web`)

Centralize validation in shared helpers (`taskReviewTarget`, `projectReviewTarget`, `taskFileBrowserTarget`, `projectFileBrowserTarget`, `taskGitCheckoutTarget` / `projectGitCheckoutTarget` in `gitops_types.go`, `validMonitorInterest`):

- **Input validation (`400`):** On every updated operation's declared selector fields (leaving unchanged `mentions` and `checkout-observation` untouched):
  - Reject explicit empty or whitespace-only `worktree_path`, `session_id`, or `worktree_id` (checking pointer presence *before* `lo.FromPtr` in `ReplaceMonitorDemand` and all query/body parsers so `"worktree_path": ""` never silently degrades to root).
  - Reject `worktree_path` containing NUL (`\x00`) or non-absolute paths (`!filepath.IsAbs(p)`).
  - Reject mutually exclusive combinations: task `session_id` + `worktree_path`; project `worktree_id` + `worktree_path`; `scope: "host"` browser open or monitor demand carrying any of `session_id`, `worktree_id`, or `worktree_path`; `kind: "worktrees"` carrying anything other than `task_id` XOR `project_key`; `kind: "checkout"` carrying `scope`, `path`, or `token`; `kind: "row"` without `project_key` or with `worktree_id` + `worktree_path` or task/browser/token fields; `token`-backed `kind: "file"` or `WebCodeNavigationRequest` carrying any checkout field (including `worktree_path`).
- **Workspace error mapping (`internal/controller/web/workspace_errors.go`):** Explicitly classify checkout sentinels **before** the generic `fs.ErrNotExist` fallback:
  - `workspace.ErrWorkingDirectoryProtected` -> `403` (`protected_path`)
  - `workspace.ErrStaleCheckout` -> `409` (`stale_checkout`)
  - `workspace.ErrMissingWorkingDirectory` -> `422` (`missing_directory`)
  - Keep `workspace.ErrImportNotEligible` -> `422` (`import_not_eligible`) for `ImportExternalWorktree`.
- **File browser and open error mapping (`file_browser.go`, `files.go`, `usecase/webfile/browser.go`, `usecase/webfile/save.go`):**
  - Map `review.ErrUnknownSession` / `web.ErrUnknownSession` -> `404` (`unknown_session`), and map `review.ErrUnknownTask`/`review.ErrProtected`/`review.ErrStale`/`review.ErrMissingDirectory` consistently alongside `workspace.Err*` across `file_browser.go`, `files.go`, and `webfile/save.go` (`projectSaveAdmissionError`).
  - On initial `OpenWebFile` (`OpenBrowserFile`), preserve `403` (`protected_path`) for `workspace.ErrWorkingDirectoryProtected` / `webfile.ErrDenied` rather than flattening initial protected-path denial into `404 grant_invalid` (keeping `404 grant_invalid` for invalid/expired/revoked tokens on token-based routes).
- **Terminal list/create error mapping (`terminal.go`, `project_terminal.go`):** Translate task-origin review sentinels (`review.ErrProtected`, `review.ErrStale`, `review.ErrMissingDirectory`, `review.ErrNotRepository`, `review.ErrUnknownTask`, `review.ErrUnknownSession`) into the corresponding `WebTerminalError` codes (`403 protected_path`, `409 stale_checkout` / `launch_unavailable`, `422 missing_directory`, `404 unknown_task` / `unknown_session`), returning structured `403`/`409`/`422` from `ListWebTerminals` and `ListWebProjectTerminals` when `worktree_path` fails live verification.
- **Monitor demand rejection semantics:** `PUT /api/v1/web/monitor/demand` returns HTTP `400` on malformed shape and HTTP `202` for a valid demand replacement; individual unauthorized or missing targets fail asynchronously via per-key SSE `MonitorItem{ state: "unavailable", reason: "target_unavailable" }` with zero admitted native watches or leaked data (preserving mixed valid/invalid demand sets without adding synchronous Git I/O to demand submission).

#### Frontend URL and Browser Storage Contracts

- **Chat View URLs (`/tasks/:id`, `/tasks/:id/sessions/:sessionId`):**
  - Explicit subagent checkout override: `?worktree=<sessionId>` (existing).
  - Explicit live repository checkout override: `?worktree_path=<canonicalPath>` (new; mutually exclusive with `worktree` and `checkout`).
  - Explicit return to chat checkout while inside Subagent Detail (`/tasks/:id/sessions/:sessionId`): `?checkout=root` (new; stripped when navigating back to `/tasks/:id` where root is default).
- **Project View URLs (`/projects/:projectKey`):**
  - Main checkout: neither `checkout` nor `worktree_path`.
  - Registered worktree: `?checkout=<worktreeId>` (existing).
  - Unregistered live worktree: `?worktree_path=<canonicalPath>` (new; mutually exclusive with `checkout`).
- **Standalone Diff URLs (`/tasks/:id/diff`, `/projects/:projectKey/diff`):**
  - `buildDiffRoute` and `DiffViewerPage` encode/decode `worktree=<sessionId>`, `checkout=<worktreeId>`, or `worktree_path=<canonicalPath>`.
- **Browser `localStorage` comparison-base memory:** Existing key `subfleet.git.base:[root, branch]` (`web/src/components/changes/ChangesPanel.tsx`) remains unchanged and compatible across main, registered, and unregistered worktrees.

### Behavior and Configuration

#### 1. Repo Anchor, Verified Discovery, and Direct `worktree_path` Admission (`usecase/checkout`)

- **Shared live repository anchor (`resolveRepoAnchor`):** Always resolves a **verified live working-tree root** (`anchorRoot`), its canonical `gitCommonDir`, and `allowMain bool` (never returning an untagged `.git` metadata directory):
  - *Project owner (`resolveProjectAnchor`):* calls `s.resolveProjectCheckout(ctx, projectKey, mo.None())` (requiring a registered project and verifying live `MatchesMain(p.RootPath, p.GitCommonDir.OrEmpty())`) AND confirms `s.roots.Worktree(ctx, p.PhysicalCWD) == p.PhysicalCWD`, preventing a replaced or redirected repository from supplying another repo's inventory or watch. `allowMain = false`.
  - *Task owner (`resolveTaskAnchorFromOrigins`):* reads ordered `origins` once via `s.origins.ReviewDirectories(ctx, taskID)` (ordered root-first, then members by `created_at_ms ASC, id ASC` in `internal/repository/inspection/review.go`):
    1. If `origins[0]` (chat root) resolves to a live Git checkout (`s.roots.Worktree` + `workspace.ContainsPath(root, origins[0].PhysicalCWD)` + `s.InspectReviewCheckout`), use `anchorRoot = root`, `gitCommonDir = info.GitCommonDir`, `allowMain = info.IsLinked` (rejecting redirected `core.worktree` origins that do not contain `origins[0].PhysicalCWD` as `review.ErrStale`).
    2. If `origins[0]` is missing on disk and `origins[0].GitCommonDir` was recorded at launch: first check whether a registered project for that `GitCommonDir` (`projectid.Key(common, ...)`) has a live main checkout passing `MatchesMain(p.RootPath, common)` and `Worktree(ctx, p.RootPath) == p.RootPath`; otherwise scan `origins[1:]` in deterministic order for the first surviving live member whose `s.roots.Worktree` satisfies `workspace.ContainsPath(root, origin.PhysicalCWD)` and whose `InspectReviewCheckout` matches `common`. When found, use that verified live working-tree root as `anchorRoot` (setting `allowMain = origins[0].PhysicalCWD != mainRoot` when known, else `true` if `anchorRoot` is linked). Skip stale members (including non-containing redirects) and stop immediately on cancellation. If none verifies, return the stale diagnostic if encountered, otherwise `review.ErrMissingDirectory`.
- **Shared verified discovery (`listVerifiedWorktrees`):**
  1. Call `s.git.ListLinkedWorktrees(ctx, anchorRoot)`. Propagate listing errors (preserving partial-failure diagnostics in callers).
  2. For each `entry`:
     - Apply `entry.EligibleForInspection(s.agentScratchPatterns, allowMain)`. (For `git init --separate-git-dir` where `entry.IsMain && entry.Path == gitCommonDir`, treat the raw metadata path as non-checkout rather than matching a working tree.)
     - Resolve `physical, err := s.dirs.ResolveWorkingDirectory(entry.Path)`. On context cancellation return `ctx.Err()`; on per-sibling denial/absence log at debug and skip that sibling.
     - Check `guarded, err := s.repo.CheckoutGuarded(ctx, physical)`. Return DB errors; skip guarded paths (`creating`, active removal, failed-cleanup rows).
     - Inspect `info, err := s.git.InspectCheckout(ctx, physical)`. On context cancellation return `ctx.Err()`; on per-sibling error skip that sibling; otherwise require `info.MatchesLinked(physical, mo.Some(gitCommonDir))` (or `info.MatchesMain(physical, gitCommonDir)` when `allowMain && entry.IsMain`).
     - Deduplicate by canonical `physical` path and return `[]verifiedWorktree`.
- **Unconditional direct `worktree_path` admission (`ResolveTaskWorktreePath` / `VerifyProjectWorktreePath`):**
  1. Resolve `anchorRoot`, `gitCommonDir`, `allowMain` via `resolveRepoAnchor`.
  2. Resolve `physical, err := s.dirs.ResolveWorkingDirectory(requestedPath)`:
     - `ErrWorkingDirectoryProtected` -> `ErrWorkingDirectoryProtected` / `review.ErrProtected` (`403`).
     - `fs.ErrNotExist` / `ENOTDIR` -> `workspace.ErrMissingWorkingDirectory` / `review.ErrMissingDirectory` (`422`).
     - Require strict canonical equality `physical == requestedPath` (rejecting both symlink aliases and uncleaned lexical forms like `/a/../wt` with `workspace.ErrStaleCheckout` / `review.ErrStale`, `409`).
  3. Check `guarded, err := s.repo.CheckoutGuarded(ctx, physical)`: reject guarded paths (`409` `ErrStaleCheckout` / `ErrTerminalLaunchGuarded`).
  4. List `s.git.ListLinkedWorktrees(ctx, anchorRoot)` and locate the entry whose resolved canonical path matches `physical` and passes `entry.EligibleForInspection(s.agentScratchPatterns, allowMain)`. Reject absence/ineligibility (`409` `ErrStaleCheckout`).
  5. Inspect `info, err := s.git.InspectCheckout(ctx, physical)` and verify `info.MatchesLinked(physical, mo.Some(gitCommonDir))` (or `info.MatchesMain(physical, gitCommonDir)` when `allowMain && entry.IsMain`). Reject mismatch (`409` `ErrStaleCheckout`).
  6. Unconditionally verify effective Git top level: `top, err := s.roots.Worktree(ctx, physical)` must satisfy `err == nil && top == physical` (rejecting per-worktree `core.worktree` redirects with `409` `ErrStaleCheckout`).
  7. When `expectedRoot` is provided, require `expectedRoot == physical` (`409` `ErrStale`). Reuse the already-verified `info` directly in `ResolveCheckoutBinding(ctx, info)` (for both task and project `worktree_path` targets so ready managed worktrees selected by path retain their recorded creation base in `ReviewRoot.BaseRef` without a second `InspectReviewCheckout` call).

#### 2. Local-First Comparison Base Precedence (`domain/gitops` & `infra/gitworktree`)

- **`infra/gitworktree.ObserveRefs` (`internal/infra/gitworktree/refs.go`):**
  - Keep `DefaultRef` (`authoritativeDefault`) untouched for `ListRefs` (creation picker) and `status.go` (branch deletion safety).
  - Populate dual observations:
    - `RemoteDefaultRef`: when `DefaultRemote` is present, equals `DefaultRef` (`<remote>/HEAD` -> `<remote>/main` -> `<remote>/master`); otherwise `mo.None[string]()`.
    - `LocalDefaultRef`:
      - If `RemoteDefaultRef` is present: check ONLY `refs/heads/<defaultBranchName(remoteDefault, defaultRemote)>` in `names` (matching `prd.md` `FRQ.07`: when a remote default exists, e.g., `origin/trunk`, prefer `refs/heads/trunk`; if no local `trunk` exists, leave `LocalDefaultRef` empty so comparison falls back to `origin/trunk` rather than an unrelated local `master`, keeping `Changes` and Hosted Review aligned).
      - Otherwise (no remote or remote has no observed default): reuse `authoritativeDefault(ctx, repoRoot, "", names)` (local `main` then `master`).
- **`domain/gitops.ComparisonBaseInput.ResolveComparisonBase()` (`internal/domain/gitops/state.go`):**
  - Step 1 (**`DefaultBaseRef`**):
    1. If `wb, ok := in.WorktreeBase.Get()` is present AND NOT an implicit self-reference (`!(in.CurrentBranch.IsSome() && !in.Detached && wb == "refs/heads/"+in.CurrentBranch.OrEmpty())`): `DefaultBaseRef = mo.Some(wb)`.
    2. Else let `onLocalDefault := !in.Detached && in.CurrentBranch.IsSome() && in.LocalDefaultRef == mo.Some("refs/heads/"+in.CurrentBranch.OrEmpty())`.
    3. If `onLocalDefault`: prefer `in.RemoteDefaultRef`, else `in.LocalDefaultRef` (guaranteed `Some`).
    4. Else (non-default branch or detached `HEAD`): prefer `in.LocalDefaultRef`, else `in.RemoteDefaultRef`, else `in.FirstLocalRef`.
  - Step 2 (**`BaseRef`**):
    - If `req, ok := in.RequestedBase.Get()` is present: `BaseRef = mo.Some(req)`.
    - Else: `BaseRef = DefaultBaseRef`.
- **`infra/gitops.applyBase` (`internal/infra/gitops/inspect.go`):** Validates `worktreeBase` and `requestedBase` via existing `validBase` (silently dropping exit-128 stale refs while preserving observation errors in `HistoryError`), constructs `ComparisonBaseInput` (with `FirstLocalRef` from `refs.Local[0].Ref` when non-empty), and assigns `state.DefaultBaseRef` and `state.BaseRef` from `ResolveComparisonBase()`.
- **Hosted Review (`internal/usecase/gitops/review.go`):** Existing `selectReviewPair` stays unchanged: inferred target names are remapped to the selected remote's observed tracking ref (`observedTrackingRef`) when present.

| Checkout State | Valid Manual `RequestedBase` | Valid Managed `WorktreeBase` | `DefaultBaseRef` | Effective `BaseRef` |
| --- | --- | --- | --- | --- |
| Any checkout | `refs/remotes/origin/master` | any | per rules below | `refs/remotes/origin/master` |
| Managed worktree on `feat/x` | none | `refs/heads/feat/parent` | `refs/heads/feat/parent` | `refs/heads/feat/parent` |
| Managed direct local checkout on `feat/x` | none | `refs/heads/feat/x` (self-ref skipped) | `refs/heads/master` | `refs/heads/master` |
| Unregistered/imported branch `fix/y` (`master` ahead of `origin/master`) | none | none | `refs/heads/master` | `refs/heads/master` |
| Detached `HEAD` linked worktree (remote exists) | none | none | `refs/heads/master` | `refs/heads/master` |
| Feature branch when `origin/HEAD -> origin/trunk` and no local `trunk` | none | none | `refs/remotes/origin/trunk` | `refs/remotes/origin/trunk` |
| Feature branch when local `master` deleted (only `origin/master` exists) | none | none | `refs/remotes/origin/master` | `refs/remotes/origin/master` |
| On local default `master` itself (`origin/master` exists) | none | none | `refs/remotes/origin/master` | `refs/remotes/origin/master` |
| Local-only repo on `master` (no remote) | none | none | `refs/heads/master` | `refs/heads/master` |
| Local-only repo with only `alpha` / `beta` (no `main`/`master`) | none | none | `refs/heads/alpha` (first available local) | `refs/heads/alpha` |
| Unborn repo with zero local refs | none | none | `None` | `None` |

#### 3. Chat Checkout Roster and Single-Checkout Changes (`usecase/workbench`)

- **`Reviewer.Checkouts(ctx, taskID)` (`internal/usecase/workbench/review.go`):**
  1. Fetch ordered origins ONCE via `s.bindings.SelectReviewOrigins(ctx, taskID, mo.None[string]())`.
  2. Resolve the repository anchor from those exact `origins` via `s.bindings.ResolveTaskAnchor(ctx, origins)` (supporting fallback to a registered project or surviving sibling when `origins[0]` was removed). Use the separate launch `RootObservation{Root, Info, Err, InspectErr}` from one containment-checked `Worktree` lookup and, on success, one `InspectReviewCheckout` call to seed `known` by launch CWD and populate `RootBranch`, `RootPath`, `InitialGitError` (from the recorded origin), and `workspaces[0]`. Set `IsMain` only on successful inspection. A fallback never replaces this observation. Propagate operational anchor errors (including Git timeouts, Git unavailability and unexpected I/O). Only missing, non-repository, unrecorded or stale directories permit an absent anchor. Determine `commonDir` from `anchor.GitCommonDir` when a live anchor exists, else `origins[0].GitCommonDir` (so removed subagent disclosures still surface even if every live checkout of the repo vanished).
     - **Priority 1 (Chat root):** Record `root.Root` (when live) in `seenRoots`.
     - **Priority 2 (Subagent checkouts):** Walk `origins[1:]` in deterministic chronological order:
       - Missing directory whose launch-time `GitCommonDir == commonDir`: group by `PhysicalCWD` in `removed` rows, appending each member's `SessionID` to `row.SessionIDs`, with `Removed: true` and `Err: ErrMissingDirectory`.
       - When a live anchor exists and the member is a live linked worktree of the same repository with `w.Root != root.Root` and `workspace.ContainsPath(w.Root, member.PhysicalCWD)` (preserving CLI-agent scratch directories directly occupied by a chat subagent per `FRQ.01`): verify `!s.bindings.CheckoutGuarded(ctx, w.Root)` (skipping guarded creating/removing rows) and group by canonical `w.Root`, appending each member's `SessionID` to `row.SessionIDs` in order (no `Shared`, no `SessionCount`).
     - **Priority 3 (Other live repository worktrees, when a live anchor exists):** Call `s.bindings.ListTaskLiveWorktrees(ctx, anchor, root.Root)` (exclude the observed launch root before sibling inspection, not a fallback anchor). Skip any canonical root already in `seenRoots`. Preserve the order established once in `checkout.listVerifiedWorktrees`: named branches alphabetically by `Branch` (tie-break `PhysicalPath`), followed by detached `HEAD` entries alphabetically by `PhysicalPath`. Emit each with `WorktreePath: mo.Some(physical)`, `PhysicalCWD: physical`, `Root: mo.Some(physical)`, `Branch: info.Branch`, `IsMain: !info.IsLinked`.
- **`Reviewer.Changes(ctx, target, base, commit)`:**
  - Always reads ONLY the single target checkout (`root`, `session_id`, or `worktree_path` on tasks; `main`, `worktree_id`, or `worktree_path` on projects). Drops `selectedOnly`, `displayWorkspaces`, and embedded `Workspaces`/`RootBranch`/`RootPath`.
  - Passes `selected.BaseRef` (already enriched on `ReviewRoot` during `ResolveReviewRoot` for both task and project `worktree_path` targets) directly into `readHistory` without re-running `InspectReviewCheckout`.

#### 4. Project Roster, Unbound Active Chat Attribution, and Display-Only Status (`usecase/workspace`)

- **`ListProjectWorktrees(ctx, key, includeStatus, includeUnregistered)` (`internal/usecase/workspace/worktrees.go`):**
  - Resolve project registration (`p, registered, err := s.resolveProjectRegistration(ctx, key)`).
  - When `includeUnregistered == false` (`New chat`, `useChatCheckout`, `DeleteTaskWorktreeModal`) or `!registered` (observed-only navigation origins not registered in SQLite): adds no live unregistered discovery.
  - When `includeUnregistered == true` and `registered && p.IsGit()` (Project View):
    1. Call `s.liveWorktrees.ListProjectLiveWorktrees(ctx, p.Key)` (using the exact same verified `resolveProjectAnchor` check as direct path operations and inventory watches).
    2. If discovery fails (and `ctx.Err() == nil`), set `result.UnregisteredError = mo.Some(err.Error())` while keeping `result.Main` and `result.Worktrees` intact (`NRQ.03`).
    3. Filter out paths present in `s.repo.ListActiveWorktreePaths(ctx)` (excluding ready, creating, removing, and cleanup-diagnostic registrations globally).
    4. Preserve the shared `checkout.listVerifiedWorktrees` order. Set `Detached = candidate.Info.Detached` and `Importable = candidate.Entry.EligibleForImport(nil)`.
    5. When `includeStatus == true`, inspect Git status within the existing 4-worker `errgroup` using `StatusParams{ RepoRoot: p.RootPath, WorktreePath: u.Path, BaseRef: mo.None[string](), DisplayLocked: mo.Some(candidate.Entry.Locked) }`. In `infra/gitworktree/status.go`, `DisplayLocked.IsSome()` finishes after `verifyCheckoutTopLevel`, `inspectStatusIndex`, `git status`, `DisplayLocked`, and (for non-detached named branches) `UnpushedCount`, skipping the redundant per-row `ListLinkedWorktrees` call and skipping removal-only checks (`DetachedUnreferencedCommits`, `distinctMergeTarget`, `merge-base --is-ancestor`, `CanDeleteBranch`; those fields are never consulted for deletion safety on unregistered rows).
  - **Active chat attribution (`countProjectCheckouts`):** Index `result.Unregistered` by canonical `Path`. For each `chat` in `s.repo.ListProjectChats(ctx, p.Key)`: if `chat.WorktreeID.IsNone()` and `association` matched neither `Main` nor a registered `Tree`, match `info.Root` against the unregistered map and increment `ActiveChatCount` (if `!chat.Archived`) and `RunningCount` (if `chat.Running`). Only navigation roots (not delegated subagent sessions) are counted.
- **`CheckoutStatus(ctx, key, worktreeID, worktreePath)` (`internal/usecase/workspace/monitor.go`):**
  - When `worktreePath` is present: call `s.liveWorktrees.VerifyProjectWorktreePath(ctx, key, path)`. On failure return the error directly (mapped to `403`/`409`/`422`). Otherwise build `WorktreeView` (with `Worktree.ProjectKey = key`, `Worktree.Path = verified.PhysicalPath`, empty `ID`/`Ownership`, `Checkout = verified.Info`) and observe Git status with `DisplayLocked: mo.Some(verified.Entry.Locked)`.
- **`ImportExternalWorktree(ctx, key, path)` (`internal/usecase/workspace/import.go`):**
  - Resolves `p` (`resolveProject`, returning `ErrNotGitProject` if `!p.IsGit()`), canonicalizes `path` via `s.dirs.ResolveWorkingDirectory(path)` (preserving existing canonicalization and returning `403 protected_path` / `422 missing_directory`), verifies via `s.liveWorktrees.VerifyImportCandidate(ctx, p.RootPath, p.GitCommonDir.OrEmpty(), physical)` + global registration exclusion (`ListActiveWorktreePaths`), returning `workspace.ErrImportNotEligible` (`422`) for main, detached, scratch, already registered, foreign, or branch-mismatch cases before inserting the `external` row.

#### 5. Files, WebFile Grants, CodeNav, Terminal, and GitOps Consumers

- **`filebrowser` (`internal/usecase/filebrowser/`):**
  - `checkoutDirectory(ctx, owner)` forwards `owner.SessionID` and `owner.WorktreePath` to `checkout`:
    - Task `session_id`: verifies task membership first (`SelectReviewOrigins`), then exact recorded member CWD (`VerifySessionDirectory`, preserving subdirectory CWD bounds per `DEC.01`) plus `!CheckoutGuarded(ctx, physical)`.
    - Task `worktree_path`: calls `ResolveTaskWorktreePath` (unconditional effective top-level check and guard exclusion).
    - Project `worktree_path`: calls `ResolveProjectCheckoutDirectory` (unconditional effective top-level check and guard exclusion).
- **`webfile` (`internal/usecase/webfile/`):**
  - `OpenBrowserFile` sets `admission: grantAdmissionProject`, `isReadOnly: false`, and preserves `sessionID`, `checkoutID`, `worktreePath`, `root`, `relativePath` on `grantKey` for `Scope == OpenFileProject` (and `admission: grantAdmissionHost` for `Scope == OpenFileHost`). `service.go` `IssueGrant` sets `admission: grantAdmissionHost`, `isReadOnly: false`, while `documentLinks` preserves lexical self-link `currentToken` reuse (`TestMarkdownSelfLinks`).
  - `reviewKey` (in `navigation.go`) sets `admission: grantAdmissionReview` (for tasks) or `grantAdmissionProject` (for projects), `isReadOnly: false`, and preserves `sessionID`, `checkoutID`, `worktreePath`, `root`, `relativePath`.
  - CodeNav external derivation (`navigation.go:admit`): sets `key.isReadOnly = true` while **retaining** `key.admission` (`grantAdmissionProject` vs `grantAdmissionReview`), `key.sessionID`, `key.checkoutID`, `key.worktreePath`, `key.root`, and `key.relativePath` (the originating checkout anchor); `navigationRoot` continues returning empty for `key.readOnly()`.
  - `grantCheckout(ctx, key)` dispatches strictly on `key.admission` (never falling back to a second verifier):
    - `grantAdmissionHost`: host path policy only (including non-self Markdown `documentLinks` in `webfile/service.go`, which deliberately retain their established host-link semantics so Markdown files can open sibling specs and scratch reports outside the checkout root under host path policy).
    - `grantAdmissionProject`: revalidates via `s.resolver.ResolveProjectFile(ctx, key.browserOwner(), key.relativePath)` verifying `resolved.Root == key.root` (and `resolved.Path == key.path` when `!key.readOnly()`; in `ResolveGrantWatch`, preserving missing-leaf watchability inside a still-valid checkout root while invalidating on missing/guarded/replaced checkout).
    - `grantAdmissionReview`: revalidates via `s.checkouts.VerifyFileRoot(ctx, key.reviewCheckout())` verifying exact `TaskID`, `SessionID`, `WorktreePath`, `!CheckoutGuarded`, and `ExpectedRoot == key.root`.
  - `SaveFile` rejects `key.readOnly()` immediately (`ErrFileGrantInvalid`) and dispatches conditional writes on `key.admission` (`saveProjectGrant`, `saveReviewGrant`, `saveHostGrant`), ensuring saves into disappeared, replaced, or guarded checkouts fail with `ErrStaleCheckout` / `ErrFileGrantInvalid`.
  - `RevokeOrigins` and `RevokeProject` revoke all task/member/project grants including `worktree_path`-scoped grants owned by that deleted task or project. `GetWebFileAvailability` remains a fast token-presence + `IsRegular` hint.
- **`terminal` (`internal/usecase/terminal/`):**
  - For `worktree_path` targets (task or project):
    - `ListTerminals` verifies `worktree_path` live inside `lookupScope` via `checkout.ResolveTaskWorktreePath` / `ResolveProjectCheckoutDirectory` (which runs `CheckoutGuarded` and effective top-level check once) **before** reading `s.sessions`; failure returns the error directly (zero pool lookup, zero unverified sessions exposed, HTTP `403`/`409`/`422`), and success skips the redundant trailing `s.verify` call when `!closing`.
    - `CreateTerminal` keeps existing daemon-closing and global capacity (`maxTerminals`) admission before `lookupScope`, then runs live verification in `lookupScope`, binds `pendingCreate.cwd`, and re-verifies live path identity and CWD equality in `verify` before spawning the PTY.
    - `CloseTerminal` (`DELETE /api/v1/web/terminals/{id}`) stays ID-based so already-rendered tabs remain explicitly closable after directory disappearance without auto-killing shared PTYs on transient read errors.
- **`gitops` (`internal/usecase/gitops/`):**
  - Threads `WorktreePath` into `CheckoutAuthTarget` -> `checkout.AuthorizeCheckout`, preserving per-physical-root mutation locking (`lockCheckout(auth.Root)`) and `NotifyGitChanged(auth.Root)`.

#### 6. Live Monitoring Watchers and Automatic Git Scheduler (`liveworkspace` & `infra/projectdir`)

- **`infra/projectdir/git_monitor.go`:**
  - `ResolveGitWatch(ctx, root)` remains unchanged for `MonitorGit` and `MonitorRow`.
  - `ResolveWorktreeInventoryWatch(ctx, workingTreeRoot)` (for `MonitorWorktrees`):
    1. Verify `actual, err := s.Worktree(ctx, workingTreeRoot)` (`actual == workingTreeRoot`), then run `git rev-parse --path-format=absolute --git-path worktrees` at `workingTreeRoot`. Validate `worktreesDir` and `commonDir = filepath.Dir(worktreesDir)` are absolute and `!s.browser.files.IsDenied(...)`.
    2. Call `stat, err := os.Lstat(worktreesDir)`:
       - **Present (`err == nil && stat.IsDir()`):** Return `WatchBinding{ Path: worktreesDir, Mode: WatchModeNarrowDir, Hint: alwaysRecheckHint, InventoryRole: WatchInventoryOptionalChild }`.
       - **Absent (`errors.Is(err, os.ErrNotExist)`):** Verify `commonDir` is an existing directory and return `WatchBinding{ Path: commonDir, Mode: WatchModeNarrowDir, Hint: absentWorktreesHint(commonDir, worktreesDir), InventoryRole: WatchInventoryAbsentParent }`, where `absentWorktreesHint` is a pure zero-I/O function returning `RecheckHint` for `path == worktreesDir` (Linux) or `path == commonDir` (Darwin parent-only vnode event), and `IgnoreHint` for all other child paths.
       - **Other error:** Return the error untouched.
  - `ResolveCheckoutIdentityWatch(ctx, dir)` (for `MonitorCheckout`):
    1. Binding 1: `WatchBinding{ Path: dir, Mode: WatchModeNarrowDir, Hint: ignoreChildWritesHint, InventoryRole: WatchInventoryCheckoutDir }` (returns `IgnoreHint` on ordinary child file writes; reacts solely to directory removal/replacement via native `WatchLoss` / `WatchUnavailable`).
    2. Binding 2 (when `dir` is inside a Git repo and resolved `HEAD` is not denied): `git rev-parse --path-format=absolute --git-path HEAD` with `WatchModeNarrowFile`, `Hint: gitRefHint`, and `InventoryRole: WatchInventoryNone` (fires `DirtyHint` on `HEAD` atomic replacement during `git switch` / `--detach`, ignoring `HEAD.lock`; on Darwin, transient `WatchLoss` -> `WatchReady` / `WatchChanged` during atomic rename is handled by normal `fswatch` repair without triggering directory-disappearance logic).
- **`usecase/liveworkspace` (`service.go`, `registrations.go`, `git_scheduler.go`):**
  - **Dispatch (`resolve`):** Handle `MonitorWorktrees` and `MonitorCheckout` explicitly **before** the browser catch-all and return their narrow bindings directly (bypassing `resolveGitMetadata` and keeping both **outside** `gitBatch`). Extend `MonitorGit` (`ReviewOwner.WorktreePath`) and `MonitorRow` (`workspace.ResolveCheckoutWatch` checking `interest.WorktreePath` before the empty-ID main branch). Preserve `InventoryRole` on retained `registration` structs.
  - **Reuse existing `state.recheck` & `state.recheckCancel` (no duplicate `recheckPending` flag):**
    - In `queueDirty`'s non-`gitBatch` timer callback: if `state.recheck && state.feed.visible`, invoke `s.recheckBindings(state)` instead of unconditionally publishing `Dirty`.
    - In `retainInterest` (on hidden->visible reveal): preserve `state.recheck` for `MonitorWorktrees` and `MonitorCheckout` alongside `state.checkout != ""`, reset `parentConfirmed` on any retained `WatchInventoryAbsentParent` registration, and schedule recheck on reveal.
    - Keep existing trailing `state.recheck` requeue in `recheckBindings` (generation- and visibility-fenced).
  - **Optional-child loss reconciliation without swallowing real watch failures (`MonitorWorktrees`):**
    - When `WatchLoss` or `WatchUnavailable` arrives on — or synchronous `s.watcher.Apply` fails for — a registration with `InventoryRole == WatchInventoryOptionalChild`: store `r.status` / `r.cause` on `r`, defer publishing `MonitorUnavailable` / `state.warning`, set `state.recheck = true`, and trigger `recheckBindings(state)`.
    - When `recheckBindings` finishes:
      - If `ResolveWorktreeInventoryWatch` transitioned to `WatchInventoryAbsentParent` (`commonDir`), `s.register` retires the obsolete child binding and installs `commonDir` -> `WatchReady` publishes `MonitorReady` + `Dirty: true` with zero false warning or obsolete retry.
      - If `ResolveWorktreeInventoryWatch` returned the **same** `WatchInventoryOptionalChild` path (meaning `<commonDir>/worktrees` still exists on disk and failed natively, e.g., `ENOSPC`, `EACCES`, or synchronous `Apply` error), do **not** treat the unhealthy registration as healthy: retain its `WatchUnavailable`/`WatchLoss` status and original `r.cause`, publish genuine degraded coverage via `refreshCoverage(state)`, and schedule normal exponential backoff (`scheduleRetry(r)`). Never skip re-evaluating an unhealthy `matchingRegistration` (`r.status != WatchReady && r.status != 0`).
  - **Absent-parent post-`Ready` confirmation and Darwin noise suppression (`MonitorWorktrees`):**
    - Track `parentConfirmed bool` on `WatchInventoryAbsentParent` registrations (reset on replacement, uncertain recovery, or reveal). On the non-ready -> `WatchReady` transition when `!r.parentConfirmed`: set `r.parentConfirmed = true` and trigger one bounded `recheckBindings(state)` to close the arming race if the first worktree appeared before the parent watch finished arming.
    - When `recheckBindings` returns the exact same `WatchInventoryAbsentParent` binding and its retained registration is already `WatchReady`: keep the claim untouched and skip `refreshCoverage` / emitting `Dirty: true` (preventing Darwin `NOTE_WRITE` noise on `.git/index.lock` while still emitting `Dirty: true` whenever `commonDir/worktrees` appears, disappears, or receives a child event).
  - **`MonitorCheckout` directory loss:** On `WatchLoss` / `WatchUnavailable` (or synchronous `Apply` failure) of Binding 1 (`InventoryRole == WatchInventoryCheckoutDir`), run `recheckBindings(state)`: if `ResolveCheckoutIdentityDir` fails (`ErrMissingWorkingDirectory` / `ErrStaleCheckout`), release registrations and call `resolutionFailed(state, err)` (`state: "unavailable"`, `reason: "target_unavailable"`, `Dirty: true`); if `dir` still exists and native admission failed (e.g., `ENOSPC`), publish genuine coverage degradation with backoff instead of misreporting directory deletion. Binding 2 (`HEAD`, `WatchInventoryNone`) relies on normal `fswatch` change/repair -> `Dirty: true`.
  - **Automatic Git scheduling (`automatic_git.go`, `liveworkspace/git_scheduler.go`):** Include `WorktreePath` in `automaticTarget`, `fileDecorationTarget` (alongside `SessionID`), `gitOwnerKey`, `knownCheckout` matching, and `resolveReviewWatch` `ReviewOwner` reconstruction.

#### 7. Frontend Coordination, State, and UI Adaptation (`web/`, Aligned with Unified Navigation History)

- **Single effective target, unified navigation history, and DirtyGuard (`navigationHistory.ts`, `useReview.ts`, `MonitorShell.tsx`, `CenterInspectionStage.tsx`):**
  - `navigationHistory.ts`:
    - Add `'worktree_path'` to `workspaceParams`.
    - Introduce one shared `parseCheckoutSelection(pathname, params)` helper with strict canonical precedence (projects: `checkout` > `worktree_path`; tasks: `worktree` > `worktree_path` > `checkout === 'root'`; blank values ignored).
    - Update `ownerKey(pathname, p)` to emit explicit selector-tagged keys (`${pathname}::main` | `::id:<id>` | `::path:<path>` on projects; `${pathname}::default` | `::root` | `::session:<id>` | `::path:<path>` on tasks) so `navigationDocumentKey`, `DirtyGuardContext`'s `isNonDestructiveTransition`, and `NavigationPositionStore` never conflate two checkouts of the same relative path or implicit Detail vs explicit `checkout=root`.
    - Add normalized `taskCheckoutKey` on `TrailEntry` (`default` for omitted and task `checkout=root`; `session:<id>`; `path:<path>`). In `resolveWorkbenchAnchors`, a main task visit qualifies as `rootClosePopOffset` only when `entry.taskKey === targetTask && entry.taskCheckoutKey === current.taskCheckoutKey` — preserving chronological `←` Back (`navigate(-1)`), Forward-preserving `×` Close when the base checkout matches, and explicit-override persistence (`PUSH` to `/tasks/:id?...` stripping detail-only `checkout=root`) whenever the operator changed checkout inside Subagent Detail (including nested sessions, cold URLs, and evicted history, with zero extra location state).
  - `useReview.ts`:
    - Expose `explicitSelection` (`{ kind: 'session', sessionId } | { kind: 'path', worktreePath } | { kind: 'root' } | undefined`) for tasks and `{ worktreeId?, worktreePath? }` for projects.
    - Replace `selectWorktree` with `selectTaskCheckout(next, replace?, run?)` and widen `selectCheckout` to `selectProjectCheckout(next, replace?, run?)`: both stay on `location.pathname` (preserving Subagent Detail), preserve compatible `panel` (and Project `tab`), write mutually exclusive selector params (stripping detail-only `checkout=root` on `/tasks/:id` and on cold Detail exit), clear ALL inspection params (`diff`, `hosted`, `browser`, `grant`, `link`) and URL `hash`, and defer post-commit UI side effects to `history.stageCommand` (`run`). Navigation relies strictly on `RouterBlockerBridge` + `DirtyGuard` (preserving `routeOnly` settings drafts on same-pathname checkout switch while protecting dirty or in-flight-saving editors with Save / Discard / Cancel; no competing manual `confirmNavigation` wrapper).
    - Update `projectDestination` to forward `{ checkout?, worktreePath? }` on same-project settings jumps, and update `CenterInspectionStage` `onOpenStandalone` to carry the effective task `sessionId` or `worktreePath` when launching standalone `/diff` from implicit Detail or a path-selected checkout.
  - **Implicit Subagent Detail resolution & unresolved safety:**
    - Enable `useTaskCheckouts` whenever `visible && !!taskId && (checkoutSurfaceVisible || (!!sessionId && explicitSelection === undefined && (!!review.inspection || expandedTerminal)))` (keeping the `kind: 'worktrees'` monitor active under that same condition).
    - Inside `/tasks/:id/sessions/:sessionId` with `explicitSelection === undefined`:
      - While `taskCheckouts` has no settled data covering the current `sessionId` (initial loading, initial error with no cached data, OR a newly arrived member whose refetch has not yet settled): keep `effectiveTarget = undefined` (preventing `TerminalPane` from auto-launching a root shell and holding checkout-scoped center reads without blocking the transcript!). Render a scoped loading/retry prompt with an explicit "Inspect chat checkout" action (`selectTaskCheckout({ kind: 'root' })`).
      - On first settlement, select `{ kind: 'task', taskId, sessionId }` if a live or removed subagent row includes `sessionId` in `session_ids`, preserving that member's exact `physical_cwd`; otherwise select chat root `{ kind: 'task', taskId }`. Pin either selection for this `(taskId, sessionId)` visit until explicit checkout selection, `←`, or Detail exit. Background roster updates must not silently rebind an open editor or terminal; a deleted selection remains unavailable.
  - **Grouped subagent row selection:** Clicking a grouped subagent row in `CheckoutSwitcher` keeps the current `sessionId` if currently viewing Detail for a member in `row.session_ids`; otherwise selects `row.session_ids[0]`.
  - **Effective working directory (`activeBase`):**
    - Chat root: `snapshot?.task.origin === 'registered' ? snapshot.task.physical_cwd : undefined`.
    - Chat `sessionId`: exact member directory from `snapshot?.sessions.find(s => s.id === sessionId)?.physical_cwd` (or `sessionDetail.session.physical_cwd` ONLY when `sessionDetail.session.id === sessionId`), never substituting another grouped member's `physical_cwd`.
    - Chat `worktreePath`: matched live workspace's `root ?? worktree_path` (`undefined` when missing).
    - Project main: `main?.path ?? project.path`.
    - Project `worktreeId`: `selectedRegistered?.path`.
    - Project `worktreePath`: matched live checkout's `path` across **both** registered `worktrees` (`tree.path === worktreePath && !tree.missing_on_disk`) **and** `unregistered_worktrees` (`u.path === worktreePath`), `undefined` while cold or confirmed missing (keeping **Open in <Editor>** disabled and never falling back to `main`, while keeping another tab's or dirty tab's imported path fully live!).
    - In `ProjectTree` & `FilesPane` (`canBrowseProjectFiles`), allow `target.kind === 'task' && target.worktreePath !== undefined` to issue its project tree request even when `activeBase` is `undefined`, so a missing `worktree_path` receives and displays the daemon's structured `422 missing_directory` / `409 stale_checkout` unavailable state.
- **Chat View roster, `Changes`-to-identity bridge, and `InspectorCheckoutBar` (`useTaskCheckouts.ts`, `InspectorCheckoutBar.tsx`, `CheckoutSwitcher.tsx`, `CheckoutIdentity.tsx`):**
  - `useTaskCheckouts(taskId, memberSessionIds, enabled)` uses a **stable** `queryKey: ['taskCheckouts', taskId]` (so TanStack Query retains prior same-task roster data across background refresh failures per `NRQ.03`), triggering a background `refetch` via `useEffect` whenever the serialized `memberSessionIds` signature changes (and tracking the last settled member signature so implicit Detail never prematurely resolves root for a newly arrived member), registering `{ kind: 'worktrees', task_id: taskId }` via `useMonitorInterest` when `enabled`, and joining `REFRESH_MATRIX.workspace` in `fleetRefresh.ts`.
  - **Active identity sync across BOTH monitoring modes:**
    - When unpinned `Changes` (`useCheckout`) is actively holding `kind: 'git'` for `effectiveTarget`: derive the displayed active branch in `InspectorCheckoutBar` / Project header from fresh same-target (non-placeholder) `changes.data` when available, and track the last-seen `(targetKey, branch, detached, errorCode)` in a ref so whenever a fresh `Changes` response changes branch/detachment relative to the cached roster OR reports classified disappearance (`missing_directory` / `stale` / `protected`), invalidate the lightweight roster (`['taskCheckouts', taskId]` or `['worktreeCounts', projectKey, 'all']`) and (on disappearance) all checkout-scoped query families — never refetching rosters on ordinary file edits or looping on persistent mismatches.
    - Whenever unpinned `Changes` is NOT holding `kind: 'git'` for `effectiveTarget` (including `Files`, `Terminal`, or pinned-commit `Changes`): `MonitorShell` registers `{ kind: 'checkout', ...monitorOwner(effectiveTarget, true) }`; observing BOTH `coverage.tick` (dirty while `ready` -> invalidate lightweight roster for `HEAD` switch) AND `coverage.state` transitions (`'unavailable'` with `reason === 'target_unavailable'`, or recovery to `'ready'` -> invalidate lightweight roster plus all checkout-scoped query families matching `targetKey`).
  - `InspectorCheckoutBar` imports `checkout-switcher.css` directly (so styles load even when `Files` or `Terminal` opens before `Changes`) and renders directly above **Changes**, **Files**, and **Terminal** (never on **Activity**), omitted (`0px` height) when `liveAlternateCount === 0` and root is active. Icons follow checkout identity (`is_main` / `!linkedRoot` -> folder; linked worktree -> worktree icon). Adapts [mockup.html](mockup.html) to Ant Design and Workbench tokens (`docs/guidelines/web-ui.md`, `docs/guidelines/ui-controls-and-navigation.md`):
    - Leading `26×26px` `←` ghost `IconButton` (`Back to <rootLabel>`) while inspecting an alternate (including a missing alternate when `liveAlternateCount === 0`).
    - Active checkout icon and branch (or `Detached HEAD`) with full path tooltip and subtle `--sf-wt-*` tint on alternates.
    - Trailing switcher trigger showing worktree icon, `liveAlternateCount` (excluding missing selection), and caret. Opening the popover triggers an asynchronous refresh and displays **Chat checkout**, **Subagent checkouts** (`×N` from `session_ids.length`), **Other worktrees** (no `External` badge in Chat), collapsed **Removed subagent checkouts** (count badge only when `> 1`), inline search at `>= 5` alternates, and dynamic viewport-fitted height (recomputed on open and `resize` with no fixed `390px` cap, pinning the filter input above the scrolling section list; keeping `HostedReviewView`'s existing `useSearchListHeight` intact).
  - `CheckoutIdentity` drops the duplicate switcher button, `← Back to ...` link, `Shared worktree · Includes changes by others.` notice (`FRQ.06`), and missing-state duplicate branch heading; accepts `removedWorkspaces` from `useTaskCheckouts` to preserve the zero-live removed-only disclosure below **Changes**. `ChangesPanel` uses a neutral branch icon when `InspectorCheckoutBar` is rendered above it, preserving `ChangesToolbar.tsx`'s `.sf-git-scope-label` truncation target (`d042c334`).
  - `useCheckout` drops `selectedOnly`, `mergeSelectedWorkspaces`, and member-ID cache partitioning. `useCheckoutRemoval` disables task-root binding lookup when `target.worktreePath` is set. Member removal (`MonitorRemoval.kind === 'member'`) returns an explicitly selected removed member to root via `selectTaskCheckout({ kind: 'root' })` instead of forcing `panel=changes`.
- **Project View switcher, Worktrees tab, cache isolation, and inline `Import` (`ProjectWorkspace.tsx`, `ProjectSettings.tsx`, `ProjectWorktreesPanel.tsx`, `ProjectCheckoutSwitcher.tsx`, `useProjectWorkspace.ts`, `worktreeOverview.ts`):**
  - **Cache key isolation (`worktreeOverview.ts`, `fleetRefresh.ts`):** `ProjectWorkspace` uses `useProjectStatus` for status and receives counts separately from the shell.
    - Registration-only callers (`useLaunchWorkspace`, `useChatCheckout`): `queryKey: ['worktreeCounts', key, 'registered']` (`include_unregistered=false`). `DeleteTaskWorktreeModal` keeps its dedicated `['worktreeDeletePreview', project, id]` query (`includeStatus=true, includeUnregistered=false`).
    - Project View: `queryKey: ['worktreeCounts', key, 'all']` (`include_unregistered=true`), updated by `{ kind: 'worktrees', project_key: projectKey }`.
    - Full Git status scan (`worktreeStatusQuery`): `queryKey: ['worktreeInitialStatus', key]` (outside the broad `'worktrees'` key in `REFRESH_MATRIX.workspace` and `useTaskLifecycle.ts`, and enabled ONLY when the **Worktrees** tab is exposed + on explicit manual Refresh, skipping 4-worker scans when opening General or a cold preview!).
    - On `200 OK` carrying `unregistered_error`: retain the last successful same-project `unregistered_worktrees` slice (filtering out any path now in fresh registered `worktrees`), mark unregistered navigation stale with compact cue + Retry without clearing prior status to Clean, and clear retained stale data on a clean success without `unregistered_error` (including authoritative empty `[]`).
  - **Discriminated row status (`worktreeOverview.ts`, `useLiveWorkspace.tsx`):** Key merge maps, `useMonitorRows` (prioritizing the active row by `WorktreeRowKey`, not only `worktreeId`), and `checkoutStatus` queries by `WorktreeRowKey` (`main` | `id:<id>` | `path:<path>`). On unregistered row status responses, merge by request key (not absent `response.id`) and update `branch`, `detached = !row.branch && !row.missing_on_disk`, `importable = !row.missing_on_disk && !!row.branch`, and `status`; on `403`/`409`/`422`, invalidate `['worktreeCounts', key, 'all']`.
  - **Project header & `ProjectCheckoutSwitcher`:** Preserve `ProjectWorkspace`'s persistent `ViewHeader` above inline diffs/previews (hidden only in center focus mode, overriding the illustrative early return in `mockup.html` per `docs/guidelines/ui-controls-and-navigation.md`). Replace flat Ant Design `Select` (`170px`/`120px` cap in `project-workspace.css`) with `ProjectCheckoutSwitcher` (grouped **Main checkout**, **Registered worktrees** with `External` pill, **Unregistered worktrees** with trailing-segment-preserving paths, wider natural trigger `220px`/`140px` matching `ProjectWorkspace` Priority+ budgeting, dynamic viewport-fitted height without fixed cap, on-open background refresh, and staying visible whenever an alternate — including a missing `worktree_path` at `0` live alternates — is selected). Header metadata shows the selected checkout's own `active_chat_count` only when non-zero (never substituting project-wide `summary.data.active_count` on a zero-chat worktree); while unregistered, **New chat** uses the project-only preset (`New chat`), and **Open in <Editor>** targets `activeBase` (disabled when missing/cold, never falling back to `project.path`).
  - **`ProjectSettings` & `ProjectWorktreesPanel`:** Remove `importing`/`setImporting` discovery mode from `ProjectSettings` and widen its checkout prop/callback to `{ worktreeId?, worktreePath? }`. Render inline **Unregistered worktrees** below registered worktrees (showing `unregistered_error` inline without hiding registered rows), with click-to-select, vertically aligned `Copy path`, quiet-chrome `.sf-inline-action` `Import` on `importable` rows, trailing icon spacer, and zero delete buttons.
  - **Seamless inline `Import` promotion:** On `importExternalWorktree(projectKey, importedPath)` success returning `created`:
    1. Cancel in-flight `['worktreeCounts', projectKey]` queries, then reconcile any existing `['worktreeCounts', projectKey, 'all']` and `['worktreeCounts', projectKey, 'registered']` caches synchronously (inserting `created` into `worktrees` and removing `created.path` from `unregistered_worktrees`, never fabricating a partial missing cache) **before** any navigation so `checkoutGone` never sees a pre-import snapshot lacking `created.id`, then invalidate `['worktreeCounts', projectKey]`.
    2. Check latest route ref: promote ONLY if still viewing `projectKey === created.project_key && worktreePath === created.path`.
    3. If a center inspection is open OR `hasDirty()` is `true` (covering dirty buffers and in-flight saves while ignoring `routeOnly` settings drafts): stay on `worktree_path = created.path` (which remains authorized via `DEC.01` and resolves cleanly from the registered row by path!) without dismissing the inspection or prompting.
    4. Otherwise (no active inspection and `!hasDirty()`): migrate `useFileBrowser` scope (`rekeyScope(oldKey, newKey)`) and call `selectProjectCheckout({ worktreeId: created.id }, true)` (`replace: true`, `buildSemanticReplaceState`).
- **Host-scope monitor & Terminal cleanup (`useLiveWorkspace.tsx`, `HostBrowser.tsx`, `FileViewer.tsx`, `TerminalPane.tsx`):**
  - Update `useLiveWorkspace.tsx` `priority` map with `worktrees: 2, checkout: 1`; ensure host-scope demands in `HostBrowser.tsx` and `FileViewer.tsx` strip `session_id`, `worktree_id`, and `worktree_path` (and token-backed `kind: 'file'` demands carry no checkout fields); propagate the effective selector to coverage matchers (`FilesPane`, `FileViewer`, `ChangesPanel`, `DiffView`, `useFileBlame`) and all API request encoders (`web/src/api/{workspace,client,git}.ts`, `useCodeNavigation.tsx`).
  - In `TerminalPane.tsx`: set `canLaunch = Boolean(scope && !data?.launch_error && !query.isError)`, surface the `Terminal unavailable` heading + diagnostic when `query.isError` occurs with retained tabs (keeping existing `×` close buttons enabled), and optimistically remove closed tab IDs from matching cached `terminalLists` entries in `close` `onSuccess` without re-enabling launch while unavailable or immediately re-auto-creating the last tab.

#### 8. Configuration

No new configuration keys, CLI flags, or environment variables are added. Existing `AgentScratchPatterns` (`/.claude/worktrees/`, `/.codex/worktrees/`, `/.cursor/worktrees/`, `/.opencode/worktrees/`, `/.gemini/worktrees/`) in `internal/app/workspaces.go` moves from `workspaceuc.Options` to `checkout.New(...)` as its single owner.

#### 9. Verification Strategy

- **Go unit tests (`//go:build !integration`):**
  - `domain/workspace` (`EligibleForInspection`, `EligibleForImport`) and `domain/gitops` (full `ResolveComparisonBase` matrix including mixed remote default `origin/trunk` without local `trunk`, direct-checkout self-ref skip, single `alpha`, `alpha`/`beta`, unborn).
  - `usecase/checkout`, `workbench`, `workspace`, `filebrowser`, `webfile`, `terminal`, `liveworkspace`, `controller/web`: selector validation (including explicit blank strings before `lo.FromPtr`, relative/NUL paths, mutual exclusion), error-code classification (`workspace_errors.go`, `unknown_session`, initial protected open), `CheckoutGuarded`, `session_ids` grouping & order, `include_unregistered=false` isolation, unbound active chat attribution, `grantKey` separate `admission` + `readOnly` revalidation (both Files and Diff derived external grants for subdirectory members, plus independent Markdown host link preservation), and deterministic service-boundary tests for `MonitorWorktrees` optional-child loss (child gone vs same child still present with `ENOSPC` / synchronous `Apply` failure), absent-parent post-`Ready` confirmation, Darwin unchanged-parent suppression, trailing `state.recheck`, and `MonitorCheckout` disappearance/HEAD transitions.
- **Go integration tests (`//go:build integration`):**
  - Real Git tests (`infra/gitworktree`, `infra/gitops`, `usecase/checkout`, `usecase/workbench`, `usecase/workspace`, `usecase/gitops`): local-first comparison matrix, Hosted Review `selectReviewPair` target OIDs, `extensions.worktreeConfig` + `core.worktree` redirect rejection, `git init --separate-git-dir`, `creating` managed worktree exclusion until `ready`, and display-only status (named and detached).
  - Composed real-OS watcher lifecycle test (`infra/projectdir` + `liveworkspace` + `fswatch`): fresh repo -> first add -> second add -> last remove -> re-add, direct `rm -rf` on `MonitorCheckout`, and `git switch` / `--detach` private `HEAD` replacement (event-driven, zero fixed sleeps or test-only production hooks).
- **End-to-end `itestkit` suites (`tests/`):**
  - Update existing schema tests (`api/operator/web_schema_test.go`) and public cases (`tests/cases/workbench/review_mentions_changes_diff.jsonc`, `tests/cases/workbench/worktree_import_and_remove.jsonc`, `tests/cases/workbench/git_operations.jsonc`, `tests/cases/workbench/project_checkout_api.jsonc`) for the evolved co-deployed API.
  - Add E2E suites covering `GET /tasks/{id}/checkouts`, single-checkout `Changes`, `worktree_path` across Changes/Diff/Save/GitOps/Files/CodeNav/Terminal/MonitorDemand (verifying 202 + per-key SSE unavailable refusal on unauthorized targets)/CheckoutStatus, `include_unregistered` + inline `Import` + `Forget`, negative `NRQ.01` matrix, and local-first `Committed` diff baselines.
- **Web unit tests (`npm --prefix web test`) & browser visual/behavioral verification (Playwright):**
  - Vitest suites covering `workspaceTargetKey`, `matchesRemovedWorkspace`, `useReview` (Detail entry/exit with and without explicit overrides), `diffRoute`, `useTaskCheckouts` (stable key + member-ID refetch + unresolved Detail hold), `InspectorCheckoutBar` (identity-based icons, `Changes`-to-identity bridge), `CheckoutSwitcher` (dynamic height, `>= 5` filter, `×N`, removed disclosure), `ProjectWorkspace` / `ProjectSettings` / `ProjectWorktreesPanel` / `worktreeOverview` (distinct `registered`/`all` keys, `worktreeInitialStatus` outside broad invalidation, partial-failure retention, dual-group path lookup after cross-tab or dirty `Import`, cache-reconciled promotion, discriminated row updates including detach/re-attach `importable`), `TerminalPane` (disappearance + retained tab close), and `useWebStream` refresh matrix.
  - Real browser Playwright verification across dark/light themes and `1400px`, `720px`, `390px`, and `320px` viewports testing popover dynamic height on open and resize, keyboard navigation, and zero console errors.
- **Static & build verification:** `task generate`, `task build-web`, `task fmt`, `task fix_dry_run`, `task lint` (`ifaceguard` + Biome/TypeScript), `npm --prefix web test`, `task check` (checking runtime stays within 10% of baseline or justifying any growth), and `task check-race`.

## Performance and Resource Considerations

- **Checkout roster reads:** `GET /api/v1/web/tasks/{id}/checkouts` performs one `git worktree list --porcelain -z` and lightweight `.git`/`HEAD` reads (`InspectCheckout`), without running `git status`, `git diff`, or commit history queries.
- **Incremental isolation for registration-only callers:** `New chat`, `useChatCheckout`, and `DeleteTaskWorktreeModal` call `GET /projects/{projectKey}/worktrees` with `include_unregistered=false` without live discovery. The first two share `['worktreeCounts', key, 'registered']`; `DeleteTaskWorktreeModal` isolates its status preview under `['worktreeDeletePreview', project, id]`.
- **Bounded Project Worktrees status scans:** Moving `worktreeStatusQuery` to `['worktreeInitialStatus', key]` keeps full 4-worker Git status scans out of broad automatic `workspace_changed` invalidations (running full scans only on initial mount and manual Refresh), while `DisplayLocked.IsSome()` eliminates redundant per-row `ListLinkedWorktrees` calls and removal-only Git checks on unregistered rows. Ongoing updates use per-row `GET /projects/{projectKey}/checkout-status`.
- **Incremental OS watch footprint:** Separating `MonitorWorktrees` (1 narrow logical directory target per repo) and `MonitorCheckout` (1 narrow directory + 1 narrow `HEAD` file target when unpinned `Changes` is inactive) adds no recursive working-tree watches, `git ls-files` scans, or `.gitignore` parses for inventory or `Terminal`-only identity tracking, and prevents ordinary source edits in `main` from triggering roster refetches or sibling row scans (pre-existing full Git consumers such as `ProjectTree` decorations or `Changes` keep their existing scoped demands).

## Release Process and Data Migration

- **Prerequisites, compatibility, and migrations:** No infrastructure prerequisites, configuration changes, or SQLite schema migrations are required. Existing browser `localStorage` comparison-base keys (`subfleet.git.base:[root, branch]`) remain compatible. Per `prd.md` Technical Supplement, `/api/v1/web/...` has no independently deployed consumers; breaking contract cleanups (`selected_only`, `shared`, `session_count`, `WebChanges.workspaces`, `GET /projects/{projectKey}/worktrees/discover`) ship atomically with the embedded frontend.
- **Release order:** Single repository and single self-contained binary (`cmd/subfleet` embedding `internal/controller/web/dist/`):
  1. Update `api/operator/main.tsp` and run `task generate` (which runs `go generate ./...` — compiling TypeSpec and running `oapi-codegen` via `api/operator/generate.go` plus regenerating package-local `mockgen` mocks — and then runs `task generate-web-api` to regenerate `web/src/api/schema.gen.ts`). Verify build-tagged integration mock directives separately if any integration-only mock signature changes.
  2. Implement Go domain, infra, usecase, controller, and `internal/app` changes; re-run `task generate` whenever consumer interfaces change.
  3. Implement `web/` changes and run `task build-web` (regenerates TS schema types from `openapi.yaml`, typechecks, builds embedded `dist/`, and enforces startup bundle budgets).
  4. Run full verification (`task fmt`, `task fix_dry_run`, `task lint`, `npm --prefix web test`, `task check`, `task check-race`) and build/restart the `subfleet` binary.
  - *Order risk:* Building Go before `task build-web` embeds stale `dist/` assets incompatible with the updated `/api/v1/web/...` contract; always run `task build-web` before `go build` (`AGENTS.md`).
- **Rollback:** No SQLite schema or persisted data format changes; rolling back requires only restarting the previous `subfleet` binary with its matching embedded `dist/`. Because SSE reconnect reconciles data within an already-loaded browser page rather than forcing a full document reload, operators should save any open drafts and refresh open browser tabs after a version-changing daemon restart or rollback.

## Security Considerations

- Subfleet is a single-developer local tool (`docs/arch.md`). Host safety prevents wrong-checkout operations, unintended edits, and access to protected host paths (`NRQ.01`):
  - Every direct `worktree_path` request across Changes, Diff, Save, GitOps, Files, WebFile grants, CodeNav, Terminal, CheckoutStatus, and Live Monitor Demand passes `usecase/checkout`'s unconditional verification chain: verified live owner repository anchor -> `DirResolver.ResolveWorkingDirectory` (lexical and symlink-hop protected-path denial + strict canonical path equality) -> `!CheckoutGuarded` (blocks rollback-owned `creating`, removing, and failed-cleanup managed worktrees) -> live `ListLinkedWorktrees` membership + `EligibleForInspection` -> `InspectCheckout` (`MatchesLinked` / `MatchesMain` against anchor `GitCommonDir`) -> `RootReader.Worktree == physical` (blocks `core.worktree` redirects).
  - Unverified `worktree_path` terminal list/create requests are rejected before reading the terminal pool (`403`/`409`/`422`), exposing zero sessions.
  - File grants separate original `admission` route from `readOnly` capability and revalidate against full provenance (`origin`, `sessionID`, `checkoutID`, `worktreePath`, `root`) on token open, watch, save, blame, and code navigation; Markdown document links preserve independent host-policy grants.
  - Unregistered and imported external worktrees expose no disk-deletion or `git worktree remove` code path.

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *Dedicated `GET /tasks/{id}/checkouts`, opt-in `include_unregistered`, and isolated cache keys:* Eliminates coupled Git status/discovery work on `Files`, `Terminal`, `New chat`, and chat badges, removes `selected_only`, `mergeSelectedWorkspaces`, `WebReviewError.workspaces`, `shared`, and `GET /projects/{projectKey}/worktrees/discover`, and stops broad `workspace_changed` full-status rescans (net reduction in coupled code and Git I/O).
  - *Two narrow monitor kinds (`worktrees`, `checkout`) reusing existing `state.recheck` + `Changes`-to-identity bridge:* Avoids recursive working-tree watches on `Terminal`-only views while keeping active branch labels, member-backed and path-backed disappearance, last-worktree removals, and arming races accurate without adding duplicate pending flags, polling loops, or `fswatch` changes.
  - *Unconditional direct verification (`CheckoutGuarded` + `RootReader.Worktree`) + `DisplayLocked` status fast path:* Reuses existing guards and avoids a caller-controlled safety bypass (`verifyTopLevel`) while eliminating N×N worktree enumerations on unregistered status rows.
  - *Accepted limitations and rejected heavy mechanisms:*
    - No synthetic SQLite rows, server-side path token map, background polling daemon, cross-process OS locking, persistent terminal-owner registry for vanished `worktree_path` shells, or continuous per-worktree watch for inactive `git worktree move` (mitigated by on-open popover and manual refresh).
    - No reactive dirty-subscription mechanism for deferred post-`Import` URL promotion (staying on the valid `worktree_path` resolved across both live row groups is simpler and completely uninterrupted).
    - No forced browser reload on daemon version change (explicit refresh after saving drafts suffices for this single-developer local tool).
    - Pre-existing `infra/gitops -> infra/gitworktree` peer-adapter composition is kept as explicitly scoped technical debt (`architecture.md`).
- **Overall assessment:** Every retained mechanism addresses a verified real-operation failure mode while simplifying away legacy workarounds, duplicate flags, redundant Git enumerations, and broad automatic full-status scans.
- **Implementation discretion:**
  - Exact internal helper function names, file splits within listed packages, and test fixture builders.
  - Exact CSS class names and Ant Design Popover/Button composition matching [mockup.html](mockup.html) and `docs/guidelines/web-ui.md` tokens.
  - Exact wording of one-off internal error strings and debug `slog` attribute keys (machine-readable API error codes and user-facing labels follow the Contracts section and [mockup.html](mockup.html)).

## Open Questions

None.

## References

- [Problem Statement](problem.md) - Observed operator problems (`PRM.01`, `PRM.02`) and root-level boundaries.
- [Unified Checkout Control Terminology](terms.md) - Shared domain terms.
- [Requirements (PRD)](prd.md) - Approved functional/non-functional requirements (`FRQ.01`-`FRQ.07`, `NRQ.01`-`NRQ.03`) and co-deployed API Technical Supplement.
- [Target UI Mockup](mockup.html) - Approved interactive visual and interaction specification.
- [Critical Scenarios](scenarios.md) - Approved EARS verification scenarios.
- [Architecture](architecture.md) - Approved architectural decisions (`DEC.01`-`DEC.06`), component boundaries, and import-graph audit.
- [Subfleet Architecture Overview](../../../arch.md) - Daemon and Web Workbench Clean Architecture layers.
- [Go Backend Guidelines](../../../guidelines/go-backend.md) - Go layering, consumer-owned interfaces, TypeSpec/oapi-codegen, and coding rules.
- [Go and End-to-End Testing Guidelines](../../../guidelines/go-testing.md) - Unit, integration, mockgen, and `itestkit` testing standards.
- [Web Workbench UI Guidelines](../../../guidelines/web-ui.md) - Frontend stack, background reads, error formatting, and build verification.
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md) - Button, popover, reveal-vs-open, persistent header, and responsive conventions.
- [UI Time and Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md) - Identity-based entity icons and metadata strip rules.
