# Problem Statement

## Key definitions and abbreviations

- **Web Workbench**: Subfleet's browser-based operator interface containing the top bar, Chats sidebar (including Archive), center workspace, Inspector, Workspace board overlay, History search overlay, and Settings dialogs.
- **Project**: A directory or Git repository represented in Web Workbench (explicitly registered, observed from an existing session, or the synthetic pathless bucket for external sessions without a working directory).
- **Project group**: An operator-defined label that can be assigned to zero, one, or multiple projects (many-to-many) to organize workspaces across domains or contexts.
- **Work stage**: An operator-managed chat lifecycle label (`Research`, `Active`, `Waiting`, `On hold`) used for sidebar ordering, stage filtering, parked-item folding, and Workspace board columns.
- **Workspace board**: Full-width two-dimensional overlay organizing active chats across project swimlanes and work-stage category columns.
- **History search**: The human-facing `GlobalSearchOverlay` search across recorded Subfleet conversation history (distinct from agent-facing MCP `memory_*` tools).

## Context

Operators using Subfleet across many concurrent repositories and directories (for example, work backend services, infrastructure repositories, and personal projects) navigate all projects in one flat Web Workbench workspace. Meanwhile, the Chats sidebar exposes an inline filter drawer with several rarely used toggles while placing work-stage filtering behind a nested popover and merging project and chat lookup into one undifferentiated search field.

## Observed Problem

- PRM.01: Operators managing many projects across distinct contexts cannot isolate Web Workbench to one or more subsets of projects, causing visual clutter, noisy counts, and repeated manual re-filtering across surfaces.
  - PRB.01: Focusing the workspace on a context (such as `Work` or `Work + Infra`). The operator opens the Chats sidebar, Workspace board, or History search and sees every project in the daemon mixed together because no global multi-select project grouping or cross-surface group scope exists. Examples: personal and experimental repositories appear alongside production work repositories in the sidebar, Archive totals, Workspace board swimlanes, and History search results.
  - PRB.02: Identifying uncategorized projects and keeping context visible when panels change. When the Chats sidebar is collapsed or the Workspace board overlay covers the workspace, there is no top-level indicator of active workspace scope, and collapsed sidebar unread/failure badges aggregate every project in the daemon rather than only the operator's active context.
  - PRB.03: Managing overlapping project taxonomies. A single repository often belongs to more than one organizational dimension (for example, both `Work` and `Backend`), which a rigid single-folder hierarchy cannot represent.
- PRM.02: Daily Chats sidebar search and work-stage filtering suffer from high interaction friction and visual noise from obsolete filter controls.
  - PRB.04: Filtering by work stage or toggling parked-item folding. The operator clicks the filter toggle, which expands a tall inline drawer that pushes the chat list down and displays four rarely used controls (`All projects`, `All checkouts`, `Hide external`, `Active workflow only`), then must click a second nested popover button (`Stages`) inside that drawer to select work stages. Selected stages are hidden behind a numeric count once the drawer closes.
  - PRB.05: Finding a specific project versus finding a specific chat. Typing into `Search chats` matches both project names/paths and chat fields indiscriminately without mode selection or match highlighting, so searching for a project name pulls in unrelated chat-title matches and searching for a chat term mixes in every chat from a similarly named project.

## Affected Audience

- Single-developer Subfleet operators working across multiple repositories, domains, or work/personal contexts in Web Workbench.

## Evidence

- `docs/specs/features/web-workbench-project-groups-and-filters/proposal.md` and `docs/specs/features/web-workbench-project-groups-and-filters/mockup.html` capture the observed friction across the Chats sidebar, Workspace board, History search, Project settings, and Global Settings.
- Direct inspection of `web/src/components/chats/ChatListControls.tsx`, `web/src/components/shell/TopBar.tsx`, `web/src/components/workstages/WorkspaceBoardOverlay.tsx`, and `web/src/components/memory/GlobalSearchOverlay.tsx` confirms the flat single-scope project inventory, inline 5-control filter drawer with nested `Stages` popover, single-mode `Search chats` input, and lack of project-group persistence or API support.

## Impact

- **HIGH** for daily ergonomics when managing more than a handful of projects: operators lose focus scanning mixed work/personal/infra lists, pay extra clicks and layout shift on every stage filter change, and get cross-context noise in Archive counts, collapsed unread badges, Board swimlanes, and History search.

## Current State

- Projects have no many-to-many group catalog or membership storage.
- `TopBar` shows brand, connection status, daemon-wide global activity, optional quota, search, board, daemon utilities, and pane toggles, with no project-group switcher.
- Collapsed `Chats` unread/failure badges, Archive totals, `Empty archive`, Workspace board lanes/totals/picker, and History search operate across the entire daemon (or a single manually selected project).
- Chats sidebar renders a single `Search chats` input and a collapsible inline filter drawer containing `All projects`, `All checkouts`, `Hide external`, `Active workflow only`, a nested `Stages` popover trigger, and `Fold waiting & on hold inside projects`.

## Desired State

Operators organize projects into durable many-to-many groups managed in Settings and Project settings, switch active workspace groups globally from `TopBar` (scoping Chats, Archive, collapsed unread badges, Workspace board, and default History search while keeping global daemon activity visible and preserving the open chat and draft), search projects and chats explicitly with `All / Projects / Chats` modes and match highlights, and control work-stage filters and parked folding in a single floating popover with visible removable stage chips.

## Problem Boundary

- Covered: Web Workbench project grouping, group catalog management, per-project group assignment, global group scoping across Web Workbench navigation/Archive/Board/human History search, streamlined Chats sidebar search/filter toolbar, and removal of obsolete sidebar filters from the Web UI and internal Web task list API.
- Not covered: Agent-facing MCP tools (`memory_*`, `subagent_*`, `workflow_*`), CLI commands, multi-tenant access control, or YAML-configured project groups.

## Assumptions

- Operators manage tens to low hundreds of projects and a small-to-moderate catalog of project groups in a single-user local Subfleet daemon.

## Open Questions

- None. All initial scope questions from `proposal.md` (SQLite catalog storage, `localStorage` filter persistence, daemon-wide global activity counter, `Ungrouped` classification for unregistered/observed directories, and removal of obsolete sidebar filters without backward-compatibility shims) are settled in the task statement.
