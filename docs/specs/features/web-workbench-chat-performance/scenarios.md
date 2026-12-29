# Test Scenarios: Web Workbench Chat Performance

Scenarios verify the requirements in [prd.md](prd.md) using observable operator, HTTP/SSE, and browser behaviors without assuming internal code structure.

## FRQ.01 / NRQ.01: Isolated composer typing with intact crash and reload recovery

Typing in a loaded chat stays isolated and fast while preserving all existing draft, image attachment, prompt command, and queue-edit recovery behavior across reloads and tab duplication.

### Scenario

**Actor:** Operator and Web Workbench

**Pre-conditions:**
- WHILE Main Chat is open on a conversation with prior history and visible sidebar chats, and the composer optionally contains attached images or an active held queue edit.

**Triggers:**
- WHEN the operator types a 35-character burst into the composer (or queued-message editor), then reloads the browser tab before any debounce window settles (or duplicates the tab).

**Shall:**
- Web Workbench SHALL render each typed character without re-rendering unrelated sidebar, header, inspector, or timeline message content and without rewriting binary attachment `File` blobs on each keystroke, keeping keystroke script time under 2 ms on desktop and p95 key-to-paint under 20 ms under 4x CPU throttling.
- Web Workbench SHALL persist edits promptly into lightweight metadata records without an artificial idle delay (coalescing only while an earlier storage write is already in flight; storing local attachment `File` blobs in separate per-tab IndexedDB keys written once on attach), SHALL recover the exact latest text, selected prompt command binding, and already-journaled attached images after a clean reload (`pagehide`), SHALL recover the last committed storage snapshot without artificial delay after an abrupt renderer termination, and SHALL keep duplicated tabs isolated with separate journals and blob scopes.
- Web Workbench SHALL reserve and persist submissions durably before network dispatch (never dispatching with a missing attachment blob) so submitting immediately after typing never drops uncommitted keystrokes or image uploads, keeping attachment blob keys alive until no draft, held edit, pending operation, or recoverable failure references them (and copying reachable blobs to the new tab namespace on plain-HTTP orphan recovery).

### How to test
- Measure key-to-paint latency, script duration, layout count, and IndexedDB blob write count in Chromium (1x and 4x CPU throttle) while typing 35 characters in a loaded chat with two multi-megabyte attached PNGs (verifying blob keys are written once on attach, zero times during typing).
- Type characters with already-journaled image attachments and immediately trigger a clean reload (`pagehide`) before an in-flight write settles; verify exact text, command binding, and image attachments are restored. Separately verify last-committed recovery when `pagehide` does not run, reload during admission / refusal / lost response with Retry and Restore draft preserving ordered original images while keeping later edits intact, plain-HTTP orphan-journal blob copy, and blob cleanup after final dismissal or deletion.
- Type characters and immediately press Enter (including rapid double Enter under slow IndexedDB) to submit; verify the submitted request contains the final text and images and never dispatches duplicate or unpersisted sends.

### Examples
- Input: 35 typed characters in a chat with 200 loaded history rows and 2 attached PNGs (2 MB each), followed by immediate reload.
- Expected: Key-to-paint <= 20 ms p95 (4x CPU), zero sidebar/timeline DOM mutations and zero binary blob rewrites during typing, and exact text + 2 images recovered after reload.

## FRQ.02 / NRQ.04: Single connection and fetch cycle on chat open and switch

Opening a chat or switching between chats establishes one live stream and fetches the target chat once without transient chatless reconnect churn.

### Scenario

**Actor:** Operator and Web Workbench

**Pre-conditions:**
- WHILE Web Workbench is open on Chat A with an active live stream and multiple chats visible in the sidebar.

**Triggers:**
- WHEN the operator clicks Chat B in the sidebar (or loads `/tasks/<B>` directly on a cold page load).

**Shall:**
- Web Workbench SHALL open at most one live-stream connection targeting Chat B using the unified `stream_synced` SSE protocol without first opening an intermediate stream without a chat target or emitting unconditional legacy bootstrap frames.
- Web Workbench SHALL fetch `/api/v1/web/tasks/<B>` at most once for an uncached switch (zero extra target fetches on a warm unchanged switch, including empty chats at cursor 0 and even after an unrelated mutation on Chat A) and zero redundant duplicate fetches of `/api/v1/web/tasks`, `/api/v1/web/tasks/outcomes`, or `/stop-scope` when no intervening mutation occurred.
- On a warm cached switch, Web Workbench SHALL wait for positive stream confirmation before enabling chat controls (so an archived, deleted, or silently restarted daemon state never briefly enables stale controls or stale file grants), SHALL converge sidebar inventory and unread indicators on intervening fleet, deletion, registry, or attention changes across the transition (reconciling any unproven family once if a no-target route opened before its initial cut arrived), and SHALL reconcile any filtered-out deleted inactive chat cleanly through positive validation on revisit.
- Navigating to a route with no chat selected (for example, Project Workspace or root `/`) SHALL still maintain a fleet-scoped live stream cleanly, and one clean workspace monitor demand handoff on stream replacement SHALL preserve checkout freshness without duplicate cycles.

### How to test
- Record all `/api/v1/web/` network requests during a cold load of `/tasks/<B>`, an uncached switch, a warm unchanged switch from Chat A to Chat B (including empty chat at cursor 0 and after mutating Chat A's queue), and a cold load of `/` with a delayed list response and concurrent deletion.
- Verify request counts per endpoint, confirm warm switch receives positive stream confirmation before enabling controls (and never unlocks from HTTP success or transport open alone), confirm a silent daemon restart (including a mixed-boot restart between initial `GET /tasks/<B>` and first SSE open) advances the grant epoch and invalidates cached grants, confirm a project rename between task read and page-1 list read triggers a fresh task read, and verify that mutating Chat B, deleting visible or filtered-out Chat C (reconciled in inventory immediately and via confirmed-missing validation on revisit), or emitting background text on Chat C during the switch window converges cleanly.

### Examples
- Input: Click sidebar card for `orch-1962` while viewing `orch-1918`.
- Expected: 1 `GET /api/v1/web/stream?task=orch-1962...`, 1 `GET /api/v1/web/tasks/orch-1962`, 0 extra `/tasks` or `/outcomes` refetches from the switch itself.

## FRQ.03 / NRQ.03: Deferred collapsed rendering, batched file-link checks, and smooth scroll

Scrolling through chat history keeps layout work minimal, avoids mounting hidden disclosure contents, and batches file-link availability checks per revealed window.

### Scenario

**Actor:** Operator and Web Workbench

**Pre-conditions:**
- WHILE Main Chat or Subagent Detail displays a conversation with collapsed step groups, collapsed tool/thinking disclosures, and prose messages containing file references.

**Triggers:**
- WHEN the operator scrolls continuously upward through multiple screens of history and then expands a folded step group containing collapsed tool disclosures.

**Shall:**
- Web Workbench SHALL NOT mount detailed tool payload or thinking body trees inside closed disclosures until a disclosure is opened.
- Web Workbench SHALL NOT re-render every mounted timeline row on every scroll frame.
- Web Workbench SHALL coalesce file-availability checks for newly visible prose rows into at most one batched request per scroll window (<= 128 tokens per request), reuse cached results on immediate revisits within the bounded freshness window of the current grant epoch, re-check stale revisits past the freshness window (discovering expired grants and removed files), and defer checking tool-argument file links until that tool row is expanded.
- Revoking an observed grant token SHALL immediately invalidate only that token without re-probing unaffected visible links; unmonitored tokens evicted or removed on disk SHALL be discovered on bounded freshness-window revisits or via click-time grant renewal, and advancing the grant epoch (for example after a daemon restart) SHALL invalidate and re-check all visible rows.

### How to test
- Scroll upward 30 wheel steps in Chromium while recording CDP `LayoutCount`, `ScriptDuration`, DOM nodes inside `details:not([open])`, and network requests to `/api/v1/web/file-availability`.
- Scroll down and back up over the same messages within the freshness window and confirm zero duplicate `/file-availability` requests occur; separately verify immediate single-token invalidation on an observed token (without re-probing unaffected visible tokens), stale revisit past the freshness window / click-time renewal on an unmonitored expired token, and full grant-epoch reset.

### Examples
- Input: 30 wheel steps across 15 messages with file links and 30 collapsed tool rows.
- Expected: `details:not([open]) .sf-payload` count is 0; at most 1–3 batched `/file-availability` requests instead of 25+; layout count reduced >= 5x.

## FRQ.04 / FRQ.05 / NRQ.02 / NRQ.04: Output-only live streaming vs metadata transitions

Streaming text or thinking output delivers incremental frames directly without triggering background full-chat or navigation refetches, 60 Hz layout churn, or per-delta browser storage thrashing, while real metadata transitions still propagate promptly.

### Scenario

**Actor:** Daemon, active coding agent, and Web Workbench

**Pre-conditions:**
- WHILE Main Chat is open on an actively working chat whose input has already been acknowledged and whose status is `working`.

**Triggers:**
- WHEN the agent commits 40 consecutive text and thinking activity rows over 2 seconds, followed by a context-usage update, a subagent start, a queue edit, and finally turn completion (`turn_finished`).

**Shall:**
- During steady output-only commits of the watched managed chat (after delivery acknowledgement and with no concurrent metadata or child-session transition), the daemon SHALL push incremental `task_activity` frames delivering complete ordered output without emitting `task_changed` or `fleet_changed` broadcasts, and Web Workbench SHALL issue zero refetches of `/tasks/{id}`, `/tasks`, `/tasks/outcomes`, or `/stop-scope` (including when viewing a detached historical slice without a relevant settlement).
- WHEN a background (non-watched) managed chat emits new qualifying visible root text mid-turn (even after the operator already read an earlier text block in the same attempt), the daemon SHALL notify non-watching tabs via a coalesced attention refresh so the sidebar unread dot updates promptly without triggering `/tasks` or `/stop-scope` refetches. When the watched chat itself is covered by any timeline-covering overlay (Workspace Board or a narrow-screen drawer) and emits qualifying root text, Web Workbench SHALL update its local unread attention indicator from the arriving live activity with zero HTTP outcome refetches, without prematurely acknowledging it, preserving any higher unseen failure, and without advancing Changes settlement freshness.
- During active waiting with zero user input and no incoming text reflow, Web Workbench SHALL maintain near-zero continuous layout and style recalculations (no 60 Hz layout loop from active status indicators) and SHALL bound unread-cursor persistence writes while flushing on tab hide, route switch, and unload and honoring higher cross-tab marks.
- WHEN any metadata transition occurs (first delivery acknowledgement, context-usage update, queue/controls/capability change, subagent or workflow change, title rename, fault, stop fence, or turn completion), the daemon SHALL notify affected subscribers and Web Workbench SHALL reflect the updated status, controls, sidebar badges, and unread indicators promptly.

### How to test
- Run an end-to-end streaming test committing 40 text/thinking activity rows after acknowledgement and assert zero `task_changed` / `fleet_changed` SSE frames, complete ordered delivery, and zero HTTP refetches during the burst; then emit a context update and turn settlement and assert timely metadata refresh. Separately verify mid-turn unread dot updates for a non-watched chat and for a watched chat covered by Workspace Board or a narrow-screen overlay (asserting zero HTTP outcome refetches while covered, intact prior failure precedence, and unchanged Changes freshness).
- Observe an active working chat with no incoming text changes for 5 seconds in Chromium with CDP `Performance.getMetrics` and verify `LayoutCount` stays near zero (versus 301 baseline).

### Examples
- Input: 40 committed streaming output rows followed by `turn_finished`.
- Expected: All 40 committed rows delivered in order via `task_activity`, 0 `GET /tasks/{id}` / `/tasks` / `/outcomes` during the steady burst, 1 metadata refresh on settlement, near-zero layouts over 5 seconds of idle active observation.

## FRQ.06 / FRQ.07 / NRQ.06: Summary history pages, on-demand tool detail, and Conversation Find

History pages remain compact by omitting hidden tool payloads while preserving collapsed labels, loading full tool details cleanly on expansion or Conversation Find navigation.

### Scenario

**Actor:** Operator, Daemon, and Web Workbench

**Pre-conditions:**
- WHILE a conversation contains hundreds of historical tool calls with large arguments and multi-kilobyte outputs (including failed tools, background tools, Subfleet workflow/subagent calls, and generic tools without explicit subjects).

**Triggers:**
- WHEN the operator opens the chat, scrolls backward through history, expands one collapsed tool row (both under fast local response, slow network response, and simulated server error), and later uses Conversation Find to jump to a text match inside a different collapsed tool's output.

**Shall:**
- History pages served by `GET /api/v1/web/tasks/{id}` and `GET /api/v1/sessions/{id}` (compact summary by default, with no dual full/summary flag) SHALL fold multi-delta managed `text` and `thinking` items into single logical entries on the wire (carrying `cursor` as first fact cursor and `end_cursor` when folded, preserving monotonic ordering, pagination bounds, Copy reference, and seamless live delta appending) and SHALL include inline tool name/server, execution state, failure flag, background qualifier, invocation start and completion timestamps, canonical block anchor on any isolated later tool observation (keeping Copy reference accurate before expansion or gap loading, including background-confirmation markers and split results), bounded single-line preview (`<= 200` UTF-8 runes following existing source precedence), prose messages, errors, and structured subagent/workflow summaries, while omitting full raw tool arguments, argument file links, oversized subject/detail body aliases, and full tool output bodies for collapsed generic tools above the 256-byte inline threshold (and marking any incomplete split-tool observation as detail-required regardless of local fragment size).
- Expanding a deferred or incomplete split-tool row SHALL fetch its complete current logical projection (reachable from any keyed invocation, marker, or completion cursor, and exact `(cursor, slot)` in Subagent Detail) including full arguments, argument file links integrated with file-viewer grant resolution and renewal, output, and error text, automatically refreshing if a pending tool settles or receives corrections, avoiding a spinner flash for fast loads, showing a delayed inline loading indicator for slow loads, and showing the complete error with an inline Retry button on failure (including 404 item-miss without triggering task-deletion cleanup).
- Direct Conversation Find (reading committed `subfleet.db` history directly, including with memory disabled, in an excluded project, and during active turns) AND eligible derived `memory.db` search (automatically re-indexed on upgrade while retaining unchanged prose embeddings) SHALL format tool arguments using one canonical human-readable `(key, formattedValue)` representation matching Web Workbench, and clicking a match (even when the match lies only in a distant `tool_result` anchored to its `tool_call` cursor or targets an already-mounted collapsed row) SHALL navigate to the row, expand its containing step group and tool disclosure, fetch the complete logical tool detail, reveal the matched tool body, and highlight the exact rendered DOM range (spanning short `key: value` pairs, multiline values, empty arguments, and decorated file links without highlighting copy controls).

### How to test
- Request a history page on a tool-heavy and delta-heavy chat (without any mode flag) and assert payload size stays within the page budget, multi-delta managed `text`/`thinking` items arrive folded into one logical entry with exact `cursor`/`end_cursor` pagination, folded-over-live-prefix merge parity, and live-delta append parity, collapsed labels/step-group summaries match existing source precedence and bounded prefix rules, and Copy reference on a closed result-only or isolated background-confirmation row matches the canonical invocation anchor before and after prepending the invocation.
- Click a collapsed tool disclosure (including a tiny split `tool_call` or isolated background-confirmation marker whose paired facts lie off-page) under normal latency (assert no spinner flash and full payload + clickable file links appear), verify prepending an invocation to an already-expanded distant result reuses cached detail with only one detail GET when content is unchanged, verify delayed spinner appears under 400 ms artificial delay then resolves, and verify HTTP 500 displays original error + inline Retry button that recovers on retry.
- Run direct Conversation Find (with memory disabled, in an excluded project, and during an active turn) for a short `key: value`, a multiline value, an empty argument such as `arg: ""`, a decorated file link value, an interleaved tool inside a folded prose/thinking range, two overlapping folds, a blank-thinking prefix replacement, and distant tool output (both on freshly loaded and already-mounted rows) and verify exact DOM highlight ranges and visible scroll position; separately upgrade an existing `memory.db` with old managed JSON tool markers plus an already-formatted delegated child, verify migration 004 re-indexing updates managed chunks and indexed search while leaving delegated children un-replayed and retaining unchanged prose vectors.

### Examples
- Input: Tool row with 180 KB stdout and 8 KB arguments in a collapsed step group.
- Expected: History page omits the 188 KB payload and carries only bounded summary fields (`tool_preview <= 200` runes, keeping the page well under 50 KB gzipped); expanding fetches full 180 KB output + clickable argument links in one request; Conversation Find matches inside the 180 KB output and highlights on jump.

## FRQ.08 / NRQ.05 / NRQ.06: Bounded overlapping tool spans, folded viewport density, and fast server reads

History pagination and seek stay fast and bounded even across long overlapping tool clusters and dense folded tool runs on gigabyte-scale databases.

### Scenario

**Actor:** Operator and Daemon

**Pre-conditions:**
- WHILE a 1.4 GB database contains a 20,000-event conversation with (a) 140 consecutive foldable tool/thinking steps between two assistant answers and (b) four concurrent long-running background/shell tool calls whose overlapping spans cover 4,700 cursors and 2,000 raw rows.

**Triggers:**
- WHEN the operator requests `GET /api/v1/web/tasks/outcomes`, loads the chat tail, scrolls backward across the dense foldable run, and seeks into the middle of the 4,700-cursor overlapping tool cluster.

**Shall:**
- `GET /api/v1/web/tasks/outcomes` SHALL complete in under 10 ms without scanning the full managed-events table.
- Each `GET /api/v1/web/tasks/{id}` tail, older, newer, or seek request SHALL complete in under 25 ms p95 on the local database, with cursor ranking (`ReadTaskCursors`) reading `session_activity` without redundant `LEFT JOIN managed_events` probes for managed rows.
- Seeking or scrolling into the 4,700-cursor overlapping cluster SHALL NOT expand the page into 2,000 rows or multi-megabyte JSON; tool-span widening SHALL stay strictly bounded by the raw-row budget while preserving tool identity, state, failure flag, background qualifier (including three-fact background tools), canonical anchor, and timing on visible split observations, folding multi-delta `text`/`thinking` items into single logical entries on the wire, and keeping non-tool messages indivisible (allowing the minimal connected mandatory non-tool component to exceed the SQL raw-row cap rather than splitting prose, while disallowing optional tool widening once over budget).
- Both directions of workflow effect-to-event adjacency lookups SHALL use indexed key lookups without full task-activity scans.
- Scrolling backward across the 140-step foldable stretch bounded by surrounding prose SHALL budget visible display items (within the raw-row cap) so one or two requests reach the surrounding prose and fill the viewport instead of returning a single 40 px folded row.

### How to test
- Benchmark `/tasks/outcomes` and `/tasks/{id}` (tail, older, seek) against a large seeded/production-scale SQLite database and verify `EXPLAIN QUERY PLAN` uses indexed lookups (no full table scan on `managed_events`, no unconstrained `task_cursor` nested scan on workflow effect join, and no redundant `managed_events` join in `ReadTaskCursors`).
- Run E2E pagination and seek tests against a fixture with overlapping 500+ cursor tool spans, 120 consecutive foldable steps, and a 200-delta streaming answer; verify strict row/payload bounds, folded wire output, split-observation rendering, and viewport fill in <= 2 requests.

### Examples
- Input: `GET /api/v1/web/tasks/orch-1820?before=296240&limit=50` and `?seek=5018&limit=50`.
- Expected: Bounded response (< 50 KB gzipped, folded prose deltas, bounded tool spans) instead of 2,030 rows / 4.1 MB raw JSON; server latency < 25 ms p95.

## FRQ.09: Bounded reconnect catch-up and single-pass tail landing

Returning to a suspended chat tab after substantial missed activity lands cleanly at the latest message when following and preserves reading position without downloading unbounded gaps when reading history.

### Scenario

**Actor:** Operator, Daemon, and Web Workbench

**Pre-conditions:**
- WHILE Main Chat (or Subagent Detail) was left open in a browser tab, disconnected while suspended, and either (a) 500 new eligible task events committed to the watched chat across multiple turns or (b) 500 new child transcript deltas committed inside an active delegated subagent session while parent task activity stayed small.

**Triggers:**
- WHEN the browser tab regains connectivity and visibility:
  1. Case A: the operator had been following the live tail (`following = true`).
  2. Case B: the operator had scrolled slightly upward within the tail page (`following = false`, still `has_after = false`) reading an earlier message (optionally with a pending tool row open that settled during the outage).

**Shall:**
- In case (a) (watched task overflow), the daemon SHALL always enforce the bounded eligible-row cap (including from `after_seq = 0`) and signal `task_reset` rather than draining 500 stale activity frames over SSE. In case (b) (child-only burst in Subagent Detail), Web Workbench SHALL reconcile the selected child session via bounded session HTTP reconciliation without requiring parent `task_reset`.
- In Case A (following), Web Workbench SHALL fetch a single bounded latest page (without an unbounded backward gap-fill loop or a duplicate tail fetch on overflow) and place the viewport directly at the latest message in one pass without prolonged visible downward scrolling (both Main Chat and Subagent Detail).
- In Case B (reading earlier messages), Web Workbench SHALL preserve the operator's currently loaded passage and scroll offset, mark newer history as unloaded (`has_after = true`), avoid downloading the intermediate 500 missed events until the operator scrolls forward or clicks Jump to latest, and invalidate retained mutable tool projections and cached detail queries across the skipped interval so an expanded or later-opened pending tool reflects its current settled state and output.

### How to test
- Run an E2E test simulating a disconnect at cursor C (and separately from an empty chat at cursor 0), inserting 300+ eligible task events across multiple turns (and separately a 500-delta child-only subagent burst), and reconnecting: assert server emits `task_reset` only on watched task overflow (not 300 `task_activity` frames), Case A fetches 1 tail page (no intermediate gap reads) and lands cleanly at bottom with a fresh virtualizer placement, and Case B preserves scroll anchor with `has_after = true`, bounded in-memory timeline, and fresh settled projections/details across two separated pending tools (one inline/closed without a detail cache and one expanded/deferred, plus later expansion after cache GC and late pending response fencing).

### Examples
- Input: Reconnect from stale cursor 500 events behind tip while following vs while reading an earlier message.
- Expected: 0 mass-replayed SSE deltas, 1 bounded tail request in Case A with single-pass bottom placement, 0 gap pages downloaded in Case B with reading anchor preserved and "Jump to latest" available.
