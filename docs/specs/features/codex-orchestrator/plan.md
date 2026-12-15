# Delivery Plan: Codex CLI Orchestrator Integration and Client-Scoped Orchestrator Config

Implement first-class Codex CLI orchestrator integration (`subfleet setup codex` and `subfleet hook codex <event>`), redesign `orchestrator:` in `config.yaml` into shared fields plus strictly validated `orchestrator.clients.<client>` subsections, and update repository documentation (including fixing existing Antigravity drift in `docs/operation.md`).

## Key definitions and abbreviations

See [terms.md](terms.md) for feature-specific terminology (`orchestrator client`, `delegated session`, `hook trust`, `profile config`, `CODEX_HOME`, `client-scoped orchestrator config`) and `docs/terms.md` for project-wide terms.

## Delivery Strategy

See [solution.md](solution.md#rollout-and-data-migration). Delivered as a single logical feature across 4 sequential vertical-slice commits on `master`.

## Main Changes

1. Replace Antigravity-specific top-level fields (`description`, `tools`) on `orchestrator:` with pluggable `OrchestratorClientConfigDecoder` under `orchestrator.clients.<client>`, migrating `internal/controller/setup/antigravity` and updating shared config and setup contracts.
2. Extract shared hook token extraction into `internal/controller/hook/token.go`, add `internal/controller/hook/codex/` (`session-start`, `post-tool`), and register it in `cmd/subfleet/hook.go`.
3. Add `internal/controller/setup/codex/` (MCP registration with `tool_timeout_sec = 3600`, `hooks.json` registration with `additionalContextLimit: 0` / `matcher: "^mcp__subfleet__"` / `timeout: 10`, `codex app-server --stdio` trust and config management with `--uninstall` index re-keying, and always-created ownership-protected `<agent_name>.config.toml` profile with `[agents] enabled = false` and optional `orchestrator.clients.codex` settings) and register it in `internal/app/config.go` and `cmd/subfleet/setup.go`.
4. Add feature specification documents under `docs/specs/features/codex-orchestrator/` and update `README.md`, `docs/operation.md`, `docs/examples/config.full.yaml`, `docs/arch.md`, `docs/roadmap.md`, and `docs/tech-debt.md`.

## Entities and Invariants

See [solution.md](solution.md#proposed-solution) and [solution.md](solution.md#security-considerations).

## New Folders and Components

See [solution.md](solution.md#proposed-solution):
- `internal/controller/hook/codex/` (`adapter.go`, `hook.go`, unit and integration tests)
- `internal/controller/setup/codex/` (`adapter.go`, `config.go`, `config_toml.go`, `fs.go`, `hooks.go`, `profile.go`, `rpc.go`, `setup.go`, unit and integration tests)
- `docs/specs/features/codex-orchestrator/` (`problem.md`, `terms.md`, `prd.md`, `solution.md`, `plan.md`)

## Backward Compatibility

See [solution.md](solution.md#rollout-and-data-migration). No backward compatibility; legacy top-level `orchestrator.tools` and `orchestrator.description` are rejected.

## Order of Work

Execute 4 sequential vertical-slice steps:
1. **Step 1 (Unit UNT.01)**: Client-scoped `orchestrator.clients.<client>` config redesign and Antigravity migration.
2. **Step 2 (Unit UNT.02)**: Codex hook adapter (`subfleet hook codex session-start` and `post-tool`) and shared token extraction.
3. **Step 3 (Unit UNT.03)**: Codex setup adapter (`subfleet setup codex`), `codex app-server --stdio` RPC client, and profile generation.
4. **Step 4 (Unit UNT.04)**: Feature specifications and user/architecture/roadmap/tech-debt documentation updates.

Sequential execution avoids merge conflicts on shared wiring files (`cmd/subfleet/setup.go`, `cmd/subfleet/cli_setup_hook_integration_test.go`, `internal/app/config.go`) and ensures Step 3 builds directly on `OrchestratorClientConfigDecoder` (Step 1) and `hookcodex.ClientName` (Step 2).

### Delivery Boundaries

Single combined delivery accepted after full `task check`, independent behavioral and code-quality review, and isolated live smoke verification against local `codex-cli 0.177.4` in a disposable temporary `CODEX_HOME`.

## Overengineering and Overspecification Considerations

See [solution.md](solution.md#overengineering-and-overspecification-considerations).

## Deliveries

### Unit UNT.01: Client-Scoped Orchestrator Config and Antigravity Migration

#### Goal
Deliver `FRQ.01` and `SCN.01` for `orchestrator:` and `orchestrator.clients.antigravity`, removing Antigravity-specific fields from shared `internal/config` and `internal/controller/setup` contracts.

#### Behavior
- `subfleet serve` and `subfleet setup antigravity` parse shared `orchestrator.{agent_name,instructions,instructions_file}` and `orchestrator.clients.antigravity.{description,tools}`.
- Unknown client names under `orchestrator.clients` and legacy top-level `orchestrator.tools` / `orchestrator.description` fail validation.
- `subfleet setup antigravity` generates `agents/<agent_name>.md` when shared instructions are non-empty or `orchestrator.clients.antigravity.tools` is present; uninstall continues validating targets and removing all ownership-marked agent files.

#### Work
- `internal/config/interfaces.go`: add `OrchestratorClientConfigDecoder` and regenerate mocks.
- `internal/config/orchestrator_agent.go`, `internal/config/service.go`, `internal/config/catalog.go`: export `DefaultOrchestratorAgentName`, replace `HasCustomization()` with `HasInstructions()`, refactor `OrchestratorAgent` and `Load` / `LoadOrchestratorAgent` / `LoadOrchestratorAgentForUninstall` to accept `map[string]OrchestratorClientConfigDecoder` with exact lowercase client key matching.
- `internal/controller/setup/adapter.go`: replace `Description` / `Tools` on `setup.OrchestratorAgent` with `HasInstructions bool` and `ClientSettings mo.Option[[]byte]`.
- `internal/controller/setup/antigravity/`: add `ConfigDecoder` implementing `config.OrchestratorClientConfigDecoder`, update `setup_agent.go` and tests.
- `internal/app/config.go` and `cmd/subfleet/setup.go`: wire `app.OrchestratorClientDecoders()` keyed by `hookantigravity.ClientName` and pass `setup.OrchestratorAgent` whenever `orchestrator:` is present.
- Update affected unit and integration tests.

#### Requirements for the performer
Go clean architecture, interface-ownership compliance (`ifaceguard`), `mockgen`, `exhaustruct_v5`, and `encoding/json/v2`.

#### Verification
Unit (`!integration`) and integration (`integration`) tests with `-race` on `internal/config/...`, `internal/controller/setup/...`, `internal/app/...`, `cmd/subfleet/...`, `internal/driver/acp/...`, and `internal/repository/workflow/...`, plus `task fmt` and `task lint`.

#### Exit criteria
All affected packages compile and pass `-race` tests (unit and integration), `task lint` passes, and the step commit is clean.

#### Relation
Prerequisite for `UNT.03` and `UNT.04`.

#### Risks
- Import cycle between `internal/config`, `internal/controller/setup/antigravity`, and `internal/app` (impact: `LOW`; verified acyclic via `go list`).

### Unit UNT.02: Codex Hook Adapter (`subfleet hook codex`)

#### Goal
Deliver `FRQ.09`, `FRQ.10`, `FRQ.11`, `NRQ.01`, and `SCN.05`–`SCN.08`.

#### Behavior
- `subfleet hook codex session-start [--managed-by-hooks]` handles `startup`/`clear`/`fork` via `Daemon.SessionStart`, and `compact`/`resume` via `Daemon.Restore` with top-level empty-restore fallback to `Daemon.SessionStart`, emitting Codex's `hookSpecificOutput` envelope or `{}\n`.
- `subfleet hook codex post-tool` captures `orchestrator_token` from `mcp__subfleet__*` `tool_input` and `mcp__subfleet__init` `tool_response`, updates `StateStore`, and emits `{}\n`.
- Delegated sessions (`SUBFLEET_SESSION_ID`) bind via `env.BoundSession` (leaf -> `{}\n`, orchestrating -> permitted catalogs + child token).
- All error, timeout, and malformed-input paths fail open with `{}\n` and exit code `0`.

#### Work
- Extract shared `MaxHookPayload` and `ExtractOrchestratorToken` into `internal/controller/hook/token.go` and reuse in both `hook/antigravity` and `hook/codex`.
- Create `internal/controller/hook/codex/` (`adapter.go`, `hook.go`, unit and integration tests).
- Register `hookcodex.New()` in `cmd/subfleet/hook.go`.
- Add CLI-level integration tests in `cmd/subfleet/cli_setup_hook_integration_test.go` against a real in-process daemon HTTP server and `StateStore`.

#### Requirements for the performer
Go, `encoding/json/v2`, `exhaustruct_v5`, `ifaceguard`, and `testify`.

#### Verification
Unit (`!integration`) and integration (`integration`) tests with `-race` in `internal/controller/hook/...` and `cmd/subfleet/...`, plus `task fmt` and `task lint`.

#### Exit criteria
All hook scenarios `SCN.05`–`SCN.08` pass with `-race`, `task lint` passes, and the step commit is clean.

#### Relation
Sequential after `UNT.01` on `cmd/subfleet/cli_setup_hook_integration_test.go`; prerequisite for `UNT.03` (`hookcodex.ClientName`) and `UNT.04`.

#### Risks
- Nested JSON string parsing in MCP `CallToolResult.content[].text` (impact: `MEDIUM`; mitigated by testing exact payload shape captured from `codex-cli 0.177.4`).

### Unit UNT.03: Codex Setup Adapter (`subfleet setup codex`)

#### Goal
Deliver `FRQ.01` (Codex client config), `FRQ.02`–`FRQ.08`, `NRQ.02`, `NRQ.03`, and `SCN.01`–`SCN.04`.

#### Behavior
- `subfleet setup codex` idempotently registers `[mcp_servers.subfleet]` (`tool_timeout_sec = 3600`, `args = ["mcp", "--managed-by-hooks"]`, `env_vars = ["SUBFLEET_SESSION_ID"]`), registers `SessionStart` (`additionalContextLimit: 0`, `timeout: 10`) and `PostToolUse` (`matcher: "^mcp__subfleet__"`, `timeout: 10`) in `$CODEX_HOME/hooks.json`, trusts them via `codex app-server --stdio` (`hooks/list` filtered to `source == "user"` + `config/batchWrite`), and creates ownership-marked `$CODEX_HOME/<agent_name>.config.toml` (`[agents] enabled = false`, optional `developer_instructions`, optional `orchestrator.clients.codex` settings).
- `--dry-run` validates inputs, ownership markers, profile names, and `codex app-server` reachability against a disposable temporary directory without creating or mutating `configDir`.
- `--uninstall` short-circuits when `configDir` is absent or contains no Subfleet artifacts, removes Subfleet entries and ownership-marked `*.config.toml` profiles, re-keys shifted third-party `[hooks.state."..."]` entries using canonical before/after `hooks/list` responses, and restores `hooks.json` best-effort if `config/batchWrite` fails.

#### Work
- Create `internal/controller/setup/codex/` (`adapter.go`, `config.go`, `config_toml.go`, `fs.go`, `hooks.go`, `profile.go`, `rpc.go`, `setup.go`, unit and integration tests with a lightweight self-re-exec fake `codex` helper process).
- Register `setupcodex.NewConfigDecoder()` (keyed by `hookcodex.ClientName`) in `internal/app/config.go` and `setupcodex.New()` in `cmd/subfleet/setup.go`.
- Add CLI-level integration tests in `cmd/subfleet/cli_setup_hook_integration_test.go` covering install, re-run, `--dry-run`, `--uninstall`, and `orchestrator.clients.codex` validation.

#### Requirements for the performer
JSON-RPC 2.0 NDJSON subprocess handling, TOML read-only inspection and `config/batchWrite` diffing, atomic file writes, collision-free `hooks.state` index re-keying, `ifaceguard`, `exhaustruct_v5`, and `encoding/json/v2`.

#### Verification
Unit (`!integration`) and integration (`integration`) tests with `-race` in `internal/controller/setup/codex`, `internal/app`, and `cmd/subfleet`, plus `task fmt` and `task lint`.

#### Exit criteria
All setup scenarios `SCN.01`–`SCN.04` pass with `-race`, `task lint` passes, and the step commit is clean.

#### Relation
Depends on `UNT.01` and `UNT.02`; prerequisite for `UNT.04`.

#### Risks
- Collision during `hooks.state` re-keying when a shifted third-party hook moves into a slot formerly occupied by Subfleet (impact: `MEDIUM`; mitigated by building a single desired-key edit map per affected key so occupied target keys receive one `replace` edit and never a conflicting delete).
- Slow subprocess compilation in integration tests hurting `task check` wall time (impact: `MEDIUM`; mitigated by reusing `os.Executable()` self-re-exec test-helper mode with zero extra `go build`).

### Unit UNT.04: Feature Specifications and Documentation Updates

#### Goal
Deliver `FRQ.12`, add standalone feature specification documents under `docs/specs/features/codex-orchestrator/`, update user, example, architecture, and roadmap documentation, fix pre-existing Antigravity drift in `docs/operation.md`, and record `internal/controller/` boundary refactoring debt in `docs/tech-debt.md`.

#### Behavior
- Documentation accurately describes `subfleet setup codex`, `orchestrator.clients.{antigravity,codex}`, `subfleet setup antigravity --config` and managed `agents/<agent_name>.md`, architecture packages, roadmap status, and technical debt.

#### Work
- Create `docs/specs/features/codex-orchestrator/{problem,terms,prd,solution,plan}.md`.
- Update `README.md`, `docs/operation.md`, `docs/examples/config.full.yaml`, `docs/arch.md`, and `docs/roadmap.md`.
- Create `docs/tech-debt.md` recording the `internal/controller/` architectural boundary audit.

#### Requirements for the performer
English technical documentation aligned with repository documentation conventions (keeping internal development details and links out of user-facing docs such as `README.md`).

#### Verification
Verify `docs/examples/config.full.yaml` parses cleanly via Subfleet's configuration loader, verify every documented flag/key/path against HEAD code, and inspect `git diff` / `git status`.

#### Exit criteria
All specification and documentation files are accurate, consistent with HEAD, and free of user-facing internal development links in `README.md`.

#### Relation
Depends on `UNT.01`–`UNT.03`.

#### Risks
- Drift between documented YAML keys or CLI flags and implemented code (impact: `LOW`; mitigated by verifying every key and flag directly against HEAD source files).

## Test Strategy

- Full repository quality gates after all units are integrated: `task fmt`, `task fix_dry_run`, `task lint`, and `task check` (`-race`, combined coverage `>= 88.0%`, wall time within +10% of the pre-change baseline).
- Isolated live smoke test of `subfleet setup codex`, `--dry-run`, idempotent re-run, and `--uninstall` against local `codex-cli 0.177.4` using a disposable temporary `CODEX_HOME`.
- Independent behavioral review across all `FRQ`/`NRQ`/`SCN` items and independent code-quality review of the integrated diff.

## Dependencies and Resourcing

Uses existing repository dependencies (`encoding/json/v2`, `github.com/pelletier/go-toml/v2`, `github.com/samber/mo`, `github.com/stretchr/testify`, `go.uber.org/mock`). No new Go module dependencies are added.

## Project Definition of Done

- `task fmt`, `task fix_dry_run`, `task lint`, and `task check` pass cleanly (`-race`, `>= 88%` coverage, wall time within +10% of baseline).
- Isolated live smoke verification against `codex-cli 0.177.4` in a disposable temporary `CODEX_HOME` succeeds.
- Behavioral and code-quality reviews complete with all accepted findings resolved.
- Clean commits per plan step on `master`.

## Assumptions

- Self-re-exec test helper pattern (`os.Executable()`) runs cleanly under `go test -race` without spawning extra `go build` invocations during `task check`.

## Open Questions

No open questions.

## Standards Deviations

None.

## References

- [problem.md](problem.md) - Problem statement.
- [terms.md](terms.md) - Feature terminology.
- [prd.md](prd.md) - Requirements and critical scenarios.
- [solution.md](solution.md) - Technical solution.
- `AGENTS.md` - Repository engineering and testing rules.
