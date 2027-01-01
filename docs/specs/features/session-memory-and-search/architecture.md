# Architecture: Verbatim Session Memory and History Search

## Architectural Goals and Constraints

- Deliver verbatim pull-on-demand session memory for permitted managed agents and fast full-history search for Web Workbench operators over all active and archived managed chats and their delegated subagents, satisfying [problem.md](problem.md), [prd.md](prd.md) (`FRQ.01`–`FRQ.09`, `NRQ.01`–`NRQ.03`), [scenarios.md](scenarios.md), and [mockup.html](mockup.html).
- Preserve Subfleet's Clean Architecture and strict Go dependency direction (consumer-owned behavioral interfaces with strict compile-time assertions under `ifaceguard`, zero import cycles, explicit composition in `internal/app`, no serialization tags or adapter DTOs in `domain` or `usecase`).
- Keep live chat streaming and turn settlement isolated from background indexing, embedding computation, and manual index rebuilds (`NRQ.01`) without adding external databases, CGo, or non-Go runtime dependencies.
- Maintain one authoritative owner for each rule and mutable state (`subfleet.db` for conversations, archive status, titles, work stages, and project exclusion; `memory.db` strictly as a disposable derived index; `internal/pkg/subfleetmcp` for Subfleet credential/envelope sanitization; `internal/pkg/projection/transcript` for delegated transcript projection).
- Separate information visibility across surfaces: minimally sufficient caller-scoped MCP schemas, responses, and argument-error advice ([docs/mcp-contract.md](../../../mcp-contract.md)), complete original errors in logs and Operator/Workbench diagnostics, and TypeSpec-generated HTTP contracts (`api/operator/main.tsp`).
- Respect Web Workbench startup transfer budgets (`<= 140 KiB` volatile entry JS, `<= 550 KiB` total startup JS+CSS) via lazy loading and `ChunkErrorBoundary`.

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md). Additional architecture terms:

- **Durable store (`subfleet.db`)**: Subfleet's primary SQLite database owning authoritative conversations, events, archive timestamps, titles, work stages, and registered projects.
- **Derived index (`memory.db`)**: Separate, disposable, rebuildable SQLite database in `state_dir` holding verbatim normalized chunks, FTS5 full-text tables, and model-bound embedding vectors.
- **Document embedding fingerprint**: Deterministic identifier derived strictly from document-producing embedding settings (embedding model identity and configured `document_prefix`), excluding `query_prefix` and credentials so query-only edits never discard stored document vectors.
- **Visible-item anchor**: Canonical rendered transcript coordinate (`session_activity.cursor` of the emitted visible `PatchAppend` entry plus `slot` discriminator after final projection/journal correlation for delegated sessions; first *visible* rendered `firstDisplayCursor` matching `taskHistory.ts` visibility rules for managed chats) used to jump into `RM29` windows and highlight the exact visible row.

## System Context

- **System boundary**: Extends the single local `subfleet` daemon (`subfleet serve`) and embedded Web Workbench SPA; adds no new daemon process, listener, or mandatory external service.
- **External consumers**:
  - **Managed main chats and permitted delegated subagents under managed roots** over the existing Streamable HTTP `/mcp` transport (authenticated via verified connection bindings). External standalone sessions and subagents spawned under them remain excluded from memory tools and indexing.
  - **Human operators** in Web Workbench over generated `/api/v1/web/...` endpoints (`Global Search`, `In-Chat Find`, `Settings` diagnostics/rebuild, `Project Settings -> Memory`).
- **Neighbor systems**:
  - **Optional external embeddings HTTP endpoint** (`POST <base_url>/embeddings`, OpenAI-compatible, local such as `llama-server` / Ollama or remote such as OpenRouter).
  - **Optional external reranker HTTP endpoint** (`POST <base_url>/rerank`, Cohere/Jina-compatible, local or remote).
  - **Local filesystem** in `state_dir` (`subfleet.db` alongside `memory.db`) and `config.yaml`.

## Solution Overview

- **Core idea**: Keep `subfleet.db` as the single authoritative source of durable transcripts, archive flags, titles, work stages, and per-project memory exclusion (`projects.memory_excluded`), while introducing a separate derived SQLite index (`state_dir/memory.db`) owned by `internal/usecase/memory`.
- **Primary data flows**:
  1. **Incremental indexing, orphan reconciliation, & async embedding**: In `app.Serve`, `usecase/memory` subscribes to a coalescing dirty-ID wakeup from `usecase/live` *before* running its startup catch-up pass. Startup catch-up reconciles derived `memory_conversations` keys against authoritative eligible roots in `subfleet.db` (purging any roots deleted or projects excluded across an interrupted shutdown) and indexes missed settled turns. During runtime, `ExecutionCommitted(id)` coalesces dirty conversation IDs so the debounced indexer queries `HistorySource` (`subfleet.db` reader pool) only for signaled conversations with newly settled turns (never rescanning the full database on every streaming delta). Turns are assembled via the canonical sanitizer + delegated projector (`subfleetmcp` + `projection/transcript`), stripped of binary/base64 payloads (including structured JSON image/audio/base64 blocks), internal Subfleet protocol fields (`orchestrator_token`, workflow coordinates, raw `init` payload), and bodies of Subfleet's own `memory_*` tool results (retaining only a compact call marker in the index while keeping full output in `subfleet.db` for UI), chunked with visible-item anchors, and written to `memory.db` (`repository/memorydb`). A single sequential background embedder worker embeds unembedded non-excluded conversation prose chunks (`user`, `assistant`, `outcome`) newest-first in batches via `infra/memoryhttp`, reusing stored vectors for identical `(fingerprint, content_hash)` passages and committing fingerprint-bound float32 vectors under the serialized write fence; `thinking`, `tool_call`, and `tool_output` stay indexed verbatim in FTS5 without embedding bloat.
  2. **Cross-conversation search (`memory_recall` & Web Global Search)**: `usecase/memory` resolves authoritative eligible conversations, archive states, titles, work stages, and project exclusions from `subfleet.db` (`HistorySource`).
     - **Ranked mode (Hybrid / Full-text)**: Queries `memory.db` (`IndexStore`) for FTS5 lexical matches and (when embeddings are configured and healthy) scoped pure-Go cosine similarity over active-fingerprint vectors, fuses candidates with Russian/English stopword-filtered weighted RRF and content-category balancing, and invokes the reranker (`infra/memoryhttp`) **only** for agent `memory_recall` (never for Web Global Search).
     - **Global `Exact` literal mode (Web Workbench)**: Searches `memory.db` first, merging unindexed or changed settled turns from `subfleet.db` and falling back to durable history during rebuild or index failure. The shared case-insensitive substring matcher verifies candidates across passage boundaries without stopwords, embeddings, or reranking. Hits follow matched fragment recency, newest first.
  3. **Scoped session browsing (`memory_sessions`)**: Queries `HistorySource` (`subfleet.db`) directly via a paginated scoped listing query (applying caller scope, project exclusion, archive filter, and date range without hydrating full transcripts).
  4. **Single-conversation verbatim access (`memory_get`, `memory_scan`, `memory_sketch`, Web `In-Chat Find`)**: Reads the single target conversation directly from `subfleet.db` (`HistorySource`) using the exact same sanitized turn assembler and visible-item anchor rules (zero indexing lag, exact literal substring scanning across complete message bodies), enriching `memory_sketch` with stored active-fingerprint vectors from `memory.db` when present (zero query-time external inference calls).
  5. **Transcript jump (`RM29` reuse)**: Search and find hits carry immutable visible-item anchors (`anchor_cursor`, optional `anchor_slot`). Existing `GET /api/v1/web/tasks/{id}` and `GET /api/v1/sessions/{id}` add an optional `around_cursor` parameter validated by `parseTimelinePage` and resolved inside `usecase/webmonitor` via exact membership lookup in `historyPositions` and existing span-closure logic, expanding collapsed tool output on landing.
  6. **Lifecycle & config synchronization**: Permanent deletion (`usecase/lifecycle`) and project exclusion (`usecase/workspace`) invoke non-failing post-commit purge/fence hooks on `usecase/memory` after committing to `subfleet.db`, and project exclusion notifies `live.NotifyWorkspaceChanged()` so sidebar `No memory` badges refresh immediately. Configuration reload (`usecase/daemon`) publishes the new config to `usecase/catalog` and then performs an infallible atomic `ApplyConfig` handoff to `usecase/memory`, waking asynchronous vector maintenance on document-fingerprint changes.
- **Failure modes**:
  - Embeddings or reranker endpoint unreachable/erroring: search and recall degrade cleanly to available stages (down to local FTS5) without retries on interactive paths, while recording the complete original error independently per provider in `usecase/memory` diagnostics and structured logs.
  - Corrupt or unreadable `memory.db`: opening `memorydb` after port bind records a degraded state without blocking daemon startup or live chats; `Rebuild index` invokes file-level `IndexStore.Recreate` (closing pools, deleting corrupt `memory.db`/`-wal`/`-shm`, reopening and migrating cleanly) before rebuilding from `subfleet.db`.
  - Process crash/restart between `subfleet.db` delete/exclusion commit and `memory.db` purge: authoritative `HistorySource` filtering prevents surfacing deleted/excluded hits immediately, and startup catch-up reconciles and purges obsolete rows in `memory.db` before admitting background embedding.
- **What stays vs. changes vs. is added**:
  - **Stays**: `subfleet.db` durable write path (`usecase/execution`, `repository/execution`), `RM29` virtualized stream and scrollbar model, existing `Archive` semantics, `Delete permanently` closure order, `TopBar` reload/theme/sidebar controls, and Git `Worktrees` / `Setup script` tabs in `ProjectSettingsModal`.
  - **Changes**: `domain/config` & `internal/config` (add `memory` and per-role `memory_scope`), `domain/workspace` (`Project.MemoryExcluded`), `repository/sqlite` (migration adding `projects.memory_excluded`), `repository/workspace` & `usecase/workspace` (non-promoting exclusion upsert + purge/enqueue hook + workspace notification), `usecase/lifecycle` (post-delete non-failing purge hook), `usecase/daemon` (infallible post-publish `ApplyConfig`), `repository/registration` (managed-root lineage in `ReadIdentity`), `usecase/catalog`, `usecase/mcp`, & `controller/mcp` (binding-aware `ToolAccess`, 5 `memory_*` tools without `orchestrator_token`, caller-projected `scope` in both `tools/list` and validation-error advice), `usecase/live` (coalescing dirty-ID `ChangeSource`), `repository/inspection` (`HistorySource`), relocation of pure `internal/usecase/transcript` -> `internal/pkg/projection/transcript`, `usecase/webmonitor` & `api/operator/main.tsp` & `controller/web` (`around_cursor` seek, `memory_excluded` project projection, memory endpoints), `internal/app` (post-bind `memorydb` open, `Serve`-scoped start and post-`daemon.Close` shutdown), and Web Workbench UI.
  - **Added**: `internal/domain/memory`, `internal/usecase/memory`, `internal/repository/memorydb`, `internal/infra/memoryhttp`, and lazy-loaded Web Workbench search/find/settings/project-memory components.

## Components

- **`internal/domain/memory` (new)**:
  - Purpose: Slim pure domain package holding ONLY cross-layer value objects and universal policy rules (zero I/O, zero serialization tags, zero storage/retrieval heuristics): `Scope` (`none|current|workspace|all`) with ordering and `Allows`/`Clamp` rules, `BlockKind`, `RetrievalMode`, provider health status enum (`disabled|healthy|unavailable`), and domain errors.
  - Dependencies: Go standard library only.
- **`internal/pkg/projection/transcript` (relocated from `internal/usecase/transcript`)**:
  - Purpose: Pure in-memory delegated transcript projector (`Projector`, `ToolCall`/`ToolResult` pairing, `PatchAppend`/`PatchUpdate` anchor tracking, subagent call decoding, workflow dedup, `TurnFinished` answer dedup), shared directly by both `usecase/webmonitor` and `usecase/memory` as the single authoritative delegated projection owner.
- **`internal/usecase/memory` (new)**:
  - Purpose: Single authoritative orchestrator for session memory: background incremental lexical indexer (coalesced dirty-ID wakes + startup orphan reconciliation), single sequential background embedder with `backoff/v7` retry, on-demand full rebuild coordinator (`Recreate`), mutex-serialized write fence (`writeMu` + monotonic `uint64` epoch + active HTTP batch cancellation), independent per-provider health diagnostics, canonical sanitized turn assembly (reusing `subfleetmcp` + `projection/transcript`), cross-conversation ranked and literal `Exact` search, paginated `memory_sessions` browsing, single-conversation `memory_get`/`memory_scan`/`memory_sketch`/`In-Chat Find`, and caller-scoped access enforcement. Private pure algorithms (`hygiene.go`, `chunk.go`, `literal.go`, `ranking.go`, `vector.go`, `sketch.go`) stay unexported inside this package.
  - Consumes (`internal/usecase/memory/interfaces.go`): `IndexStore`, `HistorySource`, `ChangeSource`, `Embedder`, `Reranker`.
  - Provides: `controller/web.MemoryUsecase`, `usecase/mcp.Memory`, `usecase/lifecycle.MemoryPurger`, `usecase/workspace.MemoryProjectSync`, `usecase/daemon.MemoryConfigSync`.
- **`internal/repository/memorydb` (new)**:
  - Purpose: Owns the derived SQLite database `<state_dir>/memory.db` (independent WAL writer max 1 conn + reader pool, dedicated Goose migrations, degraded-open state, and file-level `Recreate(ctx)` recovery), storing conversation index watermarks, verbatim chunks with visible-item anchors, FTS5 virtual table + SQLite FTS5 query syntax/escaping, and fingerprint-bound float32 vector BLOBs; executes scoped FTS5 search, scoped vector streaming, literal ordered chunk scans, and atomic purges.
  - Provides: `usecase/memory.IndexStore`.
- **`internal/infra/memoryhttp` (new)**:
  - Purpose: Stateless HTTP adapter sharing one pooled `*http.Transport` for OpenAI-compatible `POST <base_url>/embeddings` (with per-call `model`, `api_key_env`, prefix, and timeout) and Cohere/Jina-compatible `POST <base_url>/rerank`. Performs a single bounded HTTP request per call (leaving background retry scheduling to `usecase/memory`), resolves optional Bearer tokens from environment variables without logging secrets, and preserves complete original HTTP/transport errors.
  - Provides: `usecase/memory.Embedder` and `usecase/memory.Reranker` directly on `*memoryhttp.Service` (zero `ProviderFactory` indirection, clean under `ifaceguard` constructor checks).
- **`internal/repository/inspection` (extended)**:
  - Purpose: Implements `usecase/memory.HistorySource` over `subfleet.db`'s read-only WAL pool (releasing read snapshots before any HTTP work): resolving eligible managed chats and delegated subagents via `task_owners` + `managed_chats` (excluding external standalone roots), checking `projects.memory_excluded` via `projectid.Key`, querying paginated session listings (`memory_sessions`), reading settled managed attempts/events/messages and delegated session events after watermarks, and resolving caller task-tree / child `sf-N` direct ownership.
- **`internal/repository/registration` (extended)**:
  - Purpose: Extends `ReadIdentity` to resolve managed-root lineage once via `task_owners` joined with `managed_chats` so discovery and authorization share one authoritative lineage check.
- **`internal/repository/workspace` & `internal/usecase/workspace` (extended)**:
  - Purpose: Persists `projects.memory_excluded` on `subfleet.db` via a dedicated non-promoting upsert (inserts `explicit = 0` for unregistered implicit projects and preserves existing `explicit` on conflict while checking deletion guards), propagates `MemoryExcluded` on `domain/workspace.Project`, invokes non-failing post-commit `MemoryProjectSync` (`PurgeProject` on exclude; `EnqueueProject` on include), and triggers `live.NotifyWorkspaceChanged()`.
- **`internal/usecase/lifecycle` (extended)**:
  - Purpose: Calls non-failing post-commit `MemoryPurger.PurgeTasks` after `FinalizeDelete` commits (matching `execution.EvictDeleted` and `files.RevokeOrigins`, detached from caller cancellation).
- **`internal/usecase/daemon` (extended)**:
  - Purpose: Calls infallible `MemoryConfigSync.ApplyConfig(cfg.Memory)` immediately after `catalog.Publish(*cfg)` succeeds during startup and `POST /api/v1/reload`. Does not own `memory` goroutine shutdown (`internal/app` owns it cleanly after `daemon.Close`).
- **`internal/usecase/live` (extended)**:
  - Purpose: Implements `usecase/memory.ChangeSource` by recording dirty conversation IDs from `ExecutionCommitted(id)` into a bounded coalescing set and signaling a wake channel (non-blocking, never stalling execution commits).
- **`internal/usecase/catalog`, `internal/usecase/mcp`, & `internal/controller/mcp` (extended)**:
  - Purpose: `controller/mcp` passes verified `mo.Option[delegation.ManagedBinding]` into `ToolAccess`, registers the 5 `memory_*` tools without `orchestrator_token`, filters visibility in `filterTools`, projects caller-scoped `scope` enums (omitting `scope` when capped at `current`) identically across `tools/list` and SDK validation-error advice (`callerShape` carries `domain/memory.Scope`). `usecase/catalog.ToolAccess` computes effective memory scope across all four caller kinds (managed main chat, delegated under managed, delegated under external -> `ScopeNone`, external standalone -> `ScopeNone`). `usecase/mcp` verifies bound identity and delegates to `usecase/memory`.
- **`internal/usecase/webmonitor`, `internal/controller/web`, & `api/operator/main.tsp` (extended)**:
  - Purpose: TypeSpec specifies `/api/v1/web/memory/{search,find,status,rebuild}`, `/api/v1/web/projects/{projectKey}/memory`, `memory_excluded` on `WebTaskProject` and `WebProjectSummary`, and optional `around_cursor` on `GetTask` / `GetSessionDetail` (validated via single `parseTimelinePage`). `webmonitor` resolves `around_cursor` via exact membership check in `historyPositions` + existing span-closure logic and projects `MemoryExcluded` via existing `CheckoutRegistry`, with zero import of `usecase/memory`.
- **Web Workbench SPA (`web/src/`, extended)**:
  - Purpose: Uses generated TypeScript types (`openapi-typescript`) with typed fetch wrappers in `web/src/api/client.ts`. Adds TopBar `Search` trigger + `Ctrl/Cmd+K` opening lazy-loaded `GlobalSearchOverlay` (`ChunkErrorBoundary` + `startupPolicy.ts`; hidden when `memory.enabled: false`), `TaskHeader`/`SessionHeader` `Find` trigger + `Ctrl/Cmd+F` (always active locally from `subfleet.db`, even in excluded projects or when `memory.enabled: false`; second press falls through to browser find) opening non-modal `ConversationFindBar` with transient landing highlight (expanding collapsed tool entries) and `RM29` floating `↑`/`↓` clearance, `Settings` popover **Memory & Search** diagnostics + confirmed `Rebuild index` (showing `Disabled in config` when `memory.enabled: false`), `No memory` sidebar badge, and `Memory` tab inside the already-lazy `ProjectSettingsModal` (enabled for non-Git projects too, opening directly to `Memory` without Git-only tabs).
- **`internal/app` (extended)**:
  - Purpose: Opens `memorydb` after `bindWebListener` succeeds (registered in `closeStartup()`), constructs `memoryhttp` and `usecase/memory` cleanly in the initialization DAG, starts `usecase/memory` background workers inside `app.Serve` after `ResumeChats`, and shuts down/joins `usecase/memory` inside `app.Serve` after `s.daemon.Close(ctx)` and before `memorydb.Close()` and `s.db.Close()`.

## Component diagram

### Component Architecture and Interface Boundaries

```mermaid
---
config:
  layout: elk
  flowchart:
    wrappingWidth: 700
    htmlLabels: true
---
flowchart TD
  subgraph boundary_in["External Surfaces"]
    mcp_ctrl["controller/mcp"]
    web_ctrl["controller/web"]
  end

  subgraph usecases["Application Use Cases"]
    mcp_uc["usecase/mcp"]
    mem_uc["usecase/memory"]
    life_uc["usecase/lifecycle"]
    ws_uc["usecase/workspace"]
    dae_uc["usecase/daemon"]
    live_uc["usecase/live"]
    mon_uc["usecase/webmonitor"]
  end

  subgraph shared_pure["Domain and Pure Projections"]
    mem_dom["domain/memory"]
    tr_pkg["pkg/projection/transcript"]
    sfmcp_pkg["pkg/subfleetmcp"]
  end

  subgraph adapters["Storage and External Adapters"]
    mem_db["repository/memorydb"]
    insp_repo["repository/inspection"]
    ws_repo["repository/workspace"]
    http_inf["infra/memoryhttp"]
  end

  mcp_ctrl -->|"Usecase"| mcp_uc
  mcp_uc -->|"Memory"| mem_uc
  web_ctrl -->|"MemoryUsecase"| mem_uc
  web_ctrl -->|"ProjectUsecase"| ws_uc
  web_ctrl -->|"MonitorUsecase"| mon_uc
  life_uc -->|"MemoryPurger"| mem_uc
  ws_uc -->|"MemoryProjectSync"| mem_uc
  dae_uc -->|"MemoryConfigSync"| mem_uc

  mem_uc -->|"IndexStore"| mem_db
  mem_uc -->|"HistorySource"| insp_repo
  mem_uc -->|"ChangeSource"| live_uc
  mem_uc -->|"Embedder / Reranker"| http_inf
  mem_uc -.->|"policy types"| mem_dom
  mem_uc -.->|"delegated projection"| tr_pkg
  mem_uc -.->|"credential sanitize"| sfmcp_pkg
  mon_uc -.->|"delegated projection"| tr_pkg
  ws_uc -->|"Repository"| ws_repo
  mon_uc -->|"SessionQueryRepository"| insp_repo
```

### Runtime Indexing and Retrieval Flow

```mermaid
---
config:
  layout: elk
  flowchart:
    wrappingWidth: 700
    htmlLabels: true
---
flowchart LR
  subdb[("`subfleet.db
  durable WAL`")]
  memdb[("`memory.db
  derived FTS5 + vectors`")]
  emb["`Embeddings HTTP
  /embeddings`"]
  rr["`Reranker HTTP
  /rerank`"]

  subdb -->|"dirty-ID settled turns"| idx["`Sanitizer + Indexer
  + Sequential Embedder`"]
  idx -->|"chunks + anchors"| memdb
  idx -->|"non-excluded batches"| emb
  idx -->|"fingerprint vectors"| memdb

  query["`Ranked Search / Recall`"] -->|"scope + meta + exclusions"| subdb
  query -->|"FTS5 + cosine scan"| memdb
  query -->|"query vector"| emb
  query -->|"agent recall only"| rr

  exact["`Global Exact`"] -->|"literal candidates"| memdb
  exact -->|"eligibility, tail and fallback"| subdb
  direct["`Get / Scan / Sketch
  Sessions / Find`"] -->|"authoritative reads"| subdb
```

## Overengineering and Overspecification Considerations

- **Complexity**:
  - **Separate `memory.db` file instead of tables inside `subfleet.db`**: Adds a second SQLite file and migration set, but eliminates write-lock contention against `subfleet.db`'s single WAL writer (`MaxOpenConns(1)`) during live streaming and makes full index rebuilds and corrupt-index recovery disposable and risk-free (`FRQ.02`, `NRQ.01`).
  - **Pure-Go cosine scan over float32 BLOBs instead of a native vector index (HNSW / `sqlite-vec`)**: Avoids CGo, native extensions, and approximate-index maintenance. For local developer corpora (thousands to tens of thousands of chunks), scanning normalized float32 vectors in Go takes ~2–25 ms (measured ~22–26 ms for 10,000 × 1,024 float32 BLOBs on this host) and supports exact per-scope/project/archive pre-filtering without post-filter recall loss.
  - **Authoritative read-time metadata from `subfleet.db` instead of syncing titles/archive/stages into `memory.db`**: Eliminates event-sync drift and duplicate mutable state at negligible local WAL reader latency.
  - **Direct single-conversation reads from `subfleet.db` for `memory_get`, `memory_scan`, `memory_sessions`, and `In-Chat Find`**: Eliminates indexing lag and chunk-boundary miss bugs while reusing the exact same sanitized turn assembly logic.
  - **Single `writeMu` + monotonic `uint64` fence epoch instead of per-key maps or an outbox ledger**: Closes the TOCTOU commit race between background workers and `PurgeProject`/`PurgeTasks` with minimal synchronization state, paired with startup orphan reconciliation to recover missed purges after crashes.
- **Rejected proposals from architectural review**:
  - *Moving full managed-chat projection server-side out of `web/src/state/taskHistory.ts`*: Disproportionate scope for RM49; aligning canonical `firstDisplayCursor` (`min(a.cursor)`) anchors guarantees exact `RM29` jump landing without rewriting the live Web renderer.
  - *Adding a durable purge outbox or tombstone table for permanently deleted projects*: Disproportionate for a single-owner local daemon; startup orphan reconciliation in catch-up already cleans missed derived rows, and permanently deleting a project already clears `projects` metadata (matching `setup_script`).
  - *Reintroducing `orchestrator_token` on `memory_*` tools to disambiguate colliding `sf-N` across repeated delegated `init` calls*: Violates minimal agent-facing schemas for an exceedingly rare case; rejecting ambiguous `sf-N` with guidance to pass the opaque reference from `memory_sessions` is cleaner (`DEC.07`).
- **Overall assessment**: Combined complexity is proportional to a single-owner local developer daemon using strictly established repo technologies (`DEC.01`–`DEC.08`).
- **Specification boundary**:
  - **Deferred to technical solution (`solution.md`)**: Exact SQL DDL and Goose migration files, chunk size/overlap constants, stopword lists and RRF weight constants, exact TypeSpec operation/schema fields, opaque `target_id` encoding format, HTTP timeout/backoff values, exact MCP tool descriptions/JSON schemas, and React component/hook structure.
  - **Left to the implementer**: Unexported helper names, file splits under 500 lines, test fixture helpers, and minor CSS polish preserving [mockup.html](mockup.html).

## Folder structure

```txt
- api/operator/ (existing) - TypeSpec contract (`main.tsp`) extended with memory endpoints, `memory_excluded` project fields, and `around_cursor`; Go server/client generated via `oapi-codegen`, TS types via `openapi-typescript`.
- internal/domain/memory/ (new) - Slim cross-layer domain value objects (`Scope`, `BlockKind`, `RetrievalMode`, provider health enum, domain errors).
- internal/domain/config/ (existing) - Extended with `MemoryConfig`, provider sub-configs, and per-role `MemoryScope`.
- internal/domain/workspace/ (existing) - Extended with `Project.MemoryExcluded`.
- internal/pkg/projection/transcript/ (relocated from `internal/usecase/transcript`) - Pure delegated transcript projector shared by `usecase/webmonitor` and `usecase/memory`.
- internal/config/ (existing) - YAML loader/validation for `memory:` section and `agents.<role>.memory_scope`.
- internal/usecase/memory/ (new) - Memory orchestration, consumer interfaces, sanitized turn assembly, private pure algorithms (`hygiene`, `chunk`, `literal`, `ranking`, `vector`, `sketch`), dirty-ID indexer, sequential embedder, mutex-fenced rebuild/purge, diagnostics.
- internal/repository/memorydb/ (new) - Separate derived SQLite store (`memory.db`) with embedded Goose migrations, degraded-open + file-level `Recreate`, FTS5 query syntax/escaping, and vector BLOB persistence.
- internal/repository/sqlite/ (existing) - New Goose migration adding `projects.memory_excluded`.
- internal/repository/inspection/ (existing) - Implements `usecase/memory.HistorySource` over `subfleet.db` reader pool.
- internal/repository/registration/ (existing) - Resolves managed-root lineage in `ReadIdentity`.
- internal/repository/workspace/ (existing) - Non-promoting `projects.memory_excluded` upsert and reads.
- internal/infra/memoryhttp/ (new) - Stateless HTTP adapters for `/embeddings` and `/rerank` sharing one pooled `*http.Transport`.
- internal/usecase/{catalog,mcp,lifecycle,workspace,daemon,live,webmonitor}/ (existing) - Consumer interfaces and integration hooks for memory policy, MCP tools, non-failing delete purge, project exclusion + workspace notification, infallible config reload, dirty-ID change wakes, and `around_cursor` seek.
- internal/controller/{mcp,web}/ (existing) - Thin MCP registration/binding-aware schema & error projection for 5 `memory_*` tools and generated Web Workbench handlers.
- internal/app/ (existing) - Post-bind `memorydb` open, wiring, `Serve`-scoped worker start, and post-`daemon.Close` shutdown ordering.
- web/src/components/memory/ (new) - Lazy-loaded `GlobalSearchOverlay`, `ConversationFindBar`, `MemorySettingsSection`, and `ProjectMemoryTab` (embedded in already-lazy `ProjectSettingsModal`; `GlobalSearchOverlay` registered in `web/build/startupPolicy.ts`).
```

## Data Models

- **Project memory exclusion (`projects.memory_excluded`, `subfleet.db`, owned by `repository/workspace`)**: Persistent boolean flag per canonical `project_key` (`projectid.Key(git_common_dir, root_path)`), defaulting to `0` (included). Applies across main checkout and all linked Git worktrees; unregistered implicit projects persist with `explicit = 0` so excluding an archived project does not pin an empty group in the active sidebar.
- **Conversation index watermark (`memory_conversations`, `memory.db`, owned by `repository/memorydb`)**: Derived record keyed by canonical conversation ID (`orch-N` for managed chat, global `sf-N` for delegated subagent), storing `kind`, `root_task_id`, `parent_id`, `local_session_id`, `project_key` (always owned by the root chat's project, matching navigation and permanent deletion), `role`, and incremental durable watermark (`last_source_cursor` / `last_event_seq`). Mutable presentation metadata (`title`, `archived`, `work_stage`) is **not** duplicated here.
- **Verbatim chunk (`memory_chunks` + `memory_chunks_fts`, `memory.db`, owned by `repository/memorydb`)**: Derived sanitized text segment carrying conversation key, `root_task_id`, `project_key`, `turn_ordinal`, canonical visible-item anchor (`anchor_cursor`, optional `anchor_slot`), `block_kind`, `created_at_ms`, sanitized verbatim `text`, and `content_hash`. Synchronized transactionally with FTS5 full-text index.
- **Chunk embedding (`memory_embeddings`, `memory.db`, owned by `repository/memorydb`)**: Derived normalized float32 vector BLOB keyed by `chunk_id` and tagged with `embedding_fingerprint` (document-producing model + `document_prefix` signature) and `dims`. Only vectors matching the active fingerprint and dimension participate in similarity scoring.
- **Provider health & index status (in-memory runtime state, owned by `usecase/memory`)**: Tracks enabled flag, active interactive search mode, configured embeddings/reranker model names, independent per-provider status (`disabled | healthy | unavailable`) with full original error strings, degraded `memory.db` status, active rebuild progress, and per-project queued-indexing status.

## Programming Interfaces

- `usecase/memory.IndexStore`: located in `internal/usecase/memory/interfaces.go`; consumed by `usecase/memory`; provided by `repository/memorydb`.
- `usecase/memory.HistorySource`: located in `internal/usecase/memory/interfaces.go`; consumed by `usecase/memory`; provided by `repository/inspection`.
- `usecase/memory.ChangeSource`: located in `internal/usecase/memory/interfaces.go`; consumed by `usecase/memory`; provided by `usecase/live`.
- `usecase/memory.Embedder` & `usecase/memory.Reranker`: located in `internal/usecase/memory/interfaces.go`; consumed by `usecase/memory`; provided directly by `*infra/memoryhttp.Service`.
- `usecase/mcp.Memory`: located in `internal/usecase/mcp/interfaces.go`; consumed by `usecase/mcp`; provided by `usecase/memory`.
- `controller/web.MemoryUsecase`: located in `internal/controller/web/interfaces.go`; consumed by `controller/web`; provided by `usecase/memory`.
- `usecase/lifecycle.MemoryPurger`: located in `internal/usecase/lifecycle/interfaces.go`; consumed by `usecase/lifecycle`; provided by `usecase/memory`.
- `usecase/workspace.MemoryProjectSync`: located in `internal/usecase/workspace/interfaces.go`; consumed by `usecase/workspace`; provided by `usecase/memory`.
- `usecase/daemon.MemoryConfigSync`: located in `internal/usecase/daemon/interfaces.go`; consumed by `usecase/daemon`; provided by `usecase/memory`.

## Contracts

- **MCP Memory Tools (`memory_recall`, `memory_get`, `memory_scan`, `memory_sessions`, `memory_sketch`)**:
  - Type: MCP tool contract over `/mcp` (`internal/controller/mcp`).
  - Parties & obligations: Permitted managed main chats and delegated subagents under managed roots invoke pull-only tools without `orchestrator_token` or internal chat IDs. Server resolves caller identity, managed lineage, task tree, and workspace (`projectid.Key`) from the bound connection, projects identical schemas across `tools/list` and SDK validation-error advice (omitting `scope` when capped at `current`), enforces max scope and excluded-project blocks on every call, accepts unique direct-child `sf-N` (requiring opaque ref on multi-registration collision), and returns minimal actionable errors per [docs/mcp-contract.md](../../../mcp-contract.md).
- **Web Workbench Memory & Jump HTTP API**:
  - Type: REST JSON contract in `api/operator/main.tsp` (`oapi-codegen` strict Go server + `openapi-typescript` TS types + `web/src/api/client.ts` wrappers).
  - Parties & obligations: Web Workbench calls dedicated endpoints for global search (fast hybrid/full-text or exact literal, never reranked), full-history in-conversation find, Settings status/diagnostics, manual index rebuild, and per-project memory exclusion toggle; `WebTaskProject` and `WebProjectSummary` expose `memory_excluded`; existing `GetTask` and `GetSessionDetail` accept optional `around_cursor` (mutually exclusive with `before`/`after`/`seek` in `parseTimelinePage`) to center `RM29` windows on a visible-item anchor cursor.
- **External Embeddings HTTP API**:
  - Type: Outbound HTTP JSON contract (`POST <base_url>/embeddings`, OpenAI-compatible).
  - Parties & obligations: `infra/memoryhttp` sends configured model name and prefix-adjusted sanitized text batches (never containing excluded-project text, Subfleet credentials, or binary/base64 payloads) with optional Bearer token; expects ordered float vectors matching input count.
- **External Reranker HTTP API**:
  - Type: Outbound HTTP JSON contract (`POST <base_url>/rerank`, Cohere/Jina-compatible).
  - Parties & obligations: `infra/memoryhttp` sends model, query, and bounded sanitized candidate passages solely for agent `memory_recall`; expects `(index, relevance_score)` pairs.

## Key Behavior

- **Idempotent dirty-ID indexing & startup orphan reconciliation**: In `app.Serve`, `usecase/memory` subscribes to `live`'s coalescing dirty-ID wakeup before running initial catch-up. Catch-up compares derived `memory_conversations` root/project keys against authoritative eligible roots in `subfleet.db`, deletes obsolete/excluded rows first, and indexes missed settled turns. During steady state, debounced dirty-ID wakes check only signaled conversations for newly settled turns (`managed_attempts.outcome IS NOT NULL` or new `turn_results`) rather than scanning the entire database on every streaming delta.
- **Serialized write fence & non-failing post-commit purges**: `usecase/memory` owns one commit mutex (`writeMu`), one monotonic `uint64` fence epoch, and an active-batch `context.CancelFunc`. Outbound HTTP embedding executes single-project batches outside `writeMu` after verifying `projects.memory_excluded == 0` in `HistorySource` and snapshotting the fence epoch. `PurgeProject` and `PurgeTasks` cancel active calls immediately, increment the fence epoch, acquire `writeMu`, and delete rows from `memory.db`. Every indexer/embedder write acquires `writeMu`, rejects stale batches on epoch mismatch, and commits under `writeMu`. Exclusion stops new dispatches and cancels active calls (it cannot retract HTTP bytes already transmitted before exclusion took effect). Post-commit purge hooks run detached from HTTP cancellation and log/record `storage_error` on storage fault without failing already-committed `subfleet.db` writes; the project stays durably excluded until re-included, reconciliation or rebuild cleans any leftover derived rows, and `storage_error` remains visible until rebuild or restart.
- **Document-only fingerprint invalidation on reload**: `daemon.apply` calls infallible `ApplyConfig(cfg.Memory)` after `catalog.Publish`. Changing `model` or `document_prefix` updates the active document embedding fingerprint and wakes background maintenance to clear incompatible vectors in `memory_embeddings` (keeping lexical chunks and FTS5 available) and re-embed asynchronously; changing only `query_prefix` or `api_key_env` updates query calls immediately without invalidating stored document vectors.
- **Graceful degradation & single-owner retry**: Interactive query embeddings and reranking use short timeouts with zero retries so unreachable providers degrade immediately. Background embedding schedules bounded exponential backoff (`backoff/v7`) inside `usecase/memory`, while `infra/memoryhttp` executes one bounded HTTP request per call.
- **Non-blocking single-flight rebuild & corrupt-DB recovery**: `Rebuild index` rejects concurrent duplicate rebuilds, calls `IndexStore.Recreate(ctx)` (recovering even `SQLITE_CORRUPT` files online), rebuilds lexical entries in bounded yielding batches, and queues background embeddings asynchronously.

## Configuration

- Added under top-level `memory:` in `config.yaml` (live-reloadable via `POST /api/v1/reload`, no daemon restart required; see [Configuration](../../../operation.md#configure-optional-semantic-embeddings-and-reranking) for the authoritative field list and defaults):
  - `enabled` (boolean, default `true`): controls session memory indexing, global search, and agent memory tools.
  - `embeddings` (optional object): endpoint, model, optional credential env var name, optional query/document prefixes, timeout, and optional `min_score` cosine similarity floor (default `0.45`).
  - `reranker` (optional object): endpoint, model, optional credential env var name, and timeout.
- Extended per delegated role under `agents.<role>`:
  - `memory_scope`: `none` (default), `current`, `workspace`, or `all`. Managed main chats default to `all` (default query scope `workspace`) when `memory.enabled` is true.
- Per-project exclusion lives solely in SQLite (`projects.memory_excluded`), never in `config.yaml`.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

- **Target local scale**: 10–1,000 managed chats and delegated subagents, 10k–100k verbatim chunks (~50–400 MB vectors at 1024 dims float32).
- **Write isolation & reader restraint**: `memory.db` uses its own WAL writer connection; `subfleet.db` is read strictly through its 4-connection `query_only=1` WAL pool, releasing read transactions before any outbound HTTP call so long provider latency never pins reader connections.
- **Latency profile**: Lexical FTS5 search < 15 ms; pure-Go cosine scan scales linearly with chunks in the queried scope (measured ~22–26 ms warm for 10,000 × 1,024 float32 BLOBs on local hardware); interactive Web Global Search skips cross-encoder reranking (~30–100 ms locally with `bge-m3`); agent `memory_recall` applies reranking over a bounded fused candidate pool (20–30 passages) where ~2–4 s CPU latency is acceptable relative to LLM turns.
- **Background CPU restraint**: Single sequential embedder worker processing modest batches keeps local CPU inference responsive alongside active builds and tests; coalesced dirty-ID wakes avoid delta-storm DB scans.
- **Web bundle budget**: `GlobalSearchOverlay` loads lazily behind `ChunkErrorBoundary` and is listed in `web/build/startupPolicy.ts` deferred modules; `ProjectMemoryTab` lives inside the already-lazy `ProjectSettingsModal` (`ProjectDialogs`), avoiding extra startup transfer or redundant nested chunk fetches.

### Security

- **Operating context**: Subfleet is a single-owner local developer daemon; MCP and Operator routes are loopback-only, and optional `server.web` trusts its network boundary per [docs/arch.md](../../../arch.md).
- **Caller scope and project boundaries**: Server derives caller identity from verified MCP connection bindings (`ManagedPrincipal` or `boundSession`), checks managed-root lineage in `ReadIdentity`, disables `memory_*` tools for external standalone callers and for chats whose root project is excluded (`projects.memory_excluded = 1`), and enforces maximum role scope and project exclusions on every call regardless of supplied `target_id`. Root-project ownership governs the entire task tree (including delegated subagents launched into other directories), matching navigation and permanent deletion.
- **Context hygiene and outbound provider boundaries**: Provider API keys are resolved from `api_key_env` and redacted from logs, diagnostics, and HTTP/MCP responses (raw provider error bodies are bounded to 64 KiB with a truncation note). Structured Subfleet protocol fields (`orchestrator_token`, `sfo_*`, workflow/subagent tool coordinates, raw `init` payloads) and Subfleet's own `memory_*` tool-result bodies are filtered via `subfleetmcp` before indexing, reads, or external provider calls so internal noise and recursive recall copies do not pollute memory or agent context, without rewriting unrelated JSON in user prose. Excluded projects are verified before outbound HTTP dispatch and canceled on exclusion (without claiming network-level retraction of bytes already on the wire), and binary attachments plus explicit `data:...;base64,` URIs are excluded prior to indexing.

### Reliability and Observability

- **Fault tolerance**: Corrupt or missing `memory.db` opens in degraded mode without blocking daemon startup or chat execution, surfaces exact diagnostics in Settings, and recovers online via `Rebuild index` (`IndexStore.Recreate`). Startup/shutdown order in `internal/app` guarantees no duplicate-daemon DB interference and zero goroutine leaks on unwind or shutdown.
- **Observability**: Structured `slog` logging with context (constant messages, structured attributes without secrets or transcript bodies); independent per-provider runtime health (`embeddings`, `reranker`), `memory.db` degraded errors, and explicit pending-embedding counters exposed directly in Settings **Memory & Search**.

## Evolution, Compatibility, and Transition

- **Compatibility**: No backwards compatibility constraints apply (`AGENTS.md`); `projects.memory_excluded` is added cleanly via Goose migration on `subfleet.db` defaulting existing projects to `0` (included).
- **Initial transition**: On first startup after upgrade with `memory.enabled: true`, `memory.db` is created automatically after listeners bind, and startup catch-up populates existing active and archived managed history asynchronously without blocking startup or live chats.
- **Future alignment with `RM33` / `RM50`**: Keeping `projects.memory_excluded` on the existing `projects` table and `memory:` provider config in `config.yaml` preserves the clean separation between YAML daemon infrastructure configuration and SQLite per-project preferences.

## Architectural Decisions

- **DEC.01 (Separate derived `memory.db` alongside `subfleet.db`)**: Isolates background FTS5/vector writes and full rebuilds from `subfleet.db`'s single WAL writer connection and supports file-level `Recreate` recovery on corruption. *Alternative rejected*: storing FTS5 and embedding tables inside `subfleet.db`.
- **DEC.02 (Pure-Go cosine similarity over BLOB vectors in `memory.db`)**: Zero new native/CGo dependencies, exact scope/archive/exclusion pre-filtering, predictable local latency (~22–26 ms per 10k vectors). *Alternative rejected*: `sqlite-vec` or external vector database.
- **DEC.03 (Single authoritative mutable metadata in `subfleet.db`, no duplication in `memory.db`)**: `title`, `archived_at_ms`, `work_stage`, and `projects.memory_excluded` remain exclusively in `subfleet.db` and are read on query via the local WAL reader pool. *Alternative rejected*: duplicating mutable flags in `memory.db` and syncing across events.
- **DEC.04 (Durable history with indexed Global `Exact`)**: `memory_get`, `memory_scan`, `memory_sketch`, `In-Chat Find`, and `memory_sessions` read `subfleet.db` directly; sketches may also use stored vectors. Replaying all eligible transcripts for every global query is too costly. Global `Exact` uses `memory.db` for candidates, not token rankings, and compares watermarks to replace stale suffixes from durable history. Full durable fallback preserves freshness when the index is unavailable.
- **DEC.05 (`around_cursor` on `RM29` endpoints + canonical visible-item anchors + `pkg/projection/transcript` reuse)**: Reuses existing `transcript.Projector` and shared pure visibility/correlation helpers (relocated to `internal/pkg/projection/transcript`) plus `webmonitor`'s `historyPositions` / span closure so jumping to paired subagent `Tool output` or mid-delta managed rows highlights the exact rendered entry. *Alternative rejected*: blind raw minimum cursors (drift past blank/dropped prefixes or folded `PatchUpdate` rows) or duplicating delegated projection.
- **DEC.06 (Single cohesive `internal/usecase/memory` with slim `domain/memory`, stateless `infra/memoryhttp`, and mutex-serialized write fence)**: Keeps single-consumer retrieval/sketch algorithms private in `usecase/memory`, FTS5 syntax in `repository/memorydb`, pooled stateless HTTP calls in `infra/memoryhttp` (avoiding `ProviderFactory` and `ifaceguard` constructor hazards), and closes TOCTOU purge/write races with one `writeMu` + monotonic fence epoch + startup orphan reconciliation.
- **DEC.07 (Token-free `memory_*` tools with unique direct-child `sf-N` disambiguation)**: Accepts local `sf-N` when unambiguous among the caller's direct children and guides the caller to use the opaque reference from `memory_sessions` in the rare case of colliding `sf-N` across repeated delegated `init` registrations, preserving minimal agent-facing schemas.
- **DEC.08 (Coalesced dirty-ID wakes on `usecase/live` + `app`-owned startup/shutdown)**: Prevents full-DB scan storms during live streaming deltas and enforces deterministic post-bind DB open, `Serve`-scoped worker start, infallible post-publish reload handoff, and post-`daemon.Close` shutdown.
- **DEC.09 (Root-project ownership, `memory_*` result non-reindexing, and clean disabled/excluded behavior)**: A managed chat and its entire delegated subagent tree belong to the root chat's project (consistent with navigation and deletion); Subfleet's own `memory_*` tool-result bodies are replaced by compact markers in the index (preventing recursive search noise and lingering excerpts from deleted chats while keeping full UI output in `subfleet.db`); operator `In-Chat Find` (`Ctrl+F`) stays active locally even in excluded projects and when `memory.enabled: false`; `memory_*` agent tools are disabled inside excluded projects; and non-Git directory projects unlock `Project settings` directly on the `Memory` tab.

## Architecture Risks

- **RSK.01 (Large full-corpus vector scans under `All projects` scope)** — Impact: `MEDIUM`. Above ~100k chunks globally, linear float32 scans add noticeable latency. *Mitigation*: Pre-filter strictly by eligible `root_task_ids` and time/category constraints before scanning vectors and stream rows without pinning the corpus in Go heap; float16/int8 quantization remains a localized internal optimization inside `repository/memorydb` + `usecase/memory` if ever needed.
- **RSK.02 (Managed-chat delta assembly parity with frontend `taskHistory.ts`)** — Impact: `MEDIUM`. Managed chats assemble streamed `delta=1` items in `web/src/state/taskHistory.ts` while `usecase/memory` assembles them in Go. *Mitigation*: Anchor every managed chunk on `min(a.cursor)` matching `ReadTaskItemSpans` / `HistoryRow.firstDisplayCursor` and verify multi-delta and replacement-snapshot landing in end-to-end tests.
- **RSK.03 (Already-transmitted bytes before exclusion)** — Impact: `LOW` (accepted physical boundary). Canceling an active HTTP batch on `PurgeProject` prevents any subsequent dispatch, but bytes already written on the wire before exclusion cannot be recalled remotely.

## Trade-off/technical debt

- **Pros**: Zero new external dependencies or CGo; complete write isolation for live chats; single source of truth for mutable metadata, delegated projection, and Subfleet credential sanitization; seamless reuse of `RM29` pagination; zero-restart config reloads; acyclic Go import graph verified by Tarjan SCC analysis across all 132+ internal packages.
- **Cons / accepted limitations**: Exact brute-force vector scan scales linearly with chunks in the queried scope (~22–26 ms warm for 10k × 1024 float32 vectors); `memory_recall` CPU reranking adds ~2–4 s when enabled on CPU-only hardware (isolated to agent calls, never Web UI); managed delta assembly exists in Go (`usecase/memory`) alongside TypeScript (`taskHistory.ts`); permanently deleting a project removes its `projects` row including `memory_excluded` (matching `setup_script`).
- **Global `Exact` SQLite boundaries**: The `unicode61` prefilter can miss archaic Cyrillic letters (`U+1C80`–`U+1C87`) that Go folds to modern equivalents. `LIKE` can miss text after an embedded NUL. These limits apply to indexed narrowing, not direct transcript reads. See [ISS.61](../../issues/memory-exact-search-performance/solution.md).

## Assumptions

- `modernc.org/sqlite v1.62.0` compiles with `ENABLE_FTS5=1` on supported target platforms (verified on Linux/amd64 `sqlite 3.54.1`; cross-platform builds must verify FTS5 via unit/integration tests since release workflows cross-compile without running tests on target OSes).
- External OpenAI-compatible embeddings endpoints accept batch string arrays in `input` and return vectors aligned by `index` (verified live against `llama-server` Router Mode).
- Durable history retains recorded normalized content emitted by drivers, not external material never emitted by a backend, and does not scrub arbitrary human quotations written in separate conversations.

## Open Questions

No open questions.

## Standards Deviations

No deviations from project Clean Architecture, `ifaceguard`, TypeSpec/OpenAPI, or Web Workbench guidelines. Relocating pure `internal/usecase/transcript` to `internal/pkg/projection/transcript` brings an existing pure projector into compliance with the multi-consumer `internal/pkg` placement rule.

## References

- [problem.md](problem.md) - Approved problem statement.
- [terms.md](terms.md) - Approved feature glossary.
- [prd.md](prd.md) - Approved requirements (`FRQ.01`–`FRQ.09`, `NRQ.01`–`NRQ.03`).
- [scenarios.md](scenarios.md) - Approved end-to-end verification scenarios.
- [mockup.html](mockup.html) - Approved conceptual UI mockup.
- [docs/arch.md](../../../arch.md) - Subfleet system architecture.
- [docs/mcp-contract.md](../../../mcp-contract.md) - Agent-facing MCP contract rules.
- [docs/guidelines/ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) - Web Workbench controls and stream navigation rules.
- [docs/guidelines/ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md) - Web Workbench timing, icons, and metadata rules.
- [docs/specs/features/web-workbench-stream-scrollbar/solution.md](../web-workbench-stream-scrollbar/solution.md) - `RM29` ordinal seek and virtualization mechanics.
