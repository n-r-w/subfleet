# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

## Context

In Subfleet Web Workbench, operators work on multiple concurrent tasks within the same Git repository: implementing independent features in parallel, checking out a colleague's remote branch for fixes or review, or running a separate review chat alongside an active implementation chat. Subfleet already groups chats from a repository's main checkout and its linked worktrees under one project, and displays per-checkout changes inside a chat's review panel.

At the same time, coding agents and delegated subagents frequently create and delete their own temporary Git worktrees in the background while implementing subtasks and merging them back into the main line of work.

## Observed Problem

- **PRM.01**: Operators cannot register and configure projects independently of individual chats or create, reuse, distinguish, and safely retire isolated Git worktrees within a project in Web Workbench, forcing manual checkout management outside Subfleet or serialized work in one directory.
  - **PRB.01**: Starting isolated work inside a project requires leaving Subfleet and preparing Git branches, directories, and local setup files manually. Scenario: An operator wants to start a new chat in a fresh linked worktree, most commonly branching from an up-to-date remote branch on GitHub or GitLab (even when the local tracking branch is behind or does not exist locally at all), checking out an existing remote-only or local branch directly, or branching from local work, with local untracked files (such as `.env`) and project setup already prepared. Step where it breaks: New chat launch accepts only an existing host directory, defaults project launches to the main checkout, provides no remote or local branch selection, and performs no worktree creation or initialization. Examples: Creating a worktree off the latest `origin/master` when local `master` is several commits behind, or opening a remote pull-request branch that has no local branch yet, requires switching to a terminal to fetch, invent a directory path, run `git worktree add`, copy `.env`, and browse to the folder manually.
  - **PRB.02**: Chats in different worktrees of the same project cannot be distinguished at a glance in project navigation, nor easily shared across multiple chats. Scenario: An operator maintains one chat in the main checkout, an implementation chat and a separate review chat sharing one feature worktree, and another chat in a second worktree of the same project. Step where it breaks: Under project grouping, chat cards show no worktree or branch identity, project-level chat creation always opens at the main checkout instead of offering existing worktrees, no project-level worktree list or checkout filter exists, and the review panel hardcodes its return label to the main repository even when the root chat runs in a linked worktree. Examples: Identifying which chat belongs to which branch in the sidebar, or opening a second chat inside an existing worktree to perform an independent review.
  - **PRB.03**: Explicit operator worktrees are not separated from ephemeral agent worktrees, polluting workspace navigation and leaving no safe lifecycle for retiring finished worktrees. Scenario: A delegated subagent creates a temporary Git worktree, finishes a subtask, merges it, and deletes the folder; separately, the operator creates or imports long-lived worktrees that later need safe cleanup once work completes. Step where it breaks: Workspace recency lists collect raw paths from all orchestrators and delegated subagent sessions without liveness checks, keeping deleted temporary subagent worktrees visible indefinitely; project archive and delete actions span all checkouts together without per-worktree cleanup; and deleting a worktree directory leaves historical chats bound to it failing on open instead of clearly readable as finished records. Examples: Deleted subagent worktrees lingering in recent workspace lists, or manually checking in a terminal whether chats are still active or uncommitted files remain before removing a finished feature worktree.
  - **PRB.04**: Projects exist only transiently as groups derived from active chats, leaving no durable owner for project-level settings or worktrees when a repository has no active chats. Scenario: An operator wants to configure a repository's worktree setup script before creating its first worktree, or archives/deletes all active chats in a project (including through background auto-archiving) while managed worktrees remain on disk. Step where it breaks: Subfleet has no persisted project entity; a new repository cannot be configured prior to starting a chat, and archiving or deleting a project's last active chat removes the project from the sidebar, stranding its setup script and remaining worktrees out of reach in the UI. Examples: Archiving the last finished chat of a repository and losing UI access to remove its leftover managed worktrees or inspect its project setup script.

## Affected Audience

Subfleet operators who run parallel managed chats, external sessions, and delegated subagent workflows inside Git repositories through Web Workbench.

## Evidence

- `internal/usecase/workbench/service.go` (`ResolveWorkspace`, `create`) and `web/src/components/chats/Launch.tsx` require a pre-existing physical directory on disk and expose no Git worktree or branch selection; `web/src/components/chats/Chats.tsx` opens project-header chat creation at `project.path` (the main checkout).
- `internal/pkg/projectid/project.go` and `internal/infra/projectdir/service.go` already unify main checkouts and linked worktrees under one project key via `git rev-parse --git-common-dir`, while `api/operator/main.tsp` (`WebTask`) carries no worktree or branch identity and `web/src/components/chats/Chats.tsx` renders main-checkout and linked-worktree cards identically under project grouping.
- `internal/repository/inspection/workbench.go` (`KnownDirectories`) unions raw `physical_cwd` values across `orchestrators`, `sessions`, and `workflow_runs` without excluding delegated subagents or verifying directory existence on disk.
- `web/src/components/changes/Changes.tsx` hardcodes the return button label as `"Main repo"` and `internal/usecase/workbench/review.go` addresses alternate checkouts by session ID rather than checkout root.
- `internal/repository/inspection/tasks.go` and `internal/repository/sqlite/migrations/` contain no `projects` table; sidebar project groups are computed solely from non-archived `orchestrators`, causing any project with zero active chats to disappear from the active sidebar.
- `internal/usecase/execution/chat_handle.go` (`chatActor.open`) fails when a chat's recorded directory no longer exists on disk, and `internal/repository/lifecycle/archive.go` archives or deletes an entire project across all checkouts without modifying disk.

## Impact

- **PRM.01**: **HIGH**. Running parallel independent tasks and reviews within the same repository is a primary workflow for coding-agent orchestration. Without project-scoped worktree management, operators either serialize work in the main checkout (risking branch and working-tree collisions across concurrent chats) or incur repetitive manual Git setup, poor branch visibility, and workspace clutter on every task.

## Current State

- Main-checkout and linked-worktree chats group into the same project in Web Workbench, and each chat's review panel inspects the Git working tree of its own directory.
- Projects are derived transiently from active chats: there is no way to add or configure a project ahead of its first chat, and a project disappears from the sidebar when its last active chat is archived or deleted.
- Web Workbench cannot create or initialize linked worktrees, fetch or select remote/local branches at chat creation, list or filter explicit project worktrees, explicitly import user-created external worktrees, or safely remove finished managed worktrees from disk.
- Recent workspace choices include deleted directories and temporary delegated-subagent worktrees.
- Removing a worktree directory externally leaves chats tied to that worktree failing on open instead of clearly presented as read-only history.

## Desired State

Subfleet treats projects as first-class persisted entities that operators can add explicitly (or register automatically when opening a folder), configure once in dedicated project settings (including worktrees and a default setup script), and reach in the sidebar even when no active chats remain. Within any Git project, operators can launch a chat cleanly without mixing project configuration into chat creation: running in the main checkout, creating and initializing a new managed worktree (from up-to-date remote or local branches, or by checking out an existing branch directly) inside a configured storage location without manually picking directories, or starting additional chats inside an existing managed or explicitly imported worktree. Ephemeral worktrees created by agents and subagents stay out of the project's worktree list and recent workspace choices while remaining inspectable in the owning task's review panel. Operators can immediately recognize each chat's branch, manage a project's explicit worktrees, and safely remove managed worktrees without endangering active work, uncommitted changes, main checkouts, imported external directories, or read-only access to historical chats.

## Problem Boundary

Covered:
- Lightweight first-class persisted projects in Subfleet's daemon and Web Workbench: explicit `Add project`, automatic registration when opening a folder, keeping registered or worktree-bearing projects accessible in the sidebar at zero active chats, explicit project removal without modifying files on disk, and a dedicated **Project settings** surface separating project worktrees and setup scripts from **New chat**.
- Project-scoped management of explicit Git worktrees (managed and explicitly imported) in Subfleet's daemon and Web Workbench: creation from remote or local branches, initialization, reuse across multiple chats, navigation/filtering, review checkout labeling, and guarded disk removal of managed worktrees.
- Separation of ephemeral agent-created worktrees from operator-facing project worktree lists and recent workspace choices while preserving task-level review inspection.
- Read-only preservation of historical chats after their worktree directory is removed.

Not covered:
- Multi-repository composite workspaces spanning multiple distinct Git repositories in one worktree container.
- Automatic background disk reclamation ("parking") that removes and later rebuilds checkouts for idle or archived chats.
- Hosted Git operations (pull/merge request creation, review, or merging) or automated local branch merging into the main checkout.
- Switching branches inside the main checkout during chat launch or moving an existing chat to a different worktree after creation.
- Multi-user script-trust approval mechanisms (Subfleet is a single-owner local developer tool).

## Assumptions

- **ASM.01**: Subfleet is operated locally by a single owner who controls the repositories and any configured initialization files or scripts, so no multi-user approval gate is required to run project initialization.
- **ASM.02**: Each Subfleet Git project maps to a single Git repository, so worktree management scopes cleanly to one repository per project.

## Open Questions

None for problem framing. Specific configuration and behavioral details are left to the requirements and technical solution stages.
