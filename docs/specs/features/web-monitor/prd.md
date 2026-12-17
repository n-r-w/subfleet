# Idea: Web Page for Monitoring All Subagent Sessions

## Definitions

All domain terms follow [docs/terms.md](../../../terms.md) and [terms.md](terms.md).

## Context and Problem

See [problem.md](problem.md) (`PRM.01`, `PRB.01` through `PRB.04`).

## Goal

Give Subfleet operators a single browser-accessible monitoring page that lists every project managed by the daemon, shows all active and historical subagent sessions for the selected project in near real time, renders readable and copyable session transcripts, supports triggering daemon configuration reload, and works in both local-only (default) and unauthenticated local-network modes without exposing agent protocol or hook interfaces to the LAN.

## Affected Scenarios

- Supervising concurrent subagent sessions across multiple repositories by switching between projects in one browser tab while seeing active/error status indicators across all projects.
- Inspecting older historical sessions of a project and reading or copying long formatted transcripts, tool calls, and failure diagnostics.
- Reloading daemon configuration after editing the configuration file and verifying the reload result directly from the monitoring view.
- Monitoring live subagent progress and triggering configuration reload from a secondary device (such as a laptop or tablet) on the same local network without authentication, while keeping local-only access as the safe default.
- Continuing uninterrupted use of `sfw`, MCP orchestration, and client lifecycle hooks alongside the monitoring page.

## Scope and Non-Scope

**In scope:**
- Browser-accessible list of all projects managed by the daemon, with per-project activity and error/fault indicators.
- Session list scoped strictly to the currently selected project, covering all active and historical sessions of that project (across all orchestrators and subagents working in it), with filtering and search.
- Session detail view and full chronological transcript rendering (including prompts, formatted Markdown outputs, thinking, diagnostics, tool calls/results, nested delegation events, lifecycle/failure events, storage-fault notices, and workflow events recorded inside that session).
- Near-real-time updates for the project list, the selected project's session list, and the selected session's transcript, with auto-follow and disconnect/reconnect recovery.
- Daemon configuration reload action with progress and outcome feedback.
- Configurable access modes: enabled by default in local-only mode, with explicit configuration opt-in for unauthenticated local-network (LAN) mode, while keeping MCP endpoints and client hooks local-only.

**Out of scope:**
- Combined cross-project session list showing sessions from multiple projects simultaneously (sessions are always displayed only for the selected project).
- Dedicated monitoring views for standalone workflow runs or daemon-wide workflow error logs.
- Session mutating actions other than configuration reload (no starting, sending prompts, steering, stopping, suspending, or deleting sessions).
- Exposing MCP protocol endpoints or orchestrator client lifecycle hooks to non-loopback network peers.
- User authentication, role-based access control, TLS/internet exposure, or multi-tenant isolation.
- Removing or replacing the existing terminal monitor (`sfw`).

## Requirements

### Functional Requirements

- [X] FRQ.01: **Project list and per-project session visibility.** The monitoring page displays a list of all projects that have sessions known to the daemon across all orchestrators and subagents, with an instant quick filter by project name or path, showing each project's identity/path and live status summary (at minimum: active session count, total session count, and errored/storage-faulted indicators when present), ordered by default with projects that have active sessions first and most recently active projects at the top. Selecting a project displays all active and historical sessions belonging to that selected project, without dropping older inactive sessions due to a 24-hour or 20-session cutoff. Sessions are shown only for the selected project; when opened without a preselected project, the page automatically selects the first project in the list (or displays an empty state if no projects exist).
- [X] FRQ.02: **Selected-project summary and hierarchical session list.** For the selected project, the monitoring page displays summary counts (at minimum: total, active, errored, and storage-faulted sessions) and groups sessions hierarchically by root orchestrator with collapsible nested subagent trees (parent -> child sessions). Each session row shows its session identifier, subagent role, initiator, working directory, lifecycle status, outcome (when finished), description, storage-fault indicator (when present), and latest activity timestamp. By default, active orchestrator groups and sessions appear ahead of inactive ones, ordered by most recent activity first.
- [X] FRQ.03: **Interactive filtering and search within the selected project.** Within the selected project's session list, the operator can filter sessions by lifecycle status and subagent role, search sessions by text across key session metadata (identifier, description, subagent role, initiator, working directory), and clear active filters to return to all sessions of the selected project. When filters match nested child sessions, their ancestor chain remains visible as muted context rows so tree hierarchy stays intact.
- [X] FRQ.04: **Compact session detail header and chronological transcript.** Selecting a session displays a compact metadata header (identifier, subagent role, lifecycle status, outcome, creation and latest-change timestamps, description, initiator, orchestrator, clickable parent session when nested, backend and driver, model and thinking settings when present, working directory, failure details, and prominent storage-fault notice when present) together with its complete chronological transcript covering prompts, formatted Markdown outputs, thinking output, diagnostics, tool calls and tool results, nested subagent delegation events, lifecycle/failure events, and workflow events recorded inside that session.
- [X] FRQ.05: **Default-collapsed transcript entries, folding, and unobstructed copying.** Transcript entries with details (prompts, answers, thinking blocks, and tool calls/results) render collapsed by default with a concise summary/preview line, can be expanded and collapsed individually (plus an expand-all/collapse-all toggle), and allow the operator to select and copy any expanded text or code block using standard browser selection without toggling input modes. Entries without additional body details (such as plain session start/suspend markers) render as compact non-expandable static timeline rows without empty detail panels or redundant internal event-kind pills.
- [X] FRQ.06: **Near-real-time updates, auto-follow, and scroll navigation.** The project list (new projects and per-project active/error/fault counts), the selected project's session list (new sessions, status/outcome transitions, storage faults), and the currently viewed session's transcript update automatically without manual page refresh. While viewing a session transcript, the view automatically follows newly arriving entries when positioned at the latest output, pauses auto-follow when the operator scrolls up to read earlier history, and provides clear controls to jump to the top of the transcript or back to the live tail.
- [X] FRQ.07: **Daemon configuration reload.** The monitoring page provides a control to trigger a daemon configuration reload. While a reload is in progress, the control shows pending feedback and prevents duplicate triggers; once finished, it displays whether the reload succeeded (including any non-fatal warning message) or failed (with the failure reason), without disrupting active sessions or navigating away from the current view.
- [X] FRQ.08: **Configurable local-only (default) and LAN access modes.** The monitoring page is enabled by default in **local-only mode** (reachable only from the host machine) whenever the daemon starts, and can be switched via configuration to **local-network (LAN) mode** (reachable from both the host machine and other devices on the local network without authentication). On startup, the daemon reports the monitoring address and active mode so the operator knows where to open it.
- [X] FRQ.09: **Direct project/session URL and unavailable-item handling.** The browser URL reflects the selected project and (when chosen) selected session so refreshing or opening a direct link restores that view; if a referenced project or session does not exist, the page shows a clear unavailable/not-found message while keeping the project list usable.
- [X] FRQ.10: **Connection loss and recovery feedback.** If the daemon becomes temporarily unreachable (such as during a restart), the monitoring page displays a visible disconnected/reconnecting indicator and automatically resumes live updates once connectivity returns.

### Non-Functional Requirements

- [X] NRQ.01: **Strict LAN isolation of agent and hook interfaces.** Enabling local-network (LAN) mode for the monitoring page must never expose MCP protocol endpoints or orchestrator client lifecycle hooks to non-loopback network peers.
- [X] NRQ.02: **Omission of internal `orchestrator_token` fields in rendered tool arguments.** Recorded `orchestrator_token` fields inside structured tool call arguments are omitted before display on the monitoring page so opaque internal tokens do not clutter tool cards (matching `sfw`).
- [X] NRQ.03: **Zero external runtime dependencies.** The monitoring page must render and operate fully offline and on an isolated local network without loading scripts, stylesheets, fonts, or other assets from public external hosts.
- [X] NRQ.04: **Responsive layout across devices.** The monitoring page must remain readable and operable across desktop viewports and smaller screens (such as laptops or tablets on the local network), keeping project switching, session list access, transcript reading, and configuration reload usable without broken layouts.
- [X] NRQ.05: **Usable performance with large session history.** All sessions of the selected project remain accessible while keeping page rendering and filtering responsive as durable history grows (for example, loading older sessions incrementally or via pagination rather than rendering an unbounded DOM at once).
- [X] NRQ.06: **Compatibility with existing local workflows.** Existing daemon features (`sfw` terminal monitor, MCP bridge, orchestrator client hooks, and local Operator API consumers) must continue operating with unchanged behavior in both local-only and LAN monitoring modes.

## Justification of Requirements

| Requirement | Closes / Supports | Rationale |
|---|---|---|
| FRQ.01, FRQ.02, FRQ.03 | PRB.01 | Replaces the launch-directory lock and 24h/20-session cutoff of `sfw` with an interactive list of all projects (with live status badges) and complete, filterable per-project session history. |
| FRQ.04, FRQ.05, FRQ.09 | PRB.02 | Replaces raw JSON/terminal friction with readable Markdown/structured transcripts, default-collapsed entries with per-entry folding, native browser copying, and direct project/session links. |
| FRQ.06, FRQ.10 | PRB.01, PRB.02 | Keeps project indicators, session statuses, and active transcripts live in an always-open browser tab and recovers cleanly across daemon restarts. |
| FRQ.07 | PRB.03 | Enables triggering and verifying daemon configuration reload directly from the monitoring page (locally or from LAN). |
| FRQ.08 | PRB.04 | Enables local-only monitoring out of the box and unauthenticated LAN access via configuration. |
| NRQ.01 | Problem Boundary / PRB.04 | Guarantees that LAN monitoring never opens MCP agent endpoints or client hooks to the network. |
| NRQ.02 | PRB.02 | Avoids displaying opaque internal `orchestrator_token` strings that add visual noise with no monitoring value, consistent with `sfw`. |
| NRQ.03, NRQ.04 | PRB.02, PRB.04 | Ensures reliable operation on secondary LAN devices and offline environments. |
| NRQ.05 | PRB.01, PRB.02 | Prevents unbounded durable history from degrading browser responsiveness while keeping all sessions reachable. |
| NRQ.06 | ASM.02 | Preserves existing `sfw`, MCP, and hook workflows. |

**Omitted or changed items from initial inputs:**
- Dedicated views for standalone workflow runs and daemon-wide workflow errors were omitted per the approved Problem Statement boundary (only workflow events recorded within an individual session's transcript are included in `FRQ.04`).
- Mutating session controls other than configuration reload (such as stopping sessions) were omitted per the approved Problem Statement boundary.
- A combined flat cross-project session list was replaced with a project list where sessions are displayed only for the selected project, keeping multi-project navigation focused while still surfacing active/error status across all projects in the project list.

## Critical Scenarios

All approved requirements (`FRQ.01`-`FRQ.10`, `NRQ.01`-`NRQ.06`) are verified by the end-to-end scenarios below; no requirement is left without a scenario.

- SCN.01: **Multi-project navigation, strict per-project session isolation, Git/child-session grouping, and full history (`FRQ.01`, `FRQ.02`, `NRQ.05`).**
  - *Actor:* Operator in a browser.
  - *Precondition:* The daemon has sessions across three projects: Project A (Git repository with 1 `running` session in the main worktree, 1 `idle` nested delegated child session launched from an orchestrator in Project A, and 35 `idle` sessions older than 48 hours), Project B (non-Git directory with 1 `error` session and 1 session carrying a live storage fault), and Project C (Git repository with 2 `idle` sessions).
  - *Trigger:* Operator opens the monitoring page with no project selected, inspects the project list, navigates through older sessions in Project A, and then selects Project B.
  - *Expected behavior:* The project list displays all three projects with identity/path and per-project summary indicators (Project A ordered ahead of inactive-only projects; Project B highlights error and storage-fault indicators). On initial load, Project A is auto-selected and **only** Project A's sessions are shown (no Project B or C sessions mixed in). Project A's summary shows total/active/errored/storage-faulted counts; active sessions appear before inactive ones ordered by most recent activity; each row shows ID, subagent role, initiator, working directory, status, outcome (when finished), description, and latest activity timestamp. Both the nested delegated child session and the >48-hour-old sessions beyond 20 items are reachable (with incremental loading/pagination keeping the UI responsive). Selecting Project B replaces the session list strictly with Project B's sessions, showing its `error` and storage-fault indicators.

- SCN.02: **Empty daemon state and first-session arrival (`FRQ.01`, `FRQ.06`).**
  - *Actor:* Operator in a browser.
  - *Precondition:* Daemon started with zero durable sessions.
  - *Trigger:* Operator opens the monitoring page; afterwards, a first subagent session starts in a project.
  - *Expected behavior:* The page renders cleanly with a clear empty state explaining that no projects or sessions exist yet, and automatically displays the new project and session once it starts without manual reload.

- SCN.03: **Interactive filtering and text search within the selected project (`FRQ.03`).**
  - *Actor:* Operator viewing Project A, which contains sessions across multiple subagent roles (for example, `coder`, `investigator`) and statuses (`running`, `idle`, `error`, `suspended`).
  - *Trigger:* Operator filters by status `error`, adds a subagent role filter, enters a text query matching a session ID or description/working-directory substring, enters a query matching zero sessions, and then resets filters.
  - *Expected behavior:* Each filter and text query narrows only the selected project's session list (never pulling in sessions from other projects). An unmatched query displays a clear "no matching sessions" message while keeping filter controls usable. Clearing filters restores the complete session list for Project A.

- SCN.04: **Session detail metadata, full transcript rendering, default-collapsed entries, copying, and `orchestrator_token` omission (`FRQ.04`, `FRQ.05`, `NRQ.02`).**
  - *Actor:* Operator viewing a session whose transcript includes prompts, Markdown answers with fenced code blocks, thinking blocks, diagnostic events, tool calls (some containing `orchestrator_token` in structured arguments) and tool results (normal and error), nested subagent delegation events, lifecycle/failure events, a live storage fault, and recorded workflow events.
  - *Trigger:* Operator opens the session, observes initial transcript state, expands individual prompt/answer/thinking/tool entries (and tests expand-all/collapse-all), and selects and copies a code block from an expanded Markdown answer using standard browser selection.
  - *Expected behavior:* The detail header displays full session metadata (ID, subagent role, initiator, orchestrator, backend, driver, model/thinking when set, working directory, status, outcome, failure summary, timestamps) plus a prominent storage-fault notice. All transcript event categories render chronologically in readable form with prompts, answers, thinking blocks, and tool calls/results collapsed by default showing a concise preview line; `orchestrator_token` fields are omitted from displayed structured tool arguments. Expanding individual entries or using expand-all reveals formatted Markdown/code blocks and full details cleanly, and native browser text selection/copying works without toggling input modes.

- SCN.05: **Near-real-time updates across projects/sessions/transcript and auto-follow pause/resume (`FRQ.06`).**
  - *Actor:* Operator viewing a `running` session in Project A while scrolled to the bottom of its transcript.
  - *Trigger:* (1) New transcript events arrive for the viewed session while the operator stays at the bottom; (2) the operator scrolls up to read earlier entries while more events arrive, then activates the jump-to-live-tail control; (3) the session finishes (`idle`/`completed`) while a new session in Project B starts and fails (`error`).
  - *Expected behavior:* While at the bottom, newly arriving transcript entries append automatically and stay in view without page reload. After scrolling up, incoming entries continue appending without jumping the viewport away from the operator's reading position, and activating the jump-to-tail control scrolls to the latest output and re-enables auto-follow. Project A's session list updates the session's status/outcome automatically, and Project B's entry in the project list updates its active/error counts automatically without changing the selected project or reloading.

- SCN.06: **Daemon configuration reload: in-flight guard, success, warning, and failure (`FRQ.07`).**
  - *Actor:* Operator on the monitoring page (locally or from a LAN browser when LAN mode is enabled) while a subagent session is running.
  - *Trigger:* Operator edits the daemon configuration and triggers reload from the page in three cases: (1) valid config (clicking twice quickly while reload is in flight), (2) valid config producing a non-fatal reload warning, and (3) invalid config.
  - *Expected behavior:* During an in-flight reload, the UI shows pending state and blocks duplicate submissions. Valid reload shows a clear success result (plus warning text when returned) without interrupting active sessions or leaving the current project/session. Invalid config reload displays the daemon's error reason while leaving running sessions unaffected.

- SCN.07: **Default local-only mode, opt-in unauthenticated LAN mode, strict MCP/hook isolation, and existing tooling compatibility (`FRQ.08`, `NRQ.01`, `NRQ.06`).**
  - *Actor:* Operator on the daemon host machine and a second client/browser on another device in the same local network (LAN).
  - *Trigger:*
    1. Start the daemon with default configuration (local-only): open the monitoring page from the host, attempt to reach it from the LAN device, and run `sfw`, MCP bridge, and client hooks locally.
    2. Enable LAN monitoring mode in configuration and restart the daemon: verify startup output reports the monitoring address/mode; open the monitoring page without auth from both host and LAN device, browse projects/sessions/transcripts, observe live updates, and trigger config reload; attempt to call MCP protocol endpoints and orchestrator client lifecycle hook endpoints from the LAN device; run `sfw`, MCP bridge, and client hooks locally.
  - *Expected behavior:* In default local-only mode, the monitoring page is reachable from the host, unreachable/rejected from the LAN device, and local `sfw`/MCP/hooks work normally. In LAN mode, both host and LAN browsers use the monitoring page and config reload without authentication, **all LAN requests to MCP endpoints and client lifecycle hooks are rejected or unreachable**, and local `sfw`, MCP bridge, and client hooks continue operating normally.

- SCN.08: **Direct project/session URL navigation, browser reload, and nonexistent targets (`FRQ.09`).**
  - *Actor:* Operator in a browser.
  - *Trigger:* (1) Select Project A and session `sf-12`, reload the page, and open the same URL in a new tab; (2) open URLs pointing to a nonexistent session ID (for example `sf-999999`) or a nonexistent project identifier.
  - *Expected behavior:* Reloading or opening the copied URL restores Project A and session `sf-12` directly. Nonexistent project or session URLs display a clear not-found/unavailable message without crashing while keeping the project list and navigation usable.

- SCN.09: **Daemon disconnect/restart and automatic live recovery (`FRQ.10`).**
  - *Actor:* Operator viewing a project and session transcript in a browser.
  - *Trigger:* Stop the daemon for several seconds, then restart it and generate new session activity.
  - *Expected behavior:* After connection loss, the page visibly indicates a disconnected/reconnecting state while keeping already rendered content readable. Once the daemon returns, the page automatically clears the disconnected indicator and resumes live project, session-list, and transcript updates without manual refresh.

- SCN.10: **Zero external network dependencies and responsive layout across viewports (`NRQ.03`, `NRQ.04`).**
  - *Actor:* Operator using the monitoring page on a desktop browser (e.g., 1440x900) and on a tablet/narrow viewport (e.g., 768x1024 and 390x844) with all external internet access blocked.
  - *Trigger:* Load the page, switch projects, filter sessions, read a transcript with code blocks, and trigger config reload.
  - *Expected behavior:* Zero requests go to external internet hosts; all scripts, styles, and assets load from the daemon itself. Across both desktop and narrow viewports, project switching, session list, transcript reading, and config reload remain accessible and readable without overlapping controls or broken page-level horizontal overflow.

## Open Questions

No open questions.

## Technical Supplement

No technical supplement items recorded at the requirements stage.

## References

- [problem.md](problem.md)
- [terms.md](terms.md)
- [mockup.html](mockup.html) - Conceptual, technology-agnostic UI layout mockup illustrating information hierarchy, 3-column desktop / stacked narrow layout, and default-collapsed transcript entries (illustrative reference only, not a literal visual or markup specification).
- [docs/terms.md](../../../terms.md)
- [docs/operation.md](../../../operation.md)
- [docs/arch.md](../../../arch.md)
