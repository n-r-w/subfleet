# RM75 analysis: One managed execution model for Subfleet agents

Can Subfleet coordinate parallel work without creating more Workbench chats, installing global client integrations or keeping an external orchestrator path?

## Scope

Interactive agent sessions launched by the daemon: Workbench roots, delegated leads and their specialists across Pi RPC, Codex app-server and ACP. This is a feasibility assessment, not an implementation specification. One-shot title generation, suggestions and model probes are not conversational agents. The [proposal](proposal.md) records the current direction and what remains undecided.

## Key definitions and abbreviations

- **Managed session** (proposed): a conversation whose launch, subsequent input, native resume, events and stop are controlled by the daemon.
- **Root**: the operator-facing conversation of a Workbench task. **Delegate**: a managed session with a direct parent and its own role. **Lead**: an ordinary delegate with grants to launch specialists, not a third runtime type.
- **Turn**: one input and its outcome. **Assignment**: the work requested by a parent, which may take several turns. **Callback**: delivery of an event to a session, not a requirement for an MCP client to call the model on the server's behalf.

## Executive Summary

One session model is feasible at the product and protocol level for the supported managed launch paths. Share the mechanics, not the root's privileges, UI or workflow ownership. Keep one Workbench card per operator task. Do not model each specialist as an independent chat. Removing external entry points simplifies the end state but is neither necessary nor sufficient for callbacks.

## Background and Context

The planning scenario requires parallel work in separate checkouts, questions and results flowing back to a planner, and further delegation by each lead. Git can prepare worktrees before launch; `subagent_start` already accepts an existing directory. Independent child cards, detachment and a separate wave lifecycle are not required for this scenario. These were major reasons for the [original separate-chat design](chat-alternative.md).

## Method and Data Sources

Static inspection at `588df341`, including launch and resume paths, role grants, MCP discovery, persisted identities, stop and result handling, and representative role configurations. The Claude Code comparison uses published behavior, not an inspection of proprietary internals. No live CLI execution, delivery timing measurements, schema changes or migration trials. Paths below are relative to the repository.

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

### What Claude Code does when work outlives a turn

The following are distinct behaviors in the [subagent documentation](https://code.claude.com/docs/en/sub-agents), not a single completion protocol:

- **Background results.** A [background subagent](https://code.claude.com/docs/en/sub-agents#run-subagents-in-foreground-or-background) reports by completion notification in a later turn. The caller does not need to poll to obtain the report. This does not mean every invocation is asynchronous.
- **Nested work.** In an [interactive terminal](https://code.claude.com/docs/en/sub-agents#let-subagents-spawn-their-own-subagents), a spawning subagent waits for its background children before finishing; the main conversation gets its summary. In `claude -p` and the Agent SDK, a background child that outlives its caller can report directly to the main conversation instead. The difference matters when a lead is responsible for combining independent reviews.
- **Follow-ups.** [SendMessage](https://code.claude.com/docs/en/sub-agents#resume-subagents) can resume a completed, addressable subagent with its history. A subagent can message its own launcher without redirecting the launcher's results back to itself. This does not require agent teams.
- **Explicit handback is conditional.** The [tools reference](https://code.claude.com/docs/en/tools-reference) describes `SubagentHandback` for most non-fork subagents in auto mode, not a universal obligation to call a completion tool.
- **Agent teams are a different feature.** [Agent teams](https://code.claude.com/docs/en/agent-teams#how-agent-teams-work) distinguish automatic idle notifications from changes to shared tasks. [Hook events](https://code.claude.com/docs/en/hooks#hook-lifecycle) distinguish `SubagentStop`, `TeammateIdle` and `TaskCompleted`. The [documented limitations](https://code.claude.com/docs/en/agent-teams#limitations) include stale task status when a teammate misses a completion update. These hooks describe separate events, not a requirement for Subfleet to install hooks or adopt a shared task list.

## Analysis and Interpretations

**One runtime, different relationships.** Bind the live CLI connection to a concrete session, not to the fact that it is a root. Resolve the real role, parent, depth, worktree, memory and workflow from that session. A root gets operator input; a delegate gets parent input. Keep launch policy in the drivers and session scheduling in the daemon. A shared runtime does not require migrating every historical row into a single table or replacing every actor before proving feasibility.

**Communication need not be symmetric in effect.** A child can call a tool to send an update to its immediate parent. The daemon accepts it and schedules the recipient without waiting synchronously for the model's answer. An available recipient starts a new turn; a busy one receives queued input, or targeted steering when supported and requested. A failed or uncertain steering attempt is not silently resent. Stop suppresses wake-ups in the affected branch. Avoid competing consumers: a result must not be delivered both by Pi's private wait and by the daemon.

**The decisive case is a lead waiting for a specialist.** A lead starts a reviewer and finishes its current model turn. The reviewer later asks a question. The lead must still be addressable, and its earlier turn must not have signaled that the branch was ready to merge. A simple default is to leave the assignment open while a direct child has outstanding work, deliver explicit intermediate messages immediately and let the lead report after processing the result. A lead blocked on its own parent must be able to ask before its children finish. Never infer task acceptance from backend idleness. Preserve the existing stop and failure distinctions. No scheduler for waves is needed.

### Completion alternatives for Subfleet

| Candidate | Benefit | Failure to address |
| --- | --- | --- |
| Automatic report after a turn with no outstanding children | No extra completion call to remember. | An agent can ask a question without having any children. A finished turn is not proof of success. |
| Explicit final report tool | The agent declares its own intent. | A missed call leaves the parent waiting; a premature call may leave children behind. |
| Explicit report plus a check for outstanding work | Detects a premature handback. | Still depends on a model call and needs a way to resolve missing reports. |

**Recommended for evaluation, not settled:** use the interactive nested behavior for routing. Keep a lead responsible for its direct children even if its CLI finishes a turn. Deliver each child's outcome to that lead, not to the root as a substitute. Include results not yet processed by the lead when deciding whether it still has work. The last child finishing should wake the lead to synthesize its report, not release an earlier “waiting for reviews” response. If the lead has no outstanding children, automatically forward its answer to its parent for interpretation. A question remains a question; the parent can answer and resume the same session. This avoids inferring acceptance, classifying prose or introducing a mandatory completion tool. The initiating operator or parent decides whether the requested work is satisfactory.

Example: a reviewer asks the lead about a contract while a second reviewer is working. The lead can escalate to the planner immediately, forward the decision down and continue. If the planner explicitly stops the branch, late results must not revive it. If the lead fails, surface the failure and outstanding work rather than silently treating a raw specialist result as the lead's report.

### External client retirement

**External retirement is a separate product cut.** New standalone registrations, external hooks, client installers, CLI setup docs and external-only workflow entry points can retire once daemon launches no longer depend on them. Keep the launcher-owned MCP mechanism. Existing installations need a working cleanup path before dropping hook commands: global registrations use `--managed-by-hooks`, which hides discovery tools. Removing hooks alone can leave a configured bridge without either discovery route. Remove only Subfleet-owned integrations and address strict validation of existing `orchestrator.clients` settings. Removing support also ends current standalone Claude Code and manual external MCP use; no replacement driver follows automatically. Preserve historical inspection separately from authorization to start new work.

## Hypotheses and Tests

- A clean client without global Subfleet registration can run a root, a lead and a specialist. Verify a real nested tool call, not just tool listing, then repeat after compaction and cold resume. Check a leaf with no grants, restricted Codex and filtered Antigravity. A root-only catalog or a missing role tool falsifies equivalence.
- A child result can resume an idle parent exactly once during normal operation without a model-issued wait. Check a busy parent, simultaneous siblings, a middle-level question, a late result after Stop, and a released native handle. Inspect both message history and actual next prompts. A duplicate, premature completion or suppressed question is a failure.
- Pre-existing sessions can be inspected without external runtime support. Verify a copy of historical data containing both registration kinds and nested links before changing durable storage. Live continuation of old sessions is a separate decision.

## Options and Trade-offs

- **OPT.01: Existing nested roles only.** Smallest change. Covers work distribution today, but keeps delegated client setup and wait-based coordination.
- **OPT.02: One managed runtime, one visible root, role-aware children.** Reuses the protocol integrations and preserves existing activity and stop semantics. Requires real changes to identity, delivery, resume and policy checks. Best fit for the stated objective.
- **OPT.03: Every agent is a standalone Workbench chat.** Adds independent lifecycle and operator messaging but reintroduces RM75's navigation, stage, notification and group-management problems without solving nested delivery by itself.

## Recommendation

Choose OPT.02. Retire external operation as a deliberate outcome, not the starting assumption for delivery. Keep profiles and grants distinct from the ability to receive messages. Do not adopt a new communication framework or require provider-specific callbacks just to wake an idle session.

## Action Plan

The highest-value feasibility check is the nested question scenario above with no global Subfleet registration, followed by validating resume, stop and role restrictions. Make old-client cleanup and historical data access release criteria for removing external entry points. This assessment does not establish runtime parity.

## Assumptions

The operator wants only the root as a standalone Workbench task. Delegates remain inspectable and stoppable through Activity. No requirement for direct sibling messaging or arbitrary recursion is assumed.

## Open Questions

### QST.01: When should a lead report to its parent, and what does the report mean?

High impact: downstream work could start too early. Current settlement closes a turn and does not define completion for the whole subtree. Compare the [completion alternatives](#completion-alternatives-for-subfleet) using the nested reviewer case and a leaf asking a question. Settle the reporting rule before specifying automatic delivery. No model-facing wait is needed under any alternative.

### QST.02: Which previously stored conversations must support continued execution?

High impact for migration. Stored roots and delegated registrations have different ownership constraints. Preserve history and lineage; decide whether previously started work must also be resumable before committing to a storage change. Do not assume that preserving history requires keeping standalone launch support.

## References

- `internal/usecase/execution/{driver_contract,managed_interfaces,transitions,chat_events,stop}.go`: driver lifecycle, turn settlement and stop scope.
- `internal/usecase/mcp/{managed,discovery,memory,workflows}.go`, `internal/usecase/catalog/{service,launch}.go`, `internal/config/runtime.go`: identity, permissions and depth.
- `internal/repository/sqlite/migrations/{010_managed_binding,011_managed_execution,027_work_stages}.sql`, `internal/repository/registration/{managed,orchestrator}.go`, `internal/repository/execution/{call,delivery}.go`: ownership, persistence and result claims.
- `internal/infra/driver/pi/{launch.go,launch/managed_bridge.go,launch/managed_extension.js,launch/managed_delegation.js}`: settings, injected integration and private waits.
- `internal/infra/driver/codex/{launch/managed_bridge,session/managed_readiness}.go`: MCP registration and full-access policy.
- `internal/infra/driver/acp/{launch,managed,protocol,managed_agents,antigravity/config,generic/profile}.go`: session injection, readiness and profile limits.
- `cmd/subfleet/hook.go`, `internal/usecase/hook/service.go`, `internal/app/config.go`, `docs/operation.md`, `docs/mcp-contract.md`: external setup, driver coverage and delegated restoration.
