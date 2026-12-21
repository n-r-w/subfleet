# Delivery Plan: ISS.37 (Canonical Subfleet MCP & Backend Isolation) and ISS.38 (Web UI Remote Cold-Load Performance)

This plan covers the implementation and verification of two independent, approved issues delivered together in one cohesive delivery unit with clean per-step local commits:
- **ISS.38**: Pre-compressed static assets (`.br`/`.gz`), RFC 9110 `Accept-Encoding` negotiation, coarse stable vendor chunk splitting, and lazy-loaded File Viewer with chunk-failure recovery.
- **ISS.37**: Canonical driver-boundary MCP `(tool_server, tool_name)` normalization, lossless result handling, driver finality, single server-owned duplicate suppression, compact structured workflow read rows (`workflow_inspect`, `workflow_find`, `workflow_list`), unified structured tool arguments in Web UI, and removal of confirmed shared-layer backend leaks (`fileChange` `changes` parsing and shared config profile rules).

## Key definitions and abbreviations

- **Canonical MCP identity**: `(tool_server, tool_name)` normalized at the driver boundary when structured metadata or an unambiguous namespace exists.
- **Lossless observation**: keeping raw diagnostic text in `Text` while carrying optional unwrapped MCP payload text in `ToolOutput` when different.
- **Pre-compressed sidecar**: deterministic `.br` / `.gz` sibling generated during production web builds alongside the uncompressed static asset.
- **SSE**: Server-Sent Events (`/api/v1/web/stream` and `/api/v1/sessions/{id}/events`).

## Delivery Strategy

See [ISS.37 Technical Solution](../subfleet-mcp-raw-tool-events/solution.md) (Rollout and Data Migration) and [ISS.38 Technical Solution](../web-remote-cold-load-performance/solution.md) (Rollout and Data Migration).

- Record the pre-change baseline wall time of `task check` before starting edits so post-change growth can be checked against the 10% budget.
- Deliver as one unified delivery (`UNT.01`) ordered into five sequential/parallel steps, producing clean local commits per verified step.

## Main Changes

1. **ISS.38 (Static compression, chunking, and lazy File Viewer)**:
   - Vite production build plugin (`node:zlib`) emitting `.br` (quality 6) and `.gz` (level 9) sidecars for compressible assets >= 1 KB, plus five disjoint vendor chunk groups (`vendor-react`, `vendor-router-query`, `vendor-antd`, `vendor-editor`, `vendor-markdown`).
   - Lazy-loaded `FileViewerPage` and `FileViewer` (deferring `highlight.js` + 26 languages) wrapped in a shared `ChunkErrorBoundary` outside `<Suspense>`.
   - RFC 9110 `Accept-Encoding` negotiation in `internal/controller/web/encoding.go` and `static.go` routed through a unified `http.ServeContent` precondition path with `Vary: Accept-Encoding`, sidecar URL `404` blocking, `HEAD`/`Range` compliance, and untouched API/SSE/file-download routes.
2. **ISS.37 (Canonical MCP pipeline, workflow read rows, structured tool arguments, and backend-leak fixes)**:
   - Domain, persistence (`022_tool_server.sql` adding `tool_server`, `tool_output` to `managed_events` and dropping `sessions.legacy_tool_seq`), and TypeSpec/OpenAPI contract updates (`tool_server`, `tool_output`, `hidden` on `WebTaskActivity`, `WorkflowCall`).
   - Pure shared helper package `internal/pkg/subfleetmcp/` for canonical Subfleet classification, `WorkflowCall` parsing, deterministic 1-to-1 group matching (`MatchInvocations`), and `orchestrator_token` redaction.
   - All four runtime drivers (`codex`, `pi`, `acp`/`antigravity`, `tmux`/`antigravity`) normalized for canonical `(tool_server, tool_name)`, lossless `Text`/`ToolOutput`, MCP `isError`, clean pending-vs-terminal finality, and Codex `fileChange` canonical `paths`.
   - Backend-owned profile validation/defaulting moved from `internal/config/catalog.go` into registered `DriverConfigDecoder` implementations.
   - Single server-owned visibility (`Hidden: true`), live SSE retraction, split-invocation argument recovery, failed workflow call-journal diagnostic preservation, direct `?session=` verified-action refresh, and removal of all legacy client-prefix/Pi-envelope/`changes` parsers from upper layers.
   - Web UI `<WorkflowCallBody />` (omitting opaque `run_id` and `revision` from collapsed and expanded views per `AGENTS.md` Architecture Decision 4(3)), shared structured key-value `<ToolArgumentsList />` across both managed chat timelines and subagent transcripts, foreign `<server>/<tool>` display, and TUI `watch` rendering.
   - Documentation updates: mark `ISS.37` and `ISS.38` `Fixed` in `docs/specs/issues/issues.md` and record deferred `tmux` `AttachHint`/`pane_screen` generalization in `docs/tech-debt.md`.

## Entities and Invariants

See [ISS.37 Technical Solution](../subfleet-mcp-raw-tool-events/solution.md) (§1–§7) and [ISS.38 Technical Solution](../web-remote-cold-load-performance/solution.md) (§1–§3).

Settled product and design invariants (not to be reopened during implementation):
- `workflow_list` is included alongside `workflow_inspect` and `workflow_find` in compact structured workflow read rows.
- `tmux` `AttachHint` (`socket_path`, `pane_id`) and `pane_screen` are deferred to `docs/tech-debt.md`, not refactored in ISS.37.
- Human-facing UIs (Web UI and TUI) omit opaque `run_id` and `revision` counters in both collapsed summaries and expanded detail views; durable storage, logs, and raw Operator API retain them.
- Expanded tool arguments in both managed chat timelines (`History.tsx`) and subagent transcripts (`TranscriptEntryBody.tsx`) use the same structured key-value list rather than raw top-level JSON dumps.
- Approved conceptual UI mockup: [ui-mockup.html](../subfleet-mcp-raw-tool-events/ui-mockup.html).
- `Composer` / CodeMirror stays eager in `vendor-editor` (no lazy-loading of the composer).
- Zero new Go (`go.mod`) or npm (`web/package.json`) dependencies.
- Managed chat file-link extraction remains scoped to messages and tool text output (not expanded to managed tool-argument JSON).

## New Folders and Components

- `internal/pkg/subfleetmcp/`: pure in-memory Subfleet MCP classification, workflow read parser, group correlation matcher, and display argument sanitizer.
- `internal/controller/web/encoding.go`: RFC 9110 `Accept-Encoding` negotiation and representation selection helper.
- `internal/repository/sqlite/migrations/022_tool_server.sql`: adds `tool_server`, `tool_output` to `managed_events` and drops `sessions.legacy_tool_seq`.
- `web/src/components/ChunkErrorBoundary.tsx`: shared lazy-chunk error recovery boundary.
- `web/src/components/WorkflowCallBody.tsx`: compact structured detail renderer for `workflow_inspect`, `workflow_find`, and `workflow_list`.
- `web/src/components/ToolArgumentsList.tsx`: shared structured key-value tool argument renderer for both managed chat timelines and subagent transcripts.

## Backward Compatibility

No backward compatibility. Pre-existing database rows recorded before `022_tool_server.sql` without `tool_server` render as ordinary tool rows without legacy prefix guessing; `sessions.legacy_tool_seq` is dropped forward-only per the existing SQLite migration policy.

## Order of Work

Execute in five ordered steps with targeted parallelism on non-overlapping files and staged independent verification:

1. **Step 1 — ISS.38 complete vertical slice** (standalone, no dependency on ISS.37):
   - Vite vendor chunking + build-time `.br`/`.gz` pre-compression (`web/vite.config.ts`).
   - Lazy `FileViewerPage` & `FileViewer` + `ChunkErrorBoundary` (`web/src/App.tsx`, `web/src/components/ChunkErrorBoundary.tsx`, `web/src/components/fileviewer/FileViewerDrawer.tsx`).
   - Go RFC 9110 `Accept-Encoding` negotiation & unified `ServeContent` precondition path (`internal/controller/web/encoding.go`, `static.go`, `service.go`).
   - Vitest tests, Go unit/integration tests, and `itestkit` E2E tests for static asset negotiation, preconditions, sidecar blocking, and non-regression on SSE/APIs.
   - Verify with fresh `task build-web`, Vitest, `task lint`, targeted Go tests, and browser probe of lazy load + 404 chunk recovery, then create local commit #1.
   - *Early independent behavioral assessment* runs in parallel on Step 1's fixed commit while Step 2 executes.

2. **Step 2 — ISS.37 shared foundation & backend-owned config profiles** (sequential prerequisite for Steps 3–5):
   - Add `ToolServer` and `ToolOutput` across `internal/domain/execution/`, `internal/domain/chat/`, `internal/usecase/execution/chat_events.go`, `internal/repository/execution/records.go`, `internal/repository/inspection/history_record.go`, `internal/repository/activity/managed.go`, `internal/repository/inspection/task_activity.go`, `internal/controller/http/history.go`, and `internal/infra/operatorclient/mapping.go`.
   - Add `internal/repository/sqlite/migrations/022_tool_server.sql` (initially adding `tool_server` and `tool_output` so the tree compiles and passes all tests before Step 4 removes `LegacyToolSeq` callers).
   - Update `api/operator/main.tsp` (`tool_server`, `tool_output`, `hidden` on `WebTaskActivity`, `WorkflowCall` types) and run `task generate` + `task build-web`.
   - Create `internal/pkg/subfleetmcp/` with comprehensive unit tests (classification, `ParseWorkflowCall`, `MatchInvocations` including permutations/late failures/discriminating fields, `SanitizeToolArgs`).
   - Implement FND.03: move backend profile validation and defaulting from `internal/config/catalog.go` into registered `DriverConfigDecoder` implementations (`pi`, `codex`, `acp`, `tmux`), regenerate mocks, and run config + `ifaceguard` tests.
   - Create local commit #2 once green.

3. **Step 3 — ISS.37 runtime drivers normalization (2 parallel non-overlapping slices after Step 2)**:
   - **Step 3A (Codex & Pi drivers)**:
     - Exclusive edits: `internal/infra/driver/codex/**`, `internal/infra/driver/pi/**`.
     - Codex: canonical `ToolServer`/`Tool`, lossless `Text` + `ToolOutput` + MCP `isError`, `fileChange` canonical `"paths"` alongside `"changes"`.
     - Pi: decode `args` on `tool_execution_start`, extract `details.{server,tool}` and unambiguous `mcp__<server>__<tool>`, keep `EventToolUpdate` non-terminal vs `EventToolEnd` terminal, deduplicate managed `message_end` `toolResult` while keeping delegated settlement intact, lossless `Text` + `ToolOutput` + `isError`, turn-boundary cache reset.
   - **Step 3B (ACP & tmux drivers)**:
     - Exclusive edits: `internal/infra/driver/acp/**`, `internal/infra/driver/tmux/**`.
     - ACP: evolve `Profile.NormalizeToolResult` to neutral `{Text, Output, Failed}`, propagate `ToolServer` and late `tool_call_update` identity/args in `updates.Coalescer`, normalize Antigravity lazy `ServerName`/`ToolName`/`Arguments` (stripping already-qualified prefix once) and exact eager `mcp_subfleet_<tool>`, keep ambiguous foreign eager and Generic ACP `ToolServer` empty, propagate `isError` losslessly.
     - tmux Antigravity: unwrap lazy/exact-eager Subfleet MCP calls in `applyPlanner`, propagate `ToolServer`/`Tool` across `applyGeneric`, `SYSTEM_MESSAGE` completion/bulk-stop, `manage_task` kill, and turn-settlement closure.
   - Verify both slices together with driver unit/integration tests and `task lint`, then create local commit #3.

4. **Step 4 — ISS.37 backend projection, deduplication, direct streams, TUI watch, and Go FND.02 cleanup** (depends on Steps 2 and 3):
   - Retire `LegacyToolSeq`: add `ALTER TABLE sessions DROP COLUMN legacy_tool_seq;` to `022_tool_server.sql` and remove `LegacyToolSeq`/`VerifiedAfter` from `inspection`, `webmonitor`, and `transcript`.
   - `internal/usecase/transcript/`: delete all client-prefix/separator/wrapper/Pi-envelope parsers; switch to canonical `ToolServer == "subfleet"`, `subfleetmcp.MatchInvocations`, `SetVerifiedActions`, `WorkflowCall` projection, and late-identity in-place reclassification.
   - `internal/repository/inspection/task_activity.go` & `internal/usecase/webmonitor/`: restrict `managed_calls` in `taskSlice` to verified delegation phases + failed workflow diagnostics without `tool_effect`; return `more` from `ReadTaskActivity`; recover split-invocation `tool_call` args inside the read transaction; compute server-owned `Hidden: true`, failed workflow diagnostic deduplication, `WorkflowCall`, and `SanitizeToolArgs` in `webmonitor`; add live SSE retraction in `task_stream.go`; refresh verified actions and emit patches on direct `?session=` streams in `stream.go`; remove `argChanges` from `file_links.go` (FND.02).
   - Update `internal/controller/web/` (`tasks.go`, `mapping.go`, fixing explicit `tool_failed` mapping) and `internal/controller/watch/` (`viewdata/entry.go`, `usecase/watch/history.go`, `render/entry.go`, `render/workflow.go` omitting `run_id`/`revision`).
   - Run Go unit and integration tests for `transcript`, `inspection`, `webmonitor`, `controller/web`, and `watch`, then create local commit #4.
   - *Early independent behavioral assessment* runs in parallel on Steps 2–4's commit range while Step 5 executes.

5. **Step 5 — ISS.37 Web UI, unified structured tool arguments, E2E suites, and documentation** (depends on Step 4):
   - Web UI (`web/src/`):
     - Implement `<WorkflowCallBody />` (no `run_id`/`revision`), `workflowCallPreview()` in `format.ts`, and shared `<ToolArgumentsList />` used by both `History.tsx` and `TranscriptEntryBody.tsx`.
     - Update `taskHistory.ts` (`row.hidden`, explicit `tool_failed` merge, `workflow_call` folding), `History.tsx`, `TranscriptView.tsx`, `TranscriptEntryBody.tsx` (foreign `<server>/<tool>` display), and remove `changes` special-case from `fileviewer/linkText.tsx` (FND.02).
     - Add/update Vitest component and state tests.
   - End-to-end `itestkit` tests in `tests/` covering `ISS.37` request-to-persistence-to-API/SSE scenarios (subagent transcripts, managed chat snapshot + pagination `limit=1`/`2` + SSE, direct `?session=` stream, foreign MCP isolation, failure and operator diagnostic retention, compact workflow read rows, Codex `fileChange` links).
   - Update `docs/specs/issues/issues.md` (mark `ISS.37` and `ISS.38` `Fixed`), add the `tmux` `AttachHint`/`pane_screen` technical debt item to `docs/tech-debt.md`, and check `docs/roadmap.md`.
   - Run full verification suite (`task build-web`, Vitest, `task fmt`, `task fix_dry_run`, `task lint`, `task check` comparing wall time against baseline), then create local commit #5.

### Delivery Boundaries

Single delivery unit (`UNT.01`) delivering both `ISS.38` and `ISS.37` together. No separate deployment compatibility boundary exists between them.

## Overengineering and Overspecification Considerations

- **Why two parallel slices in Step 3**: `{codex, pi}` and `{acp, tmux}` share zero files and have distinct wire protocols; splitting them keeps each implementation pass focused without risking file conflicts.
- **Why keeping `LegacyToolSeq` drop in Step 4 instead of Step 2**: avoids a broken intermediate compile/test state between Step 2 and Step 4 while ending in one clean `022_tool_server.sql` migration before final verification.
- **Details left to implementers**: internal helper naming inside drivers, exact SQL query/CTE formatting for attempt counterpart retrieval, exact Vitest fixture builders, and exact CSS class refinement matching existing workbench tokens.

## Deliveries

### Unit UNT.01: ISS.38 Cold-Load Performance & ISS.37 Canonical MCP Pipeline

#### Goal
Deliver all approved requirements in [ISS.38 PRD](../web-remote-cold-load-performance/prd.md) (`FRQ.01`–`FRQ.07`, `NRQ.01`–`NRQ.04`) and [ISS.37 PRD](../subfleet-mcp-raw-tool-events/prd.md) (`FRQ.01`–`FRQ.11`, `NRQ.01`–`NRQ.03`) matching [ui-mockup.html](../subfleet-mcp-raw-tool-events/ui-mockup.html).

#### Behavior
- **Remote Web UI loading (ISS.38)**: browsers receive Brotli or gzip compressed static JS/CSS via `Accept-Encoding` negotiation with `Vary: Accept-Encoding`, logical MIME types, `HEAD`/`Range`/`304`/`412` compliance, `404` on direct `.gz`/`.br` URLs, stable vendor chunks across unchanged-import edits, and lazy-loaded `FileViewer` with inline chunk-error recovery.
- **MCP normalization, deduplication, and workflow read rows (ISS.37)**: drivers emit canonical `(tool_server, tool_name)` and lossless `Text`/`ToolOutput` with clean finality; Web Workbench transcripts, managed chat timelines, direct session streams, and `subfleet watch` suppress redundant successful Subfleet calls, retain failures and operator diagnostics, display compact structured workflow read rows without `run_id`/`revision`, render tool arguments consistently as structured key-value lists, and keep foreign MCP tools isolated with clean `<server>/<tool>` names; Codex `fileChange` links work via canonical `paths`; backend profile config rules live in each driver decoder.

#### Work
Steps 1 through 5 as defined in [Order of Work](#order-of-work), respecting all settled invariants in [Entities and Invariants](#entities-and-invariants). Shared build outputs (`internal/controller/web/dist/`, generated `api/operator/*.gen.go`, `web/src/api/schema.gen.ts`) are modified strictly sequentially (Step 1 -> Step 2 -> Step 5) to avoid build collisions.

#### Requirements for the performer
- Strong Go Clean Architecture and SQLite/SSE fluency for domain, repository, projection, and driver finality changes.
- TypeSpec / `oapi-codegen` / Vite 8 Rolldown / React + Ant Design fluency for contract generation, chunk splitting, lazy error boundaries, and UI components.
- Real-browser visual inspection capability (headless Chromium / Playwright) to verify rendered UI states, lazy chunk 404 recovery, and absence of internal IDs/revisions.

#### Verification
- **Step 1 (ISS.38)**: Vitest unit tests (including `ChunkErrorBoundary`), Go unit & integration tests (RFC 9110 negotiation matrix, `HEAD`, `Range`, `304`/`412`, `406`, sidecar `404`, SSE/API non-regression), `itestkit` E2E HTTP asset tests, build probe verifying cold transfer reduction >= 65% and unchanged-import vendor hash stability, headless Chromium check of `/` (no viewer chunk loaded) and viewer chunk 404 recovery.
- **Steps 2–4 (ISS.37 backend)**: `ifaceguard`, SQLite migration `022` test (real `modernc.org/sqlite`), unit tests for `subfleetmcp`, config decoder tests across all 4 backend types, driver tests for Codex/Pi/ACP/tmux (including partial updates, `isError`, lossless raw text, foreign collisions, late identity), transcript/webmonitor/inspection/watch integration tests (including `limit=1`/`2` pagination, live SSE retraction, direct `?session=` stream, repeated mixed-outcome calls).
- **Step 5 (ISS.37 UI & E2E)**: Vitest tests for `WorkflowCallBody`, `ToolArgumentsList`, `taskHistory`, `History`, `TranscriptView`, `linkText`; headless Chromium visual verification against `ui-mockup.html`; full `itestkit` E2E suite in `tests/`; `task build-web`, `task fmt`, `task fix_dry_run`, `task lint`, `task check` with wall-time comparison against baseline.

#### Exit criteria
- All `FRQ.*` and `NRQ.*` in both PRDs verified with zero open regressions.
- `task fmt`, `task fix_dry_run`, `task lint`, `task check`, and `npm --prefix web test` pass with zero warnings/failures and `task check` wall time within budget.
- Zero changes to `go.mod` or `web/package.json`.
- Independent behavioral, visual/UX, code-quality, and architectural checks complete with all accepted findings resolved.
- Clean local Git commits created for all verified changes; `docs/specs/issues/issues.md` and `docs/tech-debt.md` updated.

#### Relation
- **Edits**: Step 1 (`ISS.38`) and Step 2 (`ISS.37` foundation) touch `web/` and `internal/controller/web/`, so they run sequentially (Step 1 -> Step 2). Step 3A (`codex`, `pi`) and Step 3B (`acp`, `tmux`) have strictly disjoint file boundaries and run in parallel after Step 2. Steps 4 and 5 depend sequentially on Step 3 and Step 4 respectively.
- **Checks**: Read-only independent behavioral assessments of Step 1's fixed commit and Steps 2–4's commit range run in parallel with Step 2 and Step 5 respectively without resource conflict. Full `task check` and `task build-web` run sequentially at integration checkpoints.

#### Risks
- **R01 (MEDIUM)**: Live SSE retraction or backward pagination edge cases in managed chat timelines causing duplicate or missing rows. *Mitigation*: single server-owned `Hidden` flag, `ReadTaskActivity` returning `more`, split-invocation arg recovery in the read transaction, and dedicated `limit=1`/`2` + SSE replay tests.
- **R02 (MEDIUM)**: Updating `TranscriptEntry` / `WebTaskActivity` / `HistoryPayload` in TypeSpec breaks existing unit or E2E fixtures. *Mitigation*: run `task generate` early in Step 2 and update affected mappings and tests cleanly in Steps 2, 4, and 5.
- **R03 (LOW)**: Vite vendor chunking accidentally pulling lazy Shiki/diff code or breaking modulepreload order. *Mitigation*: explicit disjoint `node_modules` regex groups verified by inspecting built `dist/index.html` and chunk graph in Step 1.
- **R04 (LOW)**: Integration test additions increasing `task check` wall time above 10%. *Mitigation*: measure baseline wall time first, wait on signals instead of sleeps, and verify final wall time before completion.

## Test Strategy

1. **Automated layer & E2E coverage**:
   - Frontend: Vitest (`npm --prefix web test`) + production Vite build graph inspection (`task build-web`).
   - Backend unit & integration: `task test` (`!integration`), `task check` (unit + integration + `itestkit` E2E with race detector and coverage check), `task lint` (`golangci-lint` + `ifaceguard`).
2. **Staged independent verification**:
   - *Early behavioral check #1*: runs read-only on Step 1 (`ISS.38`) fixed commit while Step 2 runs.
   - *Early behavioral check #2*: runs read-only on Steps 2–4 (`ISS.37` backend/drivers/projections) fixed commit range while Step 5 runs.
   - *Final parallel independent verification*:
     - Behavioral verification covering Step 5 (`ISS.37` Web UI + E2E + cross-step interactions) and reusing fresh early checks for unchanged prior steps.
     - Visual & usability inspection in a real browser verifying `ISS.37` rendered UI (compact workflow rows, unified structured tool arguments, zero `run_id`/`revision`) and `ISS.38` lazy `FileViewer` + chunk-error recovery.
     - Code-quality assessment split into two parallel passes (Go backend/drivers/tests and TypeScript/React/Vite/CSS).
     - Architectural assessment confirming Clean Architecture boundaries, `ifaceguard`, driver/profile isolation, and zero contract regressions.
3. **Explicit remaining limits**: no live third-party LLM API calls or real provider CLI network sessions run in `task check`; live provider wire behavior is verified via deterministic recorded protocol fixtures and fake peers.

## Dependencies and Resourcing

No external dependencies or new packages required. Uses existing Go 1.27.5 toolchain, `modernc.org/sqlite`, Node 24 built-in `node:zlib`, Vite 8, Vitest, TypeSpec, `oapi-codegen`, and Playwright headless Chromium for visual checks.

## Project Definition of Done

- `docs/specs/issues/issues.md` marks `ISS.37` and `ISS.38` as `Fixed`.
- `docs/tech-debt.md` records the deferred `tmux` `AttachHint` / `pane_screen` contract generalization.
- `docs/roadmap.md` checked and updated if affected.
- All code comments comply with project documentation rules (English, concise contract/factual-role comments, `Arrange`/`Act`/`Assert` in tests).
- `task fmt`, `task fix_dry_run`, `task lint`, and `task check` pass cleanly.

## Assumptions

- Existing `master` (`ae92781`) has a clean baseline `task check` that will be timed at the start of implementation.
- Installed `node_modules` and Go toolchain in the workspace support `task generate`, `task build-web`, `npm --prefix web test`, and `task check` without network downloads.

## Open Questions

No open questions.

## Standards Deviations

None. All changes follow project architecture, coding, testing, and UI visibility rules.

## References

- [ISS.37 Problem Statement](../subfleet-mcp-raw-tool-events/problem.md)
- [ISS.37 Requirements](../subfleet-mcp-raw-tool-events/prd.md)
- [ISS.37 Technical Solution](../subfleet-mcp-raw-tool-events/solution.md)
- [ISS.37 Conceptual UI Mockup](../subfleet-mcp-raw-tool-events/ui-mockup.html)
- [ISS.38 Problem Statement](../web-remote-cold-load-performance/problem.md)
- [ISS.38 Requirements](../web-remote-cold-load-performance/prd.md)
- [ISS.38 Technical Solution](../web-remote-cold-load-performance/solution.md)
- [Project Rules](../../../../AGENTS.md)
