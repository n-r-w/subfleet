# Problem statement

## Key definitions

See [the glossary](../../../terms.md) for host agent, orchestrator, subagent, session, and daemon.

## Context

A local developer wants to delegate coding tasks from a host agent and inspect them from a terminal.

## Observed problem

- PRM.01: A host agent cannot delegate work through Subfleet. An orchestrator needs a session to ask a subagent a question, follow up on its response, or pick up the result after reconnecting. The developer cannot start the daemon to accept that first connection.
- PRM.02: A developer cannot inspect delegated work through Subfleet. When looking for the progress of a task in the current project, the developer has no monitor to open, whether the task is still running or has already finished.

## Affected audience

Local developers and their host agents on Linux and macOS.

## Evidence

At revision `6c8e849`, `git ls-files '*.go'` returned no paths. The project build command, `task build`, stopped at `go build -o bin/subfleet ./cmd/subfleet` because `cmd/subfleet` did not exist.

## Impact

Neither the developer nor the host agent can use Subfleet for a session.

## Baseline state

At the revision above, the repository described the runtime but did not produce an executable.

## Desired state

A developer can use Subfleet for a delegation from its first prompt through inspection of its result, including after a daemon restart.

## Problem boundary

The problem concerns work started through Subfleet. Importing sessions or migrating pre-existing state is outside scope.

## Assumptions

None.

## Open questions

None about the observed problem.
