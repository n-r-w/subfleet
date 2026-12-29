# Technical Solution: Web Workbench Chat Work Stages and 2D Workspace Board

## Problem Statement

See [problem.md](problem.md) (`PRM.01`, `PRB.01`–`PRB.03`), [terms.md](terms.md), and [prd.md](prd.md) (`FRQ.01`–`FRQ.06`, `NRQ.01`–`NRQ.03`, `SCN.01`–`SCN.08`).

Subfleet's Web Workbench currently organizes managed chats and external sessions by project in the left **Chats** sidebar without an operator-owned work stage attribute, parked-task folding, stage-based ordering/filtering, or a two-dimensional project-by-stage overview. This solution introduces durable custom work stages grouped into four fixed categories (`Research`, `Active`, `Waiting`, `On hold`), extends the Operator HTTP API and SQLite schema, adapts the live **Chats** sidebar and `TaskHeader` while preserving existing Workbench chrome and guidelines ([ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md), [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md)), and adds a lazy-loaded temporary full-width **Workspace board** overlay with zero-jump horizontal drag-and-drop and live multi-tab synchronization.

### Settled Design Decisions

1. **Board entry (`prd.md` `QST.01`):** Keep `/` rendering the existing empty-chat placeholder and open the **Workspace board** strictly as an explicit temporary overlay from the right-aligned `TopBar` board button (`[Board] | [Reload] [Settings] [Theme] | [Chats] [Activity]`). This preserves existing URL routing, avoids history churn on dismiss, keeps the underlying open chat and docked panes mounted untouched, and avoids adding a `← Back` button to `TaskHeader`. While `boardOpen` is true, pass an explicit cover guard into `web/src/state/useOutcomes.ts` (pausing automatic unread-outcome acknowledgment for the covered chat while keeping outcome polling, `outcomeCursor`, and cross-tab storage events active) and into `Timeline` visibility so covered chats stay visibly unread on board cards until dismissed or opened.
2. **Stage deletion (`prd.md` `QST.02`):** Deleting a custom stage resets all assigned tasks (both active and archived) to `Unstaged` (`NULL`) after an inline confirmation anchored to the delete button (`Popconfirm`) displaying exact active and archived usage counts. No replacement-stage picker is included because reassigning individual tasks is one click and resetting avoids extra delete-flow complexity.
3. **New chat modal (`prd.md` `QST.03`):** Keep `Launch.tsx` unchanged so newly created managed chats always start unstaged (`none`), keeping modal density low and avoiding overlap with planned launch-control work (`RM20`).
4. **Board bounding and pagination (`prd.md` `QST.04`):** Add a dedicated, on-demand bounded endpoint `GET /api/v1/web/board` fetched only while the Workspace board overlay is open. It returns authoritative board-wide and per-lane category/unstaged counts, project-scope choices (preserving the focused project even on a zero-match search), and bounded swimlane/cell slices (`lane_limit`, `lane_offset`, `cell_limit`, with explicit `has_more` and `has_more_lanes` flags). In single-project focus mode, any column whose total exceeds `cell_limit` continues cleanly past the cap via active TanStack Query pages under the `board` family backed by `GET /api/v1/web/tasks` scoped to that project, search query, and canonical current stage IDs (or `stage=none` for `Unstaged`) in identical sort order.
5. **Alignment with live sidebar ordering, parked folding, and read-only Archive (`NRQ.02`):**
   - Preserve the live two-row **Chats** header (`Search chats` + `Add project`; `Sort` selector + `Filters` drawer toggle), per-project `+` launch actions, `⋮` hover/focus/touch card overflow menus, and creation-time-only card timestamps.
   - Extend the active sidebar `Sort` selector to combine live project-group order (`latest_chat` / `name`) with within-project task order (`stage` / `created`): `Projects: Latest · by stage` (default in active view), `Projects: Latest · newest`, `Projects: A–Z · by stage`, and `Projects: A–Z · newest`. When no tasks have stages assigned, `by stage` produces the exact same order as `newest`. Update `docs/guidelines/ui-time-and-metadata.md` alongside implementation to record this exact active-view exception while preserving that live activity never moves a card and Archive cards stay strictly creation-ordered within each project.
   - Within active `task_sort=stage`, order tasks inside each project by sidebar tier (`Active` → `Research` → `Unstaged` → `Waiting` → `On hold`), then stage catalog `sort_order ASC`, breaking ties by `CreatedAt DESC, ID DESC`. This creation-based tie-break and the project-first sort modes above supersede the preliminary activity-order wording in [prd.md](prd.md).
   - When `Fold waiting & on hold inside projects` is active (not bypassed by text search or explicit stage filter) under active `task_sort=created`, send `parked_last=true` on `GET /api/v1/web/tasks` so the server stably partitions non-parked tasks ahead of parked tasks inside each project **before** pagination slicing, ensuring parked work never displaces active chats off page 1. Always compute each project's newest matching `CreatedAt` **before** within-project reordering so `project_sort=latest_chat` stays invariant to stage changes.
   - Server-side archive order: when `archived=true`, `ListTasks` always orders tasks strictly by `CreatedAt DESC, ID DESC` within each project regardless of `task_sort` or `parked_last`.
   - Archived tasks preserve their `work_stage_id` across archive and restore, display their stage as a read-only indicator in Archive and `TaskHeader`, and reject direct `PUT /api/v1/web/tasks/{id}/work-stage` mutations with `409 Conflict` (consistent with `RenameTask`). Deleting a stage still clears `work_stage_id` across both active and archived tasks.

## Proposed Solution

### Approach Overview

1. **Persistence & Domain:** Add a `work_stages` catalog table (seeded with the four default stages in migration `027_work_stages.sql`) and nullable foreign-key column `work_stage_id` with `ON DELETE SET NULL` on both top-level root tables (`orchestrators` and standalone `workflow_runs`), mirroring `archived_at_ms`. Introduce a pure `internal/domain/workstage` package owning all universal catalog invariants (category enum, canonical column order, parked classification, name/category validation, Unicode case-insensitive duplicate detection, dense sort-order calculation, and reorder-permutation validation), keeping sidebar-specific display ranking in `internal/usecase/webmonitor`, wire-token decoding in `internal/controller/web`, and existing root lifecycle fencing (`branch.ErrFenced`) at its authoritative owner.
2. **Backend Slices & Live Sync:** Introduce `internal/usecase/workstage` and `internal/repository/workstage` for stage catalog CRUD and task stage assignment (honoring `taskroot.CheckGuard` during active archive/delete drains and counting cleared visible roots before `DELETE` inside the same writer transaction). Extend `internal/repository/taskroot`, `internal/repository/inspection`, and `internal/usecase/webmonitor` so both `ListTasks` (sidebar) and `GetBoard` (Workspace board) share the same single-snapshot read pipeline, normalized search, and within-category comparator. Broadcast all committed stage catalog and task stage writes through one no-ID `NotifyWorkStagesChanged()` wake on `internal/usecase/live` (`fleet_changed` globally, plus `task_changed` on watched tasks whose state changed) so all connected Web Workbench tabs stay synchronized automatically without waking execution-history readers.
3. **Frontend Architecture & Lazy Loading:** Add small shared stage primitives (`workStageMeta`, `WorkStageIcon`, `WorkStageBadge`, `StagePickerPopover`, `StageFilterControl`, `useWorkStages`, `workstages-shared.css`) for `Chats`, `ChatListControls`, `TaskLifecycleMenu`, and `TaskHeader`, enabling `GET /api/v1/web/work-stages` lazily whenever **Filters**, a **Stage picker**, the **Workspace board**, OR an active real-stage filter selection is present (zero fetches on cold start; active stage filters stay reconciled across tabs even after closing the Filters drawer). Isolate the entire **Workspace board** (`WorkspaceBoardOverlay`, `BoardCard`, `DropStagePicker`, `board.css`) and **Manage stages** (`ManageStagesModal`) behind `React.lazy` + `Suspense` + `ChunkErrorBoundary` inside an eager shell-owned `.sf-board-frame` over `.sf-work`, and guard them in `web/vite.config.ts` so board code and styles never enter the startup bundle.

### Folder Structure

```text
api/operator/                                       # [existing] TypeSpec & generated Go/OpenAPI contracts
  main.tsp                                          # [modified] Work stage, task sort/filter, and board endpoints/models
  openapi.yaml, *.gen.go, webapi/server.gen.go      # [generated] Regenerated via `task generate`
  web_schema_test.go                                # [modified] Update GetTasks parameter assertions + add new route schema checks

internal/
  domain/workstage/                                 # [new] Pure work-stage catalog model, validation, and invariants
    stage.go                                        # Category enum, Stage struct, canonical order/parked rules, normalization,
                                                    #   Unicode duplicate check, reorder validation, dense order helpers
    errors.go                                       # Universal catalog sentinel errors
    stage_test.go                                   # Unit tests (!integration)
  usecase/workstage/                                # [new] Work stage catalog & task assignment business scenarios
    interfaces.go                                   # Consumer Repository and Live interfaces + narrow port types + scenario errors + mockgen
    interfaces_mock_test.go                         # [generated] gomock mocks
    service.go                                      # Service constructor, catalog CRUD, task stage assignment, post-commit wake
    service_test.go                                 # Unit tests (!integration)
  repository/workstage/                             # [new] SQLite persistence for work_stages & task work_stage_id
    service.go                                      # Transactional CRUD invoking domain rules, pre-delete cleared count, taskroot.CheckGuard
    service_integration_test.go                     # SQLite integration tests (integration)
  repository/sqlite/migrations/
    027_work_stages.sql                             # [new] work_stages table, 4 seeded defaults, root FK columns & CHECKs
  repository/taskroot/projection.go                 # [modified] Include work_stage_id in VisibleRootsCTE
  repository/inspection/tasks.go                    # [modified] LEFT JOIN work_stages in taskNavigation & scanTasks
  usecase/webmonitor/
    interfaces.go, tasks.go, checkouts.go           # [modified] TaskRow.WorkStage, stage filter/sort, parked-last, empty-project suppression
    board.go                                        # [new] Bounded GetBoard projection sharing task projection & comparator helpers
    tasks_test.go, board_test.go                    # [modified/new] Unit tests (!integration)
  usecase/live/service.go                           # [modified] Implement workstage.Live (NotifyWorkStagesChanged)
  controller/web/
    interfaces.go, service.go, task_types.go        # [modified] WorkStageUsecase, MonitorUsecase.GetBoard, StageFilter, Task.WorkStage
    tasks.go                                        # [modified] Decode stage/none/task_sort/parked_last params, mapTask work_stage
    workstages.go                                   # [new] HTTP handlers for /work-stages/* and /tasks/{id}/work-stage
    board.go                                        # [new] HTTP handler for GET /board
    service_test.go                                 # [modified] Controller unit tests
  app/service.go                                    # [modified] Wire repository/workstage and usecase/workstage

tests/
  cases/workbench/work_stages_*.jsonc               # [new] E2E itestkit scenarios (CRUD, task assign, board, archive, SSE, restart)
  internal/operator/                                # [modified if needed] Register new HTTP helper routes

web/
  vite.config.ts                                    # [modified] Guard WorkspaceBoardOverlay, BoardCard, DropStagePicker, ManageStagesModal from startup
  src/
    api/schema.gen.ts, types.ts, client.ts          # [generated/modified] Repeated stage query serializer, explicit include_unstaged, typed stage/board calls
    state/fleetRefresh.ts                           # [modified] Add 'board' and 'workStages' to fleet/workspace refresh matrix
    state/useOutcomes.ts                            # [modified] Accept covered guard to pause unread acknowledgment while board covers chat
    state/useWorkStages.ts                          # [new] Lazy-enabled stage catalog query and stage/task mutations
    components/workstages/                          # [new] Shared lightweight stage primitives + lazy board & modal
      workStageMeta.ts                              # Fixed 4 categories, icon descriptors, display helpers
      WorkStageIcon.tsx                             # Geometric 16x16 SVG category & unstaged icons
      WorkStageBadge.tsx                            # Compact chip for sidebar cards & archived TaskHeader
      StagePickerPopover.tsx                        # Bounded searchable picker + shared keyboard/filter list helper
      StageFilterControl.tsx                        # Bounded searchable multi-select filter with category toggles
      workstages-shared.css                         # Startup-eligible badge, picker, and filter styles
      WorkspaceBoardOverlay.tsx                     # [lazy] Full-width 2D swimlanes/Kanban overlay, focus continuations & zero-jump DnD
      BoardCard.tsx                                 # [lazy] Accessible board card with NRQ.02 redundant-label rule
      DropStagePicker.tsx                           # [lazy] Drop-cursor category-scoped mini-picker sharing picker navigation
      ManageStagesModal.tsx                         # [lazy] Create/rename/recategorize/reorder/delete modal + Popconfirm
      board.css                                     # [lazy] Board layout, swimlane, Kanban, drag-state, and modal styles
    components/shell/TopBar.tsx, MonitorShell.tsx   # [modified] Board trigger, eager .sf-board-frame over .sf-work, Escape/inert/focus, outcome/timeline cover guard
    components/chats/                               # [modified] Combined sort, Filters drawer Stages + Fold parked, parked-last query,
      ChatListControls.tsx, useChatList.ts,         #   per-project parked folding with partial-page continuation & synced visible order,
      Chats.tsx, TaskLifecycleMenu.tsx              #   card stage chip, plain flush-left Set stage menu entry
    components/task/TaskHeader.tsx                  # [modified] Leading .sf-task-meta stage trigger / archived read-only indicator
    styles.css                                      # [modified] Category color tokens (--sf-cat-*), eager .sf-board-frame geometry/z-index, safe right-panel selector
```

### Data Models

#### SQLite Schema (`internal/repository/sqlite/migrations/027_work_stages.sql`)

- **`work_stages`** (owned by `internal/repository/workstage`):
  - `id TEXT PRIMARY KEY NOT NULL` — stable identifier (`research`, `in_progress`, `waiting_review`, `on_hold` for seeded defaults; `stage_<16 hex chars>` for operator-created stages; never `"order"` or `"none"`).
  - `name TEXT NOT NULL CHECK (length(trim(name)) > 0)` — trimmed display name (`<= 64` runes enforced in domain).
  - `category TEXT NOT NULL CHECK (category IN ('research', 'active', 'waiting', 'on_hold'))` — fixed category membership.
  - `sort_order INTEGER NOT NULL CHECK (sort_order >= 0)` — dense zero-based order within `category`.
  - `created_at_ms INTEGER NOT NULL`, `updated_at_ms INTEGER NOT NULL` — UTC epoch milliseconds.
  - Unique index `work_stages_name_ci ON work_stages(lower(name))` as an ASCII DB-level safeguard; authoritative Unicode case-insensitive uniqueness is enforced via `workstage.HasDuplicateName` (`strings.EqualFold`) against the current catalog inside the serialized writer transaction.
  - Index `work_stages_category_order ON work_stages(category, sort_order, id)`.
  - Seeded once in the migration (never re-seeded on startup, preserving intentionally emptied catalogs) with the four default rows: `('research', 'Research', 'research', 0)`, `('in_progress', 'In progress', 'active', 0)`, `('waiting_review', 'Waiting review', 'waiting', 0)`, `('on_hold', 'On hold', 'on_hold', 0)`.
- **`orchestrators`** and **`workflow_runs`** (extended root tables):
  - `work_stage_id TEXT REFERENCES work_stages(id) ON DELETE SET NULL` with root-only `CHECK` constraints (`work_stage_id IS NULL OR parent_session_id IS NULL` on `orchestrators`; `work_stage_id IS NULL OR (orchestrator_id IS NULL AND session_id IS NULL)` on `workflow_runs`).
  - Partial indexes `orchestrators_work_stage` and `workflow_runs_standalone_work_stage` on non-null root values.
  - Because `sqlite.New` enables `PRAGMA foreign_keys = 1` on every connection, deleting a row from `work_stages` automatically clears `work_stage_id` across both tables (active, archived, and non-visible roots) without dangling references. Because SQLite `RowsAffected()` on `DELETE FROM work_stages` counts only the deleted stage row (1), `cleared_count` is computed by counting visible roots referencing the stage **before** executing `DELETE` inside the same writer transaction. Permanent task deletion in `internal/repository/lifecycle/delete.go` deletes `orchestrators` and `workflow_runs` directly and needs no extra cleanup step.

#### Domain Model (`internal/domain/workstage`)

- `Category`: `CategoryResearch ("research")`, `CategoryActive ("active")`, `CategoryWaiting ("waiting")`, `CategoryOnHold ("on_hold")`.
  - `Valid() bool`, `IsParked() bool`, `ColumnOrder() int` (`research=0, active=1, waiting=2, on_hold=3`), `AllCategories() []Category`.
  - Sidebar-specific ranking (`active → research → unstaged → waiting → on_hold`) is navigation policy and lives strictly in `internal/usecase/webmonitor`.
- `Stage`: `{ ID string, Name string, Category Category, SortOrder int }`.
- Pure catalog rules:
  - `NormalizeName(raw string) (string, error)`: trims Unicode whitespace, rejects empty strings or names exceeding 64 runes with `ErrInvalidName`.
  - `ValidateCategory(category Category) error`: rejects values outside the four fixed categories with `ErrInvalidCategory`.
  - `HasDuplicateName(existing []Stage, candidate, excludeID string) bool`: compares trimmed names using Unicode `strings.EqualFold`, excluding `excludeID` during rename-to-self.
  - `ValidateReorder(currentIDs, requestedIDs []string) error`: verifies exact set equality with no duplicates, missing IDs, or foreign IDs, returning `ErrOrderMismatch`.
  - `DenseOrder(stages []Stage) []Stage` / `NextSortOrder(stages []Stage, category Category) int`: pure dense `0..n-1` ordering rules applied by storage inside the writer transaction on insert, category move, and deletion.
- Universal catalog sentinel errors (`errors.go`): `ErrInvalidName`, `ErrInvalidCategory`, `ErrDuplicateName`, `ErrUnknownStage`, `ErrOrderMismatch`.
- Scenario/lifecycle errors stay with their owners: `branch.ErrFenced` is preserved directly from `taskroot.CheckGuard` (mapped to `409` in `controller/web`); `web.ErrEmptyWorkStageUpdate` and `web.ErrWorkStageTaskArchived` are boundary errors; the use case wraps the repository's `ErrTaskArchived` (defined in `usecase/workstage`) with `web.ErrWorkStageTaskArchived`.

### Programming Interfaces

- **`internal/controller/web.WorkStageUsecase`** (consumer: `controller/web`; provider: `usecase/workstage`):
  - `ListWorkStages(ctx) ([]WorkStageSummary, error)` — returns catalog ordered by `Category.ColumnOrder()` then `sort_order ASC, id ASC`, each carrying `Stage`, `ActiveTaskCount`, and `ArchivedTaskCount` computed across `VisibleRootsCTE`.
  - `CreateWorkStage(ctx, CreateWorkStageRequest) (WorkStageSummary, error)`
  - `UpdateWorkStage(ctx, UpdateWorkStageRequest) (WorkStageSummary, error)` — rejects empty update (`web.ErrEmptyWorkStageUpdate` → `400`); renames and/or moves category (appending to end of target category and renumbering old category densely).
  - `ReorderWorkStages(ctx, ReorderWorkStagesRequest) ([]WorkStageSummary, error)` — validates exact permutation of the category's current stage IDs, then assigns `0..n-1` atomically.
  - `DeleteWorkStage(ctx, id string) (DeleteWorkStageResult, error)` — counts visible referencing roots pre-delete, deletes stage (clearing all references via `ON DELETE SET NULL`), renumbers remaining category stages densely, and returns `{ DeletedID, ClearedCount }`.
  - `SetTaskWorkStage(ctx, taskID string, stageID mo.Option[string]) (SetTaskWorkStageResult, error)` — verifies task root exists in `VisibleRootsCTE`, checks `taskroot.CheckGuard` (propagating wrapped `branch.ErrFenced` → `409`), rejects archived roots (`web.ErrWorkStageTaskArchived` → `409`), verifies target stage exists when `Some` (`workstage.ErrUnknownStage` → `404`), and updates `work_stage_id` on `orchestrators` or standalone `workflow_runs`.
- **`internal/controller/web.MonitorUsecase`** (consumer: `controller/web`; provider: `usecase/webmonitor`):
  - Extend `TasksQuery` with `TaskSort` (`created` | `stage`), `ParkedLast bool`, and `StageFilter` (`StageIDs []string`, `IncludeUnstaged bool` — wire token `"none"` is decoded strictly in `controller/web`).
  - Extend `Task` with `WorkStage mo.Option[workstage.Stage]`.
  - Extend `TaskGroup` with `WaitingCount int` and `OnHoldCount int`.
  - Add `GetBoard(ctx, BoardQuery) (BoardView, error)` returning bounded lanes (`BoardLane` containing `Project`, `Counts`, optional `Unstaged` cell, and the four category `BoardCell`s with `Tasks`, `Total`, `HasMore`), exact board-wide `Counts`, `Projects`, `TotalLanes`, and `HasMoreLanes`.
- **`internal/usecase/workstage.Repository`** (consumer: `usecase/workstage`; provider: `repository/workstage`):
  - Narrow port methods using domain types and usecase-owned input/output structs (`StageRecord`, `CreateStageInput`, `UpdateStageInput`, `ReorderStagesInput`, `DeleteStageOutput`, `SetTaskStageOutput`) plus distinct classification of missing task (`ErrTaskNotFound`, translated by `usecase/workstage` to `web.ErrUnknownTask`) versus missing stage (`workstage.ErrUnknownStage`) and archived task (`ErrTaskArchived`), never passing generated DTOs, `web.*` commands, or `*sql.Tx`.
  - Reads use `db.Reader`; mutations run inside one `db.Transact` writer transaction invoking `domain/workstage` rules and `taskroot.CheckGuard` on current state before committing.
- **`internal/usecase/workstage.Live`** (consumer: `usecase/workstage`; provider: `usecase/live`):
  - Single method `NotifyWorkStagesChanged()` implemented on `live.Service` by acquiring `s.mu` once and calling `s.broadcastLocked()`. Called by `usecase/workstage` strictly after successful commit, driving global `fleet_changed` and conditional `task_changed` on affected watched tasks without per-ID scans or waking execution-history consumers.

### Contracts

All HTTP endpoints and payload schemas are authored in `api/operator/main.tsp` with `@tag("web")` and generated via `task generate` (`oapi-codegen` for Go + `openapi-typescript` for `web/src/api/schema.gen.ts`).

#### Modified Endpoints and Models

- **`WebTask`**: adds optional `work_stage?: WebTaskWorkStage` (`{ id, name, category, sort_order }`).
- **`WebTaskGroup`**: adds `waiting_count: integer` and `on_hold_count: integer` (matching parked task counts in that group across all pages).
- **`GET /api/v1/web/tasks` (`GetTasks`)**: adds optional query parameters:
  - `task_sort?: "created" | "stage"` (HTTP default `"created"`; ignored when `archived=true`, where Archive always uses strict `CreatedAt DESC, ID DESC` within each project).
  - `parked_last?: boolean` (HTTP default `false`; when `true` in active view under `task_sort=created`, stably partitions non-parked tasks before parked tasks within each project before pagination slicing; ignored in Archive view and redundant under `task_sort=stage`).
  - `stage?: string[]` (`@query(#{explode: true})`, matching tasks whose `work_stage.id` is in the set, or unstaged tasks when `"none"` is included; OR across values, AND with other filters; suppresses zero-chat empty project sections while keeping unfiltered `projects` choices and the text-only `archive_matches` hint).

#### New Endpoints (`/api/v1/web`)

| Method & Path (`operationId`) | Request | Success | Application Error Responses (`ErrorDetail`) |
|---|---|---|---|
| `GET /work-stages` (`GetWorkStages`) | — | `200 WebWorkStagesResponse` (`{ stages: WebWorkStage[] }`) | `500` |
| `POST /work-stages` (`CreateWorkStage`) | `{ name, category }` | `201 WebWorkStage` | `400` (invalid name/category), `409` (duplicate name), `500` |
| `PATCH /work-stages/{id}` (`UpdateWorkStage`) | `{ name?, category? }` (at least one required) | `200 WebWorkStage` | `400` (empty/invalid), `404` (unknown stage), `409` (duplicate name), `500` |
| `PUT /work-stages/order` (`ReorderWorkStages`) | `{ category, stage_ids }` | `200 WebWorkStagesResponse` | `400` (invalid category), `409` (stale/mismatched permutation), `500` |
| `DELETE /work-stages/{id}` (`DeleteWorkStage`) | — | `200 WebWorkStageDeleteResult` (`{ deleted_id, cleared_count }`) | `404` (unknown stage), `500` |
| `PUT /tasks/{id}/work-stage` (`SetTaskWorkStage`) | `{ stage_id? }` (omitted or empty clears; distinct from query `"none"`) | `200 WebTaskWorkStageResult` (`{ task_id, work_stage? }`) | `400` (invalid request), `404` (unknown task or stage), `409` (archived or fenced task), `500` |
| `GET /board` (`GetBoard`) | `q?`, `project?`, `project_sort?`, `include_unstaged?` (default `true`), `cell_limit?` (1–200, default `20` all-projects / `100` focused), `lane_limit?` (1–200, default `30`), `lane_offset?` (≥0) | `200 WebBoardResponse` (`home_path?`, `counts`, `projects`, `lanes`, `total_lanes`, `has_more_lanes`) | `400` (invalid bounds/sort), `500` |

*(Note: Pre-handler malformed JSON syntax failures follow the existing strict-handler transport behavior already handled by `web/src/api/transport.ts`.)*

#### `GET /api/v1/web/board` Projection Semantics

- **Scope:** Active (non-archived) visible roots only.
- **Counts:** Board-wide `counts` (`research`, `active`, `waiting`, `on_hold`, `unstaged`) and each lane's `counts` are computed across all active tasks matching `q` (and `project` when set) **before** applying `include_unstaged=false` filtering or `lane_limit`/`cell_limit` slicing.
- **Project choices:** `projects` lists all active projects with matching tasks for `q` (unfiltered by `project`), PLUS the requested `project` itself whenever it exists as an active or registered project even if `q` currently has zero matches in it (preventing a zero-match search in focus mode from erasing the focused project's label or showing a raw key), ordered by `project_sort`.
- **Lane visibility & ordering:** Projects are ordered by `project_sort` (using each project's newest matching task's `CreatedAt` for `latest_chat`). When `include_unstaged=false`, `lane.unstaged` is omitted and lanes with zero staged tasks are excluded from `lanes` (`total_lanes` and `has_more_lanes` reflect the included lanes; `lane_offset` advances by lanes returned). Inside every cell, tasks are ordered deterministically by `stage.sort_order ASC, CreatedAt DESC, ID DESC` using the exact shared comparator and search predicate as `ListTasks`.
- **Focus continuation past `cell_limit`:** In single-project focus mode, each column's continuation past `cell_limit` is owned by an active TanStack infinite query under the `['board', 'column', projectKey, columnKey, q, canonicalStageTokens, initialOffset]` key (never an imperative component array). Fetching next pages calls `GET /api/v1/web/tasks` with `project`, `q`, `task_sort=stage`, `offset` advancing by raw returned row count, `limit=50`, and `stage=none` (for `Unstaged`) or repeated `stage=<id>` for that category's current stages; continuations are never issued while catalog membership is pending, failed, or empty. Because the key lives under `'board'` and embeds current stage membership and scope, SSE invalidation refreshes active tails and category/search/project changes cleanly discard stale tails.

#### Real-Time Synchronization

No new SSE wire event type is required: `NotifyWorkStagesChanged()` drives the existing coalesced `fleet_changed` invalidation (plus `task_changed` on watched tasks whose stage metadata changed). On the frontend, `web/src/state/fleetRefresh.ts` adds `'board'` and `'workStages'` to both `fleet` and `workspace` refresh matrices. Local stage mutations trigger immediate refresh of affected active families through the same query-client/coalescer mechanism (never introducing a second badge cache). Catalog queries remain active only while needed (open Filters drawer, open Stage picker, open Workspace board, OR an active real-stage sidebar filter selection), so cold start makes zero catalog fetches while active filters stay synchronized across tabs (`FRQ.06`).

### Behavior and Configuration

#### 1. Task Stage Assignment & Picker (`FRQ.02`, `SCN.03`)

- **Shared `StagePickerPopover`:** Fixed bounded width (`236px`–`260px`) and scrollable list height (`max-height: 256px`). Always provides instant text search (autofocused when catalog has > 5 items, still reachable via keyboard/click when smaller), groups stages under fixed category headings (`Research`, `Active`, `Waiting`, `On hold`) whenever any category has more than one stage (flat list otherwise), shows a checkmark on the current stage, and offers `No stage` visually separated below the stage list by a horizontal divider (when any stage is visible) to clear assignment (searchable via `no stage` / `unstaged`). Supports `ArrowUp`/`ArrowDown`/`Enter`/`Escape` keyboard navigation and restores focus to its trigger on dismiss. Reuses the same filtered list and keyboard navigation helper for `DropStagePicker`.
- **Entry points:**
  1. **`TaskHeader`:** Leading item in `.sf-task-meta` (adjacent to, never replacing, the MCP workflow chip). Editable interactive trigger on active managed and external tasks; read-only `WorkStageBadge` indicator (no button semantics) on archived tasks (omitted if unstaged).
  2. **Sidebar card overflow menu (`⋮` `TaskLifecycleMenu`):** Flush-left plain text item `Set stage` (no colored icon) on active managed and external tasks, aligned on the exact text axis of `Rename`, `Archive`, and `Delete permanently`. Choosing it opens `StagePickerPopover` anchored to the card action trigger while keeping the row action visible (`data-open`).
  3. **Workspace board card (`BoardCard`):** Direct clickable stage trigger kept as a separate interactive `<button>` from card navigation (`Set stage` on unstaged cards; stage icon + label chip on every staged card across all columns so cards stay visually consistent regardless of whether a category has one or multiple stages).

#### 2. Project-First Chats Sidebar (`FRQ.03`, `SCN.03`, `SCN.04`)

- **Header:** Preserves the exact two-row live header (`Search chats` + `Add project`; `Sort` + `Filters` toggle). No inline stage filter pills or board buttons are added to the sidebar.
- **Sorting, Serialization & Reconciliation:** Active view persists project sort (`subfleet:project-sort`) and within-project task sort (`subfleet:task-sort`, defaulting to `stage`). Archive view keeps `Projects: Latest chat` / `Projects: A–Z`, with creation order within each project. `fetchTasks` explicitly serializes multi-select `stage` via repeated `URLSearchParams.append('stage', value)` (omitted when empty), and `fetchBoard` explicitly serializes `include_unstaged=false` when false. The TanStack Query key includes canonicalized sorted `stages`, `projectSort`, effective `taskSort`, and effective `parkedLast`. Whenever `selectedStages` contains any non-`"none"` stage ID, `useWorkStages` stays enabled even after the Filters drawer closes; on a successful fresh catalog load, `useChatList` prunes any deleted stage ID (preserving other selections and `"none"`, never clearing on pending/error and never exposing opaque IDs as labels).
- **Filters drawer:** Adds `StageFilterControl` (bounded `256px` searchable multi-select grouped by the four categories, per-category `Select all`/`Clear` operating strictly on the currently visible matching stages under search, plus `No stage` separated below matching categories by a horizontal divider) and `Fold waiting & on hold inside projects` checkbox (default `true`, stored in `localStorage` key `subfleet:fold-parked`; excluded from the active Filters badge count). Selecting one or more stages adds `1` to the Filters badge count and is cleared by `Clear filters`.
- **Parked folding, partial pages & visible order:** Active when `!archived && foldParked && debouncedSearch === '' && selectedStages.length === 0`. Within each project, `useChatList` partitions loaded cards into non-parked (`active`, `research`, `unstaged`) and parked (`waiting`, `on_hold`), applying `projectLimit = 6` to non-parked cards (with the selected-chat slot exception preserved within its eligible partition) and computing both hidden activity indicators and the exact flattened `sections.visible` order used by `useTaskLifecycle` for nearest-visible-neighbor selection on archive/delete. Below active cards, when parked cards exist or `(group.waiting_count + group.on_hold_count) > 0`, renders one collapsible `Waiting & on hold` summary row showing compact per-category icon counts (persisting per-project expansion in `localStorage` key `subfleet:expanded-parked-projects`). When expanded and `loadedParked < serverParked` (including zero loaded parked cards when split by a server page boundary), renders an inline partial-load continuation control (`Load more` showing remaining count, pending spinner, and error retry wired to the list's `fetchNextPage`, excluded from `sections.visible`). Text search or any explicit stage filter bypasses folding so matching parked tasks render directly expanded.
- **Card metadata:** `.sf-card-meta` renders only when a task has an active `workflow` (giving `WorkflowBadge` the full single-line width). `.sf-card-time` keeps the creation timestamp left-aligned and renders at most one compact `WorkStageBadge` (`12px` category icon + truncated stage name with `title`) alongside any `ActiveSubagentCount` right-aligned so stage assignments never shift card height or compete with active workflow names.

#### 3. Temporary Full-Width Workspace Board Overlay (`FRQ.04`, `FRQ.05`, `SCN.01`, `SCN.02`, `SCN.05`, `SCN.08`)

- **Trigger & eager shell frame:** `26×26px` ghost `IconButton` in `TopBar` with a vertical divider to the left of `Reload config`: `[Board] | [Reload] [Settings] [Theme] | [Chats] [Activity]`. `MonitorShell` owns `boardOpen`, renders an eager focusable `.sf-board-frame` positioned over `.sf-work` (`z-index: 4`, above review/shade/floating panels, updating `.sf-float:last-child` to an explicit right-panel class so sibling ordering never shifts the floating Activity drawer), applies `inert` to underlying `.sf-work` siblings and shade while leaving `TopBar` and `.sf-board-frame` interactive, pauses automatic unread-outcome acknowledgment in `useOutcomes` for the covered chat, and marks the underlying `Timeline` covered.
- **Dismissal, Escape, and focus order:**
  1. Consumed events (`event.defaultPrevented`) and nested popovers/dialogs/menus/settings (`StagePickerPopover`, `DropStagePicker`, `ManageStagesModal`, `Popconfirm`, `TopBar` settings) handle `Escape` first.
  2. When no nested control is open and `boardOpen` is true, `Escape` closes ONLY the board (ahead of floating-panel and review Escape handlers) and returns focus to the `TopBar` board toggle button.
  3. Clicking `×` or re-clicking `[Board]` closes the overlay and restores focus to `[Board]`. Clicking a board card navigates via the normal task route, temporarily dismisses any narrow floating drawer (`panels.dismiss()`, never mutating saved dock preferences), and closes the board without adding `← Back` to `TaskHeader`.
  4. Both the `Suspense` loading frame and `ChunkErrorBoundary` recovery view mount inside `.sf-board-frame` with the same eager quiet-chrome `×` Close header button so slow imports and chunk errors remain dismissible via `×` and `Escape` without stranding the underlying chat. If moving a card removes its focused trigger from the source cell, focus moves to the board header/frame rather than falling to `document.body`.
- **Header & modes:** Left-to-right: board icon + title (`Workspace board` or focused project name, preserved even during a zero-match search), clearable board-scoped search input (independent of sidebar), `Unstaged` toggle button (`Unstaged <N>` when count > 0, always clickable so operators can expose `Unstaged` as a drop target even at 0; initial open uses `include_unstaged=true` and auto-reveals the column when `counts.unstaged > 0` without a second read, then respects explicit user toggles), searchable bounded project scope selector (`SearchSelect`: `All projects (<N>) ▾`, disambiguating duplicate names with paths), single `26×26px` sliders ghost button (`Manage stages`), vertical divider, and `26×26px` `×` Close ghost button.
  - All-projects mode renders sticky column headers (`[Unstaged]`, `Research`, `Active`, `Waiting`, `On hold`) and collapsible project swimlanes with quiet hover/focus-brightening `Focus project →` buttons, per-cell `+N more` (switches to focused project view), and bottom `Load more projects` when `has_more_lanes`.
  - Single-project mode renders full-height scrollable category columns (`min-height: 0; overflow-y: auto`) with default `cell_limit=100` and per-column `+N more` continuation via active `['board', 'column', ...]` queries.
- **Zero-jump horizontal drag-and-drop:** Uses native HTML5 drag events. Dragging a card dims it and highlights only valid target columns inside that card's own project row via existing cell CSS styling (zero DOM insertion, zero layout shift). Category columns with 0 configured stages are never highlighted and reject drops. Dropping on `Unstaged` clears the stage immediately; dropping on a 1-stage category assigns that stage immediately; dropping on a 2+-stage category opens `DropStagePicker` anchored at the drop cursor (`clientX`/`clientY`, viewport-clamped, falling back to cell rect) listing only that category's stages with instant search (when > 5 stages), `ArrowUp`/`ArrowDown`, `Enter` to assign first/highlighted match, and `Escape`/outside-click to cancel cleanly.

#### 4. Manage Stages Modal (`FRQ.01`, `SCN.06`)

- Opened exclusively from the Workspace board header's `Manage stages` icon button (lazy-loaded `ManageStagesModal` with its own `ChunkErrorBoundary` inside the board).
- Add form (name input + category select + primary `Add stage` button) with inline validation and duplicate-name error display.
- Four category sections (`Research`, `Active`, `Waiting`, `On hold`) with stage counts and `No stages` empty state when a category has 0 stages.
- Each stage row supports inline rename (commit on Enter/blur, revert on Escape), category reassignment dropdown, Up/Down `26×26px` ghost buttons (calling `PUT /work-stages/order`), muted active/archived usage count indicator, and destructive-hover `Delete` ghost button anchored to a `Popconfirm` (with `usePopconfirmEscape` so Escape closes only the confirmation, not the modal) displaying exact active/archived usage impact before calling `DELETE /work-stages/{id}`.

#### 5. Configuration

No `config.yaml` or environment variable changes are required.

## Performance and Resource Considerations

- **Startup payload & CSS isolation:** `WorkspaceBoardOverlay`, `BoardCard`, `DropStagePicker`, `ManageStagesModal`, and `board.css` are dynamically imported behind `React.lazy`, guarded in `web/vite.config.ts`, and verified against emitted startup CSS and the 140 KiB entry / 550 KiB combined Brotli JS+CSS startup budget (shared tokens, eager `.sf-board-frame` positioning, and lightweight badge/picker/filter helpers stay small in startup). `GET /api/v1/web/work-stages` and `GET /api/v1/web/board` are fetched strictly on demand, adding zero startup HTTP requests.
- **Database read path:** `taskNavigation` adds one indexed primary-key `LEFT JOIN work_stages` to the existing single-snapshot query; catalog sizes are tiny (typically 4–30 rows), adding negligible latency and memory.
- **Board transfer bounds:** `GET /api/v1/web/board` bounds lanes (`lane_limit`, default 30) and cards per cell (`cell_limit`, default 20 all-projects / 100 focused), omits `lane.unstaged` when `include_unstaged=false`, and continues full focused columns incrementally via `GET /api/v1/web/tasks`.

## Rollout and Data Migration

- Migration `027_work_stages.sql` runs automatically via Goose on daemon startup inside `sqlite.New` before accepting requests: creates `work_stages`, seeds the four default stages, and adds nullable `work_stage_id` columns (default `NULL`) and partial indexes to `orchestrators` and `workflow_runs`.
- Existing managed chats, external sessions, and standalone workflow runs begin unstaged (`NULL`) with zero data loss.
- No backward compatibility is required per project rules; schema downgrades remain guarded by existing Goose target-version checks.

## Security Considerations

No change to authentication, authorization, trust boundaries, secrets, or Antigravity credential isolation. Work-stage endpoints run on the existing operator-only Web Workbench mux under the existing loopback/cross-origin admission, CSP, `no-store`, and `nosniff` protections. All stage names are rendered as escaped React text nodes.

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *Dedicated `GET /api/v1/web/board` endpoint + `GetTasks` continuation:* Justified over reusing paginated `GET /api/v1/web/tasks` alone because flat offset/limit pagination splits projects and cannot return accurate per-category counts or complete swimlanes across 20+ projects without overfetching every task into the browser. `GetBoard` reuses `webmonitor`'s existing task-card projection helpers directly, while focus continuation reuses `GetTasks` under the `'board'` query family with zero extra board offset machinery.
  - *Separate `internal/domain/workstage`, `internal/usecase/workstage`, and `internal/repository/workstage` packages:* Justified by the repository's strict Clean Architecture layer boundaries and consumer-owned interfaces (`ifaceguard`), mirroring `workspace` and `lifecycle` with zero import cycles.
  - *Accepted limitations:* (1) Usage counts shown in the delete `Popconfirm` reflect the read snapshot and are not cross-tab locked through confirmation; stage deletion intentionally clears all references regardless. (2) Moving a card between offset reads on a live board can shift later offset pages; existing invalidation and reread are proportionate for a live single-owner workbench without snapshot tokens. (3) Concurrent valid reorders within the same category are last-writer-wins (`409` detects membership mismatch, not per-order version numbers).
  - *Omitted complexities:* No separate `/board` URL route, no stage replacement dropdown during deletion, no per-project stage schemas, no external DnD library, no new SSE event frame type, and no task-ID scan on catalog updates.
- **Overall assessment:** Total complexity is tightly proportional to RM31's scope; every new component directly serves a stated requirement without speculative abstractions.
- **Implementation discretion:** Exact spacing/border styling consistent with existing `sf-*` tokens, internal helper decomposition inside `WorkspaceBoardOverlay` and `StagePickerPopover`, optimistic vs. post-response mutation pacing (provided errors revert cleanly and surface inline feedback), and exact SQL query formatting inside `repository/workstage`.

## Open Questions

None. All preliminary PRD open questions (`QST.01`–`QST.04`), live-UI alignment items, and architectural boundary details are resolved above.

## References

- [problem.md](problem.md) — Observed problem statement (`PRM.01`, `PRB.01`–`PRB.03`)
- [terms.md](terms.md) — Work stages and Workspace board glossary
- [prd.md](prd.md) — Requirements (`FRQ.01`–`FRQ.06`, `NRQ.01`–`NRQ.03`) and critical scenarios (`SCN.01`–`SCN.08`)
- [mockup.html](mockup.html) — Conceptual interaction reference for stage pickers, board layout, and drag-and-drop
- [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) — Button hierarchy, quiet chrome, header anatomy, and dismissal rules
- [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md) — Timestamp formatting, icon vocabulary, card ordering, and truncation priority
