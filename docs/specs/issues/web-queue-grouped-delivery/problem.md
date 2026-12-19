# ISS.22: Related queued messages reach the assistant in separate turns

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

A turn is one assistant response cycle. A pending group consists of messages waiting together when the next delivery starts.

## Context

The operator is collecting related feedback while the assistant is still handling an earlier request.

## Observed Problem

- PRM.01: Related queued messages reach the assistant in separate turns.
  - PRB.01: While the assistant works, the operator queues two annotated screenshots, then answers Q4 and Q5 separately. When work finishes the assistant sees only the first screenshot. It can ask questions already answered in the other pending messages.

## Affected Audience

Operators supplying related feedback or answering several questions while an assistant works.

## Evidence

The reported conversation delivered related feedback separately. [FRQ.07](../../features/web-workbench/prd.md#L45) and the [queue scenario](../../features/web-workbench/scenarios.md#L137-L149) explicitly prescribe one message per turn.

## Impact

HIGH. Each intermediate reply delays the remaining context and can trigger work contrary to a later correction.

## Current State

On successful completion Subfleet takes the oldest message. The others wait for another successful turn. This matches the current contract.

Relevant sources:

- [`internal/domain/chat/controls.go`](../../../../internal/domain/chat/controls.go#L257-L282)
- [`internal/usecase/execution/chat_events.go`](../../../../internal/usecase/execution/chat_events.go#L183-L221)
- [`internal/repository/execution/chat.go`](../../../../internal/repository/execution/chat.go)
- [`internal/domain/chat/images.go`](../../../../internal/domain/chat/images.go#L9-L17)

## Desired State

All related feedback available at dispatch can inform one reply, with the original order and screenshot associations intact.

## Problem Boundary

A requested change to ordinary queued messages. Direct sends, steering and standalone commands have different delivery semantics.

## Assumptions

Provider-specific limits and the ability to preserve image placement need verification for each target route.

## Open Questions

None.
