# Idea: RM61 — Project groups and streamlined sidebar search and filtering in Web Workbench

## Definitions

See [terms.md](terms.md) and [problem.md](problem.md).

## Context and Problem

See [problem.md](problem.md) and the conceptual inputs [proposal.md](proposal.md) and [mockup.html](mockup.html).

## Goal

Enable single-developer Subfleet operators to organize projects into durable many-to-many groups, scope Web Workbench surfaces globally from `TopBar` without interrupting active work, and filter/search the Chats sidebar through an explicit `All / Projects / Chats` search bar and a single-click Stages and folding popover without obsolete drawer controls.

## Affected Scenarios

- Creating, renaming, and deleting project groups in **Settings > Project groups** with live cross-tab synchronization.
- Assigning and removing groups for existing projects in **Project settings > General** and for newly added/created projects in **Add project**.
- Selecting one, multiple, or virtual `Ungrouped` groups in `TopBar` (including quick `Only` isolation and `×` / `Reset`) and observing scoped updates across Chats, Archive, collapsed unread/failure badges, Workspace board, and History search while keeping daemon-wide global activity visible and leaving the active open chat and composer draft intact.
- Searching the Chats sidebar in `All`, `Projects`, and `Chats` modes with inline match highlights and empty registered project surfacing.
- Filtering Chats by work stages and toggling parked folding via the floating filter popover and active stage chip strip.

## Scope and Non-Scope

**In scope:**
- Durable SQLite storage (migration preserving all existing sessions and workspace state) for the project group catalog and many-to-many project-group memberships, synced across browser tabs via `workspace_changed` SSE.
- Operator HTTP Web API endpoints for project group CRUD, project group assignment, optional `group_ids` on project registration/creation, `group` scope filtering on tasks, board, archive deletion, and human history search, `search_mode` on tasks, and `project_key`/`group_ids` metadata on task outcomes.
- Removal of retired sidebar filter controls (`All projects`, `All checkouts`, `Hide external`, `Active workflow only`) and the inline filter drawer from Web Workbench UI, and removal of obsolete `checkout`, `hide_external`, and `active_workflow` parameters from `GET /api/v1/web/tasks` (preserving `project` solely because Workspace board focused column pagination actively depends on it).
- `TopBar` multi-select Project groups switcher integrated with existing `TopBar` responsive overflow and `TopBarQuota` compaction down to `320px`, persisted per browser in `localStorage`.
- **Settings > Project groups** tab, **Project settings > General** group assignment, and **Add project** pre-filled group selection.
- Chats sidebar explicit `All / Projects / Chats` search with match highlights, floating **Stages and folding** popover, active stage chip strip, group-scoped Archive totals and `Empty archive`, and empty-group recovery actions.
- Group-scoped Workspace board (swimlanes, totals, `Unstaged`, focus picker, out-of-scope focus fallback) and group-scoped human History search (`Groups: …` default chip with non-destructive `All projects` override).
- Documentation updates (`docs/roadmap.md`, feature spec documents, and relevant user/guideline docs).

**Out of scope:**
- Declarative project group definitions in `config.yaml`.
- Cross-browser server-side synchronization of the active group selection.
- Changes to agent-facing MCP `memory_*` tools or agent retrieval scope.
- Backward-compatibility adapters or legacy shims for removed sidebar filters or API parameters.
- Manual drag-and-drop ordering of project groups (groups are ordered alphabetically).

## Requirements

### Functional Requirements

- [X] FRQ.01: **Durable many-to-many project groups catalog in SQLite.** Store project groups (stable opaque ID, trimmed unique case-insensitive name up to 64 Unicode runes) and many-to-many memberships between registered projects and groups in SQLite, preserving all existing sessions and workspace records through a schema migration. Deleting a group removes only its membership links and never deletes projects or chats; deleting a project atomically cleans up its group memberships.
- [X] FRQ.02: **Global Settings > Project groups management.** Add a **Project groups** tab to `SettingsModal` (after **General**) allowing the operator to create, inline-rename, and delete groups (with anchored confirmation), displaying each group's assigned project count and assigned project names on hover, with live synchronization across open tabs via `workspace_changed` SSE.
- [X] FRQ.03: **Per-project group assignment and Add project pre-fill.** Allow assigning and removing groups for explicitly registered projects in **Project settings > General** alongside **Project name**, committing both fields atomically in one **Save** action (with direct navigation to **Settings > Project groups**). Unregistered/observed directories remain `Ungrouped` and do not gain implicit registration through group assignment; **Project settings > General** explains that registering via **Add project** enables group assignment. Allow optional group selection in **Add project** (both Local folder and Clone repository flows), pre-filled with currently active non-virtual group IDs when opened.
- [X] FRQ.04: **Global Project groups switcher in `TopBar` with `localStorage` persistence.** Place a multi-select **Project groups** switcher in the left region of `TopBar` after connection and global activity status (and before quota) so the active scope stays visible when the Chats sidebar is collapsed or Workspace board is open. Persist the selected filter in browser `localStorage`, prune deleted group IDs automatically, support `All groups` (default), union (**OR**) filtering across multiple selected groups without duplicating multi-group projects, quick single-group isolation (`Only` accessible via hover, keyboard focus, and touch), one-click reset (`×` / `Reset`), searchable group filtering, and a direct `Manage groups…` link to **Settings > Project groups**.
- [X] FRQ.05: **Virtual `Ungrouped` classification.** Treat every project with zero assigned groups — including registered projects with no groups, unregistered/observed directories, and pathless external sessions — as `Ungrouped`. Show a virtual `Ungrouped` option in the `TopBar` switcher whenever any project is ungrouped (or while `Ungrouped` is actively selected).
- [X] FRQ.06: **Daemon-wide global activity vs. group-scoped collapsed Chats badges.** Keep the `TopBar` global activity counter and popover strictly daemon-wide across all non-archived active work. Scope the unseen and failure count badges on the collapsed `Chats` sidebar toggle strictly to non-archived tasks belonging to projects matching the active global group scope, including tasks outside the currently loaded sidebar page.
- [X] FRQ.07: **Chats sidebar & Archive group scoping and safe `Empty archive`.** Filter visible projects, active chats, archived chats, `archived_count`, and `archive_matches` by the active global groups (`archive_matches` uses the same plain Archive search predicate as the destination Archive view). When global groups are active in Archive mode, scope `Empty archive` strictly to the confirmed set of archived tasks within the active global group scope (displaying full group names in confirmation and verifying a server-provided scope fingerprint at admission plus membership revalidation at finalization so concurrent additions, swaps, or removals never widen deletion).
- [X] FRQ.08: **Active chat preservation and empty-group recovery.** Switching global groups in `TopBar` never closes the currently open chat, navigates away, or discards an unsent composer draft even if that chat's project falls outside the newly selected groups. When selected groups contain no projects in the active sidebar (or no archived chats in Archive), display a clear empty state naming the scope with one-click recovery (`Show all groups`, plus `Add project` in active view).
- [X] FRQ.09: **Workspace board group scoping and focus fallback.** Filter Workspace board swimlanes, category column totals, `Unstaged` counts, and the single-project focus picker by the active global groups, displaying `All in <scope> (N)` in the picker when scoped and offering `Show all groups` on scoped empty views. If a focused project falls out of scope after switching groups in `TopBar`, cleanly clear focus and fall back to the filtered swimlanes; retain focus when the project remains in scope.
- [X] FRQ.10: **Human History search group scope without affecting MCP.** When global groups are active, add a `Groups: <scope>` chip to `GlobalSearchOverlay` and default to it when opened globally (`Ctrl+K` or `TopBar` search button), while preserving the `Project` default when explicitly opened for a specific project and keeping an explicit `All projects` chip (and empty-state `Search all projects` recovery) for one-off cross-group lookups without modifying the `TopBar` selection. Agent-facing MCP `memory_*` tools remain completely unaffected.
- [X] FRQ.11: **Remove obsolete sidebar filters and inline drawer.** Remove `All projects`, `All checkouts`, `Hide external`, and `Active workflow only` and the collapsible inline filter drawer from the Chats sidebar UI, and remove the obsolete `checkout`, `hide_external`, and `active_workflow` query parameters from `GET /api/v1/web/tasks` and internal task-list filtering without adapters. Retain `project` on `GET /api/v1/web/tasks` solely for Workspace board focused column pagination.
- [X] FRQ.12: **Explicit `All / Projects / Chats` sidebar search with match highlights.** Replace `Search chats` in active Chats mode with a single-row search control carrying a compact mode prefix (`All` / `Projects` / `Chats`, defaulting to `All`) and matching placeholders:
  - `All`: searches both project names/paths (surfacing matching registered projects even with zero chats when no stage filter is active, ranking direct project matches first) and chat titles, branches, workflows, configurations, and initiators.
  - `Projects`: searches strictly project names and paths (surfacing matching projects even with zero chats or zero stage-matching chats, starting compact so operators can scan/jump without chat-title noise).
  - `Chats`: searches strictly chat metadata (title, branch, workflow, configuration, initiator) without project-name noise and without surfacing zero-chat projects.
  - Render case-insensitive substring match highlights on matching project names (plus muted path subline when matched on path) and matching chat titles/branches/workflows. Archive retains plain `Search archive`.
- [X] FRQ.13: **One-click Stages and folding popover and active stage chip strip.** Keep the sort selector on the second toolbar row and anchor a floating popover directly to the filter icon containing the searchable work-stage multi-select (canonical `Research`, `Active`, `Waiting`, `On hold` order plus `No stage`) and the **Fold waiting & on hold inside projects** checkbox (showing a calm note when folding is paused by search or stage filtering while keeping the preference editable). Render active selected work stages as a compact removable chip strip below the toolbar with per-chip `×` dismissal and `Clear`.

### Non-Functional Requirements

- [ ] NRQ.01 (`Decided under delegated authority`): **Responsive `TopBar` integrity with zero clipping.** Preserve existing `TopBar` responsive overflow (`< 480px` utility menu) and panel collapse breakpoints (`< 920px` floating drawers, `>= 920px` docked panels). Budget the Project groups trigger and `TopBarQuota` under one bar-width owner: compact `TopBarQuota` to its icon tier below `680px` (pill tier up to the full multi-subscription threshold), hide the separate group reset `×` below `540px` (`Reset` remains one click inside the popover), and compact the Project groups switcher to a `26×26px` icon trigger (with corner count badge when active) below `480px` while omitting redundant separator spacing on narrow bars so all interactive `TopBar` controls remain visible and clickable down to `320px`.
- [ ] NRQ.02 (`Decided under delegated authority`): **UI consistency, accessibility, and themes.** Conform to `docs/guidelines/ui-controls-and-navigation.md` and `docs/guidelines/ui-time-and-metadata.md` in both dark and light themes: keyboard-accessible controls (`Escape` closes popovers and restores trigger focus; `Only` reachable by keyboard and touch), quiet-chrome icon sizing (`26×26px`), bounded scrollable popovers for growing catalogs, and no `toLocale*` date formatting outside `web/src/utils/time.ts`.
- [ ] NRQ.03 (`Decided under delegated authority`): **Merge isolation and code quality.** Keep new styles in dedicated feature-local CSS files rather than adding rules to `styles.css`/`workbench.css` unless strictly required for minimal shared tokens; keep `api/operator/main.tsp` additions grouped cleanly; pass all `AGENTS.md` verification targets (`task fmt`, `task fix_dry_run`, `task build-web` including startup bundle budget, `task lint` including `ifaceguard`, `npm --prefix web test`, `task check` >= 90% combined coverage, and `task check-race`).

## Justification of Requirements

- `FRQ.01`–`FRQ.05` resolve `PRM.01` (`PRB.01`, `PRB.02`, `PRB.03`) by establishing durable many-to-many project groups, Settings and Project settings management, `Ungrouped` triage, and a persistent `TopBar` switcher.
- `FRQ.06`–`FRQ.10` resolve `PRM.01` (`PRB.01`, `PRB.02`) across every Web Workbench surface while preserving daemon-wide active work visibility, active chat stability, safe scoped `Empty archive`, and MCP isolation.
- `FRQ.11`–`FRQ.13` resolve `PRM.02` (`PRB.04`, `PRB.05`) by retiring legacy filter drawer clutter, providing direct single-popover access to work stages and folding with visible active chips, and separating project vs. chat search.
- `NRQ.01`–`NRQ.03` ensure integration with Subfleet's existing responsive `TopBar`/panel architecture, UI guidelines, bundle budgets, and merge-isolation constraints.
- **Adjustments from raw `proposal.md` / `mockup.html`:**
  - `project` query parameter is retained on `GET /api/v1/web/tasks` (removed only from sidebar UI) because Workspace board focused column pagination actively relies on it.
  - `Empty archive` is group-scoped when global groups are active to prevent silent deletion of out-of-scope archived chats.
  - Work stages inside the popover preserve Subfleet's canonical `Research -> Active -> Waiting -> On hold` order from RM31 rather than the mockup's illustrative `Active -> Research` order.
  - `TopBar` preserves live Connection / daemon-wide Global Activity / Quota / `< 480px` utility overflow and compacts the group switcher below `480px`, replacing the mockup's simplified `Live` pill.

## Critical Scenarios

- SCN.01: **Create, rename, assign, and delete project groups with live sync (`FRQ.01`, `FRQ.02`, `FRQ.03`).** Operator creates `Work` and `Infra` in **Settings > Project groups**, assigns project `k8s-manifests` to both in **Project settings > General** alongside renaming it, verifies `project_count` and hover project names update in Settings and in a second open browser tab via SSE, renames `Work` to `Work-Core` (preserving memberships via stable ID), then deletes `Infra` (confirming `Popconfirm` shows affected count, project and chats remain intact, and only `Infra` links are removed).
- SCN.02: **Multi-select OR filtering, deduplication, `Only`, and `Ungrouped` (`FRQ.04`, `FRQ.05`).** With `k8s-manifests` in both `Work` and `Infra`, `api` in `Work`, and an unregistered observed directory plus a pathless external session unassigned: selecting `Work + Infra` shows `k8s-manifests` once and `api` once; clicking `Only` on `Infra` isolates `Infra` and closes the popover; selecting `Ungrouped` surfaces the unregistered directory and pathless session; reloading the page restores the selected filter from `localStorage`; deleting a selected group prunes it cleanly.
- SCN.03: **Collapsed Chats badge vs. daemon-wide global activity (`FRQ.06`, `FRQ.08`).** Operator collapses the Chats sidebar while project `personal-app` has an unseen failure and a running managed chat, and project `work-api` has 1 unseen update. Switching `TopBar` to `Work` changes the collapsed `Chats` badge to `1` (green/updated, excluding `personal-app`'s failure even if off-page), while the `TopBar` global activity badge still counts `personal-app`'s running chat and an already-open chat in `personal-app` stays open with its unsent composer draft intact.
- SCN.04: **Scoped Archive and `Empty archive` (`FRQ.07`).** `Work` has 1 archived chat and `Personal` has 2 archived chats. Selecting `Personal` shows `Archive 2`; entering Archive lists only `Personal`'s 2 archived chats; clicking `Empty archive` displays a confirmation naming `Personal` and deletes only those 2 chats, leaving `Work`'s archived chat untouched.
- SCN.05: **Empty group recovery and Add project pre-fill (`FRQ.03`, `FRQ.08`).** Selecting an empty group `Side quests` displays `No projects in Side quests` with `Show all groups` and `Add project`. Clicking `Add project` opens `AddProjectModal` with `Side quests` pre-selected; adding a local folder immediately shows the new project inside `Side quests`.
- SCN.06: **Workspace board scoping and focus fallback (`FRQ.09`).** Opening Workspace board with `Work` active shows only `Work` swimlanes, `Work` column totals, `Work` `Unstaged` count, and `All in Work (N)` in the project picker. Focusing a `Work` project and then switching `TopBar` to `Personal` clears the out-of-scope focus and renders `Personal` swimlanes without error.
- SCN.07: **History search group scope and MCP isolation (`FRQ.10`).** With `Work` active in `TopBar`, pressing `Ctrl+K` opens `GlobalSearchOverlay` defaulting to `Groups: Work` and returns only `Work` hits. Clicking `All projects` returns hits across all non-excluded projects without changing `TopBar`'s `Work` selection. Opening History search from a specific project's `⋮` menu defaults to `Project`. Agent MCP `memory_recall` continues operating on its own policy unaffected by `TopBar` groups.
- SCN.08: **Explicit `All / Projects / Chats` search and highlights (`FRQ.11`, `FRQ.12`).** Searching `auth` in `All` mode surfaces zero-chat registered project `auth-service` first with `auth` highlighted and also surfaces matching chat titles; switching to `Projects` shows strictly projects whose name or path matches `auth` in compact rows without unrelated chat-title matches; switching to `Chats` hides `auth-service` and shows only matching chats. Retired `checkout`, `hide_external`, and `active_workflow` controls are absent from the UI and rejected/removed from `GET /api/v1/web/tasks`.
- SCN.09: **Floating Stages and folding popover and active stage chips (`FRQ.13`).** Clicking the filter icon opens a single floating popover directly anchored to the icon without shifting the chat list. Selecting two stages renders two removable chips below the toolbar and shows count `2` on the filter icon; clicking `×` on one chip removes that stage; toggling `Fold waiting & on hold inside projects` updates the saved preference immediately.
- SCN.10: **Responsive `TopBar` down to `320px` (`NRQ.01`, `NRQ.02`).** Resizing the viewport from `1280px` down to `480px` and `320px` compacts the group switcher to its icon trigger below `480px` alongside the `⋮` utility menu and compact quota icon, keeping every control visible and clickable with zero horizontal clipping in both dark and light themes.
- `NRQ.03`: no dedicated runtime scenario; verified by build, lint, `ifaceguard`, Vitest, `task check`, and `task check-race`.

## Open Questions

- None.

## References

- [RM61 Proposal](proposal.md)
- [RM61 Interactive Mockup](mockup.html)
- [RM31 Work Stages PRD](../web-workbench-work-stages/prd.md)
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md)
- [UI Time and Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md)
