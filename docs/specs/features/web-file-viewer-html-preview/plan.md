# Delivery Plan: Sandboxed HTML Preview in the File Viewer

Single-delivery implementation plan for RM30: adding live sandboxed HTML preview (`Preview | Raw` parity with Markdown, `#L` line-reference navigation, Drawer and dedicated tab viewing, and direct full-viewport rendered tab) to the Subfleet File Viewer while keeping `/content` attachment-only and Subfleet Web UI origin isolated.

## Key definitions and abbreviations

See [terms.md](terms.md), [web-monitor-file-viewer/terms.md](../web-monitor-file-viewer/terms.md), and [docs/terms.md](../../../terms.md).

- **RM30**: Roadmap item for sandboxed HTML preview in the File Viewer ([docs/roadmap.md](../../../roadmap.md#rm30implemented-sandboxed-html-preview-in-the-file-viewer)).
- **Startup bundle budget**: Pre-compressed Brotli transfer limits (`140 KiB` entry, `550 KiB` total startup) and lazy-load module boundaries enforced by `web/vite.config.ts`.

## Delivery Strategy

See [solution.md — Rollout and Data Migration](solution.md#rollout-and-data-migration).

## Main Changes

1. **Contract & Code Generation:** Extend [api/operator/main.tsp](../../../../api/operator/main.tsp) with `WebFilePreviewKind.html`, updated `WebFileResponse` docs, and `GetWebFilePreview` (`GET /api/v1/web/files/{token}/preview`), regenerating OpenAPI, Go types/client/webapi, consumer mocks, and TypeScript schemas (`task generate`).
2. **Backend Classification & Preview Handler:** Classify valid UTF-8 `.html`/`.htm` files (`<= 2 MiB`) as `PreviewHTML` (`media_type: text/html; charset=utf-8`, `language: xml`, `inline: FileInlineNone`) in `internal/usecase/webfile`, implement `OpenHTMLPreview` sharing bounded UTF-8 validation, and mount `serveWebFilePreview` in `internal/controller/web` returning `Content-Security-Policy: sandbox allow-scripts; frame-ancestors 'self'` alongside `nosniff`, `no-referrer`, and `no-store`, with unit, integration (`internal/app`), and public end-to-end (`tests/`) coverage.
3. **Frontend Deferred HTML Preview UI:** Export existing `fileUrl(token)` from `web/src/api/client.ts`; add deferred `web/src/components/fileviewer/HtmlPreview.tsx` and `HtmlPreview.css`; extend `FileViewerHeader`, `FileViewer`, and `FileViewerBody` for `Preview | Raw` toggle, `#L` raw start & line jump, coordinated `Raw -> Preview` refetch/cancellation (`refetch({ cancelRefetch: false })`, cancelling only when no download recovery is in flight), single-layer iframe scrolling on light default canvas, and standalone `Open rendered page in new tab` linking directly to `/preview`; add Vitest coverage and verify cold-load startup JS/CSS budgets.
4. **Documentation & Verification:** Update [docs/roadmap.md](../../../roadmap.md) and [docs/operation.md](../../../operation.md), run full repository quality gates (`task fmt`, `task fix_dry_run`, `task build-web`, `task lint`, `task check` with wall-time comparison against baseline), and perform live browser verification across desktop, Drawer, and `390×844` LAN viewports.

## Entities and Invariants

See [solution.md — Proposed Solution](solution.md#proposed-solution) and [solution.md — Security Considerations](solution.md#security-considerations).

## New Folders and Components

See [solution.md — Proposed Solution](solution.md#proposed-solution) (no new Go packages or folders; adds `web/src/components/fileviewer/HtmlPreview.tsx`, `web/src/components/fileviewer/HtmlPreview.css`, and `web/src/components/fileviewer/FileViewerHeader.css`).

## Backward Compatibility

No backward compatibility.

## Order of Work

Execution proceeds in three sequential build/code steps plus staged independent verification, shipping as one delivery (`UNT.01`):

1. **Step 1 — Baseline Measurement & Backend Vertical Slice (Contract + Usecase + Controller + Integration + E2E):**
   - Record pre-change `task check` wall time and `task build-web` startup Brotli JS/CSS sizes as baselines.
   - Update `api/operator/main.tsp`, `internal/controller/web/{types.go,interfaces.go}`, run `task generate` (updating `api/operator/*`, `internal/controller/web/interfaces_mock_test.go`, and `web/src/api/schema.gen.ts`), and update `api/operator/web_schema_test.go`.
   - Implement `internal/usecase/webfile/{classify.go,service.go}` and `internal/controller/web/{service.go,files.go}` following red-green-refactor TDD, updating and expanding unit tests (`internal/usecase/webfile/service_test.go`, `internal/controller/web/files_test.go`), daemon local+LAN integration tests (`internal/app/web_file_viewer_integration_test.go`), and public end-to-end tests (`tests/cases/web/`).
   - Verify with targeted Go unit, integration, and `itestkit` runs, then commit Step 1 locally.
2. **Step 2 — Frontend Vertical Slice & Early Independent Backend Behavioral Check (Parallel):**
   - **Track 2A (Frontend Implementation & Docs):** Export `fileUrl` from `web/src/api/client.ts`; implement `HtmlPreview.tsx`, `HtmlPreview.css`, and updates to `FileViewerHeader.tsx`, `FileViewer.tsx`, `FileViewerBody.tsx` following TDD; add Vitest tests in `FileViewerPage.test.tsx`, `FileViewerDrawer.test.tsx`, and `client.test.ts`; update `docs/roadmap.md` and `docs/operation.md`. Run frontend `vitest`, `biome`, and `typecheck` (deferring `task build-web` until Track 2B completes if Track 2B runs any Go test embedding `dist/`).
   - **Track 2B (Early Independent Behavioral Verification — Read-Only, Scoped to Step 1 Commit):** Independently verify Step 1's backend contract, classification, bounded validation, security headers, `/content` isolation, error codes, and local/LAN/E2E coverage against [prd.md](prd.md) and [solution.md](solution.md) without writing files or touching `internal/controller/web/dist/`.
3. **Step 3 — Integration, Build-Budget Verification, Quality Gates, & Live Browser Check:**
   - Resolve any findings from Track 2B (if any affect backend files, commit and note them for final re-verification).
   - Run `task build-web` and compare startup Brotli JS/CSS asset sizes and static import graph against baseline (`web/vite.config.ts` budgets).
   - Run `task fmt`, `task fix_dry_run` (analyze and fix if needed), `task lint`, and `task check` (confirming combined coverage threshold and wall time within 10% of pre-change baseline).
   - Commit verified Step 2+3 changes locally.
   - Start a real built `subfleet` daemon against synthetic test fixtures and verify live rendered UI, interactivity, `Preview | Raw` + `#L` jumps, light canvas on dark/light themes, responsive `1440×900` & `390×844` layouts, direct `/preview` tab, and real Chromium opaque-origin isolation (`window.origin === 'null'`, blocked parent DOM/storage/cookies/popups/forms/top-navigation, `403` on cross-origin `POST`, unchanged parent SPA CSP).
4. **Step 4 — Final Independent Verification (Parallel Read-Only Passes):**
   - Run four parallel read-only verification passes against the integrated state (reusing fresh Track 2B backend results if Step 1 backend files remained unchanged):
     - **Behavioral verification:** Frontend flows, `Raw -> Preview` refresh & cancellation vs download recovery, cross-stack integration, `SCN.01`-`SCN.06`, and any backend revisions after Step 1.
     - **UX & visual verification:** Exclusive owner of the live Playwright browser and temporary daemon port; inspects Drawer, Standalone desktop (`1440×900`), narrow LAN (`390×844`), dark/light Subfleet themes, unstyled HTML light canvas, header alignment, single-layer scrolling, and oversized/error states.
     - **Code quality review:** Go and TypeScript coding standards, comments, struct initialization, `mo.Option`, `encoding/json/v2`, named constants, test structure, and proportionality.
     - **Architectural review:** Implemented adherence to clean layer boundaries, dependency direction, TypeSpec contract alignment, `/content` isolation, and deferred frontend chunking.
   - Triage and fix any accepted findings, re-run affected gates, commit verified fixes, and present for final user acceptance.

### Delivery Boundaries

All steps ship and are accepted together as a single delivery (`UNT.01`) because the backend `preview_kind: "html"` contract, `/preview` endpoint, and frontend File Viewer rendering form one cohesive operator-visible capability with no staged deployment requirement.

## Overengineering and Overspecification Considerations

See [solution.md — Overengineering and Overspecification Considerations](solution.md#overengineering-and-overspecification-considerations). The plan keeps backend and frontend in two cohesive vertical assignments rather than fragmenting into per-file tickets, avoiding repeated context loading and merge churn. Implementation details such as internal helper naming inside `classify.go`, delayed-spinner timer helper structure (~150 ms), and exact test fixture file names remain left to the implementer.

## Deliveries

### Unit UNT.01: Sandboxed HTML Preview in the File Viewer

#### Goal
Deliver live sandboxed HTML preview across the File Viewer drawer, dedicated `/files/:token` tab, and direct full-viewport `/preview` tab, closing `PRM.01` (`PRB.01`, `PRB.02`) and fulfilling all approved requirements (`FRQ.01`-`FRQ.06`, `NRQ.01`-`NRQ.04`) and scenarios (`SCN.01`-`SCN.06`) in [prd.md](prd.md) following [solution.md](solution.md) and [mockup.html](mockup.html).

#### Behavior
- **Transcript & Markdown links to `.html`/`.htm`:** Clicking opens the File Viewer drawer in `Preview` mode (or `Raw` mode at highlighted lines when `#L...` / `:line` is present). `Ctrl`/`Cmd`/middle-click or Drawer `Open in new tab` opens the full-width `/files/:token` tab.
- **Mode switching & actions:** `Preview | Raw` switches seamlessly; `Preview -> Raw` uses in-memory source with zero network requests; `Raw -> Preview` refreshes inspection (`GET /api/v1/web/files/{token}`) without disturbing concurrent download recovery and updates `Raw`/`Copy`/`size` + `Preview` cleanly. `Copy` copies raw HTML source (disabled on 0-byte files). `Download` and `/content` always stream `application/octet-stream` as `attachment` with `nosniff`.
- **Direct rendered tab:** From standalone `/files/:token`, `Open rendered page in new tab` opens `GET /api/v1/web/files/{token}/preview` directly in a new tab with `Content-Security-Policy: sandbox allow-scripts; frame-ancestors 'self'`.
- **Isolation & fallbacks:** Embedded preview renders in `<iframe sandbox="allow-scripts" referrerPolicy="no-referrer">` on a `#ffffff` light default canvas with single-layer scrolling; parent SPA CSP is untouched; external CDNs/resources referenced by HTML are allowed; oversized (`> 2 MiB`) and binary/non-UTF-8 `.html` files show standard metadata cards (`413`/`415` on direct `/preview`), and non-HTML files are rejected (`415`) on `/preview`.

#### Work
- **Steps included:** Steps 1, 2, 3, and 4 above.
- **Affected files:**
  - Contract & generated code: `api/operator/main.tsp`, `api/operator/{openapi.yaml,types.gen.go,client.gen.go}`, `api/operator/webapi/server.gen.go`, `api/operator/web_schema_test.go`, `web/src/api/schema.gen.ts`.
  - Backend: `internal/controller/web/{types.go,interfaces.go,interfaces_mock_test.go,service.go,files.go,files_test.go}`, `internal/usecase/webfile/{classify.go,service.go,service_test.go}`, `internal/app/web_file_viewer_integration_test.go`, `tests/cases/web/` (new or extended JSONC case).
  - Frontend: `web/src/api/client.ts`, `web/src/api/client.test.ts`, `web/src/components/fileviewer/{HtmlPreview.tsx,HtmlPreview.css,FileViewerHeader.css,FileViewerHeader.tsx,FileViewer.tsx,FileViewerBody.tsx,FileViewerPage.test.tsx,FileViewerDrawer.test.tsx}`.
  - Docs: `docs/roadmap.md`, `docs/operation.md`.
- **Settled decisions and constraints (must not be reopened during implementation):**
  - Extensions: `.html` and `.htm` (case-insensitive, with symlink-target fallback); `.xml` and `.xhtml` stay plain text.
  - Size cap: 2 MiB (same `maxTextPreviewBytes` as Markdown/text).
  - Security policy: pure opaque-origin sandbox (`sandbox allow-scripts; frame-ancestors 'self'`), no CDN allowlist, no `connect-src 'none'`, no snapshot cache, no `preview_token`, no extra `/files/:token/preview` SPA route, no custom HTML 404 iframe page.
  - Standalone `Open rendered page in new tab` links directly to `/api/v1/web/files/{token}/preview` (`target="_blank" rel="noopener noreferrer"`).
  - Unrelated uncommitted changes in `docs/specs/features/web-workbench-launch-controls-and-workflow-descriptions/` must remain untouched and unstaged.

#### Requirements for the performer
- **Backend work:** Go Clean Architecture, TypeSpec + `oapi-codegen` + `mockgen` code generation, HTTP security headers/admission testing, `testify` unit/integration tests, and `itestkit` JSONC E2E tests.
- **Frontend work:** React + TypeScript + Ant Design + TanStack Query (including `QueryObserver` cancellation coordination with download recovery), Vitest + Testing Library, Vite chunk-boundary verification, and adherence to [mockup.html](mockup.html) and [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md).
- **Live verification & UX review:** Browser rendering via Playwright against a running Subfleet daemon to inspect layout, scrolling, themes, and real Chromium sandbox/CSP enforcement.

#### Verification
- **Contract & Go unit (`!integration`):** `api/operator/web_schema_test.go`, `internal/usecase/webfile/service_test.go` (`.html`/`.htm` vs `.xml`/`.xhtml`, symlink fallback, 0-byte, >2 MiB, growing file, NUL/invalid UTF-8, `OpenHTMLPreview` non-HTML `415` vs oversized `413` vs denied/missing), `internal/controller/web/files_test.go` (GET/HEAD 200 headers/CSP/Content-Length, no Range/206, 400 missing token, 404 dot segments & `grant_invalid` & `file_not_found`, 403/413/415/422/500, `/content?download=false` attachment preservation).
- **Daemon integration (`integration`):** `internal/app/web_file_viewer_integration_test.go` covering real local + LAN listeners, raw dot-segment targets, synthetic denied Antigravity path (never accessing real auth files), `Origin: null` `403` rejection on mutating requests, `/preview` vs `/content` headers, and restart/grant-expiry recovery.
- **End-to-end (`tests/` via `itestkit`):** Full daemon request-to-grant-to-preview-and-download chain for `.html` artifacts (including non-HTML preview rejection and `/content` attachment invariant).
- **Frontend unit/component (Vitest):** `FileViewerPage.test.tsx`, `FileViewerDrawer.test.tsx`, `client.test.ts` covering `Preview | Raw`, `#L` initial `Raw` + chip jump, `Copy` raw HTML (and disabled on 0-byte), Drawer `Open in new tab` -> `/files/:token`, Standalone `Open rendered page in new tab` -> `/preview`, `Raw -> Preview` refresh/edit/error/oversized/binary, cancellation on `Raw`/chip while verifying download recovery is never reverted to an expired token, nested Markdown -> HTML -> Back, and `sandbox="allow-scripts"` (no `allow-same-origin`) + `referrerPolicy="no-referrer"`.
- **Production bundle & live browser:** `task build-web` startup JS/CSS Brotli measurement vs baseline; live Playwright test against built daemon covering `SCN.01`-`SCN.06` and responsive `1440×900` / `390×844` dark/light rendering.

#### Exit criteria
- All unit, integration, E2E, and Vitest suites pass (`task check`, `cd web && npm test`).
- `task fmt`, `task fix_dry_run` (clean), `task build-web` (within startup budgets, deferred `HtmlPreview` JS/CSS absent from startup assets), and `task lint` pass cleanly.
- `task check` wall time does not grow by more than 10% over pre-change baseline (or any growth is justified).
- Live Chromium browser verification confirms visual quality, interactivity, and opaque-origin sandbox enforcement across Drawer, Standalone, Direct tab, desktop, and `390×844` viewports.
- All independent verification passes complete with accepted findings resolved.

#### Relation
- **Edit dependencies:** Step 2A (Frontend) depends on Step 1's regenerated `web/src/api/schema.gen.ts` (`task generate`). Step 3 (Integration/Docs/Gates) depends on Steps 1 and 2A.
- **Shared-resource conflicts (checks & builds):**
  - `internal/controller/web/dist/` is written by `task build-web` and embedded by `go test` / `go build` on `internal/controller/web` and `internal/app`. Track 2B (read-only backend check) must not run concurrently with `task build-web`; `task build-web` runs in Step 3 after Track 2B finishes, and Track 2A runs only `vitest`/`biome`/`typecheck` during parallel execution.
  - Temporary daemon HTTP port and Playwright browser session are owned exclusively by the UX/visual verification pass during Step 4 (other Step 4 passes remain strictly static/in-process without launching browsers or binding ports).
  - Git staging/commits are serialized exclusively by the coordinator, preserving unrelated uncommitted files in `docs/specs/features/web-workbench-launch-controls-and-workflow-descriptions/`.

#### Risks
- **Risk 1 (MEDIUM):** `Raw -> Preview` query cancellation interfering with an overlapping `Download` grant recovery (returning cached expired token as success). *Mitigation:* Both join active inspection via `refetch({ cancelRefetch: false })`; `Raw`/chip transition cancels only when `!pendingDownload.current`, verified by dedicated Vitest test.
- **Risk 2 (MEDIUM):** Accidental inclusion of `HtmlPreview.css` or `HtmlPreview.tsx` in the eager startup chunk. *Mitigation:* Keep `HtmlPreview.tsx` imported solely by `FileViewerHeader.tsx` and `FileViewerBody.tsx` (both behind lazy `FileViewer`), verify emitted `dist/` startup JS and CSS assets under `task build-web`.
- **Risk 3 (LOW):** Existing `.html` expectations in `internal/usecase/webfile/service_test.go` and `api/operator/web_schema_test.go` failing due to intentional reclassification from `text` to `html`. *Mitigation:* Update those exact assertions in Step 1 while keeping `.xml`/`.xhtml` text tests and `/content` attachment isolation tests intact.

## Test Strategy

Combines four verification tiers:
1. **In-process unit tests:** Go (`webfile`, `controller/web`, `api/operator` schema) + Frontend Vitest (`FileViewerPage`, `FileViewerDrawer`, `client`) covering all state transitions, edge cases, and security headers deterministically.
2. **Real-daemon integration & E2E tests:** `internal/app/web_file_viewer_integration_test.go` (local + LAN listeners, synthetic denied paths, admission) and `tests/` (`itestkit` public API chain) run under `-race` via `task check`.
3. **Production asset & startup check:** `task build-web` budget verification plus before/after compressed startup JS/CSS inspection.
4. **Live browser & independent UX/behavioral/code/architecture verification:** Real Chromium rendering against the compiled daemon verifying visual fidelity, single-layer scroll, narrow viewport header fit, and real browser sandbox enforcement.
*Known unchecked limits:* Non-Chromium browser engines (Firefox/Safari) and external HTTPS reverse proxies are not exercised in the local environment and will be recorded explicitly if not tested.

## Dependencies and Resourcing

No new external Go or npm dependencies. Uses existing project toolchain (`go 1.27`, `task`, `tsp`, `oapi-codegen`, `mockgen`, `vite`, `vitest`, `biome`, `golangci-lint`, `Playwright`).

## Project Definition of Done

- All requirements (`FRQ.01`-`FRQ.06`, `NRQ.01`-`NRQ.04`) and scenarios (`SCN.01`-`SCN.06`) implemented and verified.
- `docs/roadmap.md` updated (`RM30` marked implemented with accurate summary and links to spec documents) and `docs/operation.md` updated to mention sandboxed HTML preview.
- `task fmt`, `task fix_dry_run`, `task lint`, `task build-web`, `task check`, and `cd web && npm test` all green, with local commits cleanly scoped to RM30 files only.

## Assumptions

- Local Chromium via Playwright is available in the verification environment (confirmed during conceptual mockup inspection).
- Pre-change `task check` baseline passes cleanly on `master` (`18423fa`).

## Open Questions

No open questions.

## Standards Deviations

- **`GetWebFilePreview` manual mux mount under `@tag("streaming")`:** Follows the repository's existing convention (`GetWebFileContent`, `GetWebStream`) where non-JSON binary/HTML endpoints are specified in TypeSpec (`api/operator/main.tsp`) so OpenAPI, Go client, and TypeScript schemas are generated, while excluded from strict JSON server stubs via `server.codegen.yaml` and mounted directly on `s.apiMux` in `internal/controller/web/service.go` for direct HTTP header and raw-byte control.

## References

- [problem.md](problem.md) - Approved problem statement and boundaries.
- [terms.md](terms.md) - Feature glossary.
- [prd.md](prd.md) - Approved requirements and critical scenarios.
- [mockup.html](mockup.html) - Approved conceptual UI mockup.
- [solution.md](solution.md) - Approved and architecturally assessed technical solution.
- [Taskfile.yml](../../../../Taskfile.yml) - Repository generation, build, lint, and test tasks.
