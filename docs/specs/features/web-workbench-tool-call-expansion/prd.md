# Idea: Compact Tool Call Expansion and Bounded Scrollable Tool Outputs in Web Workbench

## Definitions

See [terms.md](terms.md), the [Web Workbench glossary](../web-workbench/terms.md), and the [Subfleet glossary](../../../terms.md).

## Context and Problem

See [problem.md](problem.md). Expanding tool calls with long commands, payloads, or outputs currently breaks header layout in Main Chat Timeline, duplicates flattened subject text in both timelines, squeezes multi-line arguments behind wide scalar keys, renders tool outputs inconsistently across timelines, and lets large tool outputs expand without vertical bounds.

## Goal

Give expanded tool calls and all potentially large tool outputs across Web Workbench a clean, spatially stable, consistent layout: single-line name-only expanded headers, zero duplicate flattened text, full-width framed containers for long arguments and outputs, and bounded scrollable viewports with one-click full-height expansion and copying.

## Affected Scenarios

- Expanding a shell or query tool call in Main Chat Timeline containing both short scalar arguments (such as `WaitMsBeforeAsync`) and a long multi-line script (`command`) plus a multi-line `Result`.
- Expanding short scalar-only tool calls (such as `read` with `Path`, `StartLine`, `EndLine`) and compact outputs without unnecessary scroll chrome or expand buttons.
- Expanding tool calls in Subagent Transcript without duplicate flattened detail paragraphs above arguments.
- Expanding tool calls that carry a long subject or detail string with no structured arguments.
- Expanding structured Subfleet tool calls (`subagent_start`, `subagent_send`, `subagent_wait`, `workflow_*`) and failed tool calls with large prompts, messages, responses, raw payloads, or error traces.

## Scope and Non-Scope

### In Scope

- Single-line expanded tool headers hiding the collapsed preview across both Main Chat Timeline (`History`) and Subagent Transcript (`TranscriptView`), plus ensuring no collapsible step header wraps when expanded.
- Eliminating duplicate flattened `tool_subject` / `entry.detail` text while preserving lossless fallback display in the body when structured arguments do not cover it.
- Separating compact single-line scalar arguments from full-width framed long/multi-line argument blocks in `ToolArgumentsList` while preserving clickable file links.
- Generalizing the bounded scrollable framed block pattern (`Copy`, height cap with inner scroll, overflow fade, `Show all` / `Show less`) to all potentially large tool inputs, outputs, and errors across both timelines: generic tool `Result` and `Error`, long tool arguments, `SubagentCallBody` (`Prompt`, `Message`, `Error`, `Raw result`), `WorkflowCallBody` (`Error`, raw fallback), `WaitDetails` (`diagnostic`), `WaitResultsList` responses, and generic fallback code outputs in `TranscriptEntryBody`.
- Frontend unit/component tests and visual verification in dark and light themes.

### Out of Scope

- Bounding the height of `Prompt`, `Answer`, or `thinking` entries.
- Syntax highlighting / language parsers inside tool argument or output blocks.
- User-configurable height-cap settings or backend output truncation.
- Collapsible intermediate step grouping (`RM22`) and unified controls, headers, and stream navigation (`RM21`), while maintaining full compatibility with both.
- Terminal monitor (`subfleet watch`), backend storage, and Operator/Web API schemas.

## Requirements

### Functional Requirements

- [X] **FRQ.01 (Name-only single-line expanded tool header):**
  - When a tool call is collapsed, its header continues to display a single-line truncated preview (`<tool> · <preview>` in both Main Chat Timeline and Subagent Transcript, with lifecycle state conveyed on the entity icon).
  - When a tool call is expanded, its header hides the preview/subject text and displays only the tool identity (with its entity icon state and timestamp, without `(succeeded)` or `Failed` text badges) on a single non-wrapping line so the disclosure chevron, icon, and timestamp never shift vertically.
- [X] **FRQ.02 (Eliminate duplicate flattened text with lossless fallback):**
  - Expanding a tool call never repeats a flattened `tool_subject` or `entry.detail` paragraph when the same content is already represented in structured `tool_args`.
  - When a tool call has no structured `tool_args` (or carries a non-empty subject/detail not covered by `tool_args`), the expanded body displays that subject/detail so hiding the header preview on expansion never hides data.
- [X] **FRQ.03 (Partition compact scalar arguments and full-width long argument blocks):**
  - Short single-line scalar arguments remain in a compact two-column key-value grid sorted deterministically by key.
  - Any argument whose formatted value spans multiple lines or exceeds the compact single-line threshold renders below the scalar grid at full body width inside a framed monospace block labeled with the argument key, so wide scalar keys never indent multi-line scripts or JSON payloads.
- [X] **FRQ.04 (Consistent bounded scrollable presentation for all potentially large tool outputs and payloads):**
  - Every potentially large tool payload or output across both timelines uses one consistent framed scrollable block capped at a bounded default height (~`220px`) with inner vertical/horizontal scrolling, a subtle bottom overflow fade, and a `Show all` / `Show less` toggle (displaying total line count as `Show all (<N> lines)` when `N > 1`, or `Show all` for wrapped single-line payloads).
  - This bounded presentation applies uniformly to:
    - Long/multi-line tool arguments in `ToolArgumentsList`.
    - Generic tool `Result` and `Error` outputs in both Main Chat Timeline (`History`) and Subagent Transcript (`TranscriptEntryBody`), unifying Main Chat tool outputs onto framed monospace blocks with `Result` / `Error` headers.
    - Structured Subfleet call payloads and outputs: `SubagentCallBody` (`Prompt`, `Message`, `Error`, `Raw result`), `WorkflowCallBody` (`Error`, raw fallback), `WaitDetails` (`diagnostic`), and `WaitResultsList` wait responses.
    - Fallback code output blocks in `TranscriptEntryBody` (such as `unknown_event` results).
  - Overflow detection evaluates actual rendered content height (with a line-count fallback only when layout metrics are unavailable) so short blocks never show a fade or `Show all` toggle, while long wrapped single-line payloads (such as minified JSON) are still bounded and expandable.
- [ ] **FRQ.05 (Per-block copy action and interactive file-link preservation):**
  - Each framed argument, result, and error block displays a `Copy` button in its header strip (reusing the existing clipboard copy and manual-copy fallback dialog) that copies the complete original plain text regardless of whether the block is currently height-capped.
  - Subagent Transcript omits redundant header-level tool copy controls once per-block copy actions are present inside expanded tool bodies, while preserving header copy controls on messages (`Prompt`, `Answer`), `thinking`, and non-tool entries.
  - Interactive file links inside tool arguments and tool outputs remain clickable inside framed blocks while copying still copies clean original text.

### Non-Functional Requirements

- [ ] **NRQ.01 (Spatial stability across all collapsible step rows and virtualized scrolling):**
  - Collapsible activity headers across Main Chat Timeline (including tool calls with long `server/tool` names and delegation rows with long descriptions) remain single-line with ellipsis in both collapsed and expanded states so chevron and timestamp alignment never shifts vertically.
  - Toggling `Show all` / `Show less` inside a virtualized Main Chat Timeline row updates item height cleanly without corrupting scroll position or auto-follow state.
- [ ] **NRQ.02 (Visual hierarchy, accessibility, and dark/light theme parity):**
  - Framed blocks use existing `--sf-*` CSS tokens (including theme-aware overflow fade and error borders) so both dark and light themes maintain clear contrast and visual distinction between argument keys, `Result` / `Error` headers, and primary messages.
  - Full-height toggle buttons expose `aria-expanded` and `aria-controls`; native browser text selection remains unobstructed inside every framed block.
  - Primary conversation entries (`Prompt`, `Answer`) and `thinking` entries remain unbounded.
- [ ] **NRQ.03 (Frontend-only scope and verification):**
  - Implementation stays strictly inside the Web SPA (`web/`) with no backend, Operator API, or SQLite schema changes, and is verified by Vitest unit/component tests across both timelines plus visual inspection in dark and light themes.

## Justification of Requirements

- `FRQ.01` directly resolves `PRM.01 / PRB.01` by keeping expanded tool headers compact, single-line, and spatially anchored.
- `FRQ.02` resolves `PRB.01` and `PRB.02` by removing duplicated flattened command/detail walls in both timelines without losing subject-only tool metadata.
- `FRQ.03` resolves `PRM.02 / PRB.03` by giving multi-line and long arguments full body width without interference from wide scalar keys.
- `FRQ.04` resolves `PRB.04` and `PRB.05` by establishing one consistent framed `Result` / `Error` treatment and bounding all potentially large tool inputs and outputs across both timelines.
- `FRQ.05`, `NRQ.01`, `NRQ.02`, and `NRQ.03` ensure consistent copy ergonomics, preserved file links, theme parity, accessibility, and clean coexistence with virtualization and `RM22`.

## Critical Scenarios

- **SCN.01 (Long multi-line shell command and verbose result in Main Chat Timeline):** An `execute` call has `tool_subject` equal to a 40-line `python3 - <<'EOF'` script, `tool_args` `{ WaitMsBeforeAsync: 10000, command: "<40-line script>" }`, and a 25-line stdout `text`. When collapsed, the header shows a single truncated line `execute · python3 - <<'EOF'...`. Clicking expands the row: the header collapses to `execute` on one line with chevron and timestamp unmoved; the body shows `WaitMsBeforeAsync  10000` in the compact scalar grid, followed by a full-width framed `command` block capped at ~`220px` with scroll, `Copy`, fade, and `Show all (40 lines)`, followed by a framed `Result` block capped at ~`220px` with `Copy` and `Show all (25 lines)`. Clicking `Show all` removes the height cap and switches the button to `Show less`.
- **SCN.02 (Short scalar-only tool call and short output):** A `read` call has `tool_args` `{ EndLine: 142, Path: "internal/usecase/transcript/tool.go", StartLine: 116 }` and a 6-line `Result`. When expanded, the header shows `read`; the body shows the three arguments in the compact scalar grid and the 6-line `Result` in a framed block with `Copy` and no overflow fade or `Show all` button.
- **SCN.03 (Long tool call in Subagent Transcript without duplicate detail):** A subagent `TranscriptEntry` (`kind: "tool"`) has a 400-character flattened `detail`, matching `tool_args` containing `command`, and a 30-line `result`. When expanded, the header shows `execute` on one line (clean base tool icon, no flattened preview and no `(succeeded)` suffix), `.sf-tool-meta` does not render a duplicate detail paragraph, `command` renders in a full-width bounded framed block, and `Result` renders in a bounded framed block.
- **SCN.04 (Subject-only tool call with no structured arguments):** A tool call carries a 180-character `tool_subject` (or `entry.detail`), no `tool_args`, and short output. When expanded, hiding the header preview still reveals the full subject in the body above the result so no information disappears.
- **SCN.05 (Wrapped single-line large payload):** A tool call returns a single 6,000-character minified JSON line with zero embedded newlines. When expanded, layout overflow measurement detects that wrapped height exceeds the ~`220px` cap, activates inner scrolling and bottom fade, and shows a `Show all` button (without an inaccurate `(1 lines)` label) that toggles full height.
- **SCN.06 (Structured Subfleet tool outputs and failed tool errors):** Expanding a `subagent_start` call with a 50-line `Prompt`, a `subagent_send` call with a long `Message`, a `subagent_wait` call with a long response or error diagnostic, a `workflow_inspect` call with a large unparsed raw result, or a failed `execute` call with a 30-line stderr `Error` renders each large section in the same bounded framed block (with error border/text styling for errors) and supports `Copy` and `Show all` / `Show less`.
- **SCN.07 (File links and copying inside capped blocks):** A long tool argument or tool result contains granted local file paths rendered as clickable links. Clicking a file link opens the file viewer as before, and clicking `Copy` while the block is capped copies the complete raw plain text to the clipboard without needing to click `Show all` first.
- **SCN.08 (Unbounded conversation entries and `RM22` composition):** Long `Prompt`, `Answer`, and `thinking` rows render without height caps. When an `RM22` intermediate step group is expanded and a child tool call inside it is opened, the child tool uses the name-only header and bounded framed body cleanly inside the group's indented guide rail.

## Open Questions

None.

## References

- [Problem Statement](problem.md)
- [Glossary](terms.md)
- [Technical Solution](solution.md)
- [Interactive UI Mockup](mockup.html)
- [Subfleet Roadmap (`RM19`, `RM21`, `RM22`, `RM23`)](../../../roadmap.md)
- [Any-Only `subagent_wait` and Framed Wait Results (`RM19`)](../subagent-wait-any-and-single-delivery/solution.md)
- [Collapsible Intermediate Steps (`RM22`)](../web-workbench-collapsed-intermediate-steps/prd.md)
- [Copy Button Consistency (`ISS.12`)](../../issues/web-copy-button-inconsistency/problem.md)
- [Canonical Subfleet MCP Tool Events (`ISS.37`)](../../issues/subfleet-mcp-raw-tool-events/prd.md)
