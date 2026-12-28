# Delivery Plan: Web Workbench Project Workspace Without Chats

Deliver [Project Workspace Without Chats](prd.md) as one cohesive delivery (`UNT.01`) through five ordered, independently compilable and locally committed implementation steps plus staged independent verification.

## Key definitions and abbreviations

See [terms.md](terms.md) and [`docs/terms.md`](../../../terms.md).

## Delivery Strategy

See [Technical Solution — Rollout and Data Migration](solution.md#rollout-and-data-migration).

## Main Changes

1. Extract read-only checkout/directory verification into `internal/usecase/checkout`, add transactional orphan-directory filtering in `workspacetx`, hoist shared checkout identity predicates (`MatchesMain`, `ErrWorkingDirectoryProtected`) to `internal/domain/workspace`, and populate `Main.GitStatus` in `ListProjectWorktrees(include_status=true)`.
2. Migrate Web Terminals to canonical physical `cwd` pooling (removing `task_id` from `WebTerminalSession`), add `/projects/{projectKey}/terminals` endpoints, implement `CloseDirectoryTree` for managed worktree disk removal and exact `CloseDirectories` for logical orphan cleanup, and close concurrent launch/teardown windows with `cwd`-bound admission rechecks.
3. Add project/checkout-scoped OpenAPI routes and unified handlers for `Files` (tree, search, `/files/open` with `FileOriginProject` grant & revocation), `Changes`/`Diff`, and full `GitOps` (mutations, hosted review, AI drafting), with complete typed `unknown_project` and `unknown_worktree` error contracts.
4. Add the `/projects/:projectKey` route, split registered Active sidebar project headers, `Open changes / files / terminal` menu items, lazy-loaded `ProjectWorkspace` (using `projectSummaryQuery`, shared `worktreeOverview`, shared `checkoutLaunchPreset`, inline `DiffView` and shared lazy `BrowserFilePreview`), desktop/narrow Inspector opening rules, `webTerminals` SSE refresh, and `WorkspaceTarget`-parameterized Inspector panels.
5. Add end-to-end `itestkit` and real-shell terminal tests (`tests/`), update `docs/roadmap.md`, `docs/guidelines/ui-controls-and-navigation.md`, `docs/specs/features/web-workbench-terminal-panel/prd.md`, and `README.md`, and run full verification including visual UI audit in both themes.

## Entities and Invariants

See [Technical Solution — Data Models](solution.md#data-models) and [Behavior and Configuration](solution.md#behavior-and-configuration).

## New Folders and Components

See [Technical Solution — Folder structure](solution.md#folder-structure) and [Programming Interfaces](solution.md#programming-interfaces).

## Backward Compatibility

See [Technical Solution — Contracts](solution.md#contracts) and [Rollout and Data Migration](solution.md#rollout-and-data-migration). All existing `/api/v1/web/tasks/{id}/...` routes remain intact; removing `task_id` from `WebTerminalSession` is an intentional coordinated change applied atomically across the daemon, regenerated Go/TypeScript clients, and embedded Web Workbench. Existing zero-chat sidebar visibility rules for implicit ad-hoc folders remain unchanged (`QST.01` settled).

## Order of Work

Before starting Step 1 edits, record the clean baseline wall time of `task check` so final integration-test overhead can be verified against the 10% project budget.

1. **Step 1 — Read-only Checkout Extraction, Domain Predicates, Main Status & Transactional Orphan Filter (sequential, `coder`)**:
   - `internal/domain/workspace`: add `CheckoutInfo.MatchesMain(rootPath, common)` beside `MatchesLinked` and hoist `ErrWorkingDirectoryProtected`. Update `infra/projectdir` and `infra/gitworktree` error returns.
   - `internal/usecase/checkout/`: create read-only checkout verification service (`interfaces.go`, `service.go`, generated mocks, `service_test.go`) moving `RegisteredTaskCheckout`, `TaskExists`, `ResolveTaskDirectory`, `TaskTerminalScope`, `VerifyTaskTerminalDirectory`, `VerifySessionDirectory`, `ResolveCheckoutBinding`, and adding `ProjectExists`, `ResolveProjectCheckoutDirectory`, `ResolveProjectCheckout`, `ProjectCheckoutScope`, `VerifyProjectCheckoutDirectory`, and launch-only `CheckLaunchGuarded` (via `taskroot.CheckCheckoutGuarded`).
   - `internal/repository/workspace/`: implement `checkout.Repository` (including `ListProjectWorktrees`, `RegisteredTaskCheckout`, writer-side `CheckoutGuarded`), add `workspacetx.FilterOrphanedDirectoriesTx`, and update `DeleteExternalWorktree` to return `orphanedPath mo.Option[string]`. Keep navigation `TaskCheckout` on `workspace.Repository`.
   - `internal/usecase/workspace/`: remove `task_directory.go`, drop `terminal` and `filebrowser` imports, retain `workbench.Workspaces` (simplifying launch-only `ValidateWorktreeForLaunch` without unused member identity), and populate `Main.GitStatus` in `ListProjectWorktrees(include_status=true)`.
   - `internal/app/service.go`: construct `checkout.Service` and wire it cleanly into `filebrowser`, `workbench`, and `terminal`.
   - Verify: `go list -deps` acyclic check, `go tool ifaceguard --config ifaceguard.cfg`, unit & integration tests across `domain/workspace`, `usecase/checkout`, `usecase/workspace`, `repository/workspace`, and `app`. Local commit once verified.

2. **Step 2 — Checkout-Scoped Terminals (`cwd`), Teardown & Lifecycle Cleanup (sequential, `coder`, depends on Step 1)**:
   - `api/operator/main.tsp` + `task generate`: add `GET/POST /projects/{projectKey}/terminals`, add `unknown_project`/`unknown_worktree` to `WebTerminalErrorCode`, and remove `task_id` from `WebTerminalSession`.
   - `internal/usecase/terminal/`: re-key terminal pools from `(taskID, cwd)` to canonical `cwd`; bind `pending.cwd` under `s.mu` before live verification; revalidate live owner/membership (including `SessionOriginReader.TaskSessionOrigin` for session members) plus `CheckLaunchGuarded` before PTY launch; implement `CloseDirectoryTree` (exact + strict descendants via `workspace.ContainsPath`) and `CloseDirectories` (exact canonical paths) with `workspace.TerminalReleaser` and `lifecycle.Terminals` compile-time assertions.
   - `internal/repository/lifecycle/delete.go` & `internal/usecase/lifecycle/`: compute `Deleted.OrphanedDirectories` inside `FinalizeDelete` via `workspacetx.FilterOrphanedDirectoriesTx`; replace `Terminals.CloseTasks` with `CloseDirectories` and run orphan cleanup outside the `len(deleted.TaskIDs) != 0` guard.
   - `internal/usecase/workspace/`: define `TerminalReleaser`; call `CloseDirectoryTree` in `RemoveManagedWorktree` (independently of execution `NeedsDrain`, aborting before `git worktree remove` on drain error) and `CloseDirectories` in `ForgetExternalWorktree` when `orphanedPath.IsSome()`.
   - `internal/controller/web/terminal*.go`, `internal/app/service.go`, and minimal sync in `web/src/components/terminal/TerminalPane.tsx` (drop `tab.task_id` check so `task build-web` stays green).
   - Unit and integration tests: deterministic barrier concurrency tests in `internal/usecase/terminal/service_test.go`, updated `internal/usecase/lifecycle/delete_test.go`, `internal/usecase/workspace/removal_contract_test.go`, `internal/controller/web/terminal_test.go`, `internal/app/web_terminal*_integration_test.go`, and `tests/web_terminal_test.go`.
   - Verify: `go test -race ./...`, affected integration tests, `task build-web`, `task lint`. Local commit once verified.
   - **Early independent `behavior-assessor`** (read-only) runs against Steps 1–2 committed range in parallel with Step 3.

3. **Step 3 — Project-Scoped Files, File Grants, Changes/Diff & GitOps Backend (sequential, `coder`, depends on Step 1–2)**:
   - `api/operator/main.tsp` + `task generate`: add `/projects/{projectKey}/files/{tree,search}`, extend `/files/open` (`project_key`, `worktree_id`), add `"project"` to `WebFileOriginKind`, add `/projects/{projectKey}/{changes,diff}`, add `/projects/{projectKey}/git/*` (12 POST + GET review sharing common fields without task `session_id`), and add `unknown_project`/`unknown_worktree` to `WebFileBrowserErrorCode`, `WebFileErrorCode`, `WebReviewProblem.code`, and `WebGitErrorCode`.
   - `internal/controller/web/`: add `FileOriginProject` to `types.go`; add validated target constructors (`FileBrowserTarget`, `ReviewTarget`, `GitCheckoutTarget`) with family-appropriate 400 error responses (`ErrorDetail` for Files/Review/Terminal, `WebGitError` for GitOps); wire all new project handlers and typed error mappings in `file_browser.go`, `files.go`, `review.go`, `gitops.go`, `gitops_errors.go`.
   - `internal/usecase/filebrowser/` & `internal/usecase/webfile/`: extend `OpenBrowserFile` and consumer-owned `BrowserPathResolver` (`BrowserOpenOwner`) for project/host targets; add `RevokeProject(projectKey)` in `grants.go` and invoke it in `lifecycle.Service.delete` when `ProjectDeleted.IsSome()` (outside the `TaskIDs` guard).
   - `internal/usecase/workbench/` & `internal/usecase/gitops/`: extend `Reviewer` (`Changes`, `Diff`, `AuthorizeCheckout`) to resolve project checkouts once via `WorkspaceCheckouts.ResolveProjectCheckout` and pass the resolved binding into both `readHistory` and committed-diff base selection; update `gitops.CheckoutAuthorizer` with consumer-owned `CheckoutAuthTarget`.
   - Unit and integration tests across `api/operator/web_schema_test.go`, `internal/controller/web/`, `internal/usecase/{filebrowser,webfile,workbench,gitops,lifecycle}/`, and `internal/app/`.
   - Verify: `go test -race ./...`, affected package integration tests, `task build-web`, `task lint`. Local commit once verified.
   - **Early independent `behavior-assessor`** (read-only) runs against Step 3 committed range in parallel with Step 4.

4. **Step 4 — Web Workbench Shared Target Layer, State & Inspector Adaptation (sequential, `coder`, depends on Step 3)**:
   - `web/src/api/`: define `WorkspaceTarget` and `workspaceTargetKey`; extend `client.ts`, `git.ts`, and `types.ts` with target-aware wrappers for Files, Changes/Diff, GitOps, and Terminals.
   - `web/src/state/`: update `fleetRefresh.ts` (`projectSummary` in `fleet`, `webTerminals` in `workspace`/`reconnect`), `useReview.ts` (`/projects/:projectKey`, `?checkout`, compatible `?panel` carry/fallback), `usePanels.ts` (explicit `open()` on right Inspector), `useFileBrowser.ts` (scope-keyed browser state & preview stack), and add `useProjectWorkspace.ts` (authoritative `projectSummaryQuery` + `worktreeOverview` merge + deletion/forget reconciliation).
   - `web/src/components/chats/checkoutLaunchPreset.ts` & `web/src/components/projects/worktreeOverview.ts`: factor shared checkout launch preset (`mode: 'main'`, `mode: 'existing'` + `worktreeId`, plain folder, disabled when missing on disk) and shared status/live-count merge reused by `ProjectWorktreesPanel`.
   - Adapt `FilesPane`, `ProjectTree`, `ChangesPanel`, `Changes` (`useCheckout`, `DiffView`), `GitReviewDrawer`, `reviewPair.ts`, `FileViewer`, `FileViewerHeader`, `FileViewerDrawer`, and `TerminalPane` (`cwd`-keyed mutations & `emptiedTerminalScopes`, `['webTerminals']` invalidation) to accept `WorkspaceTarget`, extracting shared lazy `BrowserFilePreview.tsx` (`mode="inline" | "drawer"`).
   - Unit/component Vitest tests (`useReview.test.ts`, `TerminalPane.test.tsx`, `BrowserFilePreview` / `checkoutLaunchPreset` / `worktreeOverview` tests).
   - Verify: `cd web && npm test && npm run lint && npm run typecheck`, `task build-web` (confirming Brotli budgets). Local commit once verified.

5. **Step 5 — Project View UI (`ProjectWorkspace`, Split Sidebar Header, `MonitorShell`, `TopBar`), E2E Tests & Docs (sequential, `coder`, depends on Step 4)**:
   - `web/src/App.tsx`: register `/projects/:projectKey`.
   - `web/src/components/chats/Chats.tsx` & `TaskLifecycleMenu.tsx`: split visible Active registered project headers into `.sf-group-chev` and `.sf-group-toggle` (`<button>` preserving `ActionRow` right-click), highlight active project, add `Open changes` (Git only), `Open files`, `Open terminal` with explicit `switch` dispatch.
   - `web/src/components/projects/ProjectWorkspace.tsx` + `project-workspace.css`: lazy-loaded Project Header (effective display name, metadata, single `+ New chat`, Settings button, preview-mode checkout switcher), `Checkouts` table for Git / clean folder view for non-Git, and inline `DiffView` / `BrowserFilePreview`.
   - `web/src/components/shell/MonitorShell.tsx` & `TopBar.tsx`: lazy-mount `ProjectWorkspace` with `ChunkErrorBoundary`, project Inspector tabs (`Changes | Files | Terminal` or `Files | Terminal`), explicit `activity.open()` on desktop selection and narrow `⋮` Open actions, narrow overlay dismissal on inline file/diff open, dynamic Inspector toggle label/tooltip.
   - Frontend Vitest integration tests covering `SCN.01`–`SCN.04`, `SCN.07`–`SCN.08` (including dark/light-neutral roles, narrow `< 920px` flows, manual close persistence, nested Markdown `←`/`×`, and removal fallbacks).
   - End-to-end tests: add `tests/cases/workbench/project_workspace.jsonc` and expand `tests/web_terminal_test.go` covering `SCN.01`–`SCN.07` end to end through the real daemon HTTP API.
   - Documentation updates: `docs/roadmap.md` (`RM55`), `docs/guidelines/ui-controls-and-navigation.md`, `docs/specs/features/web-workbench-terminal-panel/prd.md` (cross-reference note on superseded terminal scoping), and user-facing `README.md`.
   - Verify: `task fmt`, `task fix_dry_run`, `task lint`, `task build-web`, `cd web && npm test`, and `task check` (confirming `>= 90.0%` combined coverage and wall time within 10% of baseline). Local commit once verified.

6. **Final Independent Verification (`verify` stage, depends on Step 5)**:
   - Reuse fresh early behavioral results for unchanged Steps 1–3 commits where applicable.
   - Run final independent assessments in parallel (read-only):
     - `behavior-assessor`: Steps 4–5 UI/E2E and cross-step end-to-end scenarios (`SCN.01`–`SCN.08`).
     - `ux-assessor`: live Playwright visual and ergonomics inspection against the built daemon in both dark and light themes at desktop (`1440px`), breakpoint (`920px`), and narrow (`720px`) viewports.
     - `code-quality`: cumulative Go, TypeSpec, and TypeScript diff against project coding rules, comments, and tests.
     - `arch-assessor`: final Go dependency graph (`go list -deps`), consumer-owned interfaces, and startup bundle boundary compliance.
     - `simplification-assessor`: audit cumulative multi-step changes against `prd.md` for redundancy, drift, or overengineering.
   - Triage findings, implement accepted fixes, re-run full verification (`task fmt`, `task lint`, `task build-web`, `task check`), commit fixes locally, and advance to `accept`.

### Delivery Boundaries

Single delivery unit (`UNT.01`) shipping backend APIs, checkout-scoped terminals, and Web Workbench UI together because the daemon and embedded Web UI ship atomically in one binary (including the coordinated removal of `WebTerminalSession.task_id`).

## Overengineering and Overspecification Considerations

- All settled decisions and accepted limitations from [solution.md](solution.md#overengineering-and-overspecification-considerations) remain binding across every assignment:
  - Keep `internal/usecase/checkout` strictly read-only and keep `workbench.Workspaces` on `workspace` to maintain an acyclic Go dependency graph.
  - Distinguish managed worktree subtree teardown (`CloseDirectoryTree`) from exact logical orphan cleanup (`CloseDirectories`), using `taskroot.CheckCheckoutGuarded` on launch rather than a new lock or guard store.
  - Reuse `GET /projects/{projectKey}/summary` rather than modifying `WebProjectDetail`.
  - Lazy-load `ProjectWorkspace` (with `project-workspace.css`) to preserve the `140 KiB` entry Brotli cap (~2.5 KiB baseline headroom).
  - Preserve existing zero-chat sidebar visibility rules for implicit ad-hoc folders (`QST.01`).
  - Keep `GitReviewDrawer` as an overlay drawer; do not add new SSE event types or filesystem watchers.
  - Retain the two accepted rare limitations in [solution.md](solution.md#overengineering-and-overspecification-considerations) (in-flight Markdown link issuance during simultaneous project grant revocation; immediate re-registration race during post-commit orphan cleanup).
- Implementation discretion: internal helper structure inside `internal/usecase/checkout` and `ProjectWorkspace.tsx`, exact CSS layout rules conforming to project UI guidelines, and test fixture factoring.

## Deliveries

### Unit UNT.01: Web Workbench Project Workspace Without Chats

#### Goal
Deliver every requirement (`FRQ.01`–`FRQ.12`, `NRQ.01`–`NRQ.04`) and critical scenario (`SCN.01`–`SCN.08`) in [prd.md](prd.md) according to [solution.md](solution.md).

#### Behavior
- Operators select any visible registered project from the split active sidebar header (or `Open changes / files / terminal` in its `⋮` / right-click menu, or direct `/projects/:projectKey` URL) to inspect `Changes`, `Files`, and `Terminal` in the right Inspector without creating a chat.
- Git projects show a live `Checkouts` list (`main` + ready linked/external worktrees with cleanliness and live counts) and support switching checkouts and launching a new chat pre-scoped to the selected checkout; non-Git folders show a clean folder summary with `Files | Terminal` only.
- Clicking files or diffs in Project View renders `FileViewer` (including nested Markdown navigation) or `DiffView` inline in the center pane, keeping the right Inspector visible on desktop and dismissing overlays cleanly on narrow viewports.
- Web Terminals share one pool per canonical physical `cwd` across Project View and chats, survive single-chat deletion when still owned, drain subtrees before managed worktree removal, and close exact orphaned paths on project deletion, external worktree forget, or last unregistered chat deletion.

#### Work
- Steps 1–5 above, following every boundary and invariant in [solution.md](solution.md).
- Each step produces a clean, passing local commit (`final only` acceptance) before the next step begins.

#### Requirements for the performer
- Go 1.27 (`encoding/json/v2`, `mo.Option`, `exhaustruct_v5`, `mockgen`, `ifaceguard`, `TypeSpec`, `oapi-codegen`).
- React 19 / TypeScript / Ant Design / TanStack Query / Vite startup budget policy (`web/build/startupPolicy.ts`) / Vitest / Biome.
- Real temporary Git repositories, real SQLite stores, real PTY shells (via existing `ptyterm` harnesses), and stub CLI binaries for offline hosted review / AI drafting without network or LLM calls.

#### Verification
- Go unit tests (`//go:build !integration`) and package integration tests (`//go:build integration`) across all touched packages, including deterministic concurrency barrier tests for terminal admission/teardown races.
- Frontend Vitest unit and integration tests, Biome lint, TypeScript typecheck, and `task build-web` Brotli budget check (`<= 140 KiB` entry, `<= 550 KiB` total).
- Full-daemon `itestkit` JSONC scenarios (`tests/cases/workbench/project_workspace.jsonc`) and real PTY daemon tests (`tests/web_terminal_test.go`).
- Live Playwright visual and usability audit in both dark and light themes at desktop (`1440px`), breakpoint (`920px`), and narrow (`720px`) viewports.

#### Exit criteria
- `task fmt`, `task fix_dry_run`, `task lint`, `task build-web`, `cd web && npm test`, and `task check` pass with combined Go coverage `>= 90.0%` and wall time within 10% of the pre-change baseline (or justified).
- All scenarios `SCN.01`–`SCN.08` and all final independent assessments pass with zero unresolved material findings.

#### Relation
- Edits: Steps 1 -> 2 -> 3 -> 4 -> 5 execute strictly sequentially because Step 1 establishes the `checkout` package, Steps 2–3 share `api/operator/main.tsp` + `task generate`, Step 4 consumes regenerated TypeScript API types from Step 3, and Step 5 builds on Step 4's `WorkspaceTarget` panels and runs full `task check`.
- Checks: Read-only early `behavior-assessor` sessions inspect committed snapshots (Steps 1–2 while Step 3 runs; Step 3 while Step 4 runs) without touching working files or build outputs. All mutating commands (`task generate`, `task build-web`, `task check`) stay serialized under one owner.

#### Risks
- `RSK.01` (`MEDIUM`): Startup entry Brotli chunk exceeding `140 KiB` (only ~2.5 KiB baseline headroom). Mitigation: lazy-load `ProjectWorkspace` + `project-workspace.css` and keep `BrowserFilePreview` lazy; enforce via `task build-web` in Steps 4 and 5.
- `RSK.02` (`MEDIUM`): Combined Go test coverage dropping below `90.0%` across new `internal/usecase/checkout` and project controller branches. Mitigation: write thorough unit and integration tests in each step before committing.
- `RSK.03` (`LOW`): Terminal concurrency or PTY teardown flakiness in integration tests. Mitigation: use deterministic channels/barriers in unit tests and signal-based waits (no fixed sleeps) in `tests/web_terminal_test.go`.

## Test Strategy

Layer fast deterministic unit tests (checkout verification rules, terminal race barriers, URL/tab/preset/overview reducers, mock-backed controller/usecase contracts) with in-process SQLite/Git/PTY integration tests, frontend Vitest shell integration suites, full-daemon `itestkit` E2E tests, and live Playwright dark/light visual assessment across target viewports.

## Dependencies and Resourcing

- Existing repository toolchains only (Go 1.27, Node 24 / npm, TypeSpec, `oapi-codegen`, Vite, Vitest, Biome, `golangci-lint`, `ifaceguard`, Playwright). No new external dependencies required.

## Project Definition of Done

- All requirements (`FRQ.01`–`FRQ.12`, `NRQ.01`–`NRQ.04`) and scenarios (`SCN.01`–`SCN.08`) verified and passing.
- `docs/roadmap.md`, `docs/guidelines/ui-controls-and-navigation.md`, `docs/specs/features/web-workbench-terminal-panel/prd.md`, and `README.md` updated cleanly.
- `task fmt`, `task fix_dry_run`, `task lint`, `task build-web`, and `task check` green with `>= 90.0%` combined coverage and acceptable wall time.
- All verified changes committed locally on `master`.

## Assumptions
- `task check` baseline passes cleanly on `master` (`20f0c850`) before Step 1 begins; verified immediately upon entering implementation.

## Open Questions
None.

## Standards Deviations
None.

## References
- [problem.md](problem.md)
- [terms.md](terms.md)
- [prd.md](prd.md)
- [solution.md](solution.md)
- [`Taskfile.yml`](../../../../Taskfile.yml)
- [`web/build/startupPolicy.ts`](../../../../web/build/startupPolicy.ts)
