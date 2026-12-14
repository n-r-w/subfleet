# Idea: One MCP Registration for Delegation and Workflows

## Definitions

See the [Subfleet glossary](../../../terms.md) and [workflow terms](terms.md). MCP stands for Model Context Protocol. A client starts a bridge for its own context. Multiple top-level chats may share one bridge; separate delegated sessions do not share a bridge process.

## Context and Problem

See the [problem statement](problem.md#observed-problem). The same CLI may start as an external orchestrator or as a subagent. A developer should not have to maintain separate client setups for these uses.

## Goal

One registration works at either level. External clients can continue each other's standalone tasks without merging their delegated conversations. Subagents can work only within their own sessions and current permissions. The operator can follow who started and who performed each task and inspect the original diagnostic data. Agents can decide what to do next without knowing how the service works.

## Affected Scenarios

- Configure a CLI once, launch another instance of it and continue after a restart.
- Discover and delegate work with and without workflows, including nested delegation and changes to permissions.
- Start, find, inspect, advance, replace or exit the intended workflow across clients and turns.
- Inspect progress, session write failures and recent workflow errors for a project across worktrees without leaving the terminal monitor.

## Scope and Non-Scope

### In Scope

The supported MCP client entry point, configuration and examples, all seven delegation tools and six workflow tools, MCP Prompts, saved sessions and runs, the Operator API and `subfleet watch` (`sfw`). The catalog format, runtime guarantees and diagnostic separation remain in force.

### Out of Scope

- Compatibility with earlier configurations, registrations, schemas or stored state. Same-version restart and reload are in scope. Use a clean state directory for a new installation; do not erase an existing one.
- Installing or editing clients' MCP registrations, remote access, user authentication or protection against a local process deliberately supplying another context.
- Inferring a missing session ID from a role, directory, process tree or chat. A client that discards the ID or shares one bridge across different delegated sessions does not meet the client prerequisite.
- New workflow syntax, nested workflows, per-stage model changes, host hooks, automatic context restoration without a tool call, or verification that the agent actually performed the work it reports.

## Requirements

Each origin identifies a problem or part of a problem in the [problem statement](problem.md#observed-problem).

### Functional Requirements

- [X] FRQ.01: A configured `workflows_dir` enables the six workflow tools and permitted prompts, even if the directory is empty. Omitting it disables workflow operations, including retries, but preserves saved runs, operator inspection and ordinary delegation. A valid reload takes effect without waiting for sessions or runs. Each request uses one configuration; a rejected reload changes nothing.
  - Validate the whole candidate on startup and reload. Workflow IDs come from filenames. Keep YAML descriptions, optional shared instructions, stage goals and instructions, one-time expansion of readable relative `{{path}}` references, and rejection of unsupported fields. Require unique stage IDs, exactly one initial stage, an acyclic `advance` graph reaching every stage, no advances from final stages and at least one from every other stage. Every `rework` targets a strict advance ancestor. Every rework and each branch of a multi-way advance requires grounds.
  - Origin: PRB.02, PRB.04, PRM.03.
  - Goal: Keep the catalog portable without losing work during configuration changes.

- [X] FRQ.02: With workflows enabled, `workflow_list`, `prompts/list` and `prompts/get` expose only workflows the current caller may start. A preview never starts a run. External clients share the top-level selection. Each accepted delegated session uses its executor's current selection, independent of its parent and its ability to delegate. New starts and replacements respect current grants; revocation does not remove access to saved runs.
  - Origin: PRB.02, PRB.04.
  - Goal: Show the same permitted choices in tools and prompt menus.

- [X] FRQ.03: `workflow_activate` creates independent standalone runs, even in one directory and chat, but at most one active run per delegated session. Activation returns the run ID, revision, shared guidance when present, stage and transition map, full initial guidance and eligible moves. A delegated start uses the session's workspace. Replacement requires an identified active run, its current revision and a different permitted workflow. It closes only that run and preserves its workspace, ownership and initiator in the successor.
  - A fresh manual start requires a nonblank `start_key` and, at the top level, an accessible absolute `cwd`. All external clients share one key namespace. Each delegated session has its own. An exact retry returns the original run ID and current state, even after closure, revocation or directory removal while workflows are enabled. Reusing the key for another workflow or another literal standalone path conflicts. Matching concurrent starts converge on one run.
  - Origin: PRB.03, PRM.03.
  - Goal: Keep simultaneous tasks independent and make retries safe across clients.

- [X] FRQ.04: Within an active workflow run, an agent can request a transition to a target stage (providing a non-empty completion basis and, when required by the transition's grounds, a valid ground identifier) or explicitly exit the run at any stage (providing a non-empty reason). The system permits an `advance` transition only when defined from the active stage in the workflow graph, permits a declared outgoing `rework` transition only to an earlier stage on the active run's current route (rewinding the recorded route to that target stage), validates grounds (required when multiple grounds exist, auto-selected when one ground exists, rejected when none exist), persists the updated state atomically, and returns the entered stage's goal, guidelines (always delivered in full on first visit to a stage and retrievable in full on demand on revisits), available outgoing transitions, and exit guidance when entering a final stage (which remains active with its route-dependent `rework` transitions until explicit exit or replacement). When required arguments are absent or have the wrong type, the agent receives argument guidance without changing any run. When a well-formed transition or exit request for an accessible active run is refused, the system keeps run state unchanged and returns the refusal reason alongside the run's actual active stage, stage goal, and currently available transitions.
  - Origin: PRB.03, PRM.03.
  - Goal: Preserve graph-validated progression and recovery across clients.

- [X] FRQ.05: Any external client can find unfinished standalone runs by exact physical directory with `workflow_find` and continue one by explicit `run_id`. `workflow_inspect`, `workflow_transition`, `workflow_exit` and replacement select a run by ID, never by the latest chat or directory. A delegated session can find only its own active run and access only its own runs. An ID, directory, role or parent relationship alone grants no access to another scope.
  - Saved runs retain their expanded definition, route, visits and progress through changes to the catalog, compaction, reconnect and restart. Inspection returns full current instructions for active runs and the recorded outcome for closed runs. Only one competing change at a given revision may succeed; stale changes do not overwrite progress or create extra successors.
  - Origin: PRB.03, PRM.03.
  - Goal: Resume the intended task across clients without exposing delegated work.

- [X] FRQ.06: Only a new session with an explicit, permitted `initial_workflow` starts with an assignment. The first ordinary task includes its activation result from the launch selection. With workflows enabled, ordinary follow-ups and successful native resumes identify the current active run for inspection. With workflows disabled, follow-ups continue without workflow guidance. A lookup failure while enabled does not submit incomplete input or destroy the conversation. Preserve native commands and original task history. Turn completion, stop after acceptance and resume do not reset runs.
  - Origin: PRB.01, PRB.03.
  - Goal: Keep workflow context across turns without asking the model to carry session credentials.

- [X] FRQ.07: The Operator API and `sfw` show active and recent standalone and delegated runs, workflow, stage, status, timestamps, workspace and linked session when present. `w` opens and closes workflow details without losing the selected session or history. Session, run, history and related error views retain project and `git_common_dir` filtering, including linked worktrees, independently of delegation grants.
  - Origin: PRM.04.
  - Goal: Follow progress without relying on the client's UI.

- [X] FRQ.08: `agents` contains only launchable subagent definitions, each with a known backend and nonblank description. Reject the old agent classification field; backend types and backend-specific profiles remain valid. The optional `orchestrator` section controls top-level `agents` and `workflows` independently. Each omitted top-level field permits all configured targets in its category. Each omitted subagent grant permits none. In both places `[]` permits none, a list permits only the named targets and `'*'` permits all, including later additions. Grants do not enable a missing catalog.
  - Unknown named targets and unknown or unpermitted initial selections invalidate startup or the entire reload. Removing the catalog requires removing named workflow references and initial selections in the same candidate. A workflow-only configuration needs no client or subagent entry.
  - Origin: PRB.02, PRB.04.
  - Goal: Define launchable roles once and keep top-level visibility independent of their permissions.

- [X] FRQ.09: Only an absent `SUBFLEET_SESSION_ID` selects the external orchestrator at depth zero. If the variable is present but empty, the bridge refuses to connect. A nonempty value identifies exactly one global session. On a new connection from the bridge, the daemon treats an absent session header as top-level access and rejects a present but empty header. Only the daemon's saved session determines executor, parent, depth, workspace and first acceptance. Neither caller nor depth environment hints confer rights. Invalid, unknown or failed session identities never select the top level. An established connection cannot switch identities or drop its delegated context.
  - A client may initialize MCP during startup. Until durable first acceptance, attempts to act or obtain delegated previews receive retry guidance without granting access. After acceptance the same bridge can act. A failed reservation leaves no partial assignment. If the first acceptance cannot be saved, the running daemon denies access rather than treating the failure as pending. Failure, stop or interruption before acceptance bars delegated use and resume and closes any reserved run, including through recovery. The parent can still inspect a recorded failure. A backend conversation ID alone is insufficient. After acceptance, losing the ability to resume a native conversation does not transfer or revoke ownership.
  - Origin: PRB.01, PRB.03, PRB.04.
  - Goal: Identify the correct session independently of model input without bypassing the first-turn boundary.

- [X] FRQ.10: `GET /api/v1/agents` lists every configured subagent, including unavailable and hidden ones, with no client entries or role-type field. The Operator API and `sfw` use `orchestrator` for the top-level initiator. Reserve this exact, case-sensitive name: a subagent named `orchestrator` invalidates startup or the entire reload. The same value is valid as an initiator filter (`agent=orchestrator` in the Operator API, `sfw --agent orchestrator` in the monitor). A delegated session and its runs show the immediate launcher separately from the executing subagent. Standalone work has no subagent executor. An optional exact initiator filter applies consistently across views, including history and diagnostics, even after role removal. No filter shows all work in the selected workspace; an unmatched value returns none.
  - Origin: PRB.02, PRM.04.
  - Goal: Distinguish top-level and nested work without maintaining a list of clients.

- [X] FRQ.11: The only supported MCP client transport is `subfleet mcp` over stdio. It uses `http://127.0.0.1:7337` by default and accepts a loopback daemon base address via `--url` for another port. One registration serves both modes in a compatible CLI. External clients such as Claude Code and VS Code use the same command. Reject registration queries. On every internal `/mcp` request require the bridge marker; without it return HTTP 400 or 403 and direct the caller to `subfleet mcp`. Keep operator endpoints separate. Recovery after a daemon restart retains the bridge marker and original session context. Do not replay ambiguously delivered calls.
  - Origin: PRB.01, PRB.03.
  - Goal: Eliminate manual mode selection, including on reconnect.

- [X] FRQ.12: `subagent_init` takes no arguments and returns a private `orchestrator_token`. The other six `subagent_*` operations require that token and the matching top-level or delegated context. Each successful initialization creates a new owner. A successful start returns an owner-local ID only after first acceptance. Independent owners can reuse local session numbers without mixing work. Workflow tools require no owner token. No tool schema, task or guidance requires or supplies a separate session credential.
  - `subagent_list` and `subagent_start` respect current permissions, availability and `max_depth` at every level. Each child adds one level. A removed role has no new grants. Existing owners retain `subagent_status`, `subagent_wait`, `subagent_send` and `subagent_stop` for their children after grant changes or reconnect.
  - Origin: PRB.01, PRB.02, PRB.03.
  - Goal: Keep conversation ownership and depth limits independent of shared client settings.

- [X] FRQ.13: When the selected Codex user configuration enables a local stdio server named `subfleet` without `SUBFLEET_SESSION_ID` in `env_vars`, warn the operator about the missing entry and its effect on delegation. Do not block availability or launch, discard existing warnings or report a missing entry for an absent, disabled or correctly configured server. The warning concerns the selected user file, not a guarantee about project overrides.
  - Origin: PRB.01, PRB.03.
  - Goal: Surface a setup error that can silently give a delegated client top-level access.

- [X] FRQ.14: In `sfw`, show a live storage failure prominently above the selected session's journal while the daemon reports it, even when the failed write left no event. Preserve the journal and distinguish the failure from an error reported by the subagent.
  - Show the count of recent workflow errors in the header. Pressing `e` opens or closes their details in the list pane without changing the selected session or journal position. Use the arrow keys to select an error and Page Up or Page Down to read long details. The operator can see the time, failed operation, original message and all available initiator, directory, run and session identifiers.
  - Use the same project, Git and exact initiator filters as the other views. Include standalone failures even without a session. Use the existing recent error window, not a separate archive.
  - Origin: PRB.05, PRB.06.
  - Goal: Diagnose failures from the monitor even when a session journal cannot contain them.

### Non-Functional Requirements

- [X] NRQ.01: A standard stdio MCP registration with the required tools and per-session environment forwarding suffices without duplicate CLI settings, workflow plugins or chat metadata. Document setup and troubleshooting for the supported paths. In both the README and user guide, show `env_vars = ["SUBFLEET_SESSION_ID"]` in `[mcp_servers.subfleet]` for Codex. Explain why omitting it can make a delegated run appear missing or silently expose top-level permissions when no initial workflow reveals the mistake.
  - Origin: PRB.01, PRB.03, PRB.04.
  - Goal: Make one registration practical and state the client prerequisite explicitly.

- [X] NRQ.02: MCP callers receive only what they need to understand the outcome and decide their next action. Describe failures in terms of the requested task, available tools and inputs. Preserve uncertainty when repeating an action could duplicate work. Do not require knowledge of Subfleet, its configuration, implementation or operator interfaces.
  - Operators receive complete original errors and their causes, and the original arguments and results of recorded tool operations. Keep values intact in logs, saved history, applicable Operator API responses and the corresponding `sfw` views, including after recovery. Do not mask values or remove fields, including `orchestrator_token`. This does not grant an MCP caller access to another owner's data or require every operator view to duplicate every other view.
  - Origin: PRB.03, PRM.03, PRM.04, PRM.05, PRB.05, PRB.06.
  - Goal: Let the agent act on the outcome and the operator diagnose it from the original evidence.

## Justification of Requirements

| What does not work now | Requirements that fix it |
|---|---|
| PRB.01: The same CLI needs different registrations. | FRQ.06 (resume), FRQ.09 (automatic context), FRQ.11 (stdio and recovery), FRQ.12 (owner separation), FRQ.13 (Codex warning), NRQ.01 (setup) |
| PRB.02: Client configuration and launchable roles are mixed. | FRQ.01 (validation and reload), FRQ.02 (visibility), FRQ.08 (independent grants and defaults), FRQ.10 (catalog), FRQ.12 (nested access) |
| PRB.03: A delegated operation depends on model-supplied identity. | FRQ.03-06 (private runs, retries, moves and guidance), FRQ.09 (admission), FRQ.11-13 (reconnect, owner controls and missing forwarding), NRQ.01-02 (setup and safe failures) |
| PRB.04: A shared registration cannot preview role-specific workflows. | FRQ.01-02 (catalog and previews), FRQ.08-09 (grants and session), NRQ.01 (client prerequisites) |
| PRM.03: Another client cannot recover the standalone task. | FRQ.01-05 (shared lookup, immutable progress, explicit selection and concurrent changes), NRQ.02 (refusals) |
| PRM.04: Operators cannot group top-level activity across clients. | FRQ.07 (watch and workspace), FRQ.10 (attribution and filters), NRQ.02 (diagnostics) |
| PRM.05: The operator cannot reconstruct original diagnostic and tool data. | NRQ.02 (complete operator evidence, separate agent guidance) |
| PRB.05: A write failure can leave no journal entry. | FRQ.14 (selected session), NRQ.02 (original cause) |
| PRB.06: The operator cannot see workflow failures in the monitor. | FRQ.14 (error count, navigation and scope), NRQ.02 (complete details) |

Sufficiency: Each failure has a corresponding outcome for external and delegated clients or for the operator. A missing environment variable is indistinguishable from an external launch at the bridge; client forwarding is a prerequisite, not an authentication guarantee.

Necessity: Each requirement has a row. The Codex warning addresses a silent setup error, not the normal identity decision.

Feasibility: [MCP tool results](../../../../internal/controller/mcp/presentation.go) already distinguish caller advice from the underlying error. The [event history](../../../../internal/repository/session/records.go) carries errors, details and structured tool data that [the monitor](../../../../internal/controller/watch/history.go) can display. The [catalog loader](../../../../internal/config/catalog.go) and [reload path](../../../../internal/usecase/daemon/service.go) validate before publication. The [drivers](../../../../internal/driver/common/process.go) already provide global IDs. The [bridge](../../../../internal/controller/bridge/http.go) carries context on requests and the [daemon](../../../../internal/controller/mcp/service.go) binds connections. [Saved sessions and runs](../../../../internal/repository/sqlite/migrations/001_initial.sql) distinguish owners, initial reservations, run revisions and workspaces. [Operator views](../../../../api/operator/main.tsp) already expose live session write faults and the recent workflow errors with scope filters. The [monitor](../../../../internal/controller/watch/view.go) can switch the list pane independently of the journal. [Codex](https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/rmcp-client/src/utils.rs#L16-L58) can forward selected values. Pi 1.10.0's local MCP extension and the installed Pi wrapper inherit the process environment unless the registration overrides it. Live checks confirmed that one registration preserves the absence of the session variable, an explicitly empty value and distinct delegated IDs on all four tested launch paths. This establishes that the bridge can distinguish those cases, not that the new daemon enforces them yet.

## Critical Scenarios

- SCN.01: Delegate without workflows
  - Requirements: FRQ.01 (absent catalog), FRQ.08 (defaults), FRQ.11 (both addresses), FRQ.12 (seven tools).
  - Level: external.
  - Area: CLI, bridge, daemon and subagent.
  - Flow: On the default port and with an alternate base address, a client finds the seven delegation tools without workflow tools or previews. It initializes an owner, lists available roles, starts a task, checks status, waits, sends a follow-up and stops a running turn. An unavailable target cannot start.

- SCN.02: Preview only permitted workflows
  - Requirements: FRQ.01 (enabled catalog), FRQ.02 (both contexts), FRQ.08 (independent grants), FRQ.09 (executor), NRQ.01, NRQ.02 (refusals).
  - Level: external.
  - Area: Workflow tools and prompt-capable clients.
  - Flow: Top-level clients see only their selection. A delegated role with no delegation rights can list and preview its private workflow. Paginated prompts and tool discovery agree. A forbidden preview or activation fails without revealing private guidance. Preview creates no run. A tools-only client can start a permitted workflow and receive the full map and instructions, with relative references expanded once.

- SCN.03: Advance, rework and exit
  - Requirements: FRQ.03 (activation), FRQ.04, FRQ.05 (revision), NRQ.02.
  - Level: external.
  - Area: Workflow tools and run history.
  - Flow: An agent advances with no grounds, an implicit sole ground and an explicit choice among alternatives. Missing or invalid choices, bad arguments, empty bases and blank exit reasons leave progress unchanged. Refusals on an accessible active run give the current choices. A final stage remains active. Rework rewinds the route; a discarded branch cannot be targeted. The agent retrieves full instructions on a revisit and exits explicitly, including before a final stage.

- SCN.04: Continue a standalone task from another client
  - Requirements: FRQ.03 (standalone starts, keys and replacement), FRQ.05 (find, inspect and concurrency).
  - Level: external.
  - Area: Parallel chats, different external clients and shared runs.
  - Flow: Chats sharing a bridge and another CLI start independent runs in one directory. A different client finds all unfinished candidates by exact physical directory after compaction and explicitly continues one. A sibling worktree does not match. Concurrent matching retries return one run; a different workflow or path spelling conflicts. Two changes at one revision yield one winner. Replacement with the same workflow fails; a permitted replacement preserves origin and links exactly one successor. A retry of the original key returns the original closed run even after directory removal.

- SCN.05: Recover an open bridge after a daemon restart
  - Requirements: FRQ.05 (durability), FRQ.09 (bound context), FRQ.11 (reconnect), FRQ.12 (owners).
  - Level: external.
  - Area: External and delegated bridges, daemon, sessions and runs.
  - Flow: With both bridges open, the daemon restarts on the same state. The original owner can continue its children. Each bridge recovers only its own class of runs, with the last committed stage, route and eligible moves. The delegated session retains its permissions and depth. Recovery retries an undelivered call, not a call whose outcome is unknown. A restarted client can also recover by ID.

- SCN.06: Change, disable and restore the catalog
  - Requirements: FRQ.01, FRQ.02 (reload), FRQ.03 (accepted retries), FRQ.05 (snapshots), FRQ.06 (follow-ups), FRQ.07, FRQ.08, NRQ.02.
  - Level: external.
  - Area: Startup, reload, live clients and monitoring.
  - Flow: Invalid definitions, duplicate IDs, broken graphs or grounds, unreadable fragments, a missing configured directory and unresolved references fail at startup and on reload. Operators see the cause. The last valid configuration remains active. A valid change updates grants and definitions together without interrupting runs. An enabled empty catalog permits saved operations and exact retries. Omitting the directory in a valid candidate disables even cached workflow calls and prompts, while delegation, follow-ups and inspection by the operator continue. Restoring workflows recovers both kinds of run with their original instructions and route, even after revocation or removal of definitions.

- SCN.07: Keep two delegated sessions of one role separate
  - Requirements: FRQ.02, FRQ.03 (session keys and one active run), FRQ.05 (private runs), FRQ.06, FRQ.09, FRQ.12, NRQ.01.
  - Level: external.
  - Area: Pi, Codex, ACP and tmux launches, ordinary turns, native commands and resume.
  - Flow: Two sessions of the same role in the same directory receive distinct initial assignments with their tasks. Each inspects and advances only its own run. Neither a parent, sibling nor external client can read, change or replace it. A delegated session cannot access standalone work. Matching manual keys in separate sessions do not collide. An extra start cannot create a second active run. A permitted replacement retains session and workspace even if a different directory is offered. A change to initial selection affects only new sessions. Follow-up and resumed tasks identify the current run until exit, native commands retain their arguments, and history preserves the original input.

- SCN.08: Inspect workflow progress across worktrees
  - Requirements: FRQ.03 (successor), FRQ.07, FRQ.10 (attribution).
  - Level: external.
  - Area: Operator API, sessions, standalone and delegated runs.
  - Flow: The operator distinguishes top-level tasks without a session from assignments linked to a session. The API reflects each transition, replacement, successor and exit with workspace and timestamps. Project and Git common directory selections restrict both active and recent work.

- SCN.09: Switch between sessions and workflows in `sfw`
  - Requirements: FRQ.07 (terminal), FRQ.10 (initiators).
  - Level: external.
  - Area: Terminal monitor and Operator API.
  - Flow: The operator opens workflow details with `w`, follows a nested run across linked worktrees, then returns to the selected session and history. Recently closed runs remain distinguishable from active ones. A standalone task is visible even without any delegated session.

- SCN.10: Give agents actionable outcomes and operators original evidence
  - Requirements: FRQ.04 (atomicity), FRQ.05, FRQ.06 (guidance lookup failure), NRQ.02.
  - Level: external.
  - Area: MCP, persisted progress, logs, history, workflow errors and the terminal monitor.
  - Flow: A failed save does not advance a run or leave a partial replacement. A failed lookup of active guidance prevents submission without destroying the accepted session. The agent can decide whether to correct an argument, inspect the current state or retry without seeing internal diagnostics. The operator can inspect the complete original cause, including any token-shaped text, in the applicable logs and API responses. A recorded tool call with nested arguments, including an owner token, and its result remain intact in history and in the monitor, including after recovery.

- SCN.11: Configure only the roles that can run
  - Requirements: FRQ.01, FRQ.06 (optional selection), FRQ.08, FRQ.10 (catalog), FRQ.12 (availability).
  - Level: external.
  - Area: Configuration, launch, discovery and Operator API.
  - Flow: Workflows alone work without any roles. With roles configured, omitted top-level selections and wildcards include new targets, explicit empty lists hide all and named lists restrict each category independently. An omitted or empty subagent grant allows none. One permitted workflow does not start automatically. Invalid role fields, missing backend or description, unknown names at either level and forbidden initial selections reject startup and reload. Operators still see all configured subagents, with no client entries or type discriminator.

- SCN.12: Delegate to depth two and preserve owner isolation
  - Requirements: FRQ.08, FRQ.09 (saved depth), FRQ.12 (all controls and reload).
  - Level: external.
  - Area: External chats, sibling sessions and nested subagents.
  - Flow: Two chats initialize distinct owners and reuse a local session number without sharing control. A permitted child delegates to a grandchild. At the configured limit of two the grandchild cannot list or launch another target, even with misleading caller and depth hints. A sibling's owner token cannot control its children. Revocation or role removal prevents new work without blocking existing owners from following, messaging or stopping their children after reconnect.

- SCN.13: Filter by immediate initiator
  - Requirements: FRQ.07, FRQ.10, NRQ.02 (scoped diagnostics).
  - Level: external.
  - Area: Configuration, Operator API and monitor.
  - Flow: Startup rejects a subagent named `orchestrator`. Reload rejects the same collision and retains the previous configuration. A distinct role named `Orchestrator` is valid. The unfiltered project shows standalone work and both levels of delegation. In both the API and `sfw`, filtering by `orchestrator` shows standalone work and first-level delegations, excluding work initiated by `Orchestrator`. Selecting the subagent shows the sessions and runs it initiated, not the tasks it executed for others. History and related errors follow the same selection after role removal. Unknown initiators return no work.

- SCN.14: Reject unsupported connections and inconsistent identity
  - Requirements: FRQ.09, FRQ.11 (admission and recovery), FRQ.12 (schemas).
  - Level: external.
  - Area: MCP client, bridge and daemon.
  - Flow: Direct requests without the bridge marker fail with guidance to use the bridge, including stream and close requests. Obsolete URL selectors fail. A valid bridge preserves its marker and delegated context for initialization, calls, streams, cancellation, recovery and close. An explicitly empty environment variable prevents the bridge from connecting. A request with the bridge marker and an empty session header is refused, unlike a request without that header on a new external connection. Removing or changing the ID on an established delegated connection cannot grant external access or select another session. With a catalog, all thirteen schemas omit delegated credentials and calls need none.

- SCN.15: Start before first acceptance and recover a failed reservation
  - Requirements: FRQ.06 (assignment), FRQ.09 (pending and failed), NRQ.02.
  - Level: external.
  - Area: Startup, delegated tools and prompts, initial runs and recovery.
  - Flow: The CLI connects before submitting its first task. A pending action or preview gets retry guidance; once the first turn is durably accepted the same connection can act. Failed reservation creates no orphan. Failure, stop, shutdown or interrupted acceptance before that commit leaves no usable session or active assignment, even after restart with workflows disabled or when a native ID already exists. A failed acceptance write denies delegated actions immediately, preserves the cause for the operator and leaves a recorded failure visible to the parent. Recovery never replays input whose delivery is uncertain. Stopping a later turn or losing the native conversation does not revoke the accepted context.

- SCN.16: Use one registration on both sides of delegation
  - Requirements: FRQ.09, FRQ.11, FRQ.13, NRQ.01.
  - Level: external.
  - Area: `agy acp`, interactive `agy`, Pi with MCP support and Codex with the documented forwarding setting.
  - Flow: A directly opened CLI starts the bridge at the top level. A delegated instance of the same CLI launches its own bridge with its global ID, including on resume, without another settings directory. The two instances see their own permitted workflows. Omitting forwarding in the enabled Codex registration produces an operator warning without disabling the backend; an absent, disabled or correctly configured registration does not produce that warning. The guide identifies the resulting top-level behavior with and without an initial assignment.

- SCN.17: Preserve an absent session ID through Codex
  - Requirements: FRQ.09 (absent versus empty), FRQ.11 (external access), NRQ.01 (Codex forwarding).
  - Level: external.
  - Area: Codex CLI 0.177.4, its local stdio MCP child and the daemon.
  - Flow: With `env_vars = ["SUBFLEET_SESSION_ID"]` in the shared registration and the variable absent from the host environment, Codex starts the bridge with the variable absent, not set to an empty string. The external orchestrator can use top-level tools. With the same registration and a valid delegated ID, the child receives the exact ID and acts only within that session.

- SCN.18: Diagnose a write failure without a journal event
  - Requirements: FRQ.14 (selected session), NRQ.02 (original error).
  - Level: external.
  - Area: Session persistence, Operator API and `sfw`.
  - Flow: While following a session, the operator sees a write failure above the existing journal even though no new event could be saved. The original cause is readable and distinct from a task failure. Selecting another session does not carry the error over. Returning to the affected session shows the failure while the daemon still reports it.

- SCN.19: Inspect recent workflow errors in the monitor
  - Requirements: FRQ.14 (count, details, navigation and filters), FRQ.07 (journal selection), FRQ.10 (initiator), NRQ.02 (diagnostics).
  - Level: external.
  - Area: Operator workflow errors, linked worktrees and `sfw`.
  - Flow: A standalone operation fails before any delegation. The monitor indicates the error and the operator can open its details with `e` without selecting a session. After a delegated workflow failure, the operator browses both errors, reads a long cause, then closes the view and finds the same session and journal position. Project, Git and case-sensitive initiator filters restrict both the count and the visible errors.

## Open Questions

None.

## Technical Supplement

### QST.01 resolved: Environment forwarding to the bridge

Each check used one global stdio entry per client, isolated local state, no external network and no model prompts. The actual `subfleet mcp` process from `8bc002f` ran with that version's fixed registration. The observed child environment, not the command line or the parent's environment alone, established forwarding. In each mode an absent `SUBFLEET_SESSION_ID` stayed absent, an explicitly empty value stayed empty, and two concurrent launches received their own distinct test IDs.

- Antigravity 1.5.30 with read-only access to existing sign-in data: `agy acp` with an empty ACP server list and interactive `agy` launched through `tmux new-session` each spawned their own bridge. ACP `session/resume` returned the original conversation ID. Two successive tmux launches with `--resume` held the same native conversation lock. Both paths started new bridges with the original delegated ID.
- Pi 1.10.0 in RPC mode with the `pi-agent-suite` 2.24.1 MCP wrapper: uncached discovery spawned a bridge under each Pi process.
- Codex 0.177.4 in app-server stdio mode: `env_vars = ["SUBFLEET_SESSION_ID"]` preserved all three cases. Without the allowlist entry, a delegated parent's nonempty ID was absent in the child.

These checks establish feasibility for the tested standalone processes. They do not cover a shared CLI backend, the revised transport, model behavior or authorization by the revised daemon. SCN.16 and SCN.17 still apply to the delivered version.

### Internal constraints

The internal HTTP marker prevents accidental direct use, not impersonation. The bridge sends the global session ID only for delegated requests. SQLite is authoritative for session facts. Remove the former session credential from generation, storage, validation, masking, task delivery and schemas. Keep `orchestrator_token` ownership checks independent of what operators can inspect. The Operator API source and generated contracts must agree.

## References

- [Subfleet architecture](../../../arch.md), [MCP tool contract](../../../mcp-contract.md) and [user guide](../../../operation.md)
- [Codex MCP configuration](https://developers.openai.com/codex/mcp/)
- [Session and workflow recovery scenarios](../../../../tests/cases/workflows/)
