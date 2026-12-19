# ISS.28: Flat thinking rows shift icons, text and timestamps

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

Flat rows show short thoughts directly. Expandable rows reserve a leading disclosure control.

## Context

Short thoughts and expandable tool calls alternate throughout an active conversation.

## Observed Problem

- PRM.01: Flat thinking rows shift icons, text and timestamps.
  - PRB.01: Read a short thought between two tool calls. The bulb and text move toward the left while the timestamp moves toward the right. The next tool row shifts back.

## Affected Audience

Operators scanning mixed tool and thinking activity.

## Evidence

The screenshot shows two displaced timestamps. A desktop render showed an 8 px offset between corresponding icon and timestamp positions on flat and expandable thoughts.

## Impact

LOW. Frequent changes in alignment make the activity feed harder to scan and compare by time.

## Current State

The flat article and the nested summary have different combined padding and disclosure spacing.

Relevant sources:

- [`web/src/components/History.tsx`](../../../../web/src/components/History.tsx#L103-L132)
- [`web/src/workbench.css`](../../../../web/src/workbench.css#L391-L422)
- [`web/src/workbench.css`](../../../../web/src/workbench.css#L480-L517)

## Desired State

Icons, text starts and the time column align for sibling rows regardless of expansion capability.

## Problem Boundary

Sibling activity rows at the same nesting depth. Intentional subagent indentation remains meaningful.

## Assumptions

The measured offset applies to the observed layout, not a universal correction value.

## Open Questions

None.
