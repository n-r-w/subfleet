# Technical Solution: Verbatim Session Memory and History Search

## Problem Statement

See [problem.md](problem.md), [terms.md](terms.md), [prd.md](prd.md) (`FRQ.01`–`FRQ.09`, `NRQ.01`–`NRQ.03`), [scenarios.md](scenarios.md), [mockup.html](mockup.html), and the approved [architecture.md](architecture.md) (`DEC.01`–`DEC.09`).

Managed chats and delegated subagents lose rationale across sessions, lose verbatim details after context compaction (`RM42`), and cannot inspect task-tree or long-session history on demand; Web Workbench operators cannot search across active chats, archives, subagents, or unloaded paginated pages (`RM29`).

## Proposed Solution

Implement RM49 on top of the approved architecture (`DEC.01`–`DEC.09`) using only technologies already established in the repository (`modernc.org/sqlite` with built-in `FTS5`, Goose v3 migrations, `net/http`, `encoding/json/v2`, `cenkalti/backoff/v7`, TypeSpec + `oapi-codegen` / `openapi-typescript`, and React lazy boundaries). `subfleet.db` remains the single authoritative store for durable transcripts, archive flags, titles, work stages, and per-project memory exclusion (`projects.memory_excluded`), while `<state_dir>/memory.db` serves as a separate, disposable, rebuildable lexical and vector index owned by `internal/usecase/memory`.

### 1. Storage Schema, Migrations, and Recovery

#### Durable store (`subfleet.db`, `internal/repository/sqlite/migrations/028_project_memory_exclusion.sql`)
- Add one column to `projects` (referencing `024_projects_and_worktrees.sql`):
  ```sql
  -- +goose Up
  ALTER TABLE projects
      ADD COLUMN memory_excluded INTEGER NOT NULL DEFAULT 0 CHECK (memory_excluded IN (0, 1));
  ```
- Update `internal/repository/execution/migrate_integration_test.go` latest expected migration version from `27` to `28`, and verify default inclusion (`0`), preservation across explicit launch/backfill, and non-Git `NULL` `git_common_dir` writes.
- Extend `internal/domain/workspace.Project` with `MemoryExcluded bool` and propagate it across **all three** existing backend readback paths:
  1. **Workspace registry**: `internal/repository/workspace/projects.go` (`getProject`, `ListProjects`) -> `internal/usecase/workspace/projects.go` -> `internal/controller/web/workspace_mapping.go` (populating `MemoryExcluded` in `WebProject`, `WebProjectInspection`, and `WebProjectDetail`).
  2. **Sidebar / task monitor**: `internal/repository/inspection/checkouts.go` (`ReadCheckoutRegistry` SELECT + scan) -> `internal/usecase/webmonitor/checkouts.go` & `tasks.go` -> `internal/controller/web/tasks.go` (populating `WebTaskProject.MemoryExcluded`).
  3. **Lifecycle project summary**: `internal/repository/lifecycle/project.go` & `archive.go` -> `internal/usecase/lifecycle/service.go` -> `internal/controller/web/lifecycle.go` (populating `WebProjectSummary.Project.MemoryExcluded`).
- Add `UpdateMemoryExclusion(ctx, p workspace.Project, excluded bool) (workspace.Project, error)` in `internal/repository/workspace/projects.go`:
  - Runs inside `s.db.Transact` reusing existing `checkProjectWrite` (`taskroot.CheckProjectDeleting`).
  - Uses a dedicated **non-promoting** upsert binding SQL `NULL` (never empty string `""`, which violates `CHECK (git_common_dir IS NULL OR git_common_dir <> '')`) for non-Git `git_common_dir`:
    ```sql
    INSERT INTO projects(key, name, root_path, git_common_dir, explicit, memory_excluded, created_at_ms, updated_at_ms)
    VALUES(?, ?, ?, ?, 0, ?, ?, ?)
    ON CONFLICT(key) DO UPDATE SET
        memory_excluded = excluded.memory_excluded,
        updated_at_ms = excluded.updated_at_ms
    ```
    This preserves existing `explicit`, `setup_script`, and `created_at_ms` without promoting an unregistered archived-only project into the active sidebar.

#### Derived index store (`<state_dir>/memory.db`, `internal/repository/memorydb`)
- Opens `<state_dir>/memory.db` with an independent SQLite WAL pool matching `internal/repository/sqlite` (`MaxOpenConns(1)` writer `_txlock=immediate`, `busy_timeout(5000)`, `journal_mode(WAL)`, `synchronous(NORMAL)`, `foreign_keys(1)`; reader pool up to 4 connections `query_only=1`, `busy_timeout(5000)`, `foreign_keys(1)`).
- Embedded Goose migration `internal/repository/memorydb/migrations/001_initial.sql`:
  - `memory_meta(key TEXT PRIMARY KEY, value TEXT NOT NULL)`: stores `active_embedding_fingerprint` and `last_rebuild_at_ms`.
  - `memory_conversations`:
    - `conversation_key TEXT PRIMARY KEY` (`orch-N` for managed chat; global `sf-N` for delegated subagent)
    - `kind TEXT NOT NULL CHECK (kind IN ('managed_chat', 'subagent'))`
    - `root_task_id TEXT NOT NULL` (root managed chat `orch-N`)
    - `parent_id TEXT` (parent conversation key for delegated subagents)
    - `local_session_id TEXT` (owner-local `sf-N` for delegated subagents)
    - `project_key TEXT NOT NULL` (canonical `projectid.Key` of the **root chat**, per `DEC.09`)
    - `role TEXT` (subagent role name; empty/null for managed main chat)
    - `last_source_cursor INTEGER NOT NULL DEFAULT 0`
    - `last_event_seq INTEGER NOT NULL DEFAULT 0`
    - `updated_at_ms INTEGER NOT NULL`
    - Indexes: `memory_conversations_root(root_task_id)`, `memory_conversations_project(project_key)`.
  - `memory_chunks`:
    - `id INTEGER PRIMARY KEY AUTOINCREMENT`
    - `conversation_key TEXT NOT NULL REFERENCES memory_conversations(conversation_key) ON DELETE CASCADE`
    - `root_task_id TEXT NOT NULL`
    - `project_key TEXT NOT NULL`
    - `turn_ordinal INTEGER NOT NULL` (`attempt_id` for managed chat; `prompt_number` for delegated subagent)
    - `chunk_index INTEGER NOT NULL` (0-based chunk index within the logical block)
    - `anchor_cursor INTEGER NOT NULL` (canonical visible-item `session_activity.cursor` for `RM29` jump)
    - `anchor_slot INTEGER NOT NULL DEFAULT 0` (delegated multi-slot discriminator matching `sessionCache.ts`)
    - `block_kind TEXT NOT NULL CHECK (block_kind IN ('user', 'assistant', 'thinking', 'tool_call', 'tool_output', 'outcome'))`
    - `created_at_ms INTEGER NOT NULL`
    - `text TEXT NOT NULL`
    - `content_hash TEXT NOT NULL`
    - `UNIQUE(conversation_key, anchor_cursor, anchor_slot, block_kind, chunk_index)`
    - Indexes: `memory_chunks_root_time(root_task_id, created_at_ms)`, `memory_chunks_project_time(project_key, created_at_ms)`, `memory_chunks_conv_order(conversation_key, turn_ordinal, anchor_cursor, anchor_slot, chunk_index)`, plus migration `002_embedding_indexes.sql` adding `memory_chunks_content_hash(content_hash)` and `memory_chunks_embed_order`, superseded by migration `003_exclude_thinking_embeddings.sql` narrowing the partial newest-first queue index to `WHERE block_kind IN ('user', 'assistant', 'outcome')` and purging legacy non-conversation embeddings (including `thinking`).
  - `memory_chunks_fts`:
    - `CREATE VIRTUAL TABLE memory_chunks_fts USING fts5(text, content='memory_chunks', content_rowid='id', tokenize='unicode61 remove_diacritics 2');`
    - Synchronized via multiline SQLite triggers wrapped in `-- +goose StatementBegin` / `-- +goose StatementEnd`:
      - `AFTER INSERT`: `INSERT INTO memory_chunks_fts(rowid, text) VALUES (new.id, new.text);`
      - `AFTER DELETE`: `INSERT INTO memory_chunks_fts(memory_chunks_fts, rowid, text) VALUES ('delete', old.id, old.text);`
      - `AFTER UPDATE`: FTS `'delete'` with `(old.id, old.text)` followed by `INSERT` with `(new.id, new.text)`.
  - `memory_embeddings`:
    - `chunk_id INTEGER PRIMARY KEY REFERENCES memory_chunks(id) ON DELETE CASCADE`
    - `fingerprint TEXT NOT NULL`
    - `dims INTEGER NOT NULL`
    - `vector BLOB NOT NULL` (L2-normalized IEEE-754 little-endian `float32`, `dims * 4` bytes)
    - `created_at_ms INTEGER NOT NULL`
    - Index: `memory_embeddings_fp(fingerprint)`.
- `005_exact_search_indexes.sql` adds `memory_chunks_kind_recency(block_kind, created_at_ms DESC, id DESC)` and replaces `memory_chunks_project_time` with `memory_chunks_project_kind_recency(project_key, block_kind, created_at_ms DESC, id DESC)`. Only the inner newest-pending-root lookup in `NextUnembeddedBatch` pins `memory_chunks_embed_order`; the outer batch uses `memory_chunks_root_time`.
- **Atomic chunk upsert & embedding invalidation**:
  - `UpsertConversationChunks` runs inside one writer transaction per conversation batch: deletes obsolete chunks beyond updated turns or removed anchors, compares `content_hash` on replaced chunks and explicitly deletes `memory_embeddings WHERE chunk_id = ?` whenever text changes (even at the same `id`), updates `memory_conversations` watermarks only after all chunks in the batch succeed, and leaves untouched unchanged chunks and their valid embeddings.
- **Degraded open and file-level recreation (`DEC.01`, `DEC.08`)**:
  - `memorydb.New(ctx, stateDir)` opens and migrates `<state_dir>/memory.db` *after* daemon TCP listeners bind in `internal/app`. Open/migration failure records the original error in a degraded state rather than failing `app.New`; pool operations acquire an internal `sync.RWMutex` read lock and return the degraded error until `Recreate(ctx)` succeeds.
  - `(*Service).Recreate(ctx)` acquires the `sync.RWMutex` write lock (quiescing concurrent readers), closes existing pools, removes `memory.db`, `memory.db-wal`, and `memory.db-shm`, opens fresh pools, applies Goose migrations, and clears degraded state.

### 2. Canonical Turn Assembly, Context Hygiene, and Visible-Item Anchors

- **Shared pure delegated projection (`internal/pkg/projection/transcript`, `DEC.05`)**:
  - Relocate pure, zero-I/O `internal/usecase/transcript` -> `internal/pkg/projection/transcript` (retaining its existing domain/pure imports: `domain/{client,delegation,execution,workflow}` and `pkg/subfleetmcp`), and factor the pure finalization/correlation helpers used by `usecase/webmonitor/session_window.go` (append-ref resolution against final entries, verified journal action correlation, independent settlement points, hidden-entry suppression, and post-merge slot assignment) into `internal/pkg/projection/transcript`. Both `usecase/webmonitor` and `usecase/memory` consume this single authoritative package.
- **Subfleet tool recognition (`internal/pkg/subfleetmcp` + driver normalizers)**:
  - Add `MemoryOp(server, tool string) string` in `internal/pkg/subfleetmcp/classify.go` recognizing the exact 5 operations (`memory_recall`, `memory_get`, `memory_scan`, `memory_sessions`, `memory_sketch`) when `IsSubfleet(server)`.
  - Call `subfleetmcp.MemoryOp(subfleet, tool) != ""` inside `internal/infra/antigravity/mcptool/call.go` (`isSubfleetTool`) so Antigravity ACP and tmux eager names (`mcp_subfleet_memory_*`, session aliases) and lazy wrappers (`call_mcp_tool`) canonicalize cleanly to `(client.SubfleetServerKey, "memory_*")`.
- **Single turn assembler with explicit selection policy (`internal/usecase/memory/assemble.go`)**:
  - Supports two selection policies over the exact same projection/anchor rules:
    1. **Indexed / agent-memory policy**: indexes only settled managed attempts (`managed_attempts.outcome IS NOT NULL`) and committed delegated events (`session_events` + `turn_results`), applies Subfleet context hygiene and replaces Subfleet `memory_*` tool-result bodies with compact markers (`DEC.09`).
    2. **Local operator `In-Chat Find` policy**: reads all committed durable records of the open conversation including visible open-turn text/deltas and visible `memory_*` tool outputs shown in Web Workbench UI (never indexed or sent to external providers).
  - **Delegated subagents**: Replays `session_events`, verified journal actions, and `turn_results` through `internal/pkg/projection/transcript` finalization/correlation so every emitted block carries the exact visible rendered `(anchor_cursor, anchor_slot)` (paired `ToolResult` outputs inherit their owning `ToolCall`'s final `(anchor_cursor, anchor_slot)` with `block_kind = tool_output`; hidden duplicate echoes map to their visible verified journal entry rather than an invisible cursor; `Detail`-only outputs preserve full sanitized text for indexing while anchoring on the rendered row).
  - **Managed chats**: Reads `managed_attempts`, `managed_members` + `managed_messages` (text only; skips `managed_image_blobs`), `managed_events`, verified journal `managed_calls` / `call_targets`, and `session_activity` cursors from `HistorySource`. Mirrors `web/src/state/taskHistory.ts` and `usecase/webmonitor/task_projection.go` visibility rules: skips blank/whitespace-only leading thinking deltas when establishing `anchor_cursor` (`firstDisplayCursor`), handles non-delta replacement snapshots, preserves delivered steering (`turn_steered`) as user text, keeps bodyless settlements distinct, maps hidden matched native delegation echoes to their visible verified journal/settlement cursor, and emits reliable child subagent markers from `managed_calls` / `call_targets`.
- **Context hygiene (`internal/usecase/memory/hygiene.go`)** applied to indexed chunks, agent reads, and outbound provider payloads (query text and reranker passages included; durable `subfleet.db` untouched):
  1. Exclude structured binary image attachments (`managed_image_blobs` are never loaded), redact structured JSON binary payloads (`{"type":"image"|"audio"|"base64","data":"..."}` inside standalone JSON objects/arrays or JSON lines via `encoding/json/jsontext` span splicing preserving all non-media tokens verbatim, plus sanitized tool arguments; on upgrade from schema v1, migration `002_embedding_indexes.sql` selectively resets legacy conversations containing standard quoted media chunks for catch-up reassembly, while **Rebuild index** performs full reassembly for any pre-upgrade split or escaped edge cases), and strip explicit parameterized inline data URIs (`data:[a-zA-Z0-9/+.-]+(?:;[a-zA-Z0-9=._-]+)*;base64,[A-Za-z0-9+/]+={0,2}`), replacing them with `[binary omitted]` without heuristic guessing over unframed terminal text.
  2. Run structured Subfleet parsers (`subfleetmcp.ParseWorkflowCall`, `projection/transcript.ParseSubagentCall`) *before* generic `DisplayToolResult`, apply `subfleetmcp.DisplayToolArgs`, strip workflow mutation coordinates on recognized Subfleet workflow calls, and redact explicit `orchestrator_token` / `sfo_*` token patterns so Subfleet protocol fields and raw `init` payloads are excluded without rewriting arbitrary JSON pasted in user prose or code.
  3. Under the indexed/agent-memory policy, when `subfleetmcp.MemoryOp(server, tool) != ""`, emit a compact call marker (`tool_call` with sanitized arguments) and skip indexing the `tool_result` body (`DEC.09`).
- **Chunking (`internal/usecase/memory/chunk.go`)**:
  - Target `1200` runes, hard cap `1600` runes, overlap `160` runes between consecutive chunks of the same logical block; split preference: `\n\n` -> `\n` -> sentence/whitespace -> hard rune boundary.

### 3. Authoritative Eligibility, Retrieval Pipeline, Exact Search, and `memory_sketch`

- **Canonical eligibility resolution (`internal/repository/inspection/memory_source.go`)**:
  - Because `task_owners` holds `(task_id, owner_id)` (multiple rows per root) without a `project_key` column, `HistorySource.ResolveEligibleConversations` queries unique roots by joining `taskroot.NavigationCTE` with `managed_chats` (`mc.orchestrator_id = navigation_roots.id`), computes canonical `projectid.Key(origin_git_common_dir, origin_physical_cwd)` in Go (matching `internal/repository/lifecycle/archive.go:35-56`), and loads `projects.memory_excluded` in the same pinned read-only SQLite snapshot.
  - Applies `scope` (`current`, `workspace`/`project`, `all`), `include_archived`, and exclusion (`!memory_excluded`), returning eligible `root_task_ids`, authoritative root metadata (`title`, `project_key`, `project_name`, `archived`, `work_stage`, `created_at_ms`), canonical linked-worktree `CheckoutPath`, `Branch` (`last_known_branch`, falling back to `created_branch`), `WorktreeActive` (`status == 'ready'`), and `excluded_projects_omitted` (distinguishing absent `projects` rows = included from database errors). Linked-worktree provenance is resolved in the same pinned read-only snapshot via explicit `orchestrators.worktree_id` binding or, when unbound, by matching `origin_physical_cwd` with `workspace.IsStrictlyInside` (or exact path equality) against ready worktrees for that project. The read transaction closes before any `memory.db` query or HTTP call.
  - Date range filters (`since`, `until`, `period`) in search/recall filter by **passage `created_at_ms`** (so a recent turn inside an older chat matches `Last 7d`), whereas `memory_sessions` filters by conversation `updated_at_ms` / `created_at_ms`.
- **Ranked retrieval (`memory_recall` & Web Global Search default)**:
  1. **Pre-truncation balanced candidate pools (`repository/memorydb`)**:
     - Omitting `block_kind` / `block_types` defaults to `conversation` (`user`, `assistant`, `outcome`). When a request mixes `conversation` with any auxiliary category (`thinking`, `tool_call`, `tool_output`), execute separate bounded lexical quotas so noisy tool output or reasoning bursts cannot crowd out messages *before* fusion: primary prose pool (`user`, `assistant`, `outcome`: `K_prose = 40`) + auxiliary pool (selected subset of `thinking`, `tool_call`, `tool_output`: `K_tools = 20`); semantic vectors cover `conversation` only (`40` candidates for mixed selections, `60` when searching `conversation` alone). Single-pool selections (either `conversation` alone or any auxiliary-only combination) allocate the full `60`-candidate lexical quota.
     - Lexical stage (`usecase/memory/ranking.go`, `memorydb/fts.go`): extract lowercase terms while keeping internal `_`, `-`, and `.` joiners flanked by lexical characters as single compound tokens, drop expanded RU+EN stopwords (falling back to all tokens if all are stopwords), quote/escape FTS5 syntax inside `repository/memorydb` so each compound token matches as a single FTS5 phrase, and count distinct matched query tokens only when the query has multiple terms (skipping per-term probes for single-term queries). If a query contains only punctuation (0 FTS tokens), skip FTS and fall back to vector similarity (if configured and prose-eligible) or exact literal matching.
     - Semantic stage (when embeddings configured and `filter.Blocks.HasProse()`): call `Embedder.Embed` with sanitized `query_prefix + query` (`timeout = min(configured, 5s)`, zero retries, bound to current generation context `genCtx`). Auxiliary-only requests (any subset of `thinking`, `tool_call`, `tool_output` without `conversation`) skip query embedding and report `full_text` mode (falling back to `exact` literal matching on tokenless punctuation-only queries). `Embedder` owns response alignment, finite nonzero L2-norm validation, and unit-vector normalization as its adapter contract. On failure, record original error on embeddings health and proceed with lexical candidates. On success, stream active-fingerprint prose vectors matching the same scope/filters from `memorydb`, skipping ultra-short fragments (`< 24` trimmed runes, which stay searchable via full-text and `Exact`) and discarding scores below configured `min_score` (default `0.45`, hot-reloaded without invalidating stored vectors), and maintain a bounded top-K min-heap.
  2. **Block deduplication, noise-resistant RRF, & provenance (`usecase/memory/ranking.go`)**:
     - Deduplicate overlapping chunks belonging to the same `(conversation_key, anchor_cursor, anchor_slot, block_kind)` by keeping the highest-scoring chunk per logical block.
     - Reciprocal rank fusion (`k = 60`): in lexical-only mode, preserve pure BM25 rank order without extra weighting; in hybrid mode, fuse unit-weight vector ranks with lexical ranks (`w_lex = 0.65` for single-term queries or multi-term hits matching at least 2 distinct query tokens), while suppressing incidental single-token lexical boosts on multi-term queries for already vector-ranked hits and keeping lexical-only single-token hits below top semantic matches (`w_lex = 0.25`) so strong semantic `#1` hits cannot be displaced by a weak positive vector plus one stray keyword.
     - Preserve prose representation on mixed selections (`filter.SplitsPools()` with `limit > 1`) when prose candidates exist by reserving up to `min(prose_available, limit/2)` slots for prose without zeroing auxiliary hits at `limit == 1` and while still filling all `min(len(items), limit)` result slots in rank order.
     - Track `from_lexical` and `from_vector` independently from literal `match_ranges`: set `semantic_only = true` **only** when `from_vector && !from_lexical && len(match_ranges) == 0` (so FTS normalized matches like `café`/`cafe` in Full-text mode are never falsely marked `Semantic`).
  3. **Reranking (`memory_recall` only)**:
     - Before calling `Reranker.Rerank` on the scaled candidate pool (`min(max(limit*2, 15), 20)` candidates, bounding each sanitized passage to `passageCap = 1600` runes so literal fallbacks never forward oversized blocks), re-verify `genCtx.Err() == nil` and root eligibility (`B2`). Call `Reranker.Rerank` (`timeout = configured`, default `15s`, zero retries, bound to `genCtx`). `Reranker` owns index range/uniqueness and finite-score validation as its adapter contract; on error, record original error on reranker health and return fused order. When optional finite `min_score` is configured on `memory.reranker`, `applyScores` drops scored candidates below the floor without appending unscored tail items. Interactive Web Global Search never calls `Reranker`.
- **Global `Exact` literal branch (`DEC.04`, honoring authoritative `subfleet.db`)**:
  - `literal_search.go` compares opt-in eligibility watermarks with `ListIndexedConversations`. For missing or stale coverage, `readSettledReplacement` reads the same complete settled suffix as the indexer and suppresses superseded passages. Rebuild, unavailable storage or a non-cancellation index failure switches to durable search without a degraded result when fallback succeeds.
  - `ScanLiteralCandidates` streams recent passages narrowed by selective FTS5 postings or recency scans with optional `LIKE`. Go verifies case-insensitive substrings without stopwords or provider calls. Queries longer than the 160-rune overlap use a prefix probe and batched whole-block verification after the reader closes. Merge durable and indexed matches by block, sort by `created_at_ms DESC` with deterministic ties, and hydrate multi-passage hits for snippets and UTF-16 `match_ranges`. Tokenless literal fallback shares this path. See [ISS.61](../../issues/memory-exact-search-performance/solution.md) for ordering, SQLite boundaries and query plans.
- **Scoped session browsing (`memory_sessions`, `DEC.04`)**:
  - `HistorySource` resolves managed roots and their registered worktrees in one `subfleet.db` read snapshot. It filters, sorts (`updated_at_ms DESC, root_task_id DESC`), and pages the roots in Go before hydrating summaries only for the returned page. The listing contains managed root chats with `target_id`, `title` (with bounded opening-prompt fallback), optional `branch` and `other_worktree` provenance, optional `project` for `scope: all`, optional `archived`, `updated_at`, and `turns`. See [Memory tools](../../../mcp-contract.md#memory-tools) for the exact wire fields and bounds.
- **Single-conversation reads (`memory_get`, `memory_scan`, Web `In-Chat Find`, `DEC.04`)**:
  - Read directly from `HistorySource` (`subfleet.db`) via the canonical turn assembler.
  - `memory_get`: supports `from`/`to` (1-based turn range), `tail` (last N turns, mutually exclusive with `from`/`to`), `block_type`, `max_chars` (default `8,000`, max `16,000`), and opaque continuation `cursor` (encoding `{target, turn, block_idx, rune_offset, to, block_type}` bound to the canonical resolved conversation identity, mutually exclusive with `from`/`to`/`tail`) so a single 50,000-char tool output resumes cleanly across calls without data loss or infinite loops, re-authorizing on every call. Includes `subagent_target_id` on verified delegation markers (sourced from `managed_calls` / `call_targets`) and optional `branch` / `other_worktree` provenance.
  - `memory_scan`: exact case-insensitive literal substring search (never regex) across complete assembled block texts with optional `block_type` (`all` default, `conversation`, `thinking`, `tool_call`, `tool_output`), inclusive 1-based `from`/`to` turn bounds (`to >= from`), `offset` pagination (`>= 0`, default `0`), and `limit` (`1..20`, default `10`), counting filtered matches via lightweight folded containment and computing `±120`-rune context snippets only for returned hits alongside filtered `total_matches`, `has_more`, one-based turn numbers, and optional `subagent_target_id` on verified delegation markers.
  - Web `In-Chat Find`: runs the local Find selection policy (including committed open-turn content and visible `memory_*` tool results; works inside excluded projects and when `memory.enabled: false`; applies to managed chats and their delegated subagents), counts **matching entries** (matching [mockup.html](mockup.html)) via folded containment, returns bounded entry pages (`limit` default `200`, `offset`, `total_entries`, `has_more`), and computes snippets / UTF-16 `match_ranges` only for entries in the returned page.
- **`memory_sketch` (`FRQ.05`)**:
  - Reads assembled turns from `HistorySource`, projects onto conversation-only blocks (`user`, `assistant`, `outcome`, skipping turns without conversation blocks while keeping `total_turns` and 1-based `turn` ordinals aligned with `memory_get`), and fetches active-fingerprint chunk vectors for that conversation from `memorydb` (zero query-time inference calls).
  - Computes each turn's representative vector as the L2-normalized mean of its embedded chunks (falling back to structural outline if `< 50%` of eligible turns have vectors).
  - Reserves anchors for the opening turn, the final turn, and—when the final turn's reply is not `BlockAssistant`—the last earlier turn with an assistant reply. Scales the per-entry budget with `max_chars` (`entryCap = min(max(360, budget/n), max(1, budget/min(n, 4)))`, floor `min(entryCap, 60)`), clips excerpts on word boundaries (`clipSnippet`), and balances prompt and reply text when both exist. Selects intermediate turns inside the central window of the largest uncovered chronological gap (`margin = (width - 1) / 4`), ranking candidates by greedy max-min cosine distance when stored vectors cover at least half of eligible turns or by midpoint turn spacing otherwise, returns entries in strict chronological order within `max_chars` (default `4,000`, max `10,000`), and includes optional `branch` and `other_worktree` provenance.

### 4. Background Indexing, Generation Fencing, Reload, and Daemon Lifecycle

- **Coalescing dirty-ID wakeup (`usecase/live`, `DEC.08`)**:
  - `live.Service` implements `usecase/memory.ChangeSource` with exact methods `MemoryWake() <-chan struct{}` and `DrainDirtyMemory() ([]string, bool)`:
    - `ExecutionCommitted(id)` and `CallCommitted(owner)` record the dirty ID into a bounded mutex-protected set (`max 4096` entries; overflow flips `fullScan = true`) and non-blockingly signal buffered `memoryWake chan struct{}` (buffer `1`, safe even before `memory.Start` runs).
- **Startup, workers, reload, and shutdown (`internal/app/service.go`, `DEC.08`)**:
  1. `app.New`: opens `memorydb` *after* `bindWebListener` succeeds, registers `memoryDB.Close()` in `closeStartup()`, creates `httpAdapter := memoryhttp.New()` and wires `httpAdapter` explicitly as both `Embedder` and `Reranker` into `memory.New(memoryDB, queries, observations, httpAdapter, httpAdapter, cfg.Memory)` before `workspace`, `mcp`, `daemon`, `lifecycle`, and `webCtrl`. Pre-start `Status()`, `Rebuild()`, and `Close()` are all safe.
  2. `app.Serve`: after `s.executor.ResumeChats(admission)` returns, calls `s.memory.Start(admission)` which spawns workers immediately (never blocking `Serve`) using a `Serve`-scoped lifecycle context detached from `admission` only during clean drain:
     - Catch-up runs asynchronously inside the indexer worker: (a) checks `memory_meta.active_embedding_fingerprint` against startup config (dropping mismatched vectors if config changed offline), (b) calls `IndexStore.ListIndexedConversations` returning `(conversation_key, root_task_id, project_key, last_source_cursor, last_event_seq)` and reconciles against authoritative `HistorySource` eligible roots — purging any roots deleted or projects excluded before startup, (c) indexes missed settled turns, and (d) wakes the embedder.
  3. Steady-state indexer loop: waits on `ChangeSource.MemoryWake()`, debounces `250 ms`, drains `(dirtyIDs, fullScan)` via `DrainDirtyMemory()`, resolves each dirty ID to its affected conversation(s), and indexes newly settled turns. Any dirty ID skipped due to transient failure or fence bump is re-enqueued.
  4. Sequential embedder loop: checks active fingerprint once per pass, fetches up to `16` unembedded conversation-prose chunks (`user`, `assistant`, `outcome`; excluding `thinking`, `tool_call`, and `tool_output`, enforced by `memorydb` migration `003_exclude_thinking_embeddings.sql` and `proseKindClause`) for the newest pending root (`created_at_ms DESC, id DESC`), checks `genCtx` and `HistorySource` (verifying root still exists and project is not excluded), looks up reusable active-fingerprint vectors by `content_hash` (`LookupEmbeddingsByHash`) and deduplicates identical hashes within the batch before sending only missing unique passages (`document_prefix + text`, timeout `30s`) with `cenkalti/backoff/v7` (`2s -> 60s` on transient errors; skips a repeatedly failing batch for the current pass after bounded consecutive attempts and schedules a single quiet retry timer so one bad batch never starves the backlog), updates embeddings health only if config generation is still current, and commits reused and newly computed vectors under `writeMu` only if `fenceEpoch` still matches. `StatusCounts` reports `embeddings_pending` over embeddable prose chunks only.
  5. Reload (`usecase/daemon.apply`): immediately after infallible `s.catalog.Publish(*cfg)`, calls infallible `s.memory.ApplyConfig(cfg.Memory)`:
     - Computes `documentFingerprint = sha256(model + "\x00" + document_prefix)` (ignoring `query_prefix` and `api_key_env`; changing `base_url` with identical model+prefix keeps compatible vectors unless model/prefix changes).
     - Atomically swaps active config, clears stale diagnostics for changed/disabled providers, bumps `fenceEpoch` + rotates `genCtx` when `enabled` turns `false` or `documentFingerprint` changes, and wakes background workers to pause, catch up (`false -> true`), or delete mismatched `memory_embeddings` asynchronously.
  6. Shutdown (`app.Serve`): after `s.daemon.Close(ctx)` returns, calls `s.memory.Close(shutdownCtx)` (canceling `genCtx` and joining all worker/rebuild goroutines), then `memoryDB.Close()`, then `s.db.Close()`.
- **Generation-scoped cancellation + `writeMu` fence (`DEC.06`, resolving `B2`)**:
  - `usecase/memory` owns `writeMu sync.Mutex`, `fenceEpoch uint64`, and `genCtx` / `genCancel` (protected by `fenceMu sync.Mutex`).
  - Helper `snapshotFence()` locks `fenceMu` and returns `(epoch, genCtx)` **before** reading work or calling external providers.
  - `PurgeTasks`, `PurgeProject`, and `Rebuild` lock `fenceMu`, increment `fenceEpoch`, invoke `genCancel()`, create a fresh `genCtx`, release `fenceMu`, then acquire `writeMu` to delete/recreate in `memorydb`. This cancels active background batches and interactive calls from earlier generations and stops new dispatches or stale derived commits; it cannot retract HTTP bytes already transmitted to a remote server before exclusion took effect.
  - Post-commit `PurgeTasks` and `PurgeProject` run with `context.WithoutCancel(ctx)`, log errors, and record `storage_error` on failure without failing already-committed `subfleet.db` writes; the project stays durably excluded until re-included, reconciliation or rebuild cleans any leftover derived rows, and `storage_error` remains visible until rebuild or restart.

### 5. MCP Identity, Authorization, Schema Projection, and Tool Contracts

- **Full identity & authorization chain (`B6`, `DEC.07`, `DEC.09`)**:
  - Extend `delegation.Identity` with `ManagedRootID mo.Option[string]`, `RootProjectKey string`, and `RootProjectExcluded bool` (preserving existing child `Origin` fields for non-memory paths).
  - `repository/registration.ReadIdentity`: for delegated `sessionID`, resolves `task_owners` -> `managed_chats` -> `taskroot.NavigationCTE` + `projectid.Key` + `projects.memory_excluded` in one read snapshot.
  - `usecase/orchestrator` adds `ResolveManagedRoot(ctx, ownerID string)` returning `(RootProjectKey, RootProjectExcluded)` for a verified `ManagedBinding`.
  - Extend `controller/mcp.Usecase.ToolAccess(ctx, sessionID, binding)` to receive `mo.Option[delegation.ManagedBinding]` from `managedPrincipal(admitted)`.
  - `usecase/catalog` owns one shared helper `MemoryAccess(actor delegation.Identity) memory.Scope`:
    - Returns `ScopeNone` if `!cfg.Memory.Enabled`, `actor.ManagedRootID.IsNone()`, or `actor.RootProjectExcluded`.
    - Returns `ScopeAll` for a managed main chat (`actor.SessionID.IsNone()`).
    - Returns configured `role.MemoryScope` (`none` if role missing/removed from active catalog) for a delegated subagent.
  - **Call-time enforcement**:
    - Discovery (`tools/list`) uses `IdentifyForDiscovery` for delegated callers (allowing pre-acceptance startup listing); every actual `memory_*` invocation uses `Identify` (requiring an accepted delegated session) or verified `ManagedBinding` (requiring non-empty `Owner` and live managed proof), rejecting external standalone callers, removed roles, and excluded-project chats immediately even on a reused connection after reload or project exclusion!
    - `controller/mcp/arguments.go` (`projectInputSchema`, `projectMemoryRecall`, `projectMemoryScope`) projects caller-specific schemas without mutating shared SDK tool definitions: `memory_recall` omits both `scope` and `exclude_current` when `current` is the only allowed scope, omits `all` from `scope` when capped at `workspace`, and tailors `target_id` descriptions for delegation access and visible selectors.
    - `controller/mcp/presentation.go` (`presentSDKToolErrors`) resolves the caller's effective `memory.Scope` via the exact same `ToolAccess` / `callerShape` path as `listTools`, deep-cloning nested `scope` schema properties in `cloneInputSchema` so shared SDK tool schemas are never mutated and malformed calls to hidden/narrowed tools never leak omitted arguments or wider enum values.
    - Map domain memory rejections (`ErrMemoryDisabled`, `ErrScopeDenied`, `ErrTargetNotFound`, `ErrAmbiguousChildRef`) to concise actionable MCP errors in `controller/mcp/presentation.go`.
    - Update [docs/mcp-contract.md](../../../mcp-contract.md) tool inventory with the 5 new tools (descriptions reviewed manually, zero wording assertions in tests, zero unsolicited prompt injection).
- **Opaque reference & `target_id` resolution**:
  - `internal/domain/memory/ref.go` owns encoding and canonical ID validation for both agents and Workbench.
  - [Compact references](block-references.md) are opaque locators, not grants. The version-one header identifies the conversation kind and optional block kind. The numeric conversation ID and optional activity cursor and slot are unsigned varints. A big-endian CRC-16/CCITT-FALSE covers those bytes before unpadded URL-safe Base64 encoding with the `mref_` prefix.
  - On opening a stream row menu, `GET /api/v1/web/memory/references` resolves that row from settled history with the current project policy. Only readable block kinds and tokens are returned; an open turn has no tokens. The menu refreshes on settlement.
  - Resolution for `memory_recall`, `memory_get`, `memory_scan`, and `memory_sketch` (`target_id` optional on all four; on `memory_recall` it is mutually exclusive with `scope` and `exclude_current: true` and resolves either a user chat tree or one subagent session, while `exclude_current` requires a scope wider than `current`):
    1. Omitted -> caller's own conversation (or scope default for `memory_recall`).
    2. Matches `sf-<N>` -> lookup directly owned children of caller (`ResolveDirectChildren`); if 1 matches -> use it; if `> 1` match -> return `ErrAmbiguousChildRef` guiding caller to pass the opaque `mref_...` obtained from `memory_recall`, verified start markers (`subagent_target_id`), or copied child references (not `memory_sessions`, which lists root chats only).
    3. Matches `mref_*` -> decode kind + ID, resolve target's actual managed root and root `project_key` + `memory_excluded` via `HistorySource`, and verify `callerScope` (`current` = same `root_task_id`; `workspace` = same `root_project_key`; `all` = any non-excluded managed root).
- **MCP tool contract & linked-worktree provenance:** [Memory tools](../../../mcp-contract.md#memory-tools) defines the caller-specific schemas, inclusive UTC/RFC 3339 date bounds, budgets, and minimal responses. `memory_recall`, `memory_sessions`, `memory_sketch`, and `memory_get` include optional `branch` (sanitized known worktree branch) and `other_worktree` (`true` when the root belongs to a different active ready worktree than the caller). Recall uses `subagent` and bounded snippets instead of neighboring turns; listings omit nested subagent summaries. Read and scan results use turn numbers and `next_cursor` / `offset` where applicable rather than echoed references or duplicate range/truncation fields. Operator search still retains ranking diagnostics and jump coordinates.

### 6. TypeSpec HTTP Contracts and `RM29` `around_cursor` Integration

- **TypeSpec additions (`api/operator/main.tsp`)**, regenerated via `task generate` (`oapi-codegen` Go server/client + `openapi-typescript` TS types + handwritten fetch wrappers in `web/src/api/client.ts`):
  - `WebTask` and `WebSessionSummary` (including `WebSessionDetail`) omit `memory_ref` unless memory is enabled and their managed root's project is included. Inspection resolves session policy with `memoryRoot` in the same snapshot as the session metadata. A workspace change refreshes watched SSE session summaries, where eligibility participates in change detection. Workbench also applies fresh task session summaries to its open detail cache without reloading the transcript.
  - Add `memory_excluded: boolean;` to `WebTaskProject` (embedded by `WebProjectSummary`) and `WebProject` (extended by `WebProjectInspection` and `WebProjectDetail`).
  - Add `@query @minValue(1) around_cursor?: int64` to `GetTask` (`GET /api/v1/web/tasks/{id}`) and `GetSessionDetail` (`GET /api/v1/sessions/{id}`), validated in `internal/controller/web/pagination.go` (`parseTimelinePage`) and wired in both `controller/web/tasks.go` and `controller/web/handlers.go` as mutually exclusive with `before`, `after`, and `seek`.
  - Inside `usecase/webmonitor`: check **exact membership** of `around_cursor` in `historyPositions` (not `rank`'s insertion point!) inside the pinned read snapshot; when present, convert to its 0-based ordinal and route into existing `seekTaskWindow` (tasks) or `sessionPageReader.seek` (sessions); if the cursor no longer exists (stale hit), return HTTP 404 / stale indicator rather than silently highlighting an unrelated row.
  - New `@tag("web")` operations:
    1. `GET /api/v1/web/memory/search` (`SearchMemoryHistory`): queries `q`, `scope` (`"current" | "project" | "all"`), `task_id?`, `session_id?` (for Subagent Detail `Current chat` scope), `project_key?`, `include_archived?` (optional bool, default `true`), `include_subagents?` (optional bool, default `true`), repeated `block_kind?` (`("conversation" | "thinking" | "tool_call" | "tool_output")[]`, default `["conversation"]`), `period?` (`"all" | "1d" | "7d" | "30d"`), `exact?`, `limit?` (`1..50`, default `20`). Returns `WebMemorySearchResponse` (`mode`, `degraded_reason?`, `excluded_projects_omitted`, `hits[]` with required `memory_ref`, `id`, `task_id`, `session_id?`, `title`, `project_key`, `project_name`, `role?`, `archived`, `block_kind`, `turn_ordinal`, `anchor_cursor`, `anchor_slot`, `created_at`, `snippet`, `match_ranges[]` as UTF-16 `{ start, end }`, `semantic_only`). Returns `400` on invalid filters/empty query, `409` if `memory.enabled: false`.
    2. `GET /api/v1/web/memory/find` (`FindInConversation`): queries `task_id?`, `session_id?` (mutually exclusive, one required), `q`, `limit?` (`1..200`, default `200`), `offset?` (`>= 0`). Returns `WebConversationFindResponse` (`total_entries`, `has_more`, `matches[]` with `anchor_cursor`, `anchor_slot`, `turn_ordinal`, `block_kind`, `created_at`, `snippet`, `match_ranges[]` in UTF-16 code units). Returns `404` on unknown/external target.
    3. `GET /api/v1/web/memory/status` (`GetMemoryStatus`): optional queries `summary?: boolean` (when `true`, returns only `{ enabled }` for cheap startup/reload gating) and `project_key?: string` (adds `project: { excluded, indexing_queued, chunks_count, chats_count, archived_chats_count }`). Full response returns `enabled`, `interactive_mode` (`disabled|full_text|hybrid|full_text_fallback`), `embeddings` (`status`, `model?`, `error?`), `reranker` (`status`, `model?`, `error?`), `index` (`chunks_total`, `embeddings_pending`, `embeddings_eta_seconds?`, `rebuilding`, `rebuild_done?`, `rebuild_total?`, `rebuild_eta_seconds?`, `storage_error?`), and optional `project`.
    4. `POST /api/v1/web/memory/rebuild` (`RebuildMemoryIndex`) -> `202 Accepted` (after single-flight admission) or `409 Conflict` (`ErrorDetail` if rebuild is already running or memory is disabled).
    5. `PUT /api/v1/web/projects/{projectKey}/memory` (`UpdateProjectMemory`): routed to `usecase/workspace` with body `{ excluded: boolean }`, returning compact receipt `WebProjectMemoryReceipt` (`project_key`, `excluded`, `indexing_queued`); frontend refetches `GET /api/v1/web/memory/status?project_key=...` for refreshed chunk counts and any `storage_error` diagnostics.

### 7. Web Workbench UI Implementation (`web/src/`, matching [mockup.html](mockup.html))

- **Strict startup bundle budget discipline (`V2`, `NRQ.01`)**:
  - Current `index-*.js.br` leaves ~7.5 KiB below the `140 KiB` entry cap (`web/build/startupPolicy.ts`). Therefore:
    - Keep startup-entry additions minimal (`< 1–2 KiB` Brotli): only the `26×26px` ghost Search/Find triggers, `Ctrl/Cmd+K` and `Ctrl/Cmd+F` keydown listeners, and lightweight `GET /api/v1/web/memory/status?summary=1` check.
    - Lazy-load `GlobalSearchOverlay.tsx`, `ConversationFindBar.tsx`, and `MemorySettingsSection.tsx` via `React.lazy` + `Suspense` + `ChunkErrorBoundary`, registering their module patterns and CSS selectors (`.sf-search-modal`, `.sf-findbar`, `.sf-memory-settings`) in `web/build/startupPolicy.ts` `deferredModules` / `deferredCssSelectors`.
    - Keep `ProjectMemoryTab.tsx` inside the already-lazy `ProjectSettingsModal.tsx` (`ProjectDialogs.tsx`).
- **Global Search (`GlobalSearchOverlay.tsx`, `TopBar.tsx`, `MonitorShell.tsx`, `SearchIcons.tsx`)**:
  - `TopBar`: renders `26×26px` ghost `Search` button (`SearchIcon`, balanced `16×16` lens) left of `Workspace board` when `memoryEnabled` is true (revalidated on `TopBar` `Reload config` success/warning; hides/closes overlay if reload disables memory).
  - `GlobalSearchOverlay`: default scope `Project` when launched from a project's `Search history` menu (`⋮` or right-click, available for non-excluded projects in both Active and Archive sidebars even when the project has zero active chats) or when an included project/chat is selected (else `All projects`); orders scope buttons as `Current chat | All projects | Project` and exposes a contextual searchable inline project selector (`SearchSelect`, lazily merging `GET /api/v1/web/projects` on open and omitting excluded projects) directly beside `Project` only when `Project` scope is active (hiding it in `Current chat` and `All projects`); replaces the single content dropdown with inline multi-select toggle chips (`Messages` active by default; `Thinking`, `Tool calls`, `Tool output` opt-in, keeping at least one active) alongside `Archived`, `Subagents`, and rolling time range (`Any time`, `Last 24h`, `Last 7d`, `Last 30d`); passes `session_id` when `Current chat` is selected from Subagent Detail; empty query shows a quiet 3-character minimum prompt (no un-jumpable title-only rows); requires at least 3 trimmed characters before dispatching a request (showing remaining-character guidance for 1–2 characters), debounces typed query changes (`180ms`, clearing immediately below 3 characters) and drives a flicker-free loading state via `useDelayedValue` (swapping the fixed leading search icon to a spinner, showing `Searching…` when no hits are displayed yet, and keeping prior hits gently dimmed while refining without height jumps); focuses & selects input on open, traps modal `Tab`, restores focus on `Escape`/`×`, exposes single `Exact` toggle (no `Rerank`, no `Esc` badge, no shortcut footer), preserves `Degraded` -> `View diagnostics` link and `Empty` -> `Search all content`, `Search all projects`, and `Turn off Exact` query-preserving recovery actions; renders `<mark>` strictly from UTF-16 `match_ranges`, stacks hit identity and metadata consistently along the left axis so `All projects` results lead with a prominent high-contrast neutral project badge (`EntityIcon kind="project"` + project name), omits redundant `Conversation` and internal `Turn N` labels while adding explanatory tooltips on remaining badges (`Thinking`, `Tool call`, `Tool output`, `Outcome`, `Archived`, subagent role, and `Semantic`), aligns unmatched continuation-chunk snippets to clean word boundaries with a leading `…`, and formats `Copy` citation timestamps client-side through `web/src/utils/time.ts` (`formatDateTime` / `formatFullDateTime`) via real `useCopyText` beside the preserved date (hover/focus on desktop reserving `0px` at rest for hidden `Copy`, inline on `@media (hover: none)`).
  - Selecting a hit navigates to `/tasks/${hit.task_id}` or `/tasks/${hit.task_id}/sessions/${hit.session_id}` with transient route state `{ memoryJump: { aroundCursor, anchorSlot, expandTool, token } }`. `MonitorShell` systematically synchronizes `useChatList` between Active and Archive views (and expands the target project) whenever navigation lands on a confirmed conversation whose archive state differs from the sidebar (including Global Search, Workspace Board, direct URLs, browser history, and in-place restores), while preserving manual `Archive` / `Back to chats` browsing and active-archive neighbor redirects. `useTask` / `useSessionDetail` extend handwritten `TimelinePage`/`timelineQuery` (`client.ts`) with `around_cursor`, retain jump intent across cold archived/subagent loads, locate the exact loaded row key (`firstDisplayCursor` or `(cursor, slot)`), pass its 0-based row rank (never the raw cursor!) to `useHistorySeek`, auto-expand collapsed tool content when `expandTool` is true, apply a temporary highlight, and show a non-blocking notice if the target cursor is stale/deleted.
- **In-Conversation Find (`ConversationFindBar.tsx`, `TaskHeader.tsx`, `SessionHeader.tsx`, `SearchIcons.tsx`, `History.tsx`, `TranscriptView.tsx`)**:
  - Available on managed chats and their delegated subagents regardless of `memory.enabled` or `projects.memory_excluded`. Uses `FindInConversationIcon` (`16×16` text-search lines + corner lens), separated from `Stop` by a vertical divider consistently in both `TaskHeader` (`[Stop] | [Find] [+] ...`) and `SessionHeader` (`[Stop] | [Find]`).
  - `Ctrl+F` / `Cmd+F` opens/focuses `ConversationFindBar` whenever a managed chat or subagent view is open and no modal dialog is active; a second `Ctrl+F` / `Cmd+F` while already open falls through without `preventDefault()` to native browser find.
  - Steps by matching entries (`‹`/`›`, `Enter`/`Shift+Enter`), requires at least 3 trimmed characters before querying (showing `min 3` in the fixed-width counter slot for 1–2 characters), immediately cancels stale in-flight requests on query edits, shows a delayed circular spinner in its fixed leading icon slot while a find query or page fetch is pending, clears all `<mark>` highlights at `0 / 0`, jumps across unloaded pages via `around_cursor`, and keeps `FloatingScrollNav` (`↑`/`↓`) clear of the find bar on both desktop and narrow viewports.
- **Settings & Project Memory (`TopBar.tsx`, `MemorySettingsSection.tsx`, `TaskLifecycleMenu.tsx`, `ProjectSettingsModal.tsx`, `ProjectTabs.tsx`, `ProjectMemoryTab.tsx`, `Chats.tsx`)**:
  - `TopBar` Settings popover clamps width/height with internal scroll (`max-height: calc(100vh - 72px); overflow-y: auto`) and mounts lazy `MemorySettingsSection` on open (polling status every `2s` while `rebuilding || indexing_queued || (embeddings_pending > 0 && embeddings?.status !== 'unavailable')` and every `4s` while open and idle with memory enabled so settled turns refresh live, stopping completely on unmount or when disabled). `MemorySettingsSection` anchors `Rebuild index` in the `Memory & Search` header row so changing progress, ETA, or provider errors never shift the button vertically, aligns `<dl>` rows via a shared two-column grid (`Reranker` carries its agent-recall explanation in a tooltip), and renders a fixed two-line `Index` block with grouped integer counts (`<N> chunks` plus `Rebuilding done / total chats · ~ETA`, `<N> to embed · ~ETA`, `Check storage error` when a storage error is present while idle, or `Up to date`).
  - Propagate `is_git` through `TaskLifecycleMenu -> Chats -> MonitorShell -> ProjectDialogs -> ProjectSettingsModal`; unlock `Project settings` for non-Git projects too (`DEC.09`), mounting `Worktrees` and `Setup script` panels strictly when `is_git` is true, and generalize `ProjectTabs` keyboard navigation across 1, 2, or 3 tabs (verifying `AddProjectModal`).
  - `ProjectMemoryTab` fetches `GET /api/v1/web/memory/status?project_key=...`, confirms exclusion (restoring focus to switch on Cancel), shows configured-provider disclosure before re-inclusion and `Indexing queued` after re-inclusion, and invalidates search/status caches alongside `workspace_changed` / `tasks_deleted` SSE updates so the sidebar `No memory` badge updates immediately.

### Folder structure

```txt
- api/operator/ (existing) - Extend `main.tsp` with memory endpoints, `memory_excluded` fields, and `around_cursor`; regenerate Go/TS outputs via `task generate`.
- internal/domain/memory/ (new) - Slim cross-layer types (`Scope`, `BlockKind`, `RetrievalMode`, `ProviderHealthStatus`, domain errors).
- internal/domain/config/ (existing) - Add `MemoryConfig`, `MemoryEmbeddingsConfig`, `MemoryRerankerConfig`, and `Agent.MemoryScope`.
- internal/domain/delegation/ (existing) - Add `ManagedRootID`, `RootProjectKey`, and `RootProjectExcluded` to `Identity`.
- internal/domain/workspace/ (existing) - Add `MemoryExcluded bool` to `Project`.
- internal/pkg/subfleetmcp/ (existing) - Add `MemoryOp` classifier for the 5 `memory_*` tools.
- internal/pkg/projection/transcript/ (relocated from `internal/usecase/transcript`) - Shared pure delegated projector plus finalization/slot/correlation helpers.
- internal/infra/antigravity/mcptool/ (existing) - Recognize `subfleetmcp.MemoryOp` in `isSubfleetTool`.
- internal/config/ (existing) - Parse and strictly validate `memory:` YAML block and `agents.<role>.memory_scope` (before driver decoding).
- internal/usecase/memory/ (new) - `service.go`, `interfaces.go`, `assemble.go`, `hygiene.go`, `chunk.go`, `literal.go`, `literal_search.go`, `ranking.go`, `vector.go`, `sketch.go`, `indexer.go`, `embedder.go`, `search.go`, `agent_tools.go`, `diagnostics.go`.
- internal/repository/memorydb/ (new) - `service.go`, `migrate.go`, `migrations/001_initial.sql` through `005_exact_search_indexes.sql`, `write.go`, `query.go`, `literal.go`, `fts.go`, `vectors.go`.
- internal/repository/sqlite/migrations/ (existing) - Add `028_project_memory_exclusion.sql` (and update `migrate_integration_test.go` version check).
- internal/repository/inspection/ (existing) - Add `memory_source.go` implementing `usecase/memory.HistorySource`; update `checkouts.go` to scan `memory_excluded`.
- internal/repository/registration/ (existing) - Extend `ReadIdentity` with managed-root lineage, root `project_key`, and `memory_excluded`.
- internal/repository/workspace/ (existing) - Add non-promoting `UpdateMemoryExclusion` and read `memory_excluded`.
- internal/infra/memoryhttp/ (new) - `service.go` implementing stateless `Embedder` and `Reranker` over one pooled `*http.Transport`.
- internal/usecase/{catalog,mcp,orchestrator,lifecycle,workspace,daemon,live,webmonitor}/ (existing) - Consumer interfaces and integration hooks per `architecture.md`.
- internal/controller/{mcp,web}/ (existing) - Register 5 `memory_*` tools with binding-aware projection and validation-error advice; add Web memory handlers, `around_cursor` validation, and `memory_excluded` mappings.
- internal/app/ (existing) - Post-bind `memorydb` open, composition wiring, `Serve`-scoped worker start, and post-`daemon.Close` shutdown.
- web/src/components/memory/ (new) - Lazy-loaded `GlobalSearchOverlay.tsx`, `ConversationFindBar.tsx`, `MemorySettingsSection.tsx`, and `ProjectMemoryTab.tsx`.
- web/src/ (existing) - Minimal triggers/listeners, `client.ts` wrappers, `TaskLifecycleMenu`, `ProjectSettingsModal`, `ProjectTabs`, `Chats`, `History`, `TranscriptView`, and `web/build/startupPolicy.ts`.
- docs/mcp-contract.md (existing) - Document the 5 new `memory_*` tools in the inventory.
- tests/ (existing) - Public daemon end-to-end tests covering all 13 scenarios in `scenarios.md`.
```

### Data Models

- **`domain/config.MemoryConfig`**:
  - `Enabled bool` (default `true` when omitted; explicit `false` disables)
  - `Embeddings mo.Option[MemoryEmbeddingsConfig]` (`BaseURL string`, `Model string`, `APIKeyEnv mo.Option[string]`, `QueryPrefix string`, `DocumentPrefix string`, `Timeout time.Duration` defaulting to `30s`)
  - `Reranker mo.Option[MemoryRerankerConfig]` (`BaseURL string`, `Model string`, `APIKeyEnv mo.Option[string]`, `Timeout time.Duration` defaulting to `15s`)
- **`domain/memory.Scope`**: ordered enum `ScopeNone < ScopeCurrent < ScopeWorkspace < ScopeAll` with `Allows(requested Scope) bool` and `ParseScope(string) (Scope, error)`.
- **`domain/memory.BlockKind`**: `BlockUser`, `BlockAssistant`, `BlockThinking`, `BlockToolCall`, `BlockToolOutput`, `BlockOutcome`.
- **`domain/memory.RetrievalMode`**: `ModeDisabled`, `ModeFullText`, `ModeHybrid`, `ModeFullTextFallback`, `ModeExact`.
- **`domain/memory.ProviderHealthStatus`**: `ProviderDisabled`, `ProviderHealthy`, `ProviderUnavailable`.
- **SQLite schemas**: `projects.memory_excluded` in `subfleet.db` (`028_project_memory_exclusion.sql`); `memory_meta`, `memory_conversations`, `memory_chunks`, `memory_chunks_fts` (with Goose StatementBegin/End triggers), and `memory_embeddings` in `<state_dir>/memory.db` (`001_initial.sql`).

### Programming Interfaces

All ten consumer-owned interfaces carry strict compile-time implementation assertions (`var _ consumer.Iface = (*Impl)(nil)`) checked by `ifaceguard`:

- `internal/usecase/memory/interfaces.go`:
  - `IndexStore` (`*repository/memorydb.Service`): `StatusCounts`, `UpsertConversationChunks`, `DeleteByRoots`, `DeleteByProject`, `ListIndexedConversations`, `LoadBlockPassages`, `SearchFTS`, `ScanLiteralCandidates`, `ScanVectors`, `LoadConversationVectors`, `NextUnembeddedBatch`, `LookupEmbeddingsByHash`, `SaveEmbeddings`, `ClearMismatchedEmbeddings`, `ActiveEmbeddingFingerprint`, `SetActiveEmbeddingFingerprint`, `StorageError`, `Recreate`.
  - `HistorySource` (`*repository/inspection.Service`): `ResolveEligibleConversations`, `ListSessionsPage`, `ReadManagedConversation`, `ReadSuggestionConversation`, `ReadDelegatedConversation`, `ListDirtyCandidates`, `ResolveRootEligibility`, `ResolveDirectChildren`, `ResolveConversationIdentity`, `ResolveProjectCounts`. `ResolveEligibleConversations` returns `EligibleConversations.Watermarks` in the same snapshot when `HistoryFilter.IncludeWatermarks` is set for explicit or possible tokenless literal search.
  - `ChangeSource` (`*usecase/live.Service`): `MemoryWake() <-chan struct{}`, `DrainDirtyMemory() ([]string, bool)`.
  - `Embedder` & `Reranker` (`*infra/memoryhttp.Service`, wired into both constructor parameters): `Embed(ctx, EmbedRequest) ([][]float32, error)`, `Rerank(ctx, RerankRequest) ([]RerankScore, error)`.
- Consumer ports implemented by `*usecase/memory.Service`:
  - `usecase/mcp.Memory` (`Recall`, `Get`, `Scan`, `Sessions`, `Sketch`)
  - `controller/web.MemoryUsecase` (`SearchHistory`, `FindInConversation`, `Status`, `Rebuild`)
  - `usecase/lifecycle.MemoryPurger` (`PurgeTasks`)
  - `usecase/workspace.MemoryProjectSync` (`PurgeProject`, `EnqueueProject`)
  - `usecase/daemon.MemoryConfigSync` (`ApplyConfig`)

### Contracts

- **YAML configuration (`config.yaml`)** — strict decoding in `internal/config`, rejecting unknown keys under `memory`, `embeddings`, and `reranker`, consuming `memory_scope` before driver decoding in `readAgent`:
  ```yaml
  memory:
    enabled: true
    embeddings:
      base_url: http://127.0.0.1:11435/v1
      model: bge-m3
      # api_key_env: OPENROUTER_API_KEY
      # query_prefix: ""
      # document_prefix: ""
      # timeout: 30s
    reranker:
      base_url: http://127.0.0.1:11435/v1
      model: bge-reranker-v2-m3
      # api_key_env: OPENROUTER_API_KEY
      # timeout: 15s
      # min_score: -5.0

  agents:
    analyst:
      backend: ...
      description: ...
      memory_scope: workspace   # none (default) | current | workspace | all
  ```
  Validation rules: `base_url` must be valid `http://` or `https://`; `model` non-empty when provider configured; `api_key_env` valid env var name if set (if unset/empty at call time, provider reports an actionable error and degrades cleanly without crashing); `timeout > 0` (interactive query embedding caps at `min(embeddings.timeout, 5s)`; background embedding uses `embeddings.timeout` default `30s`; reranker uses `reranker.timeout` default `15s`); optional `reranker.min_score` must be a finite number; `memory_scope` validates `none|current|workspace|all`.
- **External HTTP providers (`infra/memoryhttp`)**:
  - Embeddings: `POST <base_url>/embeddings` (`{"model", "input"}`), validates HTTP 2xx, matching result count, valid distinct `index` alignment, uniform vector `dims`, and finite nonzero L2 norm, returning unit-normalized vectors (failing the stage cleanly on malformed response without failing recall; error bodies are bounded to 64 KiB with a truncation note and configured API keys are redacted).
  - Reranker: `POST <base_url>/rerank` (`{"model", "query", "documents", "top_n"}`), validates HTTP 2xx, unique in-range `index` values, and finite scores (degrading cleanly on malformed response; same 64 KiB error-body cap and key redaction).
- **MCP tools & Web HTTP API**: Specified in Sections 5 and 6 (`api/operator/main.tsp` + `task generate` + `docs/mcp-contract.md`).

### Behavior and Configuration

- **Acceptance verification matrix (all 13 scenarios in [scenarios.md](scenarios.md))**:
  - Public daemon end-to-end tests in `tests/` (with deterministic loopback provider stubs, event barriers, `-race`, and `task check` wall-time baseline check) + package integration/unit tests + frontend Vitest & browser checks:
    - `FRQ.01` & `FRQ.06`: managed/nested/external roots, archive/restore, all three permanent-delete paths, root-project ownership, excluded-project blocking (both retrieval and agent tool omission/call denial even on reused connections), `memory_*` marker-only indexing across eager/alias/canonical tool forms, role scopes (`none`/`current`/`workspace`/`all`), malformed hidden-tool and out-of-scope calls, and multi-registration `sf-N` collision recovery.
    - `FRQ.02`, `FRQ.03`, `FRQ.04`: immediate lexical hits with delayed embeddings, startup orphan reconciliation & backlog catch-up after restart, `model`/`document_prefix` switch during active batch vs. zero-cost `query_prefix` change, disable/re-enable, corrupt `memory.db` online `Recreate`, independent provider failures & malformed responses, >60-chunk noisy bilingual corpus verifying pre-truncation prose balance + overlap dedup + single-token noise floor, agent-only reranking, and zero provider calls on `Exact`.
    - `FRQ.05.1` & `FRQ.05.2`: linked worktree grouping, recent hit in old chat, over-budget `memory_get` intra-turn `cursor` continuation, `memory_sessions` title fallback and paging, and references shared by Workbench and MCP, pre-compaction omitted-`target_id` self-recall, regex-metacharacter literal scan, and `memory_sketch` with full/partial/no vectors and oversized opening turn clipping (0 external calls).
    - `FRQ.07`, `FRQ.08`, `FRQ.09`, `NRQ.01`, `NRQ.02`, `NRQ.03`: cold archived & subagent `around_cursor` jumps (paired `Tool output`, blank-prefix multi-delta, replacement snapshot, hidden echo, stale hit notice), entry-based `In-Chat Find` (active, excluded, disabled, Unicode UTF-16 ranges, 3->2->1 unloaded jump, stale cancel, 0/0 clear, second `Ctrl+F` native fallthrough), Git and non-Git `ProjectSettingsModal` + all 3 `memory_excluded` readback paths + sidebar `No memory` badge + live progress polling, race-enabled live streaming during rebuild, outbound stub inspection verifying zero excluded-project/base64/Subfleet-token leakage (including rerank & opt-out races), `task build-web` startup bundle check (`<= 140/550 KiB`), and dark/light/compact (`780×650`, `390×844`, touch) visual verification.
- **Operator application**: Edit `memory:` or `agents.<role>.memory_scope` in `config.yaml` and click `Reload config` (`POST /api/v1/reload`); `RefreshTools` updates connected MCP clients automatically, while server-side project-exclusion enforcement takes effect immediately even on cached client tool lists.

## Performance and Resource Considerations

- **Storage footprint**: 10,000 chunks at 1024 float32 dims require ~41 MB for raw vector BLOBs alone and ~60–90 MB total including verbatim text, FTS5 tables, B-tree indexes, and WAL overhead.
- **Latency & reader headroom**: `memory.db` isolates all index writes from `subfleet.db`'s single WAL writer; `subfleet.db` read snapshots close before any HTTP I/O so the 4-connection reader pool is never pinned. Global `Exact` avoids routine transcript replay without a trigram index. Broad or absent terms can still scan all selected passages; selective hits stop after the cutoff timestamp group.
- **Background CPU restraint**: Single sequential embedder worker (`16`-chunk batches, `250 ms` dirty-ID debounce) keeps CPU-only local hosts responsive alongside active coding and test suites.
- **Web startup bundle headroom**: With current volatile entry JS at ~135.8 KiB vs. the `140 KiB` Brotli cap (~7.5 KiB headroom), `GlobalSearchOverlay`, `ConversationFindBar`, `MemorySettingsSection`, and their CSS are strictly lazy-loaded and guarded in `web/build/startupPolicy.ts`.

## Rollout and Data Migration

- **Forward migration**: Upgrading `subfleet` applies Goose migration `028_project_memory_exclusion.sql` on `subfleet.db` (defaulting existing projects to `memory_excluded = 0`) and automatically initializes `<state_dir>/memory.db` after TCP listeners bind. Startup catch-up backfills existing active and archived managed history asynchronously. Migration `005` runs on open for existing derived stores, preserving embeddings and requiring no further `subfleet.db` migration.
- **Recovery vs. binary downgrade**: Deleting `<state_dir>/memory.db` or running `Rebuild index` (`IndexStore.Recreate`) provides full forward recovery of the derived index without touching durable history. Binary downgrade after migration `028` is not supported (Subfleet's `internal/repository/sqlite/migrate.go` intentionally rejects a `subfleet.db` schema newer than the running binary).

## Security Considerations

- Subfleet runs as a single-owner local developer daemon on loopback (plus optional trusted LAN `server.web`, per [docs/arch.md](../../../arch.md)).
- Provider API keys are supplied strictly via `api_key_env` names in `config.yaml` and are never emitted in HTTP/MCP responses, error text, or logs.
- Context hygiene strips Subfleet-owned protocol fields (`orchestrator_token`, `sfo_*` tokens, structured Subfleet workflow/subagent tool coordinates, raw `init` output), `memory_*` tool-result bodies, and structured binary attachments / explicit `data:...;base64,` URIs prior to indexing, agent reads, and outbound provider calls while preserving durable records in `subfleet.db`. Generation-scoped cancellation + `writeMu` fencing stops new excluded-project dispatches to both embeddings and reranker endpoints and cancels in-flight calls (without promising network-level retraction of bytes already on the wire). Provider error diagnostics redact configured API keys and cap raw response bodies at 64 KiB.

## Overengineering and Overspecification Considerations

- **Complexity**:
  - Relocating pure `internal/usecase/transcript` -> `internal/pkg/projection/transcript` and sharing finalization/slot correlation eliminates duplicate delegated projection and guarantees exact `RM29` jump anchors.
  - Pre-truncation prose/tool quotas and single-token lexical dampening (`w_lex_eff`) fix verified failure modes on noisy tool-heavy bilingual histories with ~30 lines of pure Go and zero new dependencies.
  - One generation-scoped `genCtx` + `writeMu` + monotonic `fenceEpoch` prevents both TOCTOU write resurrection and excluded-project provider dispatches across concurrent requests without per-project lock tables or a durable outbox.
- **Rejected proposals and accepted limitations**:
  - *Guessing Subfleet `memory_*` tool identity on generic ACP peers that emit no server attribution*: Rejected to avoid accidentally stripping unrelated third-party tools; accepted limitation that generic peers without server attribution retain verbatim output until profile normalization supplies server identity.
  - *Migrating live managed-chat projection out of `web/src/state/taskHistory.ts`*: Rejected as disproportionate for RM49; mirroring `taskHistory.ts` visibility rules in `assemble.go` guarantees anchor parity at a fraction of the diff.
  - *Adding a durable purge outbox, tombstone table for permanently deleted projects, or native ANN vector extension (`sqlite-vec`)*: Rejected as disproportionate for a single-owner local daemon; startup orphan reconciliation and pure-Go cosine scans meet all requirements.
  - *Heuristic detection of unframed bare base64 or arbitrary embedded workflow JSON in user prose/code*: Rejected as disproportionate and prone to corrupting valid code, CI configs, or identifiers; structured image attachments are never loaded, explicit `data:...;base64,` URIs and explicit `orchestrator_token` / `sfo_*` patterns are redacted, and Subfleet workflow/subagent calls are parsed structurally via `subfleetmcp`.
  - *Mirroring journal-only failed managed workflow diagnostics in local `In-Chat Find`*: Accepted rare limitation when a failed workflow mutation produces no matching native error echo or distinct journal-only text, keeping managed workflow failure pairing inside `webmonitor`.
- **Overall assessment**: Every added table, port, and lazy chunk maps directly to an approved requirement and verified codebase constraint with zero new third-party dependencies.
- **Implementation discretion**: Unexported helper names, internal file splits under 500 lines, exact RU/EN stopword word lists, highlight fade timing, and test fixture layout remain at the implementer's discretion.

## Open Questions

No open questions.

## References

- [problem.md](problem.md) - Approved problem statement.
- [terms.md](terms.md) - Approved feature glossary.
- [prd.md](prd.md) - Approved requirements (`FRQ.01`–`FRQ.09`, `NRQ.01`–`NRQ.03`).
- [scenarios.md](scenarios.md) - Approved end-to-end verification scenarios.
- [mockup.html](mockup.html) - Approved conceptual Web Workbench UI mockup (dark/light, Git and non-Git project modals).
- [architecture.md](architecture.md) - Approved system architecture (`DEC.01`–`DEC.09`).
- [docs/arch.md](../../../arch.md) - Subfleet system architecture.
- [docs/mcp-contract.md](../../../mcp-contract.md) - Agent-facing MCP contract rules.
- [docs/guidelines/ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) - Web Workbench controls, headers, and stream navigation rules.
- [docs/guidelines/ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md) - Web Workbench timing, icons, and metadata rules.
- [docs/specs/features/web-workbench-stream-scrollbar/solution.md](../web-workbench-stream-scrollbar/solution.md) - `RM29` ordinal seek and virtualization mechanics.
