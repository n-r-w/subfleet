# Delivery Plan: Web Workbench Embedded Terminal Tab (RM13)

Implements RM13 as a single cohesive delivery spanning daemon PTY management, TypeSpec/OpenAPI + WebSocket contracts, Web Workbench right-Inspector `Terminal` tab with shared wider panel resize, end-to-end tests, and project documentation updates.

## Key definitions and abbreviations
See [terms.md](terms.md) for `Terminal tab`, `Terminal scope`, `PTY session`, `Ring-buffer replay`, and `Inspector resize budget`.

## Delivery Strategy
See [solution.md](solution.md#rollout-and-data-migration) (single delivery, no database migrations or new config keys).

## Main Changes
- Add daemon PTY adapter (`internal/infra/ptyterm`) using `github.com/creack/pty` and terminal use case (`internal/usecase/terminal`) using `github.com/armon/circbuf`.
- Specify terminal REST and WebSocket streaming contracts in `api/operator/main.tsp`, generate Go/TS bindings (`task generate`), and implement handlers in `internal/controller/web` using `github.com/coder/websocket`.
- Wire directory lookup/verification (`workspace`, `inspection`), task-deletion cleanup (`lifecycle`), and daemon shutdown (`app`).
- Remove the fixed `560 px` ceiling on the right Inspector panel (`web/src/state/usePanels.ts`), preserve `?panel=terminal` across chat/subagent navigation (`useReview.ts`, `Chats.tsx`, `BoardCard.tsx`), and add a lazy-loaded `Terminal` fourth Inspector tab (`web/src/components/terminal/`) using `@xterm/xterm`, `@xterm/addon-fit`, and `@xterm/addon-web-links` with isolated vendor chunking (`web/vite.config.ts`, `web/build/startupPolicy.ts`).
- Add full end-to-end daemon tests (`tests/web_terminal_test.go`) and update user/developer docs (`docs/roadmap.md`, `docs/guidelines/ui-controls-and-navigation.md`, `docs/operation.md`, `README.md`).

## Entities and Invariants
See [solution.md](solution.md#data-models) and [solution.md](solution.md#behavior-and-configuration).

## New Folders and Components
See [solution.md](solution.md#folder-structure).

## Backward Compatibility
See [solution.md](solution.md#rollout-and-data-migration). Existing `subfleet:activity-width` values and `Activity`/`Changes`/`Files` tab URLs remain compatible.

## Order of Work
1. **Step 1 — Backend PTY, Terminal Usecase, TypeSpec Contract, Web Controller & Daemon Wiring (`coder`, sequential):**
   - Adds approved Go and npm dependencies (`creack/pty`, `coder/websocket`, `@xterm/xterm`, `@xterm/addon-fit`, `@xterm/addon-web-links`).
   - Defines TypeSpec endpoints and runs `task generate`.
   - Implements `internal/infra/ptyterm`, `internal/usecase/terminal`, `workspace`/`inspection`/`lifecycle` hooks, `internal/controller/web/terminal.go` (REST), `terminal_socket.go` (WebSocket), and `internal/app/service.go` wiring with unit and daemon integration tests.
   - Verified before Step 2 starts; early read-only `behavior-assessor` runs on Step 1's backend commit in parallel with Step 2.
2. **Step 2 — Web Workbench Terminal Tab & Shared Wider Inspector Resize (`coder`, after Step 1; parallel with read-only Step 1 `behavior-assessor`):**
   - Updates `usePanels.ts`, `useReview.ts`, `Chats.tsx`, `BoardCard.tsx`, `TopBar.tsx`, `MonitorShell.tsx`, `vite.config.ts`, `startupPolicy.ts`, `api/client.ts`, and adds lazy `web/src/components/terminal/*` plus Vitest tests.
   - Runs `npm run lint`, `npm run typecheck`, `npm run test`, and `task build-web` (enforcing Brotli cold-load budgets and lazy CSS isolation).
3. **Step 3 — End-to-End Tests, Documentation Updates & Full Repo Verification (`coder`, after Step 2):**
   - Adds `tests/web_terminal_test.go` covering the full daemon-to-WebSocket-to-PTY lifecycle and updates `docs/roadmap.md`, `docs/guidelines/ui-controls-and-navigation.md`, `docs/operation.md`, and `README.md`.
   - Runs `task fmt`, `task fix_dry_run`, `task lint`, and `task check` (checking coverage and wall-time delta).
4. **Final Verification (independent assessments):**
   - Reuse fresh Step 1 `behavior-assessor` result if backend files are unchanged; run fresh `behavior-assessor` on frontend + E2E + cross-layer flows.
   - Run fresh `ux-assessor` inspecting the rendered live Web Workbench (dark & light themes, wide/narrow viewports, real PTY output, resize >560px, exited/empty/error states).
   - Run fresh `code-quality`, `arch-assessor`, and `simplification-assessor` on the cumulative diff (one session per role).

### Delivery Boundaries
Single delivery (`UNT.01`): all three steps ship and are accepted together.

## Overengineering and Overspecification Considerations
See [solution.md](solution.md#overengineering-and-overspecification-considerations).
- Settled decisions preserved across all assignments (do not revisit without contradicting primary evidence): 4th right Inspector tab only; no Top Bar Terminal button; single shared Inspector width with no 560 px cap; no Maximize button; manual tab-switch invocation only (no global shortcut or context menu); `(task_id, cwd)` scoping; `armon/circbuf` reuse; single active interactive attachment per session; leader + pre-reap group teardown without `/proc` scanning; Vite dev proxy left untouched.
- Implementation discretion: internal file splits inside `internal/usecase/terminal` and `web/src/components/terminal`, exact dark/light ANSI colors within Subfleet's theme palette, WebSocket ping interval (`15–30 s`), and `ResizeObserver` debounce (`50–100 ms`).

## Deliveries

### Unit UNT.01: Embedded Right-Inspector Terminal Tab

#### Goal
Deliver RM13 per [prd.md](prd.md), [solution.md](solution.md), and [mockup.html](mockup.html).

#### Behavior
- Operators open the `Terminal` tab in the right Inspector from a main chat or subagent detail view; first open in an empty valid scope auto-starts a shell; `+` opens more tabs; `×` closes a tab; closing the last tab shows a quiet empty state with `New terminal`.
- Dragging the right Inspector left border expands all tabs beyond `560 px` up to `width - leftWidth - 360`; double-clicking resets to `320 px`.
- Switching chats while `Terminal` is active preserves the `Terminal` tab in the destination chat; background PTYs stay alive and replay recent output on return or reload.
- Removed/protected directories show an inline error on creation while still allowing discovery and explicit closure of any already-open sessions in that scope.
- Permanent chat/project deletion and daemon shutdown cleanly terminate owned shell processes and WebSocket bridges.

#### Work
Steps 1, 2, and 3 above covering `api/operator/main.tsp`, `internal/infra/ptyterm`, `internal/usecase/terminal`, `internal/usecase/workspace`, `internal/usecase/lifecycle`, `internal/repository/inspection`, `internal/controller/web`, `internal/app`, `web/`, `tests/web_terminal_test.go`, and project docs.

#### Requirements for the performer
- Step 1: Go 1.27 (`encoding/json/v2`, `samber/mo`, `samber/lo`, `exhaustruct_v5`, `ifaceguard` strict assertions), TypeSpec + `oapi-codegen`, POSIX PTY/process-group handling (`creack/pty`), and `coder/websocket` Origin/framing behavior.
- Step 2: React 19, TypeScript, React Query, Vitest, xterm.js (`@xterm/xterm` + fit + web-links), Subfleet UI guidelines, and Vite startup-budget/lazy-chunk rules.
- Step 3: Subfleet `tests/` daemon E2E suite conventions and documentation rules.

#### Verification
- Step 1: `go test -race ./...` (non-integration), `go test -race -tags=integration ./internal/infra/ptyterm ./internal/app -run TestWebTerminal`, `go tool ifaceguard --config ifaceguard.cfg`, plus early `behavior-assessor`.
- Step 2: `cd web && npm run lint && npm run typecheck && npm run test` and `task build-web` (verifying Brotli budgets, lazy CSS isolation, and `vendor-xterm` chunk separation).
- Step 3 & Combined: `task fmt`, `task fix_dry_run`, `task lint`, `task check` (full unit + integration + E2E with race detector, >=90% coverage, and wall-time comparison), plus rendered browser inspection and independent assessments.

#### Exit criteria
All `FRQ.01`–`FRQ.11`, `NRQ.01`–`NRQ.04`, and `SCN.01`–`SCN.07` verified; `task lint` and `task check` green; independent assessments (`behavior-assessor`, `ux-assessor`, `code-quality`, `arch-assessor`, `simplification-assessor`) completed and triaged; clean local git commits.

#### Relation
- Step 2 depends on Step 1's generated `web/src/api/schema.gen.ts` and `web/package.json` updates (serialized).
- Early `behavior-assessor` on Step 1 is strictly read-only and runs in parallel with Step 2 (`web/`-only edits, zero file contention).
- Step 3 depends on Steps 1 and 2 (serialized; owns `task build-web` + `task check` so no concurrent Go/Vite build contention occurs).

#### Risks
- **PTY reader blocking on close (`MEDIUM`):** Mitigated by `internal/infra/ptyterm/service_integration_test.go`, which checks idle reader close, final output before exit, and forced termination of a shell leader that ignores graceful signals.
- **Cold-load bundle regression (`MEDIUM`):** Mitigated by `startupPolicy.ts` deferred module/CSS enforcement and `vendor-xterm` group checked by `task build-web`.
- **Race between auto-start POST and chat deletion/switch (`MEDIUM`):** Mitigated by pending-slot registration before directory lookup on backend and scope-matched stale-response guard on frontend.

## Test Strategy
- Unit tests (`//go:build !integration` and Vitest): terminal usecase (circbuf replay, single-attachment replacement & revocation, EOF-before-exit, caps, delete/shutdown races), Web controller (`terminal_test.go`: REST mapping and Origin rejection before attachment), `usePanels` resize beyond `560 px`, `useReview` route preservation, and `TerminalPane` states (auto-start, empty, exited, error, theme sync).
- Package/daemon integration tests (`//go:build integration`): `ptyterm` real shell/PTY/resize/cleanup; `internal/app/web_terminal_integration_test.go` (live WebSocket framing, resize, replay and ordered exit, LAN cross-origin 403, chat deletion and daemon shutdown).
- Full E2E (`tests/web_terminal_test.go`): real daemon process + HTTP/WebSocket client exercising REST, PTY I/O, resize, replay, exit code, unavailable dir, and chat deletion.
- Visual/UX verification: live rendered Web Workbench in Playwright across dark/light themes and desktop/narrow viewports.

## Dependencies and Resourcing
Approved project dependencies:
- Go: `github.com/creack/pty`, `github.com/coder/websocket` (plus existing `github.com/armon/circbuf`).
- Web: `@xterm/xterm`, `@xterm/addon-fit`, `@xterm/addon-web-links`.

## Project Definition of Done
- `task fmt`, `task fix_dry_run`, `task lint`, `task check` pass with race detector and coverage threshold.
- `docs/roadmap.md`, `docs/guidelines/ui-controls-and-navigation.md`, `docs/operation.md`, `README.md`, and `docs/specs/features/web-workbench-terminal-panel/*` accurately reflect the delivered feature.

## Assumptions
- Verified against Linux host PTY semantics in this environment; macOS PTY close semantics remain an explicit environment limit unless run on macOS.

## Open Questions
None.

## Standards Deviations
None.

## References
- [problem.md](problem.md) - Problem statement
- [terms.md](terms.md) - Terminology
- [prd.md](prd.md) - Requirements and scenarios
- [solution.md](solution.md) - Architecture and technical solution
- [mockup.html](mockup.html) - Conceptual UI mockup
