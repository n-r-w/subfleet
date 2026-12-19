# Idea: Web Workbench Chat Archiving and Deletion

## Definitions
See [terms.md](terms.md), the [Web Workbench glossary](../web-workbench/terms.md), and the [Subfleet glossary](../../../terms.md).

## Context and Problem
See [problem.md](problem.md).

## Goal
Give operators fast, safe cleanup of the Web Workbench sidebar by separating reversible archiving (into a dedicated read-only Archive space) from irreversible permanent deletion, across both managed chats and external sessions.

## Affected Scenarios
- Archiving an idle managed chat or external session from the sidebar or chat header.
- Undoing a recent archive action immediately.
- Browsing, searching, reading, restoring, and permanently deleting items in the Archive space.
- Permanently deleting an idle item directly from the active list or from the Archive.
- Archiving or permanently deleting a running chat or external session that has active work or active subagents.
- Navigating cleanly after archiving or deleting the currently open item.

## Scope and Non-Scope

### In scope
- Archiving, restoring, and permanently deleting both managed chats and external sessions.
- Dedicated Archive mode in the left sidebar entered from a pinned footer control.
- Read-only viewing of archived items in the main pane with bottom-bar restore and delete actions.
- Confirmation flows differentiating idle items from running items with active work or subagents.
- Consistent action triggers in sidebar rows and the active chat header.

### Out of scope
- Deleting or reverting repository files, Git commits, or worktree changes on disk.
- Multi-select bulk archive or bulk delete operations.
- Automatic time-based archiving or retention policies.
- Deleting individual messages or subagent branches independently of their top-level chat/session.

## Requirements

### Functional Requirements
- [X] FRQ.01: Both managed chats and external sessions can be archived, restored from Archive, and permanently deleted.
- [X] FRQ.02: The left sidebar provides a pinned `Archive` entry in its footer showing the archived item count. Activating it switches the left sidebar into Archive mode with a `Back to chats` control, search, and grouping over archived items only.
- [X] FRQ.03: Hovering or focusing a row in the left sidebar replaces the timestamp in-place (without shifting row layout) with a single `⋯` menu button.
  - In the active workspace list, the row `⋯` menu contains `Rename` (for managed chats only), `Archive`, a separator, and `Delete permanently`.
  - In Archive mode, the row `⋯` menu contains `Restore`, a separator, and `Delete permanently`.
- [X] FRQ.04: The header of an open non-archived chat or external session provides a `⋯` menu button on the right (visually separated from `Stop`) containing `Archive` and `Delete permanently`, omitting `Rename` because inline rename already sits next to the title.
- [X] FRQ.05: Opening an archived item displays its full history in read-only mode: the header shows an `Archived` badge without duplicate restore/delete buttons, and the bottom composer area is replaced by a bar stating the item is archived with `Restore chat` (primary) and `Delete` (danger) actions.
- [X] FRQ.06: Archiving an idle (non-running) item executes immediately without a confirmation dialog and displays a non-blocking toast with an `Undo` action positioned in the main pane so it does not obstruct the sidebar `Archive` footer button.
- [X] FRQ.07: Permanently deleting an idle item is available from both the active list and the Archive, and requires confirmation via a compact inline `Popconfirm` anchored to the triggering row or header control.
- [X] FRQ.08: Archiving or permanently deleting an item that is currently running or has active subagents requires confirmation via a `Modal` dialog that names the target item, warns that active work and active subagents will be stopped first, and offers `Stop & Archive` or `Stop & Delete`.
- [X] FRQ.09: Every delete and active-archive confirmation explicitly states that repository files and local changes on disk will not be affected.
- [X] FRQ.10: When the currently selected item is archived, restored (while viewing Archive), or deleted, selection moves to a neighboring item in the same project group first, falling back to the next visible item in another group or the empty selection state if none remain.
- [ ] FRQ.11: Whether the main active-list search (`Search chats`) searches active items only or also surfaces a hint/link to matches in Archive (see `QST.01`).
- [ ] FRQ.12: Whether Archive mode includes a bulk `Empty archive` action (see `QST.02`).
- [ ] FRQ.13: Exact behavior when an external orchestrator receives new activity after its external session was archived (for example, auto-unarchiving vs remaining in Archive; see `QST.03`).

### Non-Functional Requirements
- [X] NRQ.01: Row action reveal on hover/focus must preserve spatial stability (no text jump or timestamp/icon collision).
- [X] NRQ.02: Menus, `Popconfirm`, and `Modal` dialogs must be dismissible via `Escape` and outside click (for popovers/menus), and actions must remain accessible via keyboard focus and on touch devices without hover (at minimum through the open item's header/footer controls).
- [X] NRQ.03: Archiving, restoring, and permanent deletion must persist across daemon restarts and synchronize live across open browser tabs.

## Justification of Requirements
- `FRQ.01`, `FRQ.02`, `FRQ.05`, `FRQ.06` close `PRM.01` / `PRB.02` by separating completed work into a reversible read-only Archive with zero-friction cleanup and instant undo.
- `FRQ.03`, `FRQ.04`, `FRQ.07`, `FRQ.09`, `FRQ.10` close `PRB.01` by enabling direct cleanup of empty or failed entries from either the sidebar or the open chat header while protecting against accidental loss and reassuring operators about repository files.
- `FRQ.08` closes `PRB.03` by providing a single confirmed stop-and-archive or stop-and-delete path for active work.
- `NRQ.01`–`NRQ.03` preserve Web Workbench's desktop-workspace ergonomics, keyboard/touch accessibility, and multi-tab durability.

## Critical Scenarios
- SCN.01: Idle archive and Undo (`FRQ.01`, `FRQ.03`, `FRQ.06`, `FRQ.10`).
  - Precondition: Operator has project `ideas` with idle managed chats `hi` (selected) and `New chat`.
  - Trigger: Operator hovers `hi`, opens `⋯`, and clicks `Archive`.
  - Expected: `hi` disappears immediately from the active list, `Archive` footer count increments by 1, selection moves to `New chat` in `ideas`, and a toast `Archived "hi"` with `Undo` appears in the main pane without covering the sidebar footer. Clicking `Undo` restores `hi` to `ideas`.
- SCN.02: Browse, inspect, and restore from Archive (`FRQ.02`, `FRQ.05`).
  - Precondition: Archive contains at least one archived chat.
  - Trigger: Operator clicks `Archive` in the sidebar footer, selects an archived chat, reads its transcript, and clicks `Restore chat` in the bottom bar.
  - Expected: Sidebar switches to Archive mode (`← Back to chats`); selecting the chat opens a read-only transcript with an `Archived` header badge and bottom `Restore chat` / `Delete` bar; clicking `Restore chat` moves it back to the active workspace list and re-enables the composer.
- SCN.03: Idle permanent delete from active list and from Archive (`FRQ.01`, `FRQ.03`, `FRQ.04`, `FRQ.07`, `FRQ.09`).
  - Precondition: An idle chat exists in the active list (or in Archive).
  - Trigger: Operator selects `Delete permanently` from the row `⋯` menu (or header `⋯` menu / archived bottom bar).
  - Expected: A `Popconfirm` opens anchored near the trigger stating that Subfleet history will be removed permanently and repository files will not be affected. Confirming permanently removes the item; canceling leaves it unchanged.
- SCN.04: Archive or delete an active session with running subagents (`FRQ.01`, `FRQ.08`, `FRQ.09`).
  - Precondition: External session `Investigate how Subfleet han...` is running with `1 active` subagent.
  - Trigger: Operator chooses `Archive` or `Delete permanently` from its `⋯` menu.
  - Expected: A `Modal` opens naming the session, warning that active work and 1 active subagent will be stopped first, and reassuring that repository files will not be affected. Confirming stops the session tree and completes the archive or permanent delete.
- SCN.05: External session rename omission (`FRQ.03`, `FRQ.04`).
  - Precondition: An external session is shown in the active list.
  - Trigger: Operator opens the row `⋯` menu or header `⋯` menu.
  - Expected: `Rename` is omitted; `Archive` and `Delete permanently` are available.
- `FRQ.11`, `FRQ.12`, `FRQ.13`: no scenario yet; pending resolution of `QST.01`–`QST.03`.
- `NRQ.01`–`NRQ.03`: verified during visual/UI review and integration testing of state persistence and SSE synchronization.

## Open Questions

### QST.01: Should active-list search hint at matches in Archive?
- Purpose: Decide whether `Search chats` in the active list stays strictly scoped to active items or shows a subtle link (for example, `2 matches in Archive`) when archived items match the query.
- Impact: LOW — Search inside Archive mode already works independently; a cross-search hint is an ergonomic convenience.
- Expected answer: Either "active-only search" or "show a non-intrusive Archive matches link".
- Status: Not yet decided.

### QST.02: Should Archive mode provide an `Empty archive` action?
- Purpose: Determine whether operators need a one-step way to permanently delete all archived items at once (with modal confirmation) or whether per-item deletion is sufficient.
- Impact: LOW — Per-item deletion satisfies core cleanup; bulk clear can be added without changing the model.
- Expected answer: Yes (with modal confirmation showing item count) or No (per-item only).
- Status: Not yet decided.

### QST.03: How should an archived external session react if new external activity arrives?
- Purpose: Define whether a newly arriving hook/MCP event for an already-archived external session automatically unarchives it back into the active list or keeps it archived.
- Impact: MEDIUM — Affects backend persistence and live SSE visibility for external orchestrators that resume after being archived.
- Expected answer: Auto-unarchive on new activity (recommended so live work is never hidden) or keep archived.
- Status: Not yet decided.

## Technical Supplement
- Conceptual UI mockup demonstrating the agreed layout, row `⋯` menus, Archive footer mode, read-only archived view, `Popconfirm`, `Modal`, and `Undo` toast: [mockup.html](mockup.html).
- Concrete implementation is expected to use Ant Design primitives (`Dropdown`, `Popconfirm`, `Modal`, notification/message) and Operator API endpoints defined in TypeSpec (`api/operator/main.tsp`).

## References
- [Problem Statement](problem.md)
- [Feature Glossary](terms.md)
- [Conceptual Mockup](mockup.html)
- [Subfleet Roadmap](../../../roadmap.md) (`RM15`)
