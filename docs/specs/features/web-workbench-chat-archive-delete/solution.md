# Technical Solution: Web Workbench Project, Chat, and Session Archiving and Deletion

## Problem Statement

See [problem.md](problem.md), [prd.md](prd.md), [terms.md](terms.md), and the approved conceptual mockup [mockup.html](mockup.html).

Operators need fast, safe lifecycle cleanup in Web Workbench across individual managed chats, external orchestrator sessions, and derived project groups:
- Separate reversible archiving (read-only Archive mode, instant `Undo` for idle single/project archives, immediate workspace activation on restore, and auto-unarchive on renewed external activity) from irreversible permanent deletion (individual items, entire projects across active and archived history, archived-only items of a project, and `Empty archive`).
- Stop and fully release Subfleet-owned managed chat processes and delegated subagent runtimes before archiving or deleting active work, while truthfully stating that external CLI processes and repository files on disk are never touched.
- Exclude archived items from active Workbench lists, unread outcome indicators, and default `sfw` / `/api/v1/projects` monitoring views, while keeping persisted state synchronized across open browser tabs and daemon restarts.

## Proposed Solution

The solution adds nullable archival timestamps (`archived_at_ms`) to root task records in SQLite, introduces a dedicated `internal/usecase/lifecycle` use case backed by atomic FK-safe deletion and force-release execution hooks, exposes REST endpoints defined in TypeSpec (`api/operator/main.tsp`), and extends the Web Workbench frontend with modular lifecycle menus, Archive mode, confirmation flows, and multi-tab reconciliation.

### 1. Data Model and Persistence (`020_task_archive.sql`)

A single Goose migration (`internal/repository/sqlite/migrations/020_task_archive.sql`) adds archival metadata without altering existing foreign keys or sequence allocators:
- `ALTER TABLE orchestrators ADD COLUMN archived_at_ms INTEGER;` (nullable; `NULL` = active, non-`NULL` = Unix milliseconds when archived; applies to parentless root orchestrators covering both managed chats and external sessions).
- `ALTER TABLE workflow_runs ADD COLUMN archived_at_ms INTEGER;` (nullable; applies to unowned standalone workflow runs where `session_id IS NULL AND orchestrator_id IS NULL`).
- Partial indexes for fast active/archived checks:
  - `CREATE INDEX orchestrators_archived ON orchestrators(archived_at_ms) WHERE parent_session_id IS NULL;`
  - `CREATE INDEX workflow_runs_standalone_archived ON workflow_runs(archived_at_ms) WHERE orchestrator_id IS NULL AND session_id IS NULL;`

No separate `projects` table is introduced. Projects remain dynamically derived from tasks using a single shared pure helper (`internal/pkg/projectid`), ensuring sidebar grouping and project-level lifecycle mutations always compute identical `project_key` values (including for the synthetic `Unknown project` group).

#### Complete FK-Safe Permanent Deletion

Because all 33 foreign keys in SQLite have `ON DELETE NO ACTION` with `PRAGMA foreign_keys = 1` enabled, permanent deletion of a set of root task IDs `T` runs inside one `BEGIN IMMEDIATE` transaction in `internal/repository/lifecycle`:

1. Resolve the complete ownership closure of `T`:
   - `all_orchs`: all `owner_id` from `task_owners WHERE task_id IN T` (includes root orchestrators and all recursively delegated child orchestrators).
   - `all_sessions`: all `sessions.id` where `orchestrator_id IN all_orchs`.
   - `all_runs`: all `workflow_runs.id` where `orchestrator_id IN all_orchs OR session_id IN all_sessions OR (id IN T AND orchestrator_id IS NULL AND session_id IS NULL)`.
   - `all_calls`: all `managed_calls.id` where `owner IN all_orchs OR caller_session IN all_sessions`.
   - `all_ops`: all `managed_operations.id` where `owner IN all_orchs`.
   - `all_managed_events`: all `managed_events.id` where `owner IN all_orchs`.
2. Delete dependent rows strictly before parents:
   1. `session_activity` matching `task_id IN T`, `caller_id IN all_orchs`, `session_id IN all_sessions`, `run_id IN all_runs`, `call_id IN all_calls`, or `managed_event IN all_managed_events`.
   2. `call_targets` matching `call_id IN all_calls` or `session_id IN all_sessions`.
   3. `managed_calls` matching `id IN all_calls`.
   4. `stop_members` and `stop_exclusions` matching `operation IN all_ops`.
   5. `managed_operations` matching `id IN all_ops`.
   6. `managed_members`, `managed_events`, `managed_attempts`, `managed_messages`, and `managed_image_blobs` matching `owner IN all_orchs`.
   7. `managed_conversations` matching `owner IN all_orchs`.
   8. `managed_chats` matching `orchestrator_id IN all_orchs`.
   9. `workflow_events` matching `run_id IN all_runs`.
   10. `UPDATE workflow_runs SET successor_id = NULL WHERE id IN all_runs OR successor_id IN all_runs` (clearing both outgoing and incoming successor links from surviving standalone predecessors), then `DELETE FROM workflow_runs WHERE id IN all_runs`.
   11. `turn_results`, `session_events`, and `execution_attempts` matching `session_id IN all_sessions`.
   12. `launch_reservations` matching `owner IN all_orchs`.
   13. Freeze all target ID sets (`all_orchs`, `all_sessions`, `all_runs`, `all_calls`, `all_ops`, `all_managed_events`) in memory before detaching parent links (since `task_owners` is a live recursive view), break the mutual cycle between `orchestrators.parent_session_id -> sessions(id)` and `sessions.orchestrator_id -> orchestrators(id)` with `UPDATE orchestrators SET parent_session_id = NULL WHERE id IN all_orchs`, then `DELETE FROM sessions WHERE id IN all_sessions`, then `DELETE FROM orchestrators WHERE id IN all_orchs`.

The `sequences` table is never decremented or deleted, so `orch-N` and `sf-N` identifiers are never reused after deletion.

### 2. Execution Teardown, Concurrency, and In-Memory Cleanup

#### Managed Chats, Delegated Subagents, and Three-Phase Lifecycle Teardown (`internal/usecase/execution/lifecycle.go`)

Normal Web `Stop` may intentionally retain an idle provider handle (`canRetainAfterStop`). Archiving and permanent deletion must never leave background provider processes, tmux panes, ACP log files, or Pi temp directories running for an archived or deleted task, while preserving intentional stop attribution (never recording user-requested `Stop & Archive` as an unexpected failure) and preventing races between inspection and final commit:

- **Three-phase lifecycle protocol** (short writer admission -> unlocked drain -> short conditional finalization):
  1. **Admission (short writer tx + execution guard)**: resolve exact target root IDs using the shared Workbench root/origin projection; inspect active work across managed chats, launch reservations, and delegated sessions (returning `409 WebActiveWorkConflict` immediately if `!stop_active` and active work exists); establish execution exclusions covering all admitted roots (for active managed roots, extend the existing stop admission/settlement owner in `repository/execution/stop.go` so `Stopping` state, `stop_exclusions`, queue hold, and generation checks are durably established before signaling — ensuring `chat_events.go` records a provider cancellation as intentional `Stopped` rather than `Failed` and prevents queued messages from advancing during drain; for all admitted roots, register a lifecycle exclusion guard preventing new `CommandChat`, `ReserveLaunch`, `CreateSession`, or concurrent restore/lifecycle mutations on those roots until finalization or abort).
  2. **Unlocked drain (`execution.Service.ReleaseTasks`)**:
     - Cancel any in-flight `pendingStart` launch reservations owned by any orchestrator in the admitted roots' `task_owners` closure.
     - In parallel, for managed roots: send `stopRequest{reply, forceClose: true}` to any live `chatActor` (skipping `canRetainAfterStop()`, draining any in-flight turn, settling/releasing durable state, closing `a.handle.Close()`, revoking the managed binding, exiting the goroutine, and waiting on `<-a.done` without holding `managedRuntime.mu`), or run existing actorless settlement when no actor is live (closing idle retained handles without inventing work).
     - In parallel, for delegated child sessions: send `stopCommand` (`stoppedBy = branch.User`) to all active (`starting`/`running`/pending attempt) or handle/runtime-retaining sessions (`runtime_json IS NOT NULL` or resident actor).
     - If any live handle or retained runtime fails to close/release, release this operation's lifecycle guard, keep recovery metadata intact, and return the real error without committing archive or deletion.
  3. **Conditional finalization (short `BEGIN IMMEDIATE` writer tx)**:
     - Re-verify preconditions under the writer lock: for `scope=archived` or `Empty archive`, filter to roots still having `archived_at_ms IS NOT NULL` (skipping any root restored concurrently by another tab or external hook); verify no newly promoted active/retained child sessions escaped drain.
     - Commit the archive timestamp update or atomic 20-table permanent deletion, then release the lifecycle guard.
- Reject managed chat mutations (`CommandChat`, `ChangeChat`, `Preview`/`Fence`) on archived chats by checking `orchestrators.archived_at_ms IS NOT NULL` inside `readChat` / `ChangeChat` and returning `chat.ErrArchived` (mapped to HTTP `409 Conflict`, including a `409` response variant on `getStopScope`).

#### Post-Mutation In-Memory Cleanup and Live Notifications

- After **permanent deletion** commits:
  - `execution.Service.EvictDeleted(sessionIDs)` triggers clean retirement and mailbox settlement of any remaining storage-faulted idle actors for deleted sessions in `s.resident` (not a raw map delete).
  - `live.Service.ForgetTasks(taskIDs, sessionIDs)` deletes entries from `chatFaults`, `faults`, and `hints`, records/broadcasts the deleted `taskIDs` for connected Web SSE clients (`tasks_deleted` event), signals `history[id]` subscribers for **both** deleted `taskIDs` and deleted `sessionIDs`, and broadcasts `wake` (`fleet_changed`).
  - `webfile.Service.RevokeOrigins(taskIDs, sessionIDs)` removes cached file-viewer grants whose origin matches a deleted task or session.
  - `workflow.Service.ForgetDeleted(sessionIDs, runIDs)` prunes matching entries from the in-memory `failures` ring.
- After **archive** or **restore** commits:
  - `live.Service.NotifyTasksChanged(taskIDs)` signals `history[id]` subscribers for the affected task IDs and broadcasts `wake` (`fleet_changed`).
- Open SSE streams:
  - Web task stream (`internal/repository/inspection/task_activity.go`, `internal/usecase/webmonitor/task_stream.go`): verify watched task existence even when `after == 0` so a deleted cursor-0 task emits `task_reset`; emit `tasks_deleted` carrying `{ task_ids: string[] }` on the fleet stream so every open tab immediately reconciles non-selected drafts, pending receipts, and cached queries without polling missing receipts indefinitely.
  - Operator history stream (`internal/usecase/operator/history.go`): when a live session tail wakes and `ReadEventPage` returns empty, re-check `FindHistoryBoundary`; if the session no longer exists, terminate the stream cleanly (`io.EOF`) and release its subscription (preserving direct history for archived sessions).

#### Auto-Unarchive on Renewed External Activity (`FRQ.13`)

In `internal/usecase/orchestrator` (`VerifyOrchestrator`, which serves all external MCP tools and `hook/restore`'s `restoreMain`):
- Extend the orchestrator registration lookup port (keeping SQL in `internal/repository/registration`) to resolve the root orchestrator via `task_owners` and report whether it is an archived non-managed root (`managed_epoch IS NULL AND archived_at_ms IS NOT NULL`), covering both direct external roots and authenticated delegated sessions under an external root (while never treating managed roots or their descendants as external).
- When archived, clear `archived_at_ms` through the shared restore persistence helper (ordered cleanly with the writer lock) and emit `NotifyTasksChanged([]string{rootID})` through an orchestrator-owned notification port only when a row actually transitioned from archived to active.
- Non-archived orchestrators perform no write. A restore write failure is returned as an internal error rather than being disguised as an invalid token; stale tokens for permanently deleted roots remain rejected with `InvalidOrchestratorToken`.

### 3. Visibility Filtering Across Monitoring Surfaces (`FRQ.16`)

- **Web Workbench tasks** (`internal/repository/inspection/tasks.go`, `internal/usecase/webmonitor/tasks.go`):
  - `visibleRoots` projects `archived_at_ms` from `orchestrators` (for managed and external roots) and `workflow_runs` (for unowned standalone runs).
  - `ListTasks` accepts `archived bool` (default `false`): returns active rows when `false` and archived rows when `true`. In the same pass over `ListTaskRows`, it computes `archived_count` (always) and `archive_matches` (when `archived == false` and `q != ""`, matching archived tasks with `matchesTask`).
  - `ReadTask` / `GetTask` returns `archived` and `archived_at` for both active and archived tasks so Archive mode can inspect full read-only history, activity, and worktree changes.
- **Unread outcomes** (`internal/repository/inspection/task_activity.go` `ListOutcomeRows`): exclude archived root tasks so archived items never surface unread dots or unseen counts in the active workspace.
- **Web Monitor projects & sessions** (`internal/repository/inspection/webmonitor.go`, `webmonitor_queries.go`): filter active root orchestrators (`ro.archived_at_ms IS NULL`) across project summary, roles, stats, group pages, and members (without mutating `rootSessionsAllCTE` globally, because archived task detail still reads sessions through it).
- **Operator / `sfw` views** (`internal/repository/inspection/operator.go` `ListOperatorSessions`, `internal/repository/workflow/operator.go` `ListOperatorRuns`): exclude sessions and workflow runs whose root orchestrator (`task_owners -> orchestrators.archived_at_ms`) or standalone run (`workflow_runs.archived_at_ms`) is archived, applying the filter before limits and aggregates without altering direct-history workspace predicates.

### 4. Clean Architecture Package Boundaries

```text
internal/pkg/projectid/            # Pure Key() and Identity() -> {Name, Path, IsGit} helpers (zero controller/usecase imports)
internal/controller/web/
  ├── interfaces.go                # Adds LifecycleUsecase and consumer-owned lifecycle DTOs/errors
  └── lifecycle.go                 # HTTP handlers mapping TypeSpec endpoints <-> LifecycleUsecase
internal/usecase/lifecycle/
  ├── interfaces.go                # Consumer-owned interfaces to storage, execution teardown, live hub, file grants, workflow failures
  ├── service.go                   # Service constructor and target resolution via shared Workbench root/origin projection
  ├── archive.go                   # ArchiveTask, RestoreTask, ArchiveProject, RestoreProject
  └── delete.go                    # DeleteTask, DeleteProject, EmptyArchive, ProjectSummary
internal/repository/lifecycle/
  ├── service.go                   # SQLite writer/reader repository implementing lifecycle.Store (reusing Workbench root/origin SQL)
  ├── archive.go                   # Transactional archive/restore SQL and target/active inspection
  └── delete.go                    # Transactional FK-safe closure resolution and deletion across all 20 dependent tables
```

All interfaces live at their consuming packages (`web.LifecycleUsecase` in `internal/controller/web`, `lifecycle.Store` / `lifecycle.Execution` / `lifecycle.Live` / `lifecycle.FileGrants` / `lifecycle.WorkflowFailures` in `internal/usecase/lifecycle`, and an orchestrator-owned notification port in `internal/usecase/orchestrator`), wired directly in `internal/app/service.go` with compile-time assertions and zero import cycles (verified acyclic 89-node graph).

### 5. Operator / Web HTTP API (`api/operator/main.tsp`)

All endpoints are declared in `api/operator/main.tsp` and generated via `task generate` (Go server/types + `web/src/api/schema.gen.ts`).

#### Additions to Existing Contracts
- `GET /api/v1/web/tasks` (`WebTasksResponse`):
  - Add `@query archived?: boolean` (default `false`).
  - Add `archived_count: int32` and `archive_matches?: int32` to `WebTasksResponse`.
- `WebTask` (used by both `WebTasksResponse` and `WebTaskResponse.task` as the single source of truth without duplicate top-level fields):
  - Add `archived: boolean` and `archived_at?: utcDateTime`.
- `GET /api/v1/web/tasks/{id}/stop-scope` (`getStopScope`):
  - Add `409` conflict response variant for archived tasks.
- `GET /api/v1/web/stream`:
  - Add `tasks_deleted` SSE event (`{ task_ids: string[] }`) alongside existing `fleet_changed` / `task_changed` / `task_reset`.

#### New Lifecycle Endpoints

| Method & Route | Purpose | Request / Query | Response |
|---|---|---|---|
| `POST /api/v1/web/tasks/{id}/archive` | Archive one task | Body `{ stop_active?: boolean }` | `200 WebTaskLifecycleResult` (`task_ids`, `archived`); `409 WebActiveWorkConflict` if active & `!stop_active`; `404` if missing |
| `POST /api/v1/web/tasks/{id}/restore` | Restore one task | — | `200 WebTaskLifecycleResult`; `404` if missing |
| `DELETE /api/v1/web/tasks/{id}` | Permanently delete one task | Query `stop_active?: boolean` | `200 WebTaskDeleteResult` (`deleted_ids`); `409 WebActiveWorkConflict` if active & `!stop_active`; `404` if missing |
| `GET /api/v1/web/projects/{projectKey}/summary` | Authoritative project counts (ignoring filters/pagination) | — | `200 WebProjectSummary` (`project`, `active_count`, `archived_count`, `running_chats`, `active_subagents`, `external_active_sessions`); `404` if empty/unknown |
| `POST /api/v1/web/projects/{projectKey}/archive` | Archive all active tasks of a project | Body `{ stop_active?: boolean }` | `200 WebTaskLifecycleResult` (exact archived `task_ids` for batch `Undo`); `409 WebActiveWorkConflict` if active & `!stop_active` |
| `POST /api/v1/web/projects/{projectKey}/restore` | Restore archived tasks of a project | Body `{ task_ids?: string[] }` (omit = all archived in project; set = exact batch `Undo`) | `200 WebTaskLifecycleResult` (`task_ids`, `archived: false`) |
| `DELETE /api/v1/web/projects/{projectKey}` | Permanently delete a project (`all` or `archived`) | Query `scope?: "all" \| "archived"` (default `"all"`), `stop_active?: boolean` | `200 WebTaskDeleteResult` (`deleted_ids`); `409 WebActiveWorkConflict` if active & `!stop_active` |
| `DELETE /api/v1/web/archive` | Empty entire archive | — | `200 WebTaskDeleteResult` (`deleted_ids`) |

**Race safety via `stop_active`:** Single-item idle clicks send `stop_active: false`. If the task became active between render and click, the daemon returns `409 WebActiveWorkConflict` carrying live `{ running_chats, active_subagents, external_active_sessions }`, prompting the frontend to open the `Stop & Archive` / `Stop & Delete` `Modal` instead of silently interrupting newly started work. Confirmed modals send `stop_active: true`.

### 6. Frontend Architecture (`web/`)

To avoid growing `Chats.tsx` or `MonitorShell.tsx` into oversized files, lifecycle UI and orchestration are modularized into focused components and a hook using existing Ant Design 6 primitives (`Dropdown`, `Popconfirm`, `Modal`, `notification`):

- **`web/src/components/FeedbackProvider.tsx`**:
  - Configures Ant Design notifications and messages for the workbench and standalone file viewer at top-center (`top: 44`), just below the top bar, without adding a layout wrapper.
- **`web/src/components/useTaskLifecycle.ts`**:
  - Owns archive, restore, delete, project summary fetch, `Empty archive`, and `Undo` behavior. Sends lifecycle notifications through `AntApp.useApp()` without setting placement locally.
  - Parses structured `409 WebActiveWorkConflict` counts (`running_chats`, `active_subagents`, `external_active_sessions`) via `web/src/api/client.ts` (`ApiError`) and automatically escalates an optimistic idle click into the stop-confirmation `Modal` with live counts.
  - **Restore activation & composer focus (`FRQ.15`)**: restoring a single item (from row `⋯`, archived bottom bar, or `Undo`) or a project (`Restore project`) switches sidebar mode to `active`, clears archive search filter, removes the target `projectKey` from `collapsed` if collapsed, invalidates `['tasks']`/`['task']`/`['outcomes']`, navigates to `/tasks/:restoredId` (for project restore: keeps currently inspected item if in the restored set, otherwise selects the first restored item), and stores a target-ID-scoped one-shot focus request consumed once the active snapshot and editor mount. When the restored managed chat's editor is editable (`!failed` and `work.ready`), it calls `editor.current?.focus()`; if the restored chat is a non-editable failed launch (`can_open && !can_send`), the focus request clears cleanly without silently launching a provider or lingering across navigation (and focuses the header recovery button if available).
  - **Neighbor selection fallback (`FRQ.10`)**: snapshots the exact rendered visible order from `useChatList` / `Chats` (respecting active collapse and six-row truncation) before invalidating; if the currently selected task ID is in the archived/deleted set, picks the nearest visible neighbor in the same project first, then nearest visible item in another group, or `/` if none remain.
  - **Single deletion reconciliation path**: invoked both on local deletion and on remote `tasks_deleted` SSE events / selected-task `404`. Calls `work.purgeTasks(ids)` on `useWorkbench` (clearing drafts, pending queue edits, pending stops, failed ops, and typing state for matching task IDs without touching unrelated or archived drafts), cancels and removes `['task', id]`, `['earlier', id]`, `['stopScope', id]`, and associated `['sessionDetail', ...]` queries from TanStack Query, clears scroll position entries in `MonitorShell`, and redirects cleanly if the currently inspected task or nested session was deleted.
- **`web/src/components/TaskLifecycleMenu.tsx`**:
  - Renders the `⋯` `Dropdown` for sidebar rows (`Rename` for active managed chats, `Archive`/`Restore`, `Delete permanently`), task header (`Archive`, `Delete permanently`), and project group headers (`Archive project`/`Delete project permanently` in Active mode; `Restore project`/`Delete archived` in Archive mode), keeping modal confirmation state outside disposable row components.
  - Anchors Ant Design `Popconfirm` for idle single-item deletes and opens Ant Design `Modal` (with `confirmLoading` during stop+commit) for active stops, project deletes, and `Empty archive`, keeping consecutive body paragraphs compact without changing the external-CLI and untouched-repository disclaimers.
- **`web/src/components/ArchivedBar.tsx`**:
  - Replaces `Composer` in `TaskActivity.tsx` whenever `snapshot.task.archived` is `true` (derived strictly from the confirmed task snapshot, not sidebar mode), showing the read-only notice, `Restore chat` / `Restore session`, and `Delete` (with anchored `Popconfirm`).
  - `TaskHeader.tsx`, `TaskActivity.tsx`, and `MonitorShell.tsx` (`BranchStop`) all gate off `useStop` (`stop-scope` preview), `Rename`, `Stop`, `Resume`, and header `⋯` whenever `snapshot.task.archived` is `true`, showing only the `Archived` badge in the header.
- **`web/src/components/Chats.tsx` & `web/src/styles.css`**:
  - Adds the pinned sidebar footer outside `.sf-scroll` only when `archived_count > 0`: `Archive` with a count badge in Active mode or a compact, content-sized `Empty archive` with a count badge in Archive mode.
  - Adds the Archive header bar (`← Back to chats`, `Archive` + count) and Archive-specific empty state (`Archive is empty` vs `No matching archived items` + `Clear search`).
  - Adds the `Q7` inline link (`N match(es) in Archive →`) at the bottom of `.sf-scroll` in Active mode whenever `search` is non-empty and `archive_matches > 0`; clicking switches to Archive mode preserving `search`.
  - Updates `.sf-group` in `Project` grouping to place a fixed-slot subtle `⋯` button alongside `+` (omitting `+` when `!project.path`) without shifting `.sf-group-indicators` (active/failed/unread badges from `ee10e71`).
  - Wraps each task card in `.sf-card-wrap` while migrating `[data-grouping="project"] > .sf-card` and adjacent card border rules to `.sf-card-wrap` so project indentation, borders, and in-place `<time>` -> `⋯` hover/focus swap preserve exact spatial stability.

### 7. Verification Strategy

- **Go unit tests (`!integration`)**: `internal/pkg/projectid`, `internal/usecase/lifecycle` (single/project archive, restore, batch undo, `409` active conflict, partial/failed stop abort, delete, empty archive), `internal/usecase/webmonitor` (`archived` filtering, `archived_count`, `archive_matches`), `internal/controller/web` handlers, `internal/usecase/orchestrator` auto-unarchive.
- **Go integration tests (`integration`)**: SQLite migration `020_task_archive.sql`, full FK-safe deletion across a maximally populated task graph (managed chat + messages + image blobs + attempts + operations + stop records + nested delegated subagents + workflow runs/events + calls + activity + standalone workflow run) verifying `PRAGMA foreign_key_check` passes and zero orphan rows remain; `sfw`/Operator/WebMonitor visibility filtering; `execution` force-close teardown of running/retained handles.
- **Frontend tests (`vitest` / Testing Library)**: row/header/project menus, Archive mode switch, `Q7` archive match hint, `Q8` `Empty archive`, restore-to-active navigation and project expansion, `Popconfirm`/`Modal` flows, `409` escalation, `404` remote delete cleanup, and neighbor fallback.
- **End-to-end tests (`tests/` with `itestkit`)**: full daemon HTTP + SQLite + SSE flows covering managed chat and external session archive/undo/restore, active stop-and-archive/stop-and-delete, external auto-unarchive on MCP/hook call, project-level archive/restore/delete (`scope=all` and `scope=archived`), `Empty archive`, restart persistence, and `sfw`/Operator visibility.
- **Rendered UI/UX verification**: Chromium visual inspection of the live built Workbench UI across active, collapsed-indicators, search hint, Archive mode, Popconfirm, and Modal states.

## Performance and Resource Considerations

- Archiving and restoring update 1–N root rows in a single indexed SQLite `BEGIN IMMEDIATE` transaction (< 5 ms for typical local developer datasets).
- Permanent deletion runs in a single transaction over indexed foreign-key columns and reclaims `managed_image_blobs` and event rows inside SQLite (no `VACUUM` needed per delete).
- `ListTasks` already loads all task rows in memory; adding `archived_count` and `archive_matches` reuses that single pass with zero additional database queries.
- Force-closing idle/running managed handles on archive or delete immediately frees background provider CLI processes, memory, and temporary files (`acp-logs`, Pi temp dirs) instead of keeping them resident.
- Active stop-and-archive / stop-and-delete interrupts members in parallel, bounded by the existing `releaseTimeout` (2 s per handle).

## Rollout and Data Migration

- Migration `020_task_archive.sql` adds two nullable columns (`archived_at_ms`) and two partial indexes via Goose on daemon startup. Existing rows default to `NULL` (active, non-archived), requiring no data backfill or manual intervention.
- `task generate` regenerates TypeSpec OpenAPI definitions, Go HTTP server bindings, and TypeScript API types (`web/src/api/schema.gen.ts`).
- `task build-web` rebuilds the embedded frontend bundle (`internal/controller/web/dist/`).
- No backwards compatibility constraints apply; no special deployment order beyond standard binary rebuild and daemon restart.

## Security Considerations

- All new endpoints live under `/api/v1/web/...` on the existing Web Monitor HTTP router, inheriting its loopback/LAN admission controls and listener separation (never exposing `/mcp` or `/api/v1/hooks/*` changes).
- Permanent deletion deletes the `orchestrators` row (and its `token_hash`), immediately revoking stale external bearer tokens for deleted sessions.
- Deleting a task revokes its in-memory `webfile` grants (`RevokeOrigins`), preventing previously issued file-viewer tokens for deleted sessions from remaining usable until TTL expiry.
- Neither archiving nor deletion performs any filesystem write or delete against user repository directories or worktrees.

## Overengineering and Overspecification Considerations

- **Direct HTTP responses instead of async operation polling receipts:** Idle archive/restore/delete completes quickly in SQLite, and active teardown runs parallel driver interrupts (bounded per handle by existing `releaseTimeout`, plus handle close/drain) with `confirmLoading` on Ant Design modals and `409 WebActiveWorkConflict` escalation. Adding a separate async polling receipt table and UI polling state machine would add substantial complexity without meaningful benefit for a local developer tool.
- **No permanent tombstone table for deleted creation `operation_id`s (accepted rare limitation):** Permanent deletion removes `managed_operations` rows belonging to the deleted chat. In the rare race where Tab A's `+ New` HTTP response was lost over the network, Tab B permanently deleted that newly created chat, and Tab A later retries the original creation request, the daemon will treat it as a fresh empty chat creation rather than maintaining an unbounded permanent tombstone table of deleted operation keys.
- **`internal/pkg/projectid` extraction:** Justified because both `internal/usecase/webmonitor` and `internal/usecase/lifecycle` must compute identical opaque `project_key` values (including for `Unknown project`) without creating a cross-usecase dependency or duplicating hashing logic; it stays strictly pure (`Key`, `Name`, `Path`, `IsGit`) without importing controller or usecase types.
- **Dedicated `internal/usecase/lifecycle` and `internal/repository/lifecycle` packages:** Justified because lifecycle cleanup spans both managed chats and external/standalone tasks (unlike `internal/usecase/workbench`, which is managed-command-specific) and owns multi-table cascading deletion with a distinct change reason.
- **Details deliberately left to implementers:** Exact SQL CTE phrasing inside `internal/repository/lifecycle`, internal helper decomposition inside `useTaskLifecycle.ts`, exact Ant Design token/spacing tweaks matching existing `styles.css`/`workbench.css`, and test fixture construction details.

## Open Questions

No open questions.

## References

- [Problem Statement](problem.md) - Observed problem and scope boundaries.
- [PRD](prd.md) - Approved functional/non-functional requirements and critical scenarios (`FRQ.01`–`FRQ.17`, `SCN.01`–`SCN.11`).
- [Feature Glossary](terms.md) - Domain terminology for Archive, permanent deletion, and project groups.
- [Conceptual Mockup](mockup.html) - Approved interactive UI layout and flows.
- [Subfleet Roadmap](../../../roadmap.md) - Roadmap entry `RM15`.
