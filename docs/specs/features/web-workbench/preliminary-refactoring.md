# Architecture: RM11.1 Execution and history refactoring before Workbench

**Status: implemented; final acceptance pending.** This is a separate prerequisite for [RM12](../../../roadmap.md#rm12planned-subfleet-web-workbench-for-managed-orchestrator-execution-and-fleet-supervision). Accept it against the existing delegated execution path before implementing managed chats. See the [original implementation plan](preliminary-refactoring-plan.md) for the transition and verification steps.

## Architectural Goals and Constraints

- Preserve existing public behavior, including delegated steering, workflow ownership, monitoring and restart recovery. Correct [ISS.05](../../issues/cold-session-workflow-append/problem.md) without weakening stale-write detection.
- Give each executable conversation one authority for admission, transitions and recovery. Keep independent conversations concurrent.
- Separate the rules of delegation from the mechanics of running a CLI. A new way to direct a conversation must not require a second execution engine.
- Keep the existing daemon, SQLite, driver families and operator interfaces. No Workbench functionality or placeholder APIs in RM11.1.

## Key definitions and abbreviations

- **Registration:** an identity that owns delegated work. It may exist without an executable conversation.
- **Conversation:** durable work that can span several process lifetimes and successive instructions.
- **Attempt:** an admitted operation that may be refused, interrupted or delivered. It is not necessarily an accepted turn.
- **Execution revision:** the version checked when changing execution state. An **activity cursor** instead identifies how far a reader has followed the history.

## System Context

[RM03](../../../roadmap.md) separated identity and status queries from execution. Before RM11.1 the remaining `session` packages combined delegated input, process control, live observation and history ordering. An independently recorded workflow event could invalidate a pending resume even though execution state did not change. The [ISS.05 reproduction](../../issues/cold-session-workflow-append/problem.md#evidence) demonstrates the consequence.

RM12 introduces a second kind of conversation, not just another CLI. A managed root can open without sending a prompt. An external orchestrator may have a workflow but no process managed by Subfleet. Neither should be modeled as a delegated child.

## Solution Overview

RM11.1 split `domain/session`, `usecase/session` and `repository/session` by responsibility. Pure domain operations propose a transition. The execution owner orders it against other commands, commits the resulting facts, and only then publishes the new state or authorizes the next effect. A worker performs blocking driver I/O while the actor continues to process observations and cancellation.

History records what happened, not who may execute next. Workflow and execution changes contribute to the same readable history without advancing one another's concurrency checks.

## Components

- **Execution** owns the active attempt, process lifetime, admission, ordered commits, interruption, release and recovery. It consumes driver capabilities and does not infer a delivery decision from process reuse.
- **Delegation** determines how a candidate instruction becomes an accepted prompt, how queued native steering is confirmed and which result a parent can observe. It cannot write to a driver or store.
- **Identity, catalog and workflow** own credentials, permitted launch selection and run transitions respectively. Protect selected launch artifacts against pruning until durable handoff. The execution actor does not own catalog maintenance.
- **Live observation** supplies transient faults, attachment hints and change signals. Readers combine them with committed records; a wakeup is neither a result nor a command.
- **Activity and inspection** order facts and serve reads independently of actor residency. A workflow update does not need a process or actor to become visible.

## Component diagram

Runtime calls for existing delegated work, not Go imports. Each originating store records its activity within its own transaction.

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
  M["Verified MCP calls"] -->|Delegated command| E["Execution"]
  M -->|Run command| W["Workflow"]
  E -->|Authorized input| D["Driver"]
  E -->|Commit transition| S["Execution store"]
  W -->|Commit run| R["Workflow store"]
  S -->|Record reference| A["Activity history"]
  R -->|Record reference| A
```

## Overengineering and Overspecification Considerations

One actor per resident conversation does not require an actor per registration, a global scheduler, a generic event bus or an engine per caller. Do not split a single commit across services reacting to notifications. Keep related operations within one owner.

## Folder structure

Ownership under `internal/` after RM11.1. The former session packages have no parallel writers or compatibility aliases.

| Package | Change and responsibility |
| --- | --- |
| `domain/execution` | New. Common attempt and turn transitions, terminal outcome precedence, uncertainty and continuity. |
| `domain/delegation` | New. Delegated identity and parentage, prompt and steering decisions, parent-visible result rules. |
| `usecase/execution` | New. Single execution authority, actor and worker, driver contracts, admission and restore. |
| `usecase/live` | New. Transient observation state and coalesced notifications for multiple producers and readers. |
| `usecase/orchestrator`, `catalog`, `workflow`, `status`, `mcp` | Existing. Workflow publishes after commit; MCP no longer appends a copy to session history. |
| `repository/execution` | New. Conversation, launch, attempt and result persistence with conditional writes. |
| `repository/registration` | New. Registration, verifier, ownership and local numbering. |
| `repository/activity` | New. Ordered activity references for originating stores, not a second copy of their business state. |
| `repository/inspection` | New. Read-only projections across stored facts for existing readers. |
| `repository/workflow`, `sqlite` | Existing. Run storage and transaction infrastructure respectively. |
| `infra/driver/*`, `app` | Existing. All four driver families implement Execution ports; the app wires their dependencies. |

**Deferred to RM12:** `domain/chat` for the editable queue, pause, targeted Steer and next-turn settings; `domain/branch` for tree membership and confirmation rules; `usecase/fleet` for multi-target Stop coordination; `usecase/workbench` for operator commands. Fleet will request exclusion through Execution, never maintain a second admission decision. No empty packages for these responsibilities in RM11.1.

## Data Models

- Execution owns a stable conversation identity, admitted attempts, accepted prompt numbers and outcomes. A handle generation identifies a process lifetime, not a turn. Preserve the prior accepted result when a candidate is refused.
- Delegation associates the conversation with its owning registration and owner-local address. A global ID alone is not authorization.
- Workflow owns run identity, revision and canonical events. Activity references committed facts in a stable order. Execution revisions, workflow revisions and reader cursors have independent meanings.

## Programming Interfaces

Declare each port at its consumer. Execution implements the delegated commands required by MCP and consumes launch selection, guidance, driver and persistence ports. Drivers implement the contracts owned by Execution, including separate optional capabilities for retained resources. Live implements narrow observation ports consumed by publishers and readers. Keep transaction-local collaboration inside repositories.

Drivers, Catalog and Workflow implement ports declared by Execution, which implements the MCP command port. [Application wiring](../../../../internal/app/service.go) supplies Inspection for owner-local reads and Live to both publishers and readers. It restores Execution before serving requests.

## Contracts

Keep MCP, Operator API, web stream, CLI and configuration behavior unchanged apart from ISS.05. Preserve the meaning of delegated Send, status, wait and single-target Stop. A driver reports observations and requests authorization before irreversible effects; the execution owner decides whether the attempt remains eligible. Protocol-specific evidence and retry classification stay in the driver or profile.

## Key Behavior

- Start tracks a selected launch through preparation, then reserves the session, first attempt and optional assignment together. Send admits a distinct attempt before slow resume or submission. A refused candidate can leave its prompt number available for reuse, never its attempt ID.
- Check the handle generation and relevant attempt before authorizing an effect. A retry belongs to the running turn, not a pending steering candidate. Recheck Stop and shutdown after a barrier commit. A late completion cannot reactivate a cancelled attempt.
- Commit before acknowledging a durability barrier. A failed write cannot authorize dispatch. Drain valid terminal observations before synthesizing a stopped result. Never replay a possibly delivered input to repair a history conflict.
- Workflow selects which events appear in conversation history. A replacement contributes only the replacement event, not the successor's activation. Commit each selected activity reference in the same transaction as the workflow change. If the reference cannot be recorded, roll back the change. Post-commit presentation or notification failures cannot undo it.
- Use execution revision and attempt identity for write faults and stale execution checks. Use activity order for history bounds, paging and replay. A history-only change must neither cause an execution fault nor conceal a real one.

## Configuration

No new user settings, configuration sections or launch choices. Preserve reload behavior, depth and grants, existing saved launch decisions and driver-specific configuration.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

Keep SQLite writes short. Do not hold registry or admission locks across process I/O, Git, user waits or network delivery. Slow history readers must not delay execution.

### Security

Preserve verified ownership, delegated session isolation, host file protections and listener boundaries. No new control surface or credential exposure.

### Reliability and Observability

Restore outstanding attempts and retained resources before accepting new work. Preserve full diagnostics for operators and existing minimal MCP responses. Publish durable changes after commit and surface failures even when a write did not advance history.

## Evolution, Compatibility, and Transition

[Forward migrations](../../../../internal/repository/sqlite/migrations) 006–008 initialize execution revisions, replace existing workflow copies with validated references at their original positions and reconstruct attempts from saved evidence. They do not invent entries for missing legacy copies.

**Acceptance boundary:** the existing product must work independently of RM12. Preserve saved sessions, workflow history and observable ordering across the storage transition. Do not keep duplicate writers or require old binaries to understand a new schema.

- Verify real delegated start, follow-up, steering, Stop, status and wait through public entry points. Cover idle release, cold resume, driver loss, retained terminal recovery and shutdown.
- Reproduce both orderings of ISS.05 with real SQLite. Require one delivered follow-up, one occurrence of the workflow event, the previous result intact and no spurious fault. Separately prove that an actual stale execution write is still rejected.
- Check history readers, live updates, fault visibility, reload and authorization. Preserve existing end-to-end assertions, covering both rollback on mandatory reference failure and durable workflow success despite optional presentation failure.
- Verify import direction, driver conformance and race-enabled project checks. The [RM12 draft](solution.md) extends these contracts only after acceptance.

## Architectural Decisions

- **DEC.01:** Establish the shared execution and history boundaries first. Adding a second conversation model before changing these owners would bind new persistence, recovery and stream behavior to the wrong invariants.
- **DEC.02:** Share execution mechanics, not caller policy. Two engines would duplicate acceptance, cancellation and recovery decisions; a single role-switched model would couple unrelated rules.
- **DEC.03:** Defer managed-only components until their actual callers exist. The prerequisite is independently testable on the current product.

## Architecture Risks

- **HIGH:** An irreversible write escapes cancellation or is repeated after restart. Check actual provider deliveries with controllable peers, not just displayed state.
- **HIGH:** History conversion hides an earlier result or changes replay order. Compare existing and migrated sessions, workflow events and reader cursors before accepting the transition.

## Trade-off/technical debt

The extra ownership boundaries require explicit mapping. They are justified where identity, execution and observation change independently. Do not create a package per database table or move code merely to reduce file counts.

## Assumptions

One local daemon owns execution and its SQLite state. RM11.1 needs independent acceptance, not necessarily a separate product release.

## Open Questions

No open scope decisions. The [implementation plan](preliminary-refactoring-plan.md) covers storage conversion, contract changes and verification.

## Standards Deviations

None proposed.

## References

- [Current architecture](../../../arch.md) and [MCP contract](../../../mcp-contract.md)
- [Issue register](../../issues/issues.md) and [delegated workflow coverage](../../../../tests/cases/workflows/delegated.jsonc)
- [Workbench requirements](prd.md) and [scenarios](scenarios.md) for the downstream feature
