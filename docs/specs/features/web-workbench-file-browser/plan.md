# Delivery Plan: Web Workbench Project & Host File Browser (RM14, RM14.1, RM14.2)

End-to-end implementation plan for the read-only Web Workbench `Files` tab (`Project` tree and `File system` host browser), reusable center `FileViewer` preview tab with interactive line/range references, inverse literal reference round-trip parsing, and composer `@` direct path completion.

## Key definitions and abbreviations

See [`terms.md`](terms.md) for feature terminology (`Project mode`, `File system mode`, `Reusable preview tab`, `Line selection`, `Reference action`, `Default path form`, `Direct path navigation`, `File grant`).

## Delivery Strategy

See [`solution.md`](solution.md#rollout-and-data-migration): single delivery with no database migrations, no new configuration toggles, regenerated TypeSpec/OpenAPI/Go/TS contracts (`task generate`), and embedded Vite static build (`task build-web`).

## Main Changes

1. Extend `api/operator/main.tsp` with project tree, project search, host entries, browser file open, and structured `@` mentions contracts, and regenerate Go and TypeScript bindings.
2. Harden `internal/infra/hostfile` with pre-probe `ResolvePath` (preserving physical `..` across symlinks) and enforce it across checkout verification, `projectdir.Browser`, `projectdir.Review`, and existing `projectdir.Service.ListDirectories`.
3. Add `internal/usecase/filebrowser`, `workspace` registered-root verification (`RegisteredTaskCheckout`), `webfile.OpenBrowserFile`, `projectdir.Browser` (with fixed `git check-ignore` invocation), and RM14.2 direct path navigation in `workbench.Reviewer.Mentions`.
4. Implement the closed inverse reference grammar across `internal/pkg/fileref`, `web/src/utils/fileReferences.ts`, `web/src/utils/fileTokens.ts`, and `web/src/markdown/render.ts`.
5. Build the Web Workbench right `Files` tab (`Project` + `File system`), reusable center `FileViewer` preview tab with interactive `CodeViewer` line/range selection and `ReferenceBar`, laid-out `inert` Chat stage preserving Virtuoso scroll position, continuously mounted `Composer` with live `insertReference` and `@` `ArrowRight`/`›` folder drill-down, and narrow-viewport overlay handoff.
6. Add unit, integration, and end-to-end JSONC tests; update `docs/roadmap.md`, `docs/arch.md`, and `docs/operation.md`; execute staged independent verification including dark/light desktop and narrow-viewport live visual checks.

## Entities and Invariants

See [`solution.md`](solution.md#data-models) and [`solution.md`](solution.md#behavior-and-configuration).

## New Folders and Components

See [`solution.md`](solution.md#folder-structure).

## Backward Compatibility

No backward compatibility (per `AGENTS.md`). Existing `RM10` token routes (`/api/v1/web/files/{token}*`), `FileViewerDrawer`, `/files/:token`, `Changes`/`DiffView`, and `/api/v1/web/directories` wire contracts are preserved without regression; `GET /api/v1/web/tasks/{id}/mentions` transitions cleanly to `{ base_path, items, truncated }`.

## Order of Work

1. **Step 1 — Shared API Contract, Inverse `fileref` Parser, & Pre-Probe `hostfile` Resolver** (sequential prerequisite; role: `coder`).
   - Prerequisite because `api/operator/main.tsp` codegen (`task generate`) produces shared Go and TypeScript types required by both backend and frontend steps, and `hostfile.ResolvePath` is required by `projectdir` and `workspace`.
2. **Step 2 — Complete Backend Implementation & Backend/E2E Tests** (depends on Step 1; parallel with Step 3; role: `coder`).
   - Edits strictly under `internal/` and `tests/`. Runs Go unit/integration/e2e tests and `ifaceguard` without rebuilding `internal/controller/web/dist/`.
   - Local commit on verified completion, followed immediately by an **early independent `behavior-assessor`** scoped to the Step 1+2 backend commit running in parallel with Step 4.
3. **Step 3 — Frontend API Client, Inverse Reference Utils, Transcript Renderers, & Composer `@`/Insertion (`RM14.2` + Caret Foundation)** (depends on Step 1; parallel with Step 2; role: `coder`).
   - Edits strictly under `web/src/api/`, `web/src/utils/`, `web/src/markdown/`, `web/src/components/composer/`, and their tests (`web/src/integration/composer*.test.tsx`). Runs `npm --prefix web test -- --run`, `typecheck`, and `lint` (no `vite build`).
4. **Step 4 — Frontend `Files` Tab (`RM14` + `RM14.1`), Reusable Center `FileViewer` Preview Tab, Interactive `CodeViewer` Selection, & Shell Integration** (depends on Step 3; parallel with early backend `behavior-assessor`; role: `coder`).
   - Edits under `web/src/state/`, `web/src/components/files/`, `web/src/components/fileviewer/`, `web/src/components/task/`, `web/src/components/shell/`, `web/src/styles.css`, `web/vite.config.ts`, and Web tests.
   - Verifies Vitest suite and `task build-web` (including Brotli startup bundle budgets and lazy-load checks).
5. **Step 5 — Documentation Sync & Full Quality Gate** (depends on Step 2, Step 4, and any fixes from early backend `behavior-assessor`; role: `coder`).
   - Updates `docs/roadmap.md`, `docs/arch.md`, and `docs/operation.md`.
   - Runs `task fmt`, `task fix_dry_run`/`task fix`, `task build-web`, `task lint`, `npm --prefix web test -- --run`, and timed `task check` (comparing wall time to baseline).
6. **Step 6 — Final Independent Verification & Local Commits** (depends on Step 5; parallel fresh read-only assessments):
   - Reuses the fresh early backend `behavior-assessor` result for unchanged backend commits, and splits remaining verification across parallel independent passes:
     - `behavior-assessor` (frontend RM14/RM14.1/RM14.2 + full end-to-end backend-to-frontend flows, reference round-trip, narrow overlay, and any backend deltas since Step 2).
     - `arch-assessor` (implemented Go + Web boundaries, import DAG, `ifaceguard`, single-owner invariants).
     - `code-quality` split into two parallel passes: Go backend pass (`api/`, `internal/`, `tests/`) and Web frontend pass (`web/`).
     - `ux-assessor` (live rendered Web Workbench verification via Playwright across dark and light themes at desktop `1280×800` and narrow `390×844` viewports).

### Delivery Boundaries

Single delivery unit (`UNT.01`): all three workstreams (`RM14`, `RM14.1`, `RM14.2`) ship and are accepted together in one final acceptance pass.

## Overengineering and Overspecification Considerations

- See [`solution.md`](solution.md#overengineering-and-overspecification-considerations) for all architectural complexity justifications and accepted limitations (whitespace-delimited `@` trigger, omitted drill-in for whitespace/`@` directory names, ambiguous mixed-quote/terminal-locator exotic filenames, `git ls-files` default search excluding empty dirs, explicit refresh over FS watchers, admission-time Project containment transitioning to standard RM10 grant reads, non-serialized delete-vs-grant race, and pre-existing `projectdir → hostfile` adapter edge).
- Overspecification avoided: concrete internal helper decomposition, exact search/completion debounce values (~120–200ms), CSS class names inside `web/src/components/files/`, and Ant Design menu micro-structure remain at the implementer's discretion within Workbench UI guidelines.

## Deliveries

### Unit UNT.01: Web Workbench Project & Host File Browser (RM14, RM14.1, RM14.2)

#### Goal

Deliver the full RM14, RM14.1, and RM14.2 specification in [`prd.md`](prd.md) and [`solution.md`](solution.md) under the settled scope and trusted local/LAN access policy.

#### Behavior

- Right inspector displays `Activity`, `Changes`, and `Files` (`?panel=files`), preserving independent `Project` and `File system` states per chat plus persisted recent host folders.
- `Project` mode anchors strictly to the task's verified registered working directory without following symlinks and excluding `.git` (file or directory); lazy expansion, Git-ignored toggle, search, refresh, and row `⋮` copy/insert menus work without substituting the main checkout or observed child origins.
- `File system` mode browses one host folder at a time with clickable breadcrumbs, editable path completion (`100` cap, `~` expansion), `Back`/`Forward`/`Up`/`Home`, recent folders, current-folder filter, and `Show hidden files`.
- Clicking a file opens a single reusable center preview tab beside `Chat` (reusing `FileViewer` with `presentation="center"`, nested Markdown `← Back`, `Preview | Raw`, `Copy contents`, `Download`, `Open in new tab`) over an `inert` laid-out Chat stage while keeping `Composer` continuously mounted.
- Plain text/source and `Raw` Markdown/HTML support click, Shift-click, and text-selection line ranges (`#L12`, `#L31-L36`) using original 1-based line numbers; `ReferenceBar` and row menus offer relative and absolute `Insert into chat` (omitted when main editor is not mounted/editable) and `Copy`, using one inverse literal quoting grammar that round-trips cleanly through chat transcripts.
- Composer `@` supports `@internal/`, `@./`, `@../`, `@~/`, `@/` alongside ranked workspace search, with `Enter`/`Tab`/click inserting formatted paths and `ArrowRight` / `›` button drilling into eligible directories.
- Pre-probe protected-path policy applies across checkout verification, `ListProjectTree`, `SearchProjectFiles`, `ListHostEntries`, `ListDirectories`, `GetMentions`, and `OpenBrowserFile` on both local and LAN listeners.

#### Work

- **Settled decisions (do not revisit without unaccounted system facts)**:
  - Full RM14 + RM14.1 + RM14.2 scope; local and LAN parity without a new config toggle.
  - Strict `webfile` → `filebrowser` (`BrowserPathResolver`) consumer ownership for `POST /api/v1/web/files/open`; acyclic construction order in `internal/app/service.go`.
  - Registered task origin only (`VisibleRootsCTE` via `RegisteredTaskCheckout`, never observed-only `NavigationCTE` fallback); frontend checks `task.origin === 'registered' && Boolean(task.physical_cwd)`.
  - Pre-probe `hostfile.ResolvePath` preserving physical `..` across symlinks; Git subprocesses run only on already-verified non-denied roots, `check-ignore` without `--literal-pathspecs`.
  - Inverse reference grammar in `fileReferences.ts`, `fileref`, `fileTokens.ts`, and `markdown/render.ts` (`codespan` inner-link fallback).
  - Reused `FileViewer` with lightweight `previewStack` descriptors (no duplicate `initialDoc` in state map), `inert` laid-out Chat stage, and live main-editor `insertReference` (`work.ready && !failed`) with narrow overlay dismiss+focus handoff.
- **Step assignments**: Steps 1–5 executed by `coder` subagents per the Order of Work above; Step 6 executed by fresh independent `behavior-assessor`, `arch-assessor`, `code-quality`, and `ux-assessor` subagents.

#### Requirements for the performer

- Go 1.27, TypeSpec / `oapi-codegen`, `gomock`, Clean Architecture (`ifaceguard`, `exhaustruct_v5`, `encoding/json/v2`, `samber/mo`, `samber/lo`), `itestkit` JSONC tests (`AGENTS.md`).
- React 19, TypeScript, TanStack Query, CodeMirror 6, Ant Design, Vitest / Testing Library, Vite chunk budgets, and Workbench UI guidelines (`docs/guidelines/ui-controls-and-navigation.md`, `docs/guidelines/ui-time-and-metadata.md`).
- Visual and interactive browser verification via Playwright against the running daemon in dark and light themes at desktop (`1280×800`) and narrow (`390×844`) viewports.

#### Verification

- **Step 1**: Go unit & integration tests (`./api/operator/...`, `./internal/pkg/fileref/...`, `-tags=integration ./internal/infra/hostfile/...`).
- **Step 2**: Go package unit & integration tests across `internal/repository/workspace`, `internal/usecase/{workspace,filebrowser,webfile,workbench}`, `internal/infra/projectdir`, `internal/controller/web`, `internal/app`, plus E2E JSONC suite (`tests/cases/workbench/file_browser.jsonc` & updated `review_mentions_changes_diff.jsonc`), `ifaceguard`, and early independent `behavior-assessor`.
- **Step 3 & 4**: Vitest unit & shell/composer/viewer integration suites (`npm --prefix web test -- --run`), TypeScript `typecheck`, Biome `lint`, and `task build-web` startup bundle budget check.
- **Step 5 & 6**: `task fmt`, `task fix_dry_run`, `task lint`, timed `task check` (race detector + >=90% combined coverage + <=10% wall-time check vs baseline), live daemon Playwright smoke & dark/light desktop/narrow screenshots, and parallel independent assessments (`behavior-assessor`, `arch-assessor`, `code-quality` Go + Web, `ux-assessor`).

#### Exit criteria

- All `FRQ.01`–`FRQ.16`, `NRQ.01`–`NRQ.04`, and `SCN.01`–`SCN.12` pass automated and live verification.
- `task fmt`, `task lint`, `task build-web`, `npm --prefix web test -- --run`, and `task check` pass cleanly with combined coverage >=90% and no unjustified wall-time regression above 10%.
- All triaged findings from independent `behavior-assessor`, `arch-assessor`, `code-quality`, and `ux-assessor` passes are resolved and re-verified, and all verified changes are committed locally.

#### Relation

- **Step 1 → Step 2 & Step 3**: Edit and build dependency (shared generated Go/TS API contracts and `hostfile.ResolvePath`).
- **Step 2 ↔ Step 3**: Independent for edits and package checks — Step 2 edits only `internal/` & `tests/` and runs Go tests (without rebuilding `dist/`); Step 3 edits only `web/src/{api,utils,markdown,components/composer}` and runs Vitest/tsc/Biome (without `vite build`).
- **Step 3 → Step 4**: Edit dependency (`web/src/api/`, `fileReferences.ts`, and `Composer.insertReference`).
- **Early backend `behavior-assessor` ↔ Step 4**: Independent — early assessor is strictly read-only on committed Go backend while Step 4 edits `web/`.
- **Step 5**: Serialized after Step 2 and Step 4 because `task build-web`, `task lint`, and `task check` write `internal/controller/web/dist/` and exercise the combined binary.
- **Step 6 assessments**: Parallel read-only passes against the built/running verified state (with Playwright browser checks reading a dedicated ephemeral daemon port to avoid conflicting with any other port).

#### Risks

- **MEDIUM — Vite startup bundle budget regression**: Importing viewer or highlight.js code statically from `FilesPane` or `DraftEditor` would breach the 140/550 KiB Brotli startup budget. Mitigation: keep `CenterFilePreview` behind `React.lazy` + `ChunkErrorBoundary`, keep `fileReferences.ts` pure/dependency-free, and enforce via `task build-web`.
- **MEDIUM — Virtuoso scroll/follow drift when toggling Chat ↔ Preview**: Layout or resize observers during live messages can shift reading position. Mitigation: use laid-out `inert` stage overlay matching `.sf-review` and verify explicitly in real browser tests across paused and tail-following modes.
- **MEDIUM — CodeMirror mousedown acceptance racing `›` directory drill**: Tooltip container listens to bubbled `mousedown`. Mitigation: stop propagation and prevent default on `›` `mousedown` and test with real mounted CodeMirror DOM events.
- **LOW — `task check` wall-time growth from new integration tests**: Mitigation: keep integration fixtures lightweight in tempdirs with fast signals (no fixed sleeps) and compare timed `task check` against baseline.

## Test Strategy

Combine four layers:
1. Fast in-process Go unit tests (`!integration`) covering pure `fileref` inverse grammar, `filebrowser`/`webfile`/`workbench`/`workspace` use cases with mockgen mocks, and `controller/web` HTTP status/error mappings.
2. Go integration tests (`//go:build integration`) exercising real filesystem, synthetic deniers, two-target symlink-`..` fixtures, linked Git worktrees (`.git` regular file), `git check-ignore`, and real local/LAN daemon listeners, plus public `itestkit` JSONC E2E tests in `tests/cases/workbench/`.
3. Vitest unit and mounted React/CodeMirror integration tests covering `fileReferences.ts`, `fileTokens.ts`, `markdown/render.ts` codespans, `DraftEditor` `@` drill-in & caret insertion, `CodeViewer` line/range selection, `FilesPane`/`ProjectTree`/`HostBrowser`, `CenterFilePreview`, and `MonitorShell` narrow-overlay focus handoff.
4. Real-browser Playwright verification against a live Subfleet daemon in dark and light themes at desktop (`1280×800`) and narrow (`390×844`) viewports, plus independent `behavior-assessor`, `arch-assessor`, `code-quality`, and `ux-assessor` passes.

## Dependencies and Resourcing

No external dependencies or package installations required; reuses existing Go toolchain, TypeSpec/oapi-codegen, React, Ant Design, CodeMirror 6, TanStack Query, Highlight.js, Marked, DOMPurify, and Playwright MCP server.

## Project Definition of Done

- Feature docs (`problem.md`, `terms.md`, `prd.md`, `solution.md`, `plan.md`) complete and aligned with implemented behavior.
- `docs/roadmap.md`, `docs/arch.md`, and `docs/operation.md` updated.
- `task fmt`, `task fix_dry_run`, `task lint`, `task build-web`, `npm --prefix web test -- --run`, and `task check` pass with >=90% coverage and bounded wall time.
- Independent verification passes completed and clean local commits created.

## Assumptions

- `internal/controller/web/dist/index.html` already exists from baseline checks so Step 2 Go tests run without concurrently invoking `task build-web` while Step 3 edits `web/src/`.

## Open Questions

No open questions.

## Standards Deviations

- `internal/infra/projectdir` retains its pre-existing direct dependency on `*hostfile.Service` across `Service`, `Review`, and `Browser` rather than refactoring the shared filesystem adapter layer out of scope; documented in `solution.md`.

## References

- [`problem.md`](problem.md) — problem statement.
- [`terms.md`](terms.md) — terminology.
- [`prd.md`](prd.md) — requirements and critical scenarios.
- [`solution.md`](solution.md) — technical solution.
- [`mockup.html`](mockup.html) — conceptual workflow guide.
