# ISS.27: Back and Stop are adjacent in subagent details

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

Back changes the view. Stop interrupts the selected branch and can affect descendants.

## Context

The session header is used both to navigate back to the parent conversation and to control running work.

## Observed Problem

- PRM.01: Back and Stop are adjacent in subagent details.
  - PRB.01: An operator opens a running subagent and moves to return to the parent chat. The adjacent red Stop button is within a small pointer movement of Back. A click on a leaf session can interrupt work immediately.

## Affected Audience

Operators inspecting active subagents from the parent task.

## Evidence

The reported screen shows both controls grouped on the right. The stop handler asks for scope confirmation when descendants exist, but otherwise submits directly.

## Impact

HIGH. A navigation mistake can interrupt active work. A color difference does not prevent a targeting error.

## Current State

Both actions share the same header action group. Stop availability changes with session state.

Relevant sources:

- [`web/src/components/MonitorShell.tsx`](../../../../web/src/components/MonitorShell.tsx#L265-L295)
- [`web/src/components/SessionHeader.tsx`](../../../../web/src/components/SessionHeader.tsx#L49-L70)
- [`web/src/components/Stop.tsx`](../../../../web/src/components/Stop.tsx#L94-L116)

## Desired State

Returning to the chat is spatially distinct from stopping work and remains in a predictable position.

## Problem Boundary

The subagent detail header, including narrow layouts. No change to stop scope, permissions or confirmation policy is implied.

## Assumptions

This is a demonstrated placement risk, not a report of an actual accidental stop.

## Open Questions

None.
