# Delivery Plan: Portable MCP Workflows and Explicit Agent Permissions

Deliver one version of Subfleet in which named agents can delegate and run workflows across clients, and the local owner can follow the work independently of agent permissions.

## Key definitions and abbreviations

See the [Subfleet glossary](../../../../terms.md) and [workflow terms](terms.md). MCP stands for Model Context Protocol. SSE stands for server-sent events.

## Delivery Strategy

See [Rollout and Data Migration](solution.md#rollout-and-data-migration) and [Catalog publication](solution.md#catalog-publication-frq01-03-frq06-scn01-02-scn06).

## Main Changes

Replace caller policies with explicit agent identities. Make workflow discovery, execution and recovery available on both MCP transports. Support automatic assignment on delegation. Show runs, initiating agents and failures through the Operator API and show progress in the terminal monitor.

## Entities and Invariants

See [One agent catalog](solution.md#one-agent-catalog-frq01-02-frq06-frq08-09-scn01-02-scn06-07-scn11-12), [Run model and decisions](solution.md#run-model-and-decisions-frq03-05-scn02-05-scn10) and [Durable selection and concurrent changes](solution.md#durable-selection-and-concurrent-changes-frq03-06-scn03-08-scn10).

## New Folders and Components

See [Responsibility boundaries](solution.md#responsibility-boundaries) and the [MCP surface](solution.md#mcp-surface-frq01-05-nrq01-02-scn01-06).

## Backward Compatibility

No backward compatibility. See [Rollout and Data Migration](solution.md#rollout-and-data-migration).

## Order of Work

Before changing code, record the results and wall time of `task check` on the starting revision. For each step, first adapt an existing test or add a failing case for the changed outcome. Implement the behavior, exercise its public path and verify its persisted effects before relying on it. Update affected examples, clients and documentation with that behavior.

1. **Delegate and inspect work without a workflow catalog.** Start or reload the daemon with named agents. Connect over HTTP or stdio, initialize an owner, discover targets, launch nested work, check status, wait, send and stop. Replace caller and depth overrides and old tool names in the same change as their consumers. Bind ownership at admission and session reservation, deliver proof on ordinary messages on all four backends and enable it only on durable first acceptance. Preserve native commands, delivery correlation and the original journal input. Apply exact initiator selection to the Operator catalog of sessions, both history transports and `watch`; show the executing agent separately. List configured agents by type independently of grants. Remove policy-driven stream invalidation. Verify SCN.01, the no-catalog cases of SCN.11-13 and the delegation controls in SCN.06. Exercise sibling credentials, early calls, failed first delivery, stop, shutdown, restart, permission changes during an open stream, and both worktree and directory scopes. Check that the selected journal survives list eviction.
2. **Publish and discover permitted workflows.** With the identities from step 1, start and reload the daemon with YAML definitions, shared text, grants and initial selections. Exercise tool discovery, `workflow_list` and both prompt operations. Verify the discovery and validation parts of SCN.02, SCN.06 and SCN.11-12 through the daemon: malformed graphs and references, named and wildcard registrations, filtered pages, previews without side effects, current grants and simultaneous reload. Distinguish an empty catalog from a disabled one. Check startup errors, reload responses and the previously published view after rejection.
3. **Start, continue and recover explicitly selected runs.** Use the catalog from step 2 and the identities from step 1. Activate, find, inspect, transition, exit and replace through MCP for both main agents and delegated sessions without automatic assignment. Include shared SQLite initialization, progress and ownership checks, follow-up guidance and the Operator error view with the first operations that need them. Verify SCN.02-05, SCN.10 and the manual cases of SCN.06-08 and SCN.11. Race starts, moves and replacements; retry after a lost response, path change or grant removal. Check route-dependent rework, revisits, explicit final exit, refusals, recovery through the bridge, saved definitions across reload and restart, and useful errors without disclosure. Force write failure and compare the agent reply, logs, scoped diagnostics and last committed state.
4. **Start and continue assigned workflows.** With the reservation and acceptance behavior from step 1 and run operations from step 3, launch a delegated session with an initial selection. Verify the first delivered task and actual delegated MCP access, not just the presence of guidance. Check SCN.06-08 and SCN.11-12 across Pi, Codex, ACP and tmux: parallel sessions of one role, live and resumed turns, changed or revoked grants, replacement, disablement and re-enablement. Exercise failed reservation, acceptance and closure, including a native ID assigned before acceptance, stop, shutdown and crash recovery. Check session, proof, run and diagnostics together. An accepted conversation must survive a later guidance lookup failure without submitting the input.
5. **Follow active and recent runs.** Use saved runs from steps 3-4. Exercise the workflow collection and `watch` through the generated Operator client, with and without sessions or a current catalog. Verify SCN.06-09 and SCN.13 across nested delegation and linked worktrees, including replacement and exit. Check attribution and scope before time filtering, ordering, exclusion of private content, run selection across refreshes, compact details and refresh errors. Navigate between runs and sessions while reading history; verify the selected session, cursor and scroll position across eviction and reconnect. Check that actual denial clears the affected selection.

### Delivery Boundaries

Steps 1-5 form one delivery, UNT.01. The daemon, configuration, state, MCP clients and Operator clients change together. Intermediate checks do not qualify an intermediate version for installation or acceptance.

## Overengineering and Overspecification Considerations

The plan adds no compatibility phase, extra service or client plugin. Shared storage belongs to the first feature that needs cross-record consistency. The existing public test harness can exercise the daemon, process boundaries, SQLite and terminal. Internal names, serialization details, test fixture layout and terminal styling remain implementation choices within the [technical solution](solution.md).

## Deliveries

### Unit UNT.01: Portable workflows and agent permissions

#### Goal

Meet [FRQ.01-10 and NRQ.01-02](prd.md#requirements), including the delegation naming constraint, in a single working installation.

#### Behavior

An agent starts only permitted work and can recover its own work after losing context. A delegated session can start with an assignment or choose a workflow later. The operator can inspect progress and failures without borrowing the agent's rights. The [13 critical scenarios](prd.md#critical-scenarios) specify the observable results.

#### Work

Complete steps 1-5 in the main working copy. Keep the CLI, MCP contract, example configurations, generated Operator contract, terminal client, test peers and public cases consistent with each change. Consolidate the README, operation guide, architecture, glossaries and roadmap against the integrated behavior. Preserve unrelated work and keep existing end-to-end checks for unchanged outcomes.

#### Requirements for the performer

- Step 1 requires tracing an identity from MCP admission through durable ownership, native submission and operator reads. The four protocols acknowledge input differently; a queued message and an accepted turn are distinct.
- Steps 2-3 require graph validation, scoped MCP discovery, concurrent SQLite transactions and transport recovery. The same connection can carry several independent tasks.
- Step 4 requires coordinating session and run state at native acceptance, including interrupted launches, recovery and retained resources.
- Step 5 requires TypeSpec generation, scoped SQL queries, asynchronous terminal rendering and stream recovery. The selected session can outlive its list entry.

#### Verification

Use the checks in each numbered step. Run public JSONC cases through the real daemon and SDK with controlled CLI peers. Use the built bridge and terminal where process lifetime or terminal behavior matters. Verify setup and reload with the documented configuration. Use package tests for graph variants, concurrency and failure boundaries that public requests cannot reliably schedule. Check original causes in diagnostics and the absence of credentials in structured observations, including batches and recovery.

#### Exit criteria

The five paths work together from clean startup and after same-version restart. All critical scenarios have evidence, the examples and contracts match the running version, and the combined checks and independent assessments below are complete.

#### Relation

There are no other deliveries. Identity and ownership precede discovery and run access. Discovery precedes activation. Assignment needs the run lifecycle, and final monitoring checks need both kinds of run. Keep edits sequential because the steps share daemon assembly, persistence, test fixtures or public contracts. Independent package checks and isolated public cases may run concurrently. Serialize generation, repository-wide formatting and timed checks on the shared tree.

#### Risks

- **CRITICAL:** A sibling acts on another session or a credential appears in recorded tool data. Exercise cross-owner requests and inspect stored observations and public summaries.
- **CRITICAL:** A failed or repeated request changes durable work twice or leaves a usable unaccepted session. Check transaction failures, races and restart against the same state directory.
- **HIGH:** A native command becomes a task or receives altered arguments. Check exact command delivery and refusal alongside ordinary absolute-path tasks and native echo matching.
- **HIGH:** A reload or list refresh hides work or loses the journal. Check live streams and pinned history independently of catalog and list membership.

## Test Strategy

Run focused checks after each behavior and repeat affected checks after integration or corrections. Where an intermediate result lacks deterministic evidence, assess the uncovered behavior independently before relying on it if the consequences warrant it, always for risks of serious harm.

On the combined tree run `task fmt`, review `task fix_dry_run` and apply applicable fixes, then run `task lint`, `task test`, `task check` and `task build`. Verify generated artifacts against their sources. Compare `task check` wall time to the baseline under equivalent conditions; remove or justify growth above 10%. Check race results, combined coverage and any skipped cases.

First assess end-to-end behavior independently across all changes from `9c83b73`, including new files and interactions with unchanged paths. Resolve findings and recheck affected behavior. Then have a different independent reviewer assess the resulting code, tests and documentation against the project rules and design. Neither reviewer authors the changes. Repeat affected checks and assessments after corrections. Exclude unrelated changes.

## Dependencies and Resourcing

Use the project's Go toolchain, Task, Git, SQLite, Node and the declared TypeSpec and Go generators. Terminal scenarios require tmux and a pseudo-terminal. Controlled peers replace external CLIs for repeatable checks. No real model requests are required.

## Project Definition of Done

One integrated version satisfies UNT.01 and passes the combined checks. Documentation explains clean setup, explicit client registrations, workflow authoring, recovery and monitoring. Evidence distinguishes Subfleet behavior from client configuration and model behavior.

## Assumptions

No additional assumptions. Client tool availability is the [documented prerequisite](prd.md#open-questions), not a claim about every installed CLI.

## Open Questions

None.

## Standards Deviations

None planned.

## References

- [Problem](problem.md) - affected users and scope.
- [Requirements and scenarios](prd.md) - acceptance criteria.
- [Technical solution](solution.md) - design decisions and limits.
- [Project checks](../../../../../Taskfile.yml) - build and verification commands.
