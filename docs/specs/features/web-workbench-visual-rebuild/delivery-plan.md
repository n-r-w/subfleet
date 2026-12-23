# Delivery Plan: Web Workbench Unified Visual Interface Rebuild

This document defines the execution order, verification staging, resource boundaries, and acceptance criteria for the single-delivery (`UNT.01`) Web Workbench visual interface rebuild specified in [prd.md](prd.md), [solution.md](solution.md), and [mockup.html](mockup.html). Under project documentation conventions, this is one consolidated regular feature delivered with a supplemental execution plan rather than a multi-phase split specification.

## Key definitions and abbreviations

See [terms.md](terms.md) and [docs/terms.md](../../../terms.md). Additional execution terms:

- **Operator API cutover**: Updating `api/operator/main.tsp` and running `task generate` to refresh `api/operator/openapi.yaml`, `api/operator/*.gen.go`, `api/operator/webapi/server.gen.go`, and `web/src/api/schema.gen.ts`.
- **Disjoint head window**: A committed timeline slice loaded from `after=0` while newer committed tail pages remain unloaded (`has_after === true`), isolated from live SSE tail appending until re-attached.

## Delivery Strategy

See [Rollout and Data Migration](solution.md#rollout-and-data-migration) and [Architecture Overview](solution.md#architecture-overview).

## Main Changes

1. **Operator API Cutover, Verified `subagent_stop`, Strict Boundaries, and Logical/Disjoint-Interval Pagination:** Update the Operator API contract and Go daemon layers (`delegation`, `subfleetmcp`, `mcp`, `repository/execution`, `transcript`, `controller/web`, `usecase/webmonitor`, `repository/inspection`) together with minimal type-safe SPA client/consumer cutover so the repository builds and passes full checks cleanly at the first checkpoint.
2. **Virtualized Paginated Streams, Floating Scroll Navigation, Window Reconciliation, Clickable Managed Tool-Arg Links, and File Renewal:** Migrate `TranscriptView` to `<Virtuoso>`, add symmetrical floating `↑`/`↓` controls with symmetric bounded underfill handling, implement generation-fenced disjoint head-window reconciliation and SSE transport handoff, freshness/sequence-guarded metadata overlays, window-independent `Changes` refreshes via `useOutcomes`, clickable daemon-authorized `tool_arg_links` on Main Chat, and targeted `limit=5` File Viewer renewal.
3. **Unified Timeline Taxonomy, Flattened Virtualized Step Groups, and Lossless Bounded Tool Expansion:** Extend `EntityIcon`, implement full-membership collapsible step groups with flattened virtualized child rows, unify `·`-separated delegation/wait/`Finished`/workflow/diagnostic rows, and apply lossless subject/result display, display-shape argument partitioning, and `BoundedPayloadBlock` across both streams.
4. **Quiet Chrome, Unified Headers, Shared `Stop`, Right-Aligned Top Bar, CodeMirror Queue Edit Card, and Uniform Attachments:** Roll out presentational `ViewHeader`, `26×26px` ghost icon buttons, shared `Stop.tsx` ghost trigger, right-aligned Top Bar `Chats`/`Activity` toggles (preserving `< 920px` responsive overlays), compact `SessionHeader`, Diff chevrons, simultaneous File Viewer `←`/`×` (including both fallbacks), CodeMirror-backed inline Queue edit cards with file-only `@` mentions, and uniform `72×54px` attachment tiles.
5. **Documentation Consolidation (`FRQ.19`):** Complete guideline updates, register consolidation, retained-doc cross-links, and removal of superseded spec directories at specification approval (before Step 1 edits start), and flip `docs/roadmap.md` status from `planned` to `implemented` upon final code acceptance.

## Entities and Invariants

See [Data Model, Entities, and Invariants](solution.md#4-data-model-entities-and-invariants).

## New Folders and Components

See [Affected and New Modules and Components](solution.md#5-affected-and-new-modules-and-components).

## Backward Compatibility

No backward compatibility. See [Rollout and Data Migration](solution.md#rollout-and-data-migration).

## Order of Work

**Pre-Step-1 Prerequisites (owned before code implementation begins):**
- Complete `FRQ.19` documentation consolidation (updating `docs/guidelines/ui-controls-and-navigation.md`, `docs/guidelines/ui-time-and-metadata.md`, `docs/roadmap.md`, `docs/specs/issues/issues.md`, `docs/specs/issues/web-image-limits-and-attachment-ux/problem.md`, `docs/specs/issues/web-ui-time-and-metadata-consistency/solution.md`, cross-linking superseded clauses of `docs/specs/features/web-workbench/prd.md`, and deleting the four superseded spec directories) and verify zero dangling relative links or anchors across `docs/`.
- Record comparable pre-edit baselines on the unmodified revision: run a fresh `task build-web` first, then time `task check` separately (measured production bundle baseline before edits: **96,504 B / ~94.2 KiB** entry Brotli vs. `140 KiB` budget and **476,768 B / ~465.6 KiB** total startup Brotli vs. `550 KiB` budget).

**Ordered Implementation and Verification Steps (`UNT.01`):**

1. **Step 1 - Buildable Contract Cutover, Go Backend Boundaries, Pagination, and Minimal SPA Compile Cutover:**
   - Update `api/operator/main.tsp`, run `task generate`, and update `api/operator/web_schema_test.go`.
   - Implement centralized `delegation.VerifiedTools` and `subagent_stop` admission/target attribution (`delegation`, `subfleetmcp`, `mcp`, `repository/execution`, `transcript/tool.go`), transaction-bound `SessionReadSnapshot` with shared `dbtx` helpers, shared `transcript_cursor` column/comparator across all session summary queries, canonical `decodeChildSettlement` (preserving `mo.Some("")` across REST and SSE), strict root-only logical-item `GetTask` pagination with post-selection grants (`tool_arg_links`), `active_turn`, `Entry.Subject`/`Entry.Result` preservation, and disjoint-interval `GetSessionDetail` projection with hidden-body stripping and lazy hydration; regenerate consumer mocks (`interfaces_mock_test.go`).
   - Update direct SPA compile consumers (`web/src/api/{client,types}.ts`, `sessionCache.ts`, `useTask.ts`, `TaskActivity.tsx`, `useReceiptPolling.ts`, `TranscriptView.tsx`, `TranscriptEntryBody.tsx`, `FileViewerDrawer.tsx`, and a dedicated mechanical pass updating affected Vitest wire fixtures) so `task build-web` (`tsc` + Vite), `npm test`, and `task check` pass cleanly from a fresh checkout with no pre-existing `dist/`.
   - Update affected Go unit, integration, and `tests/cases/` E2E suites—splitting positive nested-owner checks (`GetSessionDetail`/session SSE) from root-exclusion checks drained to known root markers without sleeps—and add Go + E2E coverage for logical `GetTask` and disjoint-interval `GetSessionDetail` pagination, seeded multi-slot atomic cuts + real public stop persistence, `subagent_stop` external/managed/cold/concurrent targets, `submission_failed` retry isolation, direct-child settlements, task tool-arg grants, and daemon-restart file renewal.
   - *Depends on:* Pre-Step-1 prerequisites.
2. **Early Independent Behavioral Check #1 (Step 1 Fixed Revision):**
   - Independently verify Step 1's immutable source revision in an isolated writable build worktree (with fresh dependencies, generated files, and `dist/`) covering `go test ./api/operator`, Go unit/integration/race suites, SQLite query-plan/row-count measurements on populated fixtures, `itestkit` E2E suites, and Web typecheck/tests against `FRQ.07`, `FRQ.08`, `FRQ.10`, and `SCN.05`–`SCN.08` backend contracts.
   - *Depends on:* Step 1 complete. Can run concurrently with Step 2 edits in a separate writable worktree with isolated build outputs, daemon state, and ports.
3. **Step 2 - Virtualized Paginated Stream Core, Floating Scroll Navigation, Window Reconciliation, `Changes` Refresh, and Complete Clickable File Renewal (`SCN.04`–`SCN.06`):**
   - Implement `FloatingScrollNav`, `useStreamScroll` (strict `FRQ.06` visibility, symmetric bounded underfill backfill + edge wheel/keyboard continuation, member-key anchoring), `<Virtuoso>` `TranscriptView` (removing `TaskHeader` `↓ Latest`, `.sf-transcript-toolbar`, and manual `Earlier activity` button), generation-fenced disjoint `useTask`/`useWebStream` transport handoff (reconciling wire fields without non-wire flags), equal-cursor `metadataSeq`-ordered `useSessionDetail` overlays and `dirtyBeforeCursor` reconciliation, `useOutcomes` raw outcome cursor wired into `Changes.tsx` (`useCheckout`), clickable daemon-authorized `tool_arg_links` rendered on Main Chat (`History.tsx` + `ToolArgumentsList.tsx`), typed `(cursor, slot)` / `(cursor, item)` / `argKey` `FileViewerDrawer` renewal (`before=source+1&limit=5`), and lazy per-row `useSessionFiles` (removing eager `MonitorShell` `useLinkedEntries`).
   - Add/update Vitest suites (`useTask`, `useSessionDetail`, `useWebStream`, `sessionCache`, `TranscriptView`, `History`, `FileViewerDrawer`, `Changes`).
   - *Depends on:* Step 1.
4. **Early Independent Behavioral Check #2 (Step 2 Fixed Revision — Integrated Stream & Clickable File Renewal):**
   - Independently verify Step 2's immutable source revision in an isolated writable worktree (rebuilding `dist/` explicitly before launching the embedded daemon, with isolated daemon state, port, and Chromium profile): verify pagination, disjoint head-window SSE reattachment, zero-refetch metadata overlays, `Changes` refresh while detached, and real-browser clickable Answer + tool-argument links on **both** Main Chat and Subagent Detail including cold URL restore and daemon-restart token renewal.
   - *Depends on:* Step 2 complete. Can run concurrently with Step 3 edits in a separate writable worktree.
5. **Step 3 - Unified Timeline Taxonomy, Flattened Virtualized Step Groups, and Lossless Bounded Tool Expansion (`SCN.07`–`SCN.11`):**
   - Extend `EntityIcon`; implement `stepGroups.ts` (full-membership overlap persistence + `MonitorShell.reconcileDeleted` cleanup) and flattened virtualized `StepGroupRow`; generalize `BoundedPayloadBlock` (inner-wrapper `ResizeObserver`); partition `ToolArgumentsList` by display shape (keeping `sourceText` and `argKey` separate from linked nodes); apply lossless `Subject`/`Result` display across both `History` and `TranscriptEntryBody`; implement explicit `Delegation` `switch (action.tool)` (`Start ·`/`Send ·`/`Stop ·`/`Wait ·`/`Finished ·`), unified wait rendering, plain-text Tier 3 workflow `ground`, always-visible External waits, and `system` diagnostics; remove obsolete Collapse-only CSS after porting active styles.
   - Add/update Vitest suites (`stepGroups`, `BoundedPayloadBlock`, `ToolArgumentsList`, `Delegation`, `History`, `TranscriptView`, `TranscriptEntryBody`, `taskHistory`).
   - *Depends on:* Step 2.
6. **Step 4 - Quiet Chrome, Unified Headers, Shared `Stop`, Right-Aligned Top Bar, CodeMirror Queue Edit Card, and Uniform Attachments (`SCN.01`–`SCN.03`, `SCN.12`):**
   - Implement presentational `ViewHeader` and `26×26px` ghost icon styles; update `Stop.tsx`, `TopBar.tsx` (preserving `< 920px` `usePanels.ts` overlays), `TaskHeader.tsx`, `SessionHeader.tsx` (separate role/description + non-wrapping flex track), `MonitorShell.tsx` (`BranchHeader`), `Changes.tsx` (`‹`/`›`), `FileViewerHeader.tsx`, `FileViewerDrawer.tsx` (both query and `ChunkErrorBoundary` fallbacks), and `ChatListControls.tsx`.
   - Rebuild `Queue.tsx`, `DraftEditor.tsx` (`completionMode="files-only"`, shared `insertTrigger` imported directly from `DraftEditor.tsx`, own `EditorView` ref, `.cm-scroller` cap, preserved hold/recovery), `Composer.tsx` (container-scoped alerts without `Queue:` prefix), and `Attachments.tsx` (removing legacy queue size overrides, enforcing `18×18px` `×`, `PNG or JPEG` display mapping).
   - Add/update Vitest suites (`TopBar`, `SessionHeader`, `Stop`, `MonitorShell`, `Composer`, `Queue`, `Attachments`, `TaskLifecycle`, `FileViewerDrawer`) including non-regression checks of all preserved Workbench controls.
   - *Depends on:* Step 3 (serialized cleanly after Step 3 because both touch `MonitorShell.tsx`, `EntityIcon.tsx`, `styles.css`, `workbench.css`, and full-shell test suites).
7. **Step 5 - Full-Stack Quality Gates, Startup Budgets, Real-Daemon Browser Checks, and Split Parallel Final Verification (`SCN.13`):**
   - Run `task fmt`, `task fix_dry_run` (analyze proposals and apply/address accepted changes), `task lint`, fresh `task build-web` (verifying `140 KiB` entry / `550 KiB` total Brotli startup budgets and deferred chunk rules), `npm test` in `web/`, and timed `task check` (matching the pre-Step-1 measurement boundary, <= 10% wall-time growth).
   - Run real embedded-daemon browser checks in headless Chromium across dark and light themes at desktop (`1440×900`), constrained center-pane width, and real narrow (`760×900`, verifying `< 920px` overlay drawer open/dismiss/keyboard focus) with network-transfer assertions and zero console errors.
   - Execute four split parallel final independent checks (reusing unchanged Step 1 and Step 2 early evidence, recording exact revision/bundle checked):
     1. Backend & API behavioral, architectural, and code-quality pass (post-Step-1 edits and cross-layer contracts).
     2. Frontend data, pagination, SSE reconciliation, grouping, and file-renewal behavioral, architectural, and code-quality pass.
     3. Frontend chrome, headers, queue/editor, attachments, and cross-surface integration behavioral, architectural, and code-quality pass.
     4. Independent real-browser UI/UX visual and usability pass comparing live rendered dark/light desktop and narrow views against [mockup.html](mockup.html) and `SCN.01`–`SCN.13`.
   - Flip `docs/roadmap.md` status from `planned` to `implemented` upon final acceptance.
   - *Depends on:* Steps 1–4 complete.

### Delivery Boundaries

The entire rebuild ships and is accepted as one atomic delivery (`UNT.01`) because the Operator API cutover carries no backward compatibility and the Web SPA is embedded directly into the Go daemon binary (`internal/controller/web/dist/`).

## Overengineering and Overspecification Considerations

See [Overengineering and Overspecification Considerations](solution.md#overengineering-and-overspecification-considerations) for technical justifications, accepted limits, and implementer-owned technical details.

At the planning level:
- **Two early independent checks (Step 1 and Step 2) are justified:** Step 1 defines the entire non-backward-compatible wire contract, `subagent_stop` journaling, and logical/disjoint-interval projection invariants; Step 2 owns the highest-risk frontend state machine (pagination, disjoint SSE handoff, zero-refetch reconciliation, and clickable file renewal across both surfaces) that Steps 3 and 4 build upon.
- **Explicit serialization of Step 3 -> Step 4 is justified:** Both steps modify `MonitorShell.tsx`, `EntityIcon.tsx`, `styles.css`, `workbench.css`, and full-shell test suites; serializing them eliminates merge conflicts and redundant integration passes.
- **Implementer-owned planning choices left open:** Exact commit granularity within each step and exact factoring of split Vitest component test files.

## Deliveries

### Unit UNT.01: Unified Web Workbench Visual Interface Rebuild

#### Goal

Deliver the complete, visually coherent, paginated, strictly scoped Web Workbench rebuild satisfying `FRQ.01`–`FRQ.19`, `NRQ.01`–`NRQ.04`, and `SCN.01`–`SCN.13` in [prd.md](prd.md), aligned with [solution.md](solution.md) and [mockup.html](mockup.html), while preserving every existing Workbench control.

#### Behavior

- **Operator API & Daemon (`GET /api/v1/web/tasks/{id}`, `GET /api/v1/sessions/{id}`, SSE `/api/v1/web/stream`, MCP `subagent_stop`):**
  - Callers paginate forward (`after=C`, including `after=0` head window), backward (`before=C`), or default live tail by visible logical items with exact `has_before` / `has_after`, atomic cursor/logical boundaries, and `400 Bad Request` on invalid or conflicting parameters.
  - Root timelines emit strictly root-owned activity plus direct-child `WebChildSettlement` rows (no child workflows or grandchildren); Subagent Detail emits the session's own projected entries (`history[].entry` keyed by `(cursor, slot)`), own verified actions (`Start`/`Send`/`Stop`/`Wait`), direct-child `WebChildSettlement` rows, `session.transcript_cursor`, and `active_turn`.
  - MCP `subagent_stop` calls record verified invocation/target/return actions for External and Managed/Nested callers; Main Chat managed tool path arguments receive allowlisted `tool_arg_links`.
- **Web Workbench UI (Main Chat, External Session, Subagent Detail, Diff View, File Viewer, Archive, Sidebars):**
  - All views render quiet-chrome `26×26px` ghost icon headers with consistent top-left `←` Back, shared red ghost `Stop`, right-aligned Top Bar `Chats`/`Activity` toggles with closed-only count badges (preserving `< 920px` responsive overlays), compact `↰ <agent>` Subagent Detail parent chips with clean narrow truncation, Diff `‹`/`›` steppers, and simultaneous File Viewer `←` + `×` (including both fallbacks).
  - Chronological streams virtualize via `<Virtuoso>` (including flattened expanded step groups), support seamless scroll-up loading, strict `FRQ.06` symmetrical floating `↑`/`↓` controls with symmetric underfill handling, safe disjoint head-window SSE handoff, zero-refetch metadata overlays, window-independent `Changes` refreshes, and targeted `limit=5` File Viewer grant renewal on both surfaces.
  - Streams present strict per-agent boundaries with distinct domain icons, uniform `·` separators, plain-text Tier 3 workflow `ground`, explicit `Start ·`/`Send ·`/`Stop ·`/`Wait ·`/`Finished ·` rows, always-visible External waits, default-collapsed runs of 2+ intermediate steps with full-membership fold persistence, name-only expanded tool headers with lossless subject/result display, display-shape partitioned arguments, and overflow-measured `BoundedPayloadBlock` containers.
  - Queue management provides a collapsible, dynamically scroll-bounded `Queue` list with CodeMirror-backed inline edit cards (supporting `@` file mentions and bounded `.cm-scroller`), independent bottom composer, uniform `72×54px` attachment tiles with non-overlapping `18×18px` corner `×`, and plain `PNG or JPEG` validation messages.

#### Work

- Includes Pre-Step-1 prerequisites and Steps 1–5 from [Order of Work](#order-of-work).
- **Affected modules and tests:** See [Affected and New Modules and Components](solution.md#5-affected-and-new-modules-and-components), plus Go unit/integration tests (`api/operator/web_schema_test.go`, `internal/controller/web/`, `internal/usecase/webmonitor/`, `internal/repository/execution/`, `internal/app/`), `itestkit` JSONC E2E suites (`tests/cases/{web,workbench,drivers,mcp,watch}/`), and Vitest suites (`web/src/**/*.test.*`).
- **Constraints on combining contributions:** `task generate` and `task build-web` write generated artifacts (`api/operator/*.gen.*`, `api/operator/openapi.yaml`, `web/src/api/schema.gen.ts`, `internal/controller/web/dist/`); serialize all workspace writers or run independent checks in separate writable worktrees.

#### Requirements for the performer

- **Contract, MCP journaling, and Go SQLite inspection/projection (Step 1):** Experience with TypeSpec + `oapi-codegen`, Go consumer-owned Clean Architecture ports and `mockgen`, SQLite query plans and transactional read snapshots, `transcript.Projector` invariants, and `itestkit` E2E test design.
- **Virtualized React/TypeScript streams, TanStack Query, and SSE state machines (Steps 2–3):** Experience with `react-virtuoso` dynamic/prepend anchoring, generation-fenced async cache reducers, SSE reconnection/reattachment, `ResizeObserver` layout measurement, and Vitest + Testing Library.
- **UI component craft, CodeMirror 6, theme CSS, and browser verification (Steps 4–5):** Experience with CodeMirror 6 (`DraftEditor`) completion configuration, dark/light CSS token parity, narrow-viewport (`760px` / `< 920px`) responsive layout & keyboard accessibility, Vite startup bundle budgets, and headless Chromium verification against [mockup.html](mockup.html).

#### Verification

- **Step 1 + Early Check #1:** Clean-worktree `task build-web`, `go test ./api/operator`, Go unit/integration/race suites, SQLite query-plan/row-count measurements on populated fixtures, `npm test` (`web/`), and `itestkit` E2E JSONC suites (real SQLite, HTTP, SSE, and `webfile` grants without real LLMs).
- **Step 2 + Early Check #2:** Vitest suites for pagination, disjoint SSE handoff, zero-refetch overlays, `Changes` refresh, and file renewal + real-daemon HTTP/SSE/Chromium network verification confirming bounded transfers and clickable Answer + tool-argument links across daemon restart on both Main Chat and Subagent Detail.
- **Steps 3–4:** Focused Vitest unit/component suites covering `SCN.01`–`SCN.03`, `SCN.07`–`SCN.12`, and all preserved Workbench controls, plus `task build-web` budget verification after each step.
- **Step 5 (Combined State & Split Final Checks):** `task fmt`, `task fix_dry_run` analysis, `task lint`, fresh `task build-web` (startup Brotli budgets & deferred chunks), `npm test` (`web/`), timed `task check` (matching pre-Step-1 baseline scope), real embedded-daemon headless Chromium checks across dark/light desktop, constrained center-pane width, and narrow `760×900` overlays, and the four split parallel final independent checks.
- **Unchecked boundary:** Real third-party LLM provider API calls are excluded from automated checks per project test policy; deterministic driver fixtures exercise all stream and settlement shapes.

#### Exit criteria

- `FRQ.19` documentation consolidation is verified with zero dangling links or anchors across `docs/`.
- `task fmt`, `task fix_dry_run` (analyzed and resolved), `task lint`, `task build-web` (within `140 KiB` entry / `550 KiB` total Brotli startup budgets and deferred chunk rules), `npm test` (`web/`), and `task check` (wall-time delta <= 10% vs. pre-Step-1 baseline) all pass cleanly.
- All critical scenarios `SCN.01`–`SCN.13` and all preserved Workbench controls pass automated and real-daemon browser verification in dark and light themes at desktop (`1440×900`), constrained center width, and narrow (`760×900`) viewports with zero console/runtime errors.
- Early checks (#1, #2) and all four split final independent checks complete with every accepted finding resolved.

#### Relation

- **Edit dependencies:** Pre-Step-1 docs/baseline -> Step 1 -> Step 2 -> Step 3 -> Step 4 -> Step 5 (strictly serialized on shared shell, icon, and stylesheet owners).
- **Edit shared-resource conflicts:**
  - `api/operator/main.tsp`, `api/operator/openapi.yaml`, `api/operator/*.gen.go`, `api/operator/webapi/server.gen.go`, and `web/src/api/schema.gen.ts`: owned by Step 1 (`task generate`; also refreshed by `task build-web`).
  - `web/src/components/History.tsx`, `web/src/components/TranscriptView.tsx`, `web/src/components/MonitorShell.tsx`, `web/src/components/EntityIcon.tsx`, `web/src/styles.css`, `web/src/workbench.css`, `web/src/components/MonitorShell.test.tsx`, and `web/src/components/Workbench.test.tsx`: touched sequentially across Steps 2 -> 3 -> 4 (serialized).
  - `internal/controller/web/dist/`: overwritten by `task build-web`, `task lint`, and `task check`.
- **Executable check conflicts:** `task generate`, `task build-web`, `task check`, `task itest`, and headless Chromium runs share `web/src/api/schema.gen.ts`, `internal/controller/web/dist/`, coverage outputs, and daemon/browser ports; run sequentially in one working tree, or run Early Checks #1 and #2 on their immutable source revisions in separate writable worktrees with isolated dependencies, generated outputs, daemon state dirs, ports, and Chromium profiles.

#### Risks

- **Scroll anchor drift, collapsed-page underfill, or false auto-follow drop in `<Virtuoso>`** (impact: **HIGH**). *Mitigation:* Anchor by stable member key + intra-row offset, adjust `firstItemIndex` by rendered row delta, flatten expanded step groups, apply symmetric bounded underfill backfill + edge wheel/keyboard continuation, and verify in Chromium on >3-page all-foldable runs (`SCN.04`, `SCN.05`, `SCN.10`, `SCN.11`).
- **Disjoint head-window SSE gaps or stale reconciliation races across reconnect/stop/jump** (impact: **HIGH**). *Mitigation:* Never rewind `transportCursor` to historical head edges, gate window writes by `(windowGen, expectedEdge)`, track `dirtyBeforeCursor` and `metadataSeq`, route reconnect/stop/retry through one reconciler, and verify in Early Check #2 (`SCN.05`).
- **Overlapping steered turns or logical task cuts diverging from full projection** (impact: **HIGH**). *Mitigation:* Transitively merge overlapping prompt spans into disjoint replay intervals, cut `GetTask` on complete logical items inside one `WithReadSnapshot` transaction, and test forward/backward concatenation equivalence against full replay at `limit=1, 2, 50` in Step 1 + Early Check #1.
- **Test-suite breakage on legacy tests expecting child workflows or nested waits on the root task feed** (impact: **MEDIUM**). *Mitigation:* Split positive nested-owner assertions from root-exclusion assertions drained to known root markers rather than mechanically shifting indices or weakening coverage (`Step 1`).
- **Startup Brotli budget (`140 KiB` entry / `550 KiB` total) pressure** (impact: **MEDIUM**). *Mitigation:* Pre-edit baseline sits at `~94.2 KiB` / `~465.6 KiB` with zero new npm dependencies; verify `task build-web` after every frontend step and keep heavy viewers/highlighters strictly deferred (`SCN.13`).

## Test Strategy

1. **Contract & Go backend suites (`go test ./api/operator`, `task test`, `task check`):**
   - OpenAPI schema assertions (`api/operator/web_schema_test.go`), malformed/conflicting query-param HTTP tests, REST vs. SSE JSON v2 `response: ""` field-presence parity.
   - Logical `GetTask` and disjoint-interval `GetSessionDetail` replay equivalence (concatenated forward & backward pages at `limit=1, 2, 50` vs. full canonical replay across streaming multi-page answers, tool pairs, steered/queued/canceled turns, delayed tool corrections, hidden-only suffixes, and inter-turn child settlements), plus pure unit + seeded SQLite multi-slot atomic cut tests and separate real public stop persistence tests.
   - Strict root-only boundaries (zero child workflows or grandchildren on root REST & SSE; full tree preserved on `taskSessions`/`taskWorkflows`), `subagent_stop` admission/target/echo matching (managed, nested, external, unknown, cold, canceled, concurrent same-role targets, unmatched native stop), `submission_failed` retry isolation, `active_turn` across steers and candidate failures, `transcript_cursor` propagation across `taskSessions`/`webSessionQuery`/`GetProjectSessions`/`session_updated`, unambiguous `subagent_roles` collision handling, post-selection grant issuance (zero grants minted on lookahead/hidden rows), and SQLite query-plan/row-count benchmarks on populated fixtures.
2. **Go end-to-end `itestkit` suites (`tests/cases/`):**
   - Updated positive-owner and root-exclusion suites (replacing legacy root-nested expectations cleanly without sleeps).
   - New E2E suites covering bidirectional `GetTask` and `GetSessionDetail` (`before`, `after=0`), external & managed `subagent_stop`, nested direct-child `Finished` rows, Main Chat allowlisted `tool_arg_links`, and paginated `/api/v1/web/files/{token}` grant renewal across daemon restart.
3. **Frontend Vitest suites (`web/`):**
   - Pure logic: `stepGroups.ts` (two-sided growth, partial crop with overlap, merge/split precedence, collapse clearing, frequency/tie-break, `+N more`), `useStreamScroll` visibility predicates and symmetric underfill bounds, MIME-to-display format mapping, lossless `Subject`/`Result` rendering, display-shape arg partitioning.
   - State & transport: `useTask` (generation fencing, wire-field detached corrections, `transportCursor` non-rewind, reattachment, `task_changed` metadata-only merge), `useSessionDetail` (`metadataSeq` equal-cursor live-fault precedence, full summary-subset replacement clearing absent faults, `dirtyBeforeCursor` viewport revalidation, burst-while-scrolled-up detachment), `useWebStream`, `Changes` (`useOutcomes` raw cursor refresh while detached), `FileViewerDrawer` / `useReview` / `useSessionFiles` (`(cursor, slot)` and `argKey` renewal via `limit=5`, cold URL restore, nested links, download recovery).
   - Components: `ViewHeader`, `Stop`, `TopBar`, `SessionHeader`, `TaskHeader`, `Changes`, `FileViewerHeader` + both fallback headers, `ChatListControls`, `EntityIcon`, `Delegation`, `WorkflowEventBody`, `StepGroupRow`, `BoundedPayloadBlock` (inner-wrapper overflow, short <-> wrapped transitions, ghost `Copy`, linked args), `ToolArgumentsList`, `Queue` + `DraftEditor` (`@` mentions via `completionMode="files-only"`, `.cm-scroller` cap, edit hold/recovery, 6-item queue), `Attachments`, and preserved sidebar controls.
4. **Real-daemon headless Chromium & staged independent checks:**
   - Real embedded-daemon browser verification in dark and light themes at `1440×900`, constrained center-pane width, and `760×900` (including `< 920px` overlay dismissal, keyboard focus, network-transfer checks, and >3-page collapsed-group traversal from both ends).
   - Early Independent Checks #1 (Step 1) and #2 (Step 2), plus four split parallel final independent checks in Step 5.

## Dependencies and Resourcing

- Existing repository toolchains only: Go 1.27, Node.js/npm + TypeSpec (`task generate`), Vite (`task build-web`), Vitest (`web/`), `golangci-lint` (`task lint`), `itestkit` (`task check`), and headless Chromium.
- Zero new Go modules or npm dependencies.

## Project Definition of Done

- All `FRQ.01`–`FRQ.19`, `NRQ.01`–`NRQ.04`, and `SCN.01`–`SCN.13` in [prd.md](prd.md) satisfied and verified.
- `task fmt`, `task fix_dry_run` (analyzed and resolved), `task lint`, `task build-web` (within `140 KiB` entry / `550 KiB` total Brotli startup budgets and deferred chunk rules), `npm test` (`web/`), and `task check` (wall-time delta <= 10% vs. pre-Step-1 baseline) pass cleanly.
- Documentation consolidation (`FRQ.19`) leaves zero dangling links across `docs/`, and `docs/roadmap.md` reflects final `implemented` status.

## Assumptions

- `react-virtuoso` handles flattened virtualized expanded step groups and dynamic `BoundedPayloadBlock` height changes smoothly without a custom virtualizer (verified in Step 2/Step 3 Vitest and Step 5 Chromium).
- Existing SQLite indexes support parent-first / task-grouped `transcript_cursor` and disjoint-interval reads within acceptable local-tool latency without a new migration (verified with populated SQLite measurements in Step 1).

## Open Questions

None.

## Standards Deviations

None. All API changes are authored in TypeSpec (`api/operator/main.tsp`), all Go changes preserve consumer-owned layer boundaries and `encoding/json/v2`, all UI changes conform to the updated UI guidelines, and no backward compatibility shims are introduced.

## References

- [Problem Statement](problem.md) - consolidated problem statement
- [Glossary](terms.md) - feature terminology
- [Requirements and Critical Scenarios](prd.md) - approved requirements and `SCN.01`–`SCN.13`
- [Technical Solution](solution.md) - authoritative API, backend, and frontend design
- [Conceptual Interactive Mockup](mockup.html) - approved interactive UI reference
