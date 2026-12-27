# Test scenarios for Verbatim Session Memory and History Search

Source documents: [prd.md](prd.md), [problem.md](problem.md), [terms.md](terms.md), and [mockup.html](mockup.html).

## FRQ.01: Managed-only indexing, archive retention, permanent deletion, and project exclusion

Session memory covers only managed chats and their delegated subagents, retains archived history, purges permanently deleted conversations, and omits excluded projects.

### Scenario

**Actor:** Subfleet daemon

**Pre-conditions:**
- WHILE session memory is enabled with at least one included project and one excluded project
- WHILE managed chats (active and archived), delegated subagent sessions, and an external standalone session exist

**Triggers:**
- WHEN turns settle in managed chats, delegated subagents, excluded-project chats, or external standalone sessions
- WHEN an operator archives a managed chat (manually or via auto-archive)
- WHEN an operator permanently deletes a single chat, deletes a project's chats, or empties the archive

**Shall:**
- THE daemon SHALL index settled content (prompts, assistant replies, reasoning, tool invocations, tool outputs, and outcomes) for active and archived managed chats and all delegated subagents launched under them.
- THE daemon SHALL NOT index or return external standalone sessions or conversations belonging to an excluded project.
- THE daemon SHALL keep archived managed chats and their subagents searchable in both Web Workbench search and agent recall.
- THE daemon SHALL remove permanently deleted conversations and their child subagents from search results and agent recall immediately after permanent deletion completes.

### How to test
- Create and settle a managed chat with a delegated subagent in an included project, a managed chat in an excluded project, and an external standalone session with distinct markers.
- Query Web Workbench global search and agent `memory_recall` (`scope: "all"`) for each marker and verify only the included managed chat and its subagent appear.
- Archive the included managed chat and repeat search and recall; verify both the chat and its subagent remain findable.
- Permanently delete the archived chat (and repeat for empty-archive and project-chat deletion) and verify its markers disappear from search, recall, and `memory_get`.

### Examples
- Input: Markers `M_MANAGED`, `M_SUBAGENT`, `M_EXTERNAL`, `M_EXCLUDED` settled across the four sources; `M_MANAGED` archived, then permanently deleted.
- Expected: Before deletion, `M_MANAGED` and `M_SUBAGENT` are returned (even while archived), while `M_EXTERNAL` and `M_EXCLUDED` return zero hits; after permanent deletion, `M_MANAGED` and `M_SUBAGENT` also return zero hits.

## FRQ.02: Incremental indexing, embedding model switch, and derived rebuild

Settled turns enter lexical search promptly, embedding updates run asynchronously bound to the configured model identity, and full index rebuilds recover derived state without altering saved chats.

### Scenario

**Actor:** Subfleet daemon

**Pre-conditions:**
- WHILE session memory is enabled with an embeddings provider configured for model A
- WHILE existing managed history is indexed and searchable

**Triggers:**
- WHEN a new turn settles in a managed chat or delegated subagent
- WHEN configuration reloads with a different embedding model B
- WHEN an operator triggers a manual index rebuild

**Shall:**
- THE daemon SHALL make the newly settled turn lexically searchable automatically without delaying turn settlement, compute its semantic embeddings asynchronously in the background, and resume any unfinished lexical or embedding backlog automatically after daemon restart.
- THE daemon SHALL invalidate vectors produced by model A upon switching to model B, avoid mixing vectors across models during queries, and recompute embeddings for model B in the background from durable history.
- THE daemon SHALL rebuild the complete derived search index on demand from durable history without modifying or losing any saved chat or subagent records.

### How to test
- Settle a turn containing a unique literal token while an embeddings stub delays responses; verify lexical search finds the token immediately before the embedding finishes, and semantic search finds a paraphrase once background embedding completes.
- Reload configuration switching the embedding model identifier; verify previous-model vectors are no longer used, pending embedding count reflects re-embedding progress, and semantic queries work against the new model after background catch-up.
- Trigger `Rebuild index` via the Operator API or Web Workbench Settings; verify progress transitions to completion, full history remains searchable, and durable conversation transcripts remain unchanged.

### Examples
- Input: Model changed from `embed-model-a` to `embed-model-b` after 10 settled turns; manual rebuild invoked after deleting or resetting the derived index.
- Expected: Queries never mix `embed-model-a` and `embed-model-b` vectors; rebuild restores all 10 turns with matching durable transcript counts.

## FRQ.03: Out-of-the-box lexical search and independent provider fallback with diagnostics

Search and recall work without external providers and degrade cleanly per provider while exposing complete original error diagnostics to the operator.

### Scenario

**Actor:** Subfleet daemon

**Pre-conditions:**
- WHILE session memory is enabled with zero external providers, with only an embeddings provider, or with both embeddings and reranker providers configured

**Triggers:**
- WHEN an operator or agent issues a search or recall query with no external providers configured
- WHEN the configured embeddings endpoint is unreachable or returns an HTTP error
- WHEN the configured reranker endpoint fails while the embeddings provider remains healthy

**Shall:**
- THE daemon SHALL serve lexical search and agent memory tools out of the box when no external providers are configured.
- THE daemon SHALL send configured optional query or document prefix strings when calling an embeddings provider that requires them.
- THE daemon SHALL degrade cleanly to lexical search when embeddings fail, and to hybrid retrieval without reranking when only the reranker fails, without failing recall calls or interrupting active chats.
- THE daemon SHALL record and expose the full original provider error independently per failing provider in logs and Settings diagnostics.

### How to test
- Start the daemon with no external providers configured and run global search, in-chat find, and all five agent memory tools; verify full operation in lexical mode.
- Point embeddings to an unreachable local port (or erroring stub) while keeping the reranker healthy; verify search and `memory_recall` still return lexical hits and Settings displays the exact original connection or HTTP error under embeddings while showing reranker status independently.
- Restore embeddings and make the reranker endpoint fail; verify `memory_recall` succeeds with hybrid results and Settings reports the reranker failure separately.

### Examples
- Input: Embeddings configured at an unbound loopback port (`connection refused`); query `"memory.db"` via global search and `memory_recall`.
- Expected: Both return lexical hits; Settings shows `Full-text fallback`, embeddings unavailable with the original `connection refused` error text, and no active chat disruption.

## FRQ.04: Hybrid RU/EN ranking, content-category balance, and interactive vs. agent reranking

Hybrid retrieval ranks mixed Russian/English queries accurately without lexical stopword noise or tool-output flooding, while keeping Web Workbench search fast by reserving cross-encoder reranking for agent recall.

### Scenario

**Actor:** Subfleet daemon

**Pre-conditions:**
- WHILE managed history contains Russian and English conversation turns alongside long tool outputs
- WHILE both an embeddings provider and a reranker provider are configured and healthy

**Triggers:**
- WHEN a user or agent submits a mixed Russian/English semantic query with no content-category filter
- WHEN an operator submits an interactive Web Workbench global search query
- WHEN an agent invokes `memory_recall`

**Shall:**
- THE daemon SHALL combine lexical and semantic ranking so strong cross-lingual semantic matches are not demoted by stopword or single-token lexical matches.
- THE daemon SHALL default omitted category filters to conversation messages and balance candidate selection across content categories when a search mixes conversation messages with auxiliary categories (`thinking`, `tool_call`, `tool_output`) so lengthy tool outputs or reasoning noise do not crowd out conversation hits.
- THE daemon SHALL apply configured cross-encoder reranking by default on agent `memory_recall` and SHALL NOT call the reranker on interactive Web Workbench global search.

### How to test
- Seed history with English prose decisions, Russian discussions, and verbose multi-kilobyte tool outputs containing overlapping common words; stub embeddings and reranker endpoints to record request counts.
- Run a Russian query targeting an English prose decision via `memory_recall` with both default categories and explicit `["conversation", "tool_output"]`; verify the prose hit ranks ahead of noisy tool outputs and the reranker stub received the call.
- Run the same query via Web Workbench global search (default messages-only, mixed `conversation` + `tool_output`, and `Exact` mode); verify the relevant hit is returned quickly and the reranker stub received zero calls.

### Examples
- Input: Corpus with an English architectural decision on context compaction and 20 lengthy tool outputs mentioning common Russian/English words; query `"как работает сжатие контекста перед очередью"`.
- Expected: `memory_recall` invokes the reranker and places the compaction decision in top results; Web Workbench global search calls embeddings (0 reranker calls) and ranks the decision in the top results; toggling `Exact` skips both embeddings and reranker.

## FRQ.05.1: Agent cross-session workspace recall and subagent tree inspection

Permitted agents recall prior workspace history across linked Git worktrees and inspect child subagent activity without knowing internal chat identifiers.

### Scenario

**Actor:** Subfleet MCP server

**Pre-conditions:**
- WHILE a managed main chat is running inside a repository checkout or one of its linked Git worktrees
- WHILE prior active and archived managed chats exist for the same repository (including another linked worktree) and for a different repository
- WHILE the current chat has completed at least one delegated child subagent

**Triggers:**
- WHEN the agent calls `memory_recall` with default scope (`workspace`), `scope: "current"`, or `scope: "all"`
- WHEN the agent calls `memory_sessions` without a search query
- WHEN the agent calls `memory_get` or `memory_scan` with an opaque reference from `memory_recall`/`memory_sessions` or with a child subagent's local `session_id`

**Shall:**
- THE server SHALL resolve caller identity, task tree, and workspace history (grouping main checkout and linked Git worktrees of the same repository) strictly from the bound connection without requiring internal chat identifiers.
- THE server SHALL return hits and session listings matching the requested `scope` and optional filters (`block_types` defaulting to `["conversation"]`, `subagent`, inclusive `since`/`until` (`YYYY-MM-DD` in UTC or RFC 3339), `include_archived`) together with provenance and drill-down references.
- THE server SHALL allow reading or scanning a referenced conversation or an owned child subagent by its local `session_id`, and include subagent run markers with references when reading a main chat.

### How to test
- Settle history in worktree A, an archived chat in the main checkout of the same repo, a chat in repo B, and a delegated `investigator` subagent under the active chat in worktree B.
- Call `memory_recall` with default `workspace` scope from worktree B; verify hits from worktree A and the archived main-checkout chat appear while repo B does not.
- Call `memory_sessions` with default filters; verify active and archived chats of the workspace appear newest first with opaque references and last-activity times.
- Call `memory_get` on the child subagent using its local `session_id` (`sf-N`) and on the archived chat using its opaque reference; verify bounded turns, continuation cursor, and subagent markers in main-chat reads.

### Examples
- Input: `memory_recall(query="FTS5 probe")` from a chat in linked worktree B; `memory_get(target_id="sf-1", tail=5)`.
- Expected: `memory_recall` returns workspace hits with opaque references (excluding repo B); `memory_get` returns the latest 5 turns of child `sf-1` within the character budget.

## FRQ.05.2: Post-compaction self-recall, exact substring scan, and long-session overview

An agent recovers verbatim pre-compaction turns from its own conversation without knowing an ID, finds exact literal substrings across chunk boundaries, and orients inside long sessions in one call.

### Scenario

**Actor:** Subfleet MCP server

**Pre-conditions:**
- WHILE a managed chat has undergone manual (`RM42`) or automatic context compaction after earlier turns containing exact diagnostic strings
- WHILE a long conversation or subagent session with repetitive tool loops exists (tested both with stored embeddings and in lexical-only mode)

**Triggers:**
- WHEN the agent invokes `memory_get` or `memory_scan` omitting `target_id`
- WHEN the agent invokes `memory_scan` with a literal substring containing regex metacharacters or spanning a chunk boundary
- WHEN the agent invokes `memory_sketch` on the long conversation

**Shall:**
- THE server SHALL resolve omitted `target_id` to the caller's own complete recorded conversation, including pre-compaction turns.
- THE server SHALL match `memory_scan` queries as exact literal substrings (never interpreting regex operators) across stitched chunk boundaries and return chronological hits with snippets and turn numbers for `memory_get`.
- THE server SHALL return a bounded chronological overview from `memory_sketch` preserving opening and closing context while collapsing repetitive loops, using stored session vectors with zero query-time external inference calls when vectors exist and degrading to a structural turn outline in lexical-only mode.

### How to test
- Record turns containing a literal regex-like string (`err[42]: foo.*bar`) split across a long message, compact the managed chat, and call `memory_scan(query="err[42]: foo.*bar")` and `memory_get(from=1, to=3)` with `target_id` omitted.
- Verify pre-compaction turns and the exact literal hit with its turn number for `memory_get` are returned.
- Call `memory_sketch` on a 40-turn session with repeated retry loops while monitoring outbound HTTP requests to the embeddings stub; verify zero embedding requests occur during `memory_sketch`, opening and conclusion are preserved within budget, and repeat in lexical-only mode to confirm structural fallback.

### Examples
- Input: `memory_scan(query="err[42]: foo.*bar")` (no `target_id`); `memory_sketch(target_id="<opaque-ref>")`.
- Expected: `memory_scan` matches the literal string (ignoring regex semantics) and reports the matching turn number; `memory_sketch` returns a single bounded chronological overview with 0 external HTTP calls.

## FRQ.06: Role-based agent access policy and scope enforcement

Main chats receive memory tools by default, delegated subagents are denied by default unless granted a scope per role, and every call enforces maximum scope and project exclusions regardless of supplied references.

### Scenario

**Actor:** Subfleet MCP server

**Pre-conditions:**
- WHILE session memory is enabled
- WHILE a managed main chat launches three delegated subagents: role A with default policy (`none`), role B granted `current`, and role C granted `workspace`
- WHILE conversations exist in the current task tree, in another chat of the same workspace, in another workspace, and in an excluded project

**Triggers:**
- WHEN each agent lists tools (`tools/list`)
- WHEN each agent invokes any `memory_*` tool requesting a scope wider than its granted maximum or passing a reference (`target_id`) pointing outside its allowed scope or into an excluded project

**Shall:**
- THE server SHALL expose all five `memory_*` tools to the managed main chat and omit all `memory_*` tools from role A's `tools/list` while rejecting direct calls from role A.
- THE server SHALL restrict role B to the current task tree and role C to the current workspace, refusing or clamping broader scope requests and rejecting out-of-scope or excluded-project references regardless of how the reference was obtained.

### How to test
- Inspect `tools/list` for the main chat and for roles A (`none`), B (`current`), and C (`workspace`).
- Attempt direct `memory_recall` from role A and verify rejection.
- Obtain a valid opaque reference from another workspace chat and from an excluded project (prior to exclusion), then pass those references to `memory_get`, `memory_scan`, and `memory_sketch` from roles B and C and the main chat; verify out-of-scope and excluded-project reads are denied.

### Examples
- Input: Role B (`current`) calls `memory_recall(scope="workspace")` and `memory_get(target_id="<other-chat-ref>")`; main chat calls `memory_get(target_id="<excluded-project-ref>")`.
- Expected: Role A sees 0 `memory_*` tools; role B cannot read outside its task tree; main chat cannot read the excluded project's conversation.

## FRQ.07: Web Workbench global history search, copy, and cross-page transcript jump

Operators search across active chats, archives, and subagents from a keyboard-accessible overlay, copy compact citations without losing timestamps, and jump straight to the matching entry across paginated history.

### Scenario

**Actor:** Web Workbench and Operator API

**Pre-conditions:**
- WHILE Web Workbench is open with managed chats across multiple projects, archived chats, delegated subagents, and multi-page transcripts (`RM29`)

**Triggers:**
- WHEN the operator opens global search via the `TopBar` Search button, `Ctrl+K` / `Cmd+K`, or **Search history** in a project menu
- WHEN the operator edits the query, toggles scope (`Current chat` / `All projects` / `Project`), switches target project in the contextual project picker, or adjusts content category chips (`Messages`, `Thinking`, `Tool calls`, `Tool output`), `Archived`, `Subagents`, time range (`Any time`, `Last 24h`, `Last 7d`, `Last 30d`), or `Exact`
- WHEN the operator copies a result reference or selects a result (active chat, archived chat, or child subagent)
- WHEN the operator triggers `Search all projects` from an empty project-scoped state or dismisses the overlay with `Escape` or `×`

**Shall:**
- THE UI SHALL focus and select the query input on open, trap `Tab` focus inside the modal while open, and restore focus to the invoker upon `Escape` or `×`.
- THE UI SHALL display each hit with the provenance, timestamp, and truthful highlight rules specified in [PRD FRQ.07](prd.md) (prominent leading project badge in `All projects` scope, subagent role when applicable, archived status, non-default content category tags with clarifying tooltips, timestamp with full-precision tooltip, and semantic-only badges without fabricating literal highlights).
- THE UI SHALL provide a `Copy` reference action that preserves the visible timestamp (hover/focus-revealed on desktop, inline on touch).
- THE UI SHALL widen only scope (never rewriting the user's query) on `Search all projects` and omit that button when already at `All projects`.
- THE UI SHALL close the overlay on hit selection, navigate to the exact target conversation or Subagent Detail (including archived conversations and unloaded history pages), and apply a temporary visual highlight to the landed entry.

### How to test
- Open global search via both the `TopBar` button and `Ctrl+K`; verify immediate input focus, modal `Tab` containment, absence of `Rerank`/`Esc`/shortcut-hint clutter, and focus restoration on `Escape`.
- Search a query returning active, archived, and subagent `Tool output` hits; verify hover/focus `Copy` leaves the date visible and copies the reference, and verify touch (`hover: none`) renders `Copy` inline.
- Enter a zero-match query in `Project` with default `Messages`, click `Search all content` and `Search all projects`, and verify the query text is unchanged while both widening actions disappear once all categories and `All projects` are active.
- Open **Search history** from a project menu with no active chats (only archived history) and switch to another project via the inline project picker; verify excluded projects omit **Search history** and do not appear in the picker.
- Select an archived hit, a child subagent `Tool output` hit, and a hit from an unloaded earlier page of a long chat; verify each lands on the exact transcript entry (with `←` Back on archived/subagent views) with temporary highlight.

### Examples
- Input: Query `"memory.db"` in `Current project`; select child `investigator` `Tool output` hit at Turn 6.
- Expected: Overlay closes, Subagent Detail opens showing `SessionHeader` (`←` Back, `investigator` role, parent chip), and Turn 6's tool output block is highlighted.

## FRQ.07.1: Copy a reference for an agent

### Scenario

**Actor:** Web Workbench operator

**Pre-conditions:**
- WHILE session memory is enabled and a managed chat and its subagent belong to an included project

**Triggers:**
- WHEN the operator chooses **Copy reference** in the sidebar menu, Subagent Detail header, or a global Search result
- WHEN the project's exclusion setting changes while Subagent Detail is open

**Shall:**
- THE Workbench SHALL copy the selected conversation's `mref_…` reference, including the citation and snippet for a Search hit.
- THE Workbench SHALL omit the control for excluded projects, disabled memory, and external standalone conversations, and update the open header without reloading the transcript on a policy change.

### How to test
- Copy the main chat's reference from both sidebar menu triggers and the subagent's reference beside **Find in conversation**. Paste each into an agent prompt or use it as `target_id` in `memory_get` or `memory_sketch` from an authorized agent.
- Copy a global Search result. Verify the citation starts with the same reference for that conversation and still includes the excerpt.
- Exclude and re-include the project while a subagent transcript is open and idle. Verify the control disappears and returns without moving the reader's position. Confirm the actions are absent with memory disabled and in an external standalone conversation.

## FRQ.08: Web Workbench full-history in-conversation find

Operators search the complete recorded history of an open chat or subagent session from a floating viewport bar without shifting header layout or breaking native browser find.

### Scenario

**Actor:** Web Workbench and Operator API

**Pre-conditions:**
- WHILE a Main Chat (`TaskHeader`) or Subagent Detail (`SessionHeader`) with multi-page and pre-compaction history is open

**Triggers:**
- WHEN the operator clicks the header `Find in conversation` button or presses `Ctrl+F` / `Cmd+F` while no modal overlay is active
- WHEN the operator presses `Ctrl+F` / `Cmd+F` a second time while the find bar is already open, or while a modal overlay is open
- WHEN the operator types a query, steps through matches via `‹` / `›` or `Enter` / `Shift+Enter`, or changes to a query with zero matches

**Shall:**
- THE UI SHALL open a non-modal floating find bar inside the stream viewport without shifting header height or button positions, and focus its query input.
- THE UI SHALL allow a second `Ctrl+F` / `Cmd+F` while the find bar is open (and any `Ctrl+F` / `Cmd+F` while a modal overlay is open) to fall through to native browser find.
- THE UI SHALL search the complete recorded conversation history (including unloaded paginated windows and pre-compaction turns), display truthful `N / M` counts, clear all highlights when `0 / 0`, jump automatically to unloaded pages when stepping, and keep floating `↑` / `↓` stream navigation controls accessible and clear of the find bar when detached.

### How to test
- Open a 48-turn compacted chat at the live tail, press `Ctrl+F`, confirm header geometry does not shift and the find input has focus, and press `Ctrl+F` again to confirm the event is not intercepted.
- Enter a term occurring in turns 4 (pre-compaction, unloaded), 31, and 47; step backward via `Shift+Enter` and `‹` from `3 / 3` to `1 / 3`; verify turn 4 loads automatically with highlight and floating `↑` / `↓` buttons appear without overlapping the find bar or banner.
- Change the query to a nonexistent string; verify `0 / 0` displays and zero yellow match highlights remain.
- Repeat opening Find from Subagent Detail (`SessionHeader`).

### Examples
- Input: Query `"compaction"` in a 48-turn chat; `Shift+Enter` twice; then query `"nonexistent_symbol"`.
- Expected: Steps `3 / 3` -> `2 / 3` -> `1 / 3` (loads pre-compaction turn 4 with floating `↑` / `↓`); changing to `"nonexistent_symbol"` shows `0 / 0` with 0 highlighted spans.

## FRQ.09: Settings diagnostics, confirmed index rebuild, and project memory exclusion flow

Operators inspect retrieval mode, independent provider diagnostics, and pending embedding progress in Settings, trigger confirmed index rebuilds, and exclude or re-include projects from `ProjectSettingsModal`.

### Scenario

**Actor:** Web Workbench and Operator API

**Pre-conditions:**
- WHILE Web Workbench is connected to a daemon with session memory enabled

**Triggers:**
- WHEN the operator opens the `TopBar` Settings popover in lexical-only, healthy hybrid+reranker, and provider-failure states, and invokes `Rebuild index`
- WHEN the operator opens `ProjectSettingsModal` -> `Memory` tab and toggles inclusion off (confirming exclusion) and later toggles it back on

**Shall:**
- THE UI SHALL preserve existing sending preferences in Settings and add **Memory & Search** clearly distinguishing interactive search mode (`Full-text` or `Hybrid`) from agent-recall reranker status, explicit pending embeddings count, independent original error diagnostics per failing provider, and an anchored rebuild confirmation fully reachable at compact viewport dimensions.
- THE UI SHALL require explicit confirmation before excluding a project, stating that indexed entries will be purged immediately, future history will not be indexed or sent to external providers, and saved chats remain intact.
- THE UI SHALL show `0` indexed entries after exclusion, and upon re-inclusion disclose external provider transmission when configured and display queued background indexing progress rather than stale pre-exclusion totals.

### How to test
- Inspect Settings across cold-start (no providers), healthy (`bge-m3` + `bge-reranker-v2-m3`), and embeddings-unreachable states on desktop, `780×650`, and `390×844` viewports; confirm `Rebuild index` opens anchored confirmation with both actions visible and triggers a rebuild.
- Open `ProjectSettingsModal` -> `Memory`, toggle off, cancel once (confirming focus returns to the switch), toggle off again and confirm `Exclude & purge index`; verify the project's hits disappear from search and status shows 0 indexed chunks.
- Toggle inclusion back on; verify provider transmission notice (when providers are configured) and queued indexing status appear until background indexing completes.

### Examples
- Input: Exclude `subfleet-go` (842 indexed chunks) -> confirm -> re-enable.
- Expected: Exclusion purges all 842 derived chunks while keeping all 19 chats intact; re-enabling transitions through `Indexing queued` before repopulating indexed chunk counts.

## NRQ.01: Live chat responsiveness under indexing/rebuild and startup transfer budget

Background indexing and rebuilds do not stall live chats, and Web Workbench startup assets stay within enforced bundle budgets.

### Scenario

**Actor:** Subfleet daemon and Web Workbench build

**Pre-conditions:**
- WHILE an active managed chat is streaming replies and accepting follow-up turns
- WHILE Web Workbench production assets are built

**Triggers:**
- WHEN a full index rebuild and background embedding pass run concurrently with active chat streaming and turn settlement
- WHEN the Web Workbench build runs its startup bundle-budget verification

**Shall:**
- THE daemon SHALL continue streaming live chat output and settling turns without noticeable stalls or write-lock failures caused by background indexing or rebuilds.
- THE Web Workbench build SHALL defer the global search overlay and project memory settings behind lazy loading with inline chunk-failure recovery and pass the startup bundle budget checks.

### How to test
- Start an index rebuild over a populated multi-chat database while concurrently streaming turns and submitting messages in an active managed chat; verify zero storage lock errors and responsive turn settlement.
- Run the Web Workbench production build and bundle-budget check; verify initial entry chunk and total startup transfer limits pass and search overlay code loads lazily.

### Examples
- Input: 500+ historical turns rebuilding while a live chat submits and settles 5 consecutive turns.
- Expected: All 5 live turns settle without lock errors or timeouts; production web build passes startup budget verification.

## NRQ.02: Payload hygiene, excluded-project provider isolation, and contract separation

Binary/base64 payloads are skipped, excluded projects never leak to external HTTP providers, and agent-facing MCP contracts remain minimally sufficient while operator diagnostics preserve complete errors.

### Scenario

**Actor:** Subfleet daemon

**Pre-conditions:**
- WHILE external embeddings and reranker HTTP stubs record every inbound request payload
- WHILE a managed chat includes pasted image attachments or inline base64 data URIs
- WHILE another managed chat belongs to an excluded project

**Triggers:**
- WHEN turns settle in both chats and an operator runs index rebuild
- WHEN an agent queries `tools/list`, calls `memory_*` tools, or encounters a tool error while a provider is unavailable

**Shall:**
- THE daemon SHALL exclude binary attachments and inline base64 blobs from indexed text and outbound provider requests.
- THE daemon SHALL send zero text from excluded projects to any external embedding or reranking endpoint during live settlement, background catch-up, or manual rebuild.
- THE daemon SHALL keep agent-facing MCP tool schemas, responses, and errors free of internal Subfleet identifiers, connection-mode labels, and raw storage/provider diagnostics, while logs and Settings expose full original errors.

### How to test
- Settle a turn with a pasted PNG attachment and a `data:image/png;base64,...` block plus readable caption text; verify caption text is searchable while base64 bytes are absent from indexed text and embedding request bodies.
- Settle turns with canary string `SECRET_EXCLUDED_CANARY` in an excluded project, trigger `Rebuild index`, and inspect all recorded requests on the embeddings and reranker HTTP stubs; verify zero requests contain `SECRET_EXCLUDED_CANARY`.
- Inspect `tools/list` schemas and error responses for `memory_*` tools; verify only caller-relevant parameters and minimal actionable errors appear while Settings shows the full underlying provider error.

### Examples
- Input: Excluded project turn containing `SECRET_EXCLUDED_CANARY`; included chat turn with `data:image/png;base64,iVBORw0KGgo...` and caption `"architecture diagram"`.
- Expected: Outbound provider stubs receive `"architecture diagram"` without base64 payloads and receive zero occurrences of `SECRET_EXCLUDED_CANARY`.

## NRQ.03: UI guidelines parity across themes and viewports

All new Web Workbench search, find, diagnostics, and project-memory surfaces conform to Web Workbench UI guidelines and match the approved conceptual mockup across themes and viewport sizes.

### Scenario

**Actor:** Web Workbench

**Pre-conditions:**
- WHILE Web Workbench is rendered in dark and light themes at desktop (`>=920px`), narrow (`<920px`), compact short-height (`780×650`), and mobile (`390×844`) viewports

**Triggers:**
- WHEN the operator opens Global Search, In-Chat Find, Settings **Memory & Search**, and `ProjectSettingsModal` -> **Memory**

**Shall:**
- THE UI SHALL match the control placement, visual hierarchy, quiet-chrome `26×26px` buttons, canonical date/time formatting with full-precision tooltips, keyboard accessibility, and spatial stability defined in [mockup.html](mockup.html), [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md), and [ui-time-and-metadata.md](../../../guidelines/ui-time-and-metadata.md) with zero clipped or overlapping controls.

### How to test
- Render each new surface in both dark and light themes across desktop, narrow, short-height, and mobile viewports (including touch pointer emulation `hover: none`).
- Verify zero console errors, zero clipped buttons or popovers, readable contrast in both themes, consistent canonical timestamps/tooltips, and complete keyboard-only operation.

### Examples
- Input: Settings Degraded with `Rebuild index` confirmation at `780×650` and `390×844`; Global Search on desktop hover and touch (`hover: none`).
- Expected: Popover stays within viewport bounds with `Cancel` and `Rebuild` visible; desktop hover shows `Copy` beside the preserved date; touch displays `Copy` inline.
