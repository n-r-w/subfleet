# Idea: Unified Web Workbench Headers, Explicit Wait Cancellation, and Host-Aware Wait Limits

## Definitions

See [terms.md](terms.md).

## Context and Problem

See [problem.md](problem.md).

## Goal

1. Establish one consistent visual and interaction grammar across active chats, archived tasks, subagent detail headers, and Ant Design overlays.
2. Distinguish bare caller cancellation of journaled calls from real errors across storage, Operator API, and Web UI.
3. Enforce host-declared wait timeout limits transparently through the MCP `tools/list` schema and server-side validation across all managed drivers.

## Affected Scenarios

- Monitoring and stopping an active managed chat while subagents are running or waiting.
- Archiving, restoring, and permanently deleting managed chats and external sessions from the detail header and sidebar.
- Inspecting and stopping a running or settled subagent in the Session Detail pane without accidental navigation clicks.
- Observing `subagent_wait` calls that complete, time out on Subfleet's deadline, are canceled by the caller, or fail with a real error.
- Running long subagent waits inside managed chats hosted by drivers with finite per-call MCP tool timeouts (Antigravity ACP, Codex, Pi).

## Scope and Non-Scope

### In Scope

- Web Workbench header unification for `TaskHeader` (active managed, active external, archived managed, archived external), `ArchivedBar`, `SessionHeader`, branch stop controls, `TaskActivity` progress row, and `TranscriptView` toolbar.
- Theme alignment for Ant Design overlays (`Dropdown`, `Popconfirm`, `Popover`, `Modal`) in both dark and light modes.
- Explicit `canceled` state on journaled calls (`managed_calls`, `delegation.Action`, `WebAction` in TypeSpec/OpenAPI, and Web UI `Delegation` rendering).
- Universal driver-to-MCP wait timeout policy (`domain/delegation` policy, `usecase/execution` optional driver capability, `usecase/orchestrator` live binding, `usecase/mcp`, and `controller/mcp` per-session `tools/list` schema and validation), applied to Antigravity ACP (`150s`), Codex (`3540s`), and Pi (`3540s`).
- Documentation update in `docs/mcp-contract.md` and automated unit, integration, component, and end-to-end tests.

### Out of Scope

- Changing `subfleet watch` (TUI) transcript wait rendering.
- Adding new CLI flags or HTTP headers to `subfleet mcp` for external clients.
- Changing sidebar row overflow menus (`Chats.tsx` retains `TaskLifecycleMenu` for `Rename`, `Archive`/`Restore`, and `Delete permanently`, inheriting the aligned overlay theme).
- Retroactively rewriting historical `"context canceled"` diagnostics in SQLite.

## Requirements

### Functional Requirements

- [X] **FRQ.01 (Unified chat header actions and live progress):**
  - The right-hand action slot of `TaskHeader` contains only interactive 26 px controls (`↓ Latest` when scrolled, `Resume chat` / `Retry launch` when recoverable, `■ Stop` when stoppable, separated by a vertical divider from lifecycle controls) and never mixes non-interactive status pills with buttons.
  - Live execution status (`Preparing…`, `Sending…`, `Working…`, `Waiting for subagents…`) is shown exclusively in the bottom progress bar above the composer using one uniform muted color across all progress states.
  - Non-live terminal task states (`Stopped`, `Failed`, `Launch failed`, `Archived`) are displayed in the header metadata row under the title.
  - The header chat icon reflects active/waiting, stopped, failed, and ready states consistently without contradictory precedence between `working` and `waiting`.
- [X] **FRQ.02 (Direct lifecycle controls in active and archived headers):**
  - For mounted active tasks (both managed chats and external sessions), `TaskHeader` replaces the `…` dropdown menu with direct 26×26 framed icon buttons for `Archive` and `Delete permanently` (with descriptive tooltips and accessible labels).
  - For mounted archived tasks (both managed chats and external sessions), `TaskHeader` displays `Restore` (primary button with icon) and the same `Delete permanently` 26×26 icon button in the same top-right header action slot.
  - Clicking `Archive` on an idle task archives immediately with Undo; clicking `Archive` or `Delete permanently` on a task with active work opens `LifecycleModal` (`Stop & Archive` / `Stop & Delete`); clicking `Delete permanently` on an idle or archived task opens `ConfirmItemDelete` anchored to the header button with `Escape` returning focus to that button.
  - The bottom area of an archived task renders only a quiet read-only notice (`Archived chat · read-only` / `Archived session · read-only`) with no duplicate action buttons.
- [X] **FRQ.03 (Unified subagent detail header and quiet transcript utilities):**
  - Subagent detail collapses the separate middle `Stop session` row into the single header row and unifies `■ Stop` styling (square icon, 26 px height, danger tint) with the chat header's `■ Stop` button.
  - `[■ Stop] | [← Back]` sits at the top-right edge (preserving Fitts's law proximity to the right-hand Activity panel). Clicking `■ Stop` on a leaf subagent (no active descendants) opens a compact inline confirmation `Popconfirm` (`Stop this subagent?` -> `Cancel` / `Stop`, `Cancel` focused by default, `Escape` returns focus to the button) so an accidental click near `← Back` cannot immediately interrupt work (`ISS.27`); clicking `■ Stop` on a subagent with active descendants keeps the existing scope-review `Modal`.
  - Branch stop modals, errors, and retained-subagent feedback remain mounted continuously below the header even after the `Stop` button disappears, and state resets cleanly across sibling session switches.
  - Subagent status (`Running`, `Completed`, `Stopped`, `Failed`) and role tag appear in the header metadata strip, and the `Transcript` toolbar renders `Top`, `Latest`, and `Expand all` / `Collapse all` as quiet compact text-style controls.
- [X] **FRQ.04 (Consistent Ant Design overlay theming):**
  - Ant Design `Dropdown`, `Popconfirm`, `Popover`, and `Modal` surfaces, borders, text, hover states, and compact menu items align with Subfleet's `--sf-*` palette in both dark and light themes across all surfaces without altering non-overlay controls.
- [X] **FRQ.05 (Explicit canceled state for journaled calls):**
  - When a journaled call ends due to bare caller context cancellation (not a wrapped domain rejection such as `StartOutcomeUnknown` / `SendDeliveryUnknown`, not a typed/uncertain execution failure such as `execution.FailureError`, not a joined multi-error, and not daemon shutdown), Subfleet persists `canceled = true` with an empty `diagnostic`.
  - `WebAction` (verified `subagent_start`, `subagent_send`, and `subagent_wait` actions; managed workflow mutations share the storage rule without widening `WebAction`) exposes an optional `canceled?: boolean` field. Forward stream projection before the return cursor clears `canceled` alongside `returned`, `timed_out`, and `diagnostic`.
  - In the Web UI (`Delegation`), a canceled wait renders a muted non-error `Canceled` indicator (never red `Error` and never `Technical details: context canceled`) while retaining `Any/All · <timeout> · <N of M results>` inside its details. Real errors continue to render red `Error` with `Technical details`.
- [X] **FRQ.06 (Universal host-aware `subagent_wait` timeout policy):**
  - A domain-owned wait policy defines the default observation duration (`1800s`) and enforces an optional host upper bound (`MaxWait`): effective default is `min(1800s, MaxWait)`, and any explicit `timeout_seconds` must satisfy `0 < timeout_seconds <= MaxWait` (when bounded).
  - Any managed driver may declare its host's safe wait ceiling through a generic optional driver capability (Antigravity ACP: `150s`; Codex: `3540s`; Pi: `3540s`; unbounded drivers/external clients: none).
  - For a managed session with a host ceiling `N`:
    - `tools/list` dynamically advertises `subagent_wait.inputSchema.properties.timeout_seconds` with `default: min(1800, N)`, `maximum: N`, and matching parameter description.
    - Calling `subagent_wait` without `timeout_seconds` uses `min(1800, N)` and records that effective duration in `managed_calls.timeout_ns`.
    - Calling `subagent_wait` with `timeout_seconds > N` is rejected with an explicit invalid-argument error (no silent clamping).
  - Sessions without a host ceiling keep `default: 1800`, no `maximum`, and unchanged behavior.

### Non-Functional Requirements

- [X] **NRQ.01 (Clean Architecture and driver isolation):** Core wait timeout rules live in `internal/domain/delegation`; orchestration lives in `internal/usecase`; MCP schema/error translation lives in `internal/controller/mcp`; host timeout numbers live exclusively in their respective `internal/infra/driver/*` packages. Strict dependency inversion is preserved with no provider names or protocol quirks in shared or upper layers.
- [X] **NRQ.02 (Visual and responsive verification):** Rendered UI states (active waiting, working, idle, stopped, failed, archived, subagent detail running/settled, open delete popconfirm, open sidebar dropdown) are visually verified in a real browser in both dark and light themes at desktop and narrow viewports without clipped controls or shifted layouts.
- [X] **NRQ.03 (Verification performance):** Integration and end-to-end tests pass under `task check` without exceeding the 10% wall-time regression threshold over the pre-change baseline.

## Justification of Requirements

- `FRQ.01`–`FRQ.04` resolve `PRM.01` (`PRB.01`–`PRB.04`) by unifying header anatomy, status hierarchy, archive controls, and overlay theming.
- `FRQ.05` resolves `PRM.02` (`PRB.05`) by modeling bare caller cancellation separately from failure diagnostics.
- `FRQ.06` and `NRQ.01` resolve `PRM.03` (`PRB.06`) by introducing one universal, layer-clean wait-limit contract across all managed drivers.

## Critical Scenarios

- **SCN.01 (Active chat waiting on subagents):** Header right side shows only `■ Stop | [Archive] [Delete]` at 26 px; metadata shows `N active`; bottom progress bar shows `Waiting for subagents…` in muted tone with no duplicate `Waiting` pill in the header.
- **SCN.02 (Archived chat and archived external session):** Header right side shows `[Restore] [Delete]` in the same slot as active chat actions; metadata shows `Archived`; bottom area shows only a quiet read-only notice with no buttons. `Restore` focuses the editor/recovery action; `Delete` opens `ConfirmItemDelete` anchored to the header button, and `Escape` returns focus to that button.
- **SCN.03 (Active task lifecycle guards):** Clicking `Archive` or `Delete` in the header of a running chat opens `LifecycleModal` (`Stop & Archive` / `Stop & Delete`) with active counts and repository assurance.
- **SCN.04 (Subagent detail stop, leaf confirmation, and post-settlement feedback):** Running subagent header has one button row (`[■ Stop] | [← Back]` at top-right, no middle `Stop session` row) and quiet Transcript utility buttons. Clicking `■ Stop` on a leaf subagent opens an inline `Popconfirm` (defaulting focus to `Cancel`; `Escape` dismisses and returns focus to `Stop`) rather than stopping immediately; confirming stops the leaf; clicking `■ Stop` with active descendants opens the existing confirmation `Modal`. `stop.status` remains mounted below the header after `Stop` disappears and resets cleanly across sibling subagent navigation.
- **SCN.05 (Canceled vs timed-out vs failed calls):**
  - Bare caller `context.Canceled` on `subagent_wait`: persisted as `canceled = true, diagnostic = NULL`, returned as `WebAction{canceled: true}`, rendered as muted `Canceled` without `Technical details`.
  - Local `timeout_seconds` expiry: persisted as `timed_out = true, canceled = false`, rendered as amber `Timed out`.
  - Unknown session ID, `StartOutcomeUnknown.WithCause(context.Canceled)`, `execution.FailureError` wrapping cancellation, joined errors, or daemon shutdown (`BeginShutdown` / `errClosing`): persisted with `canceled = false, diagnostic = <error>`, rendered as red `Error` with `Technical details`.
- **SCN.06 (Managed driver wait timeout contract):**
  - Managed Antigravity ACP session (fresh, resumed, or reopened from an older saved record) advertises `timeout_seconds` `default: 150, maximum: 150` in `tools/list` (both before and after `HasSessions == true`), uses `150s` when omitted, persists `timeout_ns = 150s`, and rejects `timeout_seconds: 200` with an invalid-argument error.
  - Managed Codex and Pi sessions advertise `default: 1800, maximum: 3540`; unbounded sessions advertise `default: 1800` with no `maximum`.
- **SCN.07 (AntD overlay theming in dark and light modes):** Sidebar row `…` dropdown, header delete `Popconfirm`, workflow `Popover`, and lifecycle `Modal` match `--sf-surface`, `--sf-border`, `--sf-text`, and compact typography in both dark and light themes without altering non-overlay inputs or buttons.

## Open Questions

None. (`QST.01` resolved: `[■ Stop] | [← Back]` stays at top-right with an inline `Popconfirm` confirmation guard on leaf subagent `Stop`.)

## Technical Supplement

None. Technical design is specified in [solution.md](solution.md).

## References

- [problem.md](problem.md) — problem statement.
- [terms.md](terms.md) — feature terminology.
- [solution.md](solution.md) — technical solution.
- [plan.md](plan.md) — delivery and implementation plan.
- [mockup.html](mockup.html) — interactive conceptual UI mockup.
- [ISS.27](../../issues/web-session-back-stop/problem.md) — prior Back/Stop adjacency issue.
