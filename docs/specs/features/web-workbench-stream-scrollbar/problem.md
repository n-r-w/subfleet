# Problem Statement

## Key definitions and abbreviations
See [terms](terms.md).

## Context
Operators review long, progressively loaded conversations in Web Workbench.

## Observed Problem
- PRM.01: Operators lose their bearings while reviewing earlier work.
  - PRB.01: Loading another page changes the scrollbar scale even though the operator is reading the same entry.
  - PRB.02: Dragging halfway back in a long conversation reaches only the middle of the loaded portion.

## Affected Audience
Operators reading Main Chat, External Session and Subagent Detail.

## Evidence
[RM29 proposal](proposal.md) and the [stream navigation conventions](../../../guidelines/ui-controls-and-navigation.md).

## Impact
MEDIUM: repeated scrolling and difficulty returning to a known area.

## Current State
Jump controls reach the ends but the native scrollbar describes only loaded content.

## Desired State
As a reader, I can locate and revisit any part of a conversation without paging through intervening content.

## Problem Boundary
Conversation streams only, not nested content or other panels.

## Assumptions
No assumptions about typical conversation length.

## Open Questions
None.
