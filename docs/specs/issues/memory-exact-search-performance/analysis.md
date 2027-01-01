# Analysis Results: Global `Exact` History Search Performance

This analysis was conducted to explain why Global Search in Web Workbench stalls for 15+ seconds when `Exact` is enabled while non-`Exact` search remains usable, and to compare concrete architectural options and trade-offs for making `Exact` fast without breaking exact substring semantics.

## Scope

- **In scope:** Global Search `Exact` execution path (`SearchHistory` -> `literalPool`), shared durable history readers (`inspection.Service`), derived index storage and querying (`memorydb`), and case-folding literal matching (`literal.go`).
- **Out of scope:** Ranking quality of non-`Exact` full-text/hybrid search, semantic embedding model latency, reranker latency, and UI visual redesign.

## Key definitions and abbreviations

- **`subfleet.db`:** Authoritative durable SQLite database storing raw managed chat events (`managed_events`), delegated session events (`session_events`), activity cursors (`session_activity`), and tool call records (`managed_calls`).
- **`memory.db`:** Derived, rebuildable SQLite index storing pre-assembled, sanitized conversation passages (`memory_chunks`, split with 160-rune overlap), an FTS5 `unicode61` virtual table (`memory_chunks_fts`), and prose-only embeddings (`memory_embeddings`).
- **Prose blocks:** Default `Messages` categories (`user`, `assistant`, `outcome`).
- **Auxiliary blocks:** Opt-in categories (`thinking`, `tool_call`, `tool_output`).

## Executive Summary

Global `Exact` search stalls because two verified bottlenecks compound on large local histories:

1. **Architectural bypass of `memory.db`:** `literalPool` ignores `memory.db` completely and sequentially replays every eligible conversation from `subfleet.db` (2.4 GB / ~1,674 conversations on the measured local corpus), decoding JSON, replaying transcripts, and running regex sanitization across all block kinds (including ~97.3% auxiliary tool data) before applying block-kind and date filters.
2. **SQLite full-table scan in `affectedManagedAttempts`:** A missing `c.attempt_id IS NOT NULL` predicate prevents SQLite from using the partial index `call_evidence`, causing a full scan of all 548k `session_activity` rows for every managed chat (~7.55 s in `modernc.org/sqlite` across 296 chats before reading any message bodies or subagents).

**Impact:** HIGH (interactive `Exact` search is unusable on mature histories; the SQL plan bug also degrades `In-Chat Find`, `memory_get`/`memory_scan`/`memory_sketch`, and index rebuilds).

**Recommended next step:** Adopt `OPT.01` (`memory.db`-first `Exact` search with a `(block_kind, created_at_ms DESC, id DESC)` index, sound FTS5 prefiltering where safe, chunk-boundary verification for queries > 160 runes, and `subfleet.db` fallback restricted to unindexed tail or degraded/rebuilding `memory.db`) together with the `affectedManagedAttempts` SQL plan fix and ASCII fast-path in `foldRune`.

## Background and Context

Non-`Exact` Global Search queries `memory.db` (`memory_chunks_fts` and optional prose-only `memory_embeddings`). In [session-memory-and-search/solution.md](../../features/session-memory-and-search/solution.md), `Exact` was designed to bypass `memory.db` completely so exact matching would keep working during index catch-up, rebuild, or `memory.db` corruption, while noting that broad `All projects` durable `Exact` scans remained unbenchmarked.

## Method and Data Sources

- **Code inspection:** Read [search.go](../../../../internal/usecase/memory/search.go), [literal.go](../../../../internal/usecase/memory/literal.go), [chunk.go](../../../../internal/usecase/memory/chunk.go), [assemble.go](../../../../internal/usecase/memory/assemble.go), [hygiene.go](../../../../internal/usecase/memory/hygiene.go), [texthygiene/hygiene.go](../../../../internal/pkg/texthygiene/hygiene.go), [memory_managed.go](../../../../internal/repository/inspection/memory_managed.go), [memory_delegated.go](../../../../internal/repository/inspection/memory_delegated.go), [memory_source.go](../../../../internal/repository/inspection/memory_source.go), [fts.go](../../../../internal/repository/memorydb/fts.go), [query.go](../../../../internal/repository/memorydb/query.go), [vectors.go](../../../../internal/repository/memorydb/vectors.go), [001_initial.sql](../../../../internal/repository/memorydb/migrations/001_initial.sql), and [GlobalSearchOverlay.tsx](../../../../web/src/components/memory/GlobalSearchOverlay.tsx).
- **Read-only measurements on an accumulated local corpus:** Queried `~/.local/state/subfleet/subfleet.db` (2.4 GB) and `~/.local/state/subfleet/memory.db` (1.8 GB) in strict `mode=ro` using both C `sqlite3` (Python) and the project's actual Go driver (`modernc.org/sqlite v1.62.0`), including `EXPLAIN QUERY PLAN` and an in-memory FTS5 `trigram` sizing benchmark over all real prose chunks.
- **Data limitations:** Measurements reflect one real single-developer corpus on one Linux workstation. Cold page-cache scans are substantially slower than warm-cache numbers (e.g., first full `memory_chunks` scan took 9.89 s cold vs 1.15 s warm in C SQLite). End-to-end wall time of the unmodified `SearchHistory(..., Exact: true)` call across all 1,674 conversations was not run to completion; component SQL/driver timings were measured directly instead.

## Observations

- **Real corpus scale (`subfleet.db` = 2.4 GB, `memory.db` = 1.8 GB):**
  - `subfleet.db` contains 295 `managed_chats`, 1,379 `sessions`, 330,142 `managed_events` (~465.2 MB `body`, ~113.8 MB `tool_output`, ~100.4 MB `tool_args`), 203,338 `session_events` (~1,420.3 MB `payload_json`), 548,185 `session_activity` rows, and 5,328 `managed_calls`.
  - `memory.db` contains 1,659 `memory_conversations`, 975,141 `memory_chunks` (948.0 MB total text), and 23,674 `memory_embeddings`.
  - `memory_chunks` distribution by `block_kind`:
    - `tool_output`: 692,530 rows (766.5 MB, 80.9% of text)
    - `tool_call`: 208,160 rows (139.5 MB, 14.7% of text)
    - `assistant`: 13,989 rows (18.3 MB)
    - `thinking`: 50,815 rows (16.4 MB)
    - `user`: 6,991 rows (5.0 MB)
    - `outcome`: 2,699 rows (2.4 MB)
  - Prose (`user`, `assistant`, `outcome` - the default `Messages` filter in `GlobalSearchOverlay.tsx`) accounts for only **23,674 rows (2.4%) and 25.7 MB (2.7%)** of `memory_chunks`.
- **Current `Exact` execution path (`search.go:343-402`):**
  - `literalPool` iterates over every conversation returned by `ResolveEligibleConversations` in recency order, calling `s.readHistory(ctx, candidate, Watermark{}, true)` until `len(out.matches) >= limit` (default 20).
  - `readHistory` loads all settled turns and all block kinds, unmarshals JSON (`tool_args`, `payload_json`), replays delegated transcripts, and calls `texthygiene.Sanitize` on every block before `literalPool` checks `filter.Blocks.Matches(block.kind)` and `filter.Since`/`filter.Until`.
  - `containsFolded` calls `foldText(text)` -> `strings.Map(foldRune, text)`, allocating a folded copy of every block and running a `unicode.SimpleFold` loop even on ASCII runes (`literal.go:57-64, 229-235`).
- **`affectedManagedAttempts` SQL query plan (`memory_managed.go:101-106`):**
  - `EXPLAIN QUERY PLAN` for the second `UNION ALL` branch (`managed_calls c JOIN session_activity a ON a.call_id=c.id WHERE c.owner=?1 AND c.caller_session IS NULL`) shows `SEARCH a USING INTEGER PRIMARY KEY (rowid>?)` followed by `SEARCH c USING INDEX sqlite_autoindex_managed_calls_1 (id=?)` when `cursor > 0`.
  - `managed_calls` has partial index `call_evidence ON managed_calls(owner, attempt_id) WHERE attempt_id IS NOT NULL`, which SQLite cannot use because `c.attempt_id IS NOT NULL` is absent from the `UNION ALL` branch (even though the outer query joins `ON t.id = c.attempt_id`).
  - Timed across managed chats in `modernc.org/sqlite`: original query averaged ~765 ms for 30 chats (~7.55 s extrapolated across all 296 chats; 5.14 s measured across all 296 chats in C SQLite). With `CROSS JOIN` + `AND c.attempt_id IS NOT NULL`, SQLite uses `SEARCH c USING INDEX call_evidence` and completes all 296 chats in **203.5 ms** in `modernc.org/sqlite` (**131.5 ms** in C SQLite).
- **`memory.db` benchmarks in `modernc.org/sqlite` (warm cache, worst-case 0-hit queries):**
  - Non-`Exact` `SearchFTS` (common word `"error"`, prose): **187.0 ms** (60 rows); non-matching FTS5 phrase: **0.58 ms**.
  - Non-`Exact` `ScanVectors` (all 23.7k prose embeddings): **712.6 ms**.
  - Prose-only `memory_chunks` scan via existing partial index `memory_chunks_embed_order` (`ORDER BY created_at_ms DESC, id DESC`):
    - SQLite `LIKE` (ASCII): **24.5 ms**.
    - Go scan + `strings.ToLower`: **117.2 ms**.
    - Go scan + ASCII-fast-path `foldText` (Cyrillic query): **226.9 ms**.
    - Go scan + current `foldText`: **315.0 ms**.
  - Adding `c.conversation_key IN (SELECT value FROM json_each(?))` with 1,659 keys caused SQLite to abandon `memory_chunks_embed_order` in favor of `memory_chunks_conv_order` + `TEMP B-TREE FOR ORDER BY` (715.5 ms vs 34.9 ms in C SQLite).
  - Full `memory_chunks` scan across all 975k chunks (948 MB):
    - SQLite `LIKE` (ASCII): **570.6 ms**.
    - Go scan + ASCII-fast-path `foldText` (Cyrillic): **3.60 s**.
- **FTS5 `trigram` support and footprint in `modernc.org/sqlite v1.62.0`:**
  - `tokenize='trigram'` is supported and matches ASCII, mid-word substrings (`"Auth"` -> `handleAuthenticationError`), punctuation (`"[.*]"`), and case-insensitive Cyrillic (`"прив"` / `"ПРИВ"` -> `Привет`).
  - Building an in-memory FTS5 `trigram` table over all 23.7k real prose chunks (25.7 MB text) took **5.87 s** and used **117.5 MB** total (~92 MB index overhead, **~3.6x** raw text size); a 0-hit query took **0.12 ms**.

## Analysis and Interpretations

- **Primary cause of 15+ s stalls is the `subfleet.db` full-corpus replay in `literalPool`, compounded by the `affectedManagedAttempts` full-table scan.**
  - Evidence: `affectedManagedAttempts` alone consumes ~7.55 s in `modernc.org/sqlite` before reading any event payloads or the 1,379 delegated sessions; raw byte reads of `managed_events` + `session_events.payload_json` (~2.1 GB) add multiple seconds even before JSON decoding, transcript replay, regex sanitization, and Unicode folding. Any `Exact` query with fewer than 20 recent hits traverses most or all of the corpus.
- **Skipping `memory.db` discards pre-assembled, pre-sanitized, category-indexed text and forces 97.3% wasted work on default `Messages` searches.**
  - Evidence: `memory_chunks` already contains the exact sanitized blocks produced by `readHistory(..., true)` split with `passageOverlap = 160` runes (`chunk.go:11-15`), and prose is only 2.7% of total chunk bytes. Any exact query of <= 160 runes appearing in a logical block is guaranteed to appear wholly inside at least one chunk; longer queries can match a 160-rune slice and verify against `LoadBlockPassages` + `joinPassages`.
- **The existing FTS5 `unicode61` index cannot replace substring scanning for single-word or punctuation queries, but is a mathematically sound zero-false-negative prefilter whenever the query contains a separator-preceded lexical token.**
  - Evidence: In `unicode61`, a compound word like `handleAuthenticationError` is indexed as one token, so querying `"Auth"` or `"Error"` misses it. However, when a query contains a guaranteed `unicode61` separator followed by a lexical token (e.g., multi-word phrases, paths `/api/v1`, compound names `foo_bar`, `file.go`), any matching text must start a token with those characters (matching `"token"` if followed by a separator, or `"token"*` at query end), with `remove_diacritics 2` only producing a superset that exact Go verification filters.
- **When scanning `memory_chunks` by recency, filtering eligible conversation keys in Go (or via an index-friendly join) avoids SQLite switching away from recency/block-kind indexes.**
  - Evidence: `EXPLAIN QUERY PLAN` showed `c.conversation_key IN (SELECT value FROM json_each(?))` caused SQLite to scan `memory_chunks_conv_order` across all block kinds and build a temporary B-tree.
- **An all-chunks FTS5 `trigram` index delivers sub-50 ms worst-case latency even over 766 MB of `tool_output`, but incurs heavy disk and write amplification.**
  - Evidence: Measured ~3.6x text-size ratio on 25.7 MB of real prose (~92 MB index) extrapolates to ~3.4 GB extra index space over all 948 MB of chunks (`memory.db` growing from ~1.8 GB to ~5.2 GB) and ~3–4 minutes added to full rebuilds.

## Hypotheses and Tests

- **Cold-cache latency on first full `tool_output` scan after boot:** Measured warm-cache 0-hit `memory_chunks` scan is ~570 ms (ASCII) / ~3.6 s (Cyrillic), whereas a cold OS page-cache scan of 1.8 GB took ~9.9 s in C SQLite. Verify actual wall-clock latency for both `Messages` and `All content` under `OPT.01` during implementation benchmarks before deciding whether a trigram index is warranted.

## Options and Trade-offs

- **OPT.01 (`memory.db`-first `Exact` scan + sound FTS5 prefilter + unindexed-tail/degraded fallback + `affectedManagedAttempts` fix + ASCII fast-path in `foldRune`):**
  - *Pros:* Drops default `Messages` worst-case 0-hit latency from 15–60+ s to **~25–230 ms** (>100x faster) with minimal disk overhead (~25–30 MB for one `(block_kind, created_at_ms DESC, id DESC)` B-tree index). Preserves 100% exact Unicode substring semantics (including mid-word, punctuation, and >160-rune boundary-spanning queries), preserves zero-lag freshness by checking only unindexed/lagging tail conversations in `subfleet.db`, and keeps `subfleet.db` fallback when `memory.db` is degraded or rebuilding. Also speeds up `In-Chat Find`, `memory_get`/`memory_scan`/`memory_sketch`, and rebuilds via the `affectedManagedAttempts` fix.
  - *Cons:* Worst-case 0-hit single-word Cyrillic exact searches with `Tool output` enabled still scan ~948 MB (~2–3.6 s warm cache; longer cold).
  - *Risks:* Needs careful handling of SQLite query plans (so `conversation_key` filtering does not defeat the `(block_kind, created_at_ms DESC, id DESC)` index), chunk-boundary stitching for queries > 160 runes, deduplication of overlapping chunks in the same block, and unindexed-tail detection.
  - *Cost/effort:* Medium (localized changes across `memorydb` migration/query, `usecase/memory`, `inspection/memory_managed.go`, tests, and `solution.md`).
  - *When to choose:* Default choice when keeping `memory.db` compact and fast to rebuild matters more than sub-100 ms 0-hit Cyrillic substring scans across 766 MB of `tool_output`.

- **OPT.02 (`OPT.01` + FTS5 `trigram` virtual table over all `memory_chunks`):**
  - *Pros:* Sub-50 ms latency even for worst-case 0-hit single-word/mid-word/punctuation Cyrillic queries across all 948 MB including `tool_output` (0.12 ms measured on prose).
  - *Cons:* Adds ~3.4 GB to `memory.db` (~1.8 GB -> ~5.2 GB on the measured corpus), adds ~3–4 minutes to full rebuilds, and increases SQLite write amplification on every settled turn. Queries shorter than 3 characters via API still need the direct scan fallback.
  - *Risks:* Large disk footprint and slower incremental indexing/rebuilds on multi-gigabyte histories.
  - *Cost/effort:* Medium-high (new FTS5 virtual table, triggers, migration/rebuild handling, plus all `OPT.01` logic for <3-char queries and fallback).
  - *When to choose:* Only if sub-100 ms worst-case 0-hit `Exact` searches across `tool_output` are required and ~3.4 GB extra index storage is acceptable.

- **OPT.03 (`subfleet.db`-only optimization without using `memory.db`):**
  - *Pros:* Avoids all index-freshness and chunk-boundary logic.
  - *Cons:* Even with `affectedManagedAttempts` fixed and early `managed_events` filtering, `session_events.payload_json` stores 1.42 GB of raw JSON that still must be read, parsed, replayed, and sanitized across 1,379 subagents. Cannot achieve interactive latency on `All projects` with `Subagents` enabled.
  - *Risks:* Leaves the core user-visible stall unresolved.
  - *Cost/effort:* Low-medium, insufficient payoff.
  - *When to choose:* Do not choose as the standalone fix for Global `Exact` search.

## Recommendation

Recommend **OPT.01** (including the `affectedManagedAttempts` query-plan fix and ASCII fast-path in `foldRune`). It eliminates the 15+ s stall with >100x speedup on default `Messages` searches, avoids tripling `memory.db` on disk, preserves exact substring completeness and degraded-index resilience, and leaves `OPT.02` (trigram) as a cleanly additive later step if worst-case `tool_output` scans ever prove too slow in practice.

## Action Plan

- **P1:** Fix the `affectedManagedAttempts` full-table scan on `session_activity` in `internal/repository/inspection/memory_managed.go` (add `c.attempt_id IS NOT NULL` + `CROSS JOIN`, with an `EXPLAIN QUERY PLAN` regression test) and add an ASCII fast-path to `foldRune` in `internal/usecase/memory/literal.go`.
- **P1:** Add a `memorydb` migration for a `(block_kind, created_at_ms DESC, id DESC)` index and implement recency-ordered literal candidate search in `memorydb` (with sound `unicode61` FTS5 prefiltering when a separator-preceded token is present, block-level deduplication, and `LoadBlockPassages` verification for queries longer than `passageOverlap`).
- **P1:** Update `Service.literalPool` in `internal/usecase/memory/search.go` to query `memory.db` when healthy and not rebuilding, supplement with `subfleet.db` only for the unindexed/lagging tail, and fall back to `subfleet.db` when `memory.db` is degraded or rebuilding.
- **P2:** Update [session-memory-and-search/solution.md](../../features/session-memory-and-search/solution.md) to reflect the `memory.db`-first `Exact` architecture and verify with unit, integration, and `EXPLAIN QUERY PLAN` tests.

## Assumptions

- Most `Exact` queries in Web Workbench are >= 3 characters (enforced by `minSearchChars = 3` in `GlobalSearchOverlay.tsx`) and predominantly search `Messages` or a bounded subset of categories/projects. Verified against `GlobalSearchOverlay.tsx`; will confirm real latency across all categories during implementation testing.
- Steady-state indexing lag between `subfleet.db` turn settlement and `memory.db` commit involves at most a handful of recently updated conversations (250 ms debounce). Will verify unindexed-tail detection against live/integration test scenarios during implementation.

## Open Questions

### QST.01: Acceptable disk footprint vs worst-case `tool_output` latency (`OPT.01` vs `OPT.02`)
- **Purpose:** Decide whether ~0.6–3.6 s worst-case 0-hit single-word `Exact` searches across 948 MB of `tool_output` are acceptable without adding a ~3.4 GB FTS5 `trigram` index. Without an answer, implementation cannot choose the `memorydb` schema migration.
- **Impact:** HIGH (determines `memory.db` schema, disk footprint, rebuild time, and worst-case `tool_output` search latency).
- **Expected answer:** Selection between `OPT.01` (no trigram) and `OPT.02` (add trigram).
- **What has been done:** Benchmarked both approaches on the real 1.8 GB `memory.db` using `modernc.org/sqlite`.
- **Resolution:** Decide before implementation begins.

### QST.02: Hit ordering in `Exact` mode (newest matching passage first vs newest conversation / oldest turn first)
- **Purpose:** Current `literalPool` orders conversations by `updated_at_ms DESC` and scans turns oldest-first within each conversation. Scanning `memory_chunks` by `(block_kind, created_at_ms DESC, id DESC)` naturally returns newest matching passages first across all eligible conversations without sorting the whole corpus. Without confirming, implementation must either preserve the older ordering at extra complexity/cost or change hit ordering silently.
- **Impact:** LOW (affects ordering of hits within `Exact` results; no existing PRD requirement mandates oldest-turn-first inside each chat).
- **Expected answer:** Confirm whether newest-matching-passage-first ordering is preferred for `Exact`.
- **What has been done:** Checked `prd.md`, `scenarios.md`, and `search_test.go`; none require oldest-turn-first ordering within a chat for `Exact`.
- **Resolution:** Confirm before implementation begins.

## References

- [search.go](../../../../internal/usecase/memory/search.go) - `SearchHistory`, `rankedPool`, and `literalPool` implementation.
- [literal.go](../../../../internal/usecase/memory/literal.go) - `foldText`, `containsFolded`, `foldRune`, and `completeWebSnippets`.
- [chunk.go](../../../../internal/usecase/memory/chunk.go) - Passage chunking constants (`passageOverlap = 160`) and `joinPassages`.
- [memory_managed.go](../../../../internal/repository/inspection/memory_managed.go) - `ReadManagedConversation` and `affectedManagedAttempts` SQL query.
- [memory_delegated.go](../../../../internal/repository/inspection/memory_delegated.go) - `ReadDelegatedConversation` and `memoryPromptSpans`.
- [fts.go](../../../../internal/repository/memorydb/fts.go) - Existing `SearchFTS` over `memory_chunks_fts`.
- [001_initial.sql](../../../../internal/repository/memorydb/migrations/001_initial.sql) - `memory.db` tables and indexes.
- [solution.md](../../features/session-memory-and-search/solution.md) - Original session memory technical solution (`Exact` branch design and performance note).
