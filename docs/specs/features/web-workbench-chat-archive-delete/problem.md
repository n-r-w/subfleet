# Problem Statement

## Key definitions and abbreviations
See [terms.md](terms.md), the [Web Workbench glossary](../web-workbench/terms.md), and the [Subfleet glossary](../../../terms.md).

## Context
Web Workbench lists managed chats and external orchestrator sessions grouped by project in the left sidebar. During everyday development, operators create exploratory chats, abandoned `New chat` entries, quick tests, and chats whose provider launch fails, alongside completed work and entire finished or temporary projects that are no longer active.

## Observed Problem
- PRM.01: Operators have no way to remove or set aside finished, abandoned, or failed projects, managed chats, and external sessions from the Web Workbench sidebar, causing unbounded list clutter and slower navigation across active projects.
  - PRB.01: Cleaning up unused or failed chats in a project. An operator opens a project group (for example, `ideas`) containing several abandoned `New chat` entries, short test chats, and `failed` launches. Neither the sidebar row nor the chat header offers an archive or delete action, so obsolete entries accumulate indefinitely and push relevant conversations down the list.
  - PRB.02: Setting aside completed work without losing history. An operator finishes a task in a managed chat or external session and wants it out of the active project list while keeping the transcript available for future reference. Because there is no separate archive space, operators must keep completed entries mixed with ongoing work.
  - PRB.03: Removing unwanted active work safely. When an operator wants to discard a chat, external session, or project that still has running work or active subagents, there is no unified flow to stop active Subfleet execution and archive or delete the target in one place.
  - PRB.04: Cleaning up entire finished or obsolete projects. Because projects are derived dynamically from their chats and external sessions, removing or archiving an inactive project with many entries currently has no project-level action, forcing tedious item-by-item cleanup once individual actions exist.

## Affected Audience
- Operators using Web Workbench (and monitoring Subfleet via `sfw` / Operator API) to manage multiple projects, managed chats, and external orchestrator sessions.

## Evidence
- Observed in Web Workbench (`web/src/components/Chats.tsx`, `web/src/components/TaskHeader.tsx`): sidebar project headers expose only collapse/expand and `+` (new chat), sidebar rows only navigate to a task, and `TaskHeader` exposes only rename, resume/retry, stop, and jump-to-latest actions.
- No archive, restore, or permanent deletion endpoints or controls exist for projects, chats, or external sessions.

## Impact
- MEDIUM: Project groups and chat lists in the sidebar grow noisy with empty, failed, and finished entries and obsolete projects, increasing visual scanning time and making active work harder to locate.

## Current State
All managed chats and external sessions ever recorded remain permanently in the active sidebar list (and in default `sfw` / `/api/v1/projects` listings). Operators can collapse project groups or filter by text, external visibility, or active workflow, but cannot archive, restore, or permanently delete individual chats, external sessions, or entire projects.

## Desired State
Operators can move any managed chat, external session, or entire project out of the active workspace list into a dedicated read-only Archive space (with instant undo for idle archives), browse and restore archived items or projects back into active work, empty the archive when desired, and permanently delete unwanted items or entire projects from either the active list or the Archive with clear confirmation, truthful active-work stop handling, and explicit assurance that repository files remain untouched.

## Problem Boundary
Covers lifecycle cleanup (archiving, restoring, emptying Archive, and permanently deleting) of top-level managed chats, external sessions, and project groups in Web Workbench (including hiding archived items from active monitoring views). Excludes arbitrary multi-select checkboxes across unrelated items, automatic retention/expiration policies, deleting individual messages or subagent branches independently of their top-level task, terminating external CLI processes not owned by Subfleet, and modifying or reverting Git repository files or worktrees on disk.

## Assumptions
- Repository files and local changes on disk are independent of Subfleet chat history and must never be modified or deleted by archiving or deleting a chat, session, or project.
- External CLI processes (Claude Code, Codex CLI, Antigravity CLI, Pi running outside Web Workbench) are not owned by Subfleet and cannot be terminated by Subfleet; Subfleet can stop only its own managed chats and delegated subagents.

## Open Questions
No open questions about the problem itself.
