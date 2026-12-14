# Idea: Portable MCP Workflows and Explicit Agent Permissions

## Definitions

See the [workflow glossary](terms.md) and [Subfleet glossary](../../../../terms.md).

## Context and Problem

See the [problem statement](problem.md#observed-problem) for workflow execution (PRM.01), progress monitoring (PRM.02), agent permissions (PRM.03) and operator visibility (PRM.04).

## Goal

Subfleet has one local owner. The same person configures the service, uses it and inspects work as the operator. They can use one workflow catalog across clients and tell from a named agent's definition what it can start. The same permissions apply whether the agent works directly or by delegation. The owner can follow work independently of those permissions and of the client's user interface.

## Affected Scenarios

- A developer defines which agents may work directly, accept delegated tasks or do both, and what each may start, even without workflows.
- A main agent discovers permitted workflows, starts independent tasks, moves between stages and recovers a chosen run after losing context or restarting.
- A subagent can have permission to choose a workflow or start with a designated initial workflow. It can continue the same run across turns.
- The owner can change a valid configuration or disable workflows regardless of the state of existing sessions and runs.
- An operator follows sessions and workflow runs in the Operator API and `subfleet watch` (`sfw`), optionally filtering by the agent that initiated the work.

## Scope and Non-Scope

### In Scope
- Optional built-in workflow capability on Subfleet's existing `/mcp` endpoint, enabled only when a workflow catalog is configured (subagent-only configurations expose zero workflow tools or prompts).
- One daemon-wide catalog in Subfleet's own declarative YAML format. A workflow describes a flat graph of stages with goals and instructions, optional shared instructions, `advance` and `rework` transitions with grounds, and relative `{{path}}` references to reusable text. Subfleet validates the graph and reloads the catalog with its configuration. The format is independent of the client and backend.
- A single agent definition for direct and delegated work. Permissions belong to the named agent, not a parent, a workflow or a separate caller policy. This also applies to delegation without a workflow catalog.
- Standard MCP Prompts (`prompts/list`, `prompts/get`) exposing permitted workflows alongside MCP tools.
- Flat multi-stage workflow execution over MCP: activation, graph-validated `advance` and `rework` transitions with grounds and completion basis, explicit exit (with final stages remaining active until exit or replacement), and self-correcting refusals.
- Durable runs identified explicitly across chats, connections, context compaction and restarts. A connection is not a conversation identifier.
- Optional initial workflows for delegated work on `pi`, `codex`, `acp` and `tmux`. The client needs access to the relevant MCP tools to interact with the run.
- Operator inspection of sessions, their history and workflow progress without borrowing any agent's permissions.

### Out of Scope
- Backward compatibility with earlier configurations, tool contracts, tokens, sessions or stored data. Restarting the same version with its existing state is not an upgrade.
- Importing or maintaining compatibility with third-party workflow formats.
- Switching models or reasoning settings by workflow or stage.
- Nested workflows, workflow stacks, stage-bound workflows, and transition-bound workflows.
- Grouping workflows by kind, creating workflows or editing stages at runtime, and project-local workflow catalogs.
- Defining delegation permissions on workflows rather than on agents.
- Host-executed stage triggers (such as knowledge-accumulation hooks).
- Host-hook mechanisms that require intercepting CLI internals: reminders based on local host tool-call counts, unsolicited checkpoint injection on context compaction without an agent tool call, conversation-tree rewind, and host guard hooks (such as file-read guards, interactive-question denial, or forced skill reloads).
- Inferring the active chat from an MCP connection, controlling how clients display prompts, or forcing a model to invoke a tool or carry out stage instructions.
- Distribution or loading of agent skills (`SKILL.md`), which host CLIs manage independently.

## Requirements

The public naming constraint applies with and without a workflow catalog: all seven delegation tools use `subagent_*` names without aliases.

Agent operations on workflows require an enabled catalog and a client configured to use the relevant MCP tools. Session controls, delegation and operator inspection do not require a catalog.

### Functional Requirements

- [X] FRQ.01: With no catalog configured, Subfleet exposes no workflow tools or prompts. With a catalog, Subfleet validates the entire catalog, agent permissions referencing it and initial workflow selections before accepting it at startup or reload. Each workflow takes its ID from the filename and provides a description, optional shared instructions and stages with goals and instructions. Relative `{{path}}` references must be readable and expand once. Unsupported CLI-specific fields are rejected.
  - Stage IDs are unique. There is exactly one initial stage and at least one final stage. The `advance` graph is acyclic and reaches every stage from the initial stage. A final stage has no outgoing `advance`; every other stage has at least one. Each `rework` points to a strict `advance` ancestor. Every `rework` and each branch of a multi-way `advance` requires grounds.
  - Invalid updates leave the active configuration unchanged. Subfleet applies a valid reload without waiting for any session or run to finish, including when the owner disables the entire catalog. Active, abandoned or permanently unusable sessions and unfinished runs cannot prevent the change. Subsequent requests use the new configuration.
  - Existing runs retain their progress, original definitions and expanded instructions even when a definition is removed. Disabling workflows makes workflow operations unavailable without ending or resetting runs. It does not prevent new delegations or messages to otherwise usable sessions, including sessions with unfinished runs. Re-enabling workflows lets agents continue their own runs from the saved stage.
  - Origin: PRB.01, PRB.02.
  - Goal: Let the owner change workflow availability without losing saved progress or interrupting ordinary delegation.
  - Feasibility: Confirmed. The daemon already publishes validated configuration independently of turn completion. Existing conversations use saved launch settings.

- [X] FRQ.02: Each agent can discover the IDs and descriptions of its permitted workflows and activate them through MCP tools, independently of its permission to delegate. Subfleet denies unpermitted activation. For clients that support MCP Prompts, Subfleet lists only those workflows and returns their prompts on request. Retrieving a prompt does not start a run.
  - After a successful reload the next discovery, prompt request, activation or replacement uses the agent's current permissions. Removing permission to start a workflow does not revoke access to an existing run. Continuing an existing run grants no new rights.
  - Origin: PRB.01, PRB.02, PRB.04.
  - Goal: Keep discovery and new starts within the agent's own permissions while preserving work in progress.
  - Feasibility: Confirmed under the MCP prerequisite. Both supported protocol versions offer tools and prompts. Standard tool calls can identify the acting session separately from the connection.

- [X] FRQ.03: Starting a permitted workflow creates a durable run and returns its identifier, shared instructions, stage and transition map, initial goal, full initial instructions and available transitions with their grounds. Separate standalone tasks may use the same workflow, main agent, directory and MCP connection.
  - For a host, replacing a run requires identifying the run to replace. For a delegated session there is at most one active run. Selecting the same workflow for an identified active run is refused without changes. Selecting a different permitted workflow replaces only that run. A delegated replacement keeps the session, initiating agent and workspace.
  - Origin: PRB.01, PRB.02.
  - Goal: Start independent tasks without one chat accidentally ending another chat's work.
  - Feasibility: Confirmed. Standard tool requests and results carry explicit identifiers even when several chats use one connection.

- [X] FRQ.04: Within an active workflow run, an agent can request a transition to a target stage (providing a non-empty completion basis and, when required by the transition's grounds, a valid ground identifier) or explicitly exit the run at any stage (providing a non-empty reason). The system permits an `advance` transition only when defined from the active stage in the workflow graph, permits a declared outgoing `rework` transition only to an earlier stage on the active run's current route (rewinding the recorded route to that target stage), validates grounds (required when multiple grounds exist, auto-selected when one ground exists, rejected when none exist), persists the updated state atomically, and returns the entered stage's goal, guidelines (always delivered in full on first visit to a stage and retrievable in full on demand on revisits), available outgoing transitions, and exit guidance when entering a final stage (which remains active with its route-dependent `rework` transitions until explicit exit or replacement). When required arguments are absent or have the wrong type, the agent receives argument guidance without changing any run. When a well-formed transition or exit request for an accessible active run is refused, the system keeps run state unchanged and returns the refusal reason alongside the run's actual active stage, stage goal, and currently available transitions.
  - Origin: PRB.01, PRB.02.
  - Goal: Enforce identical graph-validated progression and self-correcting error recovery across all agents.
  - Feasibility: Confirmed. The workflow definition, current route and previous visits supply the facts needed to check each move.

- [X] FRQ.05: An agent explicitly identifies the run it wants to inspect, advance, rework, exit or replace. A run identifier selects a run but does not by itself grant access. A main agent may access only standalone runs under its own name. A delegated session may access only its own runs, even if another session or a main agent uses the same agent definition. Requests that do not identify an accessible run cannot change one.
  - After context compaction, reconnect, stdio bridge recovery or a CLI or daemon restart, an agent can continue an unfinished run by ID and retrieve its full shared instructions, active goal, full stage instructions and available transitions. If the ID is lost, a host can list its unfinished runs by working directory and explicitly select one. A delegated session can recover its own active run. Listing or inspecting runs never changes another run or transfers control.
  - Origin: PRB.01, PRB.02.
  - Goal: Preserve progress and isolate unrelated tasks even when clients reuse or replace their MCP connections.
  - Feasibility: Confirmed. Subfleet retains session identifiers and working directories across restarts. Standard tool calls allow explicit selection independent of the connection.

- [X] FRQ.06: A `subagent` or `both` agent may designate one of its permitted workflows as its `initial_workflow`. An unpermitted or unknown selection is invalid. No workflow starts automatically for a main connection or for a delegated session without an initial selection, even if only one workflow is permitted.
  - On a new delegated session with an initial workflow, Subfleet creates and binds the run before the first turn and delivers the task, run identifier, shared instructions, stage map and full initial guidance together. Subsequent turns, including a successful native resume, give the subagent enough information to identify and continue its own run. Ending a turn, resuming a session or changing the initial selection does not end or restart that run.
  - This applies to `pi`, `codex`, `acp` and `tmux` when the selected CLI exposes the required Subfleet MCP tools. Instructions alone do not provide tool access.
  - Origin: PRB.02, PRB.03.
  - Goal: Distinguish permission to choose a workflow from automatic startup on delegation.
  - Feasibility: Confirmed under the MCP prerequisite. All four drivers can deliver task text on initial and subsequent turns, including after a successful native resume.

- [X] FRQ.07: An operator can inspect active and recent standalone and delegated runs through the Operator HTTP API and `subfleet watch` (`sfw`). Both reflect transitions and exits, showing the workflow, current or last stage, status, timestamps, working context, initiating agent and any linked delegated session. Operators can distinguish runs across linked Git worktrees, inspect individual runs beyond the summary and keep the selected session and history in view.
  - Origin: PRM.02.
  - Goal: Follow workflow progress independently of delegated turn status or client UI.
  - Feasibility: Confirmed. The Operator API and terminal already refresh session information across linked worktrees while following the selected history.

- [X] FRQ.08: With or without a workflow catalog, each named agent has one definition. A `main` agent connects directly and is not a delegation target. A `subagent` accepts delegated tasks and cannot connect as a main agent. A `both` agent can do either with the same permissions. Only agents that accept delegated work need a configured backend.
  - An agent's `agents` and `workflows` permissions are independent. Omission or an empty list grants nothing in that category. An explicit wildcard grants all eligible targets in that category. Named references must resolve to eligible targets. Without a workflow catalog no workflow may be selected or started. Invalid definitions or references prevent startup or reject the entire reload without changing the active configuration.
  - Origin: PRB.03, PRB.04.
  - Goal: Let a developer determine an agent's own permissions from its definition alone.
  - Feasibility: Confirmed. The daemon already validates named targets and backend references before accepting a configuration.

- [X] FRQ.09: A main client must explicitly identify a configured agent allowed to connect directly. Subfleet refuses missing, unknown or ineligible names. A delegated session acts as the agent that Subfleet launched. A parent, default policy or other agent cannot supply missing permissions. Subfleet rejects configurations that still use `callers`, `strict_callers` or `default_caller` rather than silently ignoring them.
  - At every nesting level Subfleet checks the current permissions of the agent making the request. It lists and starts only permitted subagents, subject to existing backend availability and launch depth limits. Removing a grant preserves ownership of existing sessions but prevents new launches under that grant. Removing an agent leaves no permissions for new work under its name. Reconnecting as a main agent requires a valid name again; saved work is not reassigned.
  - Origin: PRB.03, PRB.04.
  - Goal: Prevent fallback or inherited permissions during connection, nested delegation, reload and reconnect.
  - Feasibility: Confirmed. Subfleet knows which agent it launches, retains session ownership and depth, and already checks permissions on new requests.

- [X] FRQ.10: Operator visibility is independent of every agent's permissions. In the Operator API and `sfw`, no agent filter means all work within the selected project scope. A supplied agent name matches only work initiated under that name, even if the agent has since been removed. An unmatched name returns no matching work, never another agent's results.
  - A standalone run is attributed to the main agent. A delegated session and its workflow runs are attributed to the agent that directly launched that session, not the root of the delegation chain. The operator can distinguish the initiating agent from the executing subagent. The same scope applies to session history and associated diagnostics. Changing delegation permissions does not change the operator's view of past work.
  - Origin: PRM.04.
  - Goal: Let the operator inspect the intended work without using an agent's rights as a visibility filter.
  - Feasibility: Confirmed. Sessions already retain the initiating label, executing role and working location independently of current configuration.

### Non-Functional Requirements

- [X] NRQ.01: All agent operations are available through standard MCP tools on a protocol version supported by both the client and Subfleet. They require at most standard MCP client configuration, permission to use those tools and brief agent guidance. No workflow plugin, lifecycle hook, proprietary conversation metadata, automatic environment forwarding or per-CLI catalog conversion is required. Subfleet validates requested transitions, not whether the agent actually performed the work described in its completion basis.
  - Origin: PRB.01, PRB.02.
  - Goal: Keep the same workflow rules usable across clients without relying on their internal chat lifecycle.
  - Feasibility: Confirmed under the MCP prerequisite. Standard tools accept explicit arguments and return results without requiring access to client conversation metadata.

- [X] NRQ.02: MCP workflow tool failures return concise, actionable guidance to calling agents without exposing internal storage, filesystem, or daemon diagnostics (consistent with `docs/mcp-contract.md`), while operators receive complete original validation, reload, and runtime errors with root causes in operator logs and operator API responses.
  - Origin: PRB.01, PRB.02, PRM.02.
  - Goal: Preserve clean agent self-correction alongside full operator troubleshooting visibility.
  - Feasibility: Confirmed. The current delegation interface separates public guidance from the original operator diagnostics.

## Justification of Requirements

| What does not work now | Requirements that fix it |
|---|---|
| PRB.01: A main agent cannot start or continue a workflow through Subfleet. | FRQ.01 (optional catalog and reload), FRQ.02 (agent access, tools and optional prompts), FRQ.03 (independent starts and explicit replacement), FRQ.04 (progression, refusals and exit), FRQ.05 (explicit selection, shared connections, compaction and restarts), NRQ.01 (standard MCP), NRQ.02 (agent guidance and operator diagnostics) |
| PRB.02: A delegated agent starts without a workflow and cannot continue it across turns. | FRQ.01 (shared catalog and reload), FRQ.02 (agent permissions), FRQ.03 (replacement in the same session), FRQ.04 (progression, refusals and exit), FRQ.05 (session isolation and recovery), FRQ.06 (initial workflow and continuation across compatible clients on all four backends), NRQ.01 (no client hooks), NRQ.02 (agent guidance and operator diagnostics) |
| PRM.02: An operator cannot see the stage or distinguish the end of a turn from the end of a workflow. | FRQ.07 (active and recent runs in the Operator API and watch), NRQ.02 (operator diagnostics) |
| PRB.03: The developer must reconcile a launchable role with a separate access policy. | FRQ.08 (one definition for main, subagent or both), FRQ.09 (explicit identity), FRQ.06 (initial selection distinct from permissions) |
| PRB.04: An agent can receive permissions that were not granted to it. | FRQ.08 (independent explicit grants), FRQ.09 (direct and nested access without fallback), FRQ.02 (current workflow permissions) |
| PRM.04: Filtering by one name can show another agent's work. | FRQ.10 (independent operator visibility and exact attribution for runs, sessions, history and diagnostics) |

Sufficiency: Each problem part has corresponding requirements. Workflow availability is independent of permission to delegate and of the state of existing sessions.

Necessity: Each requirement (FRQ.01 through FRQ.10, NRQ.01, NRQ.02) stands in at least one row.

Feasibility: The [reload path](../../../../../internal/usecase/daemon/service.go) publishes a validated configuration without waiting for sessions to end. The [session worker](../../../../../internal/usecase/session/worker.go) delivers requests to new, live and resumed conversations. The [MCP tool contract](../../../../mcp-contract.md) already supports explicit authorization independent of the transport, and the [Operator API](../../../../../api/operator/main.tsp) exposes saved session history. With the necessary MCP tools enabled, these capabilities support the requirements together. This does not establish that the proposed workflow behavior has been implemented or tested.

## Critical Scenarios

- SCN.01: Delegation without a workflow catalog
  - Requirements: FRQ.01 (optional catalog), FRQ.08 (agent definitions without workflows), FRQ.09 (explicit delegation rights), NRQ.01 (standard MCP), delegation tool naming constraint.
  - Level: external.
  - Area: Daemon configuration, MCP client and delegated session.
  - Flow: With no catalog configured, a named main agent finds the seven `subagent_*` delegation tools without aliases and no workflow tools or prompts. It can delegate to an explicitly permitted subagent and continue the resulting conversation. A target outside its permissions is neither listed nor launchable.

- SCN.02: Discovery, prompt preview and activation
  - Requirements: FRQ.01 (valid catalog and rule expansion), FRQ.02 (agent permissions, tools and prompts), FRQ.03 (activation), FRQ.08 (independent grants), NRQ.01 (tools alone suffice), NRQ.02 (denials), delegation tool naming constraint.
  - Level: external.
  - Area: Catalog, agent permissions, MCP tools and prompts.
  - Flow: With a catalog enabled, the seven delegation tools retain their prefixed names without aliases. A main agent permitted to start workflows but not to delegate discovers only permitted workflow IDs and descriptions through tools. A prompt-capable client sees the same choices and can retrieve a permitted prompt without starting a run. A forbidden prompt is unavailable, and forbidden activation returns actionable guidance without internal details. A tools-only client starts a permitted workflow and receives a run ID, the stage and transition map, the initial goal, full stage instructions and available transitions with their grounds. Shared instructions appear when defined. Relative rule references expand once, including when a fragment itself contains a reference.

- SCN.03: Progression, rework and exit
  - Requirements: FRQ.04 (advance, grounds, route, revisits, refusals, final stages and exit), FRQ.05 (explicit selection), NRQ.01 (standard tools), NRQ.02 (agent guidance).
  - Level: external.
  - Area: Agent, workflow tools and selected run.
  - Flow: The agent identifies the run and provides a completion basis for each move. It advances without grounds on an unconditional edge, omits the only ground on a single-ground edge and chooses a declared ground on a multi-ground edge. Each first visit supplies the full instructions, goal and available moves.
  - A move outside the outgoing transitions, rework outside the current route, a missing required choice, an undeclared or inapplicable ground, a blank basis or a blank exit reason leaves the run unchanged. The agent receives the reason, actual stage, goal and available moves without internal details. Missing or wrongly typed required arguments instead produce argument guidance without changing the run.
  - A final stage remains active and offers exit guidance. The agent uses a permitted rework there, follows another branch and cannot rework to a stage removed from the route even if visited before. It can retrieve full instructions on revisits. A reasoned exit ends the selected run, whether at a final stage or earlier.

- SCN.04: Independent tasks and explicit replacement on shared and separate connections
  - Requirements: FRQ.03 (independent starts and targeted replacement), FRQ.05 (selection, isolation, compaction and lookup), NRQ.01 (no chat metadata), NRQ.02 (access refusals).
  - Level: external.
  - Area: Host chats, parallel terminals and MCP tools.
  - Flow: Two chats sharing one MCP connection and a separate terminal start the same workflow as the same main agent in the same directory. Each gets a distinct run ID. Advancing one run leaves the others untouched. A request to change a run without identifying it changes none.
  - After context compaction the host has lost the ID. It lists unfinished runs by directory, explicitly selects one and retrieves its full shared instructions, current goal, full stage instructions and available moves. Neither listing nor reading changes any run or transfers control. A different main agent cannot find, read, modify or replace these runs even with a known ID.
  - An attempt to replace the selected run with the same workflow is refused without changes. Replacing it with a different permitted workflow ends only that run and returns the new run at its initial stage. The other tasks continue independently.

- SCN.05: Recovery across reconnects and restarts
  - Requirements: FRQ.04 (consistent saved route and stage), FRQ.05 (reconnect, bridge recovery, daemon and CLI restarts), NRQ.01 (no lifecycle hooks).
  - Level: external.
  - Area: Host client, direct MCP connection, stdio bridge and daemon.
  - Flow: A host advances a standalone run and rewinds its route. After reconnecting directly, after a daemon restart with the stdio bridge still running, and after restarting the CLI, the host explicitly identifies the run. Each time it recovers the last committed stage, full instructions and moves allowed on the retained route. It can continue the run without starting another one. If it loses the ID on restart, it can find the unfinished run by directory and select it explicitly.

- SCN.06: Validate, change, disable and re-enable workflows during active work
  - Requirements: FRQ.01 (validation, reload, disablement and continuity), FRQ.02 (current permissions), FRQ.05 (recovery of saved runs), FRQ.06 (initial workflow and follow-up), FRQ.07 (operator inspection), FRQ.08 (agent references), FRQ.09 (delegation permissions), NRQ.02 (operator diagnostics).
  - Level: external.
  - Area: Daemon startup, configuration reload, operator logs and API, MCP clients and delegated sessions.
  - Flow: Subfleet rejects an invalid catalog at startup and on reload. Invalid cases include missing required workflow or stage content, duplicate stage IDs, invalid initial or final stage counts, an advance cycle or unreachable stage, outgoing advances from a final stage, a non-final stage without an advance, rework to a non-ancestor, missing required grounds, unreadable rule fragments, unsupported CLI fields and unresolved references in an agent’s permitted or initial workflows. Operators receive the original causes in logs and, for reload, the API response.
  - Rejected changes leave discovery, permissions and runs intact. A valid reload changes definitions, rule text and grants, including removal of a workflow in use. Subsequent discovery, prompt access, activation and replacement attempts reflect the accepted changes without a restart. Existing runs continue with their original instructions and transitions even after removal or revocation.
  - The owner disables workflows with a valid reload while standalone and delegated runs are unfinished. Some sessions are active, others abandoned or permanently unusable. Subfleet applies the change without waiting for any of them to finish. Clients no longer see workflow tools or prompts and cannot advance a run. The owner can still inspect saved progress.
  - A main agent can still delegate to a permitted agent and send a follow-up to a usable session with an unfinished run. A forbidden delegation remains forbidden. Neither the follow-up nor disabling workflows ends or resets the run.
  - The owner re-enables workflows. The main agent and the returning subagent can each continue their own run from the saved stage with the original instructions and available transitions. Neither needs to start a new run.

- SCN.07: Delegated workflow across turns and native resume
  - Requirements: FRQ.02 (current grants and continued access), FRQ.03 (single active delegated run), FRQ.05 (session isolation and recovery), FRQ.06 (automatic start, follow-up and resume), FRQ.09 (no inherited permissions), NRQ.01 (portable tool access).
  - Level: external.
  - Area: Delegated sessions on `pi`, `codex`, `acp` and `tmux`, their MCP clients and Subfleet.
  - Flow: On each backend with the required MCP tools available, two sessions of the same agent start separate runs of its permitted initial workflow. Before each first turn, Subfleet supplies the task, run ID, shared instructions, map and full initial guidance. Each agent can identify and advance only its own run. Neither the host nor the other session gains access by knowing its ID. A delegated session cannot operate on a standalone run, even under the same agent name.
  - The parent has permissions that the subagent lacks. Neither delegation nor automatic startup grants them to the child. After a reload changes the initial selection and withdraws permission to start the previous workflow, a new session starts the new selection. Existing sessions can still inspect and advance their original runs but cannot start the withdrawn workflow or replace their run with another forbidden one. Subsequent discovery, prompt access and delegation reflect the new permissions.
  - After a turn ends, a follow-up on the live conversation and a later successful native resume both let the agent recover its own active run and continue from the last stage through exit. Neither creates a second run. The interaction requires no workflow plugin, client hooks, proprietary chat metadata or automatic environment forwarding. Receiving task text alone does not demonstrate MCP access (QST.01).

- SCN.08: Operator API visibility and delegated replacement
  - Requirements: FRQ.03 (delegated replacement), FRQ.07 (active and recent runs and project visibility), FRQ.10 (attribution after replacement).
  - Level: external.
  - Area: Host and delegated sessions, Operator HTTP API.
  - Flow: An operator follows standalone and delegated runs through stage changes and exits. The API shows the workflow ID, stage, run status, timestamps and working context for each, and a linked session only for delegated runs. A delegated session cannot replace its run with the same workflow. A permitted replacement leaves one active run for that session and preserves its initiating agent and workspace even if a different directory is supplied. The operator can distinguish the replaced run from its successor. Initiating-agent and project filters restrict both active and recent results across linked worktrees.

- SCN.09: Live monitoring in `subfleet watch` (`sfw`)
  - Requirements: FRQ.07 (terminal visibility, worktrees, individual runs and history), FRQ.10 (operator scope).
  - Level: external.
  - Area: Operator HTTP API and terminal monitor.
  - Flow: An operator sees a standalone run even when no session exists. As delegated work starts, the monitor shows both kinds of run within the selected agent and project scope, including linked worktrees. It reflects transitions, replacements and exits without losing the selected session or its history. Even in a compact view, the operator can inspect individual active and recent runs beyond the summary and distinguish their workflow, stage, status, directory, timestamps, initiating agent and any linked session.

- SCN.10: Runtime failure during a workflow change
  - Requirements: FRQ.04 (atomic update), NRQ.02 (agent guidance and operator diagnostics).
  - Level: external.
  - Area: Workflow tools, operator logs and Operator HTTP API.
  - Flow: Subfleet cannot save a requested transition. The agent receives concise guidance without storage, filesystem or daemon diagnostics. The operator can see the original error and its causes in the logs and Operator API. Once inspection is available again, the stage, route and available moves agree with the last successful change.

- SCN.11: Agent types and initial workflow selection
  - Requirements: FRQ.01 (catalog references), FRQ.02 (permitted choice), FRQ.05 (separate ownership), FRQ.06 (optional initial workflow), FRQ.08 (agent types and validation), FRQ.09 (main admission).
  - Level: external.
  - Area: Configuration, MCP clients, direct and delegated conversations.
  - Flow: A named `main` agent connects without a backend and cannot be launched as a subagent. A `subagent` can accept a delegated task but cannot connect as a main agent. A `both` agent can do either with the same grants. Its main connection starts no workflow automatically, even when delegated sessions have an initial workflow. The two contexts cannot access each other's runs.
  - A delegated agent with one permitted workflow but no initial selection receives the task without an active run and can explicitly start that workflow. Unknown or unpermitted initial selections, an initial selection on a main-only agent, missing required backends and delegation grants naming unknown or main-only targets are rejected at startup and on reload. So are configurations relying on `callers`, `strict_callers` or `default_caller`. A rejection leaves the running configuration intact.

- SCN.12: Explicit permissions at every delegation level
  - Requirements: FRQ.08 (omitted, empty, named and wildcard grants), FRQ.09 (identity, nested delegation, limits, reload and reconnect), NRQ.01 (standard MCP).
  - Level: external.
  - Area: Main and delegated MCP clients, agent definitions and session ownership.
  - Flow: Missing or unknown main-agent names are refused, including on reconnect. A main agent with broad permissions delegates to a more restricted agent. Each can discover and start only its own permitted subagents and workflows. A child allowed to delegate to one further agent cannot launch another just because its parent can. Omitted and empty grants allow nothing in their respective categories; an explicit wildcard covers only eligible targets in its category. Backend availability and the launch depth limit still apply.
  - After a reload removes a delegation grant, the next listing and launch reflect the removal. Existing children remain under their original owner. Restoring the grant allows new work again. Removing the requesting agent leaves no new permissions for its live connection, and it cannot reconnect as a main agent under the removed name. No other agent acquires that work.

- SCN.13: Operator filtering independent of agent permissions
  - Requirements: FRQ.07 (agent and workspace context), FRQ.10 (exact initiator, unfiltered view, history and diagnostics).
  - Level: external.
  - Area: Operator API and terminal monitor, standalone work and nested delegation.
  - Flow: A main agent starts a standalone run and delegates a task. Its subagent delegates another task. Without an agent filter the operator sees all three within the project. Filtering by the main agent shows its standalone run and the session it launched, including that session's workflow, but not the session started by the subagent. Filtering by the subagent shows the latter session and its run. The operator can distinguish initiator from executor.
  - Session history and related diagnostics follow the same scope. Revoking permissions or removing an agent does not hide work previously initiated under its name. An unmatched name returns no work rather than another agent's results.

## Open Questions

### QST.01: Delegated workflow access

Resolved as an operating prerequisite: the selected client must have Subfleet configured and the required MCP tools enabled. The behavior to verify is whether Subfleet applies the right session's permissions and keeps runs isolated, not whether each CLI implements MCP.

## Technical Supplement

No technical supplement required.

## References

- [Subfleet architecture](../../../../arch.md)
- [MCP tool contract](../../../../mcp-contract.md)
- [Subfleet user guide](../../../../operation.md)
- [MCP 2025-11-25: session management](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports#session-management) and [MCP 2026-07-28: statelessness](https://modelcontextprotocol.io/specification/2026-07-28/basic#statelessness)
- [Codex MCP configuration](https://developers.openai.com/codex/mcp/), [ACP session setup](https://agentclientprotocol.com/protocol/v1/session-setup), [Antigravity MCP support](https://antigravity.google/docs/mcp.md)
