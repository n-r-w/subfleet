# ISS.53: Driver-Boundary Tool Event Normalization

## Definitions

See [issue terms](terms.md).

## Context and Problem

See [problem statement](problem.md). [ISS.37](../subfleet-mcp-raw-tool-events/prd.md) establishes MCP identity, failure handling, diagnostic retention and visibility rules. This issue extends the separation of identity and content to all tools and addresses input fidelity without reopening those decisions.

## Goal

Consumers can present a tool call correctly from its normalized fields without knowing which backend produced it. Unknown formats may yield less specific labels, not invented identities or damaged inputs.

## Affected Scenarios

Operators scan grouped activity, inspect individual calls and revisit completed or failed work in managed chats and delegated session transcripts.

## Scope and Non-Scope

- All newly observed native and MCP tool calls, updates and results on supported paths: Pi RPC, Codex App Server, generic ACP, Antigravity ACP and Antigravity tmux. Includes persisted events, raw Operator history where available and Web Workbench live and reloaded views.
- No universal naming dictionary across products, retroactive history rewrite, full wire archive, new grouping UI or changes to tool execution. No new interpretation of ordinary messages, reasoning or arbitrary command output.

## Requirements

### Functional Requirements

- [ ] FRQ.01: Each driver must emit a tool name independent of the invocation when identity is known. A query, command, path or descriptive title must not stand in for that name. Provide the subject separately when available, preferring the actual target over a formatted copy. Preserve meaningful quotes and backslashes.
- [ ] FRQ.02: When the exact name is unknown, use a reliable operation category if available, otherwise a neutral tool label. Retain useful descriptive text as context when no better subject exists. Preserve genuine name-only titles when identifiable. Neither a fallback nor an ambiguous title establishes an MCP server or authorizes special handling or suppression.
- [ ] FRQ.03: A less informative update or result must not replace an established identity with a title or fallback. Later authoritative metadata may refine the identity of the same invocation. A missing input update must not erase known arguments or subject; an explicit replacement input is a new snapshot, including when empty.
- [ ] FRQ.04: Preserve the semantics of tool-owned argument objects through observation, persistence and raw history. Remove only recognized transport wrappers. Backend aliases may inform subject selection but must not rename, discard or merge third-party fields. Native field normalization must not lose distinct values. Existing display redactions and diagnostic retention rules still apply.
- [ ] FRQ.05: In Web Workbench, show the operation label and at most one copy of the subject in a collapsed call header. In existing group summaries, count repeated calls by operation and known server, not by subject. Keep individual calls and outcomes separate. Live and reloaded views must agree after the same updates.

### Non-Functional Requirements

- [ ] NRQ.01: Interpret backend-specific formats only inside the responsible driver or profile. Shared driver helpers may implement common protocol rules. Consumers may format, group and project normalized fields and interpret Subfleet's own operations, but must not parse backend titles, infer providers, repair wire escapes or decode backend envelopes. A new backend format must not require changes to those consumers.

## Justification of Requirements

- FRQ.01–FRQ.03 and FRQ.05 address PRM.01, including incomplete metadata and late updates. A specific label such as `search_web` is justified only by reliable identity evidence, not by the screenshot.
- FRQ.04 addresses PRM.02. Tool-owned names are data, even when they resemble backend aliases.
- NRQ.01 keeps both corrections at the boundary that understands the input. It does not require every future format to be recognized.

## Critical Scenarios

See [acceptance scenarios](scenarios.md), keyed by requirement.

## Open Questions

No product decision is required to apply the fallback. Before claiming an exact reproduction of PRB.01, verify the original title, kind, input shape and updates from a sanitized event sample. The illustrative search scenario is not a captured protocol fixture.

## References

- [ISS.37 requirements](../subfleet-mcp-raw-tool-events/prd.md#requirements)
- [Issue register](../issues.md)
