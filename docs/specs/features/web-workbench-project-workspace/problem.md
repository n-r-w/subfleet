# Problem Statement

## Key definitions and abbreviations
- **Registered project**: A Git repository or plain directory tracked in Subfleet's workspace registry (`projects` table), identified by its canonical project key.
- **Registered checkout**: Either a registered project's main checkout (`root_path`) or one of its registered linked worktrees (managed or external).
- **Inspector**: The right-hand Web Workbench panel hosting contextual tools (`Activity`, `Changes`, `Files`, and `Terminal`).
- **Checkout-scoped terminal**: A daemon-managed interactive PTY session pool bound to a verified physical working directory rather than to a single chat.

## Context
Subfleet Web Workbench lets a single developer register local Git repositories and plain folders as projects, manage linked Git worktrees, launch managed chats, inspect files and diffs, perform Git staging/commit/push/review workflows, and run embedded interactive terminals. Explicitly registered projects (and projects with saved setup scripts or ready linked worktrees) remain visible in the active left sidebar even when they have zero active chats (for example, newly added projects or projects whose chats were all archived or deleted), and Git projects can hold registered linked or external worktrees that currently have zero chats.

## Observed Problem
- **PRM.01**: Operators cannot inspect files, inspect or commit Git changes, or open an embedded terminal for any registered project or registered checkout that has no active chat, forcing them to leave Web Workbench or create throwaway chats purely to reach workspace tools.
  - **PRB.01**: Newly registered or empty project with zero chats. The operator registers or opens a project in the active sidebar (`No chats yet`), wants to browse its files, inspect uncommitted Git changes, or run a shell command, and clicks the project header or opens its `⋮` menu. The header only collapses or expands the section, the center pane shows `"Choose a chat to inspect its activity"`, and the right Inspector renders empty with no tabs. Example: registering `docs-portal` or an unstarted plain folder `ops-notes` and trying to read a file or run `pnpm build` in Terminal.
  - **PRB.02**: Project with only archived chats. After archiving all chats in a project, the project remains in the active sidebar with zero active chats. The operator cannot inspect its working tree, files, or terminal without unarchiving an old chat or creating a new one.
  - **PRB.03**: Registered checkout (`main` or linked/external worktree) with zero chats inside a project that already has chats elsewhere. A Git project has chats running only in a feature worktree (`feat/webhook-retries`), while `main` or an imported worktree (`hotfix/auth-token`) has zero chats. The operator cannot inspect files, review/commit changes, or open a terminal in that checkout from Web Workbench without first creating a chat bound to it.
  - **PRB.04**: Fragmented terminal ownership across identical checkout directories. Because embedded terminals are currently scoped to `(task_id, cwd)` and terminated whenever a single chat is deleted, two chats in the same main checkout (or a project view and a chat in the same checkout) would see disconnected terminal pools, and deleting a finished chat kills shells that are still relevant to the checkout.

## Affected Audience
- Solo developers operating Subfleet Web Workbench across multiple registered repositories, plain folders, and linked Git worktrees.

## Evidence
- `web/src/App.tsx` defines routes only for `/`, `/tasks/:taskId/sessions?/:sessionId?`, `/sessions/:sessionId`, and `/files/:token`; there is no selectable project route.
- `web/src/components/shell/MonitorShell.tsx` gates all Inspector tabs (`Activity`, `Changes`, `Files`, `Terminal`) and `FileViewerDrawer` browser/diff contexts behind a loaded chat `snapshot`.
- `web/src/components/chats/Chats.tsx` binds the entire project header to collapse/expand (`toggleCollapsed`) and renders static `"No chats yet"` text for empty projects; `ProjectLifecycleMenu` (`web/src/components/chats/TaskLifecycleMenu.tsx`) exposes no workspace inspection actions.
- `api/operator/main.tsp` requires a `task` ID for project file tree/search (`/tasks/{id}/files/*`), file-open grants (`POST /files/open`), changes/diff (`/tasks/{id}/changes`, `/diff`), Git mutations/review (`/tasks/{id}/git/*`), and terminal list/create (`/tasks/{id}/terminals`).
- `internal/usecase/terminal/service.go` keys terminal pools by `(taskID, cwd)`, and `internal/usecase/lifecycle/delete.go` invokes `CloseTasks` upon single-chat deletion.

## Impact
- **HIGH** for day-to-day Web Workbench usability: operators who rely on Web Workbench as their primary multi-project workspace hit a dead end on every new project, archived-out project, plain folder, or zero-chat worktree, and must switch to an external terminal/editor or pollute chat history with dummy chats.

## Current State
All workspace inspection tools (`Files`, `Changes`/Git, `Terminal`) and file/diff viewers are accessible only after selecting a chat, and terminal sessions are isolated per chat and reaped on chat deletion.

## Desired State
Operators can select any visible registered project directly from the active sidebar (or open a specific tool from its menu, or visit any registered project directly by URL), switch between its registered checkouts (`main` and linked/external worktrees), use `Changes`, `Files`, and `Terminal` in the familiar right Inspector with inline file and diff previews in the center pane, and share one persistent terminal pool per physical checkout directory across Project View and chats working in that checkout.

## Problem Boundary
Covers registered projects (Git repositories and plain non-Git directories) and their registered checkouts (`main`, managed linked worktrees, and imported external worktrees) inside Web Workbench and its supporting Operator HTTP API. Excludes unregistered observed directories, archived-view chat groupings, and non-Web MCP agent tools.

## Assumptions
- No unverified assumptions; all current behaviors were verified against `master` (`20f0c850`).

## Open Questions
None.
