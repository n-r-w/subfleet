# Problem Statement

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `operator`, `orchestrator`, `external orchestrator`, `initiator`, `executor`, `subagent`, `session`, `turn`, `watch`), see [docs/terms.md](../../../terms.md). For feature-specific terms (`terminal monitor (sfw)`, `fleet-wide view`, `transcript`, `storage fault`, `configuration reload`), see [terms.md](terms.md).

## Context

Subfleet runs as a local daemon that manages heterogeneous CLI coding subagents across multiple orchestrators and repositories on a developer's machine. Operators currently inspect running and completed work either through the read-only terminal monitor (`sfw`) or by manually querying the daemon's local HTTP interface and reading raw machine-readable output. When supervising multiple orchestrators and subagents concurrently across different directories, or when checking progress from another device on the same local network, operators lack a single browser-accessible monitoring surface for all subagent sessions.

## Observed Problem

- PRM.01: Operators supervising concurrent subagent work have no browser-accessible, fleet-wide monitoring page for all subagent sessions managed by the daemon, forcing them to rely on workspace-restricted terminal windows or manual machine-readable HTTP requests and preventing convenient monitoring and configuration reload from both the local machine and other devices on the local network.
  - PRB.01: No single fleet-wide overview across workspaces, orchestrators, and older sessions. Scenario: An operator runs subagent tasks across multiple repositories or directories (or inspects overall daemon activity from outside a project folder) and looks for one live list of every active and past session across all subagents. Step where it breaks: Launching the terminal monitor (`sfw`) automatically scopes visibility to the current working directory or Git repository and drops inactive sessions beyond the 20 most recent within the last 24 hours; it provides no interactive control to switch to all workspaces, filter by subagent, status, or project, or search sessions. Seeing all sessions requires manually querying the daemon's HTTP interface and reading raw JSON. Examples: An operator running orchestrators in two repositories sees only one repository in `sfw` and misses a failed subagent in the other; an operator checking a session completed two days earlier cannot see it in `sfw` at all.
  - PRB.02: High friction when reading long transcripts, copying output, and tracking parallel sessions in a terminal-only interface. Scenario: Multiple subagents run in parallel and produce long Markdown answers, tool invocations, nested delegation updates, workflow events, and failure diagnostics; the operator wants to keep a persistent browser tab open alongside their editor to scan sessions, follow live output, read full transcripts, spot storage faults, and copy text cleanly. Step where it breaks: The daemon serves no web monitoring page, so opening it in a browser yields no human-readable UI. Inside `sfw`, smaller terminal windows force stacked panes and truncated list items, multi-line entries fold behind a single global toggle, mouse scrolling conflicts with native terminal text selection until mouse capture is toggled off, and there is no text search. Examples: Copying a multi-line diagnostic or code snippet from a subagent response requires toggling mouse mode in `sfw` or fetching raw event streams over HTTP; keeping several terminal panes open competes with the editor workspace.
  - PRB.03: No convenient way to reload daemon configuration from the monitoring surface. Scenario: While supervising subagents after updating Subfleet's configuration, the operator wants to trigger a configuration reload and immediately verify whether it succeeded or returned a warning/error without leaving the monitoring view. Step where it breaks: `sfw` is strictly read-only and exposes no configuration reload control, and no web UI exists, so the operator must switch to a terminal and issue a manual HTTP request to the daemon (or log into the host machine first if monitoring from another device). Examples: After adding or adjusting a subagent definition in the configuration file, the operator has to run a manual HTTP command in a shell to reload the daemon rather than triggering it directly while watching sessions.
  - PRB.04: Inability to monitor subagent sessions from another device on the local network. Scenario: An operator runs Subfleet on a primary workstation or development host and wants to open the session monitoring page in a browser on another device on the same local network (such as a laptop, tablet, or secondary workstation) without setting up authentication or manual port forwarding, while still having the option to keep monitoring strictly local-only when LAN access is not desired. Step where it breaks: The daemon currently accepts connections only on the local loopback address and rejects requests addressing any non-loopback host or origin, blocking direct browser access from other devices on the local network. Examples: Opening the workstation's LAN address in a browser on a nearby tablet or laptop fails to reach the daemon at all.

## Affected Audience

- Individual developers acting as Subfleet operators while running one or more orchestrators and concurrent coding subagents, accessing the monitoring page either directly on the host machine or from other devices on a trusted local network.

## Evidence

- Verified against [docs/operation.md](../../../operation.md), [docs/arch.md](../../../arch.md), and current daemon and `sfw` behavior:
  - The daemon exposes only a raw machine-readable HTTP Operator API (JSON, NDJSON, and SSE) with no HTML monitoring page or web UI.
  - `sfw` (`subfleet watch`) is strictly read-only (no configuration reload action), locks visibility to the launch directory or Git repository, caps inactive sessions in workspace-scoped views at 20 within 24 hours, and has no interactive scope switch, filtering, or search.
  - Daemon listener startup and HTTP request admission strictly reject non-loopback bind addresses and non-loopback `Host`/`Origin` headers, preventing access from other devices on the local network.
  - [docs/arch.md](../../../arch.md) explicitly notes that the Operator HTTP API was prepared for a future Web UI, confirming no web monitoring interface exists today.

## Impact

- **MEDIUM** for day-to-day multi-session supervision: Operators lose time switching terminal windows, toggling terminal mouse capture to copy transcript text, or running manual HTTP commands to list all sessions or reload configuration.
- **HIGH** during parallel failures across workspaces or remote-screen monitoring: Failed, suspended, or storage-faulted sessions outside the currently watched directory can go unnoticed, and operators cannot view live session status from a secondary device on their local network.

## Current State

- The Subfleet daemon tracks all sessions across all orchestrators and workspaces in durable storage and exposes raw machine-readable HTTP endpoints strictly on local loopback (`127.0.0.1`), including a configuration reload endpoint.
- Human-readable monitoring exists only through the read-only terminal monitor (`sfw`), scoped to the launch directory/repository (with an optional CLI initiator filter).
- No browser-based monitoring page exists, and no local-network monitoring access mode exists.

## Desired State

An operator can open a browser page (either strictly on the local machine or, when configured for local-network access, from another device on the local network without authentication) to monitor all active and historical subagent sessions across every orchestrator, subagent, and workspace in one place, follow live progress and readable transcripts, spot failures or storage faults quickly, locate specific sessions, and reload daemon configuration directly from that page.

## Problem Boundary

Covered:
- Browser-based fleet-wide visibility into all subagent sessions (statuses, metadata, live progress, transcripts including any workflow events recorded inside a session, failures, and storage faults) across all orchestrators and workspaces.
- Triggering daemon configuration reload from the monitoring page and viewing its outcome.
- Supporting both local-only access and unauthenticated local-network (LAN) access for the monitoring page.

Not covered:
- Dedicated monitoring views for standalone workflow runs or daemon-wide workflow error logs (only workflow events recorded within an individual session's transcript belong to session monitoring).
- Session control actions beyond configuration reload (such as starting, sending input to, steering, stopping, or deleting sessions).
- Exposing agent MCP protocol endpoints or orchestrator client lifecycle hooks to the local network.
- User authentication, multi-tenant access control, or exposure to untrusted public networks / the internet.

## Assumptions

- ASM.01: When local-network access is enabled, the local network (LAN) is trusted by the operator, who accepts unauthenticated access to session monitoring data (including transcripts) and configuration reload on that network, while retaining a local-only mode when LAN visibility is not wanted.
- ASM.02: Existing terminal monitoring (`sfw`) remains useful for terminal-centric workflows and is not deprecated by this problem.

## Open Questions

No open questions.
