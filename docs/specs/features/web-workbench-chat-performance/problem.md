# Problem Statement: Web Workbench Chat Performance

## Key definitions and abbreviations

See the [feature glossary](terms.md), the [Domain Glossary](../../../terms.md), [ISS.57](../../issues/web-history-span-and-payload-density/problem.md), and [ISS.55](../../issues/web-chat-reconnect-scroll/problem.md).

## Context

Operators use Web Workbench continuously throughout the day to direct managed coding chats, monitor active agents, type follow-up instructions, switch between concurrent chats, and review long tool-heavy conversations on desktop, laptop, and mobile browsers (often over remote links such as Tailscale). Recent targeted optimizations (HTTP gzip compression for large JSON responses, tool-history database indexes, expired file-grant classification, and cross-chat stream deduplication) reduced some network transfers, yet everyday chat interaction still feels uniformly sluggish ("rubbery") across typing, scrolling, chat switching, and live streaming.

## Observed Problem

- PRM.01: Everyday composer input and chat switching in Web Workbench feel visibly delayed, disrupting continuous operator workflow even in calm or idle chats.
  - PRB.01: An operator types a message in Main Chat while a conversation with prior history is open. On desktop browsers every character consumes substantial frame time, and on loaded laptops or mobile devices key-to-paint latency routinely exceeds 50 ms per keystroke, making typing feel heavy and unresponsive.
  - PRB.02: An operator clicks another chat in the sidebar or opens a chat directly. Instead of settling in a single fast transition, the browser issues dozens of redundant requests (including multiple repeated fetches of the same chat, sidebar list, outcomes, and live connection resets), creating a noticeable stall before the chat is ready.
- PRM.02: Scrolling through chat history and expanding collapsed activity stutter and generate bursts of redundant browser and network work.
  - PRB.03: An operator scrolls upward through a Main Chat conversation. Every scroll movement produces heavy layout and style recalculation work alongside dozens of individual file-link availability requests, causing choppy scrolling and delayed link activation.
  - PRB.04: An operator expands a folded step group or a collapsed tool row to inspect details. The interaction incurs a noticeable click-to-paint pause as hidden tool payloads are measured and formatted eagerly.
- PRM.03: Active agent work and live streaming impose continuous main-thread and backend load that slows down the entire Workbench interface.
  - PRB.05: While an agent is working or streaming a reply, the chat view performs continuous 60 Hz layout and style recalculations even without user interaction, while simultaneously triggering repeated full-chat, sidebar-list, and outcome refreshes over the network alongside streaming text updates. Reading, scrolling, or drafting a follow-up message while an agent is active feels slow and jittery.
- PRM.04: Navigating backward through long, tool-heavy chats and returning to suspended chat tabs suffer from multi-megabyte transfers, multi-hundred-millisecond server responses, and prolonged catch-up scrolling.
  - PRB.06: As detailed in [ISS.57](../../issues/web-history-span-and-payload-density/problem.md), scrolling backward or seeking through tool-dense stretches transfers hundreds of kilobytes to several megabytes of hidden tool outputs and arguments per page, fails to fill the viewport after repeated round trips, and spikes to multi-megabyte responses covering thousands of rows when long-running tools overlap.
  - PRB.07: As detailed in [ISS.55](../../issues/web-chat-reconnect-scroll/problem.md), returning to a suspended Main Chat tab after substantial new activity replays missed streaming deltas and downloads unbounded intermediate history instead of landing promptly at the current latest message or preserving the operator's reading position.

## Affected Audience

Web Workbench operators interacting with managed and external chats on desktop, laptop, and mobile browsers, both locally and over bandwidth- or latency-constrained remote connections.

## Evidence

Measurements collected read-only against a real 1.4 GB local Subfleet database (168 managed chats, 802 sessions, 188K managed events / 511 MB, 107K session events / 727 MB, 303K activity records) and live Web Workbench in Chromium (CDP performance metrics and V8 CPU profiler):

- **Typing lag (PRM.01 / PRB.01):** Typing 35 characters in an idle unarchived chat (`orch-1918`) consumed 254–328 ms of script time (7.3–9.4 ms per keystroke) and 81–82 layouts on an unthrottled desktop; under 4x CPU throttling, key-to-paint latency reached p50 50 ms, p95 52 ms, max 75 ms (34 of 35 keystrokes exceeding 33 ms) with 1,326 ms total main-thread task time.
- **Chat switch & cold load amplification (PRM.01 / PRB.02):** A single sidebar click to switch to `orch-1962` fired 27 HTTP requests within 800 ms, including 5 fetches of `/api/v1/web/tasks/orch-1962`, 2 live stream opens, 3 fetches of `/api/v1/web/tasks`, 3 fetches of `/api/v1/web/tasks/outcomes`, and 3 fetches of `/stop-scope`. Cold loading `orch-1918` fired 39 HTTP requests over 1,410 ms.
- **Scroll & disclosure churn (PRM.02 / PRB.03, PRB.04):** Scrolling upward for ~1 second in `orch-1918` caused 203 layouts, 212 style recalculations (90 ms layout + style, 192 ms script, 442 ms main-thread task time), and 25 separate `/api/v1/web/file-availability` requests. Expanding one folded step group took 60 ms click-to-paint and eagerly mounted hidden payload blocks inside closed disclosures.
- **Active-chat idle/streaming load (PRM.03 / PRB.05):** Observing an active working chat (`orch-1962`) for 5 seconds with zero user input generated 301 layouts and 301 style recalculations (60.2 layouts/sec continuously) plus 10 repeated metadata/snapshot HTTP requests (including repeated full chat and outcomes fetches).
- **Server query latency and payload density (PRM.04 / PRB.06, PRB.07):**
  - `GET /api/v1/web/tasks/outcomes` took 41–67 ms per call to return ~0.4 KB because it scanned the full 511 MB managed-events table.
  - `GET /api/v1/web/tasks/{id}` took 128–231 ms on `orch-1918` / `orch-1820` and 258–350 ms on `orch-1568` (429 ms on an older page), with 111–225 ms spent in repeated per-row activity scans inside the bounded timeline query.
  - 70–99% of returned history bytes belonged to collapsed tool outputs and tool arguments (for example, 583 KB raw / 280 KB gzip for only 5.3 KB of prose in `orch-1820`), matching [ISS.57](../../issues/web-history-span-and-payload-density/problem.md). Reconnect catch-up behavior is documented in [ISS.55](../../issues/web-chat-reconnect-scroll/problem.md).

## Impact

HIGH. Every core chat action (typing, switching chats, scrolling, watching live replies, and reviewing history) incurs compounding client, network, and server overhead, making daily work in Web Workbench noticeably slower and fatiguing on both desktop and mobile devices. No durable conversation data is lost.

## Current State

- Typing, scrolling, chat switching, and live streaming all trigger widespread interface recalculation, continuous layout churn, and repeated overlapping network requests.
- Backend endpoints perform redundant per-row table work and full-table scans on every navigation and outcome refresh, and return complete tool arguments and outputs inline for collapsed history rows across unbounded overlapping tool spans.
- Returning to a suspended attached chat tab replays missed streaming activity and fetches unbounded historical gaps.

## Desired State

Web Workbench chat interactions feel instantaneous and fluid across desktop, laptop, and mobile devices: typing has negligible main-thread cost, switching chats completes in one clean request cycle, scrolling and watching active agents run smoothly without continuous layout thrashing or redundant network storms, server chat and outcome responses return in low tens of milliseconds, and navigating or reconnecting in long tool-heavy conversations transfers only compact, bounded pages while loading full tool details on demand.

## Problem Boundary

Web Workbench chat interaction responsiveness, live update efficiency, server read latency for chat/navigation/outcome endpoints, history payload density and span bounds ([ISS.57](../../issues/web-history-span-and-payload-density/problem.md)), and stream reconnection catch-up ([ISS.55](../../issues/web-chat-reconnect-scroll/problem.md)) across Main Chat (and Subagent Detail where shared mechanisms apply). Unrelated features such as embedded terminals, Git diff/commit workflows, global memory indexing/embeddings, and backend LLM provider execution speed are outside this problem boundary.

## Assumptions

- Operators rarely inspect full arguments and outputs of historical collapsed tool calls while scrolling or scanning a conversation; they expand individual tool rows or jump to search matches on demand.
- Optimizing the single-owner local daemon and Web Workbench does not require distributed caching, multi-tenant isolation, or new external infrastructure services.

## Open Questions

No open questions block problem formulation. Design trade-offs (such as cross-page tool span splitting rules and on-demand tool payload boundaries from [ISS.57](../../issues/web-history-span-and-payload-density/problem.md)) are resolved in the requirements and architecture stages.
