# Delivery Plan: ACP Driver with Antigravity and Generic Profiles

Implement the structured stdio ACP driver (`type: acp`) with its `generic` and `antigravity` profiles, migrate backend configuration to the two-level `type` + `profile` model (keeping `tmux` Antigravity as `type: tmux` + `profile: antigravity`), promote shared process-tree teardown and bounded log-tail primitives into `internal/driver/common`, and update documentation and tests to verify all critical scenarios (`SCN.01`-`SCN.07`).

## Key definitions and abbreviations

See `docs/terms.md` and `docs/specs/features/acp-driver/terms.md` for domain and feature terminology (`backend`, `driver`, `profile`, `generic profile`, `ACP`, `managed agent`, `settlement`, `resumption`, `poisoned session`).

## Delivery Strategy

See `docs/specs/features/acp-driver/solution.md` (Section 1: Overview and Module Architecture, Section 2: Configuration Decoding, Probing, and Saved Bindings) and `docs/specs/features/acp-driver/decisions.md` (`DEC.01`-`DEC.08`).

## Main Changes

- Promote the launch-marker process-tree teardown helper, bounded offset log-tail reader, and atomic managed-definition file store from `internal/driver/tmux` into `internal/driver/common` with an opt-in option on `common.StartProcess`.
- Add `acp` driver kind and `generic` profile kind in `internal/domain/driver`, migrate `internal/config` to two-level `type` + `profile` decoding (removing flat `type: antigravity`), and update existing `tmux` Antigravity tests and fixtures.
- Implement the reusable `internal/driver/acp` stdio JSON-RPC driver and `internal/driver/acp/generic` baseline profile, wired into `internal/app` alongside `<state_dir>/acp-logs` post-bind startup sweeping.
- Implement the dedicated `internal/driver/acp/antigravity` profile covering version compatibility, auto-update suppression, role delivery (native system-prompt append and disjoint managed `.md` agent definitions), safe capabilities, `interaction_*` non-approval interception, resume re-application, tool-call normalization, hidden error and poisoned-session classification with private log-tail lookup, and idle update filtering.
- Update project glossary, architecture, operations, README, and example YAML configurations.

## Entities and Invariants

See `docs/specs/features/acp-driver/solution.md` (Sections 1-5) and `docs/specs/features/acp-driver/decisions.md` (`DEC.01`-`DEC.08`).

## New Folders and Components

See `docs/specs/features/acp-driver/solution.md` (Section 1: Overview and Module Architecture).

## Backward Compatibility

No backward compatibility. See `docs/specs/features/acp-driver/solution.md` (Section 1) and `docs/specs/features/acp-driver/target-picture.md`.

## Plan Units

### Unit Status

| Unit | Kind | Performer | Status |
| --- | --- | --- | --- |
| `UNT.01` | Structural preparation | `developer-regular` | Done (`3b4c1fc`) |
| `UNT.02` | Vertical slice | `developer-regular` | Done (`18a1c75`) |
| `UNT.03` | Vertical slice | `developer-complex` | Done (`4a63f90`) |
| `UNT.04` | Vertical slice | `developer-complex` | Done (`7aea68c`, `ae5f0f0`) |
| `UNT.05` | Documentation | `developer-regular` | Done (`5d16393`) |

### Unit Tree

```mermaid
flowchart TD
    UNT01["UNT.01: Shared process-tree teardown, log-tail, and managed-definition store"]
    UNT02["UNT.02: Two-level type + profile config and tmux migration"]
    UNT03["UNT.03: Shared ACP driver core, generic profile, and app wiring"]
    UNT04["UNT.04: Dedicated Antigravity ACP profile"]
    UNT05["UNT.05: User and developer documentation updates"]

    UNT01 --> UNT03
    UNT02 --> UNT03
    UNT03 --> UNT04
    UNT04 --> UNT05
```

### Decomposition Justification

- `UNT.01` is verified directly through `internal/driver/common` unit and integration tests (opt-in descendant teardown on `common.StartProcess`, bounded log-tail reading, atomic managed-definition file store) and the existing `tmux` unit and end-to-end suites, with no stubs or test-only code.
- `UNT.02` is verified directly through `internal/config` unit tests (two-level `type` + `profile` acceptance and rejection rules), `internal/app` config integration tests, and the existing `tmux` end-to-end suite migrated to `type: tmux` + `profile: antigravity`, with no stubs or test-only code.
- `UNT.03` delivers a complete, runnable ACP driver with its built-in `generic` profile wired through `internal/app`, verified end-to-end through `itestkit` (`subfleet` daemon + MCP + Operator HTTP API + `watch`) against a fake standard ACP CLI process (`SCN.01`, `SCN.03`, `SCN.06`, `SCN.07`).
- `UNT.04` plugs the dedicated `antigravity` profile into the already-working ACP driver and verifies all Antigravity-specific behaviors end-to-end without `tmux` on `PATH` (`SCN.01`, `SCN.02`, `SCN.04`, `SCN.05`, `SCN.06`, `SCN.07`).
- `UNT.05` updates user and developer documentation after all runtime behavior is implemented and verified, checked by an independent document-quality assessment and project checks.

## Overengineering and Overspecification Considerations

- **Elements beyond minimal change**:
  - Keeping `UNT.01` separate from `UNT.03` isolates the cross-driver promotion of process-tree teardown, log-tail, and managed-definition store helpers (touching existing `tmux` code) from the new ACP driver implementation, keeping diffs focused and ensuring `tmux` behavior is verified before ACP consumes those primitives.
  - Keeping `UNT.03` (`acp` core + `generic` profile) separate from `UNT.04` (`antigravity` profile) validates the consumer-owned profile boundary (`FRQ.05`) directly: `UNT.03` must run end-to-end with zero Antigravity knowledge, and `UNT.04` must plug in solely through the profile contract.
- **Details deliberately left to implementers**:
  - Exact internal Go type names, interface method signatures, struct field layouts, helper function boundaries, default timeout constants, launch-marker environment variable name, private ACP log filename format, and unit/integration fixture structure.

### Unit UNT.01 - Structural preparation: Shared process-tree teardown, log-tail reader, and managed-definition store

#### Goal
Provide shared, OS-aware launch-marker process-tree teardown (with an opt-in option on `common.StartProcess`), a shared bounded offset log-tail reader, and a shared atomic managed-definition file store in `internal/driver/common`, and switch `internal/driver/tmux` and `internal/driver/tmux/antigravity` to use them without changing `tmux`, `pi_rpc`, or `codex_app_server` behavior.

#### Work
- Move OS-aware launch-marker process-tree discovery and termination from `internal/driver/tmux` into `internal/driver/common`, parameterized by launch marker and excluded PIDs, and fix the `SIGTERM`-grace vs parent-context timeout bug (`DEC.05`) so `SIGKILL` is always sent to surviving owned processes.
- Extend `common.StartProcess` with variadic process options (`DEC.05`) supporting opt-in launch-marker descendant teardown inside `common.Process.reap()` before waiting on stderr drain, leaving existing `pi_rpc` and `codex_app_server` call sites untouched.
- Extract the bounded offset log-tail reader from `internal/driver/tmux/antigravity` and the protocol-agnostic atomic managed-definition file store (parameterized by filename prefix, preserving `os.Link`, symlink defense, `os.SameFile` + SHA-256 verification, and pruning) from `internal/driver/tmux` into `internal/driver/common`, updating `internal/driver/tmux` and `internal/driver/tmux/antigravity` to consume all three shared primitives.
- Add unit and integration tests in `internal/driver/common` covering opt-in descendant process-tree termination (including a detached child process that outlives the parent or holds stderr open), bounded offset log-tail reading, and managed-definition materialization/pruning, while keeping all existing `tmux` tests passing.
- Performer: `developer-regular`.

#### Verification
- Unit and integration tests in `internal/driver/common` and `internal/driver/tmux` (in-process and real OS subprocess tests under `//go:build integration`), plus full `tmux` end-to-end suite via `task check`.
- Unit checks:
  1. Independent assessment of behavior against approved plan, requirements, technical solution, and `decisions.md` (`behavior-assessment`), because process-tree signaling, `reap()` ordering, and atomic managed-definition pruning carry risk of orphaned children, misdirected signals, or unintended file removal.
  2. Independent assessment of code quality (`code-quality`).
  3. Full project checks (`extractor`): `task fmt`, `task fix_dry_run`, `task lint`, `task check`.

#### Exit criteria
- `common.StartProcess` opt-in launch-marker teardown kills detached child processes reliably on exit/close without slowing `task check`, and `pi_rpc`/`codex_app_server` call sites remain unchanged.
- `tmux` and `tmux/antigravity` use the shared process-tree, log-tail, and managed-definition store primitives in `internal/driver/common` with no duplicated OS process-scanning, log-tail I/O, or atomic file-store code.
- Behavior assessment, code-quality assessment, and full project checks (`task lint`, `task check`) pass with no temporary code left behind.

#### Relation
Independent of `UNT.02`. Required by `UNT.03`.

#### Risks
- **HIGH**: Misconfigured excluded PIDs or PGID selection in shared process-tree teardown could signal unrelated host/test processes. Mitigated by preserving ancestor and self-PID exclusion invariants, parameterized excluded PIDs (`tmux` server PID vs none for stdio), unit tests for target partitioning, and real subprocess integration tests.
- **MEDIUM**: Changing `reap()` ordering could introduce a race or hang on `Close()`. Mitigated by bounding the descendant sweep with an explicit internal deadline and running all tests under `-race`.

### Unit UNT.02 - Vertical slice: Two-level backend configuration (`type` + `profile`) and `tmux` migration

#### Goal
Introduce the two-level backend configuration model (`type` + `profile`) and new domain kinds (`acp`, `generic`), remove the flat `type: antigravity` shorthand, and migrate all existing `tmux` Antigravity configuration tests and fixtures to `type: tmux` + `profile: antigravity`.

#### Behavior
When an operator loads or reloads Subfleet configuration, `type: pi` and `type: codex` reject any `profile` field, `type: tmux` requires an explicit valid `profile` (such as `antigravity`), `type: acp` defaults `profile` to `generic` when omitted and accepts explicit profile values, and unknown `type`, unknown `profile`, missing `profile` on `tmux`, or legacy `type: antigravity` are rejected before startup or reload takes effect (leaving any previously active configuration unchanged).

#### Work
- Add the `acp` driver kind and `generic` profile kind in `internal/domain/driver`.
- Update `internal/config` backend resolution to read optional `profile`, map authored `type` (`pi`, `codex`, `tmux`, `acp`), enforce `profile` rules per type, remove `type: antigravity`, and reject unknown types, invalid combinations, or unregistered drivers cleanly.
- Add unit tests in `internal/config` covering all accepted and rejected two-level `type` + `profile` combinations.
- Migrate existing `tmux` Antigravity tests and fixtures (`internal/app/catalog_config_integration_test.go`, `tests/fixtures/antigravity.yaml`, `tests/fixtures/catalog.yaml`, `tests/cases/reload/launches.jsonc`, `tests/cases/watch/antigravity_tools.jsonc`) from `type: antigravity` to `type: tmux` + `profile: antigravity`.
- Performer: `developer-regular`.

#### Verification
- Verification level: run of the application (`itestkit` end-to-end tests + `internal/config` unit tests + `internal/app` integration tests).
- Unit checks:
  1. Independent assessment of behavior against approved plan, requirements, technical solution, and `decisions.md` (`behavior-assessment`), because config loading/reload rejects invalid changes and preserves active policy.
  2. Independent assessment of code quality (`code-quality`).
  3. Full project checks (`extractor`): `task fmt`, `task fix_dry_run`, `task lint`, `task check`.

#### Exit criteria
- All two-level `type` + `profile` acceptance and rejection rules work in `internal/config` (and for `pi`, `codex`, and `tmux` in `app.LoadConfig`, with `driver.ACP` decoder wiring added in `UNT.03`), and all existing `tmux` Antigravity integration and E2E cases pass under `type: tmux` + `profile: antigravity`.
- No references to `type: antigravity` remain in Go code, test fixtures, or JSONC cases.
- Behavior assessment, code-quality assessment, and full project checks pass with no temporary code left behind.

#### Relation
Independent of `UNT.01`. Required by `UNT.03`.

#### Risks
- **MEDIUM**: Missing a test fixture or inline YAML config using `type: antigravity` breaks existing integration or E2E suites. Mitigated by updating every occurrence inventoried during fact collection and running full `task check`.

### Unit UNT.03 - Vertical slice: Shared ACP driver core, `generic` profile, and application wiring

#### Goal
Deliver the reusable stdio JSON-RPC 2.0 ACP driver (`internal/driver/acp`) behind an explicit consumer-owned profile boundary (`FRQ.05`), implement the built-in `generic` profile (`FRQ.03`), and wire `driver.ACP` into `internal/app` so arbitrary standard ACP CLIs run end-to-end without `tmux` (`SCN.01`, `SCN.03`, `SCN.06`, `SCN.07`).

#### Behavior
An operator configures a standard ACP-compatible CLI under `type: acp` (with `profile` omitted or `generic`), starts or reloads `subfleet`, probes availability without requiring SemVer `--version` output, and runs delegated sessions over MCP while observing them through `watch` and the operator HTTP API. Subfleet launches the CLI verbatim over stdio without `tmux`, performs bounded ACP handshake (`protocolVersion: 1`, headless client capabilities), binds the native session ID on `session/new`, delivers role instructions natively when advertised or prepended to the first prompt otherwise, applies configured model, thinking, and mode via category-first `configOptions` or legacy fallback, resolves standard permission requests non-interactively, streams coalesced structured progress (`text`, `thinking`, `tool_call`, `tool_result`, `diagnostic`), handles non-blocking `Submit`, concurrent steering (when supported by profile/peer) or `RefusalError` rejection (on `generic`), bounded `Interrupt` cancellation, `session/resume` or `session/load` (suppressing replayed history), clean process-tree teardown on close/error/interrupt/shutdown, and bounded recovery with preserved diagnostics when a peer stalls.

#### Work
- Implement `internal/driver/acp` with zero profile-kind switches and per-operation subpackages:
  - Consumer-owned profile contract and registration model (config decoding, `SavedSelections`, probing and saved-binding validation, optional capability hooks for managed-definition rendering using the shared `common` store with `subfleet-acp-<role>-<hash>` prefix and optional per-launch diagnostic log preparation/cleanup per `DEC.07`, launch args/env, capabilities/session metadata, permission handling, tool normalization, turn outcome classification, idle update filtering).
  - LF-delimited JSON-RPC 2.0 framing over `encoding/json/v2` with non-JSON stdout tolerance and unknown incoming server request replies (`-32601`).
  - Serialized handle loop (scanner + protocol-owner goroutine), lazy `initialize` + `session/new` under `submitCtx` (`DEC.04`), `ConfirmResume` preferring `session/resume` over `session/load` with history-replay suppression, category-first `configOptions` and legacy fallback, non-blocking `Submit` and steering state machine mapped cleanly to `usecase/session` (`DEC.01`), block-level output coalescing (`DEC.02`), bounded `Interrupt` without closing the subprocess (keeping idempotent `handle.Close()` as single owner of subprocess and process-tree teardown per `DEC.04`), and opt-in launch-marker process-tree teardown via `common.StartProcess` (`DEC.05`).
- Implement `internal/driver/acp/generic` (`Registration()`, `LookPath` probing with fixed handler ID and empty version, required `bin`, verbatim `extra_args`, rejecting `tools`/`exclude_tools`, opaque `mode`, native or first-prompt instruction delivery, non-interactive `allow_once`/`allow_always` permission resolution, standard settlement, with no empty no-op stubs for optional capabilities).
- Wire `driver.ACP` into `internal/app` (`LoadConfig` and `New` with shared `acpProfiles()`, `logsDir = <state_dir>/acp-logs`, invoking the ACP service's stale-log startup sweep after `repository.New` and `listen` succeed per `DEC.03`, `AvailabilityChecker`, `session.Driver`, `operator.LaunchReader`, and `daemon.ManagedAgentManager`), conforming strictly to `ifaceguard.cfg` (`DEC.07`).
- Add unit tests for `internal/driver/acp` and `internal/driver/acp/generic`, plus `itestkit` end-to-end tests with a fake standard ACP CLI subprocess covering `SCN.01` (generic/omitted profile & invalid options), `SCN.03`, `SCN.06` (spawned child process cleanup), and `SCN.07` (stalled handshake/open/resume/cancel).
- Performer: `developer-complex`.

#### Verification
- Verification level: run of the application (`itestkit` end-to-end tests with fake ACP subprocesses + package unit/integration tests).
- Unit checks:
  1. Independent assessment of behavior against approved plan, requirements, technical solution, and `decisions.md` (`behavior-assessment`), because the serialized ACP protocol loop, async submit/steering transitions, and bounded stall recovery involve complex concurrent logic.
  2. Independent assessment of code quality (`code-quality`).
  3. Full project checks (`extractor`): `task fmt`, `task fix_dry_run`, `task lint`, `task check`.

#### Exit criteria
- `SCN.01` (generic/omitted profile and reload rejection), `SCN.03`, `SCN.06`, and `SCN.07` pass end-to-end via `itestkit` without `tmux` and with zero external dependencies added to `go.mod`.
- `internal/driver/acp` contains zero profile-kind switches and `ifaceguard` passes with zero warnings.
- Behavior assessment, code-quality assessment, and full project checks pass with no temporary code left behind.

#### Relation
Depends on `UNT.01` and `UNT.02`. Required by `UNT.04`.

#### Risks
- **HIGH**: Subtle deadlocks or event-ordering bugs in non-blocking `Submit`, concurrent steering, or `Interrupt` cancellation against `usecase/session`'s actor barriers. Mitigated by `DEC.01`/`DEC.04`, dedicated concurrency and race-detector unit tests, and end-to-end `itestkit` tests under `-race`.
- **MEDIUM**: Stalled subprocess recovery tests inflating `task check` wall time. Mitigated by configurable/short test timeouts or immediate test-peer stall signals so integration tests finish quickly without long sleeps.

### Unit UNT.04 - Vertical slice: Dedicated `antigravity` ACP profile

#### Goal
Implement and register the dedicated `antigravity` ACP profile (`internal/driver/acp/antigravity`) so Antigravity subagents run reliably over ACP without `tmux` while accurately handling Antigravity CLI versions, auto-updates, role delivery, safe capabilities, `interaction_*` questions, concurrent steering, resumption, tool normalization, hidden errors, poisoned sessions, and idle background updates (`SCN.01`, `SCN.02`, `SCN.04`, `SCN.05`, `SCN.06`, `SCN.07`).

#### Behavior
On a host without `tmux` on `PATH`, an operator configures `type: acp` + `profile: antigravity`, probes `agy` SemVer compatibility (`>= 1.5.15`, `1.5.25` verified), and runs Antigravity subagent sessions over MCP with `watch` and operator HTTP observability. Subfleet suppresses auto-updates unless overridden in `env`, enforces Antigravity backend/role validation (default `bin: agy`, default `agents_dir`, rejecting `data_dir`, rejecting TUI/transport flags and conflicting `--agent`, enforcing `use_agent` mutual exclusivity, restricting `mode` to `default`/`accept-edits`/`auto`/`plan`), delivers instruction-only roles via `_meta.antigravity.systemPrompt.append` (with first-prompt fallback) and tool-restricted roles via disjoint `subfleet-acp-<role>-<hash>.md` managed definitions (pruned independently of `tmux`), launches `agy acp` with `--dangerously-skip-permissions`, `--disable-telemetry`, and a private `--log-file` under `<state_dir>/acp-logs` (deleted on handle close), intercepts `interaction_*` user-question permission requests without auto-approving them, avoids `agy.security.warning` permission options, supports concurrent steering and `session/resume` with model/thinking re-application, normalizes mixed-case Antigravity tool payloads, filters `⚠ Model produced invalid output.` retry notices, classifies hidden `⚠` upstream failures (recovering `validation_url` or poisoned-session details from the private log tail, emitting a `Diagnostic` `Output` event before `TurnSettled` per `DEC.06`, and marking poisoned sessions `NonResumable`), and safely ignores unsolicited idle updates and vendor child-session notifications.

#### Work
- Implement `internal/driver/acp/antigravity` organized into per-operation subpackages (without importing `internal/driver/tmux/antigravity` and without reading Antigravity SQLite databases):
  - `Registration()` and `common.Compatibility` version routing (`minimum: "1.5.15"`, verified `["1.5.25"]`, `agy --version` prefixes, `AGY_CLI_DISABLE_AUTO_UPDATE=true`).
  - Backend and role config validation and opaque settings capture (`SavedSelections`).
  - Launch argument assembly, private log file lifecycle under `<state_dir>/acp-logs`, managed `.md` agent definition rendering (disjoint `subfleet-acp-<role>-<hash>.md` prefix), and native `_meta.antigravity.systemPrompt.append` delivery.
  - Permission policy (`interaction_*` cancellation with diagnostic, `allow_once` avoiding `agy.security.warning`), tool-call payload normalization, resume model/thinking re-application, idle unsolicited update and child-session notification filtering.
  - Antigravity turn outcome classifier: retry-notice filtering, hidden `⚠` error detection on `end_turn`/`refusal`, bounded private `--log-file` tail lookup via `internal/driver/common` for `validation_url` and poisoned-session details, `Diagnostic` output emission (`DEC.06`), and `NonResumable` poisoned-session marking.
- Register `driver.Antigravity` in `internal/app`'s `acpProfiles()`.
- Add comprehensive unit tests for `internal/driver/acp/antigravity` and `itestkit` end-to-end tests with a fake Antigravity ACP subprocess (running without `tmux` on `PATH`) covering `SCN.01`, `SCN.02`, `SCN.04`, `SCN.05`, `SCN.06` (including private log cleanup and startup sweep), and `SCN.07`, plus coexistence of `type: acp` + `profile: antigravity` and `type: tmux` + `profile: antigravity` managed-agent pruning.
- Performer: `developer-complex`.

#### Verification
- Verification level: run of the application (`itestkit` end-to-end tests with fake Antigravity ACP subprocesses without `tmux` + package unit/integration tests).
- Unit checks:
  1. Independent assessment of behavior against approved plan, requirements, technical solution, and `decisions.md` (`behavior-assessment`), because Antigravity failure classification, poisoned-session marking, `interaction_*` handling, and managed-agent coexistence carry high behavioral risk.
  2. Independent assessment of code quality (`code-quality`).
  3. Full project checks (`extractor`): `task fmt`, `task fix_dry_run`, `task lint`, `task check`.

#### Exit criteria
- All critical scenarios (`SCN.01`, `SCN.02`, `SCN.04`, `SCN.05`, `SCN.06`, `SCN.07`) pass end-to-end via `itestkit` with fake Antigravity ACP processes and without `tmux` on `PATH`.
- `internal/driver/acp/antigravity` does not import `internal/driver/tmux/antigravity` and does not read Antigravity SQLite files.
- Coexisting `acp` and `tmux` Antigravity managed agent definitions do not prune each other's files.
- Behavior assessment, code-quality assessment, and full project checks pass with no temporary code left behind.

#### Relation
Depends on `UNT.03`. Required by `UNT.05`.

#### Risks
- **HIGH**: Misclassifying an Antigravity retry notice as a failure or missing a hidden `end_turn` upstream/poisoned error breaks `SCN.05`. Mitigated by coalescing text blocks before classification (`DEC.02`), table-driven unit tests for every notice pattern and poisoned signature, and end-to-end `itestkit` scenarios.
- **MEDIUM**: Accidental duplication with `internal/driver/tmux/antigravity` triggering `dupl` linter failures. Mitigated by sharing the log-tail reader via `internal/driver/common` (`UNT.01`) and keeping ACP-specific classification focused and minimal.

### Unit UNT.05 - Documentation: User and developer documentation updates

#### Goal
Update project glossary, architecture, operations guide, README, and example configuration files so operators and maintainers have accurate documentation for two-level `type` + `profile` configuration, the ACP driver (`antigravity` and `generic` profiles), and `tmux` Antigravity coexistence.

#### Behavior
Readers consulting `README.md`, `docs/examples/config.yaml`, `docs/examples/config.full.yaml`, `docs/operation.md`, `docs/terms.md`, and `docs/arch.md` see accurate two-level `type` + `profile` configuration syntax (`type: acp` with `profile: antigravity` or default `generic`, and `type: tmux` with `profile: antigravity`), clear user-facing setup guidance free of internal development details, and updated architecture/glossary descriptions.

#### Work
- Update `docs/terms.md` (`backend` examples and broadened `profile` definition for multi-CLI drivers).
- Update `docs/arch.md` (two-level `type` + `profile` config resolution, `internal/driver/acp` + profiles, shared `common` process-tree teardown and log-tail primitives, `<state_dir>/acp-logs`).
- Update `docs/operation.md` (Antigravity ACP vs `tmux` operational guidance, auto-update override, private log directory).
- Update `README.md`, `docs/examples/config.yaml`, and `docs/examples/config.full.yaml` to replace `type: antigravity` with `type: acp` / `type: tmux` + `profile` examples while keeping user-facing docs free of internal implementation details or links to development docs.
- Performer: `developer-regular`.

#### Verification
- Verification level: document review and configuration validation (verify updated example YAML files parse with `app.LoadConfig` where applicable).
- Unit checks:
  1. Independent assessment of documents of changes of work (`text-quality`).
  2. Full project checks (`extractor`): `task lint`, `task check`, and `task build`.

#### Exit criteria
- All six documentation/example files accurately reflect the implemented two-level configuration and ACP driver with zero remaining `type: antigravity` references in user docs or examples.
- Independent document assessment (`text-quality`) and full project checks pass.

#### Relation
Depends on `UNT.04`.

#### Risks
- **LOW**: Example YAML configs drifting from the implemented decoder schema. Mitigated by verifying example files against `app.LoadConfig` during `UNT.05` and `verify_implementation`.

## Whole-Result Verification Stages

After all plan units are complete, the workflow verifies the whole result through these stages:
- `verify_implementation`: Verify implementation (full test suite, linters, build, `task check` wall-time comparison against baseline `33.116s`, and acceptance scenario verification).
- `user_review`: User accepts result (present final acceptance report covering all five acceptance scenarios in `target-picture.md`).

## Test Strategy

- **Unit tests (`//go:build !integration`, `task test`)**: Cover `internal/driver/common` process-tree target partitioning and log-tail edge cases, `internal/config` two-level `type` + `profile` parsing and rejection, `internal/driver/acp` JSON-RPC framing, handshake, config option resolution, streaming coalescing, steering state machine, cancellation, and error mapping, `internal/driver/acp/generic` config/probing/permissions/instructions, and `internal/driver/acp/antigravity` version routing, extra-arg validation, managed `.md` rendering, `interaction_*` interception, tool normalization, retry filtering, hidden error classification, `validation_url` extraction, and poisoned-session detection.
- **Integration tests (`//go:build integration`, `task check`)**: Cover real subprocess opt-in process-tree teardown in `internal/driver/common`, `app.LoadConfig` config validation, and `itestkit` end-to-end scenarios (`tests/cases/`) exercising full `subfleet` daemon + MCP + Operator HTTP API + `watch` flows with fake standard ACP and Antigravity ACP test peers (no `tmux` on `PATH`, no real LLM calls or API keys).
- **Performance hygiene**: Compare `task check` wall time after completion against the `33.116s` baseline and keep growth within 10% (using signal-driven synchronization instead of fixed sleeps).

## Dependencies and Resourcing

- Zero new external Go dependencies (`go.mod` / `go.sum` unchanged); uses `encoding/json/v2`, `encoding/json/jsontext`, and existing project dependencies.
- Local verification requires Go toolchain (`task`), existing linters (`golangci-lint`, `nilness`, `ifaceguard`, `govulncheck`), and fake subprocess test peers built into the test binary (mirroring `tests/peers_test.go`).

## Project Definition of Done

- All 5 plan units (`UNT.01`-`UNT.05`) completed, assessed, and committed.
- All 7 critical scenarios (`SCN.01`-`SCN.07`) and 5 acceptance scenarios in `target-picture.md` verified by automated tests and checks.
- `task fmt`, `task fix_dry_run` (clean), `task lint` (0 issues, 0 `ifaceguard` errors, 0 vulnerabilities), `task build`, and `task check` (all tests pass under `-race`, combined coverage >= 80%, wall time within 10% of `33.116s` baseline or justified) all pass.
- User and developer documentation updated and verified by `text-quality`.

## Assumptions

No unverified assumptions remain; all specification open questions were resolved in `docs/specs/features/acp-driver/solution.md` and codebase integration contracts were verified during fact collection and independent assessment.

## Open Questions

No open questions remain.

## Standards Deviations

No standards deviations are planned.

## References

- `docs/specs/features/acp-driver/target-picture.md` - Confirmed target picture, acceptance scenarios, boundaries, and verification policy.
- `docs/specs/features/acp-driver/problem.md` - Validated problem statement (`PRM.01`).
- `docs/specs/features/acp-driver/terms.md` - Validated feature terminology and layer alignment.
- `docs/specs/features/acp-driver/prd.md` - Validated requirements (`FRQ.01`-`FRQ.05`, `NRQ.01`-`NRQ.02`) and critical scenarios (`SCN.01`-`SCN.07`).
- `docs/specs/features/acp-driver/solution.md` - Validated technical solution.
- `docs/specs/features/acp-driver/decisions.md` - Implementation decisions (`DEC.01`-`DEC.08`) within confirmed boundaries.
