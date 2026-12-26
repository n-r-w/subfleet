# Technical Solution: ISS.53 Tool Event Normalization

## Problem Statement

See the [problem](problem.md), [requirements](prd.md) and [acceptance scenarios](scenarios.md). A display title need not identify an operation, and argument names need not belong to the transport.

## Proposed Solution

Resolve ACP titles at the point where the profile has interpreted the peer's fields but the driver has not yet published a call. Keep transport-specific argument handling inside Antigravity. No backend parser runs in history readers or the UI.

### Folder structure

The layout is unchanged. Within `internal/infra/driver/acp/updates`, `title.go` holds the call payload and per-invocation identity rules. The two Antigravity profiles continue to share `internal/infra/antigravity/mcptool`.

### Data Models

The ACP coalescer retains the first meaningful category separately from the tentative name for the lifetime of a call. This lets a later input reveal that the original title was a target. The domain model and stored event schema do not change.

### Programming Interfaces

The existing ACP profile callbacks receive the previous call's MCP classification on patches. They can therefore handle a replacement argument object even if the peer does not repeat the title or wrapper. No public API or driver interface changes.

### Contracts

The driver publishes the best available operation label in `execution.Progress.Tool` and the target in `Subject`. A fallback label does not establish `ToolServer`. Arguments remain separate from the preview. [ISS.37](../subfleet-mcp-raw-tool-events/prd.md#requirements) continues to govern canonical MCP identity, results and visibility.

### Behavior and Configuration

- For native ACP calls, an identifier-shaped title is a candidate name. A matching subject or file basename disproves that candidate, including when input arrives later. Descriptions provide context only if a better target is missing. Without a name, use the category, or `tool` for missing or catch-all categories. Ignore progress titles as native name replacements.
- Antigravity interprets native command and target keys. An execute title can itself be the command before input arrives. A known `run_command` title remains an operation. Neither profile translates an English title suffix into a presumed search tool.
- Antigravity ACP and tmux unwrap recognized MCP inputs without promoting aliases inside tool-owned arguments. A nested tool name and argument object alone are insufficient evidence of a wrapper. Native alias promotion moves a field only into a free slot. Competing values survive.
- The existing Web Workbench grouping and preview logic uses the resulting fields. No settings change.

## Performance and Resource Considerations

One additional category string per active ACP tool state and a title check on native starts. No new I/O, network round trips or persistent indexes.

## Rollout and Data Migration

New observations use the updated rules after daemon restart. There is no migration or reinterpretation of old events.

## Security Considerations

Display redaction and server-based Subfleet classification remain unchanged. Argument keys that resemble native aliases do not confer server identity.

## Overengineering and Overspecification Considerations

- Complexity: keeping the category across patches avoids a second parser or a new identity field in every consumer.
- Overall assessment: the change is local to drivers; it does not attempt to understand arbitrary opaque text.
- Implementation discretion: peer-specific recognition can evolve with observed formats. An isolated word without supporting metadata can still be ambiguous.

## Open Questions

No rollout decision is pending. See the [reproduction limit](prd.md#open-questions).

## References

- [ACP lifecycle case](../../../../tests/cases/drivers/acp/antigravity_lifecycle.jsonc)
- [Antigravity tmux history case](../../../../tests/cases/drivers/antigravity/tools.jsonc)
