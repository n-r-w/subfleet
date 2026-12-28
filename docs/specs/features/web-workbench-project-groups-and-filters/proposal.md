# RM61: Project groups and streamlined sidebar search and filtering in Web Workbench

## Overview

When working across many projects simultaneously (for example, work services, infrastructure repositories, and personal projects), Web Workbench lacks a way to organize projects into groups and restrict the workspace view to one or more active groups. At the same time, the left Chats sidebar exposes an inline filter drawer crowded with rarely used controls (`All projects`, `All checkouts`, `Hide external`, `Active workflow only`) while burying work-stage filtering inside a nested popover and hiding project-name lookup inside a single `Search chats` box.

This feature introduces many-to-many **project groups** as a global workspace scope governing the Chats sidebar, Workspace board, and human History search, and streamlines the sidebar search and filter toolbar around the controls used in daily work.

[Interactive mockup](mockup.html)

## Planned Scope

### Project groups model and management

- **Many-to-many membership:** Each registered project can belong to zero, one, or multiple groups (for example, a project can belong to both `Work` and `Backend`). Projects with no assigned groups remain ungrouped.
- **Per-project assignment:** Assign and remove groups in **Project settings > General** alongside **Project name** (saved together via **Save**), and allow optional group selection in **Add project** (pre-filled with currently active non-virtual group scope when appropriate).
- **Group catalog management:** Add a dedicated **Project groups** tab in global **Settings** to create, rename, and delete groups, showing how many projects reference each group. Deleting a group removes only the group link from affected projects and never deletes projects or chats.
- **Durable storage and live sync:** Store the group catalog and project-group memberships durably in SQLite (with stable group IDs so renames preserve memberships and project deletion cleans up memberships atomically), synchronizing changes live across open browser tabs via workspace SSE invalidation.

### Global group scope in `TopBar`

- Add a compact multi-select **Project groups** switcher to the left side of `TopBar` beside the brand and connection status, keeping the active group context visible even when the Chats sidebar is collapsed or the Workspace board overlay is open.
- **Selection semantics:**
  - `All groups` (default) applies no group restriction.
  - Selecting one or more groups applies union (**OR**) filtering: show every project belonging to at least one selected group without duplicating projects that belong to multiple selected groups.
  - Include a virtual `Ungrouped` option when any project has no groups assigned, enabling triage of uncategorized projects.
  - Provide quick single-group isolation (`Only` on row hover), one-click reset (`×` next to the active switcher pill), and a direct `Manage groups…` link to **Settings > Project groups**.
- **Scope across surfaces:**
  - **Chats sidebar & Archive:** Filter visible projects, chats, and archive totals by the active global groups. Unseen/failure badges on the collapsed `Chats` sidebar toggle count only items inside the active global groups.
  - **Workspace board:** Filter swimlanes, category column totals, `Unstaged` counts, and the single-project focus picker by the active global groups. If a focused project falls out of scope after switching groups in `TopBar`, fall back cleanly to the filtered swimlanes.
  - **Global History search (`GlobalSearchOverlay`):** When global groups are active, add an active-groups scope chip (`Groups: …`) and default to it while keeping an explicit `All projects` chip for occasional cross-group lookups without altering the global `TopBar` selection. Agent-facing MCP `memory_*` tools remain completely unaffected.
  - **Active open chat:** Switching global groups never closes the currently open chat or discards an unsent composer draft even if that chat's project is outside the newly selected groups.
  - **Empty group recovery:** When selected groups contain no projects, show a clear empty state with one-click recovery (`Show all groups` or `Add project`).

### Streamlined sidebar search and filtering

- **Remove low-value sidebar filters and inline drawer:** Remove `All projects`, `All checkouts`, `Hide external`, and `Active workflow only` from the Chats sidebar UI, retiring the tall inline filter drawer.
- **Explicit project and chat search:** Replace the plain `Search chats` input with a single-row search bar carrying a compact mode prefix (`All` / `Projects` / `Chats`, defaulting to `All`):
  - `All` searches both project names/paths (surfacing matching registered projects even when they have zero chats, with match highlights) and chat titles/branches/workflows.
  - `Projects` narrows strictly to matching project names and paths so operators can locate or jump to a project without chat-title noise from unrelated projects.
  - `Chats` narrows strictly to matching chats.
- **One-click Stages and folding popover:** Keep the sort selector (`Projects: Latest · by stage`, etc.) and replace the drawer toggle with a floating popover anchored to the filter icon containing the searchable [RM31](../web-workbench-work-stages/prd.md) **Stages** multi-select and the **Fold waiting & on hold inside projects** toggle, eliminating nested drawer-inside-popover navigation and list jumping.
- **Visible active stage chips:** Render selected work stages as a compact removable chip strip below the toolbar with one-click `×` dismissal and `Clear`.

## Open Questions

Full requirements (`problem.md`, `terms.md`, `prd.md`, `scenarios.md`, `solution.md`) have not yet been authored. Key questions to resolve during formal specification:

- **QST.01 (MEDIUM):** Should the project group catalog live exclusively in SQLite (managed in **Settings > Project groups** with stable IDs and live SSE sync, matching [RM31](../web-workbench-work-stages/prd.md)) or also support declarative definition in `config.yaml`?
- **QST.02 (MEDIUM):** Should retired sidebar filter parameters (`project`, `checkout`, `hide_external`, `active_workflow`) be removed only from the Web Workbench UI or also removed from the Operator HTTP `GET /api/tasks` contract (checking whether any external callers or tests rely on them)?
- **QST.03 (LOW):** How should unregistered/observed directories and pathless external sessions behave under group filtering (for example, always treated as `Ungrouped` until explicitly registered and assigned)?
- **QST.04 (LOW):** Should the selected global group filter persist per browser in `localStorage` (matching sort and folding preferences) or synchronize across browsers via daemon storage?
