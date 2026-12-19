# Technical Solution: One MCP Registration for Delegation and Workflows

## Problem Statement

[The same CLI can act at two levels](problem.md#observed-problem), but its global MCP registration cannot select a different URL per task. The [requirements and scenarios](prd.md) separate the source of a request, ownership of child conversations and ownership of workflow runs. No client profile is needed for any of them.

## Proposed Solution

### Identity and ownership

FRQ.03, FRQ.05, FRQ.09, FRQ.12; SCN.01, SCN.04-05, SCN.07, SCN.12, SCN.14-15.

The bridge carries one optional global Subfleet session ID. Absence means an external orchestrator. Presence selects a delegated session, never a fallback policy. The MCP controller passes this binding explicitly to the session use case. Only that use case turns it into an acting identity. The SDK's transport session, a backend's native conversation and the child IDs returned to a caller are not interchangeable with this ID.

- An external caller has depth zero and the reserved initiator label `orchestrator`. It has no parent session, executor role or client-specific grants. An unknown identity is a failure, not a zero-valued external caller.
- For a delegated call the [session repository](../../../../internal/repository/session/orchestrator.go) reads the session by primary key, including its executor, saved depth, workspace, immediate initiator and first-acceptance evidence. Its owning orchestrator links to its parent session. Use the saved launch depth rather than walking the parent chain or trusting environment hints. No permission is inherited from the parent.
- `subagent_init` creates a fresh owner after identity verification. Keep the existing random `orchestrator_token` and persist only its verifier. In SQLite an owner's optional parent session is sufficient to bind it to the external context or a specific delegated caller. Remove the redundant owner agent name. Verify the token and the same nullable parent together on all six subsequent delegation operations. Resolve a child by its owner and local ID before accessing its global record. This preserves parallel chats and reconnect without tying an owner to a transport connection.
- For workflows, a null session reference denotes the shared standalone scope; a non-null reference denotes that session alone. No client or role name participates in authorization. The run's initiating label and workspace record its origin for operator inspection, not the current caller's rights.

A connection registry keyed by chat would not distinguish two chats sharing a server process. Conversely, an owner token on workflow calls would prevent intentional cross-client continuation. Keep the two scopes separate.

### Stdio entry and transport binding

FRQ.09, FRQ.11, FRQ.12, NRQ.01; SCN.01, SCN.05, SCN.12, SCN.14-17.

`subfleet mcp` uses the existing daemon base URL default. `--url` accepts a loopback base address, not a registration or custom path. Preserve loopback, user-info, fragment and redirect checks. Reject a query rather than dropping a selector and accidentally choosing the top level. Only the bridge appends `/mcp`. No daemon configuration file is needed to launch it.

At bridge startup use `os.LookupEnv` for `SUBFLEET_SESSION_ID` in the configuration boundary. This presence check matters because an empty value is not omission. Reject a present empty value, whitespace and malformed IDs before sending anything. Keep the validated optional ID for the lifetime of the upstream client. Do not forward arbitrary environment values or take identity from MCP arguments. Drivers keep supplying the global ID on launch and native resume. `SUBFLEET_CALLER` and `SUBFLEET_DEPTH` remain informational only.

Use a single fixed bridge marker, `Authorization: Bearer subfleet-bridge`, and the optional `X-Subfleet-Session-Id` header on the [common HTTP request path](../../../../internal/controller/bridge/http.go). The marker is public, constant and not a credential issued to a session. Its form lets the existing MCP SDK bind the transport to its original context without a second session store. No bearer is added to MCP messages. The same headers cover initialization, notifications, calls, GET streams, cancellation, DELETE and recovery.

Keep the outer Host and Origin checks. On `/mcp` reject a missing, repeated or wrong marker with HTTP 403 and instructions to use `subfleet mcp`. Reject queries and malformed, duplicate or empty session headers with HTTP 400. Check the header values including presence, not `Header.Get` alone. These checks do not apply to the Operator API.

Use the SDK's `auth.RequireBearerToken` with the fixed marker and no expiration requirement. The controller supplies a nonempty `TokenInfo.UserID` identifying either the external context or the exact delegated global ID. Bind the typed optional ID in the initial request context for tool and prompt dispatch; absence of the binding itself is an error. The SDK compares its bound ID on subsequent stateful requests, including GET and DELETE. This check is transport consistency, not evidence that a session has been accepted. A custom marker alone would require a separate consistency check for each request or a parallel map with cleanup synchronized to SDK sessions. A fresh bearer per delegation would reintroduce the credential lifecycle being removed.

Preserve the [existing recovery protocol](../../../../internal/controller/bridge/lifetime.go). Only a confirmed unknown transport session before dispatch permits coordinated reinitialization and one retry. Reuse the original bridge context, negotiated initialization and stream admission. Never replay an ambiguous write. A pending delegated call is a tool refusal, not a stale transport session. Disconnect cancels outstanding RPCs and attempts transport cleanup, not a stop of the underlying tasks.

### First acceptance and continued control

FRQ.06, FRQ.09, FRQ.12, NRQ.02; SCN.05-07, SCN.10, SCN.12, SCN.15.

Keep the session actor as the only writer of session state. The [reservation transaction](../../../../internal/repository/session/turns.go) allocates global and local IDs and saves the launch, creation event and any initial run together before process launch. Rollback leaves no usable reservation or orphan run. Remove the delegated credential from initial schema, reservation, saved launch, recovery and release paths. There is no substitute secret or new persisted acceptance flag.

The client may negotiate MCP and discover the tool schemas before the first turn. This avoids making CLI startup wait on its own first submission. Resolve the delegated context on each operation that uses privileges, including both prompt methods, rather than caching acceptance or grants at initialization:

- A saved `turn_started_at_ms` proves at least one durable acceptance. The existing update preserves that fact across later turns. An input attempt, native ID, end timestamp or current running status does not prove first acceptance.
- Before acceptance, only a still-starting reservation without a recorded write failure is pending. Return concise retry guidance without issuing an owner or exposing session work. A committed failed or stopped first attempt, a live write fault that left SQLite looking pending, and an unknown session all deny access. A storage error is not absence. The same connection can act after acceptance commits.
- The first-acceptance commit gates the parent's successful `subagent_start` response. Before acceptance, failure, stop and interrupted startup close the reserved assignment as failed in the same terminal transaction. If a write fails, preserve the actor's fault and let startup recovery reconcile the last committed state before admitting clients. Preserve uncertain delivery and never replay an attempted input. The parent can inspect the recorded result but cannot resume an unaccepted session.
- Use durable acceptance also for cleanup-only resume eligibility, including cold loads. The actor's current submission flag can reset, so it is not evidence that a prior turn was accepted. Retain native binding validation, cleanup restrictions, adoption and existing resume rules. Losing a native conversation after acceptance does not erase the identity or transfer its work.

New discovery and launches check current grants, availability and depth. At the limit list no targets and refuse new launches. Each child records the acting caller's label as initiator and its depth plus one. Existing owners can still check, wait for, message or stop children after permission changes. A deleted role has no new permissions even when an accepted session reconnects.

### Configuration and catalog publication

FRQ.01-02, FRQ.06, FRQ.08-10, FRQ.12; SCN.01-02, SCN.06-07, SCN.11-13.

Keep one immutable configuration per publication. `agents` contains only launchable roles. A separate optional `orchestrator` section owns top-level grants, not an artificial role with a dummy backend. Use the same grant representation and lookup rules for both, and apply defaults only when the corresponding field is absent. At the top level omission means all; on a role it means none. Explicit empty lists grant nothing. A wildcard covers eligible additions on reload. A workflow-only configuration needs no backends or roles.

The [configuration loader](../../../../internal/config/catalog.go) validates nonblank descriptions, backend references, driver-owned settings and the two independent grant categories. Reject unsupported fields in the top-level grant section, obsolete agent classifications and legacy caller policies. Keep backend type and driver profile configuration. Only an eligible role may name a permitted initial workflow. Reserve the exact case-sensitive role name `orchestrator`. Keep this check separate from validation of an initiator filter, where that label is valid.

Retain file-based YAML IDs, single-pass relative prompt expansion, graph and grounds checks. Validate named references against the full candidate at startup and on reload. A missing configured directory is invalid; an empty configured directory is enabled. Omitting the directory disables workflows only in a valid candidate without dangling selections. Publish through the [existing daemon reload path](../../../../internal/usecase/daemon/service.go) after validation and managed definition preparation. Keep the previous generation on rejection. A cleanup warning after publication does not undo it.

Each request uses one configuration snapshot for its policy decisions. Launch selection pins the target, backend and initial workflow together. A concurrent reload affects subsequent requests, not that selection. Centralize grant lookup in the catalog model; a missing executor never selects external grants. The catalog does not authorize access to saved runs or filter operator history.

### Workflow discovery, ownership and changes

FRQ.01-06, FRQ.09, NRQ.02; SCN.02-08, SCN.10-12, SCN.14-15.

Keep the six SDK tools registered and filter discovery and dispatch by current catalog availability. Disabled means no workflow tools, no previews and no cached calls, including exact retries. Do not remove runs. With an enabled catalog, `workflow_list` and both prompt methods use the same verified caller and grants. Filter before pagination, recheck access on retrieval, accept no preview arguments and never start a run from a preview. Prompt guidance distinguishes an external task directory from a delegated session's saved workspace. The server need not notify clients that cache menus.

Change the initial SQLite schema and [workflow reads](../../../../internal/repository/workflow/read.go) and [writes](../../../../internal/repository/workflow/write.go) together. Drop the redundant run owner name. Use the nullable session reference for every run lookup, retry, find and guarded mutation. Match null explicitly for standalone runs. A delegated session cannot read or mutate a standalone or sibling record, even when it knows the ID. Keep inaccessible and unknown runs indistinguishable to the caller.

- Standalone manual starts resolve an accessible absolute directory and save both its original spelling and physical path. Discovery uses exact physical path, not descendants or other worktrees. Index active standalone lookup by physical directory and update time. Delegated discovery needs no directory; caller input cannot override the stored origin. Return candidates, never an implicit selection.
- Enforce one unique standalone `start_key` across all external clients with a partial index. Keep per-session key uniqueness and the one-active-run constraint for delegated sessions. Align insert conflict targets with those indexes. A matching retry reads the original run's current state before checking today's grant or directory availability. Compare the workflow ID and, only for standalone starts, the original directory string. On competing inserts reread the winner. Assignment and replacement do not allocate manual start keys.
- Keep the expanded definition immutable. The existing domain engine checks the route, visit history, grounds, reason and final-stage rules. Return full initial guidance and first visits; inspection restores full active instructions. A closed run reports its last stage and outcome. Match owner, active status and expected revision atomically on change. Replace only with a different currently permitted workflow; commit closure, successor and retained origin together. A stale writer sees the winning state, not a partial replacement. Reconcile uncertain changes by inspection, not a new start.

Revoking permission or removing a definition prevents new starts and replacements into that definition. It does not erase saved work. With a catalog enabled, owners retain access through the saved snapshot even if no current definition exists. While disabled, operators retain inspection. Re-enabling restores access without assigning new workflows to old sessions.

### Task delivery and diagnostics

FRQ.06, FRQ.09, FRQ.12, NRQ.02; SCN.01-03, SCN.06-07, SCN.10, SCN.12, SCN.14-15.

Remove `session_token` from typed inputs, explicit schemas, argument validation, model guidance, creation, lookup and redaction. Reject obsolete extra arguments. `subagent_init` takes no arguments in either mode. The other six delegation tools require the owner token; workflows do not. Keep tool names and other behavior, including wait, progress, steering, stop and delivery uncertainty. Remove old proof-specific errors rather than translating them into hints about transport settings.

The [worker](../../../../internal/usecase/session/worker.go) keeps task text distinct from optional [workflow guidance](../../../../internal/usecase/workflow/read.go). Deliver the pinned activation result with the first ordinary task if assigned. Otherwise deliver the original task alone. On ordinary follow-ups and native resume, identify the active run for inspection only while workflows are enabled. A failed required lookup prevents submission without destroying the accepted conversation. Preserve native commands, echo correlation and journal input. Drivers do not interpret workflow state.

The driver already decides whether an input is a native command. Keep the actual inclusion of guidance with the corresponding input until delivery is confirmed. If the first accepted input was a native command, retain the assigned run ID across restarts. At the next eligible ordinary submission, present the saved map and current stage only if that assignment is still active. A replacement gets its own normal reference; a closed assignment gets no guidance. A failure, disabled guidance, or an ambiguous queue insertion without confirmed delivery cannot consume this opportunity. In particular, keep the distinction between an unconfirmed insertion and a confirmed overlapping start even when both result in failure. Do not retry an uncertain input or infer delivery from the journal entry used to account for a failed attempt.

Keep the [agent error contract](../../../mcp-contract.md#tool-errors-and-operator-diagnostics). Select the MCP result from the operation, outcome and corrective action, independently of the original diagnostic. A tool failure returns a single actionable error string in both representations. Preserve uncertainty, current choices on an authorized workflow refusal and the distinction between pending and failed work. Describe actions using tools and arguments the agent knows. For SDK validation, unknown tools and preview errors, give concise request guidance without copying raw arguments or underlying errors. Keep protocol failures distinct from tool results. Never rewrite a task answer or workflow author's content.

For the operator, retain the original cause chain and recorded fields through the use cases, logging, live faults, SQLite, Operator API and monitor. Remove pattern-based substitutions and recursive argument deletion, including on recovered batches. Do not replace a wrapped error with a new error built from edited text. Keep original parser and filesystem diagnostics when reporting configuration failures. Unknown ownership remains unscoped. Selecting appropriate information for each audience avoids both irreversible loss before recording and accidental exposure of internal diagnostics through MCP. It does not require adding a dump of all requests, environment variables or configuration files.

### Operator API and watch

FRQ.07, FRQ.10, FRQ.13-14, NRQ.02; SCN.06, SCN.08-11, SCN.13, SCN.16, SCN.18-19.

Make [TypeSpec](../../../../api/operator/main.tsp) authoritative and regenerate OpenAPI and the Go types, server and client. Remove the agent type discriminator. All catalog entries have a description, backend, driver and availability; keep optional model and probe details. Include hidden and unavailable subagents and no synthetic top-level row.

Persist `orchestrator` as the external initiator. For nested delegation record the immediate subagent, not the root owner. A run retains its own original initiator and workspace on replacement. For operator listings obtain its optional executor from the linked session, not today's configuration. Standalone runs omit the executor and session ID. Display `orchestrator` alone for standalone work and an initiator-to-executor pair for delegated work. Preserve `w`, summaries, recent closures, selection and live history.

Use the existing exact `agent` query and `--agent` flag for the recorded initiator, including `orchestrator`. Do not normalize case or require current catalog membership. Apply the same selection to sessions, run listings, event history and related diagnostics, intersected with project and Git common directory constraints. Reserving one label costs one possible role name but avoids an additional initiator-kind parameter across all consumers. `Orchestrator` remains a distinct valid role.

Use the selected session's existing `write_fault` in the [journal view](../../../../internal/controller/watch/history_view.go). Display a prominent storage error above the transcript, distinct from a backend failure and a disconnected stream. Retain the committed journal and its cursor. Keep the full cause accessible by wrapping and scrolling long details, without permanently displacing the transcript on small screens. Clear the indication when a fresh summary no longer reports the fault. The failed write cannot reliably add its own event, so do not synthesize one.

Use the generated Operator client to refresh `GET /api/v1/workflow-errors` asynchronously with the same scope as sessions and runs. The daemon keeps the latest 20 workflow failures since startup, filters that window and returns matching entries newest first. Show the matching count in the header, including when there are no sessions. Distinguish a failed refresh from an empty list. An error without a known project stays out of project views and remains available through the unfiltered API and daemon log.

The [monitor](../../../../internal/controller/watch/view.go) uses the existing list pane for sessions, runs or errors, one view at a time. Use `e` to toggle workflow errors and `w` to toggle runs. Keep the selected journal and its scroll position independent of both. In the error pane use the existing selection, page and mouse navigation conventions. Show the operation, time, original message and available attribution without assuming either a run or a session exists. Reuse terminal control-character handling and wrapping for display; these do not change the stored or API values. A per-session error feed would lose standalone failures. A new archive or log viewer would duplicate the existing operator sources.

### Codex forwarding diagnostic

FRQ.13, NRQ.01-02; SCN.16-17.

Keep this check in the Codex driver. At availability probing, reuse the driver's selected `codex_home`, then backend `CODEX_HOME`, inherited `CODEX_HOME`, then the user's default `.codex` directory. Inspect only the selected user `config.toml`. For a relative environment home the future working directory is unknown, so report that the file cannot be determined. For an absolute environment home, preserve filesystem resolution through symlinks and parent components as [Codex does](https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/utils/home-dir/src/lib.rs#L13-L49). Do not change the launched environment. Use the already pinned `github.com/pelletier/go-toml/v2` v2.4.3 as a direct dependency. A substring check misreads comments, quoted keys and multiline arrays; invoking another Codex command on each probe introduces a process and may load unrelated settings.

For an enabled local stdio registration named `subfleet`, look for `SUBFLEET_SESSION_ID` in `env_vars`. Recognize both the string and local named-entry forms supported by [Codex](https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/config/src/mcp_types.rs#L101-L139). Skip nonlocal registrations. A remote-source entry anywhere in a local allowlist prevents [local startup](https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/rmcp-client/src/utils.rs#L90-L100), even if the ID is also present. Report the incompatible setting, not a missing entry. For a valid local entry warn if forwarding is missing: a delegated process can appear external. Preserve the forwarding warning alongside any probe failure without changing availability or launch eligibility. [Unverified releases](../driver-version-routing/solution.md) produce a separate log entry only. No missing-entry warning for absent files, absent or disabled registrations, non-stdio entries or correctly forwarded values. On an unreadable or malformed file distinguish inability to inspect it from confirmed missing forwarding. Retain the original diagnostic rather than only its location. Do not append the file contents. The warning reaches the existing operator availability responses and logs, not tool replies.

This is not a full Codex settings resolver. A project override, wrapper or static environment assignment can still change the child's environment. Both setup guides must show the allowlist entry and explain unexpected top-level permissions or an inaccessible assigned run. Document per-process forwarding for other clients and avoid setting a static ID.

## Performance and Resource Considerations

The existing delegated tool lookup changes from a unique secret to the session primary key. Prompt previews add a session read for delegated callers. Operator run listing uses one indexed session join, not one lookup per run. Retain the single SQLite writer, transaction boundaries, bounded failure history and current active/recent windows. No copy of the workflow definition is added per turn. The bridge adds fixed-size metadata and no new round trip. Keep existing request and response size limits, cancellation and stream budgets.

The monitor adds one scoped read per refresh, bounded by the existing error window, independent of the number of sessions. Deferred guidance loads the saved definition only while the matching assignment awaits delivery. The Codex check reads one local file per probed backend, not per role. Limit processing to regular user configuration files and the relevant TOML section. No watcher or background cache is justified for this local tool. Reuse the existing concurrent availability probes. Avoid introducing idle bridge processes into tests that only need a short interaction.

## Rollout and Data Migration

Use matching daemon, bridge and monitor binaries, the new configuration and a fresh state directory. Stop the old installation before reusing its port. The [initial schema](../../../../internal/repository/sqlite/migrations/001_initial.sql) changes in place; keep the existing Git common directory migration. There is no conversion or data rewrite. An earlier database may have the same migration numbers but an incompatible schema. Do not open it with the new version, silently reset it or remove it. Restarting the new version on its own state remains supported. Mixed versions disagree on registration and ownership; there is no compatibility window.

## Security Considerations

Trusted local processes remain the boundary. The marker prevents accidental direct use, not impersonation. Global IDs are visible, sequential identifiers, not secrets. A local process that invents headers, deliberately removes the ID or supplies someone else's ID is not isolated by this design. A CLI dropping the ID looks external; forwarding is an operational prerequisite. Check for empty and inconsistent identities before use, preserve loopback and origin checks and keep SQL parameters bound. Keep owner tokens out of URLs and continue verifying owners by digest. Operator logs and saved tool records can contain original token values, including those quoted by a backend. They are private to the local operator; sharing them can disclose usable credentials. Do not forward them as internal diagnostics to MCP callers. Never dump the full Codex configuration or environment. Workflow fragments remain trusted local content, not client-selected paths.

## Overengineering and Overspecification Considerations

Use existing SDK session binding, the catalog publication path, saved launch facts, workflow engine, operator filters and diagnostic channels. No client registry, additional authentication service, compatibility layer, new daemon or model hook. Local YAML, SQLite and persistent CLI processes deliberately favor single-user operation over stateless deployment. Internal names, helper boundaries within the owning package, SQL spelling, test fixture layout and exact display wording remain implementation choices.

## Open Questions

None.

## References

- [Requirements, critical scenarios and live forwarding evidence](prd.md)
- [Architecture](../../../arch.md)
- [MCP Go SDK v1.9.1: stateful lookup and binding](https://github.com/modelcontextprotocol/go-sdk/blob/v1.9.1/mcp/streamable.go#L584-L754)
- [MCP Go SDK v1.9.1: token middleware](https://github.com/modelcontextprotocol/go-sdk/blob/v1.9.1/auth/auth.go#L90-L184)
