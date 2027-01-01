# Technical Solution: Global `Exact` History Search Performance (`ISS.61`)

## Problem Statement

See [problem.md](problem.md) (`PRM.01`, `PRB.01`) and [analysis.md](analysis.md), together with the parent feature specification in [session-memory-and-search/prd.md](../../features/session-memory-and-search/prd.md), [session-memory-and-search/architecture.md](../../features/session-memory-and-search/architecture.md), and [session-memory-and-search/solution.md](../../features/session-memory-and-search/solution.md).

Global Search with `Exact` enabled stalls for 15+ seconds on mature multi-gigabyte local histories because `Service.literalPool` bypasses `memory.db` completely and replays all eligible conversations from `subfleet.db`, compounded by a missing `c.attempt_id IS NOT NULL` predicate in `affectedManagedAttempts` that triggers a full scan of `session_activity` for every managed chat.

Resolved design constraints for this fix:
- Adopt `OPT.01` from [analysis.md](analysis.md) (`memory.db`-first `Exact` search without an FTS5 `trigram` virtual table).
- Order `Exact` hits by matched fragment recency (`created_at_ms DESC`) across eligible conversations.
- Backward compatibility for the derived `memory.db` index and internal Go contracts is not required (the derived index may be migrated or rebuilt), while all existing durable session data in `subfleet.db` must be preserved intact.

## Proposed Solution

Replace the `subfleet.db`-only loop in `Service.literalPool` with a `memory.db`-first recency-ordered literal retrieval pipeline that preserves exact Unicode case-insensitive substring matching (subject to two narrow documented SQLite engine exceptions), zero-lag freshness for recently settled turns, and automatic fallback to `subfleet.db` whenever `memory.db` is degraded, rebuilding, or fails mid-query. At the same time, fix the `affectedManagedAttempts` SQL query plan and complete-suffix invariant in `subfleet.db` (speeding up fallback reads, `In-Chat Find`, agent single-conversation reads, and index rebuilds) and add an ASCII fast-path in `foldRune`.

### 1. Fix `affectedManagedAttempts` SQL Query Plan and Suffix Coverage (`internal/repository/inspection`)

In `internal/repository/inspection/memory_managed.go`, update `affectedManagedAttempts` so SQLite drives both `UNION ALL` branches from the owner-scoped indexes instead of scanning `session_activity`, and so incremental reads always return the complete settled suffix from the earliest changed attempt onward:
- Branch 1: `managed_events m CROSS JOIN session_activity a ON a.managed_event = m.id WHERE m.owner = ?1` (uses `managed_items(owner, ...)` -> `UNIQUE(managed_event)`).
- Branch 2: `managed_calls c CROSS JOIN session_activity a ON a.call_id = c.id WHERE c.owner = ?1 AND c.attempt_id IS NOT NULL AND c.caller_session IS NULL` (uses partial index `call_evidence(owner, attempt_id) WHERE attempt_id IS NOT NULL` -> `UNIQUE(call_id, phase)`).
- Group per settled attempt once in a materialized CTE `per_attempt(id, outcome, max_cursor)` and select all rows with `id >= (SELECT min(id) FROM per_attempt WHERE max_cursor > ?2) ORDER BY id`. When no attempt changed after `?2`, `min(id)` is `NULL` and 0 rows return; when a late call result updates an earlier attempt `k` while attempt `k+1` is already settled, returning `[k..N]` ensures both incremental indexing (`UpsertConversationChunks` replacing `turn_ordinal >= FirstTurn`) and `Exact` stale-turn suppression operate on a true suffix rather than a sparse set.

No schema or data changes to `subfleet.db` are required; all existing durable session records remain untouched.

### 2. Opt-In Durable Watermark Upper Bounds for Unindexed-Tail Detection (`internal/repository/inspection`)

To identify unindexed or lagging conversations without adding watermark subqueries to ranked search, `Recall`, or `ListDirtyCandidates`, add an opt-in `IncludeWatermarks bool` flag on `HistoryFilter` (set only when `Exact` is requested or `!hasQueryTerms(query)` makes tokenless literal fallback possible). When `IncludeWatermarks` is true, `ResolveEligibleConversations` populates `EligibleConversations.Watermarks map[string]Watermark` inside its existing pinned read snapshot:
- **Managed chats (`memoryRootQuery`):** Select a root-owned activity upper bound excluding child subagent sessions and nested subagent calls:
  `coalesce((SELECT a.cursor FROM session_activity a WHERE a.task_id = n.id AND a.session_id IS NULL AND (a.caller_id IS NULL OR a.caller_id = n.id) ORDER BY a.cursor DESC LIMIT 1), 0)`
  as `Watermark{SourceCursor: cursor, EventSeq: 0}`. This walks `task_cursor(task_id, cursor)` backward to the first root-owned row, covering every managed event, root-owned call, and standalone root workflow event while preventing late child subagent activity from permanently marking an up-to-date managed root as lagging.
- **Delegated sessions (`eligibleMemoryChildren`):** Select `s.last_event_seq` directly from `sessions` as `Watermark.EventSeq`, and compute `Watermark.SourceCursor` as the maximum of three index-scoped expressions aligned with replayable parent facts (so idle child handle releases such as `SessionSuspended` never keep a closed parent perpetually lagging):
  1. Latest native activity cursor: `coalesce((SELECT a.cursor FROM session_activity a WHERE a.session_id = s.id ORDER BY a.seq DESC LIMIT 1), 0)` (single B-tree seek on `UNIQUE(session_id, seq)`).
  2. Latest verified caller-action cursor, including action phases and target turn-admission evidence (`execution_attempts.evidence_seq` -> `session_events` `TurnAccepted`/`TurnSteered` -> `session_activity`, matching `actions.go`): `coalesce((SELECT max(max(coalesce(a.cursor, 0), coalesce(h.cursor, 0))) FROM managed_calls c LEFT JOIN session_activity a ON a.call_id = c.id LEFT JOIN execution_attempts p ON p.session_id = c.target_id AND p.attempt_id = c.target_attempt LEFT JOIN session_events x ON x.session_id = p.session_id AND x.seq = p.evidence_seq AND x.kind IN ('turn_accepted', 'turn_steered') LEFT JOIN session_activity h ON h.session_id = x.session_id AND h.seq = x.seq WHERE c.caller_session = s.id), 0)` (uses `caller_actions` partial index -> `UNIQUE(call_id, phase)` and PK/unique lookups).
  3. Latest direct-child terminal settlement cursor reusing `directChildEvents` (`webmonitor_queries.go`): `coalesce((SELECT max(a.cursor) ` + `directChildEvents` + ` WHERE child_owner.parent_session_id = s.id), 0)` (uses `registrations_by_parent` -> `UNIQUE(orchestrator_id, local_session_id)` -> covering `settlement_events` -> `UNIQUE(session_id, seq)`).

These conservative upper bounds act as replay hints rather than a separate settlement definition: if an unsettled open turn advances activity beyond indexed progress, reading the incremental settled suffix via `readSettledReplacement` returns 0 new turns cleanly without advancing indexed progress.

### 3. Recency-Ordered Derived Indexes and Literal Candidate Streaming (`internal/repository/memorydb`)

#### Migration (`005_exact_search_indexes.sql`)
Add Goose migration `internal/repository/memorydb/migrations/005_exact_search_indexes.sql`:
```sql
-- +goose Up
DROP INDEX IF EXISTS memory_chunks_project_time;
CREATE INDEX memory_chunks_kind_recency ON memory_chunks(block_kind, created_at_ms DESC, id DESC);
CREATE INDEX memory_chunks_project_kind_recency ON memory_chunks(project_key, block_kind, created_at_ms DESC, id DESC);
UPDATE memory_conversations SET last_source_cursor = 0, last_event_seq = 0;
```
- `memory_chunks_kind_recency` enables streaming multi-category global scans without temporary B-tree sorting and without touching unselected categories (skipping 97.6% auxiliary chunks on default `Messages`).
- `memory_chunks_project_kind_recency` replaces `memory_chunks_project_time`, preserving covering-index `StatusCounts` queries (`WHERE project_key = :project`, and narrowing project+prose pending counts) while restricting streaming recency scans to the selected project's categories. The global FTS5 probe and capped ID lookups do not use this index.
- Resetting `last_source_cursor = 0, last_event_seq = 0` once on upgrade causes startup catch-up to reconcile all derived conversations under the complete-suffix managed reader and current context hygiene while reusing unchanged embeddings via `content_hash` (eliminating upgrade-vs-rebuild parity drift).
- Keep `memory_chunks_embed_order` intact and update `NextUnembeddedBatch` in `internal/repository/memorydb/query.go` to split the shared `pending` CTE so ONLY the inner newest-pending-root scalar subquery uses `INDEXED BY memory_chunks_embed_order` while the outer root-batch fetch continues using `memory_chunks_root_time (root_task_id=?)` without temporary sorting.

#### Streaming Literal Candidate Retrieval (`ScanLiteralCandidates`)
Implement `Service.ScanLiteralCandidates(ctx, query, visit)` in `internal/repository/memorydb/literal.go`, keeping all SQLite tokenizer, index, and join-order logic inside `memorydb`:
1. **In-Go `conversation_key` filtering and single-pass scope inference:** While building the `allowed` conversation-key map from `query.Conversations` in Go, infer in the same loop whether all selected conversations share a single `RootID` or (failing that) a single `ProjectKey`. Filter scanned rows against `allowed` before invoking `visit(chunk)` rather than binding `conversation_key IN (SELECT value FROM json_each(?))` in SQL, preventing SQLite from abandoning recency indexes in favor of `memory_chunks_conv_order` + `TEMP B-TREE`. When `len(query.Conversations) == 1` under a single-root scan, `+c.conversation_key = :only_key` filters in SQL without changing index choice.
2. **Sound FTS5 `unicode61` posting-list prefilter with IDs-first PK join:**
   - Skip the global FTS5 probe when all eligible conversations belong to a single root (`memory_chunks_root_time` is already narrow and avoids global prefix-vocabulary scans during interactive typing in `Current chat`).
   - Extract guaranteed `unicode61` tokens from `query.Probe` only when a token is immediately preceded by a guaranteed non-NUL ASCII separator (`0 < r < 128 && !isASCIIAlnum(r)`), consists exclusively of verified token runes (`0-9`, `A-Z`, `a-z`, Latin-1/Extended-A letters `U+00C0..U+017F`, or Cyrillic letters `U+0400..U+04FF`), and is immediately followed either by a guaranteed ASCII separator (emitted as exact quoted token `"tok"`) or end-of-probe (emitted as prefix `"tok"*`).
   - Skip the FTS5 probe when no verified token exists or when the only extracted token is a short prefix (`< 3` runes, e.g., `"/pr"` during interactive 3-character typing).
   - Probe posting-list selectivity via `SELECT count(*), json_group_array(id) FROM (SELECT rowid AS id FROM memory_chunks_fts WHERE memory_chunks_fts MATCH :expr LIMIT 5001)`. Note that `LIMIT 5001` bounds returned row IDs and subsequent primary-key table lookups (it does not bound FTS5 prefix-vocabulary expansion itself, which is why single-root scans skip the probe and short `< 3`-rune lone prefixes are excluded).
     - If `0` rowids match, return immediately.
     - If `<= 5000` rowids match, drive lookup strictly from the capped candidate IDs using `FROM json_each(:ids) j CROSS JOIN memory_chunks c ON c.id = j.value` (forcing `SCAN j` -> `SEARCH c USING INTEGER PRIMARY KEY (rowid=?)`, preventing SQLite from inverting the join onto `memory_chunks_kind_recency`), filtering by `block_kind`, `since`/`until`, optional keyset cursor `(c.created_at_ms, c.id) < (:before_ms, :before_id)`, and optional `LIKE` predicate, with bounded `ORDER BY c.created_at_ms DESC, c.id DESC`.
     - If `> 5000` rowids match (common terms such as `"error"`), discard the capped JSON array and fall through to the streaming recency-index scan.
3. **Sound SQLite `LIKE` pushdown:**
   - Build a `LIKE` prefilter pattern `%...%` with `ESCAPE '\'` from `query.Probe` whenever `query.Probe` contains no NUL byte and at least one literal non-wildcard rune:
     - Escape `%`, `_`, `\` with `\`.
     - Replace ASCII `k`/`K` and `s`/`S` with `_` (because Unicode `SimpleFold` pairs them with `K` U+212A and `ſ` U+017F, while SQLite `LIKE` matches ASCII case-insensitively and `_` matches any single Unicode codepoint).
     - Replace any non-ASCII rune with `unicode.SimpleFold(r) != r` with `_`; keep case-invariant non-ASCII runes (e.g., emoji, CJK, symbols) literal.
   - Skip `LIKE` pushdown when no literal runes remain (e.g., pure Cyrillic or only `k`/`s`), letting the caller's exact `containsFolded` filter in Go.
4. **Zero-`TEMP B-TREE` recency-index streaming (when FTS5 probe is skipped or exceeds 5,000 rows):**
   - Select the narrowest available index without `TEMP B-TREE` based on the inferred scope from `query.Conversations`:
     - **Single root:** Scan `memory_chunks` via `memory_chunks_root_time` reversed (`WHERE root_task_id = :root AND +block_kind IN (...)` + dynamic `since`/`until`/row-value keyset cursor `(created_at_ms, id) < (:before_ms, :before_id)` + optional `LIKE`, `ORDER BY created_at_ms DESC, id DESC`).
     - **Single project:** Build one `UNION ALL` arm per selected `block_kind` using `INDEXED BY memory_chunks_project_kind_recency WHERE project_key = :project AND block_kind = <kind>` (+ dynamic `since`/`until`/row-value keyset cursor + optional `LIKE`), combined with `ORDER BY created_at_ms DESC, id DESC` so SQLite executes a streaming `MERGE (UNION ALL)` over `memory_chunks_project_kind_recency`.
     - **Global / multi-project:** Build one `UNION ALL` arm per selected `block_kind` (using `WHERE block_kind = <kind>` over `memory_chunks_kind_recency`) + dynamic `since`/`until`/row-value keyset cursor + optional `LIKE`, combined with `ORDER BY created_at_ms DESC, id DESC` so SQLite executes a streaming `MERGE (UNION ALL)`.
   - Dynamic bound clauses (`created_at_ms >= :since`, `created_at_ms <= :until`, `(created_at_ms, id) < (:before_ms, :before_id)`) are included only when present so SQLite pushes range bounds directly into each B-tree seek.
   - Stop iterating and close `*sql.Rows` immediately when `visit(chunk)` returns `false`, or when `ctx.Err() != nil`.

### 4. `memory.db`-First `literalPool`, Shared Replacement Coverage, and >160-Rune Verification (`internal/usecase/memory`)

#### ASCII Fast-Path in `foldRune` (`internal/usecase/memory/literal.go`)
Add an ASCII fast-path at the top of `foldRune`:
```go
if r < utf8.RuneSelf {
    if r >= 'a' && r <= 'z' {
        return r - ('a' - 'A')
    }
    return r
}
```
This is bit-for-bit identical to `min` over `unicode.SimpleFold` for all `0 <= r < 128` (including `'K'` < `'k'` < `'K'` and `'S'` < `'s'` < `'ſ'`).

#### Shared Settled-Replacement Reader (`internal/usecase/memory/indexer.go`)
Factor a single private helper `Service.readSettledReplacement(ctx, c, after)` returning `(history assembledHistory, firstTurn int64, err error)` that encapsulates `s.readHistory(ctx, c, after, true)`, the delegated `turn == 0` full-context re-read rule, and `firstTurn` calculation (`math.MaxInt64` when `history.turns` is empty, otherwise `history.turns[0].number`). Both `indexConversation` and `literalPool` consume this single owner so replacement coverage and stale-turn suppression cannot drift.

#### Orchestration in `Service.literalPool` (`internal/usecase/memory/search.go`, `internal/usecase/memory/recall.go`, and `internal/usecase/memory/literal_search.go`)
Carry the filtered `EligibleConversations` snapshot (including `Watermarks`) through `SearchHistory`, `rankedPool`, and `literalPool` (keeping `Recall`'s `ExcludeCurrent` and `Subagent` filtering applied to `eligible.Conversations`).

1. **Availability gate (no sticky diagnostic circuit breaker, no wait behind active `Recreate`):**
   - Snapshot `rebuilding := s.isRebuilding()` under `fenceMu` and release `fenceMu` before I/O.
   - Evaluate `rebuilding` **before** calling `s.store.StorageError()` so requests arriving while `Recreate()` holds `memorydb.Service.mu.Lock()` bypass `memory.db` immediately without waiting behind pool replacement.
   - Use `memory.db` when `s.store != nil && !rebuilding && s.store.StorageError() == nil`. Do **not** gate on retained `diagnostics.storageErr` (which preserves historical write/index failures for Settings until restart/rebuild even after the index recovers).
   - Otherwise run the `subfleet.db` fallback path directly.
2. **Partition eligible conversations into up-to-date, lagging, and unindexed:**
   - Load committed index watermarks via `s.store.ListIndexedConversations(ctx)`. Check request/generation cancellation first (`ctx.Err() != nil || g.ctx.Err() != nil`); on non-cancellation storage error, record via `s.recordStorage(ctx, err)` and fall back to `subfleet.db` for this request.
   - For each `c` in `eligible.Conversations`:
     - Look up `durable, hasDurable := eligible.Watermarks[c.Key]` and `idx, isIndexed := indexedByKey[c.Key]`.
     - If `!isIndexed`:
       - If `!hasDurable` or `durable != (Watermark{})`: classify `c` as **unindexed**. (If `hasDurable && durable == (Watermark{})`, the conversation has no durable activity and needs neither indexed nor durable reads.)
     - Else if `idx.Watermark == (Watermark{})`:
       - Classify `c` as **unindexed** and mark `staleFromTurn[c.Key] = 0` so pre-reset chunks (e.g., after a cursor-reset migration) are ignored in `memory.db`.
     - Else if `!hasDurable || durable.SourceCursor > idx.Watermark.SourceCursor || durable.EventSeq > idx.Watermark.EventSeq`:
       - Classify `c` as **lagging** (`after = idx.Watermark`).
     - Otherwise: `c` is **up-to-date** in `memory.db`.
   - If zero eligible conversations have usable indexed rows in `memory.db` (e.g., fresh empty index before initial catch-up), skip `memory.db` and run the `subfleet.db` fallback directly.
3. **Read lagging incremental suffixes and unindexed conversations from `subfleet.db`:**
   - For each lagging conversation `c`, call `s.readSettledReplacement(ctx, c, idx.Watermark)`:
     - If `errors.Is(err, memory.ErrTargetNotFound)`, mark `staleFromTurn[c.Key] = 0` and skip.
     - If `len(history.turns) > 0`, record `staleFromTurn[c.Key] = firstTurn` so any older version of affected turns in `memory.db` is suppressed, and collect matching blocks into `tailMatches`.
   - For each unindexed conversation `c`, call `s.readSettledReplacement(ctx, c, Watermark{})` (skipping `ErrTargetNotFound`) and collect matching blocks into `tailMatches`. Do **not** prune unindexed conversations by `sessions.updated_at_ms`, because an idle delegated parent can receive a later direct-child settlement block whose timestamp exceeds `sessions.updated_at_ms`.
   - After each conversation that brings the result count above `limit`, and once at the end, deduplicate `tailMatches` by `keyForBlock`, sort immediately by the full deterministic comparator (`CreatedAt DESC, AnchorCursor DESC, AnchorSlot DESC, ConversationKey DESC, Kind DESC`), and keep at most `limit` matches (no indexed hit can ever promote a `(limit+1)`-th distinct durable block above `limit` strictly better durable blocks). Copy the retained page after trimming to release discarded block text.
4. **Query `memory.db` in recency order:**
   - Pass `Conversations: eligible.Conversations` along with `Blocks`, `Since`, `Until`, and `Probe` directly in `LiteralQuery` (letting `memorydb` infer any single-root or single-project narrowing internally).
   - If `tailMatches` already has `>= limit` matches, tighten `query.Since` to `max(filter.Since, cutoff)` where `cutoff` is the `limit`-th newest tail match timestamp (100% sound because `memory.db` indexes every passage by its own exact `created_at_ms`).
   - **Normal queries (`utf8.RuneCountInString(query) <= passageOverlap`):**
     - Pass `Probe: query` directly to `ScanLiteralCandidates`.
     - Inside `visit(chunk)`: skip chunks with `chunk.Turn >= staleFromTurn[chunk.ConversationKey]`, skip already-accepted `keyForBlock(&chunk)`, verify exact Unicode match via `containsFolded(chunk.Text, foldedQuery)`.
     - Once `len(indexedMatches) >= limit`, record `cutoff = indexedMatches[limit-1].chunk.CreatedAt` and stop by returning `false` as soon as `chunk.CreatedAt.Before(cutoff)` — finishing the exact cutoff millisecond group so equal-timestamp ties at the `limit` boundary are deterministic across index rebuilds.
   - **Long queries (`utf8.RuneCountInString(query) > passageOverlap`):**
     - Use the fixed overlap-length prefix `probe := clip(query, passageOverlap)` with zero tokenizer knowledge in `usecase/memory`.
     - Loop in keyset-paginated batches (`batchSize = max(limit*2, 32)` distinct unvisited blocks per call) using `LiteralQuery.Before` so `LoadBlockPassages` is never called re-entrantly inside `ScanLiteralCandidates`:
       1. Stream up to `batchSize` distinct unvisited blocks whose chunk contains `foldedProbe`, tracking the last scanned `(CreatedAt, ID)` cursor.
       2. After `ScanLiteralCandidates` returns, call `s.store.LoadBlockPassages(ctx, batchIDs)` once, join non-empty passage slices via `joinPassages` (skipping IDs missing from the map due to concurrent purge/update), and keep blocks satisfying `containsFolded(fullText, foldedQuery)` (storing `fullText` on `chunk.Text`).
       3. Stop when `len(indexedMatches) >= limit` and the last scanned timestamp is strictly before `indexedMatches[limit-1].chunk.CreatedAt`, or when `ScanLiteralCandidates` reaches EOF.
   - On any non-cancellation `memory.db` error during `ScanLiteralCandidates` or `LoadBlockPassages`, check `ctx.Err() != nil || g.ctx.Err() != nil` first; if not canceled, record via `s.recordStorage(ctx, err)` and fall back to `subfleet.db` for this request.
5. **Merge, select top `limit`, and hydrate multi-chunk hits:**
   - Merge `tailMatches` and `indexedMatches`, deduplicating by `keyForBlock` (preferring fresh `subfleet.db` blocks over `memory.db`), sort by matched fragment recency (`CreatedAt DESC`, tie-break `AnchorCursor DESC, AnchorSlot DESC, ConversationKey DESC, Kind DESC`), and slice to `min(limit, len(merged))`.
   - For final selected hits originating from `memory.db` (`chunk.ID != 0`) on short/normal queries that may belong to a multi-chunk block (reusing the shared multi-chunk predicate `chunk.mayHaveSiblingPassages()`), call `s.store.LoadBlockPassages(ctx, ids)` once and replace `chunk.Text = joinPassages(passages)` when `len(passages) > 1`, ensuring `literalSnippet` highlights the first occurrence in the logical block with full ±120-rune context and zero false chunk-edge ellipses.
6. **`subfleet.db` fallback path (degraded/rebuilding/empty index):**
   - Scans eligible conversations via `s.readSettledReplacement(ctx, c, Watermark{})`, collects matching blocks with `containsFolded`, sorts by the same fragment-recency comparator (`CreatedAt DESC`, tie-break `AnchorCursor DESC, AnchorSlot DESC, ConversationKey DESC, Kind DESC`), and keeps top `limit` without unsound `UpdatedAt` conversation pruning.

### Folder structure

Existing repository layout is unchanged; edits are localized to existing packages:
- `internal/repository/inspection/` (existing) — fix `affectedManagedAttempts` query plan and complete-suffix semantics in `memory_managed.go`; populate opt-in `EligibleConversations.Watermarks` in `memory_source.go`; add query-plan, suffix, and watermark tests in `memory_source_integration_test.go`.
- `internal/repository/memorydb/` (existing) — add `migrations/005_exact_search_indexes.sql`, add `literal.go` (`ScanLiteralCandidates`, sound FTS5 prefilter with IDs-first `CROSS JOIN`, sound `LIKE` builder), split/pin `NextUnembeddedBatch` inner root picker in `query.go`, add integration and `EXPLAIN QUERY PLAN` tests.
- `internal/usecase/memory/` (existing) — extend `IndexStore`, `HistoryFilter`, and `EligibleConversations` in `interfaces.go` (and regenerate `interfaces_mock_test.go`), factor `readSettledReplacement` in `indexer.go`, add ASCII fast-path and shared multi-chunk check in `literal.go`, add `literal_search.go` and update `search.go` / `recall.go`, add/update unit and integration tests.
- `tests/memory_exact_test.go` — daemon coverage of fresh durable matches with a corrupt index, indexed parity after rebuild, fragment recency, and cross-passage queries.
- `docs/specs/` (existing) — update `docs/specs/features/session-memory-and-search/architecture.md` (`DEC.04`), `docs/specs/features/session-memory-and-search/solution.md`, and `docs/specs/issues/issues.md`.

### Data Models

- **`memory.db` indexes (`005_exact_search_indexes.sql`):**
  - Drop `memory_chunks_project_time(project_key, created_at_ms)`.
  - Add `memory_chunks_kind_recency(block_kind, created_at_ms DESC, id DESC)`.
  - Add `memory_chunks_project_kind_recency(project_key, block_kind, created_at_ms DESC, id DESC)`.
  - Retain `memory_chunks_root_time(root_task_id, created_at_ms)`, `memory_chunks_conv_order`, `memory_chunks_content_hash`, `memory_chunks_embed_order`, and `memory_chunks_fts`.
- **`usecase/memory.HistoryFilter` (extended in `internal/usecase/memory/interfaces.go`):**
  - Add `IncludeWatermarks bool` — when true, `ResolveEligibleConversations` computes durable activity upper bounds in the same read snapshot.
- **`usecase/memory.EligibleConversations` (extended in `internal/usecase/memory/interfaces.go`):**
  - Add `Watermarks map[string]Watermark` — durable activity upper bounds keyed by `Conversation.Key` when `IncludeWatermarks` was requested (keeping `Conversation` itself immutable).
- **`usecase/memory.ChunkCursor` (new consumer contract type in `internal/usecase/memory/interfaces.go`):**
  - `CreatedAt time.Time` — exclusive recency boundary timestamp (millisecond precision).
  - `ID int64` — exclusive tie-break row ID at `CreatedAt`.
- **`usecase/memory.LiteralQuery` (new consumer contract type in `internal/usecase/memory/interfaces.go`):**
  - `Conversations []Conversation` — authoritative eligible conversations; an empty slice matches nothing.
  - `Blocks memory.BlockSet` — content categories selected by the request.
  - `Since mo.Option[time.Time]` — inclusive lower bound on passage creation time.
  - `Until mo.Option[time.Time]` — inclusive upper bound on passage creation time.
  - `Probe string` — non-empty literal substring (`<= passageOverlap` runes) for storage narrowing.
  - `Before mo.Option[ChunkCursor]` — optional exclusive keyset cursor for paginated batch scans.

### Programming Interfaces

- **`IndexStore` (`internal/usecase/memory/interfaces.go`, implemented by `*repository/memorydb.Service`, consumed by `usecase/memory`):**
  - Add `ScanLiteralCandidates(ctx context.Context, query LiteralQuery, visit func(Chunk) bool) error`.
  - Contract: streams candidate chunks in strict `(created_at_ms DESC, id DESC)` order whose `ConversationKey` is in `query.Conversations`, whose `Kind` matches `query.Blocks`, whose `CreatedAt` respects `query.Since`/`query.Until` and optional `query.Before`, and that are a sound superset of exact case-insensitive matches for `query.Probe` over normal UTF-8 text (see accepted SQLite engine boundaries below). Stops immediately when `visit` returns `false`. Visitor must not call back into `IndexStore`.
  - Reuses existing `ListIndexedConversations` and `LoadBlockPassages` without adding redundant store methods.
- **`HistorySource` (`internal/usecase/memory/interfaces.go`, implemented by `*repository/inspection.Service`, consumed by `usecase/memory`):**
  - Existing `ResolveEligibleConversations` signature stays unchanged; it honors `HistoryFilter.IncludeWatermarks` and populates `EligibleConversations.Watermarks`.

### Contracts

- **External Operator HTTP API (`GET /api/v1/web/memory/search`) and MCP (`memory_recall`) wire contracts:** Unchanged in schema and status codes.
- **Observable ordering in `Exact` mode:** Hits are ordered by matched fragment recency (`created_at_ms DESC`, deterministic tie-break `AnchorCursor DESC, AnchorSlot DESC, ConversationKey DESC, Kind DESC`) rather than conversation recency with oldest-turn-first inside each conversation.

### Behavior and Configuration

- **Normal steady-state `Exact` search:** Uses `memory.db` directly (with sound FTS5 posting-list probe + IDs-first PK join when selective, otherwise streaming recency-index scan + sound `LIKE` pushdown), supplements only lagging/unindexed conversations from `subfleet.db`, deduplicates overlapping chunks and superseded turns via the shared settled-replacement coverage rule, finishes the cutoff millisecond group for deterministic tie ordering, hydrates multi-chunk hits for accurate snippets, and returns up to `limit` hits sorted newest fragment first. Zero embedding or reranker calls occur.
- **Punctuation-only fallback from `rankedPool` (Web Global Search without embeddings and MCP `memory_recall`):** Shares `Service.literalPool` and sets `IncludeWatermarks: true` when `!hasQueryTerms(query)`, benefiting from `memory.db`-first execution and fragment-recency ordering.
- **Degraded, rebuilding, or mid-query failing `memory.db`:** Automatically falls back to `subfleet.db` without failing the search, checking request/generation cancellation before recording runtime storage errors via `s.recordStorage`, keeping `DegradedReason` unset on lossless `Exact` responses, and resuming `memory.db` reads automatically once the store is healthy again.
- **Configuration:** No new configuration keys or operator actions required.

## Performance and Resource Considerations

- **Component benchmark expectations (measured on ~2.4 GB `subfleet.db` / ~1.8 GB `memory.db` in [analysis.md](analysis.md); full end-to-end latency includes eligibility resolution, watermark comparison, any lagging-tail reads, and final block hydration):**
  - Default `Messages` (`user`, `assistant`, `outcome`) chunk scan: ~25 ms (ASCII via `LIKE` pushdown) to ~230 ms (Cyrillic in Go) worst-case 0-hit, and sub-10 ms on selective FTS5 phrases or recent hits, down from 15–60+ s durable full-corpus replay.
  - Multi-word, path, bracketed, or snake_case queries across `All content` (including 766 MB `tool_output`): low single-digit milliseconds when FTS5 prefilter matches `<= 5000` rowids via IDs-first `CROSS JOIN`.
  - Worst-case 0-hit single-word queries across `All content`: ~570 ms (ASCII) to ~2–3.6 s (pure Cyrillic warm cache; longer on cold OS page cache).
  - Streaming scans stay within the selected project or root index slice. Single-root searches skip FTS5. For multiple roots, even within one project, the posting probe is global and selective lookups can read up to 5,000 IDs across projects before eligible conversation filtering.
  - Ranked search, `Recall` (with lexical terms), and `ListDirtyCandidates` set `IncludeWatermarks: false` and project zero literals instead of computing replay bounds. The watermark map remains nil.
  - `affectedManagedAttempts` drops from ~7.55 s to ~0.2 s across 296 managed chats, accelerating fallback reads, `In-Chat Find`, `memory_get`/`memory_scan`/`memory_sketch`, and index rebuilds.
- **Storage footprint:** `memory_chunks_kind_recency` adds ~25–30 MB on ~975k chunks; `memory_chunks_project_kind_recency` replaces `memory_chunks_project_time` with modest net growth (~10–15 MB). No ~3.4 GB FTS5 `trigram` table is created.
- **Concurrency:** `ScanLiteralCandidates` releases `s.mu.RLock()` and `*sql.Rows` before `LoadBlockPassages` runs, avoiding lock re-entrancy or reader-pool deadlocks during concurrent `Recreate`.
- **Verification wall time:** `task check` wall time will be measured before and after changes to keep growth within 10%.

## Release Process and Data Migration

- **Prerequisites, compatibility, and migrations:** No `subfleet.db` migration is needed; all durable session data is preserved untouched. Opening an existing `memory.db` automatically applies Goose migration `005_exact_search_indexes.sql` (creating the two recency indexes while preserving existing embeddings); alternatively, deleting `memory.db` or running `Rebuild index` rebuilds the derived index cleanly from `subfleet.db`. Internal Go contracts (`IndexStore`, `HistoryFilter`, `EligibleConversations`) are co-deployed within the single binary.
- **Release order:** Single binary build and restart (`task build` / `task restart`).
- **Rollback:** Rollback to an older binary fails `memorydb` schema version check (`current > target`) and enters degraded mode until `memory.db` is recreated (`Rebuild index` or removing `memory.db`); `subfleet.db` is unaffected.

## Security Considerations

No material impact on security or trust boundaries. Eligible conversation authorization and project memory exclusion (`projects.memory_excluded`) continue to be resolved authoritatively from `subfleet.db` (`ResolveEligibleConversations`) before any `memory.db` query runs, and `memory.db` results are strictly filtered to authorized `ConversationKeys`. Context hygiene and `memory_*` result suppression remain unchanged.

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *Dual FTS5 posting probe (`LIMIT 5001`) + IDs-first `CROSS JOIN` + streaming `MERGE (UNION ALL)` recency scan:* Justified because `memory_chunks_fts` indexes all 975k chunks (97.6% auxiliary tool output); naive FTS5 prefiltering on common tokens or an unforced join order would scan hundreds of thousands of auxiliary rows and stall default `Messages` or selective `Tool output` searches, whereas skipping single-root probes, requiring `>= 3` runes for lone prefix tokens, and capping returned IDs at 5,000 with IDs-first PK probes bounds primary-key work while accelerating selective phrases across 766 MB of `tool_output`.
  - *Existing shared-projection dependency (`internal/pkg/projection/transcript` imported by `internal/repository/inspection`):* Retained as pre-existing architectural debt documented in [session-memory-and-search/architecture.md](../../features/session-memory-and-search/architecture.md); this change does not extend that dependency.
  - *Sound SQLite `LIKE` pushdown with `k`/`K`/`s`/`S` wildcard substitution:* Justified by the measured 6–9x speedup (24.5 ms vs 226.9 ms on prose; 570 ms vs 3.6 s on all chunks) with ~25 lines of pure Go.
  - *Replacing `memory_chunks_project_time` with `memory_chunks_project_kind_recency`:* Justified so single-project `Exact` streaming scans stay bounded to that project's selected categories while preserving covering-index `StatusCounts` scans at minimal net disk cost.
  - *Keyset-paginated batch verification for queries `> passageOverlap` (160 runes):* Justified to guarantee exact chunk-boundary matching without re-entrant `IndexStore` calls that could deadlock against `Recreate` or exhaust the 4-connection reader pool.
  - *Accepted SQLite engine limitations (resolved contract boundary):*
    1. Modern Cyrillic (`U+0400..U+04FF`) tokens are permitted in the FTS5 prefilter for ~1,000x speedup on multi-word Russian queries across `tool_output`; Go's Unicode 15+ `SimpleFold` folds 8 archaic Church Slavonic glyphs (`U+1C80..U+1C87`) to modern Cyrillic letters while SQLite `unicode61` does not.
    2. SQLite `LIKE` stops scanning a text value at an embedded NUL byte (`U+0000`); scanning every negative row a second time with a blob `instr` check solely for hypothetical text after an embedded NUL byte would roughly double worst-case scan latency and is rejected as disproportionate.
- **Overall assessment:** Every added index and mechanism directly addresses a verified bottleneck or SQLite query-plan trap without introducing new external dependencies or disproportionate storage amplification (`OPT.02` trigram rejected).
- **Implementation discretion:** Internal helper decomposition within `memorydb/literal.go` and `usecase/memory/literal_search.go`, exact FTS5 selectivity cap constant (around 5,000 rowids), batch size for >160-rune verification, and test fixture layout remain at the implementer's discretion.

## Open Questions

No open questions (`QST.01` and `QST.02` from [analysis.md](analysis.md) are resolved: `OPT.01` without FTS5 `trigram`, and fragment-recency ordering for `Exact`).

## References

- [problem.md](problem.md) — `ISS.61` problem statement.
- [analysis.md](analysis.md) — Root-cause analysis, `modernc.org/sqlite` benchmarks, and `OPT.01` trade-offs.
- [session-memory-and-search/architecture.md](../../features/session-memory-and-search/architecture.md) — Parent architecture decisions (`DEC.04`).
- [session-memory-and-search/solution.md](../../features/session-memory-and-search/solution.md) — Parent session memory and search technical solution.
- [internal/repository/inspection/memory_managed.go](../../../../internal/repository/inspection/memory_managed.go) — `affectedManagedAttempts` query.
- [internal/repository/inspection/memory_source.go](../../../../internal/repository/inspection/memory_source.go) — `ResolveEligibleConversations` and `memoryRootQuery`.
- [internal/repository/memorydb/query.go](../../../../internal/repository/memorydb/query.go) — `LoadBlockPassages`, `ListIndexedConversations`, `StatusCounts`, and `NextUnembeddedBatch`.
- [internal/usecase/memory/search.go](../../../../internal/usecase/memory/search.go) — `SearchHistory` and `rankedPool`.
- [internal/usecase/memory/literal_search.go](../../../../internal/usecase/memory/literal_search.go) — `literalPool` and indexed verification.
- [internal/usecase/memory/literal.go](../../../../internal/usecase/memory/literal.go) — `foldRune`, `containsFolded`, and snippet extraction.
