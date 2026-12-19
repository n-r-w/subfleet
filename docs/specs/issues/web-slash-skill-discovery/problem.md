# ISS.32: The slash menu omits skills available in the active assistant

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

A skill is a named instruction set offered by an assistant. A standalone command performs an operation; invoking a skill can instead start a model turn.

## Context

An operator uses the slash menu to discover what the active session offers.

## Observed Problem

- PRM.01: The slash menu omits skills available in the active assistant.
  - PRB.01: An operator with skills installed opens the slash menu in a managed Pi chat. Commands are visible, but searching for a known skill or typing its prefix offers no corresponding entry.

## Affected Audience

Operators relying on assistant-provided skills in managed chats.

## Evidence

Pi 1.10.0 exposes skill entries through get_commands. The managed registry publishes extension commands but explicitly excludes skills and templates. See [RM18](../../../roadmap.md#rm18planned-skill-discovery-and-invocation-in-the-web-workbench-slash-menu).

## Impact

MEDIUM. Users need to remember native syntax or leave the Workbench to discover what the assistant offers.

## Current State

The menu combines local commands with published session commands. Missing menu entries do not establish that manually typed skill invocation fails.

Relevant sources:

- [`internal/infra/driver/pi/submission/managed_session.go`](../../../../internal/infra/driver/pi/submission/managed_session.go#L321-L378)
- [`web/src/components/commands.ts`](../../../../web/src/components/commands.ts)
- [`web/src/components/Composer.tsx`](../../../../web/src/components/Composer.tsx#L65-L109)

## Desired State

Operators can find supported skills by name, understand their purpose and use one with a message.

## Problem Boundary

Discovery and invocation for the active assistant. No skill authoring, installation or assumption that every provider uses Pi syntax.

## Assumptions

Catalog availability and invocation semantics for other assistants need separate verification.

## Open Questions

None.
