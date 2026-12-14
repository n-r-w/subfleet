# Problem Statement

## Key definitions and abbreviations

MCP is the Model Context Protocol. See the [Subfleet glossary](../../../terms.md) for the distinction between an external orchestrator, an owner of delegated conversations and a subagent. See [workflow terms](terms.md) for standalone and delegated runs.

## Context

A developer switches between coding clients and also uses the same CLI on both sides of a delegation. The owner wants to maintain one set of launchable roles and one workflow catalog, including workflows intended only for particular subagents.

## Observed Problem

- PRM.01: A developer cannot reuse one client setup when delegating to the same CLI.
  - PRB.01: At connection time, one shared MCP registration selects only one mode. For example, `agy` delegating to `agy` through ACP or tmux, `pi` to `pi` and `codex` to `codex` need different registrations for the two processes. Separating client settings duplicates configuration and is not an option in the reported interactive Antigravity setup.
  - PRB.02: When the developer changes clients, the configuration mixes entries describing external clients with roles that Subfleet can launch. The developer has to reconcile permissions for each name, even for a workflow-only installation. The operator's agent list also includes entries that cannot accept tasks.
- PRM.02: A delegated agent can lose access to its work during a conversation.
  - PRB.03: At tool invocation, the model has to reproduce a session credential from task text. Omitting it after compaction, confusing it with the conversation owner's token or using a sibling's value prevents reliable access to the intended session. This affects both delegation and workflow operations, even when the CLI still has the original session context.
  - PRB.04: At workflow discovery, a delegated registration shared across roles offers no prompt previews. A client cannot show the workflows permitted for the specific subagent using that registration.
- PRM.03: A developer who starts a standalone run in one client cannot reliably continue it in another. Lookup and access depend on the configured client name. Even a known run ID does not let a differently named client continue the same task.
- PRM.04: An operator cannot select all top-level work as one group across clients. Session, run and history filters match individual initiating names. For example, in a project with several worktrees the operator must distinguish every external name from the subagents that started nested work.
- PRM.05: The operator cannot always recover the original diagnostic or recorded tool data. A token-shaped value is replaced in a log message or a workflow error, and an argument named `orchestrator_token` disappears from recorded tool calls. The operator cannot tell exactly what the backend received or reported, even on a personal installation.
- PRM.06: The operator has to leave the terminal monitor to diagnose failures that do not appear in the selected session's journal.
  - PRB.05: If a session write fails, the monitor can show an error status without the cause. The failed write did not add an event to the journal.
  - PRB.06: When a workflow operation fails, the monitor can still show the last committed stage but does not show why the operation failed. A standalone run has no session journal to consult.

## Affected Audience

Developers who delegate coding tasks, the agents that perform them and local operators who configure and monitor Subfleet.

## Evidence

The baseline is `8bc002f`. Source paths below refer to that revision.

- [Bridge command](../../../../cmd/subfleet/mcp.go) and [daemon admission](../../../../internal/controller/mcp/service.go): the command takes a registration URL and the daemon selects one mode at initialization. The same choice applies when reconnecting.
- [Catalog loader](../../../../internal/config/catalog.go) and [Operator API](../../../../api/operator/main.tsp): each entry declares whether it can connect, accept work or do both. The operator sees all entries.
- [Session worker](../../../../internal/usecase/session/worker.go), [workflow guidance](../../../../internal/usecase/workflow/read.go) and [session lookup](../../../../internal/repository/session/orchestrator.go): ordinary tasks carry the session credential, and delegated calls rely on the model returning it. [Prompt discovery](../../../../internal/controller/mcp/prompts.go) uses the registration rather than the executing session.
- [Workflow reads](../../../../internal/repository/workflow/read.go) and [operator filters](../../../../internal/repository/sqlite/visibility.go): standalone access depends on a name, and operator selection matches the recorded initiator.
- [Operator logging](../../../../internal/app/logging.go), [session observations](../../../../internal/usecase/session/turn_update.go) and [workflow errors](../../../../internal/usecase/workflow/errors.go): the baseline rewrites matching strings and drops selected tool arguments before the operator can inspect them.
- The [session listing](../../../../internal/usecase/operator/service.go) carries live write failures separately from recorded events. The [watch client](../../../../internal/controller/watch/client.go) reads session and run lists and session history, but does not request [workflow errors](../../../../internal/controller/http/workflow_errors.go). The [journal view](../../../../internal/controller/watch/history_view.go) does not show the live write failure.

## Impact

- HIGH: A developer cannot use one registration for both roles or continue a standalone task under a different client name.
- HIGH: A delegated agent can fail to continue a task despite an intact backend conversation.
- HIGH: An operator comparing a recorded tool call with a failure can lose the original argument or the exact cause.
- HIGH: An operator relying on the monitor can miss a failed write or a refused workflow update and has to look for the cause in a separate log or API response.
- MEDIUM: Developers maintain extra client settings and operators have to combine separate views of top-level work.

## Current State

Subfleet already stores conversations and workflow progress independently of the MCP connection. It distinguishes owners of child conversations and runs, and retains accepted work across restarts. The connection choice and model-supplied credential determine which of those records an agent can use.

## Desired State

A developer can switch clients and delegate to the same CLI without duplicating its settings. Each subagent sees its own permitted work without copying a session credential. Operators can distinguish top-level work from nested delegation across the project and inspect session write failures and workflow errors directly in the terminal monitor. An agent knows what happened and what it can do next without needing to understand the service.

## Problem Boundary

This covers trusted local MCP clients, with or without a workflow catalog, including startup, follow-ups, native resume, reconnect, configuration changes and worktree monitoring. It does not cover isolation against malicious local processes, remote users, or adding MCP support to a client that lacks it.

## Assumptions

The practical examples describe installations where the CLI reuses an MCP registration. They do not imply that every CLI forwards every environment variable to its MCP servers.

## Open Questions

None about the observed problem.
