# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

## Context

In Web Workbench, active managed chats and observed external sessions are grouped by project in the left **Chats** sidebar. Within each project, items are ordered by recent activity or execution activity, showing live execution status (working, failed, stopped), unread outcome dots, optional active MCP workflow stage, timing, and active subagent counts. Operators can also archive finished chats or entire projects.

In practice, an operator often maintains multiple concurrent chats per project spanning distinct phases of human work: initial exploration or research, active implementation, self-review, waiting on another person's code review or QA verification, or temporarily blocked work.

## Observed Problem

- **PRM.01**: Operators cannot organize, distinguish, or review chats by their human work stage without sacrificing project-level structure.
  - **PRB.01**: Active and waiting work are visually indistinguishable inside a project list. Scenario: An operator works across three projects, each with 5-10 open chats covering research, active coding, and open pull requests awaiting colleague review. Step where it breaks: Subfleet exposes only runtime execution state (whether the agent is currently running or idle), ephemeral MCP workflow stage (present only while an agent workflow run is active), and binary archive state. Once an agent finishes a turn and the operator opens a pull request for external review, the chat looks identical to an active coding chat or an exploratory research chat. Examples: A chat waiting on colleague review for two days stays mixed among active implementation chats, or drops past the per-project visible limit (`Show more`) whenever quick ad-hoc chats are opened.
  - **PRB.02**: Purely switching list grouping between projects and statuses destroys project context, while nesting status groups inside projects overloads a narrow sidebar. Scenario: An operator wants both to keep work anchored per project and to inspect everything waiting on external review or in progress across projects. Step where it breaks: Grouping the sidebar by status instead of project scatters each project's chats across separate sections with only small project tags, making project-level tracking impractical; conversely, adding a second nested grouping tier inside every project in the narrow sidebar inflates vertical height and creates dense header clutter. Examples: Checking all tasks waiting on external review across projects while keeping `subfleet-go` tasks grouped together for daily navigation.
  - **PRB.03**: Status controls and visual overviews degrade when different operators maintain different numbers of custom statuses. Scenario: One operator prefers a minimal 4-status workflow while another configures 10-20 fine-grained statuses (such as `Discovery`, `RFC / Spec`, `Implementing`, `Waiting PR review`, `Waiting QA`, `Waiting deploy`, `Blocked`). Step where it breaks: Fixed inline status filter pills crowd the compact sidebar header, flat status-per-column boards overflow horizontally with sparse columns, and detaching unstaged items into a separate section above projects forces awkward cross-screen movement when many projects exist.

## Affected Audience

Subfleet operators managing multiple concurrent managed chats and external sessions across one or more projects in Web Workbench.

## Evidence

- `web/src/components/Chats.tsx`, `web/src/components/ChatListControls.tsx`, and `web/src/components/useChatList.ts` group tasks only by `project`, `activity`, or flat `feed` recency, with a fixed `projectLimit = 6` visible rows per project before `Show more`.
- `api/operator/main.tsp` (`WebTask`) models runtime `status`, `outcome`, `waiting` (in-turn subagent wait), `workflow` (active MCP workflow run), and `archived`, with no operator-owned work stage attribute.
- `web/src/components/MonitorShell.tsx` renders an empty placeholder in the spacious center pane whenever no chat is selected, leaving two-dimensional workspace overview space unused.

## Impact

- **PRM.01**: **MEDIUM-HIGH**. As active chat counts grow per project, operators lose visibility into which chats require immediate attention versus which are waiting on external actors, spend extra time scanning or re-opening chats to recall their state, and avoid keeping longer-lived tasks organized in Workbench.

## Current State

- The left **Chats** sidebar groups tasks by project (or switches to flat `Recent first` / `Activity` grouping) and filters by search query, project, external visibility, and active MCP workflow.
- Neither managed chats nor external sessions can carry an operator-assigned work stage.
- Waiting or paused chats cannot be visually separated or folded away from active work inside a project without archiving them prematurely.
- No two-dimensional project-by-stage overview exists in Web Workbench.

## Desired State

Operators can assign optional, customizable work stages to chats and external sessions, keep projects as the primary sidebar structure (with waiting/on-hold work neatly folded per project and scalable stage filtering inside **Filters**), and open a temporary full-width two-dimensional **Workspace board** overlay that remains compact, project-aligned, and low-friction whether an operator uses 4 default stages or 15+ custom stages across many projects.

## Problem Boundary

Covered:
- Operator-managed work stages for managed chats and external sessions in Web Workbench, including stage creation/editing/deletion, stage assignment, sidebar ordering/folding/filtering, and the temporary **Workspace board** overlay.
- Durable storage, Operator API contracts, and real-time synchronization for stages and task stage assignments.

Not covered:
- Automatic stage transitions driven by external issue trackers, Git hosting PR webhooks, or agent MCP tool calls.
- Changes to MCP tool schemas, delegated subagent execution, or the deprecated `subfleet watch` terminal UI.
- Multi-label tagging systems or per-project separate stage taxonomies.

## Assumptions

- **ASM.01**: A single current work stage per task (mutually exclusive, optional) matches how operators track a task's progression, rather than multiple simultaneous stages per task.
- **ASM.02**: One global stage catalog shared across all projects in a Subfleet instance is sufficient for a single-owner local workbench without requiring per-project stage schemas.

## Open Questions

None for problem framing. Solution and behavioral open questions are tracked in [prd.md](prd.md).
