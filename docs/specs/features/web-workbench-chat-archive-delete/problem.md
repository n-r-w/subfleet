# Problem Statement

## Key definitions and abbreviations
See [terms.md](terms.md), the [Web Workbench glossary](../web-workbench/terms.md), and the [Subfleet glossary](../../../terms.md).

## Context
Web Workbench lists managed chats and external orchestrator sessions grouped by project in the left sidebar. During everyday development, operators create exploratory chats, abandoned `New chat` entries, quick tests, and chats whose provider launch fails, alongside completed work that is no longer active.

## Observed Problem
- PRM.01: Operators have no way to remove or set aside finished, abandoned, or failed chats and external sessions from the Web Workbench sidebar, causing unbounded list clutter and slower navigation across active projects.
  - PRB.01: Cleaning up unused or failed chats in a project. An operator opens a project group (for example, `ideas`) containing several abandoned `New chat` entries, short test chats, and `failed` launches. Neither the sidebar row nor the chat header offers an archive or delete action, so obsolete entries accumulate indefinitely and push relevant conversations down the list.
  - PRB.02: Setting aside completed work without losing history. An operator finishes a task in a managed chat or external session and wants it out of the active project list while keeping the transcript available for future reference. Because there is no separate archive space, operators must keep completed entries mixed with ongoing work.
  - PRB.03: Removing unwanted active work safely. When an operator wants to discard a chat or external session that still has running work or active subagents, there is no unified flow to stop active execution and archive or delete the entry in one place.

## Affected Audience
- Operators using Web Workbench to manage multiple projects, managed chats, and external orchestrator sessions.

## Evidence
- Observed in Web Workbench (`web/src/components/Chats.tsx`, `web/src/components/TaskHeader.tsx`): sidebar cards only navigate to a task, and `TaskHeader` exposes only rename, resume/retry, stop, and jump-to-latest actions.
- No archive or delete endpoints or controls exist for chats or external sessions.

## Impact
- MEDIUM: Project groups in the sidebar grow noisy with empty, failed, and finished entries, increasing visual scanning time and making active conversations harder to locate.

## Current State
All managed chats and external sessions ever recorded for a project remain permanently in the active sidebar list. Operators can collapse project groups or filter by text, external visibility, or active workflow, but cannot archive, restore, or permanently delete individual chats or sessions.

## Desired State
Operators can move any managed chat or external session out of the active workspace list into a dedicated read-only Archive space (with instant undo for idle items), browse and restore archived items when needed, and permanently delete unwanted items from either the active list or the Archive with clear confirmation and explicit assurance that repository files remain untouched.

## Problem Boundary
Covers lifecycle cleanup (archiving, restoring, and permanently deleting) of top-level managed chats and external sessions in Web Workbench. Excludes bulk multi-select management, automatic retention/expiration policies, and modification or rollback of Git repository files or worktrees.

## Assumptions
- Repository files and local changes on disk are independent of Subfleet chat history and must never be modified or deleted by archiving or deleting a chat or session.

## Open Questions
No open questions about the problem itself.
