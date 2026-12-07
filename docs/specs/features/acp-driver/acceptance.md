# Acceptance Report: ACP Driver with Antigravity and Generic Profiles

## 1. Summary of Changes

All five planned units and follow-up fixes have been implemented and committed on branch `acp` (base `origin/master` at `f98db5c`, `HEAD` at `847516e`), with zero new external Go dependencies (`go.mod` / `go.sum` unchanged) and zero changes to `internal/usecase/session`, `internal/driver/pi`, or `internal/driver/codex`:

- **`UNT.01` (`3b4c1fc`, plus signal-driven test fix `0e6d257`)**: Promoted OS-aware launch-marker process-tree teardown (with opt-in `WithLaunchMarkerTeardown()` on `common.StartProcess` and unconditional post-TERM bounded `SIGKILL`), bounded offset log-tail reading (`common.LogOffset`, `common.ReadLogTail`), and the atomic symlink-safe `common.ManagedDefinitionStore` from `internal/driver/tmux` into `internal/driver/common`, and wired `tmux` and `tmux/antigravity` to use all three shared primitives.
- **`UNT.02` (`18a1c75`)**: Added `driver.ACP` and `driver.Generic` to `internal/domain/driver`, implemented two-level `type` + `profile` decoding in `internal/config` (`pi`/`codex` reject `profile`, `tmux` requires explicit `profile`, `acp` defaults `profile` to `generic`, flat `type: antigravity` removed), and migrated all existing `tmux` Antigravity tests, fixtures, and JSONC cases to `type: tmux` + `profile: antigravity`.
- **`UNT.03` (`4a63f90`)**: Implemented the reusable stdio JSON-RPC 2.0 ACP driver (`internal/driver/acp` with per-operation subpackages `framing`, `handshake`, `updates`, `requests`, `submission`, consumer-owned `Profile` + optional `ManagedDefinitionProfile` and `DiagnosticLogProfile` interfaces, zero `driver.ProfileKind` switches), the built-in `generic` profile (`internal/driver/acp/generic`), full `internal/app` wiring (including post-bind `<state_dir>/acp-logs` startup sweep), and unit, integration, and `itestkit` end-to-end tests.
- **`UNT.04` (`7aea68c`, plus Round 2 hardening `ae5f0f0`)**: Implemented the dedicated `antigravity` ACP profile (`internal/driver/acp/antigravity` with per-operation subpackages `agents`, `launch`, `permissions`, `tools`, `outcome`), zero imports of `internal/driver/tmux/antigravity`, zero Antigravity SQLite reading, SemVer compatibility (`>= 1.5.15`, `1.5.25` verified), `AGY_CLI_DISABLE_AUTO_UPDATE=true` default, non-ACP `extra_args` rejection, `_meta.antigravity.systemPrompt.append` + first-prompt fallback + disjoint `subfleet-acp-<role>-<hash>.md` managed definitions, safe headless capabilities, `interaction_*` non-approval cancellation with diagnostic and `allow_once`-only permission policy (avoiding `agy.security.warning`), concurrent steering, `session/resume` option re-application, tool call & structured result normalization, CommonMark fence-aware retry/error filtering, private `--log-file` `validation_url` / poisoned-session (`NonResumable`) classification, registered in `internal/app`, with full unit, integration, and `itestkit` E2E coverage without `tmux` on `PATH`.
- **`UNT.05` (`5d16393`)**: Updated `docs/terms.md`, `docs/arch.md`, `docs/operation.md`, `README.md`, `docs/examples/config.yaml`, and `docs/examples/config.full.yaml` (validated with `app.LoadConfig`, zero remaining legacy `type: antigravity` references, user-facing docs free of internal implementation details).

## 2. Project Checks

All project checks ran after the last code and documentation changes:

| Check | Baseline (`f98db5c`) | Final (`5d16393` / `847516e`) | Status |
| --- | --- | --- | --- |
| `task fix_dry_run` | Exit 0 (no diffs) | Exit 0 (no diffs) | Passed |
| `task lint` (`nilness`, `golangci-lint` unit & `--build-tags=integration`, `ifaceguard`, `govulncheck`) | Exit 0 (0 issues, no `ifaceguard` errors, no vulnerabilities) | Exit 0 (0 issues, `ifaceguard: no errors found`, `No vulnerabilities found`) | Passed |
| `task check` (unit + integration `-race` + combined coverage >= 80%) | Exit 0, `33.116s`, `87.0%` coverage | Exit 0, `31.690s` (-4.3% vs baseline), `87.0%` coverage | Passed |
| `BUILD_ROOT="$(mktemp -d)" task build` | Exit 0 | Exit 0 | Passed |
| `go test -v -race -count=1 -tags=integration ./tests -run 'TestRuntimeCases/(ACP\|Reload_rejects_invalid_tmux_profile)'` | N/A | Exit 0 (`9/9` cases passed in `3.16s`) | Passed |

Zero checks regressed compared to baseline.

## 3. Acceptance Scenarios and Critical Scenarios Verification

All automated checks used isolated fake/test ACP CLI subprocesses (no real LLM calls, no API keys, and no interactive/runtime invocation of real `agy` against `~/.gemini/antigravity-cli`, per `target-picture.md` and `AGENTS.md`).

| Scenario | Evidence (Tests & Checks) | Status |
| --- | --- | --- |
| Acceptance 1 / `SCN.01` (`FRQ.01`): Two-level `type` + `profile` configuration & reload | `TestBackendTypeAndProfileYAML` (`internal/config`), `internal/app/catalog_config_integration_test.go`, `TestRuntimeCases/Reload_rejects_invalid_tmux_profile_and_retains_bound_policy` (`0.14s`), `TestRuntimeCases/ACP_generic_configuration_acceptance_and_reload_rejection` (`0.08s`), `TestRuntimeCases/ACP_Antigravity_full_lifecycle_without_tmux` reload rejections (`--model`, `data_dir`, `yolo`, `--help`, `-h`, `--login`) | Passed |
| Acceptance 2 / `SCN.02` (`FRQ.02`, `FRQ.04`): Antigravity ACP lifecycle without `tmux` | `TestRuntimeCases/ACP_Antigravity_full_lifecycle_without_tmux` (`1.77s`), `TestRuntimeCases/ACP_Antigravity_private_logs_and_tmux_managed-agent_coexistence` (`0.19s`), `internal/driver/acp/antigravity/...` unit & integration suites (SemVer probing, auto-update default & override, `_meta.antigravity.systemPrompt.append`, managed `.md` + disjoint `tmux` pruning, `use_agent`, normalized tool calls & structured object results, concurrent steering on `usage_update`, stop, `session/resume` option re-application, `watch` & Operator HTTP visibility) | Passed (fake Antigravity ACP peer) |
| Acceptance 3 / `SCN.03` (`FRQ.02`, `FRQ.03`): Generic ACP profile | `TestRuntimeCases/ACP_generic_full_session_lifecycle` (`1.53s`), `internal/driver/acp/generic/...`, `internal/driver/acp/handshake/...` (`LookPath` probing, verbatim `extra_args`, standard ACP v1 `systemPrompt` and first-prompt fallback, category-first `configOptions` refresh & legacy fallback, non-interactive permissions, coalesced `watch` & Operator HTTP output, `RefusalError` overlap, `session/resume` and `session/load` replay suppression) | Passed (fake standard ACP peer) |
| Acceptance 4 / `SCN.04`, `SCN.05` (`FRQ.04`): Capabilities, `interaction_*`, hidden errors, retries, poisoned sessions, idle updates | `TestRuntimeCases/ACP_Antigravity_permissions,_hidden_errors,_and_poisoned_sessions` (`0.42s`), `internal/driver/acp/antigravity/{permissions,outcome}/...` (headless capabilities, `interaction_*` cancellation with diagnostic, `allow_once`-only policy avoiding `agy.security.warning`, retry notice filtering, fenced code preservation, hidden `⚠` upstream errors, `validation_url` extraction from `VALIDATION_REQUIRED` log records, poisoned session `NonResumable` error state, idle & child notification suppression) | Passed (fake Antigravity ACP peer) |
| Acceptance 5 / `SCN.06`, `SCN.07` (`NRQ.01`, `NRQ.02`): Process-tree teardown & stalled recovery | `TestStartProcessWithLaunchMarkerTeardownKillsDetachedChild`, `TestReapLaunchDescendantsSendsSIGKILLWhenOuterContextExpires` (`internal/driver/common`), `TestRuntimeCases/ACP_detached_child_process-tree_teardown` (`0.25s`), `TestRuntimeCases/ACP_stalled_cancel_bounded_recovery` (`2.48s`), `TestRuntimeCases/ACP_Antigravity_child_teardown,_stalled_recovery,_and_fallback_instructions` (`2.67s`), `TestStalledHandshakeTimeoutStderrAndIdempotentClose` (`internal/driver/acp`) | Passed |
| `FRQ.05`: Structural separation of shared ACP core and profiles | Verified by `ifaceguard` (no errors), zero `driver.ProfileKind` switches in `internal/driver/acp`, zero imports of `internal/driver/tmux/antigravity` or SQLite in `internal/driver/acp/antigravity`, and final whole-project `architecture-assessment` (0 strongly recommended findings) | Passed |

**Not exercised in this run**:
- Live runtime execution against a real signed-in `agy` CLI or real LLM providers (prohibited without explicit isolation and user request per `target-picture.md` and `AGENTS.md`).
- macOS (`darwin`) runtime execution (verified on Linux; Darwin `ps` parser is covered by unit tests).

## 4. Plan Execution, Decisions, and Autonomous Progression

- All five plan units (`UNT.01`-`UNT.05`) were delivered in order, with two standalone follow-up commits cleanly separated from their parent units: `0e6d257` (replacing a flaky 30ms timeout in `TestReapLaunchDescendantsSendsSIGKILLWhenOuterContextExpires` with signal-driven `SIGTERM` synchronization) and `ae5f0f0` (hardening Antigravity non-ACP flag validation, CommonMark fence-aware failure classification, log-record URL correlation, retry-only poisoned log fallback, and terminal tool-patch name preservation).
- Implementation stages proceeded autonomously without intermediate confirmation as approved under Option 1; all implementation decisions within confirmed boundaries are recorded in `docs/specs/features/acp-driver/decisions.md` (`DEC.01`-`DEC.15`), including:
  - Keeping `internal/usecase/session` unchanged for concurrent steering (`DEC.01`),
  - Block-level coalescing of ACP streaming chunks for `watch` deduplication and notice filtering (`DEC.02`),
  - Two-phase `internal/app` wiring with driver-owned post-bind `<state_dir>/acp-logs` startup sweep (`DEC.03`),
  - Lazy session init under `submitCtx` and single-owner idempotent `handle.Close()` (`DEC.04`),
  - Promoting process-tree teardown, bounded log-tail reader, and atomic `ManagedDefinitionStore` (with `sync.Mutex`) to `internal/driver/common` (`DEC.05`, `DEC.13`),
  - Pre-settlement `Diagnostic` `Output` emission (`DEC.06`),
  - Optional `ManagedDefinitionProfile` / `DiagnosticLogProfile` capability interfaces (`DEC.07`),
  - Exact ACP v1 `systemPrompt` (`{"mode":"append","content":[...]}`) and `select`-option `configOptions` semantics (`DEC.12`).

## 5. Rejected Assessment Findings and Observed Defects Outside Scope

### Rejected findings / accepted boundaries
- **Detached child that strips its inherited environment (`DEC.09`)**: Rejected adding OS-specific kernel containment (such as cgroups or job wrappers); accepted the launch-marker process-tree teardown boundary specified in `solution.md` Section 5.
- **Symlinked `cwd` re-resolution & `select`-option `type` field (`DEC.12`)**: Rejected after primary-source verification confirmed `usecase/session/start.go` already canonicalizes `PhysicalCWD` via `ResolveWorkingDirectory`, and ACP v1 sends `type` only for `boolean` config options.
- **Vendor-specific unverified edge cases (`DEC.11`, `DEC.13`)**: Accepted `agents_dir` independence from `--gemini-dir`, `usage_update` steering boundary and stable turn log offset, standard category/ID resume options, per-frame 16 MiB bound without a separate whole-turn cap, and retry notices concatenated without a newline or step boundary.
- **Minor test-style / optional review notes (`DEC.10`, `DEC.14`, `DEC.15`, and final architecture review)**: Rejected low-impact optional test-style findings, the two remaining minor `FND.08` test-harness notes (idle-TTL expiration reuses `releaseHandle` -> `handle.Close()`, and `internal/driver/acp` never imports `tmux`), and final architecture review `FND.01` (`mode` read once in `acp.ConfigDecoder.DecodeAgent` and validated by each profile avoids YAML decoding duplication across profiles).

### Defects noticed outside task scope (reported without modifying unrelated packages)
1. **`internal/usecase/session/transitions.go:273-279`**: When `TurnSettled` carries `ev.ProgressBatch` while `a.queued == true`, `actor.settle` returns via `a.finishQueued(...)` without calling `a.commitObservation(ctx, ev.ProgressBatch, update)`, discarding `ev.ProgressBatch`. (ACP avoids triggering this by emitting failure diagnostics as `Output` events before `TurnSettled` per `DEC.06`.)
2. **`internal/driver/tmux/routing_integration_test.go:330`**: Observed one intermittent `fork/exec .../custom-cli: text file busy` (`ETXTBSY`) failure during a parallel `-race` run on Linux; subsequent full `task check` runs passed cleanly.

## 6. Remaining Technical Debt and Risks

- **Asynchronous steer RPC rejection metadata (`DEC.01`)**: Keeping `internal/usecase/session` unchanged means that in the rare case of a steer RPC returning an asynchronous JSON-RPC error after `SteeringQueued` committed and before `SteeringDelivered`, the exact steer error is preserved in durable `Diagnostic` history while Turn 2's `View.Failure` reports `steering_delivery_unconfirmed` (`Uncertain: true`) upon Turn 1 settlement.
- **Antigravity pattern locality (`solution.md` Section 1)**: Keeping Antigravity's `.md` frontmatter renderer and poisoned-session / `validation_url` matchers local to `internal/driver/acp/antigravity` avoids cross-driver coupling with `internal/driver/tmux/antigravity` at the accepted cost of maintaining two small pattern sets if Antigravity error wording changes later.
- **Real `agy` live smoke test**: When convenient, running one manual isolated live smoke session against `agy 1.5.25` with `type: acp` + `profile: antigravity` will complement the fake-peer automated suite.
