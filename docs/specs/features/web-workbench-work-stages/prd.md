# Idea: Web Workbench Chat Work Stages and 2D Workspace Board

> **Status:** Preliminary requirements draft and conceptual UI mockup. Requirements remain `[ ]` pending final review before technical design and implementation.

## Definitions

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

## Context and Problem

See [problem.md](problem.md) for the observed problem (`PRM.01`, `PRB.01`-`PRB.03`), evidence, and boundaries.

## Goal

1. Let operators track where every chat or external session stands in their personal workflow using optional, customizable work stages without conflating them with agent execution status, MCP workflow stages, or Archive.
2. Preserve project-first organization in the **Chats** sidebar without adding nested status sub-trees or crowding the sidebar header, while keeping parked (`Waiting` / `On hold`) tasks from pushing active work out of view.
3. Provide a temporary, full-width two-dimensional **Workspace board** overlay (projects × stage categories) that opens on demand over the workspace and dismisses cleanly back to the active chat, staying bounded and usable whether an operator uses the 4 built-in stages or 15+ custom stages across many projects.

## Affected Scenarios

- Creating a new quick ad-hoc chat without assigning a stage and optionally triaging it later.
- Assigning or changing a chat's work stage in one click from the open chat header, from a sidebar card menu, or directly from a card on the Workspace board.
- Scanning daily work in the **Chats** sidebar with waiting and on-hold chats folded into a single collapsible row at the bottom of each project.
- Filtering the **Chats** sidebar by one or more stages (or a whole category) while keeping results grouped by project.
- Reviewing all active projects and stages at once on the **Workspace board** (or focusing on a single project's Kanban board) and dragging chats horizontally within their project row to change stages.
- Managing custom work stages (adding, renaming, reordering, changing category, or deleting) directly in Web Workbench.
- Archiving and later restoring a chat while preserving its work stage.

## Scope and Non-Scope

### In Scope

- Four fixed stage categories (`Research`, `Active`, `Waiting`, `On hold`) with a consistent icon/color vocabulary, ordering priority, and sidebar parked behavior (`Waiting` and `On hold` treated as parked).
- Global, operator-managed list of custom work stages stored durably by the daemon (seeded with 4 default stages, one per category: `Research`, `In progress`, `Waiting review`, `On hold`) and edited through a **Manage stages** dialog opened from the **Workspace board** header.
- Optional `stage` assignment on both managed chats and external sessions (newly created chats start unstaged).
- Clean two-row **Chats** sidebar header unchanged in structure (search + new chat; ordering + filter drawer toggle; no inline stage filter pill strip and no board toggle inside the sidebar):
  - Project ordering supporting stage-aware order (`Project · by stage` alongside `Project · recent`, `Recent first`, and `Activity`).
  - Scalable searchable multi-select **Stages** filter inside the collapsible **Filters** drawer (including one-click category select/clear).
  - Optional per-project collapsible `Waiting & on hold` row at the bottom of each project group (enabled by default, toggleable in **Filters**, automatically bypassed when searching text or explicitly filtering by stage).
- Temporary full-width **Workspace board** overlay opened from a dedicated `26×26px` ghost icon button on the right side of the top bar (placed in its own group separated by a vertical divider to the left of `Reload config`, keeping left-side branding non-interactive and far-right docked-pane toggles distinct):
  - Covers the full workspace width below the top bar (without duplicating the left sidebar beside the board) while preserving the underlying open chat and docked panes.
  - Dismisses cleanly via top-right `×` Close, `Escape`, re-clicking the board icon, or clicking any chat card (which navigates to that chat without adding a `←` Back button to the chat header).
  - Includes a board-scoped search input, toggleable `Unstaged <N>` leftmost column inside the same project swimlanes, searchable project scope selector (`All projects ▾`) plus quiet per-swimlane `Focus project →` action, and the single **Manage stages** header button.
  - Zero-layout-shift horizontal drag-and-drop within each task's project row: immediate stage assignment when the target category has 1 stage; compact category-scoped mini-picker right at the drop point when the target category has 2+ stages (`Enter` selects first, `Esc` cancels); dropping on `Unstaged` clears the stage.
  - Directly clickable stage badge on every board card (including `Set stage` on unstaged cards) for one-click stage changes without dragging.
- Preserving stage assignment across Archive and Restore (archived tasks remain excluded from the active board and active sidebar).
- Live synchronization of stage catalog and task stage updates across connected Web Workbench tabs.
- Interactive conceptual mockup ([mockup.html](mockup.html)) illustrating the new stage flows, information hierarchy, and scaling behavior (conceptual reference only; surrounding Web Workbench chrome and controls follow the live codebase and UI guidelines rather than reproducing mockup chrome verbatim).

### Out of Scope

- A separate `Table` overview layout duplicating the sidebar and board.
- Per-project custom stage lists (stages are global per Subfleet instance).
- Configuring stages in `config.yaml` (management happens in Web Workbench UI and durable storage).
- Automatic stage changes from MCP workflows, agent prompts, or external Git/tracker integrations.
- Multiple simultaneous stages or free-form multi-tags on a single task.
- Changes to `subfleet watch` TUI or MCP tool schemas.

## Requirements

### Functional Requirements

- [ ] **FRQ.01 (Stage categories and custom stage catalog):**
  - Subfleet defines four fixed stage categories in fixed semantic order: `Research`, `Active`, `Waiting`, and `On hold`. Each category has one dedicated compact geometric icon and color role visually distinct from execution state badges, unread dots, MCP workflow badges, and active subagent counters.
  - The daemon maintains a global catalog of custom work stages with stable identifiers, display names, category membership, and display order within each category.
  - Fresh installations are seeded with four default stages (one per category: `Research`, `In progress`, `Waiting review`, `On hold`).
  - Operators can create, rename, reorder within a category, move between categories, and delete stages through a **Manage stages** dialog opened from its single entry point in the **Workspace board** header (without duplicating stage-management buttons in the global top bar or stage picker popovers).
  - Renaming or recategorizing a stage immediately reflects on all assigned tasks without breaking references. Deleting a stage warns when tasks use it and clears (or reassigns, per `QST.02`) affected tasks cleanly without leaving dangling references.
- [ ] **FRQ.02 (Optional task stage assignment and lifecycle interaction):**
  - Every managed chat and external session has an optional work stage, defaulting to unstaged (`none`) on creation.
  - Operators can assign, change, or clear a task's stage via a bounded searchable **Stage picker** from:
    1. the open chat header (`TaskHeader`),
    2. a plain `Set stage` action entry inside the existing sidebar card overflow menu (`⋯`, aligned flush-left on the same text axis as `Rename`, `Archive`, and `Delete permanently` without a leading colored icon),
    3. the clickable stage trigger on any card on the Workspace board.
  - Changing a task's work stage does not alter its runtime execution state, active MCP workflow, unread marker, or activity timestamp ordering when sorted by recency.
  - Archiving a task preserves its stored stage; restoring it from Archive restores that stage. Archived tasks do not appear on the active Workspace board.
- [ ] **FRQ.03 (Project-first Chats sidebar with scalable filtering and parked folding):**
  - The **Chats** sidebar keeps projects as the sole grouping level and preserves its existing two-row header (`Search chats` + new chat; ordering + filter drawer toggle with active count badge), without adding inline stage filter pills or board triggers to the sidebar.
  - Project grouping supports ordering tasks inside each project by work stage (`Active` first, then `Research`, then unstaged, then `Waiting`, then `On hold`, breaking ties by latest activity) as well as pure recency order.
  - Inside the collapsible **Filters** drawer, a bounded searchable multi-select **Stages** control allows filtering by any combination of specific stages, whole categories (select/clear all in category), or `No stage`, while preserving project headers on matching results.
  - A **Filters** option (`Fold waiting & on hold inside projects`, enabled by default) collapses tasks in `Waiting` and `On hold` categories into one expandable summary row at the bottom of each project group (showing compact per-category counts) so parked work does not consume visible active slots. When text search or an explicit stage filter is active, matching parked tasks render directly expanded.
  - Each sidebar card renders at most one compact stage chip aligned in its metadata row alongside any active MCP workflow badge without shifting vertical card height when execution state or subagent counts change.
- [ ] **FRQ.04 (Temporary full-width Workspace board overlay with inline Unstaged column):**
  - Operators open the **Workspace board** from a single `26×26px` ghost icon button on the right side of `TopBar`, separated by a vertical divider to the left of the daemon utility group (`[Board] | [Reload] [Settings] [Theme] | [Chats] [Activity]`), keeping the board reachable even when the **Chats** sidebar is collapsed.
  - Opening the Workspace board displays a temporary full-width overlay below `TopBar` (covering the sidebar, center pane, and right inspector so projects are not duplicated beside the board and full viewport width is available) while preserving the underlying open chat and docked panel state.
  - The board header contains a board-scoped search input, a toggleable `Unstaged <N>` control (shown with calm neutral active styling when unstaged tasks exist in scope), a searchable project scope selector (`All projects ▾`), the single **Manage stages** icon button, a vertical divider, and a top-right `×` Close ghost button.
  - In all-projects mode, the board renders collapsible **Project swimlanes** as rows (with a muted `Focus project →` action brightening only on hover/focus) and the four **Stage categories** as columns. In single-project mode, it renders full-height columns for that project.
  - When `Unstaged` is toggled on, an inline leftmost `Unstaged` column renders **inside the same project swimlanes** (or Kanban columns), keeping every unstaged task anchored to its own project row.
  - Dismissing the board via `×` Close, `Escape` (when no nested popover or dialog is open), or re-clicking the top-bar board button returns immediately to the underlying view without losing chat selection. Clicking a board card dismisses the overlay and navigates directly to that task (without adding a `←` Back button to `TaskHeader`).
- [ ] **FRQ.05 (Adaptive zero-jump drag-and-drop on the Workspace board):**
  - Dragging a board card highlights only valid drop columns inside that task's own project row without inserting expanding sub-zones or causing any layout shift.
  - Dropping a card onto `Unstaged` clears its work stage immediately.
  - Dropping a card onto a category column containing exactly one stage assigns that stage immediately with no extra dialog.
  - Dropping a card onto a category column containing two or more stages opens a compact, category-scoped stage picker directly at the drop position (with instant search when the category has many stages; `Enter` selects the first match, `Esc` cancels without moving the card).
- [ ] **FRQ.06 (Real-time synchronization):**
  - Creating, editing, reordering, or deleting stages, as well as changing a task's stage, synchronizes live across open Web Workbench tabs without manual page reload.

### Non-Functional Requirements

- [ ] **NRQ.01 (Scale resilience):**
  - All stage selection, stage filtering, and project scope controls MUST use bounded heights and instant search so UI ergonomics remain intact with 20+ custom stages and 20+ projects.
  - The Workspace board MUST remain horizontally bounded to the 4 stage categories (+ optional `Unstaged` column) regardless of how many custom stages an operator defines.
- [ ] **NRQ.02 (Visual discipline, quiet chrome, and non-regression against live UI):**
  - All new headers, ghost icon buttons, back navigation, card metadata spacing, and stage icons MUST follow [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) and [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md), avoiding visual collision with execution state icons, unread dots, workflow badges, or subagent counters.
  - [mockup.html](mockup.html) illustrates the **concept and interaction flows** of work stages and the Workspace board only; it may not reflect every detail or subsequent evolution of the existing Web Workbench interface. Implementation MUST preserve the current live Web Workbench layout, chrome, and existing features and adapt the new controls to the live interface rather than altering unrelated existing UI to match the mockup.
  - Redundant labels MUST be omitted where already expressed by context (for example, when a single-stage category's stage name matches its board column name, cards avoid repeating identical static text while keeping the stage editable).
- [ ] **NRQ.03 (API contract and test coverage):**
  - All new or modified daemon HTTP endpoints and SSE event payloads MUST be defined in TypeSpec and generated with the project's OpenAPI code generation pipeline.
  - Stage catalog CRUD, task stage persistence, filtering/ordering, archive preservation, and real-time sync MUST be verified with unit, integration, and end-to-end tests.

## Justification of Requirements

- `FRQ.01` and `FRQ.02` resolve `PRM.01 / PRB.01` by giving operators an explicit, independent work-stage model across managed chats and external sessions while supporting both minimal (4-stage) and detailed (15+ stage) workflows (`PRB.03`).
- `FRQ.03` resolves `PRM.01 / PRB.01`, `PRB.02`, and `PRB.03` in the sidebar by preserving project grouping, preventing parked chats from crowding active work, and replacing unscalable filter pills with a searchable multi-select inside **Filters**.
- `FRQ.04` and `FRQ.05` resolve `PRM.01 / PRB.02` and `PRB.03` by giving the two-dimensional Project × Stage problem a bounded 2D workspace with project-aligned `Unstaged` triage and zero-jump adaptive drag-and-drop.
- `FRQ.06`, `NRQ.01`, `NRQ.02`, and `NRQ.03` ensure consistent multi-tab behavior, scale safety, and adherence to Subfleet's UI and contract standards.
- A separate `Table` view mode was intentionally omitted because the 4-category Workspace board plus the project-grouped sidebar already cover both 2D triage and compact vertical scanning without duplicating interface surfaces.

## Critical Scenarios

- **SCN.01 (Default 4-stage zero-friction flow):** On a fresh Subfleet instance with the 4 seeded stages, an operator opens the Workspace board, drags an unstaged chat horizontally from `Unstaged` to `Active` within its project row, and sees the chat immediately assigned `In progress` with no intermediate popup.
- **SCN.02 (Custom 13+ stage adaptive drag-and-drop):** An operator configures 13 custom stages across the 4 categories (`Waiting PR review`, `Waiting QA`, `Waiting colleague`, `Waiting deploy` under `Waiting`). Dragging a chat horizontally within `subfleet-go` onto `Waiting` causes no layout shift; on drop, a compact popover lists only the 4 `Waiting` stages at the drop cursor, and picking `Waiting PR review` moves the card immediately.
- **SCN.03 (One-click stage update from chat header and board card):** While inside an active chat after opening a pull request, the operator clicks the stage button in the chat header, searches `PR`, selects `Waiting PR review`, and the sidebar immediately folds that chat into `subfleet-go`'s `Waiting & on hold` row. Clicking `Waiting PR review` directly on a board card opens the same searchable stage picker without opening the chat.
- **SCN.04 (Sidebar parked folding vs. explicit filter):** With `Fold waiting & on hold inside projects` enabled, `subfleet-go` displays active and unstaged chats at the top and folds 4 parked chats into one collapsible `Waiting & on hold` row at the bottom. Opening **Filters** and selecting the entire `Waiting` category immediately shows only matching `Waiting` chats expanded under each project's header.
- **SCN.05 (Inline Unstaged triage across many projects):** With 10+ projects, an unstaged chat belonging to `infra-k8s` appears in `infra-k8s`'s own swimlane row inside the leftmost `Unstaged` column, allowing horizontal triage into `Research` or `Active` without dragging vertically across projects. Toggling `Unstaged` off in the board header collapses that column to give the 4 category columns full width.
- **SCN.06 (Manage stages lifecycle and deletion safety):** The operator opens **Manage stages**, adds `Waiting QA` under `Waiting`, renames `Waiting PR review` to `PR review` (immediately updating assigned chats), and deletes `Blocked` (confirming how affected chats are handled so no broken stage reference remains).
- **SCN.07 (Archive and restore preserves stage):** Archiving a chat marked `Waiting PR review` removes it from the active sidebar and Workspace board; restoring it from Archive returns it with `Waiting PR review` intact.
- **SCN.08 (Temporary overlay lifecycle preserving active workspace):** While inspecting an active chat with docked `Chats` and `Activity` panels open, the operator clicks the `26×26px` board icon in `TopBar` (left of `Reload`). The Workspace board opens full-width below `TopBar` without duplicating the left sidebar; pressing `Escape` or clicking `×` closes the overlay and restores the exact open chat and docked panes untouched. Clicking a different card on the board closes the overlay and opens that chat with a clean `TaskHeader` (no `←` Back arrow).

## Open Questions

### QST.01: Default center view when no chat is selected
- Should landing on Web Workbench with no chat selected open the **Workspace board** directly instead of the empty `"Choose a chat to inspect its activity"` placeholder, or should the board open only via explicit navigation?
- Impact: LOW. Affects only initial route behavior when no task ID is in the URL; both options use the same board component.
- Expected answer: Confirm whether `/` defaults to the Workspace board or keeps the empty placeholder with an explicit `/board` route.
- What has been done: Inspected `web/src/components/MonitorShell.tsx`, which currently renders an `Empty` state when `!id`.

### QST.02: Handling assigned tasks when deleting a custom stage
- When an operator deletes a custom stage that currently has assigned tasks (active or archived), should deletion simply reset those tasks to `Unstaged` after confirmation, or also allow choosing a replacement stage in the confirmation dialog?
- Impact: LOW-MEDIUM. Affects the **Manage stages** delete confirmation UX and delete API payload.
- Expected answer: Confirm between reset-to-unstaged only vs. optional reassignment dropdown in the delete confirmation dialog.
- What has been done: Checked `Manage stages` mockup flow where reset-to-unstaged is the default safe behavior.

### QST.03: Optional stage selection in New chat modal
- Should newly created managed chats always start unstaged (matching the quick-chat default), or should **New chat** also offer an optional `Stage` field defaulting to `No stage`?
- Impact: LOW. Adding an optional selector in **New chat** is additive and does not change the unstaged default.
- Expected answer: Confirm whether **New chat** stays unchanged (always unstaged, stage set in header or board) or includes an optional stage field.
- What has been done: Reviewed `web/src/components/Launch.tsx` and the planned launch-controls additions in `RM20`.

### QST.04: Stage filter persistence and board pagination at large chat volume
- On the Workspace board, how should very large active histories (for example, 100+ active unarchived chats across projects) be bounded in initial load while keeping swimlanes and per-category counts accurate?
- Impact: MEDIUM. Ensures compliance with Subfleet's bounded initial network payload rule without truncating important active tasks silently.
- Expected answer: Define the bounding/pagination strategy during technical solution design (for example, per-project visible cap with `Show more` inside lanes or dedicated lightweight board summary query).
- What has been done: Reviewed `GET /api/v1/web/tasks` pagination (`limit=30`) in `api/operator/main.tsp` and `web/src/components/useChatList.ts`.

## Technical Supplement

- Durable storage: new SQLite table for custom work stages (stable ID, name, category enum, sort order) seeded on migration with the 4 defaults, plus a nullable foreign-key column referencing the stage ID on the task/chat state table (covering both managed chats and external sessions).
- API and live updates: TypeSpec additions in `api/operator/main.tsp` for stage catalog CRUD, task stage mutation (`PATCH` or dedicated subresource), stage filter/order parameters on task listing, and SSE events broadcasting catalog and task stage changes.
- Frontend preferences: `fold_parked` toggle and per-project expanded parked sets can follow the existing `useStoredValue` (`localStorage`) pattern alongside `subfleet:collapsed-projects`.

## References

- [Problem Statement](problem.md)
- [Glossary](terms.md)
- [Interactive UI Mockup](mockup.html) (conceptual reference for the new work-stage flows and board layout only; do not override unrelated existing Web Workbench UI to match it)
- [Web Workbench PRD](../web-workbench/prd.md)
- [Web Workbench Chat Archive and Delete PRD](../web-workbench-chat-archive-delete/prd.md)
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [UI Time and Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md)
