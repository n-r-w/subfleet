# Idea: Web Workbench Project, Chat, and Session Archiving and Deletion

## Definitions
See [terms.md](terms.md), the [Web Workbench glossary](../web-workbench/terms.md), and the [Subfleet glossary](../../../terms.md).

## Context and Problem
See [problem.md](problem.md).

## Goal
Give operators fast, safe cleanup of the Web Workbench sidebar by separating reversible archiving (into a dedicated read-only Archive space) from irreversible permanent deletion across managed chats, external sessions, and entire project groups.

## Affected Scenarios
- Archiving an idle managed chat, external session, or entire project from the sidebar or chat header.
- Undoing a recent idle archive action immediately (for both a single item and a project batch).
- Browsing, searching, reading, restoring (and immediately activating in the workspace), and permanently deleting items or projects in the Archive space, as well as emptying the entire Archive.
- Discovering Archive search matches from the active workspace search.
- Permanently deleting an idle item directly from the active list or from the Archive, or permanently deleting an entire project from the active list (removing both active and archived items for that project) or deleting only archived items of a project from Archive.
- Archiving or permanently deleting a running managed chat, an external session with active Subfleet subagents, or a project containing active work.
- Receiving new hook or MCP activity for an archived external session.
- Navigating cleanly after archiving or deleting the currently open item or project.

## Scope and Non-Scope

### In scope
- Archiving, restoring, and permanently deleting individual managed chats and external sessions.
- Project-level archiving, restoring, and permanent deletion from project headers in `Project` grouping (including collapsed groups and `Unknown project`), operating on backend project membership rather than current sidebar filters or pagination.
- Dedicated Archive mode in the left sidebar, with pinned `Archive` and `Empty archive` footer controls in their respective modes when the archive is nonempty.
- Active-list search hint linking to Archive matches when active search is non-empty.
- Read-only viewing of archived items in the main pane with bottom-bar restore and delete actions; restoring an item or project exits Archive mode and activates the restored item in the active workspace.
- Confirmation flows differentiating idle items from running items with active work or subagents, with truthful wording for external CLI processes.
- Consistent action triggers in sidebar rows, project group headers, and the active chat header.
- Auto-unarchiving an archived external session when new MCP or hook activity arrives.
- Hiding archived items from the active Web Workbench list and from default `sfw` / `/api/v1/projects` monitoring views.

### Out of scope
- Deleting or reverting repository files, Git commits, or worktree changes on disk.
- Terminating external CLI processes not owned by Subfleet.
- Arbitrary multi-select checkboxes across unrelated chats.
- Automatic time-based archiving or retention policies.
- Deleting individual messages or subagent branches independently of their top-level chat or external session.

## Requirements

### Functional Requirements
- [X] FRQ.01: Managed chats, external sessions, and entire project groups can be archived, restored from Archive, and permanently deleted.
- [X] FRQ.02: In Active mode, the left sidebar shows a pinned `Archive` entry with the total archived item count only when that count is greater than zero. Activating the entry switches the sidebar into Archive mode with search and project grouping over archived items only. That mode distinguishes an empty archive (`Archive is empty`) from zero search matches (`No matching archived items` with a clear action) and keeps `Back to chats` available when empty.
- [X] FRQ.03: Hovering or focusing a row in the left sidebar replaces the timestamp in-place (without shifting row layout) with a single `⋯` menu button.
  - In the active workspace list, the row `⋯` menu contains `Rename` (for managed chats only), `Archive`, a separator, and `Delete permanently`.
  - In Archive mode, the row `⋯` menu contains `Restore`, a separator, and `Delete permanently`.
- [X] FRQ.04: The header of an open non-archived chat or external session provides a `⋯` menu button on the right (visually separated from `Stop` when present) containing `Archive` and `Delete permanently`, omitting `Rename` because inline rename already sits next to the title of managed chats. External sessions omit managed-only controls (`Rename`, `Stop`, composer).
- [X] FRQ.05: Opening an archived item displays its full history in read-only mode: the header shows an `Archived` badge without duplicate restore/delete buttons or rename controls, and the bottom area shows a bar stating the item is archived with `Restore chat` / `Restore session` (primary) and `Delete` (danger) actions.
- [X] FRQ.06: Archiving an idle (non-running) item or an all-idle project executes immediately without a confirmation dialog and displays a non-blocking toast with an `Undo` action centered just below the top bar, clear of the sidebar footer, composer, and Activity panel. Clicking `Undo` restores the exact archived item or batch.
- [X] FRQ.07: Permanently deleting an idle individual item is available from both the active list and the Archive, and requires confirmation via a compact inline `Popconfirm` anchored to the triggering row, header, or archived-bar control (except when the item is the last chat on a present managed worktree, which uses a `Modal` to offer optional managed-worktree removal from disk; see `web-workbench-worktrees/prd.md`).
- [X] FRQ.08: Archiving or permanently deleting an item or project that has active managed execution or active Subfleet subagents requires confirmation via a `Modal` dialog that names the target, warns that active managed chats and active Subfleet subagents will be stopped first, and offers `Stop & Archive` or `Stop & Delete`. When external sessions with active subagents are included, the dialog explicitly notes that external CLI processes are not closed by Subfleet.
- [X] FRQ.09: Every archive confirmation and every database-only delete confirmation explicitly states that repository files and local changes on disk will not be affected; when the operator opts into removing a chat's managed worktree from disk, the confirmation updates to state that the worktree directory (and optional merged local branch) will be removed permanently.
- [X] FRQ.10: When the currently selected item is archived or deleted (including via a project-level action or `Empty archive`), selection moves to the nearest neighboring visible item in the same project group first, falling back to the nearest visible item in another group or the empty selection state if none remain.
- [X] FRQ.11: When the main active-list search (`Search chats`) is non-empty and one or more archived items match the query, the sidebar displays a compact link (for example, `2 matches in Archive`) below the active list results (including when active results are empty); activating it switches to Archive mode with the same search query preserved.
- [X] FRQ.12: Archive mode provides a pinned `Empty archive` danger control in the sidebar footer whenever the Archive is non-empty; activating it opens a `Modal` showing the total archived item count, stating that active chats and repository files are unaffected, and permanently deleting all archived items on confirmation.
- [X] FRQ.13: When an archived external session receives new hook or MCP activity, Subfleet automatically unarchives it back into the active workspace list so live work is not hidden in Archive.
- [X] FRQ.14: In `Project` grouping (both Active and Archive modes, including collapsed groups and `Unknown project`), each project group header exposes a fixed-slot `⋯` menu button at the trailing edge alongside `+` (when a project path exists) without shifting or obscuring collapsed/truncated activity indicators.
  - In Active mode, the project `⋯` menu contains `Archive project` (archives all active items of that `project_key` regardless of current sidebar search, filters, or pagination) and `Delete project permanently` (always opens a `Modal` showing the total count and active/archived breakdown, and deletes all items of that `project_key` across both active and Archive).
  - In Archive mode, the project `⋯` menu contains `Restore project` (restores all archived items of that `project_key`) and `Delete archived` (opens a `Modal` confirming permanent deletion of only the archived items of that `project_key`, explicitly stating active items in the project are unaffected).
- [X] FRQ.15: Restoring an item or project from Archive (via row `⋯ -> Restore`, archived bottom bar `Restore chat`/`Restore session`, or project `⋯ -> Restore project`) exits Archive mode back to the active workspace list, expands the target project if collapsed, selects/activates the restored item (or the currently inspected item / first restored item for a project restore), and when the activated item is a managed chat, moves keyboard focus directly into the message composer input so the operator can type immediately.
- [X] FRQ.16: Archived items are excluded from the active Web Workbench task list, active task outcome counts, and default `sfw` (`GET /api/v1/sessions`, `GET /api/v1/workflow-runs`) and `/api/v1/projects` monitoring views, while remaining inspectable by direct task/session detail routes when opened from Archive. Permanently deleted items and their descendant subagents, workflow runs, activity, operations, and uploaded image blobs are removed from SQLite storage and disappear from all views.
- [X] FRQ.17: Archiving or permanently deleting an item or project also clears or cancels associated Subfleet-managed execution state: retained/running managed handles and delegated subagent runtimes are stopped and released before archiving or deletion commits, and permanent deletion rejects stale external tokens and prevents deleted records from reappearing via cached live faults, pending operations, or open streams.

### Non-Functional Requirements
- [X] NRQ.01: Row and project-header action controls must preserve spatial stability (no text jump, indicator shift, or timestamp/icon collision across hover, focus, or live updates).
- [X] NRQ.02: Menus, `Popconfirm`, and `Modal` dialogs must be dismissible via `Escape` and outside click (for popovers/menus), and actions must remain accessible via keyboard focus and on touch devices without hover.
- [X] NRQ.03: Archiving, restoring, and permanent deletion must persist across daemon restarts and synchronize live across open browser tabs.

## Justification of Requirements
- `FRQ.01`, `FRQ.02`, `FRQ.05`, `FRQ.06`, `FRQ.11`, `FRQ.15` close `PRM.01` / `PRB.02` by separating completed work into a reversible read-only Archive with zero-friction cleanup, instant undo, discoverable search hints, and immediate activation upon restore.
- `FRQ.03`, `FRQ.04`, `FRQ.07`, `FRQ.09`, `FRQ.10`, `FRQ.12` close `PRB.01` by enabling direct cleanup of empty, failed, or archived entries from the sidebar, header, or Archive footer while protecting against accidental loss and reassuring operators about repository files.
- `FRQ.08`, `FRQ.13`, `FRQ.16`, `FRQ.17` close `PRB.03` by providing truthful stop-and-archive and stop-and-delete flows for active Subfleet execution, keeping live external activity visible, and maintaining consistent visibility across monitoring surfaces.
- `FRQ.14` closes `PRB.04` by adding project-level archive, restore, and permanent deletion operating on full backend project membership.
- `NRQ.01`–`NRQ.03` preserve Web Workbench's desktop-workspace ergonomics, collapsed-project indicator alignment, keyboard/touch accessibility, and multi-tab durability.

## Critical Scenarios
- SCN.01: Idle item archive and Undo (`FRQ.01`, `FRQ.03`, `FRQ.06`, `FRQ.10`).
  - Precondition: Operator has project `ideas` with idle managed chats `hi` (selected) and `New chat`; the archive is empty, so the `Archive` footer is hidden.
  - Trigger: Operator hovers `hi`, opens `⋯`, and clicks `Archive`.
  - Expected: `hi` disappears immediately from the active list, the `Archive` footer appears with a count of 1, and selection moves to `New chat` in `ideas`. A toast `Archived "hi"` with `Undo` appears centered just below the top bar. Clicking `Undo` restores `hi` to `ideas` and hides the footer again.
- SCN.02: Browse, inspect, and restore from Archive activates item (`FRQ.02`, `FRQ.05`, `FRQ.15`).
  - Precondition: Archive contains an archived managed chat `Prototype CLI flags for export`.
  - Trigger: Operator clicks `Archive` in the sidebar footer, selects the archived chat, reads its transcript, and clicks `Restore chat` in the bottom bar (or `Restore` in the row `⋯` menu).
  - Expected: While archived, the transcript is read-only with an `Archived` header badge and bottom `Restore chat` / `Delete` bar. Clicking restore exits Archive mode back to the active workspace list, expands `ideas` if collapsed, selects the restored chat, shows its active composer, and places the text cursor directly inside the composer input ready for typing.
- SCN.03: Idle permanent delete from active list and from Archive (`FRQ.01`, `FRQ.03`, `FRQ.04`, `FRQ.07`, `FRQ.09`, `FRQ.16`).
  - Precondition: An idle chat exists in the active list (or in Archive).
  - Trigger: Operator selects `Delete permanently` from the row `⋯` menu (or header `⋯` menu / archived bottom bar).
  - Expected: A `Popconfirm` opens anchored near the trigger stating that Subfleet history will be removed permanently and repository files will not be affected. Confirming permanently removes the item and its related Subfleet records from SQLite and all views; canceling leaves it unchanged.
- SCN.04: Archive or delete an active managed chat or external session with running subagents (`FRQ.01`, `FRQ.08`, `FRQ.09`, `FRQ.17`).
  - Precondition: Managed chat `Implement archive API` is working with 1 active subagent, and external session `Investigate session cleanup` has 1 active subagent.
  - Trigger: Operator chooses `Archive` or `Delete permanently` on either item.
  - Expected: A `Modal` opens naming the target, warning that active Subfleet work will be stopped first (and for the external session, noting that the external CLI process will not be closed), and reassuring that repository files will not be affected. Confirming stops the managed chat and/or active Subfleet subagents and completes the archive or permanent delete.
- SCN.05: External session controls and auto-unarchive (`FRQ.03`, `FRQ.04`, `FRQ.13`).
  - Precondition: An external session is shown in the active list, then archived by the operator while the external CLI remains open.
  - Trigger: Operator inspects its menus (active and archived), then the external CLI sends a new MCP tool call or hook restore using the same orchestrator token.
  - Expected: Active external session omits `Rename`, `Stop`, and composer. When new MCP/hook activity arrives for the archived external session, Subfleet automatically clears its archived state so it reappears in the active workspace list via live SSE sync.
- SCN.06: Idle project archive with Undo and active project stop-and-archive (`FRQ.01`, `FRQ.06`, `FRQ.08`, `FRQ.10`, `FRQ.14`).
  - Precondition: Project `ideas` has 3 idle active chats (even if `Hide external` or search filters hide some); project `subfleet-go` has 1 running managed chat and 1 external session with an active subagent.
  - Trigger: Operator clicks project `⋯ -> Archive project` on `ideas`, then clicks `Undo`; then clicks project `⋯ -> Archive project` on `subfleet-go`.
  - Expected: `ideas` archives all 3 active items immediately with an `Undo` toast that restores all 3 items. `subfleet-go` opens a `Modal` showing total active items, running chat/subagent counts, and external-CLI note; confirming stops active Subfleet work and archives all active items in `subfleet-go`.
- SCN.07: Whole-project permanent delete from Active mode vs Archive mode (`FRQ.01`, `FRQ.08`, `FRQ.09`, `FRQ.14`, `FRQ.16`).
  - Precondition: Project `ideas` has 3 active items and 1 archived item.
  - Trigger: Operator clicks project `⋯ -> Delete project permanently` in Active mode; separately in Archive mode, operator clicks project `⋯ -> Delete archived` on a project that also has active items.
  - Expected: In Active mode, the `Modal` shows `4 total items (3 active, 1 archived)` and confirming permanently deletes all 4 so the project disappears completely from both Active and Archive. In Archive mode, the `Modal` shows only the archived count, notes active items are unaffected, and confirming deletes only the archived items.
- SCN.08: Restore project from Archive (`FRQ.14`, `FRQ.15`).
  - Precondition: Archive contains archived items under project `ideas`.
  - Trigger: Operator clicks project `⋯ -> Restore project` in Archive mode.
  - Expected: All archived items of `ideas` are restored, the UI switches to the active workspace list with `ideas` expanded, and selects the previously viewed or first restored item in `ideas`.
- SCN.09: Active-list search hint for Archive matches (`FRQ.11`).
  - Precondition: Active list has no matches for `audit`, while Archive contains `Audit TypeSpec error codes`.
  - Trigger: Operator types `audit` into `Search chats`, then clicks `1 match in Archive`.
  - Expected: Below the active search results, `1 match in Archive` appears; clicking it switches the sidebar to Archive mode with `audit` prefilled and showing the matching archived item.
- SCN.10: Empty archive (`FRQ.02`, `FRQ.12`).
  - Precondition: Archive contains 2 archived items and Active list contains 5 active items.
  - Trigger: Operator opens Archive mode and clicks `Empty archive` in the sidebar footer, then confirms in `Modal`.
  - Expected: `Modal` confirms removing all 2 archived items without affecting active chats or repository files. On confirm, Archive becomes empty (`Archive is empty`), the `Empty archive` footer control disappears, and the 5 active items remain intact. `Back to chats` returns to Active mode without an `Archive` footer.
- SCN.11: Collapsed project header indicators with project menu (`FRQ.14`, `NRQ.01`).
  - Precondition: Project `agent-rules-improvement` is collapsed and contains a failed chat and an unread completed item.
  - Trigger: Operator views, hovers, and opens `⋯` on the collapsed project header.
  - Expected: Compact activity badges remain aligned and legible next to `+` and `⋯` with zero layout shift on hover or menu open.
- `NRQ.02`–`NRQ.03`: verified via UI/keyboard/Playwright visual checks and end-to-end persistence and multi-tab SSE synchronization tests.

## Open Questions
No open questions.

## Technical Supplement
- Conceptual UI mockup demonstrating the approved layout, project header `⋯` alongside `+` and collapsed activity indicators, row `⋯` menus, Archive footer mode, `Empty archive`, `Q7` Archive match hint, read-only archived view, `Popconfirm`, `Modal`, and `Undo` toast: [mockup.html](mockup.html).
- Concrete implementation is expected to use Ant Design primitives (`Dropdown`, `Popconfirm`, `Modal`, notification/message) and Operator API endpoints defined in TypeSpec (`api/operator/main.tsp`).

## References
- [Problem Statement](problem.md)
- [Feature Glossary](terms.md)
- [Conceptual Mockup](mockup.html)
- [Subfleet Roadmap](../../../roadmap.md) (`RM15`)
