# Idea: Collapsible Intermediate Steps in Web Workbench Timelines

## Definitions

See [terms.md](terms.md), the [Web Workbench glossary](../web-workbench/terms.md), and the [Subfleet glossary](../../../terms.md).

## Context and Problem

See [problem.md](problem.md). Both Web Workbench timeline views currently render every reasoning block, succeeded tool invocation, and read-only Subfleet query as a standalone top-level row, drowning out prompts, answers, failures, workflow transitions, and subagent delegations during multi-step coding turns.

## Goal

Make both Web Workbench timelines immediately scannable by collapsing consecutive routine intermediate actions by default into compact, informative summary rows while preserving direct top-level visibility for high-signal narrative events, failures, active execution, and on-demand inspection of every nested step.

## Affected Scenarios

- Reviewing a completed or active subagent transcript (`TranscriptView`) with dense tool/thinking runs between errors, workflow stage transitions, and answers.
- Following a managed chat or external orchestrator timeline (`History`) containing reasoning, tool calls, read-only Subfleet queries, delegations, workflow transitions, and answers.
- Watching an active turn in real time as `pending` tool calls execute, settle, and fold into surrounding work.
- Loading older pages (`Earlier activity`) or switching between chats and subagent transcripts while inspecting expanded step groups.

## Scope and Non-Scope

### In Scope

- Default collapsing of consecutive intermediate steps in both Web Workbench timelines: Subagent Transcript (`TranscriptView`) and Main Chat Timeline (`History`).
- Classification rules distinguishing foldable intermediate steps from pinned anchor entries (including read-only vs. mutating Subfleet calls and `pending` vs. `succeeded` / `failed` tool states).
- Collapsed group header presentation with tool-call frequency counts, thought count, latest-thought context peek, duration, and right-aligned end timestamp (Variant C in [mockup.html](mockup.html)).
- Expanding/collapsing groups inline, preserving fold state across virtualization and session switches, and coordinating with `TranscriptView`'s `Expand all` / `Collapse all` control.
- Frontend unit and component tests plus visual verification in dark and light themes.

### Out of Scope

- Terminal UI (`subfleet watch`) history rendering.
- Backend storage, transcript projector, or Operator/Web HTTP API schema changes.
- In-timeline search, kind filters, or custom user configuration for grouping rules.
- Unified stream header layout and adding an `Expand all` toolbar button to Main Chat (tracked under `RM21` in [docs/roadmap.md](../../../roadmap.md)).

## Requirements

### Functional Requirements

- [X] **FRQ.01 (Default grouping across both Web Workbench timelines):**
  - In both Subagent Transcript (`TranscriptView`) and Main Chat Timeline (`History`), every maximal contiguous run of **two or more** visible intermediate steps collapses by default into a single intermediate step group row.
  - A single isolated visible intermediate step (`N = 1`) between anchor entries is not wrapped in a group and renders as a normal one-line row.
  - Already-hidden or empty entries (empty `thinking`, detail-less `session_suspended`, deduplicated `hidden: true` rows, and suppressed internal lifecycle kinds) are excluded prior to grouping so they never split an otherwise contiguous run of intermediate steps.
- [X] **FRQ.02 (Pinned anchor entries remain visible at top level):**
  - The following entries are never folded into intermediate step groups and always act as group boundaries:
    - `Prompt` and `Answer` messages.
    - Failed tool calls (`tool_state = failed` / `tool_failed = true`), failed Subfleet calls, and all error, diagnostic, or fault entries (`diagnostic`, `turn_failed`, `turn_finished_other`, `interrupt_diagnostic`, `lifecycle_failure`, `submission_failed`, `steering_failed`, `command_failed`, `unknown_event`).
    - Workflow lifecycle mutations (`initial_workflow`, `activate`, `transition`, `replace`, `exit`), both root and subagent-attributed.
    - Subagent delegation actions and mutation/wait calls (verified `subagent_start`, `subagent_send`, `subagent_wait`, and visible native `subagent_start`, `subagent_send`, `subagent_wait`, `subagent_stop`).
    - Session and turn lifecycle milestones (`session_started` / `session_created`, visible `session_suspended`, standalone turn settlement outcome rows, `command_started` / `command_finished`).
- [X] **FRQ.03 (Succeeded read-only Subfleet calls fold as intermediate steps):**
  - Succeeded read-only Subfleet MCP calls (`workflow_inspect`, `workflow_find`, `workflow_list`, `subagent_status`, `subagent_list`, `init`) are classified as intermediate steps and fold into adjacent runs alongside `thinking` and succeeded generic or foreign MCP tools.
  - Failed or `pending` read-only Subfleet MCP calls remain pinned at top level.
- [X] **FRQ.04 (In-flight `pending` calls stay visible at the live tail):**
  - Any in-flight tool call or Subfleet call without a recorded result yet (`tool_state = pending` in `TranscriptView`; `kind = tool_call` or `workflow_call.state = pending` or `subagent.state = pending` in `History`) remains ungrouped at top level so operators immediately see what is executing right now.
  - When a `pending` foldable call settles as `succeeded`, it folds seamlessly into the adjacent intermediate step group (forming a new group if it creates a run of 2+ intermediate steps). When it settles as `failed`, it remains pinned at top level.
- [X] **FRQ.05 (Collapsed group header — tool counts, thought count, context peek, and timing):**
  - Each collapsed group renders as a compact, subtly tinted interactive row with a disclosure chevron aligned to peer rows, a muted group icon, and:
    - **Tool summary:** distinct tool call counts formatted as `<name> (<count>)` separated by `, `, ordered by descending call count with first-appearance tie-breaking (using canonical `<server>/<tool>` for foreign MCP tools and canonical operation names such as `workflow_inspect` or `subagent_status` for folded read-only Subfleet calls). When more than 4 distinct tool names appear in one group, display the top 4 followed by `+<N> more`, exposing the full breakdown in the native hover tooltip.
    - **Thought count:** `1 thought` or `<N> thoughts` appended when the group contains reasoning entries (omitted when 0; shown alone when the group contains only reasoning entries).
    - **Context peek:** when the group is collapsed and contains at least one reasoning entry, display a muted separator followed by a single-line truncated excerpt of the latest reasoning entry (with inline Markdown formatting matching existing thinking previews). Omit the context peek when expanded, when no reasoning entries are present, or on narrow viewports where horizontal space is constrained.
    - **Right metadata:** human-readable elapsed duration across the group (when `>= 1s`, hidden on narrow viewports) followed by the right-aligned end timestamp aligned on the same vertical axis as peer rows, with the full time range in the hover tooltip.
- [ ] **FRQ.06 (Nested disclosure, state persistence, and bulk toggle):**
  - Clicking a collapsed group expands it inline beneath its header inside an indented left vertical guide rail, displaying each child entry in its existing one-line collapsed representation (preserving per-entry expand/collapse, copy actions, file links, and timestamps).
  - User-toggled group open/closed states persist across live SSE updates appending to the group, virtualized list scroll unmount/remount in `History`, and switching between tasks or subagent sessions within the browser tab.
  - In `TranscriptView`, `Expand all` expands all intermediate step groups and all expandable entries, and `Collapse all` collapses all expandable entries and all intermediate step groups.

### Non-Functional Requirements

- [ ] **NRQ.01 (Scroll stability, auto-follow, and backward pagination):**
  - Grouping preserves auto-follow in both timelines during streaming updates and does not falsely disengage auto-follow when a `pending` tool settles and folds into the preceding group.
  - Reading-position restoration on upward scroll, pane resize, and `Earlier activity` backward pagination in `History` remains accurate even when newly loaded older rows coalesce into an existing group at the top of the list.
- [ ] **NRQ.02 (Visual hierarchy, alignment, and theme parity):**
  - Collapsed group rows maintain consistent chevron and timestamp vertical alignment with peer rows, clear visual separation from primary cards (`Prompt`, `Answer`, failures, workflow events), keyboard operability (`Enter` / `Space`, `aria-expanded`), and full readability in both dark and light themes.
- [ ] **NRQ.03 (Frontend-only scope and verification):**
  - Implementation stays entirely inside the Web SPA without backend, API, or database changes, and is covered by Vitest unit/component tests for both timelines plus visual verification in dark and light themes.

## Justification of Requirements

- `FRQ.01`, `FRQ.02`, and `FRQ.03` directly eliminate `PRM.01 / PRB.01` and `PRB.02` by collapsing routine execution noise while preserving every high-signal anchor event at top level.
- `FRQ.04` keeps live operational visibility intact while an agent is actively executing tools.
- `FRQ.05` gives operators immediate awareness of what tools ran, how long the burst took, and what the agent was working on without requiring expansion.
- `FRQ.06`, `NRQ.01`, `NRQ.02`, and `NRQ.03` ensure grouping works reliably with `TranscriptView` controls, `History` virtualization, live streaming, and both UI themes.

## Critical Scenarios

- **SCN.01 (Coding burst between error and workflow transition in `TranscriptView`):** A subagent transcript contains `Prompt`, `bash (failed)`, 10 alternating `thinking` and succeeded `bash` / `edit` rows (3 `bash`, 2 `edit`, 5 thoughts), `subagent-coding · Stage changed · implement → verify`, 10 more alternating rows (3 `bash`, 1 `read`, 1 `edit`, 5 thoughts), and `Answer`. By default, `Prompt`, `bash (failed)`, both `Stage changed` rows, and `Answer` stay at top level, while each 10-step run collapses into one Variant C summary row (`bash (3), edit (2), 5 thoughts — <last thought>` and `bash (3), read (1), edit (1), 5 thoughts — <last thought>`). Expanding a group reveals the 10 child rows indented in one-line collapsed form; clicking a child opens its output body.
- **SCN.02 (Read-only Subfleet calls vs. workflow mutations and delegations):** A timeline contains `thinking`, `workflow_inspect (succeeded)`, `subagent_status (succeeded)`, `read (succeeded)`, followed by `subagent_start` (delegation) and `workflow` transition. The first four entries collapse into one group (`read (1), workflow_inspect (1), subagent_status (1), 1 thought — ...`), while `subagent_start` and the workflow transition remain pinned outside. If a `workflow_inspect` call fails, it stays pinned outside and splits any surrounding runs.
- **SCN.03 (Single isolated intermediate step):** A single `read (succeeded)` entry appears between a workflow transition and `Answer`. It renders directly as a normal one-line row with no group wrapper.
- **SCN.04 (Live tail pending tool settling):** While a turn is running after a collapsed group of 5 completed steps, a new `bash` call starts in `pending` state. It appears ungrouped directly beneath the collapsed group. When `bash` succeeds, it folds smoothly into the preceding group (updating tool counts, duration, and end timestamp) without disengaging auto-follow. If `bash` instead fails, it remains pinned outside as a failure row.
- **SCN.05 (Group header edge cases):**
  - A group with only 3 `thinking` entries displays `3 thoughts — <last thought>` with no empty tool prefix.
  - A group with only 2 `read` and 1 `edit` entries and zero thoughts displays `read (2), edit (1)` with no `—` context-peek separator.
  - A group with 6 distinct tool names displays the top 4 by descending frequency followed by `+2 more`, with all 6 listed in the hover tooltip.
- **SCN.06 (Fold persistence across virtualization and session switching):** In `History`, the operator opens a collapsed group, scrolls several screens away so `Virtuoso` unmounts that item, and scrolls back (or switches to another chat and returns). The group remains open and reading position is preserved; scrolling to the bottom re-enables auto-follow without unexpectedly collapsing open groups.
- **SCN.07 (Backward pagination coalescing in `History`):** The operator clicks `Earlier activity` while the top display item is an intermediate step group. Older intermediate rows prepended from the previous page coalesce cleanly into the top group without shifting the operator's viewport position or losing the group's open state if it was already expanded.
- **SCN.08 (`Expand all` / `Collapse all` in `TranscriptView`):** Clicking `Expand all` opens all intermediate step groups and expands all expandable entries inside and outside groups. Clicking `Collapse all` collapses all entries and folds all groups back into summary rows.

## Open Questions

None.

## References

- [Problem Statement](problem.md)
- [Glossary](terms.md)
- [Technical Solution](solution.md)
- [Interactive UI Mockup](mockup.html)
- [Subfleet Roadmap (`RM21`, `RM22`)](../../../roadmap.md)
- [Web Workbench PRD](../web-workbench/prd.md)
- [Web Monitor PRD](../web-monitor/prd.md)
- [Canonical Subfleet MCP Tool Events (`ISS.37`)](../../issues/subfleet-mcp-raw-tool-events/prd.md)
