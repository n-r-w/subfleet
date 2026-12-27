# Delivery Plan: RM50 Shared Settings and RM46 Web Workbench Git Operations

Deliver [RM50 Shared Settings in SQLite](../shared-settings/prd.md) and [RM46 Git Operations in Web Workbench](prd.md) together as one cohesive delivery with incremental locally committed vertical slices and staged independent verification.

## Key definitions and abbreviations

See [RM50 terms](../shared-settings/terms.md), [RM46 terms](terms.md), and [docs/terms.md](../../../terms.md).

## Delivery Strategy

See [RM50 Technical Solution](../shared-settings/solution.md#rollout-and-data-migration) and [RM46 Technical Solution](solution.md#rollout-and-data-migration).

## Main Changes

1. Add the extensible `shared_settings` SQLite persistence, typed inheritance resolver (`project -> global -> default`), and Operator API (`RM50`).
2. Add selected-checkout Git inspection (`All changes`, `Uncommitted`, `Recent commits`, `Committed` vs selectable base), safe Git mutations, hosted GitHub (`gh`) / GitLab (`glab`) review discovery and creation, and isolated one-shot AI commit/review drafting via `pi` and `codex` backed by `RM50` (`RM46`).
3. Redesign Web Workbench `Changes` as a lazy-loaded panel with state-driven primary action recommendations, single-file diffs across local and historical layers, lazy-loaded `GitReviewDrawer`, and lazy-loaded global/project writing settings UI respecting startup Brotli bundle budgets.
4. Add full unit, integration, frontend, and `itestkit` end-to-end test coverage, and update `docs/roadmap.md`, `docs/arch.md`, and `README.md`.

## Entities and Invariants

See [RM50 Technical Solution](../shared-settings/solution.md#data-models) and [RM46 Technical Solution](solution.md#data-models).

## New Folders and Components

See [RM50 Technical Solution](../shared-settings/solution.md#folder-structure) and [RM46 Technical Solution](solution.md#folder-structure).

## Backward Compatibility

See [RM46 Technical Solution](solution.md#contracts). Existing `GET /api/v1/web/tasks/{id}/changes` and `GET /api/v1/web/tasks/{id}/diff` callers omitting new optional query parameters continue receiving all existing required fields unchanged. Existing `projects.setup_script` and `projects.memory_excluded` columns remain unchanged.

## Order of Work

1. **Step 1 — RM50 Shared Settings vertical slice (sequential, `coder`)**:
   - SQLite migration `029_shared_settings.sql` + migration tests (`latest = 29`, v28→v29 upgrade), `internal/domain/settings`, `internal/repository/settings`, `DeleteProjectRegistryTx` cleanup, `internal/usecase/settings`, `api/operator/main.tsp` RM50 routes + `task generate`, `internal/controller/web/settings.go`, `internal/app` wiring, and package unit/integration tests.
   - Local commit once verified.
   - **Early independent `behavior-assessor`** runs read-only against Step 1's commit range in parallel with Step 2/3.
2. **Step 2 — RM46 contracts, domain, and consumer ports prerequisite (sequential, `coder`)**:
   - `api/operator/main.tsp` RM46 extensions and routes + `task generate` (`oapi-codegen` + `schema.gen.ts`).
   - `internal/domain/gitops/`, `internal/usecase/gitops/interfaces.go`, `internal/usecase/workbench/interfaces.go` (`GitInspector`, `WorkspaceCheckouts`), `internal/controller/web/interfaces.go` (`GitOpsUsecase`, extended `ReviewUsecase`).
   - Enables parallel Step 3 slices with zero overlapping files or codegen contention.
3. **Step 3 — RM46 backend adapters and core usecase (3 parallel `coder` assignments on disjoint packages)**:
   - **3A (`coder`)**: `internal/infra/gitworktree` (`ObserveRefs` shared helper) + `internal/infra/gitops/` (`service.go`, `inspect.go`, `write.go`, `draft_diff.go`) + real-repo integration tests covering `SCN.01`–`SCN.08` Git safety invariants.
   - **3B (`coder`)**: `internal/infra/hostreview/` (`gh`/`glab` CLI adapter + URL parser + unit/integration tests with stub executables) + `internal/infra/driver/proc` (`RunWithStdinStdout`) + `internal/infra/driver/{pi,codex}/textgen.go` (+ stub tests).
   - **3C (`coder`)**: `internal/usecase/gitops/` (`service.go`, `mutations.go`, `review.go`, `draft.go`, mockgen mocks, comprehensive unit tests covering state guards, partial failures, hosted review fallbacks, and RM50 writing preferences).
4. **Step 4 — RM46 backend integration, controller handlers, and app wiring (sequential, `coder`)**:
   - `internal/usecase/workspace` (`ResolveCheckoutBinding`), `internal/repository/inspection` (optional `TaskBackend` in `ReviewDirectories`), `internal/usecase/workbench` (`Reviewer` extensions + `CheckoutAuthorizer`), `internal/controller/web` (`review.go`, `review_types.go`, `gitops.go`), `internal/app` wiring (including RM50 `git.commit` and `git.review` namespace registrations and `TextGenerator` map), and backend unit/integration tests.
   - Run Go build, `ifaceguard`, `golangci-lint`, unit and package integration tests. Local commit once verified.
   - **Early independent `behavior-assessor`** runs read-only against Steps 2–4 commit range in parallel with Step 5.
5. **Step 5 — Web Workbench UI for RM50 + RM46 (sequential, `coder`)**:
   - `web/src/api/{settings,git}.ts`, `web/src/state/{fleetRefresh,useReview}.ts`.
   - Lazy `ChangesPanel` (`ChangesPanel.tsx`, `gitDecision.ts`, `ChangesToolbar.tsx`, `CommitComposer.tsx`, `ChangesTree.tsx`, `changes.css`), updated `DiffView` (`Changes.tsx`), lazy `GitReviewDrawer` (`GitReviewDrawer.tsx`, `git-review.css`), lazy `GitSettingsSection` + `ProjectGitSettingsTab` (`git-settings.css`), `web/build/startupPolicy.ts` updates.
   - Run Vitest suite, `npm run lint`, `npm run typecheck`, and `task build-web` verifying Brotli startup budgets (`<= 140 KiB` entry / `<= 550 KiB` total). Local commit once verified.
6. **Step 6 — End-to-End `itestkit` coverage and documentation updates (sequential, `coder`)**:
   - Add `tests/cases/workbench/shared_settings.jsonc` and `tests/cases/workbench/git_operations.jsonc` (plus any minimal `tests/internal/` fixture handlers for stub `gh`/`glab`/`pi`/`codex` binaries).
   - Update `docs/roadmap.md`, `docs/arch.md`, and user-facing `README.md`.
   - Run `task fmt`, `task fix_dry_run`, `task lint`, `task build-web`, and `task check` (verifying `>= 90.0%` combined coverage and wall time within 10% of the `92.10s` baseline). Local commit once verified.
7. **Final verification (`verify` stage)**:
   - Reuse fresh early behavioral results for unchanged backend commits where applicable; run final independent `behavior-assessor` (UI, E2E, cross-step interactions), `ux-assessor` (live Playwright visual audit in dark and light themes at Desktop and Narrow/Mobile viewports), `code-quality`, `arch-assessor`, and `simplification-assessor`.
   - Triage findings by proportionality, apply fixes, re-verify full checks, and commit verified fixes locally.

### Delivery Boundaries

Single delivery unit (`UNT.01`) shipping `RM50` and `RM46` together. No staged deployment split is needed for a single-owner local daemon.

## Overengineering and Overspecification Considerations

- All approved simplifications and accepted limits from [RM50 solution.md](../shared-settings/solution.md#overengineering-and-overspecification-considerations) and [RM46 solution.md](solution.md#overengineering-and-overspecification-considerations) remain binding during implementation:
  - Native isolated one-shot CLI flags in `pi` and `codex` only (no custom RPC text-gen clients, no ACP `TextGenProfile`).
  - Local per-root mutex inside `usecase/gitops` (no cross-usecase `CheckoutGate` coupled to `RemoveWorktree`).
  - `hostfile` pre-exclusion on reads, diffs, and AI draft inputs (no whole-tree pre-blocking on `Commit`/`Checkout`/`Pull`).
  - `expected_branch` + `expected_index_hash` on Commit; explicit `remote`/`destination_branch` + `--force-with-lease=<dest>:<oid>` on Publish/Force-Push; non-forcing `checkout-index --` for deleted tracked restore.
  - `RM50` supports `string | bool` in one `sqlite.Transact` (`ApplyPatch`) for registered projects without an extra service mutex or cross-repository `projects` insertion.
- Implementation discretion: internal helper decomposition, exact icon choices within project UI guidelines, and test fixture organization.

## Deliveries

### Unit UNT.01: Shared Settings (RM50) and Web Workbench Git Operations (RM46)

#### Goal
Deliver [RM50 PRD](../shared-settings/prd.md) and [RM46 PRD](prd.md) end to end, verified against [RM50 scenarios](../shared-settings/scenarios.md), [RM46 scenarios](scenarios.md), [mockup.html](mockup.html), and project UI guidelines.

#### Behavior
- Operators configure global and per-project Git writing preferences in Web Workbench Settings and Project Settings (`RM50`), surviving restarts and syncing across tabs.
- Operators inspect `All changes`, `Uncommitted`, and `Recent commits` (with selectable base branch, compressed directory tree, path search, and single-file diffs), execute safe staging/discard/delete-untracked/commit/push/publish/force-with-lease/fetch/pull/branch commands, optionally draft commit and MR/PR text via `pi`/`codex`, and create or open GitHub PRs and GitLab MRs (`RM46`).

#### Work
- Steps 1–6 above, honoring every contract in [RM50 solution.md](../shared-settings/solution.md) and [RM46 solution.md](solution.md).
- Settled decisions preserved across all assignments: `Push` first after partial commit (`QST.01`); `Changes`-only in-place hover stat replacement (`FRQ.06`); lazy-loaded `ChangesPanel`, `GitReviewDrawer`, and Git settings panels (`FND.11`); all accepted limits above.

#### Requirements for the performer
- Go 1.27 (`encoding/json/v2`, `mo.Option`, `exhaustruct_v5`, `mockgen`, `ifaceguard`, `goose` migrations, TypeSpec + `oapi-codegen`).
- React 19 / TypeScript / Ant Design / TanStack Query / Vite bundle policy (`startupPolicy.ts`) / Vitest / Biome.
- Real temporary Git repositories and stub `gh`/`glab`/`pi`/`codex` CLI fixtures without live network or LLM calls.

#### Verification
- Package unit tests (`//go:build !integration`) and package integration tests (`//go:build integration`) across all new/changed Go packages.
- Frontend Vitest unit and integration tests (`web/src/components/changes/`, `web/src/components/settings/`), Biome lint, TypeScript typecheck, and `task build-web` startup bundle verification.
- End-to-end `itestkit` JSONC tests in `tests/cases/workbench/` exercising full HTTP → controller → usecase → repository/infra → SQLite/Git/stub-CLI flows.
- Live Playwright visual inspection in both dark and light themes at Desktop and Narrow/Mobile viewports by `ux-assessor`.

#### Exit criteria
- `task fmt`, `task lint`, `task build-web`, and `task check` pass cleanly with combined coverage `>= 90.0%` and wall time within 10% of the `92.10s` baseline (or justified).
- All `RM50` (`SCN.01`–`SCN.05`) and `RM46` (`SCN.01`–`SCN.09`) scenarios pass automated and independent behavioral/UX/architecture/quality/simplification checks.

#### Relation
- Edits: Step 1 precedes Step 2 (shared `api/operator/main.tsp` and `task generate`). Step 2 precedes Step 3A/3B/3C (shared interfaces/generated types). Step 3A/3B/3C run in parallel on strictly disjoint packages. Step 4 depends on Step 3A/3B/3C. Step 5 depends on Step 2 generated TS API (runs sequentially after Step 4 so `web/dist` and workspace checks never contend). Step 6 depends on Steps 4 and 5.
- Checks: Early read-only `behavior-assessor` sessions inspect fixed committed revisions without modifying files or running mutating builds. All `task generate`, `task build-web`, and `task check` runs stay serialized under one owner.

#### Risks
- `RSK.01` (`MEDIUM`): Combined Go coverage dropping below `90.0%`. Mitigation: write thorough unit/integration tests in every step alongside production code.
- `RSK.02` (`MEDIUM`): Startup Brotli bundle exceeding `140 KiB` entry cap. Mitigation: lazy-load `ChangesPanel`, `GitReviewDrawer`, and settings panels with dedicated deferred CSS and verify `task build-web` in Step 5.
- `RSK.03` (`LOW`): Integration tests slowing `task check` beyond `101s`. Mitigation: use lightweight local temp Git repos and fast stub scripts with zero fixed sleeps.

## Test Strategy

Combine fast unit tests (decision reducer, domain validation/resolution, URL parsing, usecase mocks), package integration tests (SQLite migration/transactions, real temp Git repos, fake CLI process-group cancellation), frontend Vitest tests, `itestkit` full-daemon JSONC E2E tests, and live browser Playwright visual UX assessment in dark and light themes.

## Dependencies and Resourcing

No new external Go or npm dependencies required; all required libraries (`goose`, `modernc.org/sqlite`, `encoding/json/v2`, `mo`, `lo`, `oapi-codegen`, `antd`, `@tanstack/react-query`, `@pierre/diffs`) are already declared in the workspace.

## Project Definition of Done

- All code and comments in English following `AGENTS.md` and project skills.
- `docs/roadmap.md`, `docs/arch.md`, and `README.md` updated cleanly.
- Verified stages committed locally using Conventional Commits.

## Assumptions

- ASM.01: Existing Go toolchain, `task`, `npm`, `git`, and Playwright runtime are available in the workspace environment.

## Open Questions

None.

## Standards Deviations

- Local `Changes` file-row hover exception per [RM46 proposal.md](proposal.md#interaction-constraints) `FRQ.06`.

## References

- [RM50 PRD](../shared-settings/prd.md) & [Solution](../shared-settings/solution.md)
- [RM46 PRD](prd.md), [Scenarios](scenarios.md), [Architecture](architecture.md), [Solution](solution.md), [Mockup](mockup.html)
