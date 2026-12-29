# ISS.57: Dense tool history and overlapping tool spans inflate chat pages and stall history scrolling

[Issue register](../issues.md)

## Key definitions and abbreviations

- **Folded step group**: A contiguous run of intermediate tool calls, tool results, and thinking entries collapsed into one compact summary row in Main Chat.
- **Logical page limit**: The target number of folded logical items requested for one history page (`50` items by default).
- **Overlapping tool span**: A range between a tool invocation (`tool_call`) and its completion (`tool_result`) that spans across intermediate activity from other tools, turns, or subagents.
- **Transitive span cluster**: A contiguous cursor interval formed by repeatedly merging overlapping tool spans until no included logical item crosses either boundary.

## Context

Long-running Main Chat conversations routinely execute hundreds of consecutive tool calls and thinking steps between visible assistant replies, including parallel or long-running shell commands whose completion arrives thousands of events after invocation. Operators open these chats on desktop and mobile browsers (often over remote links such as Tailscale or cellular networks) and scroll backward through history or jump via the history scrollbar to review earlier decisions.

## Observed Problem

- PRM.01: In tool-dense stretches of a long chat, scrolling backward or seeking via the history scrollbar requires many sequential page requests and multi-megabyte transfers just to reveal a single screen of visible rows.
  - PRB.01: An operator scrolls backward or jumps into a turn that contains long uninterrupted runs of tool calls and thinking entries. Each `limit=50` page returns roughly 100 to 220 raw events (250 KB to 500 KB uncompressed JSON, mostly hidden `tool_result` bodies and `tool_args`), which collapse on screen into one or two 40 px to 100 px summary rows. Because the page does not fill the viewport, automatic underfill triggers additional sequential requests (up to two extra pages per jump), and even after multiple requests the loaded content may still fail to overflow the screen, forcing the operator to repeat scroll gestures and wait through several consecutive round trips to move one screenful back.
  - PRB.02: On mobile networks or constrained remote links, downloading full `tool_result` bodies and `tool_args` for collapsed steps that the operator never expands wastes most of the transferred bandwidth and delays every scroll step.
- PRM.02: Scrolling or seeking into a region with overlapping long-running tool invocations bypasses the page size bound and produces multi-megabyte responses covering thousands of rows.
  - PRB.03: When several long-running tool calls overlap in time (for example, four concurrent or staggered `bash` invocations spanning thousands of cursors), requesting a single `limit=50` page or scrollbar seek that touches any part of that range expands to include the entire transitive cluster. A single request returns thousands of raw rows and several megabytes of JSON instead of a bounded page, causing multi-second stalls on desktop and severe delays on mobile connections.

## Affected Audience

Web Workbench operators reading or navigating long, tool-heavy Main Chat conversations on desktop and mobile browsers, especially over remote or bandwidth-constrained networks.

## Evidence

- Production chat observation (`orch-1820`, 41 turns, 16,729 eligible history events, ~58 MB stored in `managed_events`):
  - **Payload composition**: Out of 38.0 MB of stored `body` data across the conversation, **37.8 MB (99.4%)** belongs to `tool_result` rows (plus 3.5 MB in `tool_args`), whereas all visible assistant `text`, `turn_finished`, and `thinking` entries combined total ~240 KB.
  - **Folded density / underfill amplification**:
    - Consecutive foldable runs reach 80 to 148 raw events between visible prose rows.
    - Twelve consecutive `before=...&limit=50` requests (~4.5 MB uncompressed JSON across ~1,300 raw events) grew the mobile timeline `scrollHeight` from 752 px to only 2,603 px (+1,851 px, roughly 2.7 phone screens); individual pages added as little as 56 px to 99 px.
    - Seeking into a tool-dense attempt (`seek=9200&limit=50`) triggered two automatic underfill fetches (`before=314924`, `before=314661`), transferring ~770 KB across 300 raw events while `scrollHeight` still remained equal to the 670 px viewport height.
  - **Unbounded transitive span clusters**:
    - Overlapping tool spans in one attempt, including an early bridging span (`[291507..291853]`) and four long concurrent or staggered `bash` invocations (`[291637..294862]`, `[291994..294781]`, `[294084..296091]`, `[294750..296237]`), merge into a single connected cluster of width 4,730 cursors (`[291507..296237]`).
    - Both `GET /api/v1/web/tasks/orch-1820?before=296240&limit=50` and `GET /api/v1/web/tasks/orch-1820?seek=5018&limit=50` returned **2,030 to 2,032 rows** and **~4.0 to 4.1 MB** of uncompressed JSON (~1.22 MB even with gzip) in a single page despite the `limit=50` request.
    - A second connected cluster in another attempt spanned 746 cursors (`[311201..311947]`, 198 to 218 rows).

## Impact

HIGH. Navigating backward through long, tool-heavy conversations remains slow and bandwidth-heavy even after SQLite indexing, SSE deduplication, touch-scroll fixes, and HTTP gzip compression, because individual pages can still spike to multi-megabyte sizes and ordinary tool-dense stretches require many round trips per screenful of history. No history data is lost.

## Current State

- Main Chat history pagination requests a fixed logical item budget (`limit=50`) regardless of how many items collapse into one folded step group on screen.
- Every emitted `tool_call` and `tool_result` row on a page carries its full `tool_args` and `text` (tool output) payload even when rendered inside a collapsed step group or collapsed `<details>` disclosure.
- History window selection and seek closure expand transitively across all overlapping `tool_call..tool_result` spans without an upper bound on emitted rows or bytes.

## Desired State

Scrolling backward or seeking anywhere in a long, tool-heavy Main Chat conversation consistently returns bounded, lightweight pages that fill the viewport predictably in one or two fast transfers without multi-megabyte spikes or wasted payloads for collapsed tool details.

## Problem Boundary

Main Chat history pagination density, overlapping span closure bounds, and on-demand or bounded delivery of collapsed tool payloads in Web Workbench (and parity with Subagent Detail if applicable). SQLite indexing, SSE refresh deduplication, file-availability grant classification, HTTP JSON compression, and mobile touch-edge scrolling are addressed separately.

## Assumptions

- Operators scrolling backward through a long chat rarely expand the majority of historical tool calls; they primarily scan user prompts, assistant replies, failures, and collapsed step summaries, expanding specific tool rows only on demand.

## Open Questions

- QST.01: When a long-running tool call spans hundreds or thousands of later events, should a bounded page split the invocation and completion across pages (keeping each page strictly bounded), or cap span closure and still pair/display the tool cleanly? Answering this determines the visibility and anchor invariants for cross-page tool rows; without it, pagination bounds could break existing single-row folding or scroll-anchor expectations.
- QST.02: Which summary fields must stay inline for collapsed tool rows (such as tool name, status, timing, failure flag, and short preview/subject) versus being fetched on demand when the operator expands a step or searches? Answering this ensures lazy payload loading preserves collapsed row labels, step-group summaries, and conversation find behavior.
