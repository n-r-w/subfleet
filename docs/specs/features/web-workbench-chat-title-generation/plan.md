# Delivery Plan: Automatic Chat Title Generation in Web Workbench (RM52)

Decompose RM52 into three ordered vertical steps delivered together as one unit (`UNT.01`) on branch `feat/rm52-chat-titles` inside worktree `/tmp/subfleet-rm52-chat-titles`, preserving all merge-isolation boundaries and verifying every layer through deterministic checks and independent assessments.

## Key definitions and abbreviations

See [terms.md](terms.md) and [docs/terms.md](../../../terms.md).

## Delivery Strategy

See [solution.md#release-process-and-data-migration](solution.md#release-process-and-data-migration).

## Main Changes

1. Extract a stateless shared one-shot text-generation runner (`domain/textgen`, `usecase/textgen`) across `pi`, `codex`, and newly added isolated `acp` (`antigravity` + `generic`), rewiring RM46 Git drafting (`[pi, codex]`) without changing RM46 behavior or lifecycle.
2. Add `managed_chats.title_source` via Goose migration `039_chat_title_provenance.sql`, keep `repository/execution` as sole title authority writer, wire post-commit initial-title notification and manual-rename cancellation on `usecase/execution`, add RM50 namespace `chat.title` (disabled by default) with standalone `Diagnostics`, implement the bounded async `usecase/chattitle` worker, and additively expose `GET /api/v1/web/chat-titles/status` in `api/operator/main.tsp`.
3. Add lazy `Chat titles` tabs to global `SettingsModal` and registered-project `ProjectSettingsModal` (Git and non-Git) with local `chat-title-settings.css`, single-source prompt preview, `startupPolicy.ts` guards, and `docs/roadmap.md` update.

## Entities and Invariants

See [solution.md#data-models](solution.md#data-models) and [solution.md#behavior-and-configuration](solution.md#behavior-and-configuration).

## New Folders and Components

See [solution.md#folder-structure](solution.md#folder-structure).

## Backward Compatibility

No backward compatibility is required for config, API, indexes, or DB schema; existing session rows and existing chat titles must be preserved via SQLite migration `039_chat_title_provenance.sql` (backfilling non-NULL titles as `'manual'`).

## Order of Work

1. **Step 1 (Shared Prerequisite — Shared One-Shot TextGen Runner & `pi`/`codex`/`acp` Drivers):**
   - Assignment 1 (`coder`): Extract `domain/textgen` + `usecase/textgen`, update `catalog`, `pi`, `codex` (with 64 KiB `out.txt` cap), implement `acp` + `acp/antigravity` one-shot `GenerateText` with launch-level `CheckTextGen` eligibility and profile `ClassifyTurn`/`StreamFilter` outcome classification, rewire `gitops` (`[pi, codex]`) and `app`. Verify with package unit/integration tests and `ifaceguard`; commit verified slice.
2. **Step 2 (Vertical Slice A — Title Provenance, Background Worker, RM50 `chat.title`, Additive Status API & E2E):**
   - Depends on: Step 1.
   - Assignment 2 (`coder`): Extract `internal/pkg/texthygiene`, implement `domain/chattitle`, migration `039_chat_title_provenance.sql`, `repository/execution/title.go` + `chat.go` provenance updates, `usecase/settings` `OnChanged` hook, `usecase/chattitle` (`Diagnostics` + worker), `usecase/execution` `TitleNotifier` (`publishCommit`, actorless `stop.go`, committed `Rename` cancel), additive `api/operator/main.tsp` + `task generate`, `controller/web` handler/error mapping, `app` wiring & shutdown drain, plus unit, migration, integration, and `tests/cases/workbench/chat_title_generation.jsonc` E2E tests. Verify with Go tests, `ifaceguard`, and `itestkit`; commit verified slice.
3. **Early Independent Behavioral Check (Steps 1–2) + Step 3 (Vertical Slice B — Web Workbench Settings UI & Roadmap):**
   - Depends on: Step 2 (for generated `web/src/api/schema.gen.ts` and committed Steps 1–2).
   - **Parallelism & Resource Isolation:**
     - Assignment 3 (`coder`): Implement `web/src/api/chatTitles.ts`, `ChatTitlesForm.tsx`, `ProjectChatTitleSettingsTab.tsx`, `chat-title-settings.css`, `SettingsModal.tsx`/`settings-modal.css`, `ProjectSettingsModal.tsx`/`ProjectDialogs.tsx` (`registered` gating), `web/build/startupPolicy.ts`, Vitest suites, and `docs/roadmap.md`. Runs only `web/` Vitest/Biome/typecheck during parallel execution (does NOT write `internal/controller/web/dist/` while the early Go check runs).
     - Early `behavior-assessor` (read-only): Assesses Steps 1–2 commit range (`master..HEAD` at Step 2) against `prd.md`/`solution.md` without modifying files or touching `web/`.
   - After both settle, orchestrator runs `task build-web` + full `task lint` + commit Step 3.
4. **Final Verification (`verify` stage):**
   - Deterministic verification suite (`task fmt`, `task fix_dry_run`, `task build-web`, `task lint`, `npm --prefix web test`, `task check`, Playwright rendered UI check across themes/viewports, and final `task check-race`).
   - Independent final assessments:
     - `behavior-assessor`: reuses fresh early assessment for unchanged Steps 1–2 commits (or covers any fixes to Steps 1–2) and verifies Step 3 + full cross-step behavior and E2E scenarios.
     - `ux-assessor`: visual and ergonomic review of rendered global and project Chat titles settings across dark/light themes and desktop/narrow/mobile viewports.
     - `code-quality`: single-pass review of cumulative diff (`master..HEAD`) against Go/Web guidelines, comments, naming, and proportionality.
     - `arch-assessor`: single-pass review of implemented architectural boundaries against `solution.md`, Clean Architecture, and `ifaceguard`.
     - `simplification-assessor`: runs once after all assessment findings and fixes settle, auditing cumulative diff against `prd.md` and `solution.md`.

### Delivery Boundaries

All changes ship together as a single delivery (`UNT.01`) on `feat/rm52-chat-titles`; no staged multi-release rollout is required for this single-owner local daemon and co-shipped Web Workbench.

## Overengineering and Overspecification Considerations

See [solution.md#overengineering-and-overspecification-considerations](solution.md#overengineering-and-overspecification-considerations). Implementation discretion left to performers: internal helper decomposition within packages, exact fake-CLI helper layout inside test suites, and minor CSS spacing aligned with `git-settings.css`.

## Deliveries

### Unit UNT.01: Automatic Chat Title Generation (RM52)

#### Goal

Deliver all functional and non-functional requirements in [prd.md](prd.md) following [solution.md](solution.md) and [mockup.html](mockup.html).

#### Behavior

- Default state (`enabled = false`): first acknowledged turn sets `managed_chats.title` via `Message.Title()` with `title_source = 'fallback'`; zero prompt reads beyond preflight, zero CLI spawns, zero token spend.
- Enabled state (`enabled = true`): first acknowledged turn sets fallback immediately and asynchronously runs one bounded (45s, max 2 concurrent) isolated CLI invocation on the selected or `Auto` `pi`/`codex`/`acp` backend using sanitized, head+tail bounded (<= 8,000 runes) full first prompt + project prompt override; normalized single-line output (<= 80 runes) replaces fallback via atomic SQLite CAS (`title_source = 'generated'`) and refreshes sidebar/header via `NotifyTasksChanged`.
- Manual rename before ack, in-flight, or after generation sets `title_source = 'manual'`, cancels in-flight generation, and always wins permanently (including same-text rename).
- Image-only or empty-after-redaction prompts skip generation quietly.
- Failures, timeouts, quota/verification in-band ACP notices, or empty/placeholder outputs preserve fallback silently in chat views while recording `last_failure` for `SettingsModal -> Chat titles`, cleared on next success or `chat.title` settings commit.
- Settings UI exposes global preferences in `SettingsModal -> Chat titles` and per-project `instructions` overrides in `ProjectSettingsModal -> Chat titles` for registered projects (Git and non-Git).

#### Work

- **Steps included:** Steps 1, 2, and 3 above.
- **Settled decisions (do not revisit without verified contradicting evidence):**
  - Disabled by default (`enabled = false`); no manual regenerate button in v1.
  - Shared stateless `usecase/textgen` with separate driver registrations per consumer (`gitops`: `[pi, codex]`; `chattitle`: `[pi, codex, acp]`) and launch-level `CheckTextGen` eligibility.
  - Antigravity one-shot uses disjoint unique `subfleet-titlegen-*.md` (`tools: []`) removed on close with NO wildcard sweep of `agents_dir`, omits `--dangerously-skip-permissions`, runs `ClassifyTurn`/`StreamFilter` before log cleanup, and never accesses Antigravity auth tokens outside standard `agy acp`.
  - Sole title writer in `repository/execution`; standalone `chattitle.Diagnostics` constructed before `settings.New`; re-resolved project-scoped settings after semaphore wait (discarding preflight global values).
  - Strict merge isolation: zero edits to `Composer` or chat-start/launch logic; strictly additive `api/operator/main.tsp`; local CSS files; `startupPolicy.ts` compliance.
- **Accepted limitations:** crash between fallback commit and completion leaves fallback (no restart scan); chat delete after dispatch may finish one bounded call while CAS prevents resurrection; abrupt kill may leave one unique temp agent file; startup recovery stays fallback-only.

#### Requirements for the performer

- Go backend (Steps 1–2): Clean Architecture, `ifaceguard` consumer-owned interfaces, `exhaustruct_v5`, `encoding/json/v2`, `mo.Option`, `log/slog`, Goose SQLite migrations, TypeSpec + `oapi-codegen`, `itestkit` JSONC E2E tests, and ACP protocol framing/profile contracts.
- Web frontend (Step 3): React 19, Ant Design, TanStack Query, RM50 sparse-edit semantics, `ReadIssue` query recovery, Vite lazy-chunk & `startupPolicy.ts` enforcement, Vitest + Testing Library.

#### Verification

- Unit tests (`//go:build !integration`, `npm --prefix web test`): textgen selection/eligibility, texthygiene, prompt preparation/truncation, title normalization, worker concurrency/cancel/settings-coherence/diagnostics, controller error translation, and React Settings/ProjectSettings forms.
- Integration tests (`//go:build integration`): fake-CLI `pi`/`codex`/`acp`/`antigravity` isolation/classification, SQLite v038 -> v039 migration preserving existing sessions/titles, execution repository title CAS/refused-attempt/project-label, and in-process app wiring.
- Public-API E2E (`tests/cases/workbench/chat_title_generation.jsonc` via `itestkit`): disabled default, gated enabled generation with explicit fresh fleet and watched-task SSE wakeup assertions, manual rename precedence/race, image-only skip, failure diagnostics + clear, project prompt override.
- Production build & UI verification: `task build-web` (startup Brotli budget + deferred module/CSS enforcement), `task lint`, Playwright visual inspection in dark/light themes across desktop/narrow/mobile, `task check`, and `task check-race`.

#### Exit criteria

- All `AGENTS.md` checks pass cleanly in `/tmp/subfleet-rm52-chat-titles`: `task fmt`, `task fix_dry_run`, `task build-web`, `task lint`, `npm --prefix web test`, `task check` (wall time within 10% of baseline), `task check-race`.
- Zero edits to `Composer` or chat-start logic; `api/operator/main.tsp` diff is strictly additive; working copy outside `/tmp/subfleet-rm52-chat-titles` is untouched.
- Independent assessments (`behavior-assessor`, `ux-assessor`, `code-quality`, `arch-assessor`, `simplification-assessor`) completed and all accepted findings resolved.
- Clean local commits on `feat/rm52-chat-titles` with `docs/roadmap.md` updated.

#### Relation

- Step 2 depends on Step 1's shared `textgen` packages.
- Step 3 depends on Step 2's generated `web/src/api/schema.gen.ts`.
- Early `behavior-assessor` (read-only on Steps 1–2) runs in parallel with Step 3 (`web/` edits + Vitest only); `task build-web` (writing `internal/controller/web/dist/`) and full `go test` are serialized after both complete to prevent build-artifact contention.

#### Risks

- `RSK.01` (`MEDIUM`): `ifaceguard` strict assertions or `exhaustruct_v5` failures across refactored `textgen` / `gitops` / `catalog` boundaries. Mitigation: run `go tool ifaceguard` and `golangci-lint` at the end of Step 1 before starting Step 2.
- `RSK.02` (`MEDIUM`): Startup bundle Brotli budget regression or CSS/module leakage into entry chunks. Mitigation: keep `ChatTitlesForm`, `ProjectChatTitleSettingsTab`, and `chat-title-settings.css` strictly inside lazy modals, add explicit guards in `web/build/startupPolicy.ts`, and verify with `task build-web`.
- `RSK.03` (`LOW`): Flaky async timing in Go/E2E tests. Mitigation: use channel/event synchronization (fake CLI release gate / SSE `WaitForHTTPState`), zero fixed sleeps.

## Test Strategy

Follow `docs/guidelines/go-testing.md` and `docs/guidelines/web-ui.md`:
- Automated coverage spans pure domain unit tests, fake-CLI driver integration tests, real SQLite v038 -> v039 migration tests, daemon E2E JSONC suite (zero real LLM calls or API keys), and Vitest UI/startup-budget tests.
- Rendered browser verification uses Playwright against the built daemon in dark/light themes and desktop/narrow/mobile viewports.
- Remaining explicit limit: live external provider behavior (`pi`, `codex`, `agy` against remote APIs) is not called in automated checks; fake CLI peers verify exact Subfleet argv, env, ACP framing, permission/tool refusal, and outcome classification.

## Dependencies and Resourcing

- Local Go 1.27 toolchain, Node 24.11+ (`api/operator` TypeSpec & `web` Vite/Biome/Vitest), `task` runner, and Playwright MCP for visual inspection. No new Go or npm dependencies are required.

## Project Definition of Done

- All `prd.md` functional and non-functional requirements satisfied.
- `docs/roadmap.md` updated to `Implemented` with spec links.
- All `AGENTS.md` checks passing, including final `task check-race`.
- Clean Conventional Commits on `feat/rm52-chat-titles` inside `/tmp/subfleet-rm52-chat-titles`.

## Assumptions

- Existing `node_modules` or npm lockfile restore in `/tmp/subfleet-rm52-chat-titles` works via `Taskfile.yml` (`npm ci --ignore-scripts` or existing workspace caches). Verified at start of Step 2 (`task generate`) and Step 3 (`task build-web`).

## Open Questions

None.

## Standards Deviations

None.

## References

- [problem.md](problem.md) - Problem statement
- [terms.md](terms.md) - Feature terminology
- [prd.md](prd.md) - Requirements and critical scenarios
- [solution.md](solution.md) - Technical solution
- [mockup.html](mockup.html) - Interactive target UI mockup
