# Technical Solution: Web Workbench Unified Visual Interface Rebuild

## Problem Statement

See [problem.md](problem.md), [terms.md](terms.md), [prd.md](prd.md), and the approved conceptual visual reference [mockup.html](mockup.html).

Web Workbench currently combines conflicting visual weights, header layouts, stream scroll controls, session ownership rules, tool expansion layouts, and queue/attachment mechanics across Main Chat, External Sessions, Subagent Detail, Diff View, File Viewer, and Archive, while loading and rendering complete Subagent Detail histories without pagination or virtualization:

- Routine controls mix borderless icon buttons, framed text buttons, and overloaded arrows (`←`/`→`); drilled-in Back/Close placement and File Viewer fallback headers conflict; Top Bar sidebar toggles sit at opposite corners; and Subagent Detail headers print verbose parent descriptions alongside duplicate initiator labels (`PRM.01`, `FRQ.01`–`FRQ.04`).
- Main Chat injects `↓ Latest` into headers while Subagent Detail renders a `TRANSCRIPT (<N> ENTRIES)` bar; Subagent Detail transfers and mounts the entire session transcript without virtualization and refetches full history on metadata updates; and neither stream supports jumping directly to the true beginning of a paginated history (`PRM.02`, `FRQ.05`–`FRQ.07`).
- Main Chat mixes child subagent workflow transitions and grandchild events upward, hides routine External Session waits, and silently folds subagent completions, while External Sessions lack a verified `subagent_stop` record and Subagent Detail omits direct-child `Finished` settlements; distinct domains reuse ambiguous icons or ad-hoc pills, workflow grounds render as bordered pills, and rows mix `·` and `:` separators (`PRM.03`, `FRQ.08`–`FRQ.11`).
- Consecutive intermediate reasoning/tool bursts bury key milestones at top level, and expanded tool calls wrap headers, duplicate flattened details, mix scalar and long arguments, and render unbounded outputs (`PRM.04`, `FRQ.12`–`FRQ.15`).
- Queue editing mounts attachment and Save/Cancel controls in the shared `Queue` header with no queue collapse and an uncapped CodeMirror editor; composer and queue attachments use mismatched tile sizes, overlapping corner remove buttons, and raw MIME validation text (`PRM.05`, `FRQ.16`–`FRQ.18`).
- Overlapping planned specifications and guidelines contradict newer UI conventions (`PRM.06`, `FRQ.19`).

## Proposed Solution

### Architecture Overview

The rebuild establishes one clean, symmetrical architecture spanning the Operator API contract, Go daemon backend, and Web Workbench SPA with zero new third-party dependencies, zero SQLite schema migrations, and zero backward compatibility shims:

1. **Symmetrical Cursor-Paginated Operator API (`api/operator/main.tsp`):** Both `GET /api/v1/web/tasks/{id}` and `GET /api/v1/sessions/{id}` adopt one bidirectional cursor pagination contract (`before`, `after` with `after=0` head-window lookup, `limit`, `has_before`, `has_after`), strict current-agent ownership boundaries with shared `WebChildSettlement` payloads for direct children, verified `subagent_stop` journaling for External and Managed/Nested callers, `WebSessionSummary.transcript_cursor` for zero-refetch metadata overlays, `SessionDetailResponse.active_turn`, allowlisted Main Chat tool-argument file links, and self-contained `WebSessionActivity` rows carrying an index-free `SessionTranscriptEntry` keyed by immutable `(cursor, slot)`.
2. **Disjoint-Interval Bounded Backend Projection and Clean Layering:** Existing Clean Architecture import directions stay strictly intact: `internal/usecase/webmonitor` imports `internal/controller/web` (implementing `MonitorUsecase`) and `internal/usecase/transcript`; `internal/repository/inspection` imports `internal/usecase/webmonitor` (implementing `SessionQueryRepository` and its transaction-bound snapshot reader); `internal/usecase/webfile` imports `internal/usecase/webmonitor` (implementing `FileGrantIssuer`); `internal/usecase/mcp` journals `subagent_stop` through `internal/repository/execution`; and `internal/app` wires all adapters at composition time.
3. **Unified Frontend Stream Engine and Shared Visual Primitives:** Main Chat (`History.tsx`) and Subagent Detail (`TranscriptView.tsx`) share `<Virtuoso>` rendering (including flattened virtualized expanded step groups), cursor-aware scroll tracking and auto-follow, symmetrical underfill handling, generation-fenced disjoint head-window reconciliation, symmetrical floating `↑`/`↓` navigation (`FloatingScrollNav`), full-membership step grouping (`stepGroups.ts` + `StepGroupRow`), and overflow-measured bounded payloads (`BoundedPayloadBlock`), alongside presentational `ViewHeader`, shared `Stop.tsx` ghost control, extended `EntityIcon`, unified `·`-separated event rows, CodeMirror-backed inline `Queue` edit cards with file-only `@` mentions, and uniform `72×54px` attachment tiles.

```mermaid
flowchart LR
  subgraph API["Operator API (api/operator/main.tsp -> api/operator/, api/operator/webapi/)"]
    TaskAPI["GET /api/v1/web/tasks/{id}\nbefore | after | limit"]
    SessAPI["GET /api/v1/sessions/{id}\nbefore | after | limit"]
    StreamAPI["GET /api/v1/web/stream\nSSE task_activity + task_changed"]
  end

  subgraph Backend["Go Daemon Runtime Call Flow (imports point to consumer ports)"]
    MCP["usecase/mcp\nJournal subagent_stop"]
    ExecRepo["repository/execution\nCall journal writes"]
    Ctrl["controller/web\nValidation & DTO mapping"]
    UC["usecase/webmonitor\nLogical/disjoint-interval projection,\nvisibility & page cut"]
    Proj["usecase/transcript\nPure in-memory Projector"]
    InspRepo["repository/inspection\nSingle-tx SQLite read snapshot"]
    Grants["usecase/webfile\nEmitted-slice file grants"]
  end

  subgraph Frontend["Web Workbench SPA (web/src)"]
    State["state/\nuseTask, useSessionDetail,\nuseWebStream, stepGroups, useReview"]
    StreamUI["Shared Stream Primitives\nFloatingScrollNav, StepGroupRow,\nBoundedPayloadBlock, EntityIcon"]
    ChromeUI["Shared Chrome & Input\nViewHeader, Stop, TopBar,\nQueue, DraftEditor, Composer, Attachments"]
  end

  Frontend -->|HTTP/SSE| API
  API -->|calls| Ctrl -->|calls| UC
  UC -->|calls port| InspRepo
  UC -->|calls| Proj
  UC -->|calls port| Grants
  MCP -->|calls port| ExecRepo
```

*(Note: Existing cross-cutting seams such as `internal/usecase/transcript` being shared by `webmonitor` and `watch` and `internal/controller/mcp` wire usage are retained unchanged; refactoring those unrelated packages is outside this rebuild's scope.)*

---

### 1. Operator API and TypeSpec Contract (`api/operator/main.tsp`)

All custom REST contract changes are authored in `api/operator/main.tsp` and regenerated via `task generate` (updating `api/operator/openapi.yaml`, `api/operator/types.gen.go`, `api/operator/client.gen.go`, `api/operator/server.gen.go`, `api/operator/webapi/server.gen.go`, and `web/src/api/schema.gen.ts`). No backward compatibility is preserved for prior endpoint shapes. Existing `has_more` fields on task **list** (`GET /api/v1/web/tasks`) and project session list (`GET /api/v1/projects/{projectKey}/sessions`) remain unchanged.

#### 1.1 Symmetrical Bidirectional Pagination (`GetTask` and `GetSessionDetail`)

Both `GET /api/v1/web/tasks/{id}` (`GetTask`) and `GET /api/v1/sessions/{id}` (`GetSessionDetail`) share one query parameter contract validated via a shared presence-aware parser (`after=0` is distinct from omission):

- `before?: int64` (`@minValue(1)`): return a page of visible items strictly older than `before` (`cursor < before`), ordered chronologically ascending.
- `after?: int64` (`@minValue(0)`): return a page of visible items strictly newer than `after` (`cursor > after`), ordered chronologically ascending. Passing `after=0` loads the true head window from the earliest committed item.
- `limit?: integer` (`@minValue(1) @maxValue(200)`, default `50`): target number of **visible logical timeline items** in the page.
- **Validation errors (`400 Bad Request`):** supplying both `before` and `after`, `before <= 0`, `after < 0`, or `limit` outside `1..200`.
- **Default (live tail):** omitting both `before` and `after` returns the newest visible page (`has_after: false`).

**Page unit, atomic boundaries, and exact directional flags:**

- **Subagent Detail (`GetSessionDetail`):** counts visible `WebSessionActivity` items. All items sharing the same `cursor` (different `slot` values) form an indivisible cursor group and are never split across a page boundary: if the `limit`-th visible item shares its `cursor` with additional slot(s), all slots of that cursor are included so the caller's next `before=first.cursor` or `after=last.cursor` strictly advances past all returned slots.
- **Task Timeline (`GetTask`):** counts **visible logical task items** (folding multi-chunk `delta` rows sharing `(attempt_id, item_id)`, pairing `turn_accepted` with `input_sent`, and pairing `tool_call`/`tool_result` sharing the same logical item, matching `taskHistory.ts`'s logical reduction, while excluding internal lifecycle kinds dropped by the UI from visible counts and edge flags). When a page cuts at the `limit`-th visible logical item, every raw activity row needed to represent the emitted logical items cleanly (including their predecessor content rows when a streaming answer or tool pair spans cursors) is included inside that single snapshot page, transitively closing overlapping multi-row logical item spans into an indivisible contiguous cursor cluster within the caller's exclusive `before`/`after` bound (which may exceed the target `limit` strictly as needed so no logical item is split and no interleaved visible row is skipped)—eliminating partial streaming answers on `after=0` and removing the unbounded backward `readPage` attempt-completion loop from `useTask.ts`. Raw incremental SSE (`task_activity`) retains per-fact delivery unchanged.
- `has_before: boolean`: `true` iff at least one **visible** logical item exists at a strictly smaller cursor before the returned page (`false` on `after=0` or when only hidden/internal items remain before the cut).
- `has_after: boolean`: `true` iff at least one **visible** logical item exists at a strictly larger cursor after the returned page (`false` on default live-tail requests or when only hidden/internal items remain after the cut).
- **Empty-page semantics:** if zero visible items exist past a requested `before` or `after` boundary, the response returns an empty slice (`[]`) with `false` in the exhausted direction (`has_before` or `has_after`) and accurate opposite-direction availability.

#### 1.2 Verified `subagent_stop` and Direct-Child Settlements (`WebChildSettlement`)

1. **Extend `WebActionTool` with `"subagent_stop"`:**
   - Verified delegation operations (`WebActionTool`) become `"subagent_start" | "subagent_send" | "subagent_stop" | "subagent_wait"`.
   - External orchestrators and Managed/Nested callers calling MCP `subagent_stop` record an authoritative invocation, single resolved owner-scoped target (`target_id`), and independent return through the call journal so External Sessions and Managed/Nested streams alike render `Stop · <role> · <description>` independently of operator UI stops and separately from chronological `Finished ·` rows.
   - Historical sessions recorded prior to this change cannot reconstruct unjournaled external stops retroactively; managed/nested native `subagent_stop` observations and `Finished ·` rows with plain `Stopped` remain rendered.
   - External orchestrators do not stream internal native tool calls to Subfleet, so External Sessions display recorded/observed activity (workflows, `Start`, `Send`, `Stop`, `Wait`, `Finished`, diagnostics), while `Setup` and read-only Subfleet queries appear wherever observed (Managed Chats and Subagent Detail).
2. **Shared `WebChildSettlement` model:**

```tsp
model WebChildSettlement {
  session_id: string;
  agent: string;
  description: string;
  prompt_number: int64;
  outcome: WebSessionOutcome;
  stopped_by?: string;
  /** Final text response when present; preserves explicit empty string across REST and SSE. */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  response?: string;
  /** Complete original error/diagnostic message for failed or stopped turns when present. */
  error?: string;
}
```

- Setting `x-omitempty: false` and `x-omitzero: true` on `response` matches `WebActionTarget.response` and `WebSessionDetail.response`, ensuring `mo.Some("")` encodes identically on both generated REST visitors and SSE `encoding/json/v2`.
- Attached as `child_settlement?: WebChildSettlement` on both `WebTaskActivity` (REST and SSE `task_activity`) and `WebSessionActivity`.

#### 1.3 Self-Contained `SessionDetailResponse`, Shared Entry Fields, Lossless Subject, and Main Chat Tool-Arg Links

1. **Single semantic entry definition shared across REST and SSE:**
   - Define `SessionTranscriptEntry` once with all semantic projected fields (`kind`, `hidden`, `turn_number`, `created_at`, `completed_at?`, `status`, `settlement?`, `event_kind?`, `outcome?`, `tool_name?`, `tool_server?`, `tool_state?`, `text?`, `detail?`, `subject?`, `result?`, `tool_args?`, `file_links?`, `workflow?`, `workflow_call?`, `subagent?`) **without `index`**.
     - `subject?: string` preserves the original uncollapsed driver-provided `ToolSubject` only when supplied and distinct from synthesized argument summaries (never conflating `Result` into `subject`), allowing the UI to render a lossless expanded body and sole outputs consistently without trying to reverse whitespace flattening on `detail`.
   - Define `TranscriptEntry` (used solely by `TranscriptPatch` inside `WebStreamTranscriptPatches` on standalone `GET /api/v1/web/stream?session=...`) by spreading `...SessionTranscriptEntry` plus stream-local `index: integer`. Standalone session SSE replay (`?session=...`, which the Web SPA does not open) is explicitly independent of paginated REST slices; child-only commits advance `transcript_cursor` and emit `session_updated` so standalone session SSE consumers know when to reconcile child settlements via REST.
   - `subfleet watch` (`/api/v1/sessions/{id}/events`) is completely unaffected.
2. **`WebSessionActivity` and `SessionDetailResponse`:**
   - `WebSessionActivity` removes `entry_index?: integer`, adds `slot: integer` (`@minValue(0)`, deterministic zero-based ordinal within the same `cursor` assigned in append order prior to visibility filtering), embeds `entry?: SessionTranscriptEntry`, and adds `child_settlement?: WebChildSettlement`.
   - For direct-child settlement rows in `SessionDetailResponse.history`: `seq` is `0`, `prompt_number` is `0` (child prompt lives inside `child_settlement.prompt_number`), `outcome` is omitted (child outcome lives inside `child_settlement.outcome`), and `kind` carries the child's settlement event kind (`turn_finished`, `steering_failed`, or `submission_failed`).
   - `SessionDetailResponse` removes the parallel top-level `entries: TranscriptEntry[]` array and adds `has_before: boolean`, `has_after: boolean`, and `active_turn?: int64` (starting `prompt_number` of the currently active unsettled run, omitted when no turn is actively running). `session.transcript_cursor` (inherited from `WebSessionSummary`) is the single authoritative transcript high-water mark for the response.
3. **`WebSessionSummary` (inherited by `WebSessionDetail`):**
   - Adds `transcript_cursor: int64`: the highest `session_activity.cursor` affecting that session's own activity (`a.session_id = s.id`), its own verified delegation call phases (`c.caller_session = s.id AND c.tool IN verifiedTools`), or its direct children's settlement events (`turn_finished`, `steering_failed`, `submission_failed`).
4. **Main Chat allowlisted tool-argument file links (`WebChatItem`):**
   - Add `tool_arg_links?: Record<TranscriptFileLink[]>` on `WebChatItem` (keyed by original argument key name, invariant under sorting) so Main Chat managed tool path arguments receive the exact same daemon-authorized `toolTargets` file grants as Subagent Detail (`SCN.06`), without widening path grants to arbitrary shell stdout or stderr.

---

### 2. Go Backend: Journaling, Single-Snapshot Pagination, and Disjoint-Interval Projection

All Go changes strictly honor Clean Architecture dependency direction (`internal/usecase/webmonitor` -> `internal/controller/web` & `internal/usecase/transcript`; `internal/repository/inspection` -> `internal/usecase/webmonitor`; `internal/usecase/webfile` -> `internal/usecase/webmonitor`). No `database/sql` types or generated wire types cross into `usecase/`, and no SQLite migrations are required.

#### 2.1 Centralized Verified Operations and `subagent_stop` Attribution (`internal/domain/delegation/`, `internal/pkg/subfleetmcp/`, `internal/usecase/mcp/`, `internal/repository/execution/`)

- **Single owner of verified delegation tools (`internal/domain/delegation/action.go`):**
  - Add `delegation.Stop = "subagent_stop"` and expose one shared helper (`delegation.IsVerifiedTool(tool string) bool` / `delegation.VerifiedTools()`) consumed by `internal/usecase/mcp/call.go` (unbound admission check), `internal/pkg/subfleetmcp/classify.go` (`IsVerifiedDelegation`), and `internal/repository/inspection/actions.go` (SQL filter) rather than maintaining three separate tool enumerations.
- **Stop target attribution without false acceptance (`internal/usecase/mcp/delegation.go`, `internal/repository/execution/call.go`):**
  - In `StopSubagent`, call `beginCall` (`Tool: delegation.Stop, LocalIDs: []string{localID}`) and `defer finishCall(...)`.
  - Resolve the owner-scoped single child session at admission and store `managed_calls.target_id` (leaving `target_attempt = NULL` and NOT emitting a synthetic `tool_effect` row!) so `Delegation.tsx` navigates cleanly via `target_id` for both running and already-completed cold stops, lookup failures for unknown targets preserve their error without binding a target, and `actions.go:110-125` never falsely associates `Stop` with an earlier turn's `TurnAccepted`.
- **Target-specific echo matching & unmatched native Stop preservation (`internal/pkg/subfleetmcp/facts.go`, `internal/usecase/transcript/tool.go`):**
  - Extend `subfleetmcp/facts.go` to extract target `session_id`/`local_id` for `subagent_stop` identically to `subagent_send`, so stopping one of two concurrent same-role children matches only the targeted echo.
  - In `internal/usecase/transcript/tool.go:108-116`, preserve structured `ParseSubagentCall` for unmatched native `subagent_stop` observations (when `p.verified.IsSome()`, still parse `subagent_stop` structurally and let `MatchInvocations` set `Hidden = true` only on corroborated echoes, never discarding distinct failure diagnostics).

#### 2.2 Single-Snapshot Read Port and Shared `transcript_cursor` Projection

1. **Transaction-bound snapshot reader (`internal/usecase/webmonitor/interfaces.go`, `internal/repository/inspection/`):**
   - Define a narrow consumer-owned `SessionReadSnapshot` interface in `internal/usecase/webmonitor/interfaces.go` and a `WithReadSnapshot(ctx, func(SessionReadSnapshot) error) error` method on `SessionQueryRepository`, asserted in `internal/repository/inspection/service.go`.
   - Inside `internal/repository/inspection/`, share query helpers parameterized by a minimal `dbtx` (`QueryContext`/`QueryRowContext`) interface so both pool-based standalone reads (`ReadEventPage`, `ReadTaskActivity`, `ReadSessionHistory` for session SSE) and transaction-bound `SessionReadSnapshot` reads share one SQL implementation without ever opening a second pool checkout inside the read transaction.
2. **Single shared `transcript_cursor` projection and comparator (`internal/repository/inspection/`, `internal/usecase/webmonitor/`, `internal/controller/web/`):**
   - Add `transcript_cursor` once at the shared session summary column/scanner path (`webSessionBaseColumns` + `scanWebSession` in `webmonitor_queries.go`, serving `taskSessions`, `webSessionQuery`, and `queryProjectSessionPageTx`), propagating through `SessionRecord`, `buildSessionSummary`, both controller DTO mappers (`WebSessionSummary` and `WebSessionDetail`), and `normalizedSessionSummary` (`internal/usecase/webmonitor/mapping.go`) so standalone `?session=...` SSE emits `session_updated` on child-only commits.
   - Scope the verified-call maximum strictly to `delegation.VerifiedTools()`. Compute direct-child settlement maxima using parent-first indexing (`orchestrators` via `registrations_by_parent` -> `sessions` via `UNIQUE(orchestrator_id, local_session_id)` -> `session_events` via PK `(session_id, seq)` -> `session_activity` via `UNIQUE(session_id, seq)`) or one grouped `GROUP BY parent_session_id` query for the task's sessions—never a fleet-wide `settlement_events` scan per session row.

#### 2.3 Strict Root Boundaries, Canonical Settlement Decoding, and Logical Task Pagination

1. **Separate scan direction from SSE phase streaming (`internal/repository/inspection/task_activity.go`, `actions.go`):**
   - Split `taskSlice`'s overloaded `forward bool` into explicit `direction` (`Backward` vs `Forward`) and `streamPhases bool`.
   - REST `GetTask` passes `streamPhases = false` (emitting `a.phase = 'tool_call'` with folded settled fields via `projectActions(..., false)`).
   - SSE `ReadTaskActivity` passes `direction = Forward, streamPhases = true` (emitting all phases clamped via `actionAt(action, item.Cursor)`). `ReadTaskActivity`'s cursor membership check (`task_activity.go:128-134`) stays unfiltered across the task so filtered child commits never trigger spurious resets.
2. **Strict root-only ownership (`FRQ.08`):**
   - Verified calls and failed non-verified journaled calls: `t.caller_session IS NULL`.
   - Workflow events: `a.run_id IS NOT NULL AND a.session_id IS NULL` (root runs only; `taskSessions` and `taskWorkflows` remain unfiltered across the tree for `Activity` and `SessionHeader`).
   - Direct-child settlements and unattributed `session_created`/`turn_accepted`/`turn_steered` fallbacks: `LEFT JOIN sessions cs ON cs.id = a.session_id` restricted to `cs.orchestrator_id = a.task_id`.
3. **Canonical `decodeChildSettlement` across all three reads (`internal/repository/inspection/history_record.go`, `task_activity.go`):**
   - Classify `Outcome` using the existing canonical `settlementOutcome` expression (`task_activity.go:31-35`: `turn_finished` outcome, `stopped` when explicit on candidate failure, otherwise `failed`—never missing on `submission_failed`).
   - Decode `StoppedBy`, `Failure.Message`/`Detail`, and fallback `Response` from `session_events.payload_json` via `decodeHistoryFacts`.
   - Recover exact `mo.Option[string]` `Response` (preserving `mo.Some("")` vs `mo.None[string]()`, which JSON v2 `omitempty` drops from `payload_json`) via `LEFT JOIN turn_results` **strictly gated on `x.kind = 'turn_finished'`** (never joining `submission_failed` by prompt number so a refused candidate can never inherit a later retry's answer).
   - Share this single conversion across `GET /api/v1/web/tasks/{id}`, SSE `task_activity`, and `GET /api/v1/sessions/{id}`.
4. **Single-snapshot logical item pagination, hidden-body stripping, and post-selection grants (`internal/usecase/webmonitor/tasks.go`, `task_projection.go`, `file_links.go`):**
   - Inside `WithReadSnapshot`, `GetTask` loads raw slices in the requested direction, caches `taskAttemptEvidence` per `attempt_id` across probe batches in the same read (avoiding repeated attempt-evidence queries), projects correlation visibility, and groups rows by logical item identity (`(attempt_id, item_id)` for managed items, `action.id` for verified calls, `(cursor)` for standalone rows).
   - Stop once `limit` complete visible logical items (with all predecessor/paired rows required to render them cleanly) AND 1 distinct visible lookahead logical item past the cut are identified (or exhausted); probe the opposite edge inside the same snapshot for `before` or `after > 0`.
   - Exclude bulky `hidden: true` bodies from paginated window responses (retaining only minimal correlation markers within `[firstVisibleCursor, lastVisibleCursor]` if needed, or omitting hidden entries outside raw SSE/diagnostic endpoints), and mint `FileOriginTask` grants **strictly after final page selection** (moving `fileLinks` out of `taskActivity` so lookahead and hidden rows never mint grants!). Extend post-selection link issuance to run the closed `toolTargets` allowlist on sanitized display arguments (`subfleetmcp.DisplayToolArgs`) of complete managed tool rows (`WebChatItem.tool_arg_links`).

#### 2.4 Disjoint-Interval Bounded Projection for `GET /api/v1/sessions/{id}`

Inside one `WithReadSnapshot` transaction:

1. **Lightweight snapshot metadata & unambiguous role fallback:**
   - Load `SessionRecord` (including `transcript_cursor`), enclosing task `cursor`, and `active_turn`: when durable `status == 'running'`, query the latest non-steered `turn_accepted` (`WHERE session_id = ? AND kind = 'turn_accepted' ORDER BY seq DESC LIMIT 1`) and verify no `turn_finished` exists at `seq > accepted_seq`; if none, `active_turn = Some(accepted.prompt_number)` (omitted otherwise).
   - Build `subagent_roles` fallback map strictly from **unambiguous** caller-local child mappings across `orchestrators WHERE parent_session_id = ?`: if two registrations under the same `parent_session_id` reuse a `local_session_id` with different `agent` roles, omit that ambiguous key from `subagent_roles` so native fallback never mislabels by row order (verified `WebAction` and `WebChildSettlement` always carry authoritative global `session_id` / `(owner, local_id)`).
   - Load lightweight per-prompt spans `(prompt_number, min_seq, max_seq, min_cursor, max_cursor)` using `coalesce(x.prompt_number, a.prompt_number)` (including `prompt_number = 0`), lightweight verified action headers `(id, invoked_cursor, caller_prompt)` (`caller_session = ? AND tool IN verifiedTools`), and lightweight direct-child settlement points `(cursor, child_session_id, child_seq)` without hydrating response/error bodies yet.
2. **Transitive merge into disjoint replay intervals:**
   - Sort prompt spans by `min_seq` and transitively merge any overlapping `[min_seq, max_seq]` spans into strictly disjoint contiguous intervals `I_k = { seqStart, seqEnd, minCursor, maxCursor, prompts }`.
   - Order all `I_k` intervals and standalone action/child-settlement cursor points chronologically by cursor.
3. **Bounded directional walk, finalize-before-cut, lossless subject/result, and lazy hydration:**
   - Walk backward (`after == None`) or forward (`after == Some(A)`) across intervals/points.
   - For each touched interval `I_k`:
     - Read events once in strict `seq` order via the snapshot's bounded `ReadEventPage` (`After = seqStart - 1`, `Upper = min(seqEnd, detail.LastEventSeq)`) and read `(seq -> cursor, settlement)` positions strictly for `[seqStart, seqEnd]`.
     - Load verified action correlation facts whose `CallerPrompt` is in `I_k.prompts` and apply `projector.SetVerifiedActions(...)` once before projecting `I_k`.
     - In `internal/usecase/transcript/tool.go`, populate `Entry.Subject` with the raw uncollapsed `facts.ToolSubject` when present and distinct from synthesized arg summary, keep `Entry.Detail` and `Entry.Result` unchanged on `transcript.Entry` for one-copy `subfleet watch` compatibility, mark moved sole outputs via internal `Entry.SoleResult`, and restore sole outputs into `SessionTranscriptEntry.Result` in `internal/usecase/webmonitor/mapping.go`.
     - Record append references `(cursor, seq, entryIndex, settlement)` during `Apply`, read finalized `projector.Entries()[entryIndex]` after finishing `I_k`, merge in-range actions (by `invoked_cursor`) and child settlements (by `cursor`) stably by `cursor`, and assign zero-based `slot` ordinals per `cursor` before visibility filtering.
   - Clip to the requested `before`/`after` bound, count visible items (suppressing hidden entries, routine `session_suspended`, empty `thinking`, and completed outcome-only own markers), keep same-cursor slots atomic, and probe for 1 visible lookahead item at a strictly distinct cursor in the requested direction (and opposite edge when `before` or `after > 0` is set, reusing already-projected touched intervals when possible).
   - **Strip hidden bodies & hydrate emitted slice only:** For `hidden: true` items kept inside `[firstVisibleCursor, lastVisibleCursor]`, omit heavy `text`/`result`/`tool_args`/`file_links` payloads (preserving diagnostic identity fields such as `kind`, `hidden`, `tool_name`, `tool_server`). Hydrate full `readActions` targets, `readWaitResponses` (scoped strictly to emitted `subagent_wait` call IDs), `decodeChildSettlement` payloads for emitted child rows, and `FileOriginSession` grants **strictly on the final emitted slice**.
   - Keep `ReadSessionHistory` used by standalone `?session=...` SSE untouched so session SSE retains its full action context.

---

### 3. Frontend Architecture, Shared Primitives, and UI Implementation (`web/src/`)

No new npm dependencies are added (`react-virtuoso` is already in `web/package.json`). Newly extracted components use per-feature stylesheets or CSS Modules (`*.module.css`) referencing existing `--sf-*` theme tokens.

#### 3.1 Quiet Chrome, Presentational `ViewHeader`, Shared `Stop.tsx`, and Right-Aligned Top Bar (`FRQ.01`–`FRQ.04`)

- **Presentational `ViewHeader` & `IconButton` (`web/src/components/ui/ViewHeader.tsx`):**
  - Standardizes `.sf-icon-btn` (`26×26px` borderless ghost icon button, subtle hover surface, `focus-visible` outline, mandatory `aria-label` + `title`) and quiet-to-danger delete styling (muted at rest, red on hover or open Popconfirm).
  - Row 1: optional leading `26×26px` ghost `←` Back -> `EntityIcon` -> single-line truncating title (`min-width: 0`) -> trailing `[Context Tools] | [Lifecycle or × Close]` (rendering the `1px × 16px` divider only when both groups coexist). Row 2: optional metadata strip.
  - Framed/filled buttons (`Primary`, `Danger`, `Secondary`) remain strictly reserved for dialogs/popovers, forms, and critical-path actions (`Send ↵`/`Queue ↵`/`Steer ↵`, `Save ↵`, `Cancel`, `Create chat`, `Resume chat`, `Retry launch`, `Restore`, `Reconnect`, destructive confirmations).
- **Shared Stop owner (`web/src/components/Stop.tsx`):**
  - Keeps sole ownership of `stopScope`, leaf `Popconfirm`, branch `Modal` review, pending/stopping receipt polling, and retry state; switches its trigger to the `26×26px` red ghost circle-stop icon (red spinner in the same fixed slot while stopping; `Stop` / `Stopping…` / `Retry stop` in `aria-label` + `title`), updating both Main Chat and Subagent Detail from one owner.
- **View header updates:**
  - `TaskHeader.tsx`: remove `↓ Latest`; convert `Archive` and `Delete` to `26×26px` ghost icons in the far-right lifecycle group; render `Stop.tsx` trigger alongside recovery actions in the context-tools group left of the divider (`Stop | Archive Delete`, matching [mockup.html](mockup.html) and [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md)); retain framed `Resume chat`/`Retry launch`/`Restore` and root workflow popover.
  - `SessionHeader.tsx` + `MonitorShell.tsx` (`BranchHeader`): leading top-left `26×26px` ghost `←` Back and trailing `Stop.tsx` trigger. Pass parent `agent` role and full `description` separately so the parent chip renders compact `↰ <parent agent>` with full description in `title`; omit duplicate initiator text whenever a parent chip is present. Lay out the metadata strip as a single non-wrapping flex track (`flex-wrap: nowrap`) where the working directory path span (`flex: 0 1 auto; min-width: 0; overflow: hidden`) embeds its leading `· ` separator so shrinking path to `0px` leaves zero orphaned double `· ·` while `EntityTiming` (`flex-shrink: 0`) stays unclipped.
  - `Changes.tsx` (`DiffView`): leading top-left `←` Back (`26×26px` ghost), `‹` / `›` chevron file steppers (`26×26px` ghost), `↻` Refresh (`26×26px` ghost), removing trailing framed `← Back`.
  - `FileViewerHeader.tsx` & `FileViewerDrawer.tsx`: `26×26px` ghost icons (`←`, `Copy`, `Download`, `↗`, `×`); always render trailing `×` Close alongside leading `←` Back whenever `onClose` is present; use identical `ViewHeader` (leading `←` + trailing `×`) in **both** query loading/error fallback AND lazy-chunk `ChunkErrorBoundary` fallback, preserving standalone return navigation.
  - `ChatListControls.tsx` (Chats Archive): leading `26×26px` ghost `←` Back before `Archive`.
  - `TopBar.tsx`: move `Chats` toggle to the right-aligned layout group alongside `Activity` after the `1px × 16px` utility divider (`Reload config`, `Settings`, `Theme` `|` `Chats`, `Activity`); filled pane icon with **no count badge** when open, outline pane icon + count badge **only** when closed and `count > 0` (with aligned accessible labels).
- **Responsive `< 920px` panel model (`usePanels.ts`, `MonitorShell.tsx`):**
  - Preserve existing `< 920px` dismissible overlay drawer behavior (`usePanels.ts`) with backdrop/Escape dismissal and keyboard focus restoration, driven by the right-aligned Top Bar `Chats`/`Activity` toggles; on desktop `>= 920px`, sidebars remain docked. Constrained center-pane truncation (as illustrated in `mockup.html`'s `760px` mode) is verified independently alongside real `< 920px` narrow overlay interaction.
  - All preserved Workbench controls enumerated in [prd.md](prd.md#preserved-existing-workbench-controls-non-regression-scope) remain intact.

#### 3.2 Symmetrical Floating Scroll Navigation, Window Reconciliation, Virtualized `TranscriptView`, and File Renewal (`FRQ.05`–`FRQ.07`)

- **Remove legacy scroll controls:** delete `↓ Latest` from `TaskHeader.tsx`, delete `.sf-transcript-toolbar` from `TranscriptView.tsx`, and replace the manual `"Earlier activity"` `<Button>` in `History.tsx` `Header` with an edge-aware loading indicator and inline error + retry banner (rendered even when zero rows are currently visible).
- **Shared `FloatingScrollNav` & symmetric underfill handling (`web/src/components/stream/`):**
  - Overlaid inside a `position: relative` viewport wrapper around `<Virtuoso>` in both `History.tsx` and `TranscriptView.tsx` (coordinating follow state cleanly through `TaskActivity.tsx` and `MonitorShell.tsx`).
  - Strict `FRQ.06`-compliant predicates (`SCROLL_THRESHOLD_PX = 20`):
    - `overflowing = hasBefore || hasAfter || (scrollHeight - clientHeight > SCROLL_THRESHOLD_PX)`
    - `atTop = !hasBefore && scrollTop <= SCROLL_THRESHOLD_PX`
    - `atBottom = !hasAfter && (scrollHeight - scrollTop - clientHeight <= SCROLL_THRESHOLD_PX)`
    - Bottom-center `↓` (`32×32px` circular elevated button): visible iff `overflowing && !atBottom`.
    - Top-center `↑` (`32×32px` circular elevated button): visible strictly iff `overflowing && !atBottom && !atTop` (**always hidden at the live tail `atBottom === true` and at the true top `atTop === true`**, matching `FRQ.06` and [mockup.html](mockup.html) with zero exception!).
  - **Symmetric bounded underfill and user-intent continuation (for long collapsed runs):**
    - When initial load, `jumpToTop`, `loadOlder`, or `loadNewer` produces a non-overflowing viewport (`scrollHeight <= clientHeight`) while more pages exist in the active direction (`hasBefore` at tail/backward, `hasAfter` at head/forward), automatically load at most 2 bounded continuation pages until the viewport overflows (never draining the whole history).
    - If a >150-item all-foldable run still collapses to a non-overflowing viewport after the bounded fill cap, intentional user input at either edge loads the next page cleanly without showing a manual text button or violating `↑`/`↓` rules:
      - Top edge (`scrollTop <= threshold && hasBefore`): upward wheel / `PageUp` / `ArrowUp` triggers `loadOlder()` (and `Home` triggers `jumpToTop()`).
      - Bottom edge (`bottomDistance <= threshold && hasAfter`): downward wheel / `PageDown` / `ArrowDown` triggers `loadNewer()` (preserving ordered middle traversal distinct from `↓` Jump to latest).
  - **Anchor stability:** Anchor scroll position by stable underlying member key (`itemKey` or `cursor:slot`) + intra-row pixel offset mapped to its rendered Virtuoso row/group. Adjust `firstItemIndex` by **rendered** Virtuoso row delta on prepend, reset origin and cached measurements on intentional disjoint jumps (`jumpToTop` / `jumpToLatest`), and suppress live-tail footer progress indicators while viewing a detached head/mid window (`hasAfter === true`).
- **Task Timeline window state, SSE transport handoff, and `Changes` refresh (`useTask.ts`, `taskHistory.ts`, `useWebStream.ts`, `useOutcomes.ts`, `Changes.tsx`):**
  - Separate four explicit fields in `TaskState`: `windowGen` (incremented on `jumpToTop`, `jumpToLatest`, `task_reset`, task change), `loadedBounds { firstCursor, lastCursor }`, `transportCursor` (the SSE `EventSource`'s monotonic resume watermark, initialized from the live tail's `snapshot.cursor` and **never rewound** to a historical head cursor!), and `snapshotCursor` + monotonic client request sequence `metadataSeq`.
  - Fence all async page completions by `(windowGen, expectedEdge)` to drop stale out-of-order responses.
  - **While detached (`has_after === true`):**
    - Never append new SSE frames past `loadedBounds.lastCursor`.
    - Reconcile keyed in-window wire updates strictly using existing wire fields (matching loaded rows in `[firstCursor..lastCursor]` by `cursor` + `itemKey(row)` for `hidden: true/false` retractions/restorations and diagnostic amendments, and by loaded `action.id` for action phase updates, reusing `taskHistory.ts:319-349`—never testing a non-existent `row.update` field!).
    - `task_changed` metadata reads use `limit=1` to update `chat`, `task`, `sessions`, `workflows`, and `snapshotCursor` only while leaving settled detached `timeline` windows intact (skipping any backward gap-fill loop). If a detached window still holds an unsettled mutable row (an unreturned `action`, or a native Subfleet/failed tool belonging to a still-active or newer-than-summary managed attempt) when a subsequent commit advances `cursor` after a fresh/reconnected stream cut, revalidate that bounded edge slice once in place until settled.
    - On SSE **reconnect** while detached: refetch task metadata, resume SSE from the fresh `snapshot.cursor` (never rewinding to the historical head edge), and mark the detached window `dirty` so any loaded mutable action/row in the visible window revalidates via one bounded page read at the visible edge.
  - **Clean reattachment (`jumpToLatest` or `loadNewer` reaching `has_after === false`):**
    - Retire/fence the prior window generation (`windowGen++`), apply the fresh tail / final forward page at `page.cursor`, reconcile any loaded mutable rows if `dirty`, and synchronize SSE transport cleanly from `page.cursor` (reopening `EventSource` only if `transportCursor` lagged behind or disconnected; deduplicating any racing frames `> page.cursor` by cursor/itemKey).
  - **Window-independent `Changes` refresh (`useOutcomes.ts`, `Changes.tsx`):**
    - Expose the selected task's raw subtree outcome cursor from `useOutcomes` (`ListOutcomeRows`) directly to `useCheckout` in `Changes.tsx` (without adding a second query or tying `Changes` to unread badge acknowledgement), decoupling `Changes` auto-refresh from the visible timeline slice.
- **Virtualized Subagent Detail, equal-cursor fault ordering, and `dirtyBeforeCursor` reconciliation (`sessionCache.ts`, `useSessionDetail.ts`, `TranscriptView.tsx`):**
  - Migrate `TranscriptView.tsx` to `<Virtuoso>` (removing obsolete Ant Design Collapse CSS only after porting active row/status/disclosure styling).
  - Track in `SessionDetailCache`: `history` keyed by `${row.cursor}:${row.slot}`, `has_before`, `has_after`, `active_turn`, `windowGen`, `reconciledCursor`, `dirtyBeforeCursor?: number`, `metadataSeq` (monotonic client request counter ordering equal-cursor live-fault samples!), and `session` (`WebSessionDetail`).
  - Delete `useSessionDetail.ts:41-53` (unconditional full refetch on re-entry).
  - **Equal-cursor metadata freshness & full-subset replacement (`useRefreshSessionDetail`):**
    - Ignore stale task summaries whose `summary.transcript_cursor < cached.session.transcript_cursor`, or whose client `metadataSeq` predates the latest applied authoritative read at equal `(taskCursor, transcriptCursor)`.
    - When `summary.transcript_cursor === cached.session.transcript_cursor` from a newer authoritative read (such as a live `write_fault` appearing or clearing at the same cursor), replace the **complete** `WebSessionSummary` subset explicitly (clearing absent optional `write_fault`, `failure`, `stopped_by`, `outcome`, `last_turn_at`, `last_activity_at` while preserving `WebSessionDetail`-only fields) with **zero HTTP requests**.
  - **Single window-aware reconciliation operation when `summary.transcript_cursor > cached.reconciledCursor` (used uniformly for live ticks, reconnect, `Stop.tsx` invalidations, Retry, and forward reattachment):**
    - **If detached (`cached.has_after === true`):** overlay `summary` metadata, set `dirtyBeforeCursor = cachedLastCursor + 1` (never claiming the detached body is reconciled!), and if the currently visible viewport contains an unsettled pending item or reconnect/reset occurred, revalidate the current 50-item viewport window (`before = visibleEnd + 1 & limit = 50`) without jumping away from the user's reading position.
    - **If attached (`!cached.has_after`):** fetch one bounded tail page `GET /api/v1/sessions/{id}?limit=50`:
      - If `freshTail` covers the whole loaded window (`!freshTail.has_before` or `freshTail[0].cursor <= cachedFirstCursor`), replace the window, clear `dirtyBeforeCursor`, and set `reconciledCursor = freshTail.session.transcript_cursor`.
      - If `freshTail` overlaps an older retained prefix (`freshTail[0].cursor <= cachedLastCursor`): replace `[freshTail[0].cursor..end]` verbatim (handling key disappearances, hidden retractions, whole cursor groups, empty tails, and updated `active_turn`) and set `dirtyBeforeCursor = freshTail[0].cursor`. Whenever the user scrolls into `< dirtyBeforeCursor` (or immediately if the currently visible viewport intersects `< dirtyBeforeCursor`), revalidate the intersecting 50-item window once in one bounded request (avoiding per-row HTTP loops and avoiding wasted fetches for off-screen pages!).
      - If `freshTail[0].cursor > cachedLastCursor` (burst > 50 items): if auto-following at tail, replace with `freshTail` (`has_before=true, has_after=false`, `dirtyBeforeCursor = undefined`); if scrolled up reading earlier rows, preserve the reading window untouched, set `has_after = true`, `dirtyBeforeCursor = cachedLastCursor + 1`, and apply `freshTail.session` metadata only!
    - On forward `loadNewer` reaching `has_after === false` when `dirtyBeforeCursor` is set, clear `dirtyBeforeCursor` only after any visible dirty prefix segment has been revalidated.
- **Typed File Viewer identity & clickable managed tool-arg links (`linkText.tsx`, `ToolArgumentsList.tsx`, `History.tsx`, `TranscriptEntryBody.tsx`, `useReview.ts`, `FileViewerDrawer.tsx`, `useSessionFiles`, `useTaskFiles`):**
  - Thread typed source identity (`session: { cursor, slot, argKey? }` or `task: { cursor, item, argKey? }`, normalizing omitted `slot` to `0`, using argument key name `arg=<key>` invariant under sorting) across prose, Markdown, thinking, and tool arguments on **both** Main Chat and Subagent Detail (wire `WebChatItem.tool_arg_links` into `History.tsx` -> `ToolArgumentsList.tsx` as part of Step 2 so both surfaces are clickable and testable before Step 3 layout work!).
  - Update `fetchTask(id, { before?, after?, limit? }, signal)` and `fetchSessionDetail(id, { before?, after?, limit? }, signal)` (updating all callers including `useReceiptPolling.ts:61`).
  - `FileViewerDrawer.tsx` and lazy per-row `useSessionFiles` / `useTaskFiles` resolve missing-from-cache entries and renew expired grants via `before=source+1&limit=5`, matching exact origin, `(cursor, slot)` / `(cursor, item)`, `argKey`, and `raw_target`, and patching **only** the matched entry's `file_links` / `tool_arg_links` in cache (never replacing the stream window). Remove eager whole-transcript `useLinkedEntries(visibleEntries)` from `MonitorShell.tsx:141-142`.

#### 3.3 Strict Domain Icons, Unified Event Grammar, Virtualized Step Groups, and Lossless Tool Expansion (`FRQ.08`–`FRQ.15`)

- **Extended `EntityIcon.tsx` (`FRQ.09`):** Add `setup`, `system`, and `steps` `16px` SVG icons (12 kinds total, sharing corner call-state badges including the pulsing blue running badge on active step groups) plus a calmer `subtle?: boolean` tone for read-only Subfleet queries (`workflow_inspect`, `workflow_find`, `workflow_list`, `subagent_status`, `subagent_list`).
- **Unified Event Grammar & Delegation State (`Delegation.tsx`, `WorkflowEventBody.tsx`, `SubagentCallBody.tsx`, `History.tsx`, `TranscriptView.tsx`, `taskHistory.ts`):**
  - Remove child-workflow wrappers (`sf-subagent-step`, workflow role pills, `Open subagent` inside workflow details), remove silent `turn_finished` folding and `latestUnsettled` coupling from `taskHistory.ts`/`History.tsx`, and remove the External Session wait filter from `History.tsx`.
  - Branch on `row.child_settlement` **before** generic lifecycle filters in both `History.tsx` and `TranscriptView.tsx`.
  - Use explicit `switch (action.tool)` in `Delegation.tsx` covering `Start ·`, `Send ·`, `Stop ·`, and `Wait ·`, deriving action `pending` strictly from `action.returned === undefined`.
  - Render `Finished · <role> · <description>` identically across all streams from `child_settlement` (outcome icon including the [stopped corner square](../../../guidelines/ui-time-and-metadata.md#5-entity-icons-session-boundaries-lifecycle-status-and-row-grammar) for a stopped settlement, plain muted `Stopped` without actor attribution, clickable target without nested `<button>`, and expandable `BoundedPayloadBlock` for `response`/`error` when non-empty).
  - Unify verified `Wait` (`row.action`) and typed native `Wait` (`row.subagent` / `entry.subagent`) rows onto shared `WaitDetails` + `BoundedPayloadBlock` (collapsing repeated roles `coder ×2, behavior-assessor`, omitting single-target launch description on collapsed row, preserving `response` presence only where supplied); generic unmatched Monitor `subagent_wait` entries without `entry.subagent` remain generic `Tool` rows per existing projector behavior.
  - Render workflow transitions identically as `<workflow_id> · <from> → <to>` + optional plain secondary ` · <ground>` (Tier 3 truncation priority, no bordered pill) + optional muted ` · <basis/reason>` (Tier 4).
  - Render system/diagnostic rows identically with `<EntityIcon kind="system" />` + `Diagnostic · <summary>` (no `<Tag>` / `.sf-pill`), and standardize `·` separators everywhere (eliminating `:` between role and description).
- **Flattened Virtualized Step Groups with Full-Membership Persistence (`web/src/state/stepGroups.ts`, `StepGroupRow.tsx`, `FRQ.12`–`FRQ.13`):**
  - Pure `groupStreamItems(items, classify, expandedMembers)` shared by `History.tsx` and `TranscriptView.tsx` after filtering hidden/empty items:
    - Foldable: non-empty `thinking`, succeeded or currently executing live generic/foreign `tool`, succeeded or currently executing live `Setup` (`init`), succeeded or currently executing live read-only workflow calls (`workflow_inspect`, `workflow_find`, `workflow_list`), succeeded or currently executing live read-only subagent calls (`subagent_status`, `subagent_list`). Live pending eligibility in Subagent Detail remains gated by `session.status === 'running' && active_turn !== undefined && !entry.completed_at && entry.turn_number >= active_turn` (and active attempt/working state in Main Chat) so orphaned unfinished calls on settled/inactive turns do not claim to be running or falsely fold.
    - Pinned anchors (break runs): `Prompt`, `Answer`, failed tools/Subfleet calls, orphaned unfinished calls on settled/inactive turns, workflow lifecycle transitions, delegation/wait/`Finished` rows, system diagnostics, and lifecycle milestones.
  - **Full-membership overlap persistence:** Scope `expandedMembers: Set<string>` by `(streamKind, streamId)` (owned above virtual rows and cleared in `MonitorShell.reconcileDeleted` on deletion). A maximal run of `>= 2` foldable items resolves as expanded iff `group.members.some((m) => expandedMembers.has(m.key))`. On user expand (and whenever new members coalesce into an already-expanded group), record all current `m.key` of `group.members` in `expandedMembers`; on user collapse, remove every `m.key` of `group.members`. This survives two-sided growth (prepend + append/settle), partial window cropping/replacement that drops the first member while overlapping the run, merge (open wins), split (both halves retaining expanded members stay open until collapsed), virtualization, and view switches! Individual child disclosure remains independent.
  - **Flattened virtualization:** Emit flat `VirtuosoItem[]` rows (`group-header` + individual `group-child` rows sharing the continuous vertical guide rail) so large expanded groups remain virtualized and individually anchored.
  - Header displays `<EntityIcon kind="steps" callState={pending ? 'pending' : undefined} />`, distinct tool counts ordered by descending frequency then first appearance (`<name> (<count>)`, max 4 + `+<N> more` with full tooltip breakdown), thought count (`1 thought` / `<N> thoughts`), muted single-line preview when collapsed (latest live executing call preview while any member is pending, otherwise latest reasoning peek), live-ticking or settled duration (`>= 1s`), inline chevron, and right-aligned `HH:MM` (full range tooltip).
- **Lossless Tool Expansion & Shared `BoundedPayloadBlock` (`web/src/components/ui/BoundedPayloadBlock.tsx`, `ToolArgumentsList.tsx`, `History.tsx`, `TranscriptEntryBody.tsx`, `FRQ.14`–`FRQ.15`):**
  - Expanded generic tool headers hide preview text and stay single-line (`icon` + `tool_name` + chevron + timing).
  - **Single lossless body rule on both timelines:** check `hasNonEmptyArgs` strictly (`args.length > 0`); render `Subject` block from uncollapsed `entry.subject` (Subagent Detail) / `chat.tool_subject` (Main Chat) whenever non-empty and not covered by `tool_args` (preserving existing suppression of raw `init` credentials in `task_projection.go:216-224` and `mapping.go:14`), and render `entry.result` / `chat.text` / `chat.error` inside `BoundedPayloadBlock` consistently across both timelines (including sole outputs when `tool_args` is empty!).
  - **Deterministic display-shape partitioning in `ToolArgumentsList`:** short single-line formatted values (`!formatted.includes('\n') && formatted.length <= 80`) render in a compact sorted key-value grid; multi-line or long values (`> 80` chars or containing `\n`) render full-width below inside labeled `BoundedPayloadBlock` containers. Keep raw `sourceText` and `argKey` strictly separate from rendered linked React nodes so `Copy` always copies exact plain text and file links survive sorting.
  - **Shared `BoundedPayloadBlock`:** default `max-height: 220px`, inner vertical scroll, theme-aware bottom gradient fade, `ResizeObserver` on the **inner content wrapper** + `useLayoutEffect` re-measurement on `text`/`expanded` changes (with line-count fallback only when layout metrics are zero), `Show all (<N> lines)` / `Show all` / `Show less` toggle, and top-right `26×26px` ghost icon `Copy`. Reused across long args, tool `Result`/`Error`, `SubagentCallBody`, `WorkflowCallBody`, `WaitDetails`/`WaitResultsList`, `Finished ·` details, and fallback outputs; `Prompt`, `Answer`, and `thinking` remain unbounded.

#### 3.4 Self-Contained Queue Editing (`DraftEditor`), Scrollable/Collapsible Queue, and Uniform Attachments (`FRQ.16`–`FRQ.18`)

- **`Queue.tsx`, `DraftEditor.tsx`, and `Composer.tsx`:**
  - **Clean `Queue <N>` header:** clickable collapse toggle (`▾` / `▸` + `Queue` + count badge, plus an `Editing` pill when collapsed during an edit; a muted `||` pause indicator and a `26×26px` ghost `▶` resume button appear only when paused without an active edit; resume retains the queue revision and availability checks). Remove header-mounted paperclip/`+`, `Cancel`, and `Save`.
  - **Dynamic bounded scroll:** resting list cap `max-height: min(24vh, 175px)`; editing cap `max-height: min(40vh, 300px)` with auto-expand on edit start/restore and `scrollIntoView({ block: 'nearest' })` on the active edit card.
  - **CodeMirror-backed Queue Edit Card (`DraftEditor.tsx`):**
    - Give `Queue.tsx` its own `EditorView` ref and pass `task`, importing `insertTrigger` directly from `web/src/components/DraftEditor.tsx` (matching `Composer.tsx` without introducing a `Queue` -> `Composer` import cycle!).
    - Add an explicit `completionMode?: 'all' | 'files-only' | 'none'` prop on `DraftEditor` (shared across completion installation and Enter/Escape/IME handling, decoupled from `cancel`) so Queue edit cards support `@` file-mention autocomplete while disabling `/` slash commands and preserving Escape/Enter popup-selection precedence.
    - Cap the actual CodeMirror `.cm-scroller` height inside the queue edit card (`max-height: 120px; overflow-y: auto`, replacing `styles.css:803-806`) and cap the attachment strip height so `Cancel` / `Save ↵` stay reachable.
    - Preserve existing queue edit hold owner/revision, target switching, pending guards, image IDs, and removed-target text recovery (`Queue.tsx:25-76, 180-188, 210`).
    - Scope validation alerts strictly to their owning container (inline inside the edited queue card or inside `Composer`), removing the ambiguous `Queue:` prefix from composer/queue alerts.
  - **Inactive queue rows:** single-line truncated text, compact `🖼 <N>` attachment hint when images are attached, and `26×26px` ghost `✎` and `×` buttons. Bottom `Composer` remains visible and independent.
- **`Attachments.tsx` and CSS cleanup:**
  - Remove legacy queue-specific `52×39px` and `15px` overrides in `web/src/styles.css:695-740` so both `Composer` and `Queue` edit cards use identical `72×54px` tiles (invalid filename tiles expand horizontally up to `168px` max width while maintaining exact `54px` height, centered warning icon, full readable filename, and top-right padding reserve).
  - Enforce `18×18px` dimensions on the circular corner `×` remove button (overriding shared button minimums in `web/src/workbench.css:1-9` or using a native `<button>`) positioned at `top: -6px; right: -6px` inside a padded strip so filenames (`anim.gif`) are never overlapped or clipped.
  - Map validation MIME types to human-readable labels (`image/png` -> `PNG`, `image/jpeg` -> `JPEG`) for display copy only (`Replace unsupported image. Choose PNG or JPEG.`), keeping upload MIME checks unchanged.

---

### 4. Data Model, Entities, and Invariants

- **Cursor-Ordered Activity & Immutable Identity:** Every stream item carries a globally monotonic `cursor: int64` from `session_activity`. Within `WebSessionActivity`, `(cursor, slot)` uniquely identifies each projected item across pages, reloads, and grant renewals; same-cursor slots are indivisible across page cuts. Within `GetTask`, pages cut at complete logical item boundaries. Standalone `?session=...` SSE keeps stream-local `TranscriptEntry.index` separate from index-free REST `SessionTranscriptEntry` (sharing one base TypeSpec model).
- **Session Boundary Ownership Invariant (`FRQ.08`):** Root timelines emit strictly root-owned activity plus direct-child `WebChildSettlement` entries (`sessions.orchestrator_id = task_id`); Subagent Detail timelines emit strictly the inspected session's own activity, its own verified delegation actions (`managed_calls.caller_session = id`), and its direct children's `WebChildSettlement` entries (`orchestrators.parent_session_id = id`). `taskSessions` and `taskWorkflows` remain unfiltered across the tree for `Activity` and `SessionHeader`.
- **Disjoint Replay Interval Invariant:** Transitively merged `[seqStart, seqEnd]` intervals never overlap in `seq`, replay every native event at most once in `seq` order inside one `WithReadSnapshot` transaction, and yield finalized semantic entries identical to full-session replay.
- **Disjoint Window & Transport Handoff Invariant (`FRQ.06`, `FRQ.07`):** `transportCursor` (SSE monotonic watermark) is never rewound to a historical head cursor; while `has_after === true`, live SSE appends do not stitch onto the detached window, keyed in-window updates reconcile using wire fields, and reattachment reconciles newer commits cleanly before resuming tail streaming. `dirtyBeforeCursor` tracks any older retained session prefix not yet revalidated after a newer `transcript_cursor`, and `metadataSeq` orders equal-cursor live-fault updates deterministically.
- **Full-Membership Step-Group Invariant (`FRQ.12`, `FRQ.13`):** Only maximal contiguous runs of `>= 2` non-hidden, non-empty, succeeded or live-pending foldable intermediate steps collapse (excluding failed calls and orphaned unfinished calls on settled turns); recording all known members of an expanded group preserves expansion across two-sided growth, partial window cropping with overlap, merges, virtualization, and tab-scoped view switches.
- **File-Grant Security Invariant:** File grants are issued solely by the daemon after page selection for authorized sources (Answer/Prompt text and allowlisted tool path arguments via `toolTargets`), never parsed from arbitrary shell output/stderr.

---

### 5. Affected and New Modules and Components

- **Contract & Generated Artifacts (`task generate`):**
  - Modified: `api/operator/main.tsp`, `api/operator/web_schema_test.go`.
  - Regenerated: `api/operator/openapi.yaml`, `api/operator/types.gen.go`, `api/operator/client.gen.go`, `api/operator/server.gen.go`, `api/operator/webapi/server.gen.go`, `web/src/api/schema.gen.ts`.
- **Go Backend:**
  - Modified: `internal/domain/delegation/action.go`, `internal/pkg/subfleetmcp/{classify,facts}.go`, `internal/usecase/mcp/{call,delegation}.go`, `internal/repository/execution/call.go`, `internal/usecase/transcript/{types,tool}.go`.
  - Modified: `internal/controller/web/{interfaces,types,task_types,handlers,tasks,activity,mapping}.go` (+ regenerated `interfaces_mock_test.go`).
  - Modified: `internal/usecase/webmonitor/{interfaces,service,tasks,session_activity,task_projection,file_links,mapping}.go` (+ regenerated `interfaces_mock_test.go`).
  - Modified: `internal/repository/inspection/{service,task_activity,tasks,actions,session_history,webmonitor,webmonitor_queries,history_record,operator}.go`.
  - Unchanged: `internal/repository/sqlite/migrations/`, `internal/usecase/watch/` (`sfw` uses `/api/v1/sessions/{id}/events`).
- **Frontend (`web/src/`):**
  - New shared primitives & state:
    - `web/src/components/ui/ViewHeader.tsx` (+ scoped CSS)
    - `web/src/components/ui/BoundedPayloadBlock.tsx` (+ scoped CSS)
    - `web/src/components/stream/FloatingScrollNav.tsx` (+ scoped CSS)
    - `web/src/components/stream/StepGroupRow.tsx` (+ scoped CSS)
    - `web/src/components/stream/useStreamScroll.ts`
    - `web/src/state/stepGroups.ts`
  - Modified API & state: `web/src/api/{client,types}.ts`, `web/src/state/{useTask,taskHistory,useWebStream,sessionCache,useSessionDetail,useOutcomes,useReview,useReceiptPolling}.ts`.
  - Modified components: `TopBar.tsx`, `TaskHeader.tsx`, `SessionHeader.tsx`, `Stop.tsx`, `MonitorShell.tsx`, `TaskActivity.tsx`, `Changes.tsx`, `fileviewer/{FileViewerHeader,FileViewerDrawer,linkText}.tsx`, `ChatListControls.tsx`, `History.tsx`, `TranscriptView.tsx`, `TranscriptEntryBody.tsx`, `EntityIcon.tsx`, `Delegation.tsx`, `SubagentCallBody.tsx`, `WorkflowCallBody.tsx`, `WorkflowEventBody.tsx`, `WaitDetails.tsx`, `WaitResultsList.tsx`, `ToolArgumentsList.tsx`, `Queue.tsx`, `DraftEditor.tsx`, `Composer.tsx`, `Attachments.tsx`, plus targeted cleanup in `styles.css` and `workbench.css`.
- **Documentation Consolidation (`FRQ.19`):**
  - Updated: `docs/guidelines/ui-controls-and-navigation.md`, `docs/guidelines/ui-time-and-metadata.md`, `docs/roadmap.md`, `docs/specs/issues/issues.md`, `docs/specs/issues/web-image-limits-and-attachment-ux/problem.md`, `docs/specs/issues/web-ui-time-and-metadata-consistency/solution.md`, plus cross-link notes on superseded sections of retained `docs/specs/features/web-workbench/prd.md`.
  - Removed (absorbed in full): `docs/specs/features/web-workbench-ui-consistency/`, `docs/specs/features/web-workbench-collapsed-intermediate-steps/`, `docs/specs/features/web-workbench-tool-call-expansion/`, `docs/specs/issues/web-timeline-event-taxonomy-and-session-boundaries/`.

## Performance and Resource Considerations

- **Bounded wire payloads & post-selection hydration (`NRQ.02`):** Returning `limit=50` visible logical items with stripped/omitted hidden payloads, lazy payload hydration (`readWaitResponses`, `decodeChildSettlement`), per-read cached `taskAttemptEvidence`, and post-selection `webfile` grant issuance keeps multi-page transfers and `limit=5` file renewals bounded over remote links.
- **Explicit worst-case bounds:**
  - A single very large turn (or transitively merged overlapping steering interval) still replays that interval in Go before cutting to `limit`, lightweight index metadata scales with session turn/call counts, and `WebSessionDetail.response` continues to carry the latest turn response on the session summary.
  - Because SQLite query plans depend on real table cardinalities, actual query plans, decoded row counts, and transfer sizes are measured on populated SQLite fixtures during implementation rather than assumed in advance.
- **Frontend startup bundle budgets (`NRQ.02`):** Zero new npm dependencies are introduced, and `highlight.js`, `@pierre/diffs`, `shiki`, `FileViewer.tsx`, and `FileViewerPage.tsx` remain strictly deferred in `web/vite.config.ts` (budgets: `140 KiB` entry Brotli, `550 KiB` total startup Brotli; measured baseline recorded in [delivery-plan.md](delivery-plan.md)).
- **Test-suite runtime (`NRQ.04`):** All new tests synchronize on explicit signals/markers rather than fixed sleeps so `task check` stays within the 10% wall-time regression budget.

## Rollout and Data Migration

- **Single-delivery cutover, no backward compatibility:** Because the Web SPA is embedded directly into the Go daemon binary (`internal/controller/web/dist/`), the TypeSpec contract, Go backend, and embedded Web UI ship atomically in one delivery with no API versioning shims, dual schemas, or rollout flags.
- **Data migration:** None. All required SQLite tables and indexes already exist. Historical external sessions prior to this release will not retroactively contain journaled `subagent_stop` invocations; all new `subagent_stop` calls are journaled immediately after upgrade.
- **Documentation cutover (`FRQ.19`):** Authoritative guidelines, registers, retained-doc cross-links, and removal of the four superseded specification directories are completed upon approval of this specification package (before implementation starts); `docs/roadmap.md` status flips from `planned` to `implemented` upon final code acceptance.

## Security Considerations

- **Unwidened file-grant boundary:** `webfile` bearer grants remain scoped to `FileOrigin{Kind: "task"|"session", ID}` + resolved canonical host path and revoked on task/session deletion. Adding Main Chat tool-argument file links reuses the existing closed `toolTargets` allowlist (`internal/usecase/webmonitor/file_links.go:73-144`, including its explicit `file://` URI rule) on sanitized display arguments; arbitrary raw tool stdout/stderr (`Error`/`Result`) is never parsed for host file paths.
- **Grant LRU pressure & renewal:** Post-selection grant issuance avoids flooding the 10,000-entry LRU grant cache during lookahead or multi-hundred-entry loads; `before=source+1&limit=5` renewal refreshes only the inspected page slice and patches only the matched entry's links in browser cache without widening access.
- **Diagnostic completeness vs. operator UI hygiene:** Raw `/api/v1/sessions/{id}/events` retains complete unmodified payloads and original tool arguments; human-facing UI continues omitting opaque internal identifiers and never renders untrusted text as raw HTML.

## Overengineering and Overspecification Considerations

### Justified Choices Beyond Minimum Local Edits

- **Disjoint-interval replay with lazy hydration and single-tx `SessionReadSnapshot`:** Avoids reading historical `payload_json` and `turn_results` for skipped turns on multi-turn sessions and 5-row file renewals, prevents cross-transaction cursor drift, and guarantees exact replay equivalence across steered/interleaved turns without adding a SQLite migration or secondary cache.
- **Logical-item paging on `GetTask`:** Prevents `after=0` head windows from cutting through streaming text deltas or orphaned `turn_accepted` rows and eliminates the unbounded backward attempt-completion bridge in `useTask.ts`.
- **Journaling `subagent_stop` via centralized `delegation.VerifiedTools`:** Required by `FRQ.10`/`SCN.07` so External Sessions have a truthful event source for `Stop · <role> · <description>` distinct from operator stops and terminal settlements, reusing the existing `managed_calls` table with zero migrations.
- **Shared `SessionTranscriptEntry` base spread into SSE `TranscriptEntry`:** Avoids incompatible index semantics between paginated REST slices and standalone session SSE patches while keeping one single TypeSpec definition of semantic entry fields.
- **Shared `ViewHeader`, `FloatingScrollNav`, `BoundedPayloadBlock`, and flattened virtualized `StepGroupRow`:** Eliminates duplicated header, scroll, overflow, and grouping mechanics across 6 views without triggering an out-of-scope repo-wide `RM17` restructure.

### Accepted Limits and Rejected Alternatives

- **Accepted limit — historical pre-upgrade external `subagent_stop` calls:** Unjournaled historical stops cannot be reconstructed retroactively; they remain represented by chronological `Finished ·` rows with a neutral stop icon and plain `Stopped`.
- **Accepted limit — external caller read-only native queries:** External orchestrators do not send their internal native tool streams to Subfleet, so External Sessions display recorded/observed events rather than unrecorded `Setup` or read-only MCP queries.
- **Accepted limit — multi-slot cursor unit testing:** Because normal turn writers do not produce two appended entries at one `TurnFinished` cursor, atomic multi-slot boundary cutting is verified via pure unit tests and a seeded persisted SQLite fixture, while real public stop persistence/prompt-annotation is verified separately end to end.
- **Rejected — showing `↑` at a non-overflowing live tail:** Rejected to keep `FRQ.06` and [mockup.html](mockup.html) strictly consistent; bounded underfill backfill plus symmetric edge wheel/keyboard continuation preserves reachability without altering button visibility rules.
- **Rejected — widening file grants to raw shell error/stdout text:** Rejected for security boundary reasons (`SCN.11` uses daemon-authorized allowlisted tool arguments).
- **Rejected — replacing `< 920px` responsive overlay drawers with permanent side rails:** Rejected to preserve narrow-screen usability (`usePanels.ts`).
- **Rejected — custom virtualizer or new SQLite indexes/migrations up front:** Existing `react-virtuoso` and SQLite indexes meet current needs; any index addition requires measured SQLite profiling evidence first.

### Intentionally Left to Implementer

- Exact CSS class names, CSS Module file splits vs. targeted `styles.css`/`workbench.css` updates, and SVG path coordinates for `setup`, `system`, stacked-steps, and filled/outline pane icons (provided dark/light rendering matches [mockup.html](mockup.html)).
- Exact Go helper/file splits inside `internal/repository/inspection/` and `internal/usecase/webmonitor/` (respecting the ~500-line guideline).
- Exact `ResizeObserver` scheduling and Virtuoso `increaseViewportBy` overscan values, provided scroll stability and overflow detection satisfy `SCN.04`–`SCN.06`, `SCN.10`, and `SCN.11`.
- Choice of Ant Design `Dropdown` vs. lightweight accessible menu for the Queue edit card `+` trigger, provided keyboard operability and visual parity with Composer `+` hold.

## Open Questions

None.

## References

- [Problem Statement](problem.md) - consolidated problem statement (`PRM.01`–`PRM.06`, `PRB.01`–`PRB.16`)
- [Glossary](terms.md) - Web Workbench UI terminology
- [Requirements and Critical Scenarios](prd.md) - approved `FRQ.01`–`FRQ.19`, `NRQ.01`–`NRQ.04`, `SCN.01`–`SCN.13`
- [Conceptual Interactive Mockup](mockup.html) - approved interactive visual reference across all 6 screens
- [Delivery Plan](delivery-plan.md) - ordered execution steps, dependencies, verification staging, and exit criteria
- [Operator API TypeSpec](../../../../api/operator/main.tsp) - authoritative REST/SSE contract
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md) - button hierarchy, headers, and scroll navigation rules
- [UI Time and Metadata Guidelines](../../../guidelines/ui-time-and-metadata.md) - icons, event grammar, metadata strips, and truncation priority rules
