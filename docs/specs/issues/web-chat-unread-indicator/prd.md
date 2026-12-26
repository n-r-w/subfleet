# Idea: Separate chat attention from work progress

## Definitions

See [terms](terms.md).

## Context and Problem

[ISS.48](problem.md) describes internal activity that looks like a new reply.

## Goal

Let operators spot replies and actionable failures without opening every working chat.

## Affected Scenarios

Monitoring background work, returning to a chat and reviewing file changes.

## Scope and Non-Scope

Apply one unread rule to cards, collapsed projects and the closed Chats count. Preserve active indicators, history, focus and read acknowledgement.

## Requirements

### Functional Requirements

- [ ] FRQ.01 (Decided under delegated authority): In managed chats, notify only on root settlements and nonblank root replies, including short pre-tool messages. Only root failures count as failed, including failed startup. A stopped turn is an update, not a failure.
- [ ] FRQ.02 (Decided under delegated authority): In external sessions, notify only on root workflow exit or delegated failure at any depth.
- [ ] FRQ.03 (Decided under delegated authority): Preserve unseen failure priority across later updates until viewed. Count each unread chat once.
- [ ] FRQ.04 (Decided under delegated authority): Refresh Changes on subtree settlements and workflow exits regardless of unread state, not on reply text alone.

- [X] FRQ.05: A displayed collapsed project must indicate unread chats matching the current list even when their cards are on later pages. Loading their cards must not count them twice.

### Non-Functional Requirements

- [ ] NRQ.01 (Decided under delegated authority): Keep notifications independent of how much history or how many cards are loaded.

## Justification of Requirements

FRQ.01 addresses PRB.01 through PRB.03. Visible preambles count because providers do not reliably distinguish them from progress reports. FRQ.02 addresses PRB.04. FRQ.03 and NRQ.01 preserve existing monitoring guarantees; FRQ.04 addresses PRB.05. FRQ.05 ensures that opening Chats does not hide the only clue to which displayed project needs attention.

## Critical Scenarios

- SCN.01: While another managed chat runs, a nested agent finishes or fails and workflows exit. No unread marker appears. Active work remains visible and Changes can refresh.
- SCN.02: Thinking, tools and whitespace stay silent. A root “Checking now” marks Updated before settlement. After viewing and leaving, a root completion marks Updated again or a root failure marks Failed.
- SCN.03: External successful turns and nested workflow exits stay silent. A root exit marks Updated. A delegated failure remains Failed across a later exit until viewed.
- SCN.04: An unread chat outside the loaded window contributes once to the closed count. Opening the panel or expanding its group does not acknowledge the chat. Viewing the uncovered chat clears its marker.

- SCN.05: The operator opens Chats while the only unread reply belongs to a later page of the collapsed atlas project. Its header already shows Updated. Loading more cards does not change the alert. Viewing that chat clears it. An unread failure contributes once to the failed count before and after paging. A chat excluded by a filter does not contribute to the filtered header.

## Open Questions

None. FRQ.01 resolves QST.01.

## Technical Supplement

See [solution](solution.md).

## References

[Web Workbench FRQ.14.1](../../features/web-workbench/prd.md)
