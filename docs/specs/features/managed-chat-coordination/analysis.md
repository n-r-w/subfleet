# RM75 analysis: One managed execution model for Subfleet agents

How can Subfleet coordinate nested agents and existing independent chats without making every specialist a Workbench root or relying on global client integrations?

## Scope

Interactive agent sessions launched by the daemon: Workbench roots, delegated leads and their specialists across Pi RPC, Codex app-server and ACP. This is a feasibility assessment, not an implementation specification. One-shot title generation, suggestions and model probes are not conversational agents. The [proposal](proposal.md) records the current direction and what remains undecided.

## Key definitions and abbreviations

- **Managed session** (proposed): a conversation whose launch, subsequent input, native resume, events and stop are controlled by the daemon.
- **Root**: the operator-facing conversation of a Workbench task. **Delegate**: a managed session with a direct parent and its own role. **Lead**: an ordinary delegate with grants to launch specialists, not a third runtime type.
- **Turn**: a period of backend execution that can include additional input. **Request**: work asked of an agent by any sender. Neither has a one-to-one relationship with the other.
- **Owner**: the direct parent that created a delegate. **Sender**: the source of a particular message. An independent root can have many senders and no parent.

## Executive Summary

One managed runtime appears feasible without giving delegates root privileges or standalone Workbench cards. Keep the ownership tree for lifecycle operations. Use explicit messages between known addresses for coordination, including between independent roots. Automate delivery and reactivation, not authorship of reports. The decisive test is whether a worker can serve two requesters over several turns without forwarding the wrong answer or losing its role after resume.

## Background and Context

The planning scenario requires parallel work in separate checkouts, questions and results flowing back to a planner, and further delegation by each lead. Git can prepare worktrees before launch; `subagent_start` already accepts an existing directory. Independent child cards, detachment and a separate wave lifecycle are not required for this scenario. These were major reasons for the [original separate-chat design](chat-alternative.md).

## Method and Data Sources

The launch and storage assessment uses static inspection at `588df341`. The messaging analysis also examines the Subfleet turn, delivery, memory and MCP contracts at `bd277899`. Paths below are repository-relative.

The 2 January 2027 research snapshots, *Claude Code agent architecture* and *How Codex and Claude Code coordinate agents*, compare public Claude Code behavior with Codex source. The relevant official documentation and pinned Rust sources are linked below. Native Codex collaboration tools are a design comparison, not a dependency of the Subfleet Codex driver. No live CLI execution, timing measurements, schema changes or migration trials.

## Observations

### Common execution and remaining policy differences

Both driver contracts already share `PreparedLaunch`, `LaunchRequest`, `AgentHandle`, `DriverEvent`, validation and resume. Root opening additionally binds a local MCP bridge and checks readiness. The delegated and root actors consume outcomes differently: one produces a result for a caller, the other finishes a Workbench input and can claim the next queued message.

| Backend | Existing mechanism independent of global Subfleet registration | What a direct switch to the root path would get wrong |
| --- | --- | --- |
| Pi | Per-launch extension registers the bridge; global and project Subfleet entries are skipped. | Managed launch disables automatic extension loading and clears CLI tool and instruction fields before applying its own policy. Delegated tool lists, prompt replacement, native role selection, session paths and explicitly loaded extensions must be evaluated as role settings. |
| Codex | Dedicated app-server launch with process/thread MCP overrides and live tool checks. | `NewPlan` forces full access and thread readiness requires it. This conflicts with read-only and workspace-write delegates. Preserve the selected sandbox and check that actual policy instead. |
| ACP | The managed path supplies `mcpServers` during open and restoration. Delegated open currently omits it. | Managed readiness requires `init`, which a leaf may not expose. Generic ACP has no targeted steering in this driver. Antigravity role modes and filtered tool definitions remain relevant. |

**Installation boundary.** Subfleet client hooks currently supply nested discovery and restore workflow/child context. Root launches suppress those hooks. Antigravity filtered roles separately use daemon-materialized `.md` definitions in the CLI agent directory. Eliminating `subfleet setup` does not eliminate these files, CLI installations, provider configuration or unrelated MCP servers. For example, an installation with filtered Antigravity specialists and Pi-specific extensions still needs both capabilities. Claude Code has an external integration but no dedicated managed driver here.

### Identity, work and delivery

- `managedActor` assigns the top-level orchestrator role, no delegated session and depth zero. SQLite explicitly excludes parented registrations from `managed_epoch`. `managed_conversations` references `managed_chats`. Memory scope, workflow identity, work stages and call attribution distinguish roots from descendants.
- The current `init` behavior differs: fresh registration for a delegated caller, rediscovery of the existing owner for a managed root. Delegated roles can own multiple registrations. Children, workflow and history must remain reachable across reopen and compaction.
- A delegated terminal turn settles to a result, not a subscription to later input. Result consumption is recorded by attempt. Pi's managed extension privately calls wait and can hold a request open; this is not daemon-wide continuation after a finished turn.
- The default delegation limit is three levels. For example, `root → coder → investigator → extractor` fits the default. Inserting `lead` above that chain would require a fourth level. A wildcard role grant includes the leads themselves; it is not a copy of the pre-existing specialist list.

### Current addressing and message handling

- [Subfleet MCP](../../../mcp-contract.md#subagent_send) scopes a local child ID to its orchestrator. An unread result can block a follow-up. Running sessions accept steering; an idle or suspended resumable session can receive new work. These are currently operations on owned children.
- [Memory references](../session-memory-and-search/block-references.md) identify a conversation and optionally a specific block. `DecodeRef` already validates both forms and returns the containing conversation. Reading history additionally depends on memory scope. The current [memory tools](../../../mcp-contract.md#memory_recall) also support directly owned child IDs in their existing context.
- A successful backend settlement can have an empty response. A managed root can claim queued input at that boundary. Neither fact establishes that an agent sent a report or that the requester accepted the work.

### What Claude Code does when work outlives a turn

The following are distinct behaviors in the [subagent documentation](https://code.claude.com/docs/en/sub-agents), not a single completion protocol:

- **Background results.** A [background subagent](https://code.claude.com/docs/en/sub-agents#run-subagents-in-foreground-or-background) reports by completion notification in a later turn. The caller does not need to poll to obtain the report. This does not mean every invocation is asynchronous.
- **Nested work.** In an [interactive terminal](https://code.claude.com/docs/en/sub-agents#let-subagents-spawn-their-own-subagents), a spawning subagent waits for its background children before finishing; the main conversation gets its summary. In `claude -p` and the Agent SDK, a background child that outlives its caller can report directly to the main conversation instead. The difference matters when a lead is responsible for combining independent reviews.
- **Follow-ups.** [SendMessage](https://code.claude.com/docs/en/sub-agents#resume-subagents) can resume a completed, addressable subagent with its history. A subagent can message its own launcher without redirecting the launcher's results back to itself. This does not require agent teams.
- **Explicit handback is conditional.** The [tools reference](https://code.claude.com/docs/en/tools-reference) describes `SubagentHandback` for most non-fork subagents in auto mode, not a universal obligation to call a completion tool.
- **Agent teams are a different feature.** [Agent teams](https://code.claude.com/docs/en/agent-teams#how-agent-teams-work) distinguish automatic idle notifications from changes to shared tasks. [Hook events](https://code.claude.com/docs/en/hooks#hook-lifecycle) distinguish `SubagentStop`, `TeammateIdle` and `TaskCompleted`. The [documented limitations](https://code.claude.com/docs/en/agent-teams#limitations) include stale task status when a teammate misses a completion update. These hooks describe separate events, not a requirement for Subfleet to install hooks or adopt a shared task list.
- **Independent sessions.** [Cross-session messaging](https://code.claude.com/docs/en/cross-session-messaging) can start an idle recipient, request a one-time notice on idle or exit, and address sessions outside a delegation tree. The documentation also warns that repeated replies can keep consuming tokens.

### What Codex separates

Codex 0.180.0 has several [registration paths](https://github.com/openai/codex/blob/rust-v0.180.0/codex-rs/core/src/tools/spec_plan.rs#L1848-L2010). V1, V2 and V3 are protocol variants, not CLI release numbers. The research session exposed V2, not V3.

| Variant | What starts or resumes work | How a successful result travels |
| --- | --- | --- |
| V1 | Input to a worker; closed workers require resumption | A targeted wait observes terminal status. |
| V2 | An ordinary message queues input. A follow-up can start an idle non-root worker. | The runtime queues the terminal report for the parent without requesting a new turn. |
| V3 with direct messaging | A message can restart an idle worker; the root has its own wake policy. | The worker sends the report explicitly. The runtime skips automatic success forwarding but retains failure handling. |

In V2, the [mailbox](https://github.com/openai/codex/blob/rust-v0.180.0/codex-rs/core/src/agent/control/mailbox.rs) separates pending content from the signal that content is available. The [wait tool](https://github.com/openai/codex/blob/rust-v0.180.0/codex-rs/core/src/tools/handlers/multi_agents_v2/wait.rs) runs **inside** a turn. A progress note, user input or timeout can end the wait without completing any requested work. The [tool contracts](https://github.com/openai/codex/blob/rust-v0.180.0/codex-rs/core/src/tools/handlers/multi_agents_spec.rs) also distinguish interruption from releasing an execution slot.

The [completion handler](https://github.com/openai/codex/blob/rust-v0.180.0/codex-rs/core/src/agent/control/completion.rs#L55-L144) can record activity for the initiator even when it is not the parent. This is separate from sending a report to the parent. In V3 the successful-report path returns early, after activity handling.

## Analysis and Interpretations

### Keep ownership separate from communication

Bind the live CLI connection to a session, not to root status. Resolve role, parent, depth, worktree, memory and workflow from that session. An existing chat can coordinate another without acquiring its lifecycle rights. No cross-project directory, change of parent or cascade from deleting the coordinator is needed.

Adopt Claude Code's ability to resume an addressed conversation and Codex V3's explicit successful reports. Keep the V2 distinction between receiving input and scheduling execution inside the daemon: a busy recipient may queue input while an idle recipient needs a new turn. Neither requires a model-facing wait. Do not retain Pi's private result forwarding or require consumption of an unread turn result before accepting a message in this model.

### Completion alternatives for Subfleet

**Decision (QST.01): the agent sends each report explicitly.** A asks C to implement a change, B asks for the contract and C asks D for verification. C can satisfy B before D replies and later satisfy A without ever needing a global “finished” state. See the [critical scenarios](proposal.md#critical-scenarios).

| Alternative | Why it does not fit |
| --- | --- |
| Forward the last reply to the owner, latest sender or all senders | Ownership and arrival order do not identify the intended audience. Broadcasting mixes unrelated answers. Automatic replies can also trigger reply loops. |
| Wait for every child before reporting | A lead may no longer need one investigation. Conversely, a leaf with no children may still need a decision. |
| Require a finish tool, with or without a child check | A single declaration cannot say which obligations were met. It can displace the messages that individual requesters actually need. |
| Request an automatic reply or idle notification | A worker that just delegated work can be idle while waiting. The notification can cause a needless model invocation and still says nothing about acceptance. |

If C forgets to send a report, the conversation can stall silently. Even a completely idle tree cannot distinguish that case from normal completion. This is an accepted limitation: use role guidance and manual inspection rather than status polling, a watchdog or a classifier. A failed test in a completed review is a finding to communicate, not a runtime failure.

### Which failures warrant automatic notification?

A failed delivery has a known sender. A failure during execution has no reliable set of requesters. If two messages enter one turn, reversing their order changes who woke the session without changing whose work matters. If D's later reply wakes C and C fails, the current sender is D, not A. Notifying every sender in that turn still misses A.

Only direct ownership stays unambiguous. The owner receives the execution failure even if someone else initiated the turn. A root has no owner, so Workbench shows the failure. A non-owner coordinator can miss a failure after successful delivery; it can inspect status but is not subscribed to failures. Operator stops remain distinct from failures and resource release.

### Addresses are not reading instructions

A sender's address enables a reply without presenting a history reference as an invitation to load more context. Role names, truncated task titles and checkout paths can compete with the actual request. Omitting them from the envelope leaves the sender responsible for including relevant context. It does not remove the recipient's own role restrictions.

Use an independent, persistent address for the logical conversation, not a renamed memory token, local child number, transient registration or backend handle. This requires a durable lookup beyond the current owner-local ID. An existing block reference can still locate a conversation for messaging without reading or forwarding the block. The separation is for context management, not access control: memory scope continues to govern reads. Addressability must work even when memory is disabled.

### External client retirement

**External retirement is a separate product cut.** New standalone registrations, external hooks, client installers, CLI setup docs and external-only workflow entry points can retire once daemon launches no longer depend on them. Keep the launcher-owned MCP mechanism. Existing installations need a working cleanup path before dropping hook commands: global registrations use `--managed-by-hooks`, which hides discovery tools. Removing hooks alone can leave a configured bridge without either discovery route. Remove only Subfleet-owned integrations and address strict validation of existing `orchestrator.clients` settings. Removing support also ends current standalone Claude Code and manual external MCP use; no replacement driver follows automatically. Preserve historical inspection separately from authorization to start new work.

## Hypotheses and Tests

- A clean client without global Subfleet registration can run a root, a lead and a specialist. Verify a real nested tool call, not just tool listing, then repeat after compaction and cold resume. Check a leaf with no grants, restricted Codex and filtered Antigravity. A root-only catalog or a missing role tool falsifies equivalence.
- Send separate reports to a parent and an independent requester. Inspect actual next prompts after idle, concurrent input and cold resume. A missing explicit message, duplicate delivery, automatic forwarding of ordinary prose or wake-up after operator stop falsifies the model.
- Verify that a known address survives restart, works across projects with memory disabled and does not grant stop or history access. Check that a block reference reaches the containing session without importing its history. Delete a coordinator and verify independent contacts remain intact.
- Reverse the order of two senders, then fail execution. Only the owner should receive the automatic failure in both cases. Separately fail a delivery and check the sender's outcome.
- Pre-existing sessions can be inspected without external runtime support. Verify a copy of historical data containing both registration kinds and nested links before changing durable storage. Live continuation of old sessions is a separate decision.

## Options and Trade-offs

- **OPT.01: Existing nested roles only.** Smallest change. Covers work distribution today, but keeps delegated client setup and wait-based coordination.
- **OPT.02: One managed runtime, ownership trees and explicit messages.** Preserves activity and stop semantics, supports independent coordinators and avoids guessing report recipients. Requires changes to addressing, delivery, resume and policy checks. A missed report can stall coordination.
- **OPT.03: Every agent is a standalone Workbench chat.** Adds independent lifecycle and operator messaging but reintroduces RM75's navigation, stage, notification and group-management problems without solving nested delivery by itself.

## Recommendation

Choose OPT.02. Retire external operation as a deliberate outcome, not the starting assumption for delivery. Keep profiles and grants distinct from the ability to receive messages. Do not adopt a new communication framework or require provider-specific callbacks just to wake an idle session.

## Action Plan

The highest-value feasibility check combines a nested lead, a specialist and an independent requester without global Subfleet registration. Check delivery across resume, failure routing and role restrictions. Make old-client cleanup and historical data access release criteria for removing external entry points. This assessment does not establish runtime parity.

## Assumptions

Operators can supply known addresses or references for independent chats. No session directory or new mechanism for recursive delegation is assumed. The local operator can inspect stalled conversations through Workbench.

## Open Questions

### QST.02: Which previously stored conversations must support continued execution?

High impact for migration. Stored roots and delegated registrations have different ownership constraints. Preserve history and lineage; decide whether previously started work must also be resumable before committing to a storage change. Do not assume that preserving history requires keeping standalone launch support.

## References

- `internal/domain/memory/ref.go`, `internal/usecase/execution/memory_guidance.go`: reference resolution and current memory guidance.
- `internal/domain/execution/turn.go`, `internal/usecase/execution/{driver_contract,managed_interfaces,transitions,chat_events,stop}.go`: driver lifecycle, turn settlement and stop scope.
- `internal/usecase/mcp/{managed,discovery,memory,workflows}.go`, `internal/usecase/catalog/{service,launch}.go`, `internal/config/runtime.go`: identity, permissions and depth.
- `internal/repository/sqlite/migrations/{010_managed_binding,011_managed_execution,027_work_stages}.sql`, `internal/repository/registration/{managed,orchestrator}.go`, `internal/repository/execution/{call,delivery}.go`: ownership, persistence and result claims.
- `internal/infra/driver/pi/{launch.go,launch/managed_bridge.go,launch/managed_extension.js,launch/managed_delegation.js}`: settings, injected integration and private waits.
- `internal/infra/driver/codex/{launch/managed_bridge,session/managed_readiness}.go`: MCP registration and full-access policy.
- `internal/infra/driver/acp/{launch,managed,protocol,managed_agents,antigravity/config,generic/profile}.go`: session injection, readiness and profile limits.
- `cmd/subfleet/hook.go`, `internal/usecase/hook/service.go`, `internal/app/config.go`, `docs/operation.md`, `docs/mcp-contract.md`: external setup, driver coverage and delegated restoration.
