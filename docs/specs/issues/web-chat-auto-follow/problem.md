# ISS.34: Chat stops following the latest message after direct Send but not Queue

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

**Following** keeps the newest visible activity in view as the conversation grows. **Reading history** means the operator intentionally scrolled away from the latest activity.

## Context

An operator at the bottom of a managed chat sends another message and waits for the reply. The outgoing message, delivery state and incoming activity can change the height of the timeline several times.

## Observed Problem

- PRM.01: Automatic scrolling stops after submission even though the operator wants to keep following the conversation.
  - PRB.01: Start at the latest message in a conversation long enough to scroll. Use Send while the chat is idle without scrolling away. As new content arrives, the viewport no longer stays with the latest activity. The operator must manually catch up.

## Affected Audience

Operators following live managed chats in Web Workbench.

## Evidence

The operator narrowed down the initially intermittent symptom: direct Send lost follow mode, whereas a message submitted through Queue during a running turn did not. This is a reported difference between submission paths, not yet an independently reproduced cause.

## Impact

MEDIUM. An active reply can appear stalled, and questions or errors below the viewport can be missed.

## Current State

[TaskActivity](../../../../web/src/components/TaskActivity.tsx#L118-L155) tracks whether the list is at the bottom and offers Latest. [History](../../../../web/src/components/History.tsx#L360-L450) uses Virtuoso followOutput and restores reading positions. [pendingSend](../../../../web/src/components/TaskActivity.tsx#L46-L69) selects only an admitted direct send, not a queue operation. Its temporary message and live progress appear in a [footer](../../../../web/src/components/History.tsx#L284-L338), not as ordinary rows. [Streaming updates](../../../../web/src/state/taskHistory.ts#L36-L55) can extend an existing item without adding a row.

## Desired State

A reader following the chat before Send keeps seeing the newest content through delivery, streaming and completion. Deliberately scrolling up still allows uninterrupted reading.

## Problem Boundary

The managed chat timeline. Scrolling inside the composer, queue, diff or a subagent transcript is separate.

## Assumptions

The baseline scenario starts at the end of the chat. The report does not establish a dependency on a particular assistant, attachment type or viewport size.

## Open Questions

QST.01: Does the first unwanted displacement occur when the composer clears, when pending content appears, when it is replaced by a history row, or when that row grows?
