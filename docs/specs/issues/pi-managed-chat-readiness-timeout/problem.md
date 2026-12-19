# Problem Statement

**ISS.15 — Open.**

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

- QST.01: Why did `Pi 1.10.0` fail to report the Subfleet extension and active Subfleet tools within the 30-second startup wait?
  - Purpose: Correlate the recorded failed launch attempt with daemon and Pi startup diagnostics to identify the root cause (for example, extension loading, MCP configuration/override, or readiness signaling) before designing a fix.
  - Goal: Ensure the fix addresses the actual startup failure mode rather than extending a timeout blindly.
  - If unanswered: Fresh managed Pi chats may remain unable to become ready or fail intermittently under the same conditions.
