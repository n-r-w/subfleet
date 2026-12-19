# ISS.31: A separate failure or stop cannot reliably identify the interrupted answer

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

A progress message describes intermediate work. A terminal event reports how a turn ended. A delta appends text; a snapshot replaces it. Neither text format identifies an answer.

## Context

A single attempt can emit several text items before the final answer.

## Observed Problem

- PRM.01: A separate failure or stop cannot reliably identify the interrupted answer.
  - PRB.01: An answer streams and is followed by a diagnostic and a separate failure event. The text remains visible but has no reliable link to that outcome. Conversely, stopping just after a progress note does not prove that the note was an unfinished answer.

## Affected Audience

Operators reviewing a stopped or failed turn, live or after reopening it.

## Evidence

The reviewed examples included a text delta followed by Stop and a text snapshot followed by a diagnostic and failure. Both illustrate why checking the last visible delta is insufficient.

## Impact

MEDIUM. Readers may treat an incomplete answer as complete. Guessing from position can instead mislabel an ordinary progress update.

## Current State

Routine progress is no longer marked Partial. A failed or stopped terminal row carrying text can be marked directly. Separate outcomes still lack the necessary association.

Relevant sources:

- [`internal/usecase/execution/chat_events.go`](../../../../internal/usecase/execution/chat_events.go#L182-L214)
- [`internal/usecase/execution/stop.go`](../../../../internal/usecase/execution/stop.go)
- [`api/operator/main.tsp`](../../../../api/operator/main.tsp#L1007-L1017)
- [`web/src/components/History.tsx`](../../../../web/src/components/History.tsx#L185-L212)

## Desired State

Mark the interrupted answer only when its identity is known. Preserve progress text and the overall outcome even when answer identity is unavailable.

## Problem Boundary

The remaining attribution gap, not the previously corrected labeling of all progress as Partial.

## Assumptions

No additional assumptions.

## Open Questions

QST.01: Which drivers can distinguish final-answer content from commentary before successful settlement?
