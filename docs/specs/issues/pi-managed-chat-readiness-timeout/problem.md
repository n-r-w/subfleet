# Problem Statement

**ISS.15 — Fixed.**

## Key definitions and abbreviations

- **Managed chat:** An interactive orchestrator conversation launched and managed by the Subfleet daemon through Web Workbench or the Operator API.
- **Pi extension readiness check:** The startup check during managed Pi launch that waits for the Subfleet Pi extension and active Subfleet tools to become available before enabling chat input.

## Context

During the first live acceptance trial of Web Workbench (`RM12`) with build `dev-0a82dc3`, a fresh state directory, and `Pi 1.10.0`, opening a new managed Pi chat failed before any message could be sent. See [acceptance-feedback.md](../../features/web-workbench/acceptance-feedback.md) (`FND.04`) for the original trial report.

## Observed Problem

- PRM.01: A newly opened managed Pi chat never becomes ready to accept the first message and fails after a 30-second startup wait.
  - PRB.01: An operator creates a new managed Pi chat in `/home/rvnikulenk/dev/nrw/ideas`. The transcript records `launch bound` at `12:27:52`, then transitions to `observation lost` and `failed` at `12:28:22` while `Send` remains disabled. The recorded diagnostic is:
    ```text
    wait for Pi extension and active Subfleet tools (check mcp.json overrides): context deadline exceeded
    ```

## Affected Audience

Operators opening managed Pi chats in Subfleet Web Workbench.

## Evidence

- Recorded in [acceptance-feedback.md](../../features/web-workbench/acceptance-feedback.md) (`FND.04`, screenshots 2 and 3): build `dev-0a82dc3`, fresh state directory, `Pi 1.10.0`, workspace `/home/rvnikulenk/dev/nrw/ideas`, 30-second elapsed time from `launch bound` (`12:27:52`) to `observation lost` / `failed` (`12:28:22`).

## Impact

HIGH. Managed Pi chats cannot accept input or start a conversation when this readiness timeout occurs, blocking Pi usage in Web Workbench.

## Current State

A newly opened managed Pi chat can hang at startup for 30 seconds after `launch bound` and then fail with `context deadline exceeded` while waiting for the Pi extension and active Subfleet tools, leaving `Send` disabled.

## Desired State

A newly opened managed Pi chat becomes ready reliably and accepts the first message without timing out while waiting for the Pi extension and active Subfleet tools.

## Problem Boundary

This issue covers managed Pi chat startup readiness in Web Workbench (`FND.04`). The surrounding UI presentation findings from the same acceptance trial (`FND.01`–`FND.03`, `FND.05`–`FND.07`) are tracked separately in [acceptance-feedback.md](../../features/web-workbench/acceptance-feedback.md).

## Assumptions

The diagnostic suggests checking `mcp.json` overrides; it does not establish that an override caused the timeout.

## Open Questions

No open questions.

- Resolution: On `dev-0a82dc3`, managed Pi launches passed `--extension builtin:mcp`, allowing the standalone `subfleet` entry in `~/.pi/agent/mcp.json` (installed by `subfleet setup pi`) to override the proof-bound `pi.registerMcpServer('subfleet', ...)` server so active managed tools never appeared. Fixed in commits `6817445`, `f19cffe`, `26fdfc5`, and `0496b1d` by isolating the `subfleet` namespace via `createMcpExtension({ loadConfig })` in `managed_extension.js`, enabling `builtin:codemode` and `builtin:tool-search`, filtering active tools using `pi.getAllTools()` namespace metadata, and capturing redacted startup diagnostics.
