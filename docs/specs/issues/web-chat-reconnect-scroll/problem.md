# ISS.55: Reopening a suspended chat after new messages causes prolonged automatic scrolling through missed history

[Issue register](../issues.md)

## Key definitions and abbreviations

- **Following**: Staying anchored at the latest activity of a chat so newly arriving output stays in view.
- **Suspended tab**: A browser tab whose network connection was dropped while the browser was backgrounded or asleep, while its in-memory page state and previously rendered chat history remained loaded.
- **Tail window**: The bounded latest slice of chat history currently shown at the live end of the stream (with no unloaded newer pages ahead of it).
- **Disjoint gap**: A span of missed chat activity larger than a single tail page, such that the newest page no longer overlaps the previously loaded window.

## Context

Operators commonly monitor or interact with the same Subfleet chat across multiple devices (for example, opening a chat in a mobile browser and later continuing the conversation on a desktop workstation) or across periods of laptop sleep and network interruption. When returning to a previously open browser tab that was left at the end of the chat, the operator expects the view to catch up directly to the latest activity.

## Observed Problem

- PRM.01: Returning to an open Main Chat after substantial new activity occurred while disconnected triggers prolonged, visible downward scrolling through missed messages instead of landing directly at the latest activity.
  - PRB.01: An operator leaves Main Chat open at the last message in a mobile browser, leaves the browser inactive long enough for its live connection to drop while the tab stays suspended in memory, continues working in the same chat on a desktop computer, and then reopens the mobile browser. Instead of positioning once at the latest message, the chat replays missed activity incrementally and repeatedly scrolls downward without user input for a noticeable duration, making the screen feel unresponsive and forcing the operator to wait before reading or replying.
  - PRB.02: The same catch-up path applies on desktop browsers after system sleep, background tab freezing, or an extended network outage whenever the tab was left at the tail of an active chat, though slower mobile CPUs and networks make the scrolling visibly longer.
- PRM.02: When a suspended Main Chat had scrolled slightly upward within its tail page (reading earlier messages without having detached to an older page) before a large disjoint burst occurred during an outage, the reconnect path downloads the entire missed span into memory rather than keeping the loaded window bounded.

## Affected Audience

Web Workbench operators who resume a Main Chat tab after mobile backgrounding, device sleep, or extended network disconnects while the chat continued advancing elsewhere or autonomously.

## Evidence

- Incident observation: A Main Chat left open at the last message in a mobile browser, resumed after continuing the same conversation on a desktop machine, exhibited prolonged automatic downward scrolling through missed content without user touch input instead of jumping once to the current end.
- Unbounded SSE catch-up replay for attached tasks:
  - For a tail view (`has_after === false`), [useWebStream](../../../../web/src/state/useWebStream.ts#L91-L173) reconnects directly from the stale task cursor without fetching a fresh tail cut first, and applies every incoming `task_activity` event individually to the query cache ([useWebStream.ts](../../../../web/src/state/useWebStream.ts#L199-L225)).
  - On the server, [ReadTaskActivity](../../../../internal/repository/inspection/task_activity.go#L131-L165) signals a reset only when the cursor no longer exists, not when the client is far behind. [readTask](../../../../internal/usecase/webmonitor/task_stream.go#L46-L69) drains every missed row in batches of 64, including streaming text and thinking deltas persisted every 50 ms by [chat_stream.go](../../../../internal/usecase/execution/chat_stream.go#L88-L93), and [sseWriter](../../../../internal/controller/web/stream.go#L108-L160) flushes each frame individually.
  - While those events arrive and trigger re-renders, [useStreamScroll](../../../../web/src/components/stream/useStreamScroll.ts#L297-L318) pins `scrollTop` to the growing maximum on each animation frame whenever `following` is active.
- Unbounded HTTP gap fill and non-remounting window replacement:
  - On reconnect refresh, [useTask](../../../../web/src/state/useTask.ts#L155-L185) runs an unbounded backward loop fetching 50-item pages until reaching the previous transport cursor and merges the full span onto the old timeline in [refreshTail](../../../../web/src/state/useTask.ts#L345-L366), without checking follow intent or bounding the resulting window.
  - When a disjoint tail replaces the loaded window (such as after `task_reset` in Main Chat or a disjoint tail refresh in Subagent Detail via [reconcileSessionTail](../../../../web/src/state/sessionCache.ts#L163-L196)), [useStreamScroll](../../../../web/src/components/stream/useStreamScroll.ts#L676-L694) does not reset the virtualizer mount for a clean single-pass initial tail placement.

## Impact

MEDIUM. Returning to an active chat after an absence wastes seconds of visible scrolling, CPU, memory, and mobile network traffic replaying intermediate history the operator never asked to watch, delaying reading and replying. No chat history is lost.

## Current State

- Detached Main Chat views (`has_after === true`) refresh their snapshot cut before reopening SSE from the updated cursor, avoiding stale activity replay.
- Attached Main Chat views (`has_after === false`) resume SSE from the old cursor with unbounded per-frame server replay, simultaneously backfill every missed HTTP page back to that cursor, grow the in-memory timeline across the entire gap, and pin scroll position to the bottom on every frame while content streams in.
- Subagent Detail avoids per-event SSE replay and replaces disjoint tails with a single bounded page when following (or detaches with `has_after = true` when reading history), though disjoint tail replacements do not trigger a fresh hidden virtualizer landing.

## Desired State

Returning to an open chat after a disconnect and large burst of new activity lands cleanly and promptly at the current latest message in a single positioning pass when following, and preserves the operator's reading position without downloading unbounded intermediate history when reading earlier messages.

## Problem Boundary

Reconnection and large catch-up handling for Web Workbench chronological streams (primarily Main Chat, plus disjoint tail placement consistency in Subagent Detail) after background suspension, sleep, or network outages. Ordinary live streaming while connected, manual scrolling through history, and cold page loads from scratch are outside this problem unless shown to share the symptom.

## Assumptions

- In the reported mobile browser incident, the browser suspended the open tab with its prior page state intact rather than evicting it and performing a cold reload (a cold reload fetches only one tail page and opens SSE at the current cursor).

## Open Questions

- QST.01: Did the mobile browser in the reported incident retain the suspended tab (reconnecting from a stale cursor), or can prolonged downward scrolling also occur on a true cold page reload of a single tail page on mobile? Answering this confirms whether any cold-load virtualizer placement defect exists alongside the verified reconnect catch-up behavior; without it, investigation of cold-load rendering relies solely on code inspection.
