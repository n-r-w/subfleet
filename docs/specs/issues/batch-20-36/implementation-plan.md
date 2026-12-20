# Implementation Plan: Open Issues ISS.20–ISS.36 & UI Fixes EXT.01–EXT.04

Baseline `task check`: **67.02s**, coverage **89.5%** (required 88.0%) on `master` (`d3b80b1`).

## 1. Approved Scope & Decisions

All product decisions and visual mockups were approved by the user:
- **Approved UI mockups:** [ui-mockups.html](ui-mockups.html) (Queue & Composer v3, Session Details Header v3, Skills in Slash Menu).
- **EXT.01 (`Q4-O2`):** Never leak internal `event_kind` (e.g., `"output"`) into thinking previews; suppress/handle empty thinking entries cleanly.
- **EXT.02:** Unify sidebar chat title `font-weight` to `500` across managed and external items in `web/src/styles.css`.
- **EXT.03:** Compact delegation pills in the transcript/history view so they no longer stretch across the row.
- **EXT.04:** Remove the redundant `Failed outside filter` banner from `web/src/components/Chats.tsx`.
- **ISS.20:** Implement `ManagedSteerer` for Pi with verified delivery correlation (text + images), capability-revision comparison, and leak-free cleanup.
- **ISS.21:** Show calm contextual fallback note beside `Queue ↵` when Steer is preferred but unsupported in the active chat.
- **ISS.22 (`Q5-O1`):** Group pending ordinary messages into one attempt while preserving individual messages and attachment associations in history and submission. Strict FIFO partition in `chat.State`: claim either the maximal contiguous ordinary prefix or a single prompt-bound head (preserving exact submission order `A → S → B`). On host or driver encoded-request overflow, hold the group intact with actionable diagnostics (Resume disabled until corrected; no auto-split; never replay uncertain deliveries).
- **ISS.23 (`Q6-O1`):** Separate edit-owned pause (with owner token) from Stop/failure/overflow recovery hold in `chat.State`. Stop/failure invalidates edit-release authority even when already paused. Only the edit owner's Save/Cancel releases an edit-hold; abandoned or conflicting edits remain held for explicit idle-only `Resume` (reconciling PRD FRQ.07.2). Edit completion executes one transactional outcome (update + claim if idle and eligible) and wakes the actor independently of the edit receipt.
- **ISS.24 (`Q7-O1`):** Immediate local switch from edited message A to B using B's latest displayed revision (discarding unsaved A), with visible conflict/recovery if B changed or disappeared.
- **ISS.25 & ISS.26:** Single pinned Queue header outside the single scroll container; during inline edit, `Attach / Cancel / Save ↵` live in the pinned Queue header (zero extra bars, zero nested scrollbars); `Paused` + `Resume` and overflow banner remain pinned outside scroll.
- **ISS.27:** Keep `← Back` pinned top-right (Fitts's Law from right Sessions panel); keep status/role badges purely non-interactive; show `■ Stop session` only while running in a separated bottom-left action strip.
- **ISS.28:** Align flat and expandable activity rows along identical icon/text/timestamp axes.
- **ISS.29:** Collapsed thinking preview renders inline emphasis cleanly, collapses newlines to spaces, and clips via CSS ellipsis (no "first meaningful line" heuristic); expanded thinking preserves line breaks and inline formatting.
- **ISS.30:** Collapsed tool preview prioritizes subject/arguments; raw text/result fallback collapses newlines and clips via CSS ellipsis.
- **ISS.31 (`Q9-O1`):** Attribute `Partial` only with positive provider evidence that the answer itself was interrupted; completed answers before an unrelated failure do NOT receive `Partial`; empty terminal updates never erase streamed text.
- **ISS.32 (`Q8`):** Unified `/` menu with `Skills` and `Commands` sections + descriptions; selecting a skill inserts its driver-published invocation token into the draft (prompt-bound, supports task text + images); queued as its own FIFO turn (never merged into ordinary groups) or steered if supported; stale/removed skill blocks send cleanly. Keep managed Pi source-aware preflight separate from delegated `hasCommand`.
- **ISS.33:** Fix `/new` workspace test fixture & settled listing assertion.
- **ISS.34:** Preserve reading position on direct Send when scrolled up; preserve auto-follow when at bottom across footer pending/progress transitions.
- **ISS.35:** Enable native `overflow: 'wrap'` on `@pierre/diffs` `PatchDiff`.
- **ISS.36:** Scope transparent scrollbar track styling to `.sf-timeline` scroller.

## 2. Architectural & Single-Source Invariants

1. `internal/domain/chat` is the single owner of queue state, edit-hold ownership, recovery-hold precedence, FIFO ordinary-prefix vs prompt-bound partitioning, and host aggregate image/byte validation.
2. `internal/usecase/execution` commits edit-save/cancel + optional claim in one transaction and wakes the actor after commit; recognizes provider-neutral definitely-unsent overflow errors from drivers without provider string matching; carries optional interrupted-answer identity distinct from `DriverEvent.ItemID`.
3. `internal/infra/driver/*` owns provider-specific wire encoding, exact encoded-size validation, Pi managed steering delivery correlation, Pi managed source-aware skill/extension/template classification (separate from delegated `hasCommand`), and provider-backed interrupted-answer evidence.
4. Forward SQLite migrations are added per vertical slice (Step 2, Step 4, Step 5) without duplicating controls JSON in parallel columns.
5. `api/operator/main.tsp` + `task generate` is the single source of truth for Operator Go and TypeScript contracts.

## 3. Ordered Execution Steps & Parallelism

### Step 1 (Parallel — 3 non-overlapping file-changing slices)

| Slice | Role | Scope | Exclusive Edit Boundary | Verification |
|---|---|---|---|---|
| **1A** | `coder` | `ISS.20` (Pi managed steering + delivery proof) | `internal/infra/driver/pi/**`, `tests/**` (Pi steering E2E) | Pi driver tests + E2E fake Pi peer test |
| **1B** | `coder` | `ISS.28`, `ISS.29`, `ISS.30`, `ISS.34`, `EXT.01` | `web/src/components/History.tsx`, `TranscriptView.tsx`, `TranscriptEntryBody.tsx`, `TaskActivity.tsx`, `web/src/utils/format.ts`, `web/src/workbench.css` + their tests | `npm --prefix web test` + headless Chromium check |
| **1C** | `coder` | `ISS.27`, `ISS.33`, `ISS.35`, `ISS.36`, `EXT.02`, `EXT.03`, `EXT.04` | `web/src/components/SessionHeader.tsx`, `MonitorShell.tsx`, `Changes.tsx`, `Chats.tsx`, `Composer.test.tsx`, `web/src/test/workbench.ts`, `web/src/styles.css` + related tests | `npm --prefix web test` + headless Chromium check |

*Local commit after Step 1 passes `task lint` + `npm --prefix web test` + targeted Go tests.*

### Step 2 (Sequential — Shared Backend Contract, Persistence & Drivers)

- **Slice 2 (`coder`) — `ISS.22` + `ISS.23` Backend, Drivers, Migration & OpenAPI Contract**
  - Domain (`internal/domain/chat/`): Edit-hold owner token vs Stop/failure/overflow recovery hold; FIFO contiguous-ordinary-prefix / single-prompt-bound-head claim; aggregate raw image/size validation.
  - Execution & Drivers (`internal/usecase/execution/`, `internal/infra/driver/{pi,codex,acp}/`): Transactional edit-save/cancel + idle claim + actor wake-up; neutral grouped-message submission preserving per-message image associations; driver pre-write encoded-size rejection mapped to provider-neutral overflow hold; idle-only explicit recovery `Resume`.
  - Persistence (`internal/repository/sqlite/migrations/`, `internal/repository/execution/`, `internal/repository/inspection/`): Forward migration for multi-message attempt membership (ordered, per-message images & distinct history rows without multiplying non-user activity).
  - API & Tests (`api/operator/main.tsp`, `internal/controller/web/`, `internal/usecase/workbench/`, `internal/app/workbench_queue_integration_test.go`, `tests/`): `task generate`, updated app integration tests, and full E2E tests covering grouped delivery, host + driver encoded overflow, Stop-during-edit race, and multi-tab edit conflict.
  - *Local commit after `task check` passes.*

### Step 3 (Parallel: 3A Web Queue UI + Early `behavior-assessor` on Step 2)

- **Slice 3A (`coder`) — `ISS.21`, `ISS.22` UI, `ISS.23`–`ISS.26` (Web Queue & Composer per v3 Mockup)**
  - `web/src/components/Queue.tsx`, `Composer.tsx`, `ManagedControls.tsx`, `web/src/state/useWorkbench.ts`, `web/src/api/client.ts`, `web/src/styles.css`, `web/src/workbench.css` + tests.
  - Verification: `npm --prefix web test` + headless Chromium check of desktop/narrow, scrolled, editing, paused, overflow, and fallback states.
- **Parallel early check (`behavior-assessor`)**: Independent behavioral review of Step 2's commit range (`ISS.22` + `ISS.23`).
- *Local commit after checks (and address any confirmed Step 2 findings).*

### Step 4 (Sequential — Full Vertical Slice `ISS.31`)

- **Slice 4 (`coder`) — `ISS.31`: Interrupted Answer Attribution**
  - Drivers (`codex/`, `acp/`, `pi/`), `internal/domain/chat/chat.go`, `internal/usecase/execution/`, `internal/repository/sqlite/migrations/`, `internal/repository/activity/`, `internal/repository/inspection/`, `api/operator/main.tsp` (`task generate`), `internal/controller/web/`, `web/src/state/taskHistory.ts`, `web/src/components/History.tsx`, plus unit & E2E tests.
  - *Local commit after `task check` passes.*

### Step 5 (Sequential — Full Vertical Slice `ISS.32`)

- **Slice 5 (`coder`) — `ISS.32`: Slash Skills Discovery, Managed Pi Preflight & Prompt-Bound Flow**
  - Pi driver: decode skill descriptions, advertise prompt-bound kind & invocation token; source-aware managed preflight (without changing delegated `hasCommand`).
  - Domain/Execution/Persistence/API: forward migration for prompt-bound pending message metadata + freshness binding across direct send, queue, edit, steer, and dispatch; `task generate`.
  - Web (`commands.ts`, `DraftEditor.tsx`, `Composer.tsx` + tests): unified `/` palette (`Skills` + `Commands` + descriptions), prompt-bound insertion with task text + images, stale-skill error handling.
  - E2E (`tests/`): fake Pi peer with skills/extensions/prompts + mixed `A–S–B` queue ordering + delegated leading-token regression check.
  - *Local commit after `task check` passes.*

### Step 6 (Sequential — Project Documentation & Issue Register Sync)

- **Slice 6 (`coder-simple`)**:
  - Update `docs/specs/issues/issues.md` (`ISS.20`–`ISS.36` -> `Fixed`), update each issue's `solution.md` to reflect the approved implemented solution, update `docs/specs/features/web-workbench/prd.md` (FRQ.07 & FRQ.07.2) and `docs/roadmap.md`.
  - *Local commit.*

## 4. Final Verification (`verify` stage)

1. Run `task fmt`, `task fix_dry_run`, `task lint`, `task check` (confirm wall time within 10% of 67.02s baseline or justify), `npm --prefix web test`, and `task build-web`.
2. Parallel independent assessments:
   - `behavior-assessor` (Track A: `ISS.20`, `ISS.31`, `ISS.32`, `ISS.33` + cross-step interaction with Step 2)
   - `behavior-assessor` (Track B: Web UI `ISS.21`, `ISS.23`–`ISS.30`, `ISS.34`–`ISS.36`, `EXT.01`, `EXT.02`)
   - `ux-assessor`: Live rendered Chromium verification of all updated UI flows at desktop & narrow viewports
   - `code-quality` (Track A: Go backend + TypeSpec/generated contract)
   - `code-quality` (Track B: Web TypeScript + CSS)
   - `arch-assessor`: Post-implementation boundary & dependency audit
