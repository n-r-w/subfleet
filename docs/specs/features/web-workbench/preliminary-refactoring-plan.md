# Delivery Plan: RM11.1 execution and history

Implement [the existing scope and architecture](preliminary-refactoring.md) on baseline `e5fea87`. No Workbench implementation.

## Key definitions and abbreviations

Use the architecture's definitions. A cold conversation has no resident actor. CAS means the conditional write rejecting a stale execution revision.

## Delivery Strategy

One delivery, no flags or parallel writers. Use forward Goose migrations before restore. Compare databases created with the prior schema against upgraded reads, including saved selections, workflow replacements and cursor positions. Do not recover absent legacy mirrors by fabricating historical order.

## Main Changes

Separate the three uses of `sessions.last_event_seq`: optimistic execution writes, history position and matching live faults. Replace the MCP-to-session workflow copy with an ordered reference in the originating transaction. Separate delegated decisions from the actor and blocking driver work.

## Entities and Invariants

See architecture, Data Models and Key Behavior. Workflow selects visible changes: one initial assignment, one replacement without the successor activation, no entry for standalone runs. The selected reference is mandatory: a failed insert rolls back the workflow transaction. Post-commit presentation failures cannot roll it back. Activity does not decide visibility. A workflow notification never clears an execution fault.

## New Folders and Components

Use the architecture's Folder structure and Programming Interfaces. The steps below replace the three `session` packages by responsibility. No compatibility aliases.

## Backward Compatibility

Preserve persisted data and existing client contracts. No old-binary support for upgraded databases. The approved failure boundary above replaces best-effort journal duplication.

## Order of Work

0. Record clean revision, dependency graph, baseline lint and timed race-enabled `task check` before edits. Capture pre-migration fixtures and existing failures. No commit for baseline.
1. **Independent execution writes and live observations.** Replace the sequence predicate in session reservation, turn batches and recovery with an execution revision. Allocate history positions in the transaction, not from stale actor snapshots. Extract `usecase/live` from session read and inspection paths; adapt status, wait, verification, operator and web readers. Keep execution responsible for eligibility. Test history-only changes between execution writes, stale execution rejection, subscriptions and fault lifetime. The existing journal remains the only history path until step 2.
2. **Atomic workflow activity and ISS.05.** Move history ordering to `repository/activity` and reads to `repository/inspection`. Convert existing journal entries in order, preserving prompt association and timestamps; resolve mirrored facts to canonical events and validate historical exceptions before removing copies. Replace `usecase/mcp/workflows.go` mirroring, actor queue and cold append together. Wire workflow selection, assignment reservation and execution updates into their originating transactions. Test both commit orders and failure boundaries below. Independently assess this fixed revision before relying on its semantics.
3. **Registration and delegation.** Extract `repository/registration` for verifier, ownership and numbering, retaining a single reservation transaction. Split `domain/session` into common execution transitions and pure delegation policy. Update orchestrator, MCP, status and inspection consumers together. Verify isolation, local numbering, refusal, steering and prior-result visibility. Check the dependency graph before adding new edges.
4. **Single execution authority.** Replace remaining session use case and store with `usecase/execution` and `repository/execution`. Persist attempts separately from accepted prompts; associate faults with revision and attempt. Admit before slow preparation; protect selected artifacts through handoff without holding admission locks across I/O. Order worker completions, Stop, release and recovery through the actor. Migrate pending and retained state, validate saved bindings before serving, and update app wiring, driver imports and generated mocks together. Verify warm/cold cancellation, refusal, restart, shutdown, reload and independent conversation progress. Independently assess this revision before step 5.
5. **Driver effect authorization.** Complete the execution port and actor-side barriers, then adapt Pi, Codex, ACP and tmux including retained resources. Require current authorization for irreversible writes including timed retries; keep protocol evidence and retry classification local. Exercise cancellation, failed commits, terminal drain, stale completions and actual delivery counts with controlled peers. No unguarded fallback path.
6. **Combined acceptance.** Run the full matrix on the final implementation, compare with baseline, inspect imports, startup order and obsolete references. Reconcile architecture, roadmap, issue register and RM12 draft with verified behavior. Close ISS.05 only after the combined proof. No RM12 code.

### Delivery Boundaries

UNT.01 covers steps 1-6. Each step is a verified local checkpoint, not a release. The product must work independently before RM12.

## Overengineering and Overspecification Considerations

Keep the current daemon, SQLite, driver families and operator clients. No scheduler, event bus or duplicate engine. Leave concrete SQL layout, indexes, internal type names and peer synchronization details to the relevant step. Stop if real legacy data cannot be mapped losslessly.

## Deliveries

### Unit UNT.01: Delegated execution with independent history

#### Goal

Meet the architecture's acceptance boundary including ISS.05.

#### Behavior

Parents use the same verified Start, Send, Stop, status and wait operations. A cold resume and workflow change both succeed regardless of order. An actual stale execution write fails. A refused candidate does not replace the previous accepted result. Monitoring remains available without a resident actor.

#### Work

Use the ordered steps above. Keep contract changes, composition and their consumers in the same checkpoint. Group independent driver adaptations only after the common interface is fixed.

#### Requirements for the performer

SQLite transaction and migration work needs understanding of revision checks and replay. Execution changes require Go concurrency, cancellation and recovery expertise. Driver changes require protocol-specific evidence from controllable peers.

#### Verification

Use real SQLite and production application paths; substitute external CLI peers only. Force both ISS.05 orderings with signals, hold the actor through the next write, and assert one delivered input, one visible workflow event, intact previous result and no spurious fault. Separately force a stale write. In `tests/cases/workflows/delegated.jsonc` replace the old mirror trigger with a mandatory-reference failure proving complete rollback, plus a real downstream presentation failure proving committed activation and history survive. No trigger against a dead path. Check replay and reconnect after failure.

#### Exit criteria

All ordered steps pass their focused checks. No obsolete session writers, lost durable facts, duplicate deliveries or hidden write failures. All four driver families conform.

#### Relation

Edits follow step dependencies. Separate driver directories may change concurrently; shared ports, generated outputs and app wiring have a single editor. Serialize repository-wide formatting, generation, web builds and checks. Assess fixed revisions without concurrent workspace edits.

#### Risks

- HIGH: migration changes ordering or drops accepted results. Compare legacy and migrated snapshots, paging, reconnect and recovery.
- HIGH: Stop races with dispatch or retry. Verify peer writes and persisted evidence, not just status.
- HIGH: projection failures masquerade as rollback. Inject faults on both sides of commit and reread canonical state.

## Test Strategy

Run focused unit, integration and public JSONC tests as each slice lands. Use `task fmt`, review `task fix_dry_run` before applying fixes, `task lint` and timed `task check` for verified checkpoints. Investigate flakes and remove or justify growth over 10%. Include any/all wait, owner isolation, retained cleanup, idle expiry, driver loss, saved launch pruning, stream paging and live faults. Independently check behavior after steps 2 and 4 and review behavior and quality across the final storage/reader and execution/driver boundaries. Reuse earlier findings only for unchanged paths.

## Dependencies and Resourcing

Existing Go toolchain, project tasks, SQLite and controlled local peers. No real model calls or new packages.

## Project Definition of Done

Passing checks, resolved assessment findings, updated development documents, verified migration and user acceptance. Preserve public MCP, CLI, configuration, Operator API and web contracts.

## Assumptions

One daemon owns the database. Verify restore precedes new admissions in startup tests.

## Open Questions

None pending for scope or failure semantics.

## Standards Deviations

None proposed.

## References

- [Target architecture](preliminary-refactoring.md): accepted boundaries and acceptance scenarios.
- [ISS.05](../../issues/cold-session-workflow-append/problem.md): original interleaving.
- [Delegated workflow tests](../../../../tests/cases/workflows/delegated.jsonc): public and durable workflow assertions.
