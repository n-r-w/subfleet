# Delivery Plan: Unified Web Workbench Headers, Explicit Wait Cancellation, and Host-Aware Wait Limits

Single-delivery plan implementing [prd.md](prd.md) (`FRQ.01`–`FRQ.06`, `NRQ.01`–`NRQ.03`) according to [solution.md](solution.md) and [mockup.html](mockup.html).

## Key definitions and abbreviations

See [terms.md](terms.md).

- **Verification baseline**: Wall-clock duration of `task check` recorded on clean `master` before edits to verify the <=10% integration test timing budget.

## Delivery Strategy

See [solution.md — Rollout and Data Migration](solution.md#rollout-and-data-migration).

## Main Changes

1. **Explicit canceled state for journaled calls (`FRQ.05`):** SQLite migration `021_call_canceled.sql`, `WithCancelCause` shutdown differentiation in `controller/mcp`, strict caller-cancellation classification and `CallCompletion` aggregate in `usecase/mcp`, `Action.Canceled` across `domain/delegation`, `repository/execution`, `repository/inspection`, `controller/web`, and `api/operator/main.tsp` (`task generate`).
2. **Universal host-aware `subagent_wait` timeout policy (`FRQ.06`, `NRQ.01`):** `domain/delegation.WaitPolicy`, optional `WaitLimitedDriver` / `WaitLimitedProfile` capabilities (Antigravity ACP `150s`, Codex `3540s`, Pi `3540s`), live `ManagedProof.SetWaitLimit` in `usecase/orchestrator`, `ManagedPrincipal.WaitPolicy` constructed in `usecase/mcp.VerifyBinding`, static SDK `"default"` removal and dynamic `tools/list` schema projection in `controller/mcp`, and `docs/mcp-contract.md` update.
3. **Unified Web Workbench headers, canceled wait rendering, and AntD overlay theming (`FRQ.01`–`FRQ.04`, `FRQ.05` UI):** Direct 26×26 framed `Archive`/`Delete` header icon buttons, top-right `Restore`+`Delete` for archived tasks with quiet read-only footer, single muted bottom progress bar (`Working…`/`Waiting for subagents…`), keyed branch header wrapper moving `■ Stop` to Row 1 while keeping `stop.status` mounted below, quiet `TranscriptView` utilities, muted `Canceled` wait display in `Delegation.tsx`, and root `--sf-*` CSS theming for AntD 6.7.4 overlays (`.ant-popover-container`, `.ant-dropdown-menu`, `.ant-modal-content`).

## Entities and Invariants

See [solution.md — Proposed Solution](solution.md#proposed-solution).

## New Folders and Components

See [solution.md — Proposed Solution](solution.md#proposed-solution) (`internal/repository/sqlite/migrations/021_call_canceled.sql`, `internal/domain/delegation/wait.go`, and session-keyed branch header wrapper in `web/src/components/`).

## Backward Compatibility

No backward compatibility. See [solution.md — Rollout and Data Migration](solution.md#rollout-and-data-migration).

## Order of Work

### Settled Decisions

- Direct 26×26 framed `Archive` and `Delete` icon buttons in active chat headers; `Restore` and `Delete` icon in the same top-right slot for archived tasks; quiet read-only archived footer without buttons; uniform muted bottom progress row.
- Wait limits flow via `WaitLimitedDriver` -> `ManagedProof.SetWaitLimit` -> live `orchestrator` `bridgeListing` -> `usecase/mcp.VerifyBinding` -> `ManagedPrincipal.WaitPolicy` (no new CLI flags or HTTP headers on `subfleet mcp`).
- Strict dependency inversion (`controller/mcp` never imports `usecase/mcp`); no silent clamping of over-limit `timeout_seconds`.
- Strict bare `context.Canceled` classification (`cause == context.Canceled && context.Cause(reqCtx) == context.Canceled`) with `WithCancelCause` in `admitTool` / `BeginShutdown`; historical `"context canceled"` rows remain unchanged.
- Subagent detail keeps `[■ Stop] | [← Back]` at top-right (Fitts's law proximity to Activity) with an inline `Popconfirm` confirmation guard on leaf subagent `Stop` (`ISS.27` safety).

### Execution Steps

1. **Step 0 — Baseline Measurement:** Record clean `task check` wall time on `master`.
2. **Step 1 (Sequential prerequisite) — Canceled Call State and OpenAPI Regeneration:**
   - Implement Track 1 end to end (`021_call_canceled.sql`, `domain/delegation/action.go`, `controller/mcp/service.go`, `usecase/mcp`, `repository/execution/call.go`, `repository/inspection/actions.go`, `controller/web/activity.go`, `api/operator/main.tsp`, `task generate`, Go unit/integration tests, and E2E canceled-wait test in `tests/`).
   - Prerequisite for Steps 2 and 3 because `task generate` updates `web/src/api/schema.gen.ts` (`WebAction.canceled`) and Step 1 modifies `internal/usecase/mcp/interfaces.go` and `internal/controller/mcp/service.go`.
3. **Step 2 and Step 3 (Parallel, disjoint edit boundaries):**
   - **Step 2 (Go backend, drivers, MCP, docs, E2E):** Implement Track 2 across `internal/domain/delegation/wait.go`, `internal/usecase/execution/`, `internal/usecase/orchestrator/binding.go`, `internal/infra/driver/{acp,codex,pi}/`, `internal/usecase/mcp/`, `internal/controller/mcp/`, `docs/mcp-contract.md`, mocks, unit/integration tests, and E2E tests in `tests/`. Edit boundary excludes `web/`.
   - **Step 3 (Web UI and Vitest):** Implement Track 3 across `web/src/App.tsx`, `web/src/workbench.css`, `web/src/styles.css`, `web/src/components/{TaskHeader,ArchivedBar,TaskActivity,TaskLifecycleMenu,Stop,MonitorShell,SessionHeader,TranscriptView,Delegation}.tsx`, and Vitest suites. Edit boundary is `web/src/` (excluding generated `schema.gen.ts`).
4. **Step 4 — Integration Build and Full Gate:**
   - Run `task build-web`, `task fmt`, `task fix_dry_run` (analyze and apply), `task lint`, `npm --prefix web test`, and `task check` (compare wall time against Step 0 baseline).
5. **Step 5 — Final Independent Verification:**
   - Run parallel read-only verification passes covering: (a) backend behavior and E2E (`FRQ.05`, `FRQ.06`), (b) frontend behavior and Vitest (`FRQ.01`–`FRQ.05`), (c) live rendered browser UX and visual quality in dark/light themes and desktop/narrow viewports (`NRQ.02`), (d) code quality and conventions, and (e) architectural boundary compliance (`NRQ.01`).
   - Resolve confirmed findings, re-verify affected checks, and create local commits.

### Delivery Boundaries

Single delivery unit (`UNT.01`) shipping all three tracks together.

## Overengineering and Overspecification Considerations

See [solution.md — Overengineering and Overspecification Considerations](solution.md#overengineering-and-overspecification-considerations). Splitting into one prerequisite step plus two parallel stack-isolated steps eliminates schema-generation conflicts while keeping integration overhead minimal.

## Deliveries

### Unit UNT.01: Unified Headers, Canceled Wait State, and Host-Aware Wait Limits

#### Goal

Deliver `FRQ.01`–`FRQ.06` and `NRQ.01`–`NRQ.03` from [prd.md](prd.md) as one verified, committed change set.

#### Behavior

See [prd.md — Requirements and Critical Scenarios](prd.md#requirements).

#### Work

- **Step 1:** `internal/repository/sqlite/migrations/021_call_canceled.sql`, `internal/domain/delegation/action.go`, `internal/controller/mcp/service.go`, `internal/usecase/mcp/{interfaces.go,interfaces_mock_test.go,call.go,delegation.go,workflows.go}`, `internal/repository/execution/call.go`, `internal/repository/inspection/actions.go`, `internal/controller/web/activity.go`, `api/operator/main.tsp` (`task generate`), unit/integration tests, and E2E test in `tests/`.
- **Step 2:** `internal/domain/delegation/wait.go`, `internal/usecase/execution/{interfaces.go,managed_interfaces.go,chat_handle.go}`, `internal/usecase/orchestrator/binding.go`, `internal/infra/driver/{acp,codex,pi}/`, `internal/usecase/mcp/{interfaces.go,managed.go,delegation.go}`, `internal/controller/mcp/{interfaces.go,prompts.go,turns.go,service.go,presentation.go}`, `docs/mcp-contract.md`, regenerated mocks, unit/integration tests, and E2E tests in `tests/`.
- **Step 3:** `web/src/App.tsx`, `web/src/workbench.css`, `web/src/styles.css`, `web/src/components/{TaskHeader,ArchivedBar,TaskActivity,TaskLifecycleMenu,Stop,MonitorShell,SessionHeader,TranscriptView,Delegation}.tsx`, and Vitest suites under `web/src/components/`.
- **Step 4:** `task build-web`, `task fmt`, `task fix_dry_run`, `task lint`, `npm --prefix web test`, `task check`.

#### Requirements for the performer

- Go backend changes require familiarity with Go 1.27, Clean Architecture consumer-owned interfaces (`mockgen`, `ifaceguard`, `exhaustruct_v5`), SQLite migrations, TypeSpec/`oapi-codegen`, `modelcontextprotocol/go-sdk`, and `itestkit` JSONC E2E tests.
- Web changes require familiarity with React, TypeScript, Ant Design 6.7.4 portal/slot styling, Vitest/Testing Library, and responsive CSS.
- Live visual verification requires rendering the built Web UI in a real browser across dark and light themes and desktop/narrow viewports.

#### Verification

- **In-process Go unit and integration tests:** `WaitPolicy` bounds and zero value; `orchestrator` `SetWaitLimit` on initial live listing, `RetryProof` carry-over, and `Retire` non-resurrection; MCP SDK omitted-default, over-limit, and continuation-grant `tools/list`; bare `context.Canceled` vs `StartOutcomeUnknown` / `execution.FailureError` / joined errors / `BeginShutdown()`; SQLite migration and forward `actionAt` cursor clearing; driver `WaitLimitedDriver` assertions.
- **End-to-end (`tests/` via `task check`):** Public MCP and Operator API tests verifying `WebAction.canceled == true` and managed driver wait-limit schema and enforcement without sleeping 150 seconds; wall time within +10% of Step 0 baseline.
- **Web component tests (`npm --prefix web test`):** Direct header Archive/Restore/Delete, `Escape` focus return, active-work modal guard, keyed branch stop across sibling navigation, retained feedback persistence, `Waiting for subagents…`, and `Canceled` wait rendering.
- **Live rendered browser check:** Real browser inspection in dark and light themes at desktop and narrow viewports with open overlays (`Popconfirm`, `Dropdown`, `Popover`, `Modal`).

#### Exit criteria

- All critical scenarios (`SCN.01`–`SCN.07`) verified.
- `task fmt`, `task fix_dry_run`, `task lint`, `npm --prefix web test`, and `task check` pass cleanly within the timing budget.
- Independent behavioral, UX/visual, code-quality, and architectural checks pass with all confirmed findings resolved.
- Local Git commit(s) created cleanly.

#### Relation

- **Edit dependencies:** Step 1 precedes Steps 2 and 3. Steps 2 and 3 have disjoint edit boundaries and execute in parallel. Step 4 follows both.
- **Check conflicts:** Only Step 4 runs `task build-web` and `task check` (shared `internal/controller/web/dist/` and integration harness resources). During parallel work, Step 2 runs targeted `go test` and Step 3 runs `npm --prefix web test` and web lint/typecheck.

#### Risks

- **Mock and literal churn (MEDIUM):** Interface updates require regenerating mocks via `go generate` and updating struct literals for `exhaustruct_v5`. Mitigated by sequencing Step 1 before Step 2 and validating with `task lint`.
- **Legacy Web DOM test selectors (MEDIUM):** Existing tests asserting `.sf-detail-stop`, header `Task actions` menu, or header `Waiting` pill must be updated to assert the new approved layout without weakening behavioral checks.
- **AntD 6.7.4 portal styling across themes (LOW):** Mitigated by targeting `.ant-popover-container` and root `--sf-*` variables and verifying live in Chromium across both themes.

## Test Strategy

Combines Go unit/integration tests, Vitest component tests, full-daemon JSONC E2E tests (`tests/`), `task fmt`/`task lint`/`task check` gates, and five parallel independent verification passes (backend behavior, frontend behavior, live browser UX, code quality, and architecture).

## Dependencies and Resourcing

Local Go 1.27 toolchain, Node/npm (`web/`), `task`, `oapi-codegen`, `mockgen`, and headless Chromium/Playwright for visual inspection. No external LLM calls or API keys required.

## Project Definition of Done

- `docs/mcp-contract.md` updated for host-bounded wait defaults and maximums.
- All project code and documentation comments written in English.
- `task fmt`, `task fix_dry_run`, `task lint`, `npm --prefix web test`, and `task check` pass within timing budget.
- Clean local Git commit(s).

## Assumptions

- Local headless browser is available for live visual verification; if unavailable, it will be reported explicitly.

## Open Questions

None.

## Standards Deviations

None.

## References

- [problem.md](problem.md)
- [terms.md](terms.md)
- [prd.md](prd.md)
- [solution.md](solution.md)
- [mockup.html](mockup.html)
