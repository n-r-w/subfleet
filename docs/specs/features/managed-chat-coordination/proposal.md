# RM75: Unified managed agent sessions

**Direction:** give every conversational agent launched by Subfleet the same way to receive work and report back. Keep one operator-facing chat with nested subagents. The operator should not have to open chats, copy prompts, relay answers or ask the planner to check for results.

This proposal describes a target, not current product behavior. The [feasibility analysis](analysis.md) covers the driver and storage constraints, the Claude Code comparison and unresolved decisions. The [original independent-chat alternative](chat-alternative.md) is retained for comparison, not as an additional set of requirements.

## Problem and goal

A planning chat identifies several independent changes, prepares instructions for each and proposes a merge order. Work that the operator delegates to separate chats still requires manual coordination. Ordinary subagents already have separate contexts and can launch specialists, but discovery and automatic result delivery vary by launch path and backend.

The planner should coordinate a wave of work within the authority granted by the operator. Subfleet should launch sessions, deliver messages and preserve the conversation tree. The planner, not the daemon, decides how to divide work, assess results, request revisions and recommend or perform authorized integration.

## Session model

- A **root** is a managed session with no parent. The operator speaks to it in Workbench. A **subagent** is a managed session with a direct parent. A **lead** is a subagent role allowed to launch other subagents, not a new session type.
- Share the mechanisms for launch, input, event delivery, history, resume and stop. Do not copy root permissions to children. Each session keeps its own role, instructions, tools, workflow, memory scope, checkout and delegation depth.
- A **turn** ends when a backend produces an outcome. An **assignment** may span multiple turns. A completed turn, an idle process and acceptance of the work are different facts.

## Decisions and intended behavior

### Delegation and workspaces

- For an authorized wave, the planner selects roles by name and purpose. Use existing subagent configuration for backend, model, thinking, instructions, allowed specialists, workflows and optional initial workflow. A coding lead, analysis lead or integration lead need not choose these settings at runtime.
- Use ordinary grants to keep leads from recursively launching each other. Check the depth budget for the intended chain. No separate catalog of child-chat profiles, named wave entities or independent chat launch tool is required.
- The planner can create worktrees with Git and pass an existing directory to `subagent_start`. No new worktree API is required for this scenario. The goal is parallel work in one project, not a new restriction on existing subagent directories.

### Communication

- **No model-facing `subagent_wait`.** An agent may do other work or end its turn. Subfleet delivers results, questions, failures and stops to the direct parent automatically, including when that parent is itself a subagent. No open browser, periodic model polling or operator prompt is required.
- Let either side send a message during ongoing work. An idle recipient can start a new turn. Queue ordinary messages for a busy recipient. For urgent messages, use targeted steering where available, otherwise queue them. Do not silently repeat an uncertain delivery. An update does not close an assignment.
- Keep the full report available to the parent. Prefer concise conclusions and references to long documents over arbitrary truncation or a second summarization model. Parents can request follow-ups in the same session and escalate decisions outside their mandate to their own parent or the operator.
- Keep operator interruption authoritative. Report an operator stop to the parent; do not retry that work or wake a deliberately stopped branch because a late result arrived. Preserve the existing difference between stopping a branch and stopping the whole task.
- The parent handles routine exchanges. Keep the existing Workbench task and Activity hierarchy rather than creating a sidebar card, work stage or separate browser alert for each specialist. Direct operator messaging, independent child archival and detachment are not needed for this use case.

### Launch and external integrations

Target daemon-controlled launches throughout the tree without requiring `subfleet setup` or globally installed Subfleet lifecycle hooks. Keep MCP for agent-initiated actions where useful; the daemon can deliver incoming events through the recipient's session rather than depending on MCP client callbacks. This is not a request to disable unrelated MCP servers or remove backend-specific role settings.

The intended end state retires standalone external orchestration and its global client integrations. That is a product change, not a prerequisite for automatic delivery. It affects external CLI users, including Claude Code as an external client. Preserve existing session history and provide a cleanup path for installed integrations. See [retirement implications](analysis.md#external-client-retirement). No new Claude Code driver is proposed.

## Critical scenarios

1. **Parallel development.** The planner starts two coding leads and an audit lead in separate worktrees. Each uses its configured specialists and workflow. The planner finishes its turn. Reports wake it without manual intervention; it reassesses the target branch before proposing integration.
2. **Question through two levels.** A reviewer needs a decision while another reviewer continues working. The lead can answer or ask the planner before the other review finishes. An answer must return to the correct branch without starting a duplicate session.
3. **Late report.** A lead ends a turn saying that it is waiting for reviews. The last review arrives later. The parent must not mistake the earlier progress statement for a verified implementation. The proposed reporting rule is still open.
4. **Stop and recovery.** An operator stops one branch. Its siblings continue and the planner receives the stop. Separately, a normally idle session whose CLI was released must be able to receive work again without losing its role, workflow or child links.

## Open decisions

- **Assignment completion:** study automatic handback after child results, explicit handback and a combination of the two. The [Claude Code comparison](analysis.md#what-claude-code-does-when-work-outlives-a-turn) distinguishes interactive nested subagents from headless execution and agent teams. The [recommended rule](analysis.md#completion-alternatives-for-subfleet) is a proposal, not a decision. Removing `subagent_wait` does not settle it.
- **Existing sessions:** determine which historical conversations must support continued execution, in addition to remaining readable. Confirm this before changing persisted ownership or removing external startup paths.

This work is independent of [RM68](../multi-session-orders/proposal.md). It does not introduce a task graph, shared task board or merge queue.
