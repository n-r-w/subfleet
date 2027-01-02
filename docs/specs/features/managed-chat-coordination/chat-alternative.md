# RM75 alternative: Coordination between independent Workbench chats

> Historical design, not the current [proposal](proposal.md). The checkboxes and open question below record decisions within the separate-chat option only. Independent chat lifecycles, direct operator messaging and detachment are not needed for the planning scenario. See the [comparison](analysis.md#options-and-trade-offs) before revisiting this option.

## Definitions

A **parent** is a managed chat that starts another managed chat to carry out an assignment. A **child** is that new chat, not a subagent. The link identifies who coordinates the work, not who owns the conversation. **All linked chats** means the parent and its currently linked children, not every chat in the project.

## Context and problem

A planning chat can identify independent changes, prepare prompts for separate worktrees and recommend a merge order. Today the operator still launches each chat, relays questions, checks for replies and tells the planner when to reassess the next wave. Reading history helps reconstruct events but does not initiate a conversation or wake the planner.

## Goal

Let the operator authorize a wave of work in one conversation. The parent chooses assignments, resolves routine questions, revises the plan as results arrive and brings decisions outside its authority back to the operator. Subfleet launches chats and delivers messages; it does not decide when a task is complete.

## Affected scenarios

- Parallel implementation, review and integration in separate checkouts of one project.
- Direct operator intervention while other assignments continue.
- Reusing a planning chat across waves, including after stopping, archiving or detaching individual chats.

## Scope and non-scope

One level of links between managed chats in the same project. Each chat retains its own context, history, workflow, subagents and checkout. No cross-project launches, sibling messaging, adoption of existing chats, named wave groups or changes to subagent delegation depth. This proposal is independent of [RM68](../multi-session-orders/proposal.md); it requires no Order, dependency graph or merge queue.

## Requirements

### Functional requirements

- [X] FRQ.01: The operator authorizes chat creation for a particular task. Within that task the parent chooses how many chats to start and what to assign. A normal coding request alone does not grant this authority. A linked child cannot launch further chats.
- [X] FRQ.02: Offer the parent only explicitly enabled launch profiles, by name and purpose. The operator presets the backend, model, thinking level, optional starting workflow and additional instructions. The parent selects a profile, not individual model or workflow settings. It supplies the assignment and selects the project directory, an existing worktree or a new worktree based on a chosen branch.
- [X] FRQ.03: The child knows who coordinates it. Send each finished child reply in full to the parent, including questions. Prefer concise replies with extensive findings in documents. Report launch and execution failures and stops separately from successful replies. The parent decides whether to follow up, escalate or proceed. Its ordinary replies go to the operator, not automatically back to children.
- [X] FRQ.04: Either side may explicitly send an ordinary or urgent message without ending its own turn. An idle recipient starts a new turn. For a busy recipient, queue ordinary messages; use Steer for urgent messages when supported, otherwise queue them. A failed Steer is not an implicit retry in a new turn.
- [X] FRQ.05: The operator can write directly in any active chat. Distinguish operator instructions from agent messages, notify the parent of an intervention and give the operator's directions priority. No takeover mode is required. The parent answers child questions within the operator's mandate.
- [X] FRQ.06: The operator may act on one chat or, from the parent, on all linked chats as described below. Keep the existing handling of each selected chat's own subagents. A parent may archive finished children only on explicit operator instruction. Permanent deletion is an operator action.
- [X] FRQ.07: The operator can detach a child without stopping it. Direct communication with the parent ends; history, checkout and work remain. The child continues as an independent chat and cannot be reattached.
- [X] FRQ.08: While the parent handles replies, only the parent generates tab and sound alerts. Retain quiet visual activity and unread indicators for children. An idle parent that can accept messages is still coordinating. Restore normal child alerts when the parent is stopped, archived or deleted, or the child is detached.
- [ ] FRQ.09: Keep each chat in its own work stage and provide direct navigation between linked chats without nesting their cards in the project list. See QST.01.

### Lifecycle actions (FRQ.06)

| Operator action | Parent only | All linked chats |
| --- | --- | --- |
| Stop | Stop the parent and its subagents. Children continue. Retain incoming results until the operator resumes coordination. | Stop all running work, even if the parent is already idle or stopped. |
| Archive | Stop the parent if necessary and retain the links. Children continue independently of the archived parent. | Stop running work and archive the linked chats together. |
| Restore | Restore the parent with its links intact. Do not restore archived children implicitly. | Restore the archived members of the linked set. |
| Delete permanently | Delete the parent and detach surviving children. | Confirm the affected chats, including archived members, before stopping and deleting them. |

Stopping one child notifies the parent that the operator stopped it. Other work continues. Do not restart operator-stopped work without a new instruction. Archiving or deletion does not itself request removal of a worktree.

### Non-functional requirements

- [X] NRQ.01: The parent can finish its turn while children work. Incoming messages must not depend on a backend-specific wait operation, an open browser or another operator prompt. They must not wake a deliberately stopped or archived parent.

## Justification of requirements

FRQ.01–02 remove manual launches without asking the planner to choose backend settings. FRQ.03–05 and NRQ.01 replace manual relaying while keeping the operator in control. FRQ.06–09 let the operator manage long-running work without treating independent chats as disposable subagents or receiving an alert for every exchange.

## Critical scenarios

- SCN.01: The operator authorizes two fixes and an audit. The planner starts three chats in separate worktrees, then finishes its turn. A child asks a question. The planner wakes, answers that child and lets the others continue. The operator does not have to relay the question. (FRQ.01–03, FRQ.08, NRQ.01)
- SCN.02: A child discovers a shared-file conflict and sends an urgent warning while continuing independent work. The parent warns the affected sibling. The operator then stops that sibling directly. The planner receives the stop and does not retry the assignment. (FRQ.04–06)
- SCN.03: The operator archives only the planner. A child finishes and alerts the operator. Restoring the planner preserves the link. Deleting only the planner instead leaves the child available for direct work, just like manual detachment. (FRQ.06–08, NRQ.01)
- SCN.04: A planner is in `Waiting release` while a child is `In progress`. Folding `Waiting & on hold` should not hide the active child. Conversely a waiting child should not appear as active because its parent is active. (Proposed FRQ.09)

## Open questions

### QST.01: Where should Workbench show the relationship?

**Impact: MEDIUM.** The sidebar already groups chats by project and can fold waiting and on-hold chats. A permanent parent-first tree would either hide active children under a folded parent or lift waiting children out of their own section. Stage filters can also match only one side of a link.

**Recommendation:** keep one card per chat in its current stage, sort order and filters. From an open parent, list linked chats with their own stages and links; from a child, provide a link back to its parent. Decide whether this is sufficient or a separate tree view is needed. No sidebar hierarchy is assumed.

## Technical supplement

Extend existing `orchestrator.managed` choices rather than maintaining a second profile catalog. For automated starts, prefer configured settings over the last interactive model selection in Workbench. Use the existing chat launch, checkout and messaging behavior as the baseline. Do not treat a queued urgent message as proof that the recipient saw it during the current turn.

## References

- [Managed profiles and worktrees](../../../operation.md) and [configuration examples](../../../examples/config.full.yaml)
- [Workbench messaging](../web-workbench/prd.md) and [archive and delete behavior](../web-workbench-chat-archive-delete/prd.md)
- [Work stages](../web-workbench-work-stages/prd.md) and [tab and sound notifications](../web-workbench-browser-notifications/proposal.md)
