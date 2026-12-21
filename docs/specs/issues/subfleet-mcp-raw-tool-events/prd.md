# ISS.37: Canonical Subfleet MCP Tool Normalization, Deduplication, and Compact Workflow Read Rows

## Definitions

- **Canonical MCP tool identity**: a normalized `(tool_server, tool_name)` pair emitted by a backend driver without client-specific wire prefixes, titles, or wrapper arguments whenever the backend protocol supplies server identity or an unambiguous namespace (for example, `tool_server = "subfleet"`, `tool_name = "workflow_transition"`).
- **Subfleet MCP tool**: an MCP tool call whose canonical `tool_server` equals `"subfleet"` (`init`, `subagent_*`, `workflow_*`).
- **Foreign MCP tool**: an MCP tool call whose canonical `tool_server` is non-empty and not `"subfleet"` (for example, `tool_server = "github"`, `tool_name = "create_issue"`).
- **Structured workflow lifecycle event**: a durable workflow mutation (`initial_workflow`, `activate`, `transition`, `replace`, `exit`) recorded by Subfleet in `workflow_events`.
- **Verified delegation action**: a server-journaled delegation call (`subagent_start`, `subagent_send`, `subagent_wait`) rendered as a structured delegation entry.
- **Compact structured workflow read row**: a workflow-styled timeline or transcript row summarizing a read-only Subfleet workflow call (`workflow_inspect`, `workflow_find`, `workflow_list`) without raw client prefixes.

## Context and Problem

See [problem.md](problem.md).

In addition to the observed symptoms in `problem.md`, static investigation established two further root causes:

1. In managed chat timelines, mutating Subfleet workflow calls can produce up to three separate entries for one operation: the structured `workflow_events` row, generic tool rows sourced from `managed_calls` (because workflow mutations are journaled in `managed_calls` for turn-epoch tracking and the timeline query exposes non-delegation call-journal phases), and the backend driver's native tool observation in `managed_events`.
2. Beyond transcript MCP name parsing, two additional backend-specific leaks exist in shared layers: Codex `fileChange` `changes` array parsing is duplicated in both the Go file-link extractor and the React link renderer, and shared YAML configuration loading encodes backend-specific profile support and defaulting rules instead of delegating them to registered backend decoders.

## Goal

Ensure every driver emits canonical MCP server and tool identity (where available) and lossless normalized results at the driver boundary, remove backend-specific parsing and policy leaks from upper and shared layers, suppress redundant successful raw Subfleet MCP rows whenever a structured workflow or delegation record already represents the operation (preserving failures and operator diagnostics), and present read-only Subfleet workflow calls as compact structured workflow rows consistently across Web Workbench and TUI watch.

## Affected Scenarios

- Operator inspects a delegated subagent transcript in Web Workbench (snapshot, session patch stream, and task-driven refresh) after workflow mutations, workflow reads, delegation calls, or foreign MCP calls.
- Operator inspects a managed chat timeline in Web Workbench (snapshot, backward pagination, and live SSE stream) after workflow mutations, workflow reads, delegation calls, or foreign MCP calls.
- Operator inspects a session transcript in `subfleet watch` (TUI) over raw Operator event history.
- Operator clicks file links generated from Codex `fileChange` tool calls in Web Workbench transcripts.
- Operator configures backends with omitted, blank, valid, or unsupported `profile` fields in Subfleet YAML configuration.

## Scope and Non-Scope

**In scope:**
- Canonical `tool_server` + `tool_name` normalization, MCP `isError` failure propagation, lossless normalized result extraction, and clean pending-vs-terminal tool finality across all runtime drivers (`codex_app_server`, `pi_rpc`, `acp` with `antigravity` and `generic` profiles, and `tmux_session` with `antigravity` profile).
- Durable persistence and Operator/Web API propagation of canonical `tool_server` and optional normalized tool output without deleting or overwriting raw diagnostic evidence.
- Single-owner server-side correlation and suppression of redundant raw Subfleet MCP rows (both native driver observations and routine workflow call-journal chatter) in subagent transcripts, managed chat timelines, and `subfleet watch`, while preserving failed calls, unmatched calls, and operator-side workflow failure diagnostics.
- Rendering read-only Subfleet workflow calls (`workflow_inspect`, `workflow_find`, `workflow_list`) as compact structured workflow rows without raw prefixes in Web Workbench (subagent transcripts and managed chat timelines) and `subfleet watch`.
- Removing confirmed shared-layer backend leaks identified in the codebase audit: transcript client-prefix/envelope parsing, Codex `fileChange` `changes` parsing in Go/React file-link code (preserving existing transcript file-link behavior without expanding managed tool-argument link scope), and backend-specific profile validation/defaulting in shared config loading.
- Retiring the obsolete `LegacyToolSeq` read-time cutoff mechanism.

**Out of scope:**
- Refactoring `tmux`-specific `AttachHint` (`socket_path`, `pane_id`) and `pane_screen` diagnostic fields out of shared execution and Operator API contracts (proposed for `docs/tech-debt.md` because no second attachable terminal driver exists and complete terminal diagnostics remain required).
- Host-client-specific setup installers (`internal/usecase/setup/*`), host-client inbound hook adapters (`internal/controller/hook/*`), and Codex host-only policy (`internal/pkg/codexpolicy`), which are dedicated per-host integrations rather than shared execution logic.
- Adding file-link generation to managed chat tool-argument JSON blocks (managed chat file links remain scoped to messages and tool text output).

## Requirements

### Functional Requirements

- [X] FRQ.01: Every runtime driver (`codex_app_server`, `pi_rpc`, `acp`/`antigravity`, `tmux_session`/`antigravity`) must normalize MCP tool calls and tool results at the driver boundary into canonical `tool_server` and `tool_name` fields whenever the backend protocol supplies structured server metadata or an unambiguous wire namespace, propagating `(tool_server, tool_name)` onto both pending call and terminal result events. For Antigravity, `subfleet_<8 lowercase ASCII hex digits>` is canonicalized to `subfleet` only for exact Subfleet tool names in a qualified lazy wrapper or eager namespace. When server identity is absent or ambiguous (including Generic ACP without server metadata, title-only Antigravity fallbacks, or ambiguous foreign delimiter names), `tool_server` must remain empty rather than guessing a server.
- [X] FRQ.02: Drivers must distinguish non-terminal progress updates from terminal tool results, preserve complete raw diagnostic text in storage and raw Operator API, extract normalized MCP payload text into a separate optional field when unwrapping backend-specific result envelopes differs from raw text, and combine native failure with MCP-level `isError: true` into canonical `Failed = true` at the driver boundary.
- [X] FRQ.03: Upper and shared layers (`internal/usecase/`, `internal/repository/`, `internal/controller/`, `web/`) must classify Subfleet MCP calls solely from canonical `tool_server == "subfleet"` and exact canonical `tool_name`, with zero client-specific prefix, separator, title, wrapper-argument, or Pi-envelope parsing.
- [X] FRQ.04: Foreign MCP tools (`tool_server != ""` and `tool_server != "subfleet"`) and tools with unknown server (`tool_server == ""`) must never be classified as Subfleet MCP operations or suppressed; foreign MCP tools with known `tool_server` must render as ordinary tool rows with clean `<tool_server>/<tool_name>` display names.
- [X] FRQ.05: In subagent transcripts (Web Workbench snapshot, session patch SSE stream, and `subfleet watch`), raw Subfleet calls for `workflow_activate`, `workflow_transition`, and `workflow_exit` must be correlated 1-to-1 within the same turn against structured workflow lifecycle events using canonical operation and non-conflicting discriminating fields (such as `run_id`, `to` stage, `revision`, `workflow_id`) with group recomputation on updates so late failures or reversed completion order release and reassign matches cleanly; matched non-failed calls must be hidden while failed (`Failed == true`) and unmatched calls remain visible.
- [X] FRQ.06: In subagent transcripts within Web Workbench (both `GetSessionDetail` and direct `?session=<id>` patch streams), raw Subfleet calls for `subagent_start`, `subagent_send`, and `subagent_wait` must be correlated 1-to-1 within the same turn against verified delegation actions (preferring settled successes and non-conflicting target/session IDs, recomputing on updates) so matched non-failed rows are hidden while failed and unmatched calls remain visible; non-action Subfleet tools (`init`, `subagent_list`, `subagent_status`, `subagent_stop`) must render as structured subagent rows without raw prefixes or exposing `orchestrator_token`; in `subfleet watch` (where verified actions are not streamed), all canonical Subfleet delegation calls must render as structured subagent rows.
- [X] FRQ.07: In managed chat timelines (snapshot, backward pagination, and live SSE stream), server-side projection must be the single owner of visibility decisions:
  1. Routine workflow call-journal phases (`tool_call`, `tool_effect`, successful or purely canceled `tool_result`) in `managed_calls` must not appear as generic tool rows, while failed workflow call-journal completions carrying an operator-side diagnostic (and no committed lifecycle effect) must remain visible as diagnostics (avoiding duplication when paired with a failed native observation).
  2. Native Subfleet `managed_events` for `workflow_activate`, `workflow_transition`, `workflow_exit`, `subagent_start`, `subagent_send`, and `subagent_wait` must be suppressed (`hidden: true`) only when matched 1-to-1 within the same attempt against a committed counterpart (`tool_effect` for workflow mutations, `managed_calls` for verified delegation) and not failed; previously streamed pending rows must retract cleanly once matched, and failed or unmatched rows must remain visible with their full arguments recovered even across page boundaries (with `orchestrator_token` redacted from displayed arguments).
  3. Visible Subfleet `init` and `subagent_*` calls must render as structured subagent rows, including failed and unmatched delegation attempts. Initialization remains visible even with empty arguments. Do not display credentials or duplicate raw payloads; preserve complete failure diagnostics as details.
- [X] FRQ.08: Read-only Subfleet workflow calls (`workflow_inspect`, `workflow_find`, and `workflow_list`) must render as compact structured workflow rows (using the workflow entity icon, clean human-readable summary without raw `mcp__subfleet__` prefixes, and expandable structured details with raw-result fallback only when unparseable) consistently in Web Workbench subagent transcripts, Web Workbench managed chat timelines, and `subfleet watch`, while clearly indicating pending and failed states without repeating status words. Human-facing workflow views must omit internal technical mechanics (`run_id`, `revision`) from both collapsed headers and expanded detail views (retaining them in durable storage and raw Operator API). Expanded tool arguments in both managed chat timelines and subagent transcripts must use the same structured key-value presentation rather than raw top-level JSON object dumps.
- [X] FRQ.09: Durable storage (`session_events`, `managed_events`) and the raw Operator session history endpoint (`/api/v1/sessions/{id}/events`) must retain complete raw tool events (including `tool_server`, raw `text`, optional normalized output, and failures) without deleting or overwriting operator diagnostics.
- [X] FRQ.10: Codex `fileChange` tool calls must expose canonical file path arguments (`paths`) alongside operation metadata (`changes`) at the Codex driver boundary, and shared Go/React file-link extraction and rendering must remove all Codex-specific `changes` array parsing while preserving clickable transcript file links for Codex file changes.
- [X] FRQ.11: Shared configuration loading (`internal/config/`) must keep runtime driver registration and blank-profile rejection intact while delegating profile support, requirement, and omission-defaulting rules to each registered `DriverConfigDecoder`.

### Non-Functional Requirements

- [X] NRQ.01: Managed chat snapshot pagination (`before`/`limit`), live SSE streaming, and direct session patch streaming must converge to the same visible rows without empty-page pagination stalls, missing older rows, lost failed-call arguments, or flickering duplicates.
- [X] NRQ.02: Raw Operator API history (`/api/v1/sessions/{id}/events`) and Web API contracts must remain generated from TypeSpec (`api/operator/main.tsp`) via `task generate`.
- [X] NRQ.03: End-to-end integration tests must verify canonical normalization, duplicate suppression, failure and diagnostic retention, compact workflow read rows, pagination/SSE parity, and foreign MCP isolation across the full daemon-to-API pipeline without exceeding existing `task check` wall-time limits.

## Justification of Requirements

- `FRQ.01`–`FRQ.04`: Close `PRM.02` (`PRB.04`) while ensuring lossless diagnostics, clean driver finality, and strict foreign-server isolation without speculative delimiter splitting.
- `FRQ.05`–`FRQ.07`, `NRQ.01`: Close `PRM.01` (`PRB.01`, `PRB.03`) across subagent transcripts, direct session streams, managed chat timelines, and `subfleet watch`, including the `managed_calls` workflow-journal duplicate path, operator failure diagnostic preservation, and `LegacyToolSeq == 0` regression.
- `FRQ.08`: Closes `PRB.02` and resolves `problem.md` `QST.01` by rendering read-only Subfleet workflow calls as compact structured workflow rows.
- `FRQ.09`: Preserves complete operator diagnostics in durable storage and raw Operator API per project visibility rules.
- `FRQ.10`–`FRQ.11`: Close the remaining confirmed shared-layer backend leaks (`fileChange` `changes` parsing and shared config profile switch) from the codebase-wide audit requested in `problem.md`.
- Omitted from `problem.md` broad audit scope: `tmux` `AttachHint` / `pane_screen` shared contracts are proposed for `docs/tech-debt.md` rather than refactored here because their coupling is bounded and no second attachable terminal driver exists.

## Critical Scenarios

- SCN.01 (Subagent transcript workflow mutation dedup): Given a new delegated session (Codex, Pi, Antigravity ACP, Antigravity tmux), when the subagent executes `workflow_transition` and succeeds, Web Workbench session detail, direct `?session=<id>` SSE stream, and `subfleet watch` display only the structured workflow transition row and hide the raw Subfleet tool call; raw `/api/v1/sessions/{id}/events` retains complete raw events with `tool_server: "subfleet"` and `tool: "workflow_transition"`.
- SCN.02 (Failed Subfleet workflow mutation & operator diagnostic retained): Given a delegated session or managed chat, when `workflow_transition` fails (revision conflict, invalid ground, schema error returning MCP `isError: true`, or post-admission daemon error with or without a driver echo), no workflow lifecycle row is created and the failure diagnostic remains visible with failure styling and original arguments.
- SCN.03 (Managed chat workflow mutation dedup across snapshot, pagination, and SSE): Given an active managed chat calling `workflow_activate` (fresh and replace), `workflow_transition`, or `workflow_exit`, neither routine `managed_calls` rows nor native `managed_events` rows duplicate the structured workflow row(s) on initial snapshot, backward pagination (`limit=1` and `limit=2`), or live SSE (call-first and effect-first arrival orders).
- SCN.04 (Managed chat and transcript delegation dedup): Given a managed chat or delegated orchestrator calling `subagent_start`, `subagent_send`, or `subagent_wait`, Web Workbench (including direct `?session=<id>` stream) shows only the verified `Delegation` row on success while keeping failed or unmatched calls visible as structured subagent rows (with call arguments recovered even across page splits); `subfleet watch` renders canonical structured subagent rows without raw prefixes.
- SCN.05 (Compact workflow read rows & consistent structured details): Given a subagent or managed chat calling `workflow_inspect` (active run, exited run, pending, failed, unparseable fallback), `workflow_find` (0 runs, 1 run, multiple runs, failed), `workflow_list`, or an ordinary/foreign tool with arguments, Web Workbench (both transcript and managed timeline) and `subfleet watch` render compact structured workflow rows matching [ui-mockup.html](ui-mockup.html) without raw `mcp__subfleet__` prefixes and without opaque `run_id` or `revision` in either collapsed or expanded UI views, and render ordinary/foreign tool arguments consistently as structured key-value rows across both surfaces. Managed timelines also show structured setup, discovery, status, and stop rows, without rendering the setup credential or duplicating parsed results.
- SCN.06 (Foreign and ambiguous MCP isolation): Given a session calling a foreign MCP tool (for example, Codex `server="other", tool="subagent_start"`, Pi `mcp__other__workflow_exit`, Antigravity lazy `ServerName="pi-workflows", ToolName="workflow_transition"`, or ambiguous eager/title-only call without unambiguous server identity), upper layers never hide or reclassify it as a Subfleet workflow/delegation row; known foreign MCP tools display cleanly as `<server>/<tool>`.
- SCN.07 (Repeated same-tool calls with mixed outcomes and late failure): Given one turn/attempt executing two `workflow_transition` calls (A and B) where one fails and one succeeds in either completion order (including tentative pending match followed by late failure), recomputation hides only the succeeded call and keeps the failed call visible.
- SCN.08 (Lossless Pi & Codex envelope handling): Given Pi managed turns with `tool_execution_start` (with args), `tool_execution_update` (partial), `tool_execution_end`, and `message_end` (`details` + `content`), and Codex `mcpToolCall` with both native error and JSON `result` (`isError: true`), raw Operator history retains full original evidence while Web/watch render one clean settled row per invocation.
- SCN.09 (Codex file-change links without shared `changes` parser): Given a Codex `fileChange` tool call editing multiple files (including quoted/escaped paths), clickable transcript file links are generated and rendered via canonical `paths` arguments, while an unrelated tool with a `changes` JSON array is not specially parsed as file paths.
- SCN.10 (Backend-owned profile config validation): Given YAML backend definitions for `pi`, `codex`, `tmux`, and `acp` with omitted, empty/whitespace, valid, and unsupported `profile` fields alongside actual agent definitions, configuration load and reload produce identical diagnostics, defaults (`acp` -> `generic` on omission only), and runtime driver kinds.
- NRQ.02: no scenario. Verified by `task generate` producing clean generated Go/TS code with zero diff drift.
- NRQ.03: no scenario. Verified by `task check` execution and wall-time comparison.

## Open Questions

No open questions. (`workflow_list` is included in the compact workflow read row set; `tmux` `AttachHint` / `pane_screen` generalization is deferred to `docs/tech-debt.md`.)

## Technical Supplement

None. Detailed architecture and data flows are documented in [solution.md](solution.md).

## References

- [Problem Statement](problem.md)
- [Technical Solution](solution.md)
- [UI Conceptual Mockup](ui-mockup.html)
- [Issue Register](../issues.md)
