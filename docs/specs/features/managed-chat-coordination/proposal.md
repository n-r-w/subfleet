# RM75: Unified managed agent sessions

**Direction:** Subfleet owns session lifecycle and message delivery. Agents decide whom to contact, what to report and whether the work meets their needs. Creating a session establishes ownership. Sending a message does not.

This is a proposal, not current behavior. The [analysis](analysis.md) explains the alternatives, evidence from Claude Code and Codex, and implementation constraints. The [original independent-chat design](chat-alternative.md) is historical context, not an additional set of requirements.

## Problem and goal

A planning chat identifies several independent changes, prepares instructions for each and proposes a merge order. Work that the operator delegates to separate chats still requires manual coordination. Ordinary subagents already have separate contexts and can launch specialists, but discovery and automatic result delivery vary by launch path and backend.

The operator should be able to ask a planner to start specialists in separate worktrees **or** give it references to existing chats to coordinate. Neither case should require copying prompts and relaying replies by hand. Within the operator's mandate, the planner decides how to divide work, assess results, request revisions and integrate changes.

RM75 replaces the [cancelled RM68 proposal](../multi-session-orders/proposal.md) as the approach to coordinating parallel work. It does not introduce a task graph, shared task board or merge queue.

## Session model

- A **root** is a managed session with no parent. The operator speaks to it in Workbench. A **subagent** is a managed session with a direct parent. A **lead** is a subagent role allowed to launch other subagents, not a new session type.
- Share the mechanisms for launch, input, event delivery, history, resume and stop. Do not copy root permissions to children. Each session keeps its own role, instructions, tools, workflow, memory scope, checkout and delegation depth.
- **Ownership** forms a tree. The direct parent owns the child's lifecycle. Branch stop and whole-task stop have different scopes. Specialists stay in Workbench Activity under the root task, without separate sidebar cards, work stages or alerts. Deleting a root removes its owned history, not the independent chats it contacted.
- **Communication** can cross branches, roots and projects. A known address allows messaging and status lookup, not stopping, reparenting, archiving or deleting someone else's session. The operator retains control. No global session discovery, attachment or transfer of ownership is needed.
- A **turn** ends when a backend produces an outcome. One turn can serve several requests; one request can span several turns. Subfleet does not track completion of these requests or decide whether to accept the work.

## Decisions and intended behavior

### Delegation and workspaces

- For an authorized wave, the planner selects roles by name and purpose. Use existing subagent configuration for backend, model, thinking, instructions, allowed specialists, workflows and optional initial workflow. A coding lead, analysis lead or integration lead need not choose these settings at runtime.
- Use ordinary grants to keep leads from recursively launching each other. Check the depth budget for the intended chain. No separate catalog of child-chat profiles, named wave entities or independent chat launch tool is required.
- The planner can create worktrees with Git and pass an existing directory to `subagent_start`. No new worktree API is required for this scenario. The worktree example concerns a single project; it does not restrict delegation directories or cross-project messaging.

### Addresses and context

- Every managed conversation has a stable, independently generated `agent_…` address, available from launch even with memory disabled. It survives release of the backend, resume and daemon restart. Return it on launch and make it copyable in Workbench.
- Messaging and status lookup also accept an existing `mref_…` conversation or block reference. A block identifies its **containing session**, not the original author of text in the block. The reference does not automatically quote the block or attach it to the message.
- The two formats use distinct prefixes and independent payloads. An agent address is not a memory locator. Reading history remains subject to memory settings and scope. A sender can include an explicit history reference in the message when it matters.
- On both the initial agent prompt and subsequent messages, Subfleet supplies only the sender's `agent_…` address alongside the message. Do not append the sender's role, task title, directory, ownership relationship or history. The recipient keeps its own instructions and permissions. An agent message is not operator approval.

### Sending and receiving

1. **Send explicitly.** Use the same `message_send` operation for a question, instruction, update or report, regardless of who created the recipient. Each agent decides what to send to each party. Ordinary replies stay in the local conversation; Subfleet never forwards them as agent reports. Prefer concise conclusions and references to long documents over automatic truncation or a second summarization model.
2. **Deliver automatically.** An idle recipient starts a new turn without an open browser, model-facing wait, polling or operator input. Status lookup presents both `idle` and resumable `suspended` sessions as `idle`. Subfleet restores it when needed. The sender need not check status first.
3. **Respect active work.** Queue ordinary messages for a busy recipient. For urgent messages, steer the current turn if supported, otherwise queue. Do not silently retry an uncertain delivery.
4. **Let agents end a turn freely.** An agent may wait for a reply by ending its turn, or send a report while children still work. Subfleet neither waits for all children nor requires a completion tool. It sends no automatic reply or idle notification and does not monitor for forgotten reports. If an agent forgets to report, both parties can remain idle. Address that risk through agent guidance and operator inspection, not inferred dependencies.

### Failures and intervention

| Event | Who learns about it |
| --- | --- |
| A message fails to reach its recipient or delivery is uncertain | The sender receives the delivery outcome. |
| A subagent's execution fails | Only its immediate owner receives an automatic failure notice, even if a different agent initiated the turn. Other agents can check status. |
| An independent root's execution fails | The operator sees the failure in Workbench. A coordinating chat does not become the owner. |
| The operator stops a branch | Notify the direct owner where applicable. Do not retry the work or let late messages wake the stopped branch. Unaffected siblings continue. |

An agent that successfully runs tests and finds failures reports those findings explicitly. That is not an execution failure.

### Launch and external integrations

Target daemon-controlled launches throughout the tree without requiring `subfleet setup` or globally installed Subfleet lifecycle hooks. Keep MCP for agent-initiated actions where useful; the daemon can deliver incoming events through the recipient's session rather than depending on MCP client callbacks. This is not a request to disable unrelated MCP servers or remove backend-specific role settings.

The intended end state retires standalone external orchestration and its global client integrations. That is a product change, not a prerequisite for automatic delivery. It affects external CLI users, including Claude Code as an external client. Preserve existing session history and provide a cleanup path for installed integrations. See [retirement implications](analysis.md#external-client-retirement). No new Claude Code driver is proposed.

## Critical scenarios

1. **Parallel development.** The planner starts two coding leads and an audit lead in separate worktrees. It ends its turn. Each lead explicitly sends its findings to the planner, which reassesses the target branch before proposing integration.
2. **Multiple recipients.** A asks C to implement a change. B asks C for the contract. C sends the contract to B, asks D to verify compatibility and ends its turn. D's message wakes C. C sends the implementation report to A. Neither recipient receives the other's report automatically.
3. **Independent chats.** The operator gives a planner two existing chat references. It asks for progress and coordinates a merge. The operator can still speak to either chat. Deleting the planner leaves both chats intact.
4. **Question through two levels.** A reviewer asks a lead for a decision while a sibling continues. The lead can escalate immediately, then relay the answer in the same sessions, even if a backend was released in the meantime.

## Open Questions

- **[Existing sessions](analysis.md#qst02-which-previously-stored-conversations-must-support-continued-execution):** determine which historical conversations must support continued execution, in addition to remaining readable. Confirm this before changing persisted ownership or removing external startup paths.
