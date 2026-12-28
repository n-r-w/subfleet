# Technical Solution: Web Workbench Project Workspace Without Chats

## Problem Statement
See [problem.md](problem.md), [terms.md](terms.md), and [prd.md](prd.md). Registered projects and registered checkouts with zero active chats currently cannot be selected in Web Workbench or inspected through `Files`, `Changes`/Git, or `Terminal` because all underlying Operator HTTP contracts and UI shell components require a chat `task_id`, and Web Terminals are keyed and reaped by `(task_id, cwd)` rather than by physical checkout directory.

## Proposed Solution
The solution introduces a unified checkout-target model across backend authorization, OpenAPI contracts, and Web Workbench UI without duplicating business logic or introducing Go import cycles:

1. **Extract read-only checkout verification (`internal/usecase/checkout`) to keep Go dependencies strictly acyclic:** Currently `internal/usecase/workspace` both orchestrates worktree teardown (`RemoveManagedWorktree`, `ForgetExternalWorktree`) and implements read-only directory verification for `terminal`, `filebrowser`, and `workbench`. Adding terminal teardown to `workspace` without splitting those responsibilities would create a `workspace <-> terminal` cycle. Moving read-only task and project checkout verification (`TaskExists`, `ResolveTaskDirectory`, `TaskTerminalScope`, `VerifyTaskTerminalDirectory`, `VerifySessionDirectory`, `ResolveCheckoutBinding`, plus project checkout lookup/verification) into `internal/usecase/checkout` separates read-only authority from workspace lifecycle mutations:
   - `internal/usecase/workspace` retains launch/settings orchestration (`workbench.Workspaces`, `web.ProjectUsecase`), drops its imports of `terminal` and `filebrowser` (and `workbench.WorkspaceCheckouts` / `TaskDirectoryVerifier`), keeps `TaskCheckout` (navigation origin read) on `workspace.Repository`, removes the unused optional member check from launch-only `ValidateWorktreeForLaunch`, and defines its own consumer interface `TerminalReleaser`.
   - `internal/usecase/checkout` implements `terminal.DirectoryResolver`, `filebrowser.Workspaces`, `workbench.WorkspaceCheckouts`, and `workbench.TaskDirectoryVerifier`. Every port returns either plain values (`string`, `bool`) or types owned by the consuming package or `internal/domain/workspace` — no consumer imports `internal/usecase/checkout`.
   - Pure strict checkout-identity predicates (`CheckoutInfo.MatchesMain` alongside `CheckoutInfo.MatchesLinked`, plus `ContainsPath`) and the shared domain sentinel `ErrWorkingDirectoryProtected` live in `internal/domain/workspace`, shared by `checkout`, `workspace`, `infra/projectdir`, and `infra/gitworktree` without cross-importing use cases.
2. **Validated targets at each boundary without cross-layer leaks:** `internal/controller/web` normalizes declared HTTP route and body inputs once into validated owner targets (either a chat target or a registered project checkout target) using each operation family's error contract. Downstream inter-use-case ports (`webfile.BrowserPathResolver`, `gitops.CheckoutAuthorizer`) take consumer-owned inputs rather than controller command structs. Project file opens extend the existing `OpenBrowserFile` flow and add `FileOriginProject` to `web.FileOriginKind` (`internal/controller/web/types.go`).
3. **Directory-scoped Web Terminal pooling (`cwd`), distinct teardown semantics, and race-safe admission:** `internal/usecase/terminal` keys pools by canonical physical `cwd` and removes `task_id` from `WebTerminalSession`. Teardown distinguishes physical disk removal from logical registry deletion:
   - `workspace.RemoveManagedWorktree` calls `TerminalReleaser.CloseDirectoryTree(ctx, w.Path)` before `git worktree remove` (independently of execution `NeedsDrain`), draining and reaping all pending and published terminals whose `cwd` equals or is a strict descendant of `w.Path` (`workspace.ContainsPath`), and propagates drain errors before disk removal.
   - `workspace.ForgetExternalWorktree` and `lifecycle.Service` call `CloseDirectories(ctx, exactOrphanedCWDs)` post-commit using transactionally filtered `OrphanedDirectories` (exact canonical paths no longer referenced by any remaining registered project, non-removed worktree, or surviving visible task/session), leaving independently owned descendant directories untouched on registry-only operations.
   - `CreateTerminal` reserves its global slot before lookup, binds the resolved `cwd` onto its `pendingCreate` entry under `s.mu` before live verification, then revalidates membership (re-reading `SessionOriginReader.TaskSessionOrigin` for members as well as task/project checkout verification), directory/Git identity, and the existing writer-side physical checkout removal guard (`CheckCheckoutGuarded`) via a launch-only check before launching PTYs — closing pre-bind deletion and post-drain/pre-remove launch windows without a second guard store or holding mutexes across I/O.
4. **First-class `/projects/:projectKey` route with 3-pane layout, live project summary header, and lazy UI:** Web Workbench adds `/projects/:projectKey` (with `?checkout`, `?panel`, and diff query params), splits visible active registered project headers in `Chats`, adds `Open changes / files / terminal` to `ProjectLifecycleMenu`, extends `ListProjectWorktrees(include_status=true)` to include `Main.GitStatus`, reuses existing `GET /projects/{projectKey}/summary` (refreshed on fleet events) for authoritative registration, effective name, path, Git flag, and live active chat count without touching `WebProjectDetail`, lazy-loads `ProjectWorkspace` (staying safely under the tight 140 KiB entry budget), renders inline `BrowserFilePreview` and `DiffView` in `<main>`, keeps `Changes | Files | Terminal` in the right Inspector (auto-opening on explicit desktop selection), refreshes `webTerminals` on `workspace`/`reconnect` SSE events, and parameterizes all Inspector tools over `WorkspaceTarget`.

```mermaid
flowchart LR
  WebCtrl["controller/web"]
  CheckoutUC["usecase/checkout"]
  WorkspaceUC["usecase/workspace"]
  LifecycleUC["usecase/lifecycle"]
  TerminalUC["usecase/terminal"]
  FileBrowserUC["usecase/filebrowser"]
  WebFileUC["usecase/webfile"]
  WorkbenchUC["usecase/workbench"]
  GitOpsUC["usecase/gitops"]

  CheckoutUC --> TerminalUC
  CheckoutUC --> FileBrowserUC
  CheckoutUC --> WorkbenchUC
  WorkspaceUC --> WorkbenchUC
  WorkspaceUC --> WebCtrl
  TerminalUC --> WorkspaceUC
  TerminalUC --> LifecycleUC
  TerminalUC --> WebCtrl
  FileBrowserUC --> WebFileUC
  FileBrowserUC --> WebCtrl
  WebFileUC --> LifecycleUC
  WebFileUC --> WebCtrl
  WorkbenchUC --> GitOpsUC
  WorkbenchUC --> WebCtrl
  GitOpsUC --> WebCtrl
  LifecycleUC --> WebCtrl
```
*(Every arrow `A --> B` is a Go package import edge: implementing package `A` imports consumer package `B` for its interfaces and compile-time assertions. All edges form a strict acyclic DAG. `repository/workspace`, `infra/projectdir`, and `infra/gitworktree` implement ports of `usecase/checkout` and `usecase/workspace`; `internal/app` constructs `checkout` -> `terminal` -> `workspace` -> consumers without late initialization.)*

### Folder structure
```text
api/operator/
  main.tsp                                # Modified: add /projects/{projectKey}/{files,changes,diff,git/*,terminals} routes; extend /files/open; add unknown_project/unknown_worktree codes to affected error unions; add project WebFileOriginKind; remove task_id from WebTerminalSession
  *.gen.go, webapi/server.gen.go          # Regenerated via task generate
internal/
  domain/workspace/
    git.go, errors.go                     # Modified: add CheckoutInfo.MatchesMain(rootPath, common) beside MatchesLinked; hoist ErrWorkingDirectoryProtected sentinel
  app/
    service.go                            # Modified: construct checkout.Service -> terminal.Service -> workspace.Service; wire checkout into filebrowser, workbench, terminal; wire terminal into workspace and lifecycle
  controller/web/
    types.go, interfaces.go               # Modified: add FileOriginProject to FileOriginKind; define validated owner targets (FileBrowserTarget, ReviewTarget, GitCheckoutTarget, TerminalTarget)
    file_browser.go, files.go             # Modified: project file tree/search handlers, project_key/worktree_id on /files/open, typed unknown_project/unknown_worktree mapping
    review.go, gitops.go, gitops_errors.go# Modified: project changes/diff/git/* handlers and error mapping (WebReviewProblem / WebGitError)
    terminal.go, terminal_types.go        # Modified: project terminal list/create handlers, drop task_id DTO field, map unknown_project/unknown_worktree
    workspace_mapping.go                  # Modified: map Main.GitStatus on WebProjectWorktrees (already optional in schema)
  usecase/
    checkout/                             # New: read-only task & project checkout verification extracted from workspace
      interfaces.go                       # Repository (GetProject, GetWorktree, ListProjectWorktrees, RegisteredTaskCheckout, CheckoutGuarded), DirResolver, GitInspector
      service.go                          # Implements filebrowser.Workspaces, terminal.DirectoryResolver, workbench.WorkspaceCheckouts, workbench.TaskDirectoryVerifier
      service_test.go
    workspace/                            # Modified: remove task_directory.go; drop terminal/filebrowser imports; keep workbench.Workspaces; add TerminalReleaser; populate Main.GitStatus in ListProjectWorktrees; call CloseDirectoryTree in RemoveManagedWorktree and CloseDirectories in ForgetExternalWorktree
    filebrowser/                          # Modified: accept FileBrowserTarget; implement consumer-owned webfile.BrowserPathResolver inputs
    webfile/                              # Modified: extend OpenBrowserFile for task/project targets; handle FileOriginProject and RevokeProject in grant store
    workbench/                            # Modified: extend WorkspaceCheckouts with ResolveProjectCheckout returning workbench-owned ProjectCheckout; pass resolved binding into readHistory and committed-diff base selection; accept ReviewTarget in Changes, Diff, AuthorizeCheckout
    gitops/                               # Modified: define consumer-owned CheckoutAuthTarget on CheckoutAuthorizer; accept GitCheckoutTarget across mutations, review, drafts
    terminal/                             # Modified: key pools by canonical cwd; drop taskID; implement CloseDirectories & CloseDirectoryTree; bind cwd before verify, re-read member origin, and check launch-only CheckoutGuarded
    lifecycle/                            # Modified: replace Terminals.CloseTasks with CloseDirectories; add Files.RevokeProject; run project grant revocation and orphan directory cleanup outside len(TaskIDs)>0 guard
  repository/
    workspace/                            # Modified: implement checkout.Repository (including ListProjectWorktrees, RegisteredTaskCheckout, writer-side CheckoutGuarded via taskroot.CheckCheckoutGuarded); return orphanedPath from DeleteExternalWorktree; add FilterOrphanedDirectoriesTx in workspacetx
    lifecycle/delete.go                   # Modified: compute OrphanedDirectories inside FinalizeDelete transaction via workspacetx.FilterOrphanedDirectoriesTx
web/src/
  App.tsx                                 # Modified: add /projects/:projectKey route
  api/                                    # Modified: regenerated schema.gen.ts; WorkspaceTarget & target-aware wrappers in client.ts, git.ts, types.ts
  state/
    fleetRefresh.ts                       # Modified: add projectSummary to fleet refresh family; add webTerminals to workspace & reconnect refresh families
    useReview.ts                          # Modified: support project base route, ?checkout param, tab carry/fallback across project <-> chat
    usePanels.ts                          # Modified: add explicit open() on right panel without changing manual close/toggle semantics
    useFileBrowser.ts                     # Modified: key per-scope state & preview stack by stable scope key (task:<id> | project:<key>:<checkout>)
    useProjectWorkspace.ts                # New: projectSummaryQuery (registration + header counts) + merged worktrees/worktreeCounts + checkout fallback & deletion reconciliation
  components/
    chats/
      Chats.tsx, TaskLifecycleMenu.tsx    # Modified: split visible active registered project header, active highlight, Open changes/files/terminal actions with explicit switch dispatch
      checkoutLaunchPreset.ts             # Modified: factor shared preset builder handling main (mode:'main'), ready linked (mode:'existing', worktreeId), non-Git, and missing checkouts
    projects/
      ProjectWorkspace.tsx                # New (lazy-loaded): Project Header, Checkouts table / non-Git summary, inline File/Diff host
      project-workspace.css               # New (lazy CSS): ProjectWorkspace styles
      worktreeOverview.ts                 # New: shared status + live count merge helper reused by ProjectWorkspace and ProjectWorktreesPanel
    shell/MonitorShell.tsx, TopBar.tsx    # Modified: lazy-render ProjectWorkspace in center, project Inspector tabs, explicit desktop/narrow Inspector open, dynamic Inspector label
    files/FilesPane.tsx, ProjectTree.tsx  # Modified: accept WorkspaceTarget
    changes/ChangesPanel.tsx, Changes.tsx, GitReviewDrawer.tsx, reviewPair.ts # Modified: accept WorkspaceTarget and target-keyed caches/placeholders
    fileviewer/
      BrowserFilePreview.tsx              # New: shared lazy browser-preview host (nested Markdown Back/Close + ChunkErrorBoundary) reused by inline Project View and FileViewerDrawer
      FileViewer.tsx, FileViewerHeader.tsx, FileViewerDrawer.tsx # Modified: accept WorkspaceTarget + inline mode; keep GitReviewDrawer in drawer
    terminal/TerminalPane.tsx             # Modified: accept WorkspaceTarget; key mutations/emptiedScopes by cwd; invalidate webTerminals family on mutate/exit
tests/
  cases/workbench/                        # New/updated JSONC cases covering project Files, Changes/Diff, Git operations, error matrix, and terminal cleanup
  web_terminal_test.go                    # Updated: checkout-scoped terminal sharing, single-chat retention, worktree subtree drain, project deletion cleanup
```

### Data Models
- **No SQLite schema migration is required.** Existing `projects` (`key`, `name`, `display_name`, `root_path`, `git_common_dir`), `worktrees` (`id`, `project_key`, `path`, `ownership`, `status` with values `creating`/`ready`/`removed`, `base_ref`), `orchestrators`, and `sessions` tables already store all data needed for project checkout verification and transactional orphan-directory filtering.
- **Validated controller-owned target types (`internal/controller/web`):**
  - `TargetKind`: `TargetKindTask` | `TargetKindProject` (validated via constructors on declared route/body fields).
  - `FileBrowserTarget`: `{ Kind TargetKind; TaskID string; ProjectKey string; WorktreeID mo.Option[string] }` (tasks carry no `SessionID` or `WorktreeID`).
  - `ReviewTarget` (shared owner shape for Review and Terminal): `{ Kind TargetKind; TaskID string; SessionID mo.Option[string]; ProjectKey string; WorktreeID mo.Option[string] }`.
  - `GitCheckoutTarget`: `{ Review ReviewTarget; Root string }` (expected-root stale guard separate from owner identity).
- **`web.FileOriginKind` (`internal/controller/web/types.go`):** adds `FileOriginProject FileOriginKind = "project"` alongside `FileOriginTask` and `FileOriginSession`.
- **Consumer-owned inter-use-case contract types:**
  - `workbench.ProjectCheckout` (`internal/usecase/workbench/interfaces.go`): `{ ProjectKey string; PhysicalCWD string; GitCommonDir mo.Option[string]; BaseRef mo.Option[string] }` (`GitCommonDir.IsSome()` represents Git-ness without a redundant boolean).
  - `webfile.BrowserOpenOwner` (`internal/usecase/webfile/interfaces.go`): `{ Kind BrowserOwnerKind; OwnerID string; WorktreeID mo.Option[string] }`. The consumer-owned kind accepts `BrowserOwnerTask` and `BrowserOwnerProject`; the grant origin is derived separately from the owner.
  - `gitops.CheckoutAuthTarget` (`internal/usecase/gitops/interfaces.go`): `{ TaskID mo.Option[string]; SessionID mo.Option[string]; ProjectKey mo.Option[string]; WorktreeID mo.Option[string]; ExpectedRoot string }`.
- **`terminal.Service` in-memory state:**
  - Pool key simplifies from `struct{ taskID, cwd string }` to canonical directory string `cwd string`.
  - `pendingCreate` stores `cwd mo.Option[string]` (bound under `s.mu` after `lookupScope` and before live verification/spawn), `cancel context.CancelFunc`, and `done chan struct{}`.
  - `web.TerminalSession` removes `TaskID` (`{ ID, CWD, Title, Shell, Status, ExitCode, CreatedAt }`).
- **`lifecycle.Deleted` (`internal/usecase/lifecycle/interfaces.go`):**
  - Adds `OrphanedDirectories []string`: exact canonical directories affected by the committed deletion that have zero remaining owners after the deletion transaction commits.
- **Frontend `WorkspaceTarget` (`web/src/api/types.ts`):**
  - `type WorkspaceTarget = { kind: 'task'; taskId: string; sessionId?: string } | { kind: 'project'; projectKey: string; worktreeId?: string }`, paired with deterministic `workspaceTargetKey(target)` used across TanStack Query keys, placeholder comparisons, `fileScopes`, `useFileBrowser`, and hosted `ReviewContext`. Physical-root `checkoutWork` and branch-pair `reviewDrafts` remain keyed by physical root / hosted branch pair.

### Programming Interfaces
- **`internal/usecase/checkout` (new package; read-only authority):**
  - Consumes:
    - `checkout.Repository`: `GetProject`, `GetWorktree`, `ListProjectWorktrees` (needed for `ResolveCheckoutBinding`'s `CheckoutIndex.Associate` on linked chats without durable IDs), `RegisteredTaskCheckout` (moved from `workspace.Repository` with `checkout.TaskCheckout`, while `workspace.Repository` retains navigation `TaskCheckout`), and `CheckoutGuarded(ctx, cwd string) (bool, error)` (launch-only check against existing writer-side `taskroot.CheckCheckoutGuarded` on the writer connection).
    - `checkout.DirResolver`: `ResolveWorkingDirectory(string) (string, error)` (implemented by `infra/projectdir`, returning `domain/workspace.ErrWorkingDirectoryProtected`).
    - `checkout.GitInspector`: `InspectCheckout(context.Context, string) (workspace.CheckoutInfo, error)` (implemented by `infra/gitworktree`, reusing existing `InspectCheckout`).
  - Implements (compile-time assertions directly under `checkout.Service`):
    - `_ filebrowser.Workspaces = (*Service)(nil)` (`TaskExists`, `ProjectExists`, `ResolveTaskDirectory`, `ResolveProjectCheckoutDirectory`)
    - `_ terminal.DirectoryResolver = (*Service)(nil)` (`TaskTerminalScope`, `VerifyTaskTerminalDirectory`, `VerifySessionDirectory`, `ProjectCheckoutScope`, `ResolveProjectCheckoutDirectory`, `CheckLaunchGuarded`)
    - `_ workbench.WorkspaceCheckouts = (*Service)(nil)` (`ResolveCheckoutBinding`, `ResolveProjectCheckout`)
    - `_ workbench.TaskDirectoryVerifier = (*Service)(nil)` (`ResolveTaskDirectory`)
- **`internal/usecase/workspace`:**
  - Retains `_ workbench.Workspaces = (*Service)(nil)` and `_ web.ProjectUsecase = (*Service)(nil)`.
  - Drops imports of `terminal` and `filebrowser`, removes `task_directory.go`, and simplifies launch-only `ValidateWorktreeForLaunch` (removing its unused optional member identity parameter).
  - Defines consumer interface `TerminalReleaser`:
    - `CloseDirectoryTree(ctx context.Context, rootDir string) error` (drains root and strict descendants before `git worktree remove` in `RemoveManagedWorktree`)
    - `CloseDirectories(ctx context.Context, cwds []string)` (closes exact orphaned path after `ForgetExternalWorktree`)
  - Updates `Repository.DeleteExternalWorktree` to return `(affected []string, orphanedPath mo.Option[string], err error)`.
  - Updates `ListProjectWorktrees` to populate `Main.GitStatus` when `includeStatus && project.IsGit()` and main passes strict `MatchesMain(p.RootPath, p.GitCommonDir)` observation.
- **`internal/usecase/lifecycle`:**
  - `Terminals` changes from `CloseTasks(ctx, taskIDs)` to `CloseDirectories(ctx, cwds)` (implemented by `terminal.Service`).
  - `Files` adds `RevokeProject(projectKey string)` (implemented by `webfile.Service`).
- **`internal/usecase/webfile`:**
  - Extends single existing `OpenBrowserFile` and `BrowserPathResolver` (`ResolveProjectFile`, `ResolveHostFile`) using consumer-owned `BrowserOpenOwner`.
  - Adds `RevokeProject(projectKey string)` using the same origin-revocation index in `grants.go`.
- **`internal/repository/workspace/workspacetx`:**
  - Adds transactional helper `FilterOrphanedDirectoriesTx(ctx, tx, candidates []string) ([]string, error)` shared by `repository/lifecycle/delete.go` and `repository/workspace/worktrees.go` (`DeleteExternalWorktree`), checking each distinct non-empty exact path against remaining `projects.root_path`, `worktrees.path WHERE status != 'removed'`, visible `orchestrators.physical_cwd` (`taskroot.VisibleRootsCTE`), and visible `sessions.physical_cwd` (joined via `task_owners`).

### Contracts
All Operator HTTP contracts are defined in `api/operator/main.tsp` (under `/api/v1/web`) and generated via `task generate`. Strict validation applies to declared route/query/body selectors; pre-existing `oapi-codegen` transport JSON/parameter binding behavior stays unchanged:

1. **Project summary & worktree inventory:**
   - Existing `GET /projects/{projectKey}/summary` (`WebProjectSummary`) is reused untouched by Project View for registration (`registered`), effective `name`, `path`, `is_git`, and `active_count` (no change to `WebProjectDetail`).
   - Existing `GET /projects/{projectKey}/worktrees?include_status=true` populates the already-optional `main_checkout.status` (`WebWorktreeGitStatus`) for verified Git main checkouts.
2. **Project File Browser & Explicit Open:**
   - `GET /projects/{projectKey}/files/tree` (`?worktree_id`, `?path`, `?include_ignored`) -> `200 WebProjectTreeResponse`; `400 ErrorDetail`; `403/404/409/422/500 WebFileBrowserError` (adding `unknown_project`, `unknown_worktree` to `WebFileBrowserErrorCode`).
   - `GET /projects/{projectKey}/files/search` (`?worktree_id`, `?q`, `?include_ignored`) -> `200 WebProjectSearchResponse`; same error contract.
   - `POST /files/open`: `WebOpenFileRequest` accepts optional `task_id`, `project_key`, `worktree_id` alongside `scope` and `path`. Controller validates declared selectors: exactly one non-blank owner (`task_id` XOR `project_key`), and `worktree_id` permitted only with `project_key` and `scope == "project"` (`400 ErrorDetail`). `WebFileErrorCode` adds `unknown_project` and `unknown_worktree` (`404`); protected opens retain opaque `404 grant_invalid`. `WebFileOriginKind` adds `"project"`.
3. **Project Changes & Diff:**
   - `GET /projects/{projectKey}/changes` (`?worktree_id`, `?base`, `?commit`) -> `200 WebChanges` (`workspaces: []`); `400 ErrorDetail`; `403/404/409/422/503/500 WebReviewError` (adding `unknown_project`, `unknown_worktree` to `WebReviewProblem.code`). Non-Git projects return `422 not_repository`.
   - `GET /projects/{projectKey}/diff` (`?worktree_id`, `?root`, `?path`, `?layer`, `?base`, `?commit`) -> `200 WebDiff`; `400 ErrorDetail` for invalid params; same `WebReviewError` contract.
4. **Project Git Operations, Hosted Review, and Drafts:**
   - Under `/projects/{projectKey}/git`: `POST /stage`, `/unstage`, `/discard`, `/delete-untracked`, `/commit`, `/push`, `/fetch`, `/pull`, `/checkout`, `/review`, `/draft-commit`, `/draft-review`, and `GET /review`.
   - Compose common payload models without spreading task `session_id`; use `worktree_id?: string` alongside required `root: string`. Invalid declared targets return `400 WebGitError` (matching `WebGitFailure` alongside `invalid_path`/`invalid_ref`/`command_failed`), and `WebGitErrorCode` adds `unknown_project` and `unknown_worktree` (`404`).
5. **Project & Checkout-Scoped Terminals:**
   - `GET /projects/{projectKey}/terminals` (`?worktree_id`) -> `200 WebTerminalListResponse`, `400/500 ErrorDetail`, `404 WebTerminalError` (adding `unknown_project`, `unknown_worktree` to `WebTerminalErrorCode`). Unknown project, foreign `worktree_id`, or non-ready (`creating`/`removed`) worktree return `404`; ready checkouts missing on disk or protected return `200` with `cwd`, retained `sessions`, and `launch_error`.
   - `POST /projects/{projectKey}/terminals` (`{ worktree_id?, cols?, rows? }`) -> `201 WebTerminalSession`, `400/500 ErrorDetail`, `403/404/409/422 WebTerminalError` (`unknown_project`/`unknown_worktree` -> `404`; protected -> `403`; stale/limit -> `409`; missing/invalid -> `422`).
   - `WebTerminalSession`: `{ id, cwd, title, shell, status, exit_code?, created_at }` (`task_id` removed; intentional coordinated break on the co-deployed Web Workbench API).
   - `DELETE /terminals/{id}` and `GET /terminals/{id}/ws` remain unchanged.

### Behavior and Configuration
- **Strict project checkout verification (`internal/usecase/checkout`):**
  - `ProjectExists`: strict `GetProject(ctx, key)` (no observed-origin fallback).
  - Main checkout (`worktreeID == None`): verifies `project.RootPath` via moved `verifyRecordedDirectory(project.RootPath, false)` (requiring canonical `physical == project.RootPath` and rejecting protected/missing/symlink-redirected paths for both Git and non-Git!). When `project.IsGit()`, inspects live checkout via `GitInspector.InspectCheckout(ctx, physical)` and requires `info.MatchesMain(project.RootPath, project.GitCommonDir)` (exact recorded root, non-linked, non-bare, matching common dir; else `409 stale_checkout` or `422 missing_directory`).
  - Linked/external checkout (`worktreeID == Some(id)`): loads `GetWorktree(ctx, id)`, verifies `w.ProjectKey == projectKey` and `w.Status == WorktreeStatusReady` (else `ErrUnknownWorktree` / `404`), verifies `verifyRecordedDirectory(w.Path, false)` (`physical == w.Path`), and requires `info.MatchesLinked(w.Path, project.GitCommonDir)`.
  - `ProjectCheckoutScope` (for terminal list): performs strict `GetProject` and (when `worktreeID` is set) `GetWorktree` ownership + `Status == Ready` check, returning recorded canonical path without probing disk so retained/exited tabs remain listable and closable when the directory disappears on disk.
- **Changes, History, and GitOps resolution:**
  - `workbench.Reviewer.Changes` / `Diff` / `AuthorizeCheckout` resolve a project target once via `WorkspaceCheckouts.ResolveProjectCheckout` (failing `422 not_repository` when `GitCommonDir.IsNone()`), passing the resolved `ProjectKey` and `BaseRef` directly into both `readHistory` and committed-diff base selection while preserving existing chat review binding (`ResolveCheckoutBinding`) and partial-failure history behavior. `AuthorizeCheckout` verifies live Git top-level equals `expectedRoot` before returning `AuthorizedCheckout{ Root, ProjectKey: Some(projectKey), BaseRef }`.
- **Race-safe terminal admission and teardown:**
  - `CreateTerminal`:
    1) Reserves global pending slot (`pendingCreate` with `cancel` and `done`) before lookup.
    2) Calls `lookupScope` to get recorded `cwd` and binds `pending.cwd = Some(cwd)` under `s.mu` (failing immediately if already canceled).
    3) Runs `verify`: re-reads live owner/membership (re-checking `TaskSessionOrigin` for session members, `VerifyTaskTerminalDirectory` for tasks, or `ResolveProjectCheckoutDirectory` for project checkouts) AND invokes launch-only `CheckLaunchGuarded(ctx, cwd)` against the writer-side physical checkout removal guard (`taskroot.CheckCheckoutGuarded`).
    4) Reserves per-`cwd` cap (16) and spawns PTY; final locked cancellation check before publishing.
  - `CloseDirectoryTree(ctx, rootDir)`: under `s.mu`, collects all pending creates and published sessions whose `cwd` satisfies `workspace.ContainsPath(rootDir, cwd)` (exact match or strict descendant, excluding sibling prefixes like `wt-a-2`), cancels pending creates, waits for their `done` channels, and stops/reaps all matching PTYs before returning to `RemoveManagedWorktree` (which runs this independently of execution `NeedsDrain` and aborts disk removal if drain returns an error).
  - `CloseDirectories(ctx, cwds)`: cancels pending creates and stops/reaps published sessions matching exact canonical `cwd` values. Invoked post-commit in `lifecycle.Service.delete` (outside the `len(deleted.TaskIDs) != 0` guard, alongside `RevokeProject` when `ProjectDeleted.IsSome()`) and in `workspace.ForgetExternalWorktree` when `orphanedPath.IsSome()`.
- **Frontend routing, state, and UI behavior:**
  - `App.tsx` adds `/projects/:projectKey`. `useReview` computes `base` for `/projects/:projectKey`, tracks `?checkout` independently of chat `?worktree` (session ID), preserves `?checkout` across tab switches and inline diff opens/closes, and normalizes `?panel` across Project <-> Chat navigation (`changes` default for Git project, `files` default for non-Git project, `activity` default for chat).
  - `Chats.tsx`: for visible registered projects in Active view (with a path), renders `.sf-group-chev` (`aria-expanded`) and `.sf-group-toggle` (`aria-current="page"`, `<button>` so `ActionRow` right-click works cleanly on the project name). `ProjectLifecycleMenu` adds `Open changes` (when `project.is_git`), `Open files`, and `Open terminal` with explicit `switch` dispatch (removing the unsafe catch-all `else` delete branch).
  - `useProjectWorkspace` loads `projectSummaryQuery(projectKey)` (authoritative `registered`, effective `name`, `path`, `is_git`, live fleet-refreshed `active_count` via `fleetRefresh.ts`), plus light `getProjectWorktrees(projectKey, false)` (for both Git live counts and non-Git `main_checkout.missing_on_disk` availability) and, for Git projects, `getProjectWorktrees(projectKey, true)` merged via shared `worktreeOverview.ts` (reused by `ProjectWorktreesPanel`), filtering cleanup-diagnostic rows out of Project View while retaining ready-but-missing checkouts. Confirmed non-registered/404 project redirects to `/` and purges project file browser state; confirmed absent ready `worktreeId` in a fresh inventory resets to main checkout and clears preview/hosted review (transient fetch errors never trigger silent redirects).
  - `ProjectWorkspace` (lazy-loaded via `React.lazy` + `ChunkErrorBoundary` in `MonitorShell.tsx` to protect the 140 KiB entry cap!) renders Project Header (single `+ New chat` via shared `checkoutLaunchPreset` with `mode: 'main'` / `mode: 'existing'` + `worktreeId` / plain folder / disabled when `missing_on_disk`; Settings icon; compact Checkout Switcher dropdown only while an inline preview is open on a multi-checkout Git project) + either inline `DiffView` (`PatchDiff` lazy), inline `BrowserFilePreview` (`FileViewer` lazy, `mode="inline"`, supporting nested Markdown `←` Back and `×` Close), or Project Overview (`Checkouts` list for Git; clean folder view for non-Git).
  - `usePanels` adds explicit `open()` on right Inspector; `MonitorShell` invokes it only in explicit user click handlers (desktop project selection, and `⋮` `Open ...` on both desktop and narrow `< 920px`). Opening a file or diff from the floating narrow Inspector overlay dismisses the overlay so the inline center preview becomes immediately interactive. `GitReviewDrawer` stays in `FileViewerDrawer` keyed by `WorkspaceTarget` and clears on checkout change.
  - `TerminalPane` accepts `WorkspaceTarget`, keys list query by `targetKey`, keys mutation lock and `emptiedTerminalScopes` strictly by canonical `cwd`, selects newly created tabs by `tab.cwd === cwd` (dropping `tab.task_id`), cancels + invalidates `['webTerminals']` family on local create/close/exit, and receives daemon-initiated teardown refreshes via `'webTerminals'` in the `workspace` and `reconnect` refresh families of `fleetRefresh.ts` (without treating normal single-attachment socket replacement as process exit).
  - No new configuration knobs or environment variables are added.

## Performance and Resource Considerations
- **Startup bundle budget (`web/build/startupPolicy.ts`):** Baseline `HEAD` measures 137.5 KiB / 140 KiB entry Brotli (2.5 KiB headroom) and 523.8 KiB / 550 KiB total. Lazy-loading `ProjectWorkspace` (alongside its `project-workspace.css`) plus preserving existing lazy boundaries (`FileViewer` via `BrowserFilePreview`, `PatchDiff`, `ChangesPanel`, `GitReviewDrawer`, `TerminalPane`, `ProjectSettingsModal`) keeps cold entry growth near zero and preserves both startup transfer limits without raising caps.
- **Live counts vs Git status scans:** Project Header uses fleet-refreshed `projectSummary` (`active_count`) and checkout rows use fleet-refreshed `worktreeCounts` (`include_status=false`), avoiding full Git cleanliness scans on chat activity events while keeping `include_status=true` on mount, workspace mutations, and manual refresh.
- **Terminal processes:** Sharing PTY pools by physical `cwd` reduces redundant shells across Project View and multiple chats in the same checkout under the existing 64 global / 16 per-`cwd` caps.

## Rollout and Data Migration
- No database migrations, config changes, or manual rollout steps are required.
- Removing `task_id` from `WebTerminalSession` is an intentional wire-contract change coordinated atomically across the daemon, regenerated Go/TypeScript clients (`task generate`), and embedded Web Workbench (`task build-web`). All other existing `/api/v1/web/tasks/{id}/...` endpoints remain backwards-compatible.

## Security Considerations
- Subfleet operates within a single-owner local trust boundary (`AGENTS.md` Architecture Decision 1). Host protected-path exclusions (including Antigravity authentication paths), `.git` containment in project file browsing, symlink guards (`physical == recordedPath`), LAN/local Host/Origin validation, and WebSocket same-origin validation apply uniformly to all project endpoints.
- All project endpoints require a strictly registered project (`GetProject`) and verify worktree ownership (`w.ProjectKey == projectKey`) and readiness (`w.Status == Ready`), preventing path substitution or cross-project worktree access.
- Project-origin file grants are revoked on permanent project deletion (`scope=all`).

## Overengineering and Overspecification Considerations
- **Complexity:**
  - *Extracting `internal/usecase/checkout`*: Required to prevent a `workspace <-> terminal` Go import cycle under strict consumer-owned interfaces (`AGENTS.md` Architecture Decision 5), while keeping launch orchestration (`workbench.Workspaces`) on `workspace` and moving only read-only verification.
  - *Separate `CloseDirectoryTree` vs `CloseDirectories` + launch-only `CheckCheckoutGuarded`*: Necessary so managed worktree disk removal drains descendant subdirectory shells without killing independently owned descendants during registry-only forget/delete, and closes concurrent launch/teardown races using the existing writer-side guard without introducing a new lock or guard store.
  - *Reusing `GET /projects/{projectKey}/summary` instead of extending `WebProjectDetail`*: Eliminates unnecessary OpenAPI churn across detail/rename/setup endpoints and directly supplies live `active_count` and `registered`.
  - *Accepted rare limitations*:
    1) A Markdown file inspection already in progress during simultaneous project grant revocation may still emit derivative links for that short-lived request (same-owner single-developer tool; a grant-epoch lease protocol would be disproportionate).
    2) If an operator deletes a project or unregistered chat and immediately re-registers and opens a terminal at the exact same path before post-commit orphan cleanup finishes, that newly opened terminal could be closed (vanishingly rare coincidence; spanning SQLite transactions and PTY teardown under a global lock would be disproportionate).
- **Overall assessment:** Reusing existing file browser, review/GitOps, file viewer, summary, and PTY internals through thin validated targets, one clean read-only verification package, and one shared frontend preview host keeps total complexity proportional to the feature's daily operational value.
- **Implementation discretion:** Internal helper decomposition in `internal/usecase/checkout` and `web/src/components/projects/ProjectWorkspace.tsx`, exact CSS rules in `project-workspace.css`, and unit-test fixture factoring remain at the implementer's discretion within project coding rules and UI guidelines.

## Open Questions
None.

## References
- [problem.md](problem.md) - Problem statement and observed failure scenarios.
- [terms.md](terms.md) - Feature terminology.
- [prd.md](prd.md) - Functional/non-functional requirements and critical scenarios.
- [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md) - Button hierarchy, panel headers, sidebar toggles, and context menus.
- [`docs/guidelines/ui-time-and-metadata.md`](../../../guidelines/ui-time-and-metadata.md) - Entity icons, timing, and truncation priority rules.
- [`api/operator/main.tsp`](../../../../api/operator/main.tsp) - Authoritative Operator and Web HTTP API specification.
