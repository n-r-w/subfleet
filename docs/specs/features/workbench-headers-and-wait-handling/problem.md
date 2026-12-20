# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Web Workbench glossary](../web-workbench/terms.md), and the [Subfleet glossary](../../../terms.md).

## Context

Operators inspect and control managed chats, external orchestrator sessions, and delegated subagents in Web Workbench while orchestrators wait on child sessions through `subagent_wait`.

## Observed Problem

- PRM.01: Web Workbench headers, archived screens, subagent details, and overlays have inconsistent visual hierarchy, status placement, and control styling.
  - PRB.01: In active managed chats, a 19 px non-interactive `Waiting` pill sits directly beside the 26 px bordered `Stop` button and a borderless `…` overflow trigger (which turns into a blue-bordered box when opened), while the bottom progress indicator simultaneously renders `Working…` and the title icon checks `working` ahead of `waiting`.
  - PRB.02: Archived chats and external sessions move `Restore` and `Delete` to a bottom bar instead of the top-right header action slot used across active views, while active headers hide just two lifecycle commands (`Archive`, `Delete permanently`) behind a lone floating `…` button.
  - PRB.03: Subagent detail stacks three separate button tiers (`← Back` at top-right, `■ Stop session` alone on a separate middle row on the left, and bordered `↑ Top` / `↗ Expand all` buttons in a third toolbar below).
  - PRB.04: Ant Design overlays (`Dropdown`, `Popconfirm`, `Popover`, `Modal`) render in default neutral dark/light surfaces and oversized 13 px menu items that clash with Subfleet's slate palette and compact controls.
- PRM.02: Normal context cancellation of `subagent_wait` is persisted and rendered as an error.
  - PRB.05: When an in-flight `subagent_wait` ends due to caller context cancellation (user Stop/Steer, client disconnect, or host MCP timeout), `FinishCall` writes `"context canceled"` into `session_activity.diagnostic`, and the Web UI displays a red `Error` badge with `Technical details: context canceled`.
- PRM.03: Managed hosts with finite per-call MCP timeouts abort default `subagent_wait` calls before Subfleet's observation deadline.
  - PRB.06: `subagent_wait` advertises and defaults to 1,800 seconds (30 minutes). Antigravity ACP (`agy 1.6.1`) hardcodes a 180-second per-call timeout on ACP-injected `mcpServers` without accepting `timeoutSeconds` or resetting on `notifications/progress`, causing default waits to fail at 3m0s with `context deadline exceeded`. Codex and Pi managed bridges also configure finite 3,600-second MCP tool timeouts that are not reflected in the MCP contract.

## Affected Audience

- Operators inspecting and controlling managed chats, archived items, and subagents in Web Workbench.
- Orchestrators calling `subagent_wait` inside managed chats hosted by drivers with finite MCP tool timeouts.

## Evidence

- `web/src/components/TaskHeader.tsx`, `ArchivedBar.tsx`, `TaskLifecycleMenu.tsx`, `TaskActivity.tsx`, `SessionHeader.tsx`, `Stop.tsx`, `MonitorShell.tsx`, `TranscriptView.tsx`, `App.tsx`, `workbench.css`, `styles.css`.
- `internal/repository/execution/call.go`, `internal/usecase/mcp/call.go`, `internal/usecase/status/read.go`, `web/src/components/Delegation.tsx`.
- `internal/controller/mcp/turns.go`, `internal/infra/driver/acp/managed.go`, `internal/infra/driver/codex/launch/managed_bridge.go`, `internal/infra/driver/pi/launch/managed_extension.js`, and local inspection of `agy 1.6.1` (`cli/acp/mcp.FromConfig` and `mcpcore.(*McpClientSessionInstance).callToolMCP`).
- Prior issue `ISS.27` ([web-session-back-stop](../../issues/web-session-back-stop/problem.md)) established that `Back` and `Stop` in subagent details must remain spatially separated to prevent accidental stops during navigation.

## Impact

- HIGH: Misleading red errors on normal wait cancellations, repeated 3-minute MCP tool-call aborts in managed Antigravity chats, and visually fragmented headers across primary workbench views.

## Current State

- Active and archived task headers, subagent detail headers, and AntD overlays follow divergent layouts and palettes.
- `managed_calls` has `timed_out` but no `canceled` field; `context.Canceled` is flattened into `diagnostic`.
- `subagent_wait` statically registers `default: 1800` with no per-session host wait ceiling.

## Desired State

- Active chats, archived tasks, and subagent details share one consistent header grammar, compact direct lifecycle controls, unified `■ Stop` styling, single muted bottom progress bar, and Subfleet-themed AntD overlays, while preserving spatial safety between `Back` and `Stop` (`ISS.27`).
- Caller context cancellation is persisted and displayed distinctly as non-error `Canceled` without hiding genuine errors or uncertain side effects.
- Managed drivers declare host wait ceilings through one generic optional capability enforced via `domain/delegation`, `usecase/mcp`, and per-session MCP `tools/list` schema and validation.

## Problem Boundary

Covers Web Workbench headers/toolbars/overlays, call-journal cancellation representation and Operator API (`WebAction`), and managed-driver wait-timeout policy enforcement through MCP discovery and validation. Excludes `subfleet watch` (TUI) transcript wait rendering, new `subfleet mcp` CLI flags/HTTP headers for external clients, and retroactive rewriting of historical `"context canceled"` rows.

## Assumptions

- External Antigravity, Codex, Claude, and Pi clients continue managing their MCP timeouts in host config files via `subfleet setup`.

## Open Questions

None. Subagent detail keeps `[■ Stop] | [← Back]` at top-right (preserving Fitts's law proximity to the right-hand Activity panel and a single header action row) and adds an inline confirmation `Popconfirm` on leaf subagent `Stop` to preserve `ISS.27` safety against accidental interruption.
