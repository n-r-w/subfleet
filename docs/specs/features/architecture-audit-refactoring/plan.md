# Delivery Plan: RM11 Go backend refactoring

Resolve the 14 Tier 1 and Tier 2 findings against `387d921` in one delivery. Tier 3 stays out of scope.

## Key definitions and abbreviations

See [definitions](architecture.md#key-definitions-and-abbreviations).

## Delivery Strategy

See [transition](architecture.md#evolution-compatibility-and-transition).

## Main Changes

Replace duplicated policy and projection logic, isolate transport and provider details, and make workflow persistence and session event delivery explicit. See [solution overview](architecture.md#solution-overview).

## Entities and Invariants

See [data models](architecture.md#data-models) and [key behavior](architecture.md#key-behavior).

## New Folders and Components

See [folder structure](architecture.md#folder-structure).

## Backward Compatibility

See [contracts](architecture.md#contracts). No transitional internal APIs.

## Order of Work

1. Establish the baseline before code edits. Record Git state, dependency graph, generated routes, lint results, timed `task check`, coverage and any existing failures. Resolve blockers before comparing results.
2. Retire `internal/utils`. **A** moves the three packages and updates every import, including driver, transcript and integration fixtures. Keep existing behavior in this mechanical pass. **B** then injects home into both file-resolution paths. Check the combined migration before other composition changes.
3. Consolidate independent boundaries in parallel: **C** HTTP admission and Web SSE, **D** setup and hooks, **E** ACP profile cleanup. Generate only the affected outputs during individual edits. Check the integrated tree before reusing app wiring.
4. Simplify monitoring in parallel: **F** Operator/Web fault projection and **G** Watch history and denial handling. Verify together against the unchanged Operator contract. Finish session inspection changes before editing the session lifecycle.
5. **H** moves assignment decisions to ordered turn updates. **I** then replaces workflow observers with explicit MCP delivery, including the repository creation contract. Serialize these changes because they share session fixtures and workflow persistence tests.
6. Synchronize project layout rules, architecture overview and roadmap. Regenerate and verify the combined result. Run independent behavioral and code-quality assessments against the fixed final diff, split by steps 2–3, 4 and 5. Recheck affected interactions after fixes.

### Delivery Boundaries

UNT.01 includes steps 1–6. Intermediate checks protect integration, not separate releases or acceptance points.

## Overengineering and Overspecification Considerations

See [scope limits](architecture.md#overengineering-and-overspecification-considerations). Private helpers, fixture organization and test case grouping remain implementation choices.

## Deliveries

### Unit UNT.01: Backend responsibility boundaries

#### Goal

Meet the [architecture goals](architecture.md#architectural-goals-and-constraints) without changing caller-visible behavior.

#### Behavior

See [key behavior](architecture.md#key-behavior) and [external consumers](architecture.md#system-context).

#### Work

Each assignment includes its callers, affected mocks, fixtures and regression tests. Paths below are relative to `internal/` unless identified otherwise.

- A: `utils` to `pkg` and `testutil`; check both build tags, including root `tests/internal` and `cmd/subfleet`.
- B: `app`, `pkg/fileref`, `usecase/webmonitor` and `usecase/webfile`: replace ambient home lookup without introducing startup failures.
- C: `app`, `controller/http`, `controller/web`, root `api/operator/webapi`: share admission checks but not authority parsing; replace handwritten payloads, retaining framing.
- D: root `cmd/subfleet`, setup controller, use cases and file editors, hook adapters and `usecase/clienthook`: use one client key, keep settings narrow, share command matching and Codex policy, remove the fallback switch.
- E: `infra/driver/acp` and profiles: remove the no-op update decision throughout dispatch.
- F: `usecase/session`, `operator` and `webmonitor` use cases, `pkg/projection/session`: expose faults separately and retain query-time overrides.
- G: `infra/operatorclient`, `usecase/watch`, `controller/watch`: translate errors and history at the adapter, remove unused hints only on this path.
- H: `usecase/session` and `repository/session`: replace context flags with explicit per-update disposition, retaining atomic SQL and independent timestamps.
- I: `usecase/workflow`, `repository/workflow`, `usecase/mcp`, `usecase/session`, `app`: persist and return the same activation event; remove reverse observer registration.

#### Requirements for the performer

Mechanical moves require complete import coverage. Adapter work requires Go code generation and wire-format testing. Session and workflow changes require tracing ordered transactions, actor behavior, failure handling and concurrent mutation outcomes.

#### Verification

- A–B: check both build graphs and file links through grant creation and document navigation, including missing and relative home, absolute paths and CWD-relative paths.
- C: exercise both listeners, default ports, bracketed hosts, forbidden origins, LAN protection and fallback routing. Compare five generated registrations, SSE event names, IDs, patch order, omitted roles and empty arrays.
- D–E: exercise CLI install, dry run and uninstall with fixture files; compare error precedence, mixed-case keys, absent versus empty settings, Pi bypass, third-party hooks, matcher boundaries, direct versus checkpoint restore, and ACP update handling with test processes.
- F–G: verify matching and stale fault sequences, committed failure/outcome, filtering and pagination, Operator hints, Watch numeric arguments and optional values, scope-specific clearing on 403/404 and retained state on other failures.
- H–I: verify ordered acceptance, steering, overlap, terminal and recovery paths against persisted pending/deferred IDs. Compare run and session journals on create, replacement, transition and exit; verify first visits, refusals, lost races, standalone runs, initial assignments and mirror failure semantics.

#### Exit criteria

All paths above retain their baseline behavior. No obsolete imports, callback wiring or duplicate policy remain. Generated outputs reproduce without extra routes or schema changes.

#### Relation

Edits follow steps 2–5, at most three concurrent writers. Keep shared generation, formatting, Web bundle builds and repository-wide checks exclusive. Run focused tests on coherent package sets after dependent edits, not during mock regeneration.

#### Risks

- HIGH: broadened listener access or lost workflow guidance. Compare admission matrices and persisted state, not just response success.
- MEDIUM: silent JSON, CLI or monitoring drift. Compare public payloads, files and error paths with the baseline.

## Test Strategy

Prefer real in-process components and public end-to-end cases with fixture backends. Preserve existing assertions. Run `task generate`, inspect generated changes, `task fmt`, `task fix_dry_run` and apply justified fixes, `task lint`, then timed `task check` with race detection and combined coverage. Investigate failures and remove or justify wall-time growth above 10%. Independent reviews cover cross-step interactions, particularly file references in Web streams and workflow history in Watch. No new behavior is intended, so assess the integrated diff rather than intermediate mechanical states. Document untested paths explicitly.

## Dependencies and Resourcing

Use the existing project toolchain and local test dependencies. No live model calls or credentials required.

## Project Definition of Done

All 14 findings addressed, checks compared with baseline, independent findings resolved, project documentation synchronized, and the complete diff ready for acceptance.

## Assumptions

The daemon's home environment is stable during its lifetime. Verify that normal reload paths do not change it before switching to startup resolution.

## Open Questions

None.

## Standards Deviations

None.

## References

- [Audit](audit.md): scope and deferred findings.
- [Architecture](architecture.md): target responsibilities and contracts.
