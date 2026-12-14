# Problem Statement

## Key definitions and abbreviations

See the [Subfleet glossary](../../../../terms.md) for agents, operators and sessions, and the [workflow glossary](terms.md) for workflows, stages, transitions and runs. MCP is the Model Context Protocol used by clients to connect to Subfleet.

## Context

Subfleet already gives developers a single local MCP interface for connecting heterogeneous MCP-capable coding-agent CLIs (such as `pi`, Antigravity CLI, Claude Code, Codex CLI, VS Code, and generic ACP clients) and delegating tasks to subagents across heterogeneous backends (`pi`, `codex`, `acp`, and `tmux`).

Structured multi-stage workflows are used both for top-level tasks performed by a host agent and for specialized tasks delegated to subagent roles. Unlike subagent delegation, workflow execution and workflow catalog management currently remain outside Subfleet and tied to individual coding-agent CLIs.

## Observed Problem

- PRM.01: A developer working across multiple coding agents cannot reuse the same workflow through Subfleet when switching clients or delegating tasks. The developer has to arrange workflow execution separately for each client.
  - PRB.01: A developer connects an MCP-capable coding-agent CLI as a host agent and wants to manage one workflow catalog and execute structured workflows identically across any connected CLI (discovering available workflows, starting a workflow run, progressing through stages with validated transitions, keeping parallel terminal runs isolated, and continuing an active workflow run after context compaction or CLI restart). This breaks at connecting the CLI to a portable workflow runtime: Subfleet exposes only seven subagent delegation tools (`internal/controller/mcp/service.go`) and loads no workflow catalog (`internal/config/service.go`). Examples: switching between CLIs such as `pi`, Antigravity CLI, Claude Code, Codex CLI, VS Code, or generic ACP clients; running parallel terminals or resuming a session after context compaction.
  - PRB.02: A developer delegates a workflow-driven subagent role through Subfleet and wants the subagent to start immediately in the initial stage of its assigned workflow and follow that workflow identically on any configured backend. At launch, Subfleet delivers the task and any configured role instructions, but the role has no assigned workflow. On follow-up turns, Subfleet can resume the conversation but has no record of the stage the subagent reached. Examples: running implementation, analysis, or review roles on `codex`, `pi`, generic `acp`, or Antigravity via `acp` or `tmux`.

- PRM.02: An operator following work in a project cannot tell which stage a host agent or delegated subagent has reached. The inspection breaks when the operator looks up progress: the session list and `subfleet watch` show delegated turns, not workflow stages. A standalone host task has no delegated session to inspect. For example, the operator cannot distinguish a review still in progress from a return to implementation, or tell whether the workflow ended when a subagent finished a turn.

- PRM.03: A developer cannot tell from an agent's definition alone which actions Subfleet will allow it to take. This affects delegation even when the developer uses no workflows.
  - PRB.03: A developer configures an agent that can work directly, accept a delegated task, or do both. At configuration time the developer has to reconcile a separate caller policy with a launchable role. For example, a reviewer that can ask an analyst for help has its launch settings in one place and its delegation permissions in another. For a main agent with no backend, the developer can configure only the caller policy, not the same kind of agent definition.
  - PRB.04: A developer expects only the permissions granted to the agent doing the work to apply. At connection time an omitted label selects the default policy, and in non-strict mode an unknown label does too. For example, a reviewer with no delegation grant of its own can be allowed to launch a developer if the default policy allows it.

- PRM.04: An operator trying to inspect one agent's work can get a different set of sessions. At lookup time the monitor uses the same caller policy machinery as agent access. For example, in non-strict mode a filter naming an unknown caller can select the default caller's sessions or even all sessions if the default policy permits that view.

## Affected Audience

- Developers and local operators who use multiple MCP-capable coding-agent CLIs and Subfleet backends and want one consistent workflow mechanism across all of them.
- Host agents and delegated subagents that rely on staged workflow guidelines to execute structured tasks consistently regardless of CLI or backend.

## Evidence

- The [MCP controller](../../../../../internal/controller/mcp/service.go) registers the [seven delegation tools](../../../../mcp-contract.md). A connected host can discover subagents, but there are no workflow tools or prompts.
- `internal/config/service.go`, `internal/config/catalog.go`, and `internal/usecase/daemon/service.go`: configuration loading and reload cover `server`, `callers`, `backends`, and `agents`, with no workflow catalog configuration and no workflow field on agent roles.
- [Session start](../../../../../internal/usecase/session/start.go) and [turn submission](../../../../../internal/usecase/session/worker.go) carry the task into a new or resumed conversation. All four drivers supply the [role, global session ID and depth](../../../../../internal/driver/common/process.go) to the child process. The [stdio bridge](../../../../../internal/config/bridge.go) reads only the role and depth from those variables. Two sessions of the same role at the same depth have the same values for both.
- `README.md` and `docs/operation.md`: document connecting multiple MCP host clients (VS Code, Claude Code, Codex CLI, Antigravity CLI, and other MCP clients) and running four heterogeneous backend families (`pi`, `codex`, `acp`, `tmux`), with no cross-CLI workflow support.
- The [Operator API](../../../../../api/operator/main.tsp) exposes delegated sessions and their events, not workflow runs. The [watch client](../../../../../internal/controller/watch/client.go) lists sessions and reads the selected session's history. A host task without delegation has no entry in either view.
- The [configuration loader](../../../../../internal/config/catalog.go) requires a backend for every entry in `agents`. The [example configuration](../../../../examples/config.full.yaml) puts delegation and session visibility under `callers` instead.
- [Initial caller resolution](../../../../../internal/usecase/catalog/service.go) chooses the default for an empty label even in strict mode. For an unknown nonempty label, strict mode rejects the connection and non-strict mode selects the default. [Launch selection](../../../../../internal/usecase/catalog/launch.go) checks the resolved policy, not the parent's permissions. Removing an already bound label does not switch that live connection to the default.
- [Operator scope](../../../../../internal/usecase/operator/service.go) uses the resolved caller and visibility grant (`internal/usecase/catalog/sessions.go` at `862951e0abcffb006a3868676b3e7979d9fbf09a`) when a caller filter is supplied. Without that filter the operator sees all sessions within the project scope.

## Impact

- **HIGH**: Developers lose a common way to run their workflows when switching clients or delegating tasks.
- **HIGH**: Operators cannot establish workflow progress across agents from Subfleet's session and turn status.
- **HIGH**: An agent may be allowed to delegate work that the developer did not grant to it.
- **HIGH**: An operator can mistake another agent's sessions for the requested agent's work.

## Current State

- Subfleet serves subagent delegation over MCP (`/mcp` and `subfleet mcp`) and manages heterogeneous backend lifecycles, but has no concept of a workflow catalog, workflow runs, or role-to-workflow bindings.
- Operators can follow delegated session events. A turn ending tells them about the current prompt, not the state of a multi-stage task.
- The same policy label currently serves two different purposes: selecting an agent's permissions and filtering an operator's view of sessions.

## Desired State

Developers can carry the same staged task across clients and delegate it without a separate workflow setup for each backend. They can tell which agents and workflows a named agent may start, whether it works directly or by delegation, and distinguish those choices from the workflow that starts automatically. Operators can follow the intended work independently of agents' permissions.

## Problem Boundary

**In scope of this problem:**
- Managing one workflow catalog and running structured workflows identically in any MCP-capable host agent (discovery, activation, validated stage transitions, parallel run isolation, and continuity across context compaction and CLI restart).
- Automatically starting and running workflow-driven Subfleet subagent roles identically across all Subfleet backends without CLI-specific startup or tool-interception hooks.
- Following active and recent workflow runs across host and delegated work, including stage changes and exits.
- Understanding and controlling each agent's own permissions for direct and nested delegation, with or without a workflow catalog.
- Inspecting the work of a particular agent without using that agent's permissions to determine the operator's view.

**Outside this problem:**
- CLI-specific flexibility that depends on native host integration or CLI lifecycle hooks: per-stage `model` and `thinking` switching, nested and stage-/transition-bound workflows, dynamic runtime workflow creation and stage editing, host-executed stage triggers, reminders triggered by local host tool-call counts, automatic unsolicited checkpoint injection on compaction without an agent tool call, conversation-tree rewind, and host guard hooks (such as file-read guards, interactive-question denial, or forced skill reloads).
- Distribution and loading of agent skills (`SKILL.md`), which host CLIs handle independently.

## Assumptions

None. The observations concern Subfleet, regardless of the native workflow features of individual clients.

## Open Questions

No open questions.
