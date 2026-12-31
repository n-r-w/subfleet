# Technical Solution: RM61 — Project groups and streamlined sidebar search and filtering

## Problem Statement

See [problem.md](problem.md), [terms.md](terms.md), and [prd.md](prd.md). Design inputs also include the approved conceptual mockup [mockup.html](mockup.html), [go-backend.md](../../../guidelines/go-backend.md), [web-ui.md](../../../guidelines/web-ui.md), [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md), and [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md).

Key constraints settled by the task statement:
- Backward compatibility for config, API, indexes, and DB schema is not required: remove obsolete sidebar filters from UI and internal API without adapters, while preserving existing session data through a SQLite migration.
- Group catalog lives in SQLite; active group selection persists in browser `localStorage`; `TopBar` global activity remains daemon-wide; unregistered/observed directories and pathless sessions belong to `Ungrouped`.
- Merge isolation: keep edits within projects, project groups, sidebar, `TopBar`, board, history search, settings, and tests/docs; make `api/operator/main.tsp` additions contiguous and minimal; place new styles in local feature CSS files.

## Proposed Solution

We introduce a dedicated `projectgroup` domain and catalog usecase backed by two normalized SQLite tables (`project_groups` and `project_group_memberships` in migration `036_project_groups.sql`), extend `workspacetx` so every SQLite read/write aggregate (`workspace`, `inspection`, `lifecycle`) shares one canonical membership loader and writer, and propagate a single `projectgroup.Filter` value object across tasks, board, scoped archive deletion, and human history search without modifying `internal/domain/memory.Scope` or agent MCP `memory_*` paths. Only explicitly registered projects (`explicit = 1`) accept group assignments, keeping unregistered/observed directories and pathless sessions cleanly in `Ungrouped`, and **Project settings > General** commits display name and group memberships atomically via a single `PATCH /api/v1/web/projects/{projectKey}/general` endpoint. On the frontend, a single browser-local group scope hook (`useProjectGroupsScope`) drives a responsive `TopBar` switcher budgeted jointly with `TopBarQuota`, instant client-side filtering of collapsed `Chats` unseen/failure badges from enriched task outcomes, and scope-partitioned queries across Chats, Archive, Workspace board, and `GlobalSearchOverlay`, while replacing the legacy Chats filter drawer with a `SearchMode` prefix (`All` / `Projects` / `Chats`) + match highlights and a single floating **Stages and folding** popover with removable stage chips.

### Folder structure

```text
api/operator/
  main.tsp                                       # Existing: remove retired getTasks params; add RM61 group models/routes and minimal additive fields/params
  openapi.yaml, *.gen.go, webapi/server.gen.go   # Existing (generated via task generate)

internal/
  domain/projectgroup/                           # NEW: Group, Filter, NormalizeName, HasDuplicateName, NormalizeIDs, sentinel errors
    group.go
    errors.go
    group_test.go
  pkg/archivescope/                              # NEW: pure deterministic SHA-256 Fingerprint over sorted archived root IDs
    fingerprint.go
    fingerprint_test.go
  usecase/projectgroup/                          # NEW: catalog CRUD orchestration + workspace SSE notification
    interfaces.go
    interfaces_mock_test.go                      # Generated via mockgen
    service.go
    service_test.go
  usecase/workspace/                             # Existing: optional group_ids on AddProject/StartProject (value equality + retry-first admission), single atomic UpdateProjectGeneral write owner, snapshot-consistent detail reads with GroupIDs
  usecase/webmonitor/                            # Existing + NEW task_search.go: remove retired task filters; add GroupFilter + SearchMode on ListTasks (preserving per-card predicate for board continuation and plain Archive predicate for archive_matches), GroupFilter on GetBoard, GroupMemberships on TaskNavigation, ProjectKey+GroupIDs on outcomes
  usecase/memory/                                # Existing: human-only GroupFilter on HistoryFilter (explicit inactive initializers in shared callers for exhaustruct; internal/domain/memory.Scope and agent behavior unchanged)
  usecase/lifecycle/                             # Existing: GroupFilter + ScopeFingerprint on Selection and GroupFilter on Admission for EmptyArchive
  controller/web/                                # Existing + NEW project_groups.go: catalog handlers, UpdateProjectGeneral (retiring legacy PUT /name), decodeGroupFilter, SearchMode, updated tasks/board/memory/outcomes/archive mappings
  repository/
    sqlite/migrations/036_project_groups.sql     # NEW: project_groups + project_group_memberships tables and indexes
    workspace/workspacetx/groups.go              # NEW: shared LoadProjectGroupMembershipsTx, LoadProjectGroupIDsTx, ReplaceProjectGroupsTx
    workspace/project_groups.go                  # NEW: implements projectgroup.Repository
    workspace/projects.go                        # Existing: atomic UpdateProjectGeneral, UpsertExplicitProject with optional groups, snapshot GetProjectWithGroups and UpdateSetupScript returning GroupIDs
    inspection/                                  # Existing: GroupMemberships on TaskNavigation (not CheckoutRegistry), ProjectKey+GroupIDs in ListOutcomeRows, GroupFilter applied in ResolveEligibleConversations loop
    lifecycle/archive.go, delete.go              # Existing: verify confirmed ScopeFingerprint + Selection.Groups at admission and intersect admitted.Groups at finalization (releasing all original guards)
  app/service.go                                 # Existing: wire projectgroup.Service into web.Service

web/src/
  api/                                           # Existing: schema.gen.ts (generated), client.ts (reuse queryString for repeated params), workspace.ts, types.ts (+ NEW projectGroups.ts)
  state/
    useProjectGroups.ts                          # NEW: ['projectGroups'] query, CRUD mutations reusing shared refresh families, and localStorage global group scope hook
    useOutcomes.ts                               # Existing: retain outcome project_key/group_ids for instant group-scoped badge filtering
    fleetRefresh.ts                              # Existing: add 'projectGroups' to REFRESH_MATRIX.fleet & workspace, and 'outcomes' to REFRESH_MATRIX.workspace
  components/
    projectgroups/                               # NEW: feature-isolated UI components and local CSS
      ProjectGroupSwitcher.tsx                   # TopBar multi-select switcher + popover (search, All groups, Only, Ungrouped, Manage groups..., Reset)
      ProjectGroupPicker.tsx                     # Reusable multi-select tag picker (sibling removable tags + dialog disclosure button) for Project settings > General and Add project
      project-groups.css                         # Local CSS for switcher and popover (dark + light themes)
      project-group-picker.css                   # Local CSS for reusable tag picker (dark + light themes)
    settings/
      SettingsModal.tsx                          # Existing: add 'groups' ('Project groups') tab after 'general'
      ProjectGroupsSettings.tsx                  # NEW: Settings > Project groups CRUD tab (create, inline rename, Popconfirm delete, project count tooltip, status-mapped error copy)
      project-groups-settings.css                # NEW: local CSS for Project groups settings tab
    projects/
      ProjectSettingsModal.tsx, ProjectGeneral.tsx, AddProjectModal.tsx, ProjectDialogs.tsx  # Existing: wire ProjectGroupPicker for explicit projects, single atomic General save, prefill active groups, Manage groups link
    shell/
      TopBar.tsx, MonitorShell.tsx               # Existing: mount ProjectGroupSwitcher with joint quota/switcher width budgeting down to 320px, scope collapsed Chats badge, wire Settings('groups') and GlobalSearchOverlay group scope
    chats/
      Chats.tsx, ChatListControls.tsx, useChatList.ts, useTaskLifecycle.ts  # Existing: remove legacy drawer/filters, add All/Projects/Chats search + HighlightMatch, floating Stages & folding popover, stage chips, scoped Empty archive with immutable confirmation scope, empty-group recovery
      HighlightMatch.tsx                         # NEW: pure case-insensitive substring highlight helper
      StagesAndFoldingPopover.tsx                # NEW: anchored popover combining lazily loaded StageFilterBody + folding checkbox
      sidebar-controls.css                       # NEW: local CSS for mode-prefixed search, stage chips, floating popover, highlights, empty-group state
    workstages/
      StageFilterControl.tsx                     # Existing: retains StageFilterBody for StagesAndFoldingPopover (retired standalone StageFilterControl host removed)
      WorkspaceBoardOverlay.tsx, useBoardOverview.ts, BoardCells.tsx  # Existing: scope-partitioned queryKey & placeholderData, authoritative focus resolution, scoped "All in <scope>" label, group-scoped continuation, empty-group recovery
    memory/
      GlobalSearchOverlay.tsx                    # Existing: scope-partitioned prior retention, Groups: <scope> chip + default on global open + safe fallback on last-group prune + non-destructive All projects override

tests/cases/workbench/
  project_groups.jsonc                           # NEW: E2E coverage for group CRUD, atomic General update, Add/Create project with groups, tasks/board/archive/history group scoping, search modes, and cascades
  directories_and_workspace.jsonc, worktree_provision_and_launch.jsonc, external_archive.jsonc  # Existing: remove obsolete checkout/hide_external/active_workflow assertions
```

### Data Models

#### SQLite Migration (`internal/repository/sqlite/migrations/036_project_groups.sql`)

```sql
-- +goose Up
CREATE TABLE project_groups (
    id TEXT PRIMARY KEY NOT NULL CHECK (length(trim(id)) > 0),
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    created_at_ms INTEGER NOT NULL,
    updated_at_ms INTEGER NOT NULL
);

CREATE UNIQUE INDEX project_groups_name_ci ON project_groups(lower(name));

CREATE TABLE project_group_memberships (
    project_key TEXT NOT NULL REFERENCES projects(key) ON DELETE CASCADE,
    group_id TEXT NOT NULL REFERENCES project_groups(id) ON DELETE CASCADE,
    created_at_ms INTEGER NOT NULL,
    PRIMARY KEY (project_key, group_id)
) WITHOUT ROWID;

CREATE INDEX project_group_memberships_group_id
    ON project_group_memberships(group_id, project_key);

-- +goose Down
DROP TABLE project_group_memberships;
DROP TABLE project_groups;
```

- **Integrity & Cascades**: Both SQLite reader and writer connections enforce `PRAGMA foreign_keys = ON`. Deleting a `project_groups` row cascades only its `project_group_memberships` rows without touching `projects` or tasks. Deleting a `projects` row in `workspacetx.DeleteProjectRegistryTx` cascades its `project_group_memberships` rows atomically.
- **No existing table changes**: Existing `projects`, `orchestrators`, `sessions`, `workflow_runs`, `work_stages`, and `shared_settings` tables remain untouched; all existing session history survives migration cleanly.

#### Domain Model (`internal/domain/projectgroup`)

- `Group`: `{ ID string, Name string, CreatedAtMs int64, UpdatedAtMs int64 }`.
  - ID format: `grp_` + 16 hex chars from 8 random bytes (`crypto/rand`), immutable across renames.
  - `NormalizeName(raw string) (string, error)`: trims whitespace, requires 1..64 Unicode code points (`utf8.RuneCountInString`), returns `ErrInvalidName` otherwise.
  - `HasDuplicateName(existing []Group, candidate, excludeID string) bool`: compares via `strings.EqualFold` (simple Unicode case folding, matching `internal/domain/workstage/stage.go`, enforced inside writer transactions on top of SQLite's ASCII `lower(name)` unique index).
  - `NormalizeIDs(ids []string) ([]string, error)`: trims each entry, rejects blank IDs (`ErrInvalidGroupID`), deduplicates, and sorts ascending.
- `Filter`: `{ GroupIDs []string, IncludeUngrouped bool }`.
  - `Active() bool`: `len(f.GroupIDs) > 0 || f.IncludeUngrouped`.
  - `Matches(assignedGroupIDs []string) bool`:
    - If `!f.Active()`: returns `true`.
    - If `len(assignedGroupIDs) == 0`: returns `f.IncludeUngrouped` (classifying unassigned registered projects, unregistered/observed directories, and pathless sessions uniformly as `Ungrouped`).
    - Otherwise: returns `true` iff any ID in `assignedGroupIDs` appears in `f.GroupIDs` (OR union).
- Sentinel errors: `ErrNotFound`, `ErrInvalidName`, `ErrDuplicateName`, `ErrInvalidGroupID`.
- In `internal/domain/workspace`: add sentinel `ErrProjectNotRegistered` for rejecting group membership updates on non-explicit/observed projects.

#### Consumer & Storage Projections

- `internal/usecase/projectgroup`:
  - `GroupRecord`: `{ Group projectgroup.Group, ProjectNames []string }` (`project_count` is derived once at the wire boundary in `mapProjectGroupSummary` from `len(summary.ProjectNames)`)
  - `Catalog`: `{ Groups []GroupRecord, UngroupedCount int, TotalProjectCount int }`
  - `DeleteOutput`: `{ DeletedID string, ClearedCount int }`
- `internal/controller/web`:
  - `TaskSearchMode`: `TaskSearchAll = "all"`, `TaskSearchProjects = "projects"`, `TaskSearchChats = "chats"`.
  - `TasksQuery`: removes `Checkout`, `HideExternal`, `ActiveWorkflow`; adds `GroupFilter projectgroup.Filter`, `SearchMode TaskSearchMode`; keeps `Project` (for Board focused cell continuation).
  - `BoardQuery`: adds `GroupFilter projectgroup.Filter`.
  - `TaskOutcome`: adds `ProjectKey string` and `GroupIDs []string`.
  - `ProjectDetail` / `ProjectSummary`: adds `GroupIDs []string` strictly on the detail projection (`WebProjectDetail` in OpenAPI), keeping `WebProject`, `WebProjectInspection`, `WebTaskProject`, and `checkout.Repository.GetProject` unchanged.
  - `UpdateProjectGeneralRequest`: `{ DisplayName mo.Option[string], GroupIDs mo.Option[[]string] }`.
  - `CreateProjectRequest`: adds `GroupIDs []string`.
  - `SearchRequest`: adds `GroupFilter projectgroup.Filter` (used exclusively by human HTTP history search when `WebMemorySearchScope == groups`, translated at the controller boundary to `Scope: memory.ScopeAll` + active `GroupFilter`).
- `internal/domain/memory`: **UNCHANGED** (`Scope` remains `ScopeNone < ScopeCurrent < ScopeWorkspace < ScopeAll`, preventing any leakage into MCP schema generation or agent permission clamping).
- `internal/usecase/memory`:
  - `HistoryFilter`: adds `GroupFilter projectgroup.Filter`. Existing non-web callers constructing `HistoryFilter` (`recall.go`, `agent_tools.go`, `memory_source.go`) pass an explicit zero `projectgroup.Filter{}` to satisfy `exhaustruct_v5` without altering agent permissions or indexing behavior.
- `internal/usecase/lifecycle`:
  - `Selection`: adds `Groups projectgroup.Filter` and `ScopeFingerprint mo.Option[string]`.
  - `Admission`: adds `Groups projectgroup.Filter` so finalization intersects admitted roots against current memberships while releasing all originally acquired guards.
- `internal/usecase/webmonitor`:
  - `TaskNavigation`: adds `GroupMemberships map[string][]string` (leaving `CheckoutRegistry` unchanged for detail/stream/checkout observation callers).
  - `OutcomeRow`: adds `ProjectKey string` and `GroupIDs []string`.

### Programming Interfaces

- `web.ProjectGroupUsecase` (defined in `internal/controller/web/interfaces.go`, implemented by `internal/usecase/projectgroup.Service`):
  - `ListProjectGroups(context.Context) (ProjectGroupCatalog, error)`
  - `CreateProjectGroup(context.Context, string) (ProjectGroupSummary, error)`
  - `UpdateProjectGroup(context.Context, string, string) (ProjectGroupSummary, error)`
  - `DeleteProjectGroup(context.Context, string) (DeleteProjectGroupResult, error)`
- `projectgroup.Repository` & `projectgroup.Live` (defined in `internal/usecase/projectgroup/interfaces.go`, implemented by `internal/repository/workspace.Service` and `internal/usecase/live.Service`):
  - `ListGroups(context.Context) (Catalog, error)`
  - `CreateGroup(context.Context, CreateGroupInput) (GroupRecord, error)`
  - `UpdateGroup(context.Context, UpdateGroupInput) (GroupRecord, error)`
  - `DeleteGroup(context.Context, string) (DeleteOutput, error)`
  - `Live.NotifyWorkspaceChanged()`
- `web.ProjectUsecase` (extended in `internal/controller/web/interfaces.go`, implemented by `internal/usecase/workspace.Service`):
  - `AddProject(ctx context.Context, path, displayName string, groupIDs []string) (ProjectSummary, error)`
  - `UpdateProjectGeneral(ctx context.Context, projectKey string, req UpdateProjectGeneralRequest) (ProjectSummary, error)` (replaces `UpdateProjectName` on `ProjectUsecase` and retires the legacy `PUT /projects/{projectKey}/name` route so there is strictly one General write endpoint and owner across HTTP, usecase, and repository).
- `workspace.Repository` (extended in `internal/usecase/workspace/interfaces.go`, implemented by `internal/repository/workspace.Service` without changing `checkout.Repository`):
  - `GetProjectWithGroups(ctx context.Context, projectKey string) (workspace.Project, []string, error)` (single read transaction returning coherent project metadata and memberships)
  - `ValidateProjectGroupIDs(ctx context.Context, groupIDs []string) error`
  - `UpsertExplicitProject(ctx context.Context, p workspace.Project, groupIDs []string, ignoreMissingGroups bool) (workspace.Project, []string, error)`
  - `UpdateProjectGeneral(ctx context.Context, p workspace.Project, displayName mo.Option[string], groupIDs mo.Option[[]string]) (workspace.Project, []string, error)` (replaces `UpdateProjectName` on `workspace.Repository`)
  - `UpdateSetupScript` returns `(workspace.Project, []string, error)` from its writer transaction so `WebProjectDetail` stays snapshot-consistent.
- `web.LifecycleUsecase` (extended in `internal/controller/web/interfaces.go`, implemented by `internal/usecase/lifecycle.Service`):
  - `EmptyArchive(ctx context.Context, groups projectgroup.Filter, scopeFingerprint mo.Option[string]) ([]string, error)`
- Shared SQLite transaction helpers in `internal/repository/workspace/workspacetx/groups.go` (already imported by `repository/workspace`, `repository/inspection`, and `repository/lifecycle`, keeping the import graph strictly acyclic):
  - `LoadProjectGroupMembershipsTx(ctx context.Context, tx *sql.Tx) (map[string][]string, error)`
  - `LoadProjectGroupIDsTx(ctx context.Context, tx *sql.Tx, projectKey string) ([]string, error)`
  - `ReplaceProjectGroupsTx(ctx context.Context, tx *sql.Tx, projectKey string, groupIDs []string, nowMs int64, ignoreMissing bool) ([]string, error)` (when `ignoreMissing == false`, validates every group ID exists in `project_groups` and returns `projectgroup.ErrNotFound` otherwise; when `ignoreMissing == true`, intersects with surviving rows in `project_groups`; atomically replaces memberships for `projectKey` and returns the committed sorted IDs).

### Contracts

All Operator Web HTTP contract additions live in `api/operator/main.tsp` (regenerated via `task generate` -> `openapi.yaml`, Go server/client/types, and `web/src/api/schema.gen.ts`).

#### New Project Groups Block (appended contiguously at end of `api/operator/main.tsp`)

- `enum WebTaskSearchMode { all, projects, chats }`
- `model WebProjectGroup { id: string; name: string; project_count: integer; project_names?: string[]; }`
- `model WebProjectGroupsResponse { groups: WebProjectGroup[]; ungrouped_count: integer; total_project_count: integer; }`
- `model WebCreateProjectGroup { name: string; }`
- `model WebUpdateProjectGroup { name: string; }`
- `model WebProjectGroupDeleteResult { deleted_id: string; cleared_count: integer; }`
- `model WebUpdateProjectGeneral { display_name?: string; group_ids?: string[]; }`
- Routes under `/api/v1/web`:
  - `GET /project-groups` (`GetProjectGroups`) -> `200 WebProjectGroupsResponse | 500`
  - `POST /project-groups` (`CreateProjectGroup`) -> `201 WebProjectGroup | 400 | 409 | 500`
  - `PATCH /project-groups/{id}` (`UpdateProjectGroup`) -> `200 WebProjectGroup | 400 | 404 | 409 | 500`
  - `DELETE /project-groups/{id}` (`DeleteProjectGroup`) -> `200 WebProjectGroupDeleteResult | 404 | 500`
  - `PATCH /projects/{projectKey}/general` (`UpdateProjectGeneral`) -> `200 WebProjectDetail | 400 | 404 | 409 | 422 | 500`

#### Minimal Targeted Updates to Existing Operations in `api/operator/main.tsp`

- `WebProjectDetail`: add `group_ids: string[]` (leaving base `WebProject`, `WebProjectInspection`, and `WebTaskProject` untouched).
- `WebAddProject` & `WebCreateProject`: add optional `group_ids?: string[]`.
- `WebTaskOutcome`: add `project_key: string` and optional `group_ids?: string[]`.
- `WebTasksResponse`: add optional `archive_scope_fingerprint?: string` (SHA-256 hex digest over sorted archived root IDs in the active scope—all archived roots or active group filter—before search/pagination, emitted so both global and group-scoped `EmptyArchive` verify exact snapshot agreement at admission).
- `GetTasks`:
  - **Remove** obsolete `@query checkout?`, `@query hide_external?`, `@query active_workflow?`.
  - **Keep** `@query project?` (required by Workspace board focused column pagination).
  - **Add** `@query(#{explode: true}) group?: string[]` (group IDs and/or reserved token `"ungrouped"`; blank tokens rejected with 400) and `@query search_mode?: WebTaskSearchMode` (defaults to `"all"`).
- `GetBoard`: add `@query(#{explode: true}) group?: string[]` (blank tokens rejected with 400).
- `EmptyArchive`: add `@query(#{explode: true}) group?: string[]`, `@query scope_fingerprint?: string` (required when `group` is supplied, optional for direct global API calls and always passed by Web UI; blank values rejected with 400), and `400 WebCommandError`.
- `WebMemorySearchScope`: add `groups` (`current | project | groups | all`, with `"WebMemoryScopeGroups"` added to `x-enum-varnames`).
- `SearchMemoryHistory`: add `@query(#{explode: true}) group?: string[]` (required non-empty valid tokens when `scope=groups`, rejected with 400 if empty, blank, or supplied with any other scope).

### Behavior and Configuration

#### Backend Filtering, Search, Admission, and Consistency Rules

1. **Group catalog usage counts (`ListGroups`)**:
   - Executed in one read-only SQLite transaction without filesystem I/O.
   - Reads `project_groups`, `project_group_memberships` joined with `projects(key, coalesce(display_name, name))`, visible registered project keys (`explicit=1 OR setup_script IS NOT NULL OR EXISTS(SELECT 1 FROM worktrees w WHERE w.project_key=projects.key AND w.status='ready')`), and distinct `(origin_git_common_dir, origin_physical_cwd)` from `taskroot.NavigationCTE`.
   - Computes canonical keys via `projectid.Key` for observed/pathless roots, unions with visible registered keys to form the distinct workspace project set, counts assigned `project_count` and sorted `project_names` per group, counts projects with zero memberships as `ungrouped_count`, and reports distinct total as `total_project_count`.
   - Sorts groups alphabetically by `strings.ToLower(name)` then `id`.

2. **Project registration, creation idempotency, and atomic General updates**:
   - **Explicit registration invariant**: Only explicitly registered projects (`explicit = 1`) may hold group memberships. Unregistered/observed directories and pathless origins always have zero memberships and belong to `Ungrouped` until explicitly added via `AddProject`, `StartProject`, or promoted by a managed launch.
   - **`AddProject` (`POST /api/v1/web/projects`)**: normalizes `group_ids` (400 on blank token), then runs project upsert and strict `ReplaceProjectGroupsTx(..., ignoreMissing=false)` in the **same** SQLite writer transaction (400 `WebWorkspaceError` with code `project_group_not_found` if any group ID is missing, rolling back the project insert atomically).
   - **`StartProject` (`POST /api/v1/web/projects/create`)**:
     - Normalizes `r.GroupIDs` into an immutable sorted slice before admission.
     - `operationRequest.equal` compares all fields by value including `slices.Equal(a.project.GroupIDs, b.project.GroupIDs)` so `CreateProjectRequest` retains full idempotency and conflict detection without relying on Go struct `!=`.
     - `startOperation` checks for an existing operation under `operationID` **before** checking mutable group existence in SQLite, so retries of an already-admitted operation return the existing operation even if one of its groups was later deleted.
     - Only for a newly claimed operation (outside the operation map mutex, before launching the background worker) does admission validate `r.GroupIDs` via `ValidateProjectGroupIDs` (returning 400 `project_group_not_found` on missing IDs and cleaning up the unclaimed entry before creating anything on disk).
     - After directory publication on disk, the worker calls `UpsertExplicitProject(ctx, p, r.GroupIDs, true /* ignoreMissing */)` inside one SQLite writer transaction so any group deleted mid-clone is cleanly omitted rather than failing registration of an already-created folder.
   - **`UpdateProjectGeneral` (`PATCH /api/v1/web/projects/{projectKey}/general`)**:
     - Requires at least one of `display_name` or `group_ids` (else 400).
     - Runs in **one** SQLite writer transaction under `checkProjectWrite` (409 if project deleting):
       - When `group_ids` is present: requires an existing `projects` row with `explicit = 1` (else 409/400 `project_not_registered`; never synthesizes a missing row), validates all IDs strictly via `ReplaceProjectGroupsTx(..., ignoreMissing=false)` (400 `project_group_not_found` if any group was deleted), and replaces memberships.
       - When `display_name` is present: updates `display_name` (or upserts non-explicit row for an observed name-only edit).
     - Returns fresh `ProjectSummary` (with updated `GroupIDs`) and emits **one** `NotifyWorkspaceChanged()` after commit. If any step fails, the entire transaction rolls back so name and groups stay coherent.
   - `GetProject` reads `(project, groupIDs)` atomically via `GetProjectWithGroups` (preserving the observed fallback with empty `groupIDs` when unregistered); `UpdateProjectGeneral` and `UpdateSetupScript` return `(saved, groupIDs)` from their writer transactions so every `WebProjectDetail` response is snapshot-consistent.

3. **Tasks list (`ListTasks`) and Board continuation consistency**:
   - `activity := fleetActivity(nav.rows, cards)` is always computed from **unfiltered** `nav.rows` and `cards` (daemon-wide).
   - Group filter (`query.GroupFilter`) runs BEFORE `archivedCount`, `archiveMatches`, `total`, `projects`, `groups`, `emptyProjects`, and `matching`, so all sidebar and Archive totals reflect the active global group scope.
   - **Focused `project` continuation (Workspace board)**: whenever `query.Project.IsSome()`, `ListTasks` uses the **exact same per-card predicate** (`matchesCardSearch(card, search)`) as `GetBoard` so board column pagination (`offset`/`limit`) always traverses the identical card set advertised by `GetBoard`.
   - **Sidebar search modes (`query.Project.IsNone()`, `search := normalizeTaskSearch(query.Search)`)**:
     - `projectMatchesSearch(p, search)`: case-insensitive substring in `p.Name` or `p.Path`.
     - `chatMatchesSearch(card, search)`: case-insensitive substring in `card.Title`, `card.Configuration`, `card.Initiator`, `card.Workflow.WorkflowID`, `card.Workflow.StageID`, `card.Workflow.Description`, `card.Worktree.Branch` (excludes project name/path and CWD).
     - **`chats` mode**: includes only cards where `matchesStageFilter && (search == "" || chatMatchesSearch)`. Never includes zero-chat `emptyProjects`.
     - **`projects` mode**: includes a project iff `search == "" || projectMatchesSearch(p, search)`. Includes stage-eligible cards of matched projects AND retains matched visible registered projects in `emptyProjects` even when they have zero active or zero stage-matching cards.
     - **`all` mode (default)**:
       - When `search == ""`: standard stage-filtered cards + visible empty projects (when no stage filter is active).
       - When `search != ""`: considers stage-eligible cards. For each project, if `projectMatchesSearch(p, search)` is true, keeps its chat-matching cards when at least one stage-eligible card matches `chatMatchesSearch`, otherwise keeps all of its stage-eligible cards (or its zero-chat empty project entry when no stage filter is active). For projects not matching `projectMatchesSearch`, keeps only stage-eligible cards matching `chatMatchesSearch`.
       - Direct project-name/path matches rank ahead of chat-only matches while preserving `project_sort` within each tier.
   - `archiveMatches` (when `!query.Archived && search != ""`): counts archived cards matching `query.GroupFilter` using the **plain Archive text predicate** (all searchable card/project fields, ignoring active-only `search_mode` and stages) so the advertised hint count matches the destination Archive view 1-for-1.
   - `archiveScopeFingerprint`: computes a deterministic SHA-256 hex digest over the sorted IDs of all archived cards in the active scope (global or `query.GroupFilter`, independent of search text and pagination) using `archivescope.Fingerprint` in `internal/pkg/archivescope`, reused identically by `lifecycle` admission.

4. **Task outcomes (`ListOutcomeRows` / `GetTaskOutcomes`)**:
   - Reads `taskOutcomeQuery` joined with `taskroot.NavigationCTE` (for `origin_git_common_dir`, `origin_physical_cwd`) plus `LoadProjectGroupMembershipsTx` inside one read-only SQLite transaction.
   - Populates `ProjectKey` (`projectid.Key`) and `GroupIDs` on each `OutcomeRow`.
   - Frontend `useOutcomes` reads `group_ids` directly from the existing `outcomes` map inside `filterUnseen` and computes collapsed `Chats` toggle `unseenCount` / `failedCount` instantaneously in memory against `useProjectGroupsScope().matches`.

5. **Scoped and snapshot-verified `Empty archive` (`EmptyArchive`)**:
   - `DELETE /api/v1/web/archive?group=...&scope_fingerprint=...`: rejects blank group tokens, missing/blank `scope_fingerprint` when `group` is supplied, or blank `scope_fingerprint` in global mode with 400.
   - **Admission (`AdmitDelete`)**: inside the admission writer transaction, when `selection.Groups.Active()` or `selection.ScopeFingerprint.IsSome()`, filters `roots()` to archived roots (intersecting with `LoadProjectGroupMembershipsTx(ctx, tx)` when `selection.Groups.Active()`). Computes the deterministic SHA-256 fingerprint over the sorted matching archived root IDs and compares it against `selection.ScopeFingerprint`; on mismatch (for example, a project moved across groups or a chat archived in the background by RM32 while the confirmation dialog was open), aborts with `409 Conflict` (`WebRestoreConflict`) before acquiring guards so the client refreshes and requires reconfirmation. Otherwise freezes `admitted.IDs` and copies `admitted.Groups = selection.Groups`.
   - **Finalization (`FinalizeDelete`)**: inside the final writer transaction, when `admitted.Groups.Active()`, intersects `deletableRoots` with roots whose current project STILL matches `admitted.Groups` (using the same `NavigationCTE` origin + `LoadProjectGroupMembershipsTx(ctx, tx)` inside the final tx). Never adds newly eligible roots outside `admitted.IDs`; any root whose project moved out of scope between admission and finalization is left untouched, while ALL originally acquired guards on `admitted.IDs` are released before committing.
   - Unscoped `DELETE /api/v1/web/archive` without `scope_fingerprint` remains accepted for direct API callers; Web UI always supplies the confirmed `scope_fingerprint` for both global and group-scoped Archive emptying.

6. **Workspace board (`GetBoard`)**:
   - Filters active cards and focused registration by `query.GroupFilter` before building `projects`, `lanes`, `counts`, and `total_lanes`.
   - If `query.Project` does not match `query.GroupFilter`, ignores `query.Project` and omits it from `projects` so the response immediately returns filtered swimlanes, totals, and scoped picker choices.
   - If `query.Project` IS in `query.GroupFilter` (even with zero search matches under `q`), retains it in `projects` so the frontend distinguishes an in-scope zero-match focused project from an out-of-scope focus.

7. **Human History search (`SearchHistory`)**:
   - Controller (`internal/controller/web/memory.go`) validates `scope` + `group` pair: `scope=groups` requires >= 1 non-blank `group` token and translates to `Scope: memory.ScopeAll` + active `GroupFilter`; any other `scope` rejects supplied `group` tokens with 400.
   - `inspection.ResolveEligibleConversations` keeps `memoryScopeMatches` unchanged, loads `LoadProjectGroupMembershipsTx` inside its existing read snapshot ONLY when `filter.GroupFilter.Active()`, and applies `filter.GroupFilter.Matches(memberships[root.ProjectKey])` directly in the eligible-root loop immediately after `memoryScopeMatches` and before `MemoryExcluded`, child expansion, and ranking.
   - Both ranked index search and exact literal search inherit the narrowed eligible conversation set; `internal/domain/memory.Scope` and agent MCP `memory_*` behavior remain unchanged (existing shared callers initialize `GroupFilter: projectgroup.Filter{}`).

8. **SSE live invalidation and initial-subscription reconciliation**:
   - All group catalog and project membership writes call `s.live.NotifyWorkspaceChanged()` after commit.
   - `web/src/state/fleetRefresh.ts`: adds `'projectGroups'` to BOTH `REFRESH_MATRIX.workspace` and `REFRESH_MATRIX.fleet` (so observed/pathless project appearance/deletion updates `ungrouped_count` and `total_project_count` live across tabs), and adds `'outcomes'` to `REFRESH_MATRIX.workspace` (so collapsed badge group membership updates live when project groups change).
   - On the first live stream sync (`stream_synced` on initial connect), invoke the existing `fleetRefresh` coalescer once for `'projectGroups'` and `'outcomes'` so any membership edit committed between independent initial reads and stream open converges automatically without adding new revision tables or streams.
   - Project group catalog CRUD mutation hooks reuse the shared `REFRESH_MATRIX.workspace` invalidation path, while `useUpdateProjectGeneral` updates the `['project', projectKey]` detail cache and lets the hosting shell trigger a single coalesced `refreshWorkspace()` via `onSaved`.

#### Frontend Architecture & UI Details

1. **Global group scope hook (`web/src/state/useProjectGroups.ts`)**:
   - `useProjectGroups()` queries `['projectGroups']` (`GET /api/v1/web/project-groups`).
   - `useProjectGroupsScope()` persists normalized sorted tokens (`string[]`, containing group IDs and/or `'ungrouped'`) in `localStorage` under `subfleet:project-groups` (`useStoredValue`, independent across browser tabs).
   - Prunes stale deleted group IDs automatically once `['projectGroups']` has fetched after mount (preserving `'ungrouped'`).
   - Exposes a narrow memoized `catalog` projection (`groups`, `ungroupedCount`, `totalProjectCount`, `isPending`, `isError`, `error`, `refetch`), canonical `selected`, `scopeKey` (`selected.join(',')`), `active` (`selected.length > 0`), `realGroupIds` (excluding `'ungrouped'`, used for `AddProjectModal` pre-fill), `scopeLabel` (`"Work"`, `"Work, Infra"`, `"Work +2"`, or `"N group(s)"` while names are unresolved so raw `grp_...` IDs never appear in UI), `fullScopeLabel`, `groupsResolved`, `toggle`, `selectOnly`, `reset`, and `matches(groupIds?: string[])`.

2. **`TopBar` integration & width budgeting (`web/src/components/shell/TopBar.tsx` + `ProjectGroupSwitcher.tsx`)**:
   - Single bar-width owner (`barWidth` from `useElementWidth`) coordinates utilities, `TopBarQuota`, and `ProjectGroupSwitcher`:
     - `< 480px`: utility controls collapse into `⋮`; `ProjectGroupSwitcher` compacts to `26×26px` icon trigger (with corner count badge when active, full `aria-label`/`title`, no separate `×` button); `TopBarQuota` renders as `26×26px` icon; redundant left-side dividers between Activity/Group/Quota collapse to compact gaps so all controls fit at `320px`.
     - `480px..539px`: `ProjectGroupSwitcher` renders flexible labeled trigger (`min-width: 0; flex: 0 1 auto`, no separate `×` button; `Reset` is 1 click inside popover); `TopBarQuota` stays `'icon'` (`26px`).
     - `540px..679px`: `ProjectGroupSwitcher` renders flexible labeled trigger + separate `×` reset when active; `TopBarQuota` stays `'icon'` (`26px`) so the labeled trigger never competes with a variable-width quota pill.
     - `680px..max(1080, 640 + 185 * subscriptionCount) - 1`: `TopBarQuota` uses `'pill'`; `ProjectGroupSwitcher` uses flexible labeled trigger + `×`.
     - `>= max(1080, 640 + 185 * subscriptionCount)`: `TopBarQuota` uses full layout.
   - Inside `.sf-group-switcher-trigger`, leading icon, trailing caret, reset button, and corner badge stay `flex: none` while ONLY `.sf-group-switcher-label` shrinks and ellipsizes (`flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap`) within a bounded slot (respecting the `600px/601px` brand-text visibility transition) with full untruncated group names exposed in `title` and `aria-label`. Actual rendered geometry will be visually verified across target widths in both dark and light themes.
   - Popover provides auto-focused `"Filter groups…"` input, `All groups` row with `total_project_count`, bounded scrollable group list (`max-height: 260px`) with checkboxes, project counts, and hover/focus/touch `Only` `<button>`, conditional `Ungrouped` row, and footer with `"Manage groups…"` (calls `setActiveSettingsTab('groups')` directly in `TopBar`) and conditional `"Reset"`.

3. **Chats sidebar & Archive (`ChatListControls.tsx`, `Chats.tsx`, `useChatList.ts`, `useTaskLifecycle.ts`, `StagesAndFoldingPopover.tsx`, `HighlightMatch.tsx`)**:
   - Removes inline filter drawer, `All projects`, `All checkouts`, `Hide external`, `Active workflow only`, and unused `listAllWorktrees` / `WorktreeChoice` / `'allWorktrees'` client plumbing.
   - Reuses `queryString` in `web/src/api/client.ts` for repeated `group` / `stage` query params across `fetchTasks`, `fetchBoard`, and `emptyArchive`.
   - Active mode search row: `<select aria-label="Search mode">` (`All`, `Projects`, `Chats`) prefixed seamlessly inside the search shell, dynamic placeholder, clear button, and `+` `Add project` button.
   - Second row: sort selector + filter icon anchored to `StagesAndFoldingPopover` (lazily loading `StageFilterBody` from `StageFilterControl.tsx` + divider + `Fold waiting & on hold inside projects` checkbox + paused hint + footer `N selected` / `Clear stages`).
   - Below toolbar (when `!archived && selectedStages.length > 0`): `.sf-stage-chips` strip with category icon, stage label, `×` removal button, and `Clear`.
   - `Projects` mode with non-empty query starts matched sections collapsed (still expandable via chevron and clickable to open Project View); `HighlightMatch` highlights case-insensitive matches on project names (plus muted abbreviated path subline when matched on path) and chat titles/branches/workflows.
   - `archivedCount` retains previous count only within the same `groupScopeKey` (never displaying a previous group scope's count across a scope switch).
   - `Empty archive`: remains disabled until `archiveScopeFingerprint` (and `projectGroups.groupsResolved` when groups are active) is ready, captures immutable `{ groups: [...selected], fullScopeLabel, count, fingerprint }` from the current scope's loaded Archive projection when confirmation opens, displays the full comma-separated group names (not truncated `Work +2` or raw IDs) in the confirmation modal, auto-cancels confirmation if the operator switches groups while open, always submits `scope_fingerprint` (plus `groups` when scoped), and on `409 Conflict` refreshes Archive so the operator reviews the updated set before confirming again.
   - Empty states: `"No projects in ${scopeLabel}"` + **`Show all groups`** + **`Add project`** (active); `"No archived chats in ${scopeLabel}"` + **`Show all groups`** (Archive); `"No matching projects"` / `"No matching chats"` / `"No matching archived items"` + **`Clear filters`** / **`Clear search`**.

4. **Settings, Project settings, and Add project**:
   - `SettingsModal`: adds `{ key: 'groups', label: 'Project groups' }` tab rendering `<ProjectGroupsSettings />` (create form, inline rename with Enter/Escape, anchored `<Popconfirm>` delete with affected project count, hover tooltip listing assigned project names, HTTP-status-translated error copy without raw group IDs, loading/error/empty states).
   - `ProjectGeneral`: reads `GET /api/v1/web/projects/{projectKey}` (`WebProjectDetail`, carrying `explicit` and `group_ids`). When `project.explicit` is true, renders `<ProjectGroupPicker />` alongside **Project name** and saves only dirty fields atomically via one `PATCH /api/v1/web/projects/{projectKey}/general` call; when `project.explicit` is false, shows a calm inline note explaining that adding the project enables group assignment. Includes `"Manage groups in Settings…"` link closing `ProjectSettingsModal` and opening `SettingsModal` on `'groups'`.
   - `AddProjectModal`: receives `initialGroupIds` (`realGroupIds`), mounts `<ProjectGroupPicker />` alongside **Project name**, and passes `group_ids` to `addProject` / `createProject`.

5. **Workspace board & History search**:
   - `useBoardOverview`: includes canonical `groupsKey` in `queryKey` AND in `placeholderData` equality checks (preventing stale lanes across scope switches). Never injects an excluded `focus` into picker options; clears local `focus` in `useEffect` only once a resolved, non-placeholder response for the current scope omits `focus.key`. `BoardCells.tsx` passes `groups` and `groupsKey` into its focused column continuation `fetchTasks` call.
   - `GlobalSearchOverlay`: includes `groupsKey` in both `queryKey` and `prior` `scopeKey`. Computes `effectiveScope`: if `scope === 'groups'` and `activeGroups.length === 0` (last group deleted and pruned while modal is open), falls back cleanly to `'all'` before dispatching a request. Preserves `'project'` default when opened from a project menu (`initialProject`), defaults to `'groups'` on global open (`Ctrl+K` / `TopBar`) when `activeGroups.length > 0`, and keeps `All projects` override strictly local to the overlay without changing `TopBar`.

## Performance and Resource Considerations

- **SQLite reads**: `project_group_memberships` is a small `WITHOUT ROWID` table (tens to low hundreds of rows for a single developer) read inside existing SQLite read snapshots (`ListTaskRows`, `ListOutcomeRows`, `ResolveEligibleConversations`, `ListGroups`) without adding filesystem I/O or extra HTTP round trips. `ResolveEligibleConversations` skips loading memberships entirely when `GroupFilter` is inactive.
- **Zero-refetch badge updates**: Carrying `project_key` and `group_ids` on `WebTaskOutcome` keeps `GET /api/v1/web/tasks/outcomes` unfiltered and updates collapsed `Chats` toggle badges immediately in memory when switching groups.
- **Bundle budget**: `SettingsModal` (including `ProjectGroupsSettings`) is lazy-loaded by `TopBar`, `SessionHeader` and `TranscriptView` are lazy-loaded by `MonitorShell`, `StageFilterBody` is lazy-loaded by `StagesAndFoldingPopover`, and `StagePickerPopover` is lazy-loaded by `TaskLifecycleMenu`; `ProjectGroupSwitcher` and `StagesAndFoldingPopover` reuse existing Ant Design primitives and small feature-local CSS files. Actual startup bundle sizes are verified by `task build-web`.

## Release Process and Data Migration

- Prerequisites, compatibility, and migrations: Migration `036_project_groups.sql` runs automatically on daemon startup via embedded Goose migrations, creating `project_groups` and `project_group_memberships` without altering existing tables. No backward-compatibility shims are retained for removed sidebar filters (`checkout`, `hide_external`, `active_workflow`), matching the task statement; Web UI assets are embedded in the daemon binary and co-deployed atomically.
- Release order: Run `task generate`, `task build-web`, and `task build` to produce the single local daemon binary with embedded Web UI, then restart the local `subfleet` daemon.
- Rollback: Roll-forward is preferred. Subfleet's migration check (`internal/repository/sqlite/migrate.go`) refuses opening a DB whose schema version is newer than the binary's embedded migrations, and restoring a pre-migration DB snapshot would lose sessions recorded after the upgrade.

## Security Considerations

- Subfleet is a single-developer local daemon; no new trust boundaries, external network calls, or privilege surfaces are introduced. Group names are validated (trimmed 1..64 runes) and rendered strictly as escaped React text (`HighlightMatch` uses plain JSX text nodes and `<mark>`, never raw HTML).

## Overengineering and Overspecification Considerations

- **Complexity**:
  - Keeping `groups` out of `internal/domain/memory.Scope` avoids coupling a human UI filter to agent permission ordering.
  - Carrying `project_key` and `group_ids` on `WebTaskOutcome` avoids a parallel outcomes-by-group endpoint or client pagination stitching while keeping collapsed badge counts accurate for off-page tasks.
  - Scoping `DELETE /api/v1/web/archive` with admission + finalization revalidation prevents permanent out-of-scope history loss without introducing new lock tables.
  - Replacing `PUT /projects/{key}/name` with one atomic `PATCH /api/v1/web/projects/{projectKey}/general` endpoint eliminates partial General saves, duplicate SSE refreshes, and temporary compatibility shims.
  - Keeping `group_ids` narrowly on `WebProjectDetail` avoids cross-feature expansion of unrelated project/task/checkout contracts.
- **Accepted limitations**:
  - Independent browser tabs share one `localStorage` key (`subfleet:project-groups`) for the last selected scope (matching existing sort/folding preferences); simultaneous edits in two tabs affect only the next page reload, not the other tab's active view.
  - A live covered-attention mark in `useOutcomes` may briefly precede its first committed outcome row until the next outcomes refresh; adding a separate outcome stream or per-mark detail fetch is disproportionate.
- **Overall assessment**: Every table, endpoint, invariant, and UI component maps directly to a stated RM61 requirement, reuses Subfleet's existing Clean Architecture, `workstage` CRUD patterns, and `fleetRefresh` matrix, and avoids speculative abstractions.
- **Implementation discretion**: Exact internal React helper splitting, Ant Design spacing adjustments, local CSS class naming inside the new feature CSS files, and Go/TS test fixture helpers remain at the implementer's discretion as long as all functional, accessibility, responsive, and coverage invariants hold.

## Open Questions

- None.

## References

- [Problem Statement](problem.md) - Observed problem and audience
- [Glossary](terms.md) - Feature terminology
- [PRD](prd.md) - Functional, non-functional requirements, and critical scenarios
- [RM61 Proposal](proposal.md) - Initial scope summary
- [RM61 Mockup](mockup.html) - Conceptual visual and interaction reference
- [RM31 Work Stages Solution](../web-workbench-work-stages/solution.md) - Precedent for SQLite catalog CRUD, stage filtering, and Workspace board
- [Go Backend Guidelines](../../../guidelines/go-backend.md) - Clean Architecture, TypeSpec, and Go conventions
- [Web UI Guidelines](../../../guidelines/web-ui.md) - Bundle budgets, stack, and error handling
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md) - TopBar priority tiers, quiet chrome, Popconfirm, and focus rules
