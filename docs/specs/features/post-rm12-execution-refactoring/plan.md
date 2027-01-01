# Delivery Plan: Post-RM12 Managed Execution, Stop, and Driver Lifecycle Refactoring (RM26)

Incremental transition plan implementing [architecture.md](architecture.md) for the eight active/shifted seams audited from [proposal.md](proposal.md) (`FND.18`, `FND.20`, `FND.28`, `FND.30`, `FND.34`, `FND.37`, `FND.41`, `FND.43`; `FND.31` verified already resolved and excluded), preserving external behavior except for the documented `FND.28` and `FND.41` corrections, public contracts, and existing SQLite session data.

## Key definitions and abbreviations

- **Baseline checks**: Pre-edit runs of `task build-web`, `task lint`, and `task check` (recording wall-clock duration and combined coverage) used as the regression reference.
- **Hot writer statements**: The three serialized SQLite writer lookups switched off `task_owners` (`activity/call.go`, `taskroot/guard.go`, `execution/checkout_guard.go`).
- **Committed state**: The SQL-committed conversation and controls `chat.State` returned directly by `ManagedRepository` (`ReserveResult` / `ChangeResult`), excluding post-receipt correction-head reload.
- **Fault-owned facts**: Live unpersisted `chat.Fault{ID, Version, Diagnostic}` overlaid onto a matching persisted `chat.State` without replacing controls or Stop state.

## Delivery Strategy

See [architecture.md](architecture.md) sections **Evolution, Compatibility, and Transition** and **Architectural Goals and Constraints**. All refactoring steps ship as one delivery unit (`UNT.01`) on branch `refactor/rm26-execution`, committed in verified incremental slices where every commit compiles, passes `task lint`, and passes targeted unit/integration tests before the next slice begins.

## Main Changes

1. **Step 1 (`FND.30`) — Task ancestry consolidation and writer query-plan hardening**: Consolidate upward and downward task-ancestry CTEs in `internal/repository/taskroot` and move `activity/call.go`, `taskroot/guard.go`, and `execution/checkout_guard.go` off fleet-wide `task_owners` scans onto PK-indexed `OwnerLineageCTE`.
2. **Step 2 (`FND.37`, `FND.41`, `FND.43`) — Driver lifecycle, evidence barrier, Pi identity/idle, and managed instruction composition**: Add `RefreshEvidence` for managed ACP (retiring `errRetryDenied`), share Pi session UUID allocation and `get_state` idle/identity checks across launch/submission while preserving distinct managed vs delegated rules, and centralize managed instruction composition in `usecase/execution` (`ComposeGuidance` / `Input.CombinedGuidance()`).
3. **Step 3 (`FND.28`, `FND.34`) — Committed managed state, narrow live fault overlay, and single-source Stop attribution**: Add forward migration `042_managed_stopped_by.sql`, return `ReserveResult` / `ChangeResult` with committed `chat.State` (retiring `Receipt.CommittedSteeringRevision`), replace whole-state faults with narrow `chat.Fault.Overlay`, return committed state from applied stateless catalog refresh, and propagate persisted `managed_attempts.stopped_by` across Stop settlement, Web chat responses, and timeline queries.
4. **Step 4 (`FND.18`, `FND.20`) — Shared execution lifecycle primitives and Stop policy separation**: Extract shared factual predicates (`HasRetainedWork`, `Settlement.Outcome()`), `DriverEvent` classification helpers, and bounded `interruptHandle` in execution; move branch Stop policy (`ApplyOperations`, `PlanFence`, `ClassifyOperation`, `CanReleaseExclusions`, `CanClearStartupRetention`) and domain predicates (`chat.State` stop/release helpers) out of `repository/execution/stop.go` and `lifecycle.go` while preserving transactional atomicity across both interactive `StopRepository` callbacks and transaction-local `lifecycle.StopStore`.
5. **Step 5 — Documentation sync and baseline verification** (completed at `31150a05`).
6. **Step 6 (`DEC.06`, `DEC.10`) — Indexed `VerifyRegistration` and shared Pi `!isCompacting` guard**: Switch `internal/repository/registration/orchestrator.go` (`verifyOrchestrator`) off `task_owners` onto PK-indexed `taskroot.OwnerLineageCTE` with writer/reader query-plan tests, and move `isCompacting` into shared `nativeState.checkIdle` in `internal/infra/driver/pi/submission/get_state.go` with unit, integration, and E2E coverage for delegated Pi cold resume.
7. **Step 7 (`DEC.03`) — Extract archive/delete/auto-archive and summary policy into `usecase/lifecycle`**: Move `LineageFact` into `internal/domain/branch`, move batch admission, finalization eligibility, owner-wide Stop conflict, `branch.PlanFence`/`HoldForStop`, drain verification, post-rollback auto-archive skip, and project summary counting into `internal/usecase/lifecycle` using transactional `lifecycle.Store` callbacks for mutations and a returned snapshot for summaries, and narrow `repository/lifecycle` and `repository/execution/lifecycle.go` (`ReadLifecycleRoot`, `WriteLifecycleFence`) to pure transactional persistence.
8. **Step 8 — Final combined verification**: Re-run full `task fmt`, `task fix_dry_run`, `task lint`, timed `task check` (coverage >= 90%, wall time within +10% of 54s baseline), `task check-race`, and independent behavioral and code-quality assessments over the expanded diff.

## Entities and Invariants

See [architecture.md](architecture.md) sections **Data Models**, **Programming Interfaces**, and **Key Behavior**.

## New Folders and Components

See [architecture.md](architecture.md) section **Folder structure**. No new top-level packages or layers are created; focused files (such as `internal/repository/taskroot/ancestry.go`, `internal/repository/sqlite/migrations/042_managed_stopped_by.sql`, and shared lifecycle helper files inside `internal/usecase/execution` and `internal/domain/branch`) are added within existing packages.

## Backward Compatibility

See [architecture.md](architecture.md) section **Evolution, Compatibility, and Transition**. Internal Go interfaces, mocks, and SQLite schema have no backward-compatibility requirement beyond preserving all existing SQLite session, conversation, history, work-stage, and Stop data in place via forward migration `042_managed_stopped_by.sql`. External APIs, MCP tools, CLI, and driver wire protocols remain preserved (with the two documented committed-state corrections under `FND.28` and the delegated Pi cold-resume refusal during compaction under `DEC.10`).

## Order of Work

Execution runs sequentially in one isolated Git worktree (`/tmp/subfleet-rm26-exec-refactor`, branch `refactor/rm26-execution`) so every step builds cleanly on the preceding verified commit without contending on shared Go build/test caches, mock generation, or overlapping execution files:

1. **Step 0 (Baseline)**: Run `task build-web`, `task lint`, and `task check` before any code edit to capture baseline coverage, test pass state, and `task check` wall-clock duration.
2. **Step 1 (`FND.30`)**: Independent repository-layer SQL consolidation and writer `EXPLAIN QUERY PLAN` tests. Depends on Step 0. Commit after verification.
3. **Step 2 (`FND.37`, `FND.41`, `FND.43`)**: Execution driver contracts and Pi/ACP driver cleanup. Depends on Step 0 (independent of Step 1's repository files; sequenced after Step 1 for clean working-copy isolation). Commit after verification.
4. **Step 3 (`FND.28`, `FND.34`)**: Migration `042_managed_stopped_by.sql`, committed `ManagedRepository` results, narrow `chat.Fault`, `live`/`webmonitor` overlay, and single-source managed `stopped_by` propagation. Depends on Step 2 (shared edits in `usecase/execution/chat_actor.go` and `chat_events.go`). Commit after verification.
5. **Step 4 (`FND.18`, `FND.20`)**: Shared execution lifecycle primitives and Stop policy separation across `domain/{execution,chat,branch}`, `usecase/execution`, and `repository/execution/{stop,lifecycle}.go`. Depends on Step 2 and Step 3 (builds on `RefreshEvidence`, `ChangeResult`, and `StoppedBy` in `stop.go`, `chat_events.go`, and `driver_event.go`). Commit after verification.
6. **Step 5 (Completed at `31150a05`)**: Initial RM26 docs sync, full verification suite, and cleanup pass.
7. **Step 6 (`DEC.06`, `DEC.10`)**: `VerifyRegistration` upward lineage + Pi `!isCompacting` check + E2E case. Depends on Step 5. Commit after verification.
8. **Step 7 (`DEC.03`)**: `domain/branch.LineageFact` + `usecase/lifecycle` transactional callback policy extraction + `repository/lifecycle` and `repository/execution/lifecycle.go` thinning. Depends on Step 6 (sequential in single worktree). Commit after verification.
9. **Step 8 (Final Verification)**: Full `task fmt`, `task fix_dry_run`, `task lint`, timed `task check`, `task check-race`, and independent behavioral + code-quality assessments over the expanded changes (`31150a05..HEAD`).

### Delivery Boundaries

All eight steps ship together as a single delivery unit (`UNT.01`), because internal interface, mock, migration, and documentation updates belong to one cohesive RM26 branch landing together without partial states on `master`.

## Overengineering and Overspecification Considerations

- **Sequential single-worktree execution**: Steps 1 and 2 touch disjoint files, and running them sequentially inside one worktree avoids duplicate worktree build/web-dist setup and merge overhead while keeping each slice small, auditable, and cleanly committed.
- **Combined cohesive slices**: Grouping `FND.41` + `FND.43` + `FND.37` (Step 2), `FND.28` + `FND.34` (Step 3), and `FND.18` + `FND.20` (Step 4) avoids editing the same high-churn files (`chat_actor.go`, `chat_events.go`, `stop.go`, `repository/execution/chat.go`, `pi/launch/managed_bridge.go`) across multiple rounds and avoids regenerating mocks twice for the same interface file.
- **Overspecification boundary**: Exact unexported helper names, SQL alias formatting, mockgen command invocations, and internal test table layouts are left to the implementer of each step within the boundaries in [architecture.md](architecture.md).

## Deliveries

### Unit UNT.01: Complete RM26 Internal Refactoring

#### Goal

Deliver all eight active/shifted RM26 structural refactorings (`FND.18`, `FND.20`, `FND.28`, `FND.30`, `FND.34`, `FND.37`, `FND.41`, `FND.43`) matching [architecture.md](architecture.md) with zero unintended external behavior drift and full preservation of existing SQLite session data.

#### Behavior

- **Operator HTTP / SSE / Web Workbench**: Identical wire contracts and behaviors across task list, task detail, history timeline, Stop scope preview/admission/receipts, archive/delete confirmation, workspace project registration wakes, and model refresh — plus the two documented `FND.28` committed-state corrections (same-version live faults no longer mask independently updated controls/Stop exclusions; applied stateless model refresh returns the committed revision).
- **MCP tools & delegated execution**: Except that delegated Pi cold resume refuses a compacting session (`DEC.10`), preserve session start/send/wait/status/stop, automatic delivery, unread-result protection, parent-vs-user Stop attribution, and delegated ACP retries.
- **Managed drivers (Pi, ACP, Codex)**: Identical wire messages, tool filtering, resume verification, ACP non-replay guarantee, Pi guidance file contents, ACP native vs fallback `<system_instructions>` blocks, and Codex split `developerInstructions` + `additionalContext`.
- **SQLite upgrades**: Populated pre-`042` databases upgrade cleanly in place with all sessions, attempts, events, cursors, receipts, and Stop fences preserved and historical stopped managed attempts retaining `'user'` attribution.

#### Work

- **Step 1 (`FND.30`)**:
  - `internal/repository/taskroot/ancestry.go` (new), `projection.go`, `guard.go`
  - `internal/repository/activity/write.go`, `call.go`
  - `internal/repository/execution/checkout_guard.go`
  - `internal/repository/inspection/task_activity.go`, `webmonitor.go`
  - Writer `EXPLAIN QUERY PLAN` integration tests (using writer connection with temp guard tables) + existing scoped read-plan tests.
- **Step 2 (`FND.37`, `FND.41`, `FND.43`)**:
  - `internal/usecase/execution/driver_event.go`, `driver_contract.go`, `chat_handle.go`, `chat_events.go`, `chat_actor.go`, `transitions.go`
  - `internal/infra/driver/acp/submission/retry.go`, `managed.go`
  - `internal/infra/driver/pi/launch/rpc_stdio.go`, `managed_bridge.go`
  - `internal/infra/driver/pi/submission/get_state.go`, `managed_session.go`, `managed_steer.go`, `managed_prompt.go`
  - Unit & integration tests covering `RefreshEvidence` (managed non-replay + evidence commit + delegated `RetryInput` intact), Pi UUID resolution & `get_state` qualification, and byte-equivalent instruction delivery across Pi, ACP native/fallback, and Codex.
- **Step 3 (`FND.28`, `FND.34`)**:
  - `internal/repository/sqlite/migrations/042_managed_stopped_by.sql` (new)
  - `internal/domain/chat/chat.go` (add `StoppedBy`, add `Fault` + `Overlay`, retire `Receipt.CommittedSteeringRevision`)
  - `internal/usecase/execution/managed_interfaces.go` (`ReserveResult`, `ChangeResult`, `ChatSignals` using `chat.Fault`), `managed_mock_test.go` (regenerated), `chat.go`, `chat_actor.go`, `chat_commands.go`, `chat_events.go`, `orchestrator_catalog.go`, `stop.go`
  - `internal/usecase/live/service.go` (`map[string]chat.Fault`)
  - `internal/usecase/webmonitor/interfaces.go`, `tasks.go`, `checkouts.go`, `task_stream.go`, `steering.go` + regenerated mocks
  - `internal/repository/execution/chat.go`, `receipts.go`
  - `internal/repository/inspection/tasks.go`, `task_activity.go`
  - `internal/controller/web/commands.go`
  - Unit, integration, migration, and E2E tests covering pre-`042` upgrade, committed revision on actor/stateless refresh, `Replayed` vs `Registered` creation wakes, same-version fault + Stop hold non-masking, and persisted Stop attribution across chat, timeline, and Stop member receipts (including close-failure and standalone-action edge cases).
- **Step 4 (`FND.18`, `FND.20`)**:
  - `internal/domain/execution/turn.go` (`HasRetainedWork`, `Settlement.Outcome()`)
  - `internal/domain/chat/chat.go` (`StopPreparing`, `HasStoppableWork`, `NeedsRelease`, `RetainedCleared`)
  - `internal/domain/branch/scope.go` (and sibling policy file if split for readability: `ApplyOperations`, `PlanFence`, `ClassifyOperation`, `CanReleaseExclusions`, `CanClearStartupRetention`)
  - `internal/usecase/execution/driver_event.go` (factual classification helpers + `Acknowledge`), `interfaces.go` (`StopRepository` transactional callbacks), `repository_mock_test.go` (regenerated), `release.go`, `stop.go`, `transitions.go`, `chat_actor.go`, `chat_events.go`
  - `internal/repository/execution/stop.go`, `lifecycle.go`, `checkout.go`
  - Unit & integration tests covering domain branch policy, interactive Stop transactional revalidation/overlap/retention/startup recovery, archive/delete lifecycle seam, and bounded interrupt/drain behavior.
- **Step 5 (Docs & Verification)**:
  - `docs/roadmap.md`, `docs/arch.md` (only sections affected by updated internal ownership/contracts), `docs/specs/features/post-rm12-execution-refactoring/proposal.md` (if needed to link architecture/plan without losing history).

- **Steps 6–8**: Complete the registration and Pi changes, lifecycle policy extraction and combined checks described in [Main Changes](#main-changes), in [delivery order](#order-of-work).

#### Requirements for the performer

- Go 1.27 proficiency with Clean Architecture, `ifaceguard` strict consumer-owned interface assertions, `exhaustruct_v5`, `samber/mo`, `encoding/json/v2`, and `mockgen` regeneration.
- SQLite query-plan analysis on `modernc.org/sqlite` (writer connection with temp guard tables) and forward Goose migration testing.
- Strong discipline on Go concurrency, actor event ordering, Stop drain races, and TDD (`docs/guidelines/go-testing.md`).

#### Verification

- **Per-step verification**:
  - Step 1: `go test ./internal/repository/taskroot/... ./internal/repository/activity/... ./internal/repository/execution/... ./internal/repository/inspection/...` (both `!integration` and `-tags=integration`) + `task lint`.
  - Step 2: `go test ./internal/usecase/execution/... ./internal/infra/driver/...` (both `!integration` and `-tags=integration`) + `task lint`.
  - Step 3: `go test ./internal/domain/chat/... ./internal/usecase/execution/... ./internal/usecase/live/... ./internal/usecase/webmonitor/... ./internal/repository/sqlite/... ./internal/repository/execution/... ./internal/repository/inspection/... ./internal/controller/web/...` (both `!integration` and `-tags=integration`) + affected `tests/` E2E cases + `task lint`.
  - Step 4: `go test ./internal/domain/... ./internal/usecase/execution/... ./internal/usecase/fleet/... ./internal/usecase/lifecycle/... ./internal/repository/execution/... ./internal/repository/lifecycle/...` (both `!integration` and `-tags=integration`) + affected `tests/` E2E cases + `task lint`.
  - Step 6: Check indexed registration on reader and writer, Pi idle qualification, pipe confirmation and the compacting cold-resume E2E case.
  - Step 7: Check lifecycle admission, rollback, drain and summary policy with unit tests and repository integration tests, including execution and app wiring.
- **Combined full verification (Step 5 baseline, repeated through Step 8)**:
  - `task fmt`
  - `task fix_dry_run` (analyze and apply safe fixes if any)
  - `task build-web` (if needed to ensure embedded assets are fresh)
  - `task lint` (`nilness`, `golangci-lint` default + `integration`, `ifaceguard`, `govulncheck`, Web lint/typecheck)
  - `task check` (full Go unit + integration + `tests/` E2E suite, combined coverage >= 90%, wall-time <= +10% vs Step 0 baseline)
  - `task check-race` (full unit + integration + E2E with `-race`)
  - Independent behavioral assessment, independent code-quality assessment, and independent simplification audit over the cumulative diff from `master` to `HEAD`.

#### Exit criteria

- Every step committed cleanly on branch `refactor/rm26-execution` in `/tmp/subfleet-rm26-exec-refactor` with clean working tree.
- Zero regressions across `task lint`, `task check` (coverage >= 90%, wall time within baseline budget), and `task check-race`.
- Zero unresolved blocking or strongly recommended findings from independent behavioral, code-quality, and simplification reviews.
- `docs/roadmap.md` reflects `RM26` status `Implemented` with links to proposal, architecture, and plan.

#### Relation

- **Edit dependencies**: Step 0 -> Step 1 -> Step 2 -> Step 3 -> Step 4 -> Step 5 -> Step 6 -> Step 7 -> Step 8 (Steps 1 and 2 have no code overlap, sequenced to avoid worktree/cache contention; Steps 3 and 4 directly depend on earlier execution/driver contract commits).
- **Check conflicts**: All commands run inside `/tmp/subfleet-rm26-exec-refactor` sharing Go build/test caches and embedded `internal/controller/web/dist`; run checks strictly sequentially per step (no concurrent `go test` / `task lint` in the same worktree).

#### Risks

- **RSK.01 (HIGH)**: Behavioral drift in managed/delegated Stop drains or actor concurrency (Steps 3–4). **Mitigation**: Preserve exact event ordering and actor loops; run full `tests/` E2E suite and `task check-race` plus independent behavioral review.
- **RSK.02 (MEDIUM)**: Mock generation or `ifaceguard` / `exhaustruct_v5` failures across interface updates (Steps 3–4). **Mitigation**: Regenerate mocks via `go generate` immediately when changing interfaces and run `task lint` after every step.
- **RSK.03 (MEDIUM)**: Unexpected SQLite planner choice on upward CTEs (Step 1). **Mitigation**: Assert `EXPLAIN QUERY PLAN` directly on the pinned `modernc.org/sqlite` writer connection with temp guard tables active.
- **RSK.04 (LOW)**: `task check` wall-time inflation from heavy new integration tests. **Mitigation**: Keep new tests signal-driven with zero fixed sleeps and compare final wall time against Step 0 baseline.

## Test Strategy

- **Unit tests (`!integration`)**: Domain predicates (`domain/execution`, `domain/branch`, `domain/chat`), `ComposeGuidance` / `Input.CombinedGuidance`, ACP `RefreshEvidence` retry barrier, Pi `resolveSessionID` / `checkIdle`, narrow `chat.Fault.Overlay`, Stop policy callbacks and attribution precedence.
- **Package integration tests (`-tags=integration`)**: Pinned-SQLite `EXPLAIN QUERY PLAN` writer checks (`FND.30`), pre-`042` database migration upgrade (`FND.34`), `ReserveChat`/`ChangeChat` committed state + `Replayed`/`Registered` flags (`FND.28`), transactional `StopRepository` & `lifecycle.StopStore` (`FND.20`), Pi/ACP driver integration suites (`FND.37`/`FND.41`/`FND.43`).
- **End-to-end tests (`tests/` via `itestkit`)**: Full daemon wiring verification for delegated Pi cold-resume refusal during compaction and the two observable `FND.28` committed-state corrections (if not already covered end-to-end: applied stateless model refresh returning committed revision, and non-masking live fault behavior / Stop attribution end-to-end).
- **Independent verification**: Post-implementation behavioral review (no drift outside the explicit `FND.28` and `DEC.10` corrections), code-quality review (Go conventions, comments, `ifaceguard`, Clean Architecture), and simplification audit across the full branch diff.
- **Remaining limits**: Live external LLM provider calls (`agy`, real `pi`/`codex` models) are out of scope per `docs/guidelines/go-testing.md`; driver tests use deterministic test fixtures and fake processes.

## Dependencies and Resourcing

- No new Go or npm dependencies. Uses existing workspace toolchain (`go`, `task`, `golangci-lint`, `ifaceguard`, `mockgen`, `nilness`, `govulncheck`, Node/npm for embedded Web bundle).

## Project Definition of Done

- All code and tests formatted (`task fmt`), modernized (`task fix_dry_run`), linted (`task lint`), verified with coverage (`task check`), and race-checked (`task check-race`).
- `docs/roadmap.md` updated to mark `RM26` `Implemented` and link `[proposal]`, `[architecture]`, `[plan]`.
- Existing SQLite session data upgrade verified by automated migration test.

## Assumptions

- `task build-web` succeeds in `/tmp/subfleet-rm26-exec-refactor` to populate embedded `internal/controller/web/dist` required by Go compilation and tests.
- All baseline tests on `master` (`13eaedae`) currently pass without pre-existing failures. Verified immediately in Step 0.

## Open Questions

No open questions remain.

## Standards Deviations

No deviations from `docs/guidelines/go-backend.md`, `docs/guidelines/go-testing.md`, `docs/guidelines/documentation.md`, or Clean Architecture rules.

## References

- [proposal.md](proposal.md) — Original RM26 scope and finding list
- [architecture.md](architecture.md) — Approved target architecture and decisions (`DEC.01`–`DEC.10`)
- [docs/guidelines/go-backend.md](../../../guidelines/go-backend.md) — Go backend architecture, `ifaceguard`, and coding conventions
- [docs/guidelines/go-testing.md](../../../guidelines/go-testing.md) — Testing, mocking, E2E, and wall-time rules
