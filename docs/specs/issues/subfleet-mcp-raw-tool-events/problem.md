# ISS.37: Subfleet MCP calls appear as raw tool rows and duplicate structured workflow and delegation events

[Issue register](../issues.md)

## Key definitions and abbreviations

**Subfleet MCP tool calls** are MCP invocations targeting the Subfleet server itself (`workflow_*`, `subagent_*`, `init`), which different CLI backends encode using different client-specific naming conventions (for example `mcp__subfleet__workflow_transition`, `mcp_subfleet_workflow_transition`, `MCP Tool subagent_start`, or separate `server`/`tool` fields).

## Context

When a managed chat or delegated subagent calls Subfleet's own MCP tools, Subfleet records structured domain events (such as `WorkflowEvent` transitions or verified `delegation` actions) alongside the underlying raw tool call and tool result emitted by the backend driver.

## Observed Problem

- PRM.01: Raw Subfleet MCP tool calls leak into subagent transcripts and managed chat timelines, duplicating structured workflow/delegation entries and exposing raw internal tool names.
  - PRB.01: In a subagent transcript for any new session (`LegacyToolSeq == 0`), a successful `mcp__subfleet__workflow_transition` appears as a raw tool row directly above the structured `subagent-coding · Stage changed · prepare → implement` workflow card.
  - PRB.02: Read-only workflow MCP calls such as `mcp__subfleet__workflow_inspect` (and `workflow_find`) appear as raw tool rows exposing internal `mcp__subfleet__*` names and `run_id` arguments.
  - PRB.03: In managed chat timelines, `managed_events` rows are returned without suppressing raw Subfleet MCP tool calls, causing raw `tool_call`/`tool_result` rows to appear alongside structured workflow and delegation entries.
- PRM.02: Backend-specific MCP tool name parsing leaks into the `usecase` layer instead of staying in the drivers.
  - PRB.04: `internal/usecase/transcript/workflow.go` and `subagent.go` strip backend-specific prefixes and separators (`"Run "`, `"MCP Tool "`, `"execute"`, `mcp__`, `mcp_`, `:`, `/`, `.`, `args["ToolName"]`) even though drivers such as Codex (`mcpToolCall.server` + `tool`) and Antigravity ACP (`ServerName` + `ToolName`) already know the canonical server and tool names natively.

## Affected Audience

Operators inspecting subagent transcripts and managed chat timelines in Web Workbench (and any other Operator API / TUI consumer).

## Evidence

- In [tool.go](../../../../internal/usecase/transcript/tool.go#L13-L18), `Projector.toolOps` returns empty `subagentOp` and `workflowOp` whenever `ev.Seq > p.legacyToolSeq`. Because [service.go](../../../../internal/usecase/webmonitor/service.go#L153) and [stream.go](../../../../internal/usecase/webmonitor/stream.go#L105) call `VerifiedAfter(record.LegacyToolSeq)` and new sessions have `LegacyToolSeq == 0`, `workflowToolOp` is disabled for all new sessions, so [workflowEvent](../../../../internal/usecase/transcript/workflow.go#L83-L111) never matches `meta.workflowOp` and never hides raw `workflow_activate`, `workflow_transition`, or `workflow_exit` tool rows.
- Read-only workflow MCP tools (`workflow_inspect`, `workflow_find`) are not classified in [workflowToolOp](../../../../internal/usecase/transcript/workflow.go#L43-L45) or [subagentToolOp](../../../../internal/usecase/transcript/subagent.go#L49-L68).
- In [task_activity.go](../../../../internal/repository/inspection/task_activity.go#L176-L183), all `managed_events` (`m.id IS NOT NULL`) are emitted directly into the managed chat timeline with no Subfleet MCP tool suppression.
- Drivers already have native MCP server/tool structure (Codex in [turn_settled.go](../../../../internal/infra/driver/codex/settlement/turn_settled.go#L425-L429), Antigravity ACP in [tools.go](../../../../internal/infra/driver/acp/antigravity/tools.go#L68-L82), Pi in [managed_stream.go](../../../../internal/infra/driver/pi/submission/managed_stream.go#L115)), yet upper layers still reverse-engineer backend prefixes.

## Impact

MEDIUM. Transcripts and managed chat histories contain noisy duplicate entries and raw internal `mcp__subfleet__*` tool names that obscure the actual workflow and delegation narrative.

## Current State

- Subagent transcripts show duplicate raw `workflow_*` tool rows next to structured workflow cards for all new sessions, plus raw `workflow_inspect`/`workflow_find` rows.
- Managed chat timelines show raw `mcp__subfleet__*` tool rows without suppression.
- Client-specific MCP tool naming normalization is duplicated in `internal/usecase/transcript/`.

## Desired State

- Each driver normalizes MCP tool calls at the driver boundary into a canonical domain representation (server name + canonical tool name without client-specific wire prefixes).
- Upper layers (`usecase/transcript`, `usecase/webmonitor`, `repository/inspection`) classify Subfleet MCP calls solely from canonical domain fields, without parsing client-specific tool-name prefixes or wrappers.
- Both subagent transcripts and managed chat timelines suppress successful raw Subfleet MCP calls when a corresponding structured workflow or delegation event exists (preserving failed raw calls for diagnostics).
- Read-only Subfleet workflow calls (`workflow_inspect`, `workflow_find`) follow an explicit, consistent display or suppression policy across both transcripts and managed chats.
- A codebase-wide audit of upper/shared layers (`internal/usecase/`, `internal/repository/`, `internal/controller/`, `web/`) identifies and eliminates any other cases where backend- or client-specific logic (such as provider tool names, wire prefixes, protocol quirks, or payload parsing) leaks out of the drivers into application business logic.

## Problem Boundary

Driver-level canonical MCP tool normalization (`internal/infra/driver/*`), `execution.Progress` / persistence contract, Subfleet MCP tool projection/suppression in both subagent transcripts and managed chat timelines, and a targeted architectural audit for other backend-specific leaks into upper application layers. Non-Subfleet MCP tools remain ordinary tool calls (with clean canonical names).

## Open Questions

- QST.01: Should successful read-only Subfleet workflow calls (`workflow_inspect`, `workflow_find`) be hidden as internal noise (keeping only failures), or rendered as compact structured workflow rows without raw `mcp__subfleet__` prefixes?
