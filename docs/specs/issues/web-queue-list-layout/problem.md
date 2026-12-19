# ISS.26: Scrolling hides queue controls and obscures message boundaries

[Issue register](../issues.md) · [Proposed approach and checks](solution.md)

## Key definitions and abbreviations

The queue header describes the entire list. Each pending message owns its text, images and row actions.

## Context

Operators review images and accompanying text in a list directly above the composer.

## Observed Problem

- PRM.01: Scrolling hides queue controls and obscures message boundaries.
  - PRB.01: Queue three messages with screenshots and scroll to the second. The header, count and Resume action disappear together. A screenshot at the next boundary looks like part of the previous message.

## Affected Audience

Operators managing queues longer than the visible list.

## Evidence

The reported header reads “Paused · 3”. Header and rows are children of the same scrollable section. Chats and Changes use the shared count style.

## Impact

MEDIUM. Operators lose track of pending work and can edit or remove the wrong item. The inline count differs from the rest of the Workbench.

## Current State

The whole section scrolls and has one bottom border. Individual rows have little spacing and no separating line.

Relevant sources:

- [`web/src/components/Queue.tsx`](../../../../web/src/components/Queue.tsx#L91-L159)
- [`web/src/styles.css`](../../../../web/src/styles.css#L488-L516)
- [`web/src/workbench.css`](../../../../web/src/workbench.css#L52)
- [`web/src/components/Chats.tsx`](../../../../web/src/components/Chats.tsx)

## Desired State

The count and any queue-wide action stay visible; each message is clearly associated with its own attachments and controls.

## Problem Boundary

Queue presentation, independent of whether a recovery action is retained in [ISS.23](../web-queue-edit-pause/problem.md).

## Assumptions

The original screenshot documents desktop layout. Narrow layouts still require visual verification.

## Open Questions

None.
