# ISS.21: The composer does not explain why Steer becomes Queue

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

The sending preference is global. The action available now depends on the selected chat and its current capabilities.

## Context

The header preference persists when the operator changes chats.

## Observed Problem

- PRM.01: The composer does not explain why Steer becomes Queue.
  - PRB.01: An operator selects Steer in settings, switches to a working chat and sees Queue next to the draft. Settings explain the general fallback but do not say why this chat cannot be guided now.

## Affected Audience

Operators switching between chats with different sending capabilities.

## Evidence

The reported screen shows different labels in settings and the composer. The composer checks support separately from temporary availability and image eligibility.

## Impact

MEDIUM. A time-sensitive correction can reach the assistant only after the work it was meant to change.

## Current State

An unsupported route uses Queue. A supported but currently unavailable action can instead be disabled.

Relevant sources:

- [`web/src/components/TopBar.tsx`](../../../../web/src/components/TopBar.tsx#L101-L112)
- [`web/src/components/Composer.tsx`](../../../../web/src/components/Composer.tsx#L109-L139)

## Desired State

The effective delivery time and reason are apparent before submission, without reopening settings.

## Problem Boundary

Applies across providers. Enabling Pi steering itself is [ISS.20](../pi-managed-steering/problem.md).

## Assumptions

No additional assumptions.

## Open Questions

None.
