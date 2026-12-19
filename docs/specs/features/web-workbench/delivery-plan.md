# Delivery Plan: RM12 Web Workbench

Implement the approved Web Workbench as one change to Subfleet. Sources below are relative to docs/specs/features/web-workbench/.

## Key definitions and abbreviations
See terms.md. RM11.1 is accepted. A step contains one or more verified local commits, not a separate release.

## Delivery Strategy
See solution.md, Rollout and Data Migration.

## Main Changes
Manage conversations from the browser, observe external work without granting control, supervise descendants and review the right checkout.

## Entities and Invariants
See solution.md, Identity and scope, Command ordering and recovery, Stop is a scoped operation.

## New Folders and Components
See solution.md, Responsibilities and dependencies.

## Backward Compatibility
No backward compatibility. See solution.md for persisted data migration.

## Order of Work
Sequential steps, parallel assignments only where marked.

1. Named managed configuration from both config readers through reload and catalog selection; verify examples, bad reload, empty choices and setup isolation. One developer. Correct stale acceptance status and roadmap.
2. Task browsing, including task outcome cursors, standalone activity references, external workflows and historical owners. One senior developer for durable identity, lineage, query and generated API; then one developer for browser navigation and preferences. Verify paging, read-only scope, direct links and unseen outcomes.
3. Managed bootstrap and continuation through the real MCP bridge. One senior developer for binding, discovery, restart and grant changes. Test conflicting hooks, ownership, nested scopes and restoration.
4. First managed conversation through the generated API, Execution, durable activity and browser. Sequential senior developer assignments for reservation/open and recovery with a fixture peer (including restart after loopback readiness, pre-write ordering, verified call IDs, atomic tool-effect links and execution evidence checks against discovery-only calls), first structured driver integration (Codex), then browser launch, history, copy and reconnect. Verify lost replies, cold resume, stream gaps and failed storage.
5. Follow-ups, FIFO, pause, edit, targeted steering, commands, settings and images. Sequential senior developer assignments for dispatch and receipts, host uploads and input parts, then composer. Test races, two tabs, IME, slow uploads and session-specific evidence.
6. Pi and Antigravity launches and continuation. Two parallel senior developer assignments in separate driver/profile directories, shared wiring integrated sequentially. Repeat tool-first recovery vs discovery with ACP before retry. Verify native fixture transcripts and reject unproven capabilities.
7. Branch and root Stop through Fleet, Execution and web controls. One senior developer for admission, retries, cancellation and settlement; then one developer for confirmation and progress. Race against reservation and settlement, restart, siblings and overlaps.
8. Live evidence, historical actions, current sessions, waits and review. Parallel senior developer assignments for richer action projections and Git/file adapter behind consumer ports, then sequential API integration and browser panels by senior developer. Verify mixed checkouts, revoked reads, wait timeout, navigation and panel isolation.
9. Integrated public scenarios, embedded browser and trusted LAN checks, operational docs and roadmap. One senior developer for cross-feature gaps, developer for docs after evidence. No separate consumer handoff: embedded client ships here.

10. Reconcile shared execution and launch decisions. Three parallel senior developers: cancellation attribution and continuation evidence across live and restored execution; workflow replacement through MCP and Workbench; driver bridge startup, Pi argument parsing and Codex refusal and discovery handling. Verify retained-runtime recovery, tool-first Stop, successor metadata, literal arguments and RPC failures. Review the combined result before final acceptance.
11. Align reader decisions and terminal configuration. In parallel: one senior developer for current attempt, write faults and SQL status across readers; one senior developer for task visibility, settlement classification and server-owned card grouping through the generated client; one developer for `terminal_monitor.theme` in place of `watch.theme` without aliases. Check filters before paging, history and Changes on external calls, group membership across pages, and terminal-only settings. Integrate and verify shared read paths and generated code together.

Early behavioral review on fixed commits of steps 2 through 8 and 10 alongside subsequent work where isolated. Recheck changed paths. Final parallel behavioral review and code quality passes each split by execution/MCP, drivers and web/API including boundary interactions.

### Delivery Boundaries
UNT.01 includes steps 1-11, accepted together.

## Overengineering and Overspecification Considerations
See solution.md. File splits, patch versions and batch sizes remain local choices.

## Deliveries
### Unit UNT.01: Managed workbench
#### Goal
Meet prd.md and scenarios.md using solution.md and conceptual mockup.html.
#### Behavior
Follow all 19 entry-to-result scenarios in scenarios.md; never infer control from visibility.
#### Work
Steps 1-11 cover daemon, clients, generated contract, web and tests. No rejected findings at planning time.
#### Requirements for the performer
Go concurrency, SQLite transactions, native protocols and rendered React verification.
#### Verification
Use temporary databases and external fixture processes with real internal services, public transports and browser; see per-step checks above.
#### Exit criteria
Demonstrate managed continuity, isolated control and read-only external history, with unsupported operations unavailable and diagnostics visible.
#### Relation
Each step consumes the previous integrated revision. Serialize shared generation, web builds, app wiring and full checks. Independent checks use isolated temporary data.
#### Risks
HIGH: duplicate dispatch or wrong-owner control; test receipt replay and ownership races. HIGH: unsupported CLI behavior; require evidence and fail closed.

## Test Strategy
Baseline and final timed task check, task fmt, task fix_dry_run and review, lint, focused unit/integration and public tests, browser checks against embedded build. Include solution.md regression cases. No real model calls without separate permission; report qualification gaps, never claim live support from fixtures.

## Dependencies and Resourcing
Necessary project dependencies authorized, including editor, virtualization, diff and ignore matching libraries. No independent Antigravity token access.

## Project Definition of Done
Combined checks and reviews complete, documentation current, qualification limits recorded, final acceptance requested.

## Assumptions
Installed CLI behavior needs separate qualification per solution.md.

## Open Questions
None for implementation.

## Standards Deviations
None.

## References
problem.md, terms.md, prd.md, scenarios.md, solution.md, mockup.html and preliminary-refactoring.md.
