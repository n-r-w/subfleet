# ISS.36: The chat scrollbar track looks cut off at both ends

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

The **track** is the strip along which the movable **thumb** travels. The reported problem concerns the track, not the thumb’s position.

## Context

The managed chat timeline occupies the space between the chat header and the message composer. The Changes pane can sit directly beside it.

## Observed Problem

- PRM.01: A contrasting vertical strip ends abruptly at the top and bottom of the chat history.
  - PRB.01: In the dark theme, open a long conversation beside Changes and scroll to the latest reply. The gray track starts flush against the header divider and ends in a square edge just above the rounded composer. Both ends look clipped even though the thumb is rounded.

## Affected Audience

Workbench users whose browser displays a persistent scrollbar track alongside chat history.

## Evidence

The operator’s screenshot marks both ends of the strip. It shows the thumb near the bottom and a dark gray background extending well above it. It does not show content being lost or a restriction on scrolling.

## Impact

LOW. The strip looks like a broken panel border and makes the chat inconsistent with other scrollable controls.

## Current State

The [history scroller](../../../../web/src/components/History.tsx#L422-L449) uses the timeline styling. The [composer](../../../../web/src/styles.css#L670-L686) and [selection lists](../../../../web/src/workbench.css#L673-L688) already use thin scrollbars with transparent tracks.

## Desired State

The track blends into the history background at both ends. The thumb remains easy to locate and drag.

## Problem Boundary

Visual treatment of the chat history scrollbar. [ISS.34](../web-chat-auto-follow/problem.md) concerns automatic scrolling after submission, not the appearance of the track.

## Assumptions

The screenshot establishes a visual discontinuity, not actual clipping of the scrollable range. Native and overlay scrollbar rendering may differ.

## Open Questions

QST.01: Which browser and operating-system scrollbar settings reproduce the persistent track? Does the same effect occur in the light theme?
