# RM49 Proposal: Verbatim Session Memory and History Search

## Problem and Goal

Each new managed chat starts without memory of why earlier architectural decisions were made, which approaches failed, or what prior subagent investigations found. Manual context compaction (`RM42`) also removes earlier turns from the model's active context window even though Subfleet retains the full verbatim transcript in `subfleet.db`. Meanwhile, Web Workbench transcripts are virtualized and paginated (`RM29`), so browser `Ctrl+F` cannot search older unloaded turns or across active and archived chats.

Add a verbatim, pull-on-demand memory and history-search layer over Subfleet's managed chats and delegated subagents, serving both:

- **Agents (via MCP):** deterministic, provenance-preserving retrieval and session inspection without LLM summarization on ingest or proactive per-turn context injection.
- **Operators (via Web Workbench):** global search across active and archived chats and subagents, full-history search inside an open conversation, and index status/rebuild controls.

## Design Principles

- **Verbatim append-only indexing, no LLM in the ingest path:** Index original normalized turns and return exact passages with provenance rather than mutating a distilled knowledge base. Relevance and obsolescence are judged by the reader (agent or operator) at read time.
- **Pull-only agent retrieval:** Agents consult memory explicitly through MCP tools instead of receiving unsolicited snippets injected into every turn.
- **Pure Go daemon with graceful degradation:** Keep ML inference out of the Go binary. Built-in SQLite FTS5 works with zero external services; semantic retrieval and cross-encoder reranking plug in through independent optional HTTP endpoints.

## Scope and Lifecycle Boundaries

- **Included sources:** Managed chats (`managed_events`, `managed_attempts`, `managed_chats`) and all delegated subagent sessions spawned under them (`sessions`, `session_events`, `turn_results`, linked via `task_owners`), across both active and archived work.
- **Excluded sources:** External standalone sessions (Subfleet does not persist their main conversation).
- **Archive and delete lifecycle:**
  - `Archive` (both manual archiving from [web-workbench-chat-archive-delete](../web-workbench-chat-archive-delete/problem.md) and planned background auto-archiving in `RM32` [background-auto-archive](../background-auto-archive/problem.md)) hides finished chats from the active sidebar while keeping them in `subfleet.db` and searchable in memory.
  - `Delete permanently` deletes both the durable records in `subfleet.db` and their derived entries in the memory index so noisy, failed, or sensitive sessions can be purged cleanly.
  - Optional per-project `exclude` configuration allows excluding specific projects from indexing (for example, repositories whose transcripts should not be sent to a remote embedding or reranking service).

## Derived Index and Retrieval Architecture

### Separate Disposable Index (`state_dir/memory.db`)

Store assembled text blocks, chunks, the SQLite FTS5 index, and optional embedding vectors in a dedicated SQLite file (`state_dir/memory.db`) alongside durable state (`state_dir/subfleet.db`, see [docs/arch.md](../../../arch.md)):

- Avoids SQLite single-writer lock contention between background indexing/embedding and live transcript streaming into `subfleet.db`.
- Keeps `memory.db` strictly derived and disposable: deleting or rebuilding `memory.db` (for example, after switching the embedding model) reconstructs the entire index from `subfleet.db` without fragmenting or locking durable tables.

### Two-Stage Incremental Ingest

1. **Block assembly and FTS5 write (immediate):** Triggered asynchronously on turn settlement (`turn_finished`) for managed chats and delegated subagents, plus background catch-up or full rebuild. Streamed deltas in `managed_events` and execution events in `session_events` are assembled into complete normalized blocks (`user_prompt`, `text`, `thinking`, `tool_call`, `tool_result`), inline base64 payloads are elided, and long blocks are split into deterministic overlapping chunks (~1,200 characters with ~150-character overlap). Chunks enter FTS5 immediately so lexical search works without waiting for embeddings.
2. **Background embedding (when configured):** A background worker embeds unembedded chunks in batches and stores vectors bound to the configured embedding model identity and vector dimensions. Changing the embedding model invalidates vectors from the previous model and triggers background re-embedding without mixing incompatible vector spaces.

### Independent Optional HTTP Providers

Configure `embeddings` and `reranker` independently (each with `base_url`, `model`, and optional `api_key_env`):

- **`embeddings`:** OpenAI-compatible `POST <base_url>/embeddings` (`model`, `input`), plus optional `query_prefix` and `document_prefix` for models that require instruction or role prefixes (such as `Qwen3-Embedding` or `multilingual-e5`; omitted for prefix-free models such as `bge-m3`). Works with local servers (`llama-server` Router Mode, Ollama, vLLM) as well as cloud providers (OpenRouter, OpenAI, LiteLLM).
- **`reranker`:** Cohere/Jina-compatible `POST <base_url>/rerank` (`model`, `query`, `documents`, `top_n`). Works with `llama-server` Router Mode, OpenRouter, Cohere, Jina, vLLM, and LiteLLM.
- **Fallback behavior:** If neither provider is configured, or if a configured endpoint is temporarily unreachable, search falls back to SQLite FTS5 without disrupting active chats while preserving complete error diagnostics in logs and Web Workbench Settings.

### Hybrid Ranking and Context Assembly

- Fuse FTS5 (BM25) and vector search via weighted Reciprocal Rank Fusion (RRF), stripping common stopwords / avoiding naive single-token `OR` dominance so lexical noise on cross-lingual queries (`RU <-> EN`) does not demote strong semantic vector matches when running without a reranker. When `block_type` is not filtered, allocate equal candidate-pool quotas per block type (`text`, `thinking`, `tool_call`, `tool_result`) so verbose tool output does not crowd out prose decisions.
- **Separate latency budgets for UI vs. agent recall:**
  - **Agent `memory_recall`:** When a reranker is configured and the candidate pool exceeds the requested hit count, rerank the top candidate pool (20-30 candidates) before trimming (~2-4 s on CPU, negligible alongside LLM turn latency).
  - **Web Workbench `Ctrl+K`:** Run fast hybrid (FTS5 + vector) search without cross-encoder reranking by default (~30-90 ms on CPU) so interactive typing remains responsive, with reranking available as an optional toggle rather than blocking live search.
- Enrich hits with exchange context (opening user prompt/task, matching passage, concluding assistant reply, and next user prompt when present, deduplicated per response) and exact drill-down coordinates.

### Verified Local CPU Reference Setup

A local benchmark on a 24-core x86_64 CPU (no discrete GPU) over 214 mixed RU+EN chunks from Subfleet documentation and technical transcripts confirmed that a single `llama-server` Router Mode instance handles both endpoints cleanly with ~2.0 GiB RAM for a 2-model pair (idle auto-unload supported via `sleep-idle-seconds`):

- **`bge-m3` (`Q8_0`, 1024d) + `bge-reranker-v2-m3` (`Q8_0`):** strongest tested RU+EN pair (`27 ms` query embed, `~3.4 chunks/s` background indexing, `~2.3-4.2 s` rerank over 15 chunks, highest dense and reranked MRR, no query prefixes required).
- **`Qwen3-Embedding-0.6B` (`Q8_0`, 1024d):** close runner-up (`90 ms` query embed, 32k context, requires query instruction prefix).
- **`multilingual-e5-small` (`Q8_0`, 384d):** very fast (`8 ms` query embed, `~80 chunks/s`) but weak dense separation on mixed RU+EN technical text without a reranker.

Subfleet remains strictly provider-agnostic; this setup serves only as a verified baseline for defaults and documentation.

## Agent-Facing Surface (MCP Tools)

Tool schemas, descriptions, and errors follow [docs/mcp-contract.md](../../../mcp-contract.md): omit internal Subfleet terminology and IDs, and rely only on facts visible to the calling agent. The MCP server resolves caller identity, current conversation, task tree, and workspace/repository (`git_common_dir` across all worktrees, or `physical_cwd` for non-Git directories via `projectid.Key`) directly from the bound connection.

| Tool | Purpose and Key Behavior |
| --- | --- |
| `memory_recall` | Hybrid/BM25 search with relative `scope` (`workspace` default, `current` for the current conversation and its subagents including pre-`/compact` turns, `all`), optional filters (`block_type`, source/subagent role, `since`/`until`, `limit`), and compact `oneline` mode. Returns provenance, exchange context, and drill-down references. |
| `memory_get` | Read a turn range (`from`/`to`, or latest turns via `tail`) with a strict character budget, continuation cursor, and optional block-type filtering. `target_id` is optional: omitting it reads the caller's own conversation (enabling post-`/compact` self-recall without knowing an internal chat ID); otherwise accepts an opaque reference returned by `memory_recall`/`memory_sessions` or a local `session_id` (`sf-N`) of a child subagent owned by the caller. Main-chat reads include markers for delegated subagent runs with their references. |
| `memory_scan` | Exact literal substring search (intentionally not regex) across one conversation with chunk stitching, returning chronological matches with surrounding context and `memory_get` ranges. Uses the same optional/reference/child-`session_id` addressing as `memory_get`. |
| `memory_sessions` | Browse past conversations without a search query (`scope`, `since`/`until`, `include_archived` default `true`, pagination). Returns opaque references, timestamps, opening prompt, work stage/archive status, turn count, and child subagent summaries. |
| `memory_sketch` | Fixed-budget chronological overview of a long conversation or autonomous subagent session in one call. Uses vector novelty selection over stored embeddings (keeping start and conclusion while collapsing repetitive loops, with zero LLM/API calls at query time) when embeddings are available, and falls back to a structural turn outline in FTS5-only mode. |

### Access Policy

- Enabled by default for managed main chats whenever memory is enabled.
- For delegated subagents, defaults to `none` and is configured explicitly per role (`none | current | workspace | all`), allowing orchestrator configurations to grant `current` (shared task context without manual restatement) or `workspace` (project-wide investigation for analytical/review roles) selectively.

## Operator-Facing Surface (Web Workbench)

All UI controls and navigation follow [docs/guidelines/ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) and [docs/guidelines/ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md), backed by TypeSpec-defined Operator API endpoints in `api/operator/main.tsp`.

- **Global Search overlay (`Ctrl+K` / `Cmd+K` and a `26x26px` ghost search button in `TopBar`):**
  - Searches across managed chats, archived chats, and subagent sessions using fast hybrid search (FTS5 + vectors without blocking on cross-encoder reranking by default, with optional reranking toggle when configured), plus an **Exact match** toggle using literal scan semantics.
  - Filters: scope (`Current chat`, `Current project`, `All projects`), archived items, subagent sessions, content type (`Conversation`, `Thinking`, `Tools`), and time range.
  - Selecting a hit opens the target chat or Subagent Detail (including archived items) and jumps directly to the matching turn/cursor with temporary highlighting, reusing `RM29` disjoint cursor seek ([web-workbench-stream-scrollbar/prd.md](../web-workbench-stream-scrollbar/prd.md)).
  - Per-hit action inserts a concise reference/citation into the active chat composer.
- **Full-history in-conversation search:** Searches the entire history of the currently open chat or subagent session (including unloaded paginated windows and pre-`/compact` turns missed by browser `Ctrl+F`), showing total match count with `‹` / `›` stepping and cursor jumps.
- **Settings diagnostics and controls:** Displays the active search mode, configured embedding/reranker models, background indexing progress (indexed chunks and pending embeddings), original provider error diagnostics whenever fallback to FTS5 is active, and a manual `Rebuild index` action.

## Open Questions

Full specifications (`problem.md`, `terms.md`, `prd.md`, `solution.md`) and UI mockups have not yet been authored. Key items to settle during specification and design:

- **QST.01 (MCP parameter details):** Exact wire field names, `orchestrator_token` handling consistency with existing managed MCP tools, and whether `scope: "all"` needs an optional workspace/repository filter.
- **QST.02 (Vector storage, hybrid fusion, and multilingual tokenization):** Vector precision (`float16` vs `float32`) and project-scoped scan vs ANN thresholds in `memory.db`, SQLite FTS5 tokenization and stopword handling for mixed Cyrillic/Latin text and code identifiers, and RRF weighting so cross-lingual queries (`RU <-> EN`) do not suffer lexical dilution without a reranker.
- **QST.03 (Transcript projection alignment):** Reusing or sharing block-assembly logic with existing inspection projectors for `managed_events` deltas, tool arguments/outputs, and `RM42` compaction boundaries.
- **QST.04 (Agent tool-use guidance):** Wording of MCP tool descriptions and optional orchestrator instructions so models invoke `memory_recall` when helpful without triggering noisy speculative lookups.
- **QST.05 (Configuration and live reload):** `config.yaml` schema for `memory` (providers, timeouts, project `exclude`, per-role access) and interaction with live reload and planned `RM33` browser-based configuration.
- **QST.06 (Web Workbench interaction details):** Shortcut ergonomics for in-session search vs native browser `Ctrl+F`, citation insertion format, result highlight lifetime, and Settings layout across dark and light themes.
