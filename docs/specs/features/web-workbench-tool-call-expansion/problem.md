# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Web Workbench glossary](../web-workbench/terms.md), and the [Subfleet glossary](../../../terms.md).

## Context

Operators inspect tool calls, structured Subfleet operations (`subagent_*`, `workflow_*`), arguments, outputs, and errors in Web Workbench across two timeline views: the Main Chat Timeline (`History`) and the Subagent Transcript (`TranscriptView`). During debugging, log queries, and code inspection, agents routinely invoke shell commands containing multi-line scripts (for example, `python3 - <<'EOF'` heredocs), pass structured JSON payloads, send long subagent prompts, and receive large command outputs or stack traces.

## Observed Problem

- PRM.01: Expanding a tool call with a long command, query, or subject produces a wall of flattened text and duplicates the argument value across header and body.
  - PRB.01: In Main Chat Timeline, clicking a collapsed tool call whose `tool_subject` holds a long multi-line script removes single-line truncation and unwraps the entire whitespace-flattened subject into a 20+ line paragraph inside the clickable header row. Because the header aligns its controls vertically to center, the disclosure chevron, wrench icon, and timestamp drift to the vertical middle of that paragraph away from the pointer, and the exact same script immediately repeats below in the `command` argument. Examples: expanding an `execute` call running a 40-line inline Python query script.
  - PRB.02: In Subagent Transcript, expanding a tool call whose flattened detail exceeds 100 characters renders the entire flattened summary text as an unformatted paragraph directly above the structured argument list, duplicating the same long command or payload shown immediately below. Examples: expanding a subagent `execute` or search call with a long `command` or `query` argument.
- PRM.02: Expanded tool arguments and large tool outputs are squeezed into awkward layouts, styled inconsistently across timelines, and expand without vertical bounds.
  - PRB.03: Structured tool arguments place every key-value pair into a single two-column grid. When a tool combines a long scalar key name (such as `WaitMsBeforeAsync`) with a multi-line script (`command`), the wide key column indents the entire script far to the right in a narrower column with no visual code container or per-argument copy control. Examples: expanding an `execute` call containing `WaitMsBeforeAsync: 10000` and a multi-line `command`.
  - PRB.04: In Main Chat Timeline, successful tool output renders as unframed sans-serif text directly below the argument list with no `Result` heading or monospace code container, making it visually run into arguments and diverge from Subagent Transcript's framed `Result` section.
  - PRB.05: Outside `subagent_wait` result cards (which cap responses at a bounded scrollable area with a `Show all` toggle), all other potentially large tool inputs and outputs—long tool arguments, generic tool `Result` and `Error` outputs, subagent `Prompt` / `Message` / `Raw result` / error blocks, workflow raw/error outputs, and wait diagnostics—render at full unbounded height. Expanding one or two verbose tool calls pushes surrounding messages screens away and makes navigating the timeline tedious.

## Affected Audience

- Operators inspecting live or completed agent tool calls, commands, logs, and errors in Web Workbench across both Main Chat Timeline and Subagent Transcript views.

## Evidence

- `web/src/components/History.tsx` (lines 200-245) and `web/src/workbench.css` (lines 523-560): `ActivityItem` keeps `toolContext(chat?.tool_subject, ...)` rendered when `expanded` is true whenever `chat?.tool_subject` is non-empty, while `.sf-step:not([open]) > summary > :is(span, .sf-action-link)` disables single-line ellipsis on `[open]` and `.sf-row` applies `align-items: center`. Successful tool `text` renders in `<pre className="sf-plain-text">` with no section header, height cap, or copy control.
- `web/src/utils/format.ts` (lines 482-498): `toolContext` returns `singleLine(subject)` without length cap whenever `subject` is present.
- `internal/infra/driver/common/tool.go` (lines 22-35): `DefaultToolSubject` copies the complete `command`, `pattern`, `symbol_query`, `query`, `url`, `file_path`, or `path` argument verbatim into `ToolSubject`.
- `web/src/components/TranscriptEntryBody.tsx` (lines 104-135): `showFullDetail` renders `<div className="sf-tool-meta"><span className="sf-muted">{entry.detail}</span></div>` whenever `entry.detail` contains a newline or exceeds 100 characters, even when `entry.tool_args` already displays the same value; `<pre className="sf-code-block">` has no `max-height`.
- `web/src/components/ToolArgumentsList.tsx` (lines 11-45) and `web/src/styles.css` (lines 1743-1765): all arguments share one CSS grid (`grid-template-columns: fit-content(40%) minmax(0, 1fr)`).
- `web/src/components/SubagentCallBody.tsx` (lines 88-100, 158-169), `web/src/components/WorkflowCallBody.tsx` (lines 32-36, 82), and `web/src/components/WaitDetails.tsx` (lines 41-46): raw `<pre className="sf-code-block">` blocks render unbounded, whereas `web/src/components/WaitResultsList.tsx` (lines 63-130) and `web/src/styles.css` (lines 1797-1865) already implement bounded scrollable framed blocks scoped only to `.sf-wait-result`.

## Impact

- HIGH: Expanding routine multi-line shell commands, log queries, or verbose tool outputs breaks visual layout, moves disclosure controls away from the pointer, duplicates text, and floods the viewport with unbounded blocks that slow down diagnosis and review.

## Current State

- Collapsed tool rows display a single-line truncated preview in both timelines.
- Expanding a tool row with a long `tool_subject` in Main Chat Timeline unwraps the full flattened string into the header and repeats it inside a shifted two-column argument grid, followed by unbounded unframed output text.
- Expanding a tool row in Subagent Transcript keeps the header single-line, but duplicates long flattened `entry.detail` text above the shifted two-column argument grid, followed by unbounded output.
- Only `subagent_wait` result cards use a bounded scrollable framed block with a `Copy` action and `Show all` / `Show less` toggle; all other tool arguments, outputs, and errors render unbounded.

## Desired State

- Expanding a tool call keeps a clean single-line header with stable chevron and timestamp placement, removes duplicate flattened command text, presents short scalar arguments compactly alongside full-width framed blocks for long/multi-line arguments, and renders all potentially large tool outputs across both timelines inside consistent bounded scrollable blocks with on-demand full-height expansion and copying.

## Problem Boundary

Covers disclosure header presentation, argument layout, and bounded scrollable rendering of tool call inputs, outputs, and errors in both Web Workbench timeline views (Main Chat Timeline and Subagent Transcript). Excludes primary conversation messages (`Prompt` and `Answer`), reasoning (`thinking`) blocks, intermediate-step grouping (`RM22`), terminal monitor (`subfleet watch`), backend storage, and Operator API contracts.

## Assumptions

- Operators frequently inspect multi-line shell commands, structured payloads, and verbose tool outputs in both Main Chat Timeline and Subagent Transcript views and need full content accessible on demand via scrolling, full-height toggle, or clipboard copy without losing their place in the timeline.

## Open Questions

None.
