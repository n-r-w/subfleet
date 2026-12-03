# Problem statement

## Key definitions

See [the glossary](../../../terms.md) for host agent, orchestrator, subagent, session, and daemon.

## Context

The developer already runs the TypeScript edition locally. This problem concerns someone choosing the Go edition, not an outage in the existing installation.

## Observed problem

- PRM.01: A host agent cannot delegate work through the Go edition. An orchestrator needs a session to ask a subagent a question, follow up on its response, or pick up the result after reconnecting. The developer cannot start the Go daemon to accept that first connection.
- PRM.02: A developer cannot inspect delegated work through the Go edition. When looking for the progress of a task in the current project, the developer has no Go monitor to open, whether the task is still running or has already finished.

## Affected audience

Local developers and their host agents on Linux and macOS.

## Evidence

At revision `6c8e849`, `git ls-files '*.go'` returned no paths. The project build command, `task build`, stopped at `go build -o bin/subfleet ./cmd/subfleet` because `cmd/subfleet` did not exist.

## Impact

High for use of the Go edition: neither the developer nor the host agent can use it for an actual session. This does not imply any loss of TypeScript session data.

## Current state

The Go repository describes the runtime, but does not produce an executable. The TypeScript daemon remains separate and in use.

## Desired state

A developer can use the Go edition for a delegation from its first prompt through inspection of its result, including after a daemon restart.

## Problem boundary

The problem concerns work started through the Go edition. Viewing or migrating sessions created by the TypeScript daemon is outside this boundary.

## Assumptions

None about defects in the running TypeScript daemon.

## Open questions

None about the observed problem.
