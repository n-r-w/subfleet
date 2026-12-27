# Idea: Verbatim Session Memory and History Search

## Definitions

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

## Context and Problem

See [problem.md](problem.md) and [docs/roadmap.md](../../../roadmap.md#items) (`RM49`). Managed chats and delegated subagents lose prior rationale across sessions, lose verbatim details after context compaction (`RM42`), and cannot inspect task-tree or long-session history on demand; operators in Web Workbench cannot search transcripts across active chats, archives, subagents, or unloaded paginated pages (`RM29`).

## Goal

Provide verbatim, pull-on-demand session memory for managed agents and fast full-history search for Web Workbench operators over all recorded managed chats and delegated subagents (including archived work), working out of the box with local lexical search and upgrading seamlessly with optional external semantic embedding and reranking providers.

## Affected Scenarios

- Starting a new managed chat in a repository and recalling prior decisions, failed experiments, or archived findings from the same workspace history (including linked Git worktrees) or across workspaces.
- Recovering exact pre-compaction errors, commands, or reasoning from the caller's own conversation after manual (`RM42`) or automatic context compaction without knowing an internal chat identifier.
- Inspecting intermediate investigation steps inside a child subagent from the orchestrator, or allowing a permitted subagent to inspect the shared task tree or workspace history.
- Orienting inside a long past conversation or autonomous subagent session without reading the entire transcript.
- Searching across active chats, archived chats, and subagent sessions in Web Workbench (including mixed Russian/English queries and exact literal matches), jumping straight to the matching entry, and copying compact references.
- Searching across the complete history of an open chat or subagent session in Web Workbench, including unloaded paginated windows.
- Monitoring retrieval status and provider diagnostics, rebuilding the derived search index, excluding sensitive projects from memory, and permanently deleting unwanted chats from both history and memory.

## Scope and Non-Scope

### In Scope

- Verbatim indexing and retrieval of all managed chats and all delegated subagent sessions spawned under them, across active and archived states.
- Derived, rebuildable search index isolated from durable conversation state, with immediate lexical availability and asynchronous background semantic embedding when configured.
- Independent optional external HTTP embeddings and reranking providers (supporting local servers and remote APIs) with automatic fallback to built-in lexical search and full operator-visible diagnostics.
- Five pull-only MCP tools (`memory_recall`, `memory_get`, `memory_scan`, `memory_sessions`, `memory_sketch`) with caller-scoped server-side identity resolution and per-role subagent access policy.
- Web Workbench global history search overlay (`TopBar` button and `Ctrl+K` / `Cmd+K`), full-history in-conversation search (`TaskHeader` / `SessionHeader` button and `Ctrl+F` / `Cmd+F`), Settings **Memory & Search** diagnostics and index rebuild controls, and per-project exclusion in `ProjectSettingsModal`, as specified in [mockup.html](mockup.html).
- Alignment with `Archive` (kept searchable) and `Delete permanently` (purged from both durable history and memory).

### Out of Scope

- External standalone CLI sessions launched outside Web Workbench.
- Proactive automatic memory injection into every model turn or mutable LLM-summarized knowledge graphs that overwrite original turns.
- Cloud dataset publishing, multi-user sharing, or third-party secret-scrubbing export pipelines.
- Redefining `Archive`, introducing a hidden soft-delete state for `Delete permanently`, or editing `config.yaml` from Web Workbench (`RM33`).
- Direct "Insert into chat" composer mutation from search hits (search uses `Copy`, matching File Viewer).
- Indexing binary attachment contents (such as pasted images or inline base64 data).

## Requirements

### Functional Requirements

- [X] **FRQ.01 (Managed-only verbatim indexing and lifecycle alignment):** Session memory indexes recorded conversation history (user inputs, assistant replies, reasoning, tool invocations, tool outputs, and outcomes) for all managed chats and all delegated subagent sessions launched under them, excluding external standalone sessions. Each chat and its delegated subagent tree belong to the root chat's canonical project (matching navigation and permanent deletion). Archived conversations (manual or auto-archived via `RM32`) remain indexed and searchable. Permanently deleting a chat, deleting a project's chats, or emptying the archive purges the corresponding entries from session memory. Conversations belonging to an excluded project are neither indexed nor returned in search or recall. Bodies of Subfleet's own `memory_*` tool results are replaced by compact call markers in the index (avoiding recursive recall noise while keeping full durable output in chat history for UI reading).
- [X] **FRQ.02 (Non-blocking incremental indexing and derived rebuildability):** Settled turns of managed chats and delegated subagents enter the lexical index automatically without blocking active chat streaming or turn settlement. When an embeddings provider is configured, semantic vectors are computed asynchronously in the background for conversation prose (`user`, `assistant`, `thinking`, `outcome`) prioritizing newest conversations first and reusing stored vectors for identical passage hashes, bound to the configured embedding model identity; `tool_call` and `tool_output` remain indexed verbatim in full-text search (and accessible via `Exact`, `memory_scan`, and `memory_get`). Changing the embedding model invalidates vectors from the previous model and recomputes them in the background from durable conversation history without mixing incompatible vectors. The entire memory index is strictly derived and can be rebuilt from durable history on demand without modifying or losing chat records.
- [X] **FRQ.03 (Independent optional semantic and reranking providers with graceful fallback):** Lexical search works out of the box with zero external services configured. Operators can configure an embeddings provider and a reranker provider independently (supporting both local servers and remote APIs, including optional query and document prefix strings when required by a model). If a configured provider is unavailable or errors, retrieval degrades cleanly to the available stages (down to lexical search) without interrupting active chats or failing recall calls, while preserving full original error diagnostics for logs and Settings.
- [X] **FRQ.04 (Hybrid ranking, content-category balance, and latency separation):** When semantic embeddings are available and the requested content filter includes conversation prose, retrieval combines lexical and semantic signals so both exact technical terms and cross-lingual Russian/English paraphrases rank accurately without stopword or single-token lexical noise demoting strong semantic matches; requests restricted exclusively to `tool_call` or `tool_output` run fast full-text retrieval directly without query embedding calls. When content category is unfiltered, candidate selection balances representation across content categories (conversation text, reasoning, tool invocation, tool output) so lengthy tool outputs do not crowd out prose decisions. When a reranker is configured, agent recall (`memory_recall`) reranks the fused candidate pool by default, whereas interactive Web Workbench global search uses fast hybrid retrieval (or exact literal matching when `Exact` is selected) without blocking on cross-encoder reranking.
- [X] **FRQ.05 (Agent pull-only memory tools and caller-scoped addressing):** Permitted agents receive five pull-only MCP tools with zero unsolicited per-turn injection and zero internal Subfleet identifiers or connection-mode jargon. The server resolves the caller's conversation, task tree, and workspace history (including linked Git worktrees of the same repository) from the bound connection:
  - `memory_recall`: searches recorded history with relative `scope` (`workspace` default, `current` task tree including pre-compaction turns and child subagents, `all`), optional filters (`block_type`, source/subagent role, `since`/`until`, `limit`), and a compact `oneline` listing mode. Returns provenance, exchange context, and drill-down references.
  - `memory_get`: reads a bounded range of turns (`from`/`to`, or latest turns via `tail`) under a character budget with a continuation cursor and optional content-category filter. `target_id` is optional: omitting it reads the caller's own conversation (supporting post-compaction self-recall without knowing a chat identifier); otherwise it accepts an opaque reference returned by `memory_recall` or `memory_sessions`, or a local `session_id` (`sf-N`) of a child subagent owned by the caller. Main-chat reads include markers with references for delegated subagent runs.
  - `memory_scan`: performs exact literal substring lookup (intentionally not regex) across a single conversation with chunk stitching, returning chronological hits with surrounding context and `memory_get` ranges, using the same `target_id` addressing rules as `memory_get`.
  - `memory_sessions`: lists past conversations without a search query (`scope`, date filters, `include_archived` defaulting to `true`, pagination), returning opaque references, timestamps, opening prompt, work stage and archive status, turn count, and child subagent summaries.
  - `memory_sketch`: returns a fixed-budget chronological overview of a long conversation or autonomous subagent session in a single call. When semantic embeddings are available for the session, it selects distinctive passages across the stored vectors (preserving start and conclusion while collapsing repetitive loops, with zero external inference calls at query time); in lexical-only mode, it degrades to a structural turn-outline overview within the same budget.
- [X] **FRQ.06 (Role-based access policy for agents):** When session memory is enabled, managed main chats receive access to all five `memory_*` tools by default (up to `all` scope, defaulting queries to `workspace`), except chats whose root project is excluded from session memory (`memory_*` tools are omitted and unavailable in excluded projects). Delegated subagents under managed roots default to `none` (no `memory_*` tools advertised or permitted) and can be granted an explicit maximum scope (`none`, `current`, `workspace`, or `all`) per subagent role in configuration. External standalone sessions and subagents spawned under them receive no `memory_*` tools. Every tool call enforces the caller's maximum permitted scope and excludes conversations from excluded projects, regardless of supplied references or `target_id` values. Unique direct-child local IDs (`sf-N`) are accepted; on rare multi-registration collisions, the server guides the caller to use the opaque reference from `memory_sessions`.
- [X] **FRQ.07 (Web Workbench global history search and transcript jump):** Web Workbench exposes a global history search overlay opened from a `26×26px` ghost `Search` button beside `Workspace board` in `TopBar` and via `Ctrl+K` / `Cmd+K`, dismissed via `Escape` or `×` with keyboard focus contained while open and restored on dismissal (see [mockup.html](mockup.html)). The overlay supports scope selection (`Current chat`, `Current project`, `All projects`), `Archived` and `Subagents` toggles, content category and time filters, and an `Exact` literal search toggle (switching from default fast hybrid or full-text search to exact substring matching). The overlay starts querying once at least 3 characters are entered (communicating the threshold clearly when empty or below 3 characters). While a search request is in progress beyond a brief delay, the overlay displays a flicker-free loading indicator without layout shift (showing an explicit searching state when no results are displayed yet and keeping prior results visible while refining). Each result displays provenance (conversation identity, subagent role when applicable, content category distinguishing tool calls from tool outputs, compact turn reference, and timestamp with full-precision tooltip), truthfully highlighted matching text (distinguishing semantic-only matches without fabricating literal highlights), and a `Copy` reference action that preserves the visible timestamp (revealed on hover or focus on desktop, visible inline on touch). Selecting a result closes the overlay, opens the target chat or Subagent Detail (including archived items), jumps directly to the matching entry across paginated history (`RM29`), and applies a temporary visual highlight to the landed entry.
- [X] **FRQ.08 (Web Workbench full-history in-conversation search):** Main Chat (`TaskHeader`) and Subagent Detail (`SessionHeader`) expose a `26×26px` ghost `Find in conversation` button in the header context tool group (plus `Ctrl+F` / `Cmd+F` whenever a chat or subagent view is open and no modal overlay is active; pressing `Ctrl+F` / `Cmd+F` again while the find bar is already open falls through to native browser find) that opens a compact non-modal floating find bar anchored inside the scroll viewport without shifting header layout (see [mockup.html](mockup.html)). The find bar operates directly over local durable conversation history (remaining available inside excluded projects and when `memory.enabled: false`), focuses its query field on entry, starts searching once at least 3 characters are entered (showing clear minimum-length guidance in its counter slot and a delayed loading spinner in its leading icon slot), searches the complete recorded history of the open conversation (including unloaded paginated pages and pre-compaction turns), derives counts and highlights truthfully from the current query (`0 / 0` clears stale highlights), steps between matches via `‹` / `›` and `Enter` / `Shift+Enter`, jumps to unloaded pages automatically while keeping standard floating stream navigation (`↑` / `↓`) clear of the find bar, and highlights the active match.
- [X] **FRQ.09 (Operator status, index rebuild, and per-project exclusion):** The `TopBar` Settings popover adds a **Memory & Search** section distinguishing active interactive search mode (`Full-text` or `Hybrid`) from optional agent-recall reranker status, displaying configured model names when present, explicit indexing progress (indexed items and pending embeddings), independent original per-provider failure diagnostics when a provider fails, and a `Rebuild index` action with anchored confirmation that fits within compact viewports (see [mockup.html](mockup.html)). When `memory.enabled: false`, `TopBar` hides the global Search button (`Ctrl+K`) and Settings / Project Memory display `Disabled in config`. `ProjectSettingsModal` adds a **Memory** tab letting operators toggle whether a project is included in session memory (available for both Git repositories and non-Git directory projects; non-Git projects open directly to `Memory` without Git-only `Worktrees` / `Setup script` tabs); excluding a project confirms purging its existing indexed entries and stopping future indexing and external provider transmission, while re-including it discloses external provider processing when configured and shows queued background indexing progress.

### Non-Functional Requirements

- [X] **NRQ.01 (Live chat isolation and startup transfer budget):** Indexing, background embedding, and manual index rebuilds must not noticeably stall live chat streaming, message submission, or MCP tool commits. New Web Workbench search overlay and settings views must respect the startup bundle budget and lazy-loading boundaries (`ChunkErrorBoundary`).
- [X] **NRQ.02 (Data hygiene and contract separation):** Inline base64 payloads, structured JSON binary/image payloads (`{"type":"image"|"audio"|"base64","data":"..."}`), binary image attachments, and internal Subfleet protocol fields (`orchestrator_token`, workflow coordinates, raw `init` payloads) are excluded from indexed text and outbound provider payloads while durable records stay intact. Conversations from excluded projects are never sent to external embedding or reranking endpoints. Agent-facing MCP tool schemas, descriptions, and errors follow minimal sufficiency ([docs/mcp-contract.md](../../../mcp-contract.md)) without internal Subfleet jargon or storage diagnostics, while logs and Web Workbench Settings preserve complete original errors.
- [X] **NRQ.03 (UI guidelines compliance and visual parity):** All new Web Workbench surfaces follow [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) and [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md), support dark and light themes across desktop (`>=920px`) and narrow (`<920px`) viewports, maintain spatial stability and keyboard accessibility, and match the approved [mockup.html](mockup.html).

## Justification of Requirements

- `FRQ.01` and `FRQ.02` close `PRM.01` (`PRB.01`, `PRB.02`) and `PRM.02` (`PRB.07`) by ensuring complete, non-blocking, lifecycle-accurate verbatim history coverage across active and archived managed work.
- `FRQ.03` and `FRQ.04` close cross-lingual Russian/English retrieval quality and tool-output noise issues across both `PRM.01` (`PRB.01`) and `PRM.02` (`PRB.05`, `PRB.07`), while keeping zero-dependency local operation reliable.
- `FRQ.05` and `FRQ.06` directly eliminate `PRM.01` (`PRB.01`–`PRB.04`) with caller-scoped pull-only tools that require no internal Subfleet IDs and protect narrow subagent roles from unsolicited context noise.
- `FRQ.07`, `FRQ.08`, and `FRQ.09` directly eliminate `PRM.02` (`PRB.05`–`PRB.07`) inside Web Workbench's existing chrome without duplicating `config.yaml` project registries or introducing soft-delete ambiguity.
- `NRQ.01`–`NRQ.03` protect live daemon responsiveness, privacy boundaries, MCP minimal sufficiency, and Web Workbench visual/performance standards.

## Critical Scenarios

See [scenarios.md](scenarios.md).

## Open Questions

No open questions.

## Technical Supplement

None. Architecture, storage layout, HTTP provider adapters, and TypeSpec/Operator API contracts will be specified in `architecture.md` and `solution.md` after requirements approval.

## References

- [problem.md](problem.md) - Approved problem statement.
- [terms.md](terms.md) - Approved domain glossary.
- [proposal.md](proposal.md) - Initial proposal and local CPU benchmark summary.
- [mockup.html](mockup.html) - Interactive conceptual UI mockup (dark and light themes, desktop and narrow viewports).
- [docs/mcp-contract.md](../../../mcp-contract.md) - Agent-facing MCP contract rules.
- [docs/guidelines/ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) - Web Workbench controls, headers, and navigation rules.
- [docs/guidelines/ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md) - Web Workbench timing, icons, and metadata rules.
- [docs/specs/features/web-workbench-stream-scrollbar/prd.md](../web-workbench-stream-scrollbar/prd.md) - `RM29` history-wide stream navigation.
- [docs/specs/features/web-workbench-manual-compaction/problem.md](../web-workbench-manual-compaction/problem.md) - `RM42` manual context compaction.
- [docs/specs/features/web-workbench-chat-archive-delete/problem.md](../web-workbench-chat-archive-delete/problem.md) - Chat `Archive` and `Delete permanently` lifecycle.
