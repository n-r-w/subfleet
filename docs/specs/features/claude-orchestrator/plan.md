# Delivery Plan: Claude Code Orchestrator Integration

Implement first-class Claude Code orchestrator integration (`subfleet setup claude`, `subfleet hook claude <event>`, and `orchestrator.clients.claude`), unify shared orchestrator client and hook constants into `internal/domain/client`, and update user, example, architecture, and roadmap documentation.

## Key definitions and abbreviations

See [terms.md](terms.md) for feature-specific terminology and [docs/terms.md](../../../terms.md) for project-wide terms.

## Delivery Strategy

See [solution.md](solution.md#rollout-and-data-migration). Delivered as a single logical feature across 4 sequential vertical slices on `master`.

## Main Changes

1. Add Claude Code config decoding (`internal/infra/claude/config`), Markdown agent definition rendering (`internal/infra/claude/definition.go`), and Claude Code lifecycle hook controller (`internal/controller/hook/claude`) wired into `internal/app/config.go` and `cmd/subfleet/hook.go`.
2. Add Claude Code setup use case (`internal/usecase/setup/claude`) and filesystem/JSON store (`internal/infra/setup/claude`) wired into `cmd/subfleet/setup.go`.
3. Unify orchestrator client identifiers, `SubfleetServerKey`, and hook event constants across `antigravity`, `claude`, and `codex` into `internal/domain/client`, removing duplicate `constants.go` files from `internal/infra/{antigravity,codex}` and eliminating `internal/infra/*` imports from `internal/controller/hook/*` production code.
4. Add feature specification documents under `docs/specs/features/claude-orchestrator/` and update `README.md`, `docs/operation.md`, `docs/examples/config.full.yaml`, `docs/arch.md`, and `docs/roadmap.md`.

## Entities and Invariants

See [solution.md](solution.md#proposed-solution) and [solution.md](solution.md#security-considerations).

## New Folders and Components

See [solution.md](solution.md#proposed-solution):
- `internal/domain/client/` (`client.go`)
- `internal/infra/claude/` (`definition.go`, `definition_test.go`, `config/config.go`, `config/config_test.go`)
- `internal/controller/hook/claude/` (`adapter.go`, `hook.go`, unit and integration tests)
- `internal/usecase/setup/claude/` (`interfaces.go`, `interfaces_mock_test.go`, `service.go`, `service_test.go`)
- `internal/infra/setup/claude/` (`store.go`, `hooks.go`, `store_test.go`, `setup_integration_test.go`)
- `docs/specs/features/claude-orchestrator/` (`problem.md`, `terms.md`, `prd.md`, `solution.md`, `plan.md`)

## Backward Compatibility

See [solution.md](solution.md#rollout-and-data-migration). Additive feature; no backward-compatibility shims required.

## Order of Work

Execute 4 sequential vertical-slice units:
1. **Unit UNT.01 (`023e7fa`)**: Claude Code config decoder, agent definition renderer, and hook pipeline.
2. **Unit UNT.02 (`603a4dd`)**: Claude Code setup adapter, managed agent installer, and CLI wiring.
3. **Unit UNT.03 (`2269314`)**: Unify orchestrator client and hook constants in `internal/domain/client`.
4. **Unit UNT.04**: Feature specifications and user/example/architecture/roadmap documentation.

### Delivery Boundaries

Single combined delivery accepted after full repository quality gates (`task fmt`, `task fix_dry_run`, `task lint`, `task check`), empirical CLI verification against local Claude Code `2.1.348` in a disposable temporary directory, and independent behavioral and code-quality review.

## Overengineering and Overspecification Considerations

See [solution.md](solution.md#overengineering-and-overspecification-considerations).

## Deliveries

### Unit UNT.01: Claude Code Config Decoder, Agent Renderer, and Hook Pipeline (`023e7fa`)

#### Goal
Deliver `FRQ.01`, `FRQ.08`, `FRQ.09`, `NRQ.01`, and `SCN.01`, `SCN.06`–`SCN.08`.

#### Behavior
- `orchestrator.clients.claude` parses and validates `description`, `tools`, `disallowed_tools`, `model`, `effort`, and `permission_mode`, rejecting unknown keys and invalid enum values.
- `RenderAgentDefinition` emits line-1 `---` YAML frontmatter with `Agent` guaranteed in `disallowedTools`, post-frontmatter ownership marker, and optional body.
- `subfleet hook claude session-start` and `post-tool` handle lifecycle injection/restoration, fallback token capture, `agent_id` built-in subagent filtering, `SUBFLEET_SESSION_ID` forwarding, and fail-open execution.

#### Work
- `internal/infra/claude/definition.go`, `internal/infra/claude/config/config.go`, and unit tests.
- `internal/app/config.go` (`OrchestratorClientDecoders` registration) and config integration tests.
- `internal/controller/hook/claude/{adapter.go,hook.go}`, unit tests, integration tests, and `cmd/subfleet/hook.go` wiring.
- CLI integration tests in `cmd/subfleet/cli_setup_hook_integration_test.go`.

#### Verification
Unit (`!integration`) and integration (`integration`) tests with `-race` on touched packages plus `task lint`.

#### Exit criteria
All unit and integration tests pass with `-race`, `task lint` passes, and commit `023e7fa` is clean.

#### Relation
Prerequisite for `UNT.02`, `UNT.03`, and `UNT.04`.

### Unit UNT.02: Claude Code Setup Adapter and Managed Agent Installer (`603a4dd`)

#### Goal
Deliver `FRQ.02`–`FRQ.07`, `NRQ.02`, `NRQ.03`, and `SCN.02`–`SCN.05`, `SCN.09`.

#### Behavior
- `subfleet setup claude` resolves default `$HOME/.claude.json` + `$HOME/.claude/` vs `--config-dir` / `CLAUDE_CONFIG_DIR`, atomically updates `.claude.json` and `settings.json`, and always materializes ownership-marked `agents/<agent_name>.md`.
- Supports `--dry-run`, `--uninstall`, `--config-dir`, and `--config` with pre-flight validation, foreign-file/symlink protection, and strict idempotency.

#### Work
- `internal/usecase/setup/claude/{interfaces.go,interfaces_mock_test.go,service.go,service_test.go}`.
- `internal/infra/setup/claude/{store.go,hooks.go,store_test.go,setup_integration_test.go}`.
- `cmd/subfleet/setup.go` wiring and CLI integration scenarios in `cmd/subfleet/cli_setup_hook_integration_test.go`.

#### Verification
Unit tests (`mockgen`), real-FS package integration tests, CLI integration tests with `-race`, `task lint`, and empirical validation against local Claude Code `2.1.348` (`claude mcp get subfleet`, `claude plugin validate`).

#### Exit criteria
All setup scenarios pass with `-race`, `task lint` passes, empirical Claude CLI validation succeeds, and commit `603a4dd` is clean.

#### Relation
Depends on `UNT.01`; prerequisite for `UNT.03` and `UNT.04`.

### Unit UNT.03: Unified Client and Hook Constants (`2269314`)

#### Goal
Deliver `FRQ.10`.

#### Behavior
- All orchestrator client names (`Antigravity`, `Claude`, `Codex`), `SubfleetServerKey`, and hook event constants (`EventSessionStart`, `EventPostTool`, `EventPreInvocation`) are sourced from `internal/domain/client`.
- Zero `internal/infra/*` imports remain in `internal/controller/hook/*` production code.

#### Work
- Create `internal/domain/client/client.go`.
- Remove `internal/infra/antigravity/constants.go`, `internal/infra/codex/constants.go`, and per-client duplicate constants.
- Update `internal/app/config.go`, `internal/controller/hook/*`, `internal/usecase/setup/*`, `internal/infra/setup/*`, and affected tests.

#### Verification
`go test -race` on all affected packages and `task lint` (`ifaceguard`).

#### Exit criteria
All tests and `task lint` pass with zero `internal/infra/*` imports in `internal/controller/hook/*` production code; commit `2269314` is clean.

#### Relation
Depends on `UNT.01` and `UNT.02`; prerequisite for `UNT.04`.

### Unit UNT.04: Feature Specifications and Documentation Updates

#### Goal
Deliver `FRQ.11` with accurate feature specifications and user, example, architecture, and roadmap documentation.

#### Behavior
- All 5 specification files under `docs/specs/features/claude-orchestrator/` match the final implemented architecture.
- `README.md`, `docs/operation.md`, `docs/examples/config.full.yaml`, `docs/arch.md`, and `docs/roadmap.md` document Claude Code setup, hooks, `orchestrator.clients.claude`, and `internal/domain/client` accurately, keeping `README.md` strictly user-facing.

#### Work
- Create `docs/specs/features/claude-orchestrator/{problem,terms,prd,solution,plan}.md`.
- Update `README.md`, `docs/operation.md`, `docs/examples/config.full.yaml`, `docs/arch.md`, and `docs/roadmap.md`.

#### Verification
- Run `go test -race -count=1 -tags=integration ./internal/app/...` (verifying config tests and `docs/examples/config.full.yaml` compatibility).
- Verify all relative Markdown links across created/modified docs resolve cleanly.
- Verify `README.md` contains no links to `docs/specs/` or internal implementation details.

#### Exit criteria
All documentation is accurate against `HEAD`, config integration tests pass, and links are valid.

#### Relation
Depends on `UNT.01`–`UNT.03`.

## Test Strategy

- Full repository quality gates: `task fmt`, `task fix_dry_run`, `task lint`, and `task check` (`-race`, combined coverage `>= 88.0%`, wall time within +10% of the 47.32s baseline).
- Empirical CLI smoke verification against local Claude Code `2.1.348` (`claude mcp get subfleet`, `claude plugin validate`) in a disposable temporary directory.
- Independent behavioral review covering `SCN.01`–`SCN.09` and independent code-quality review of the integrated diff.

## Dependencies and Resourcing

Uses existing repository dependencies (`encoding/json/v2`, `go.yaml.in/yaml/v3`, `github.com/samber/mo`, `github.com/stretchr/testify`, `go.uber.org/mock`). No new Go module dependencies are added.

## Project Definition of Done

- `task fmt`, `task fix_dry_run`, `task lint`, and `task check` pass cleanly (`-race`, `>= 88%` coverage, wall time within +10% of baseline).
- Empirical Claude Code `2.1.348` CLI validation passes in a disposable temporary directory.
- Behavioral and code-quality reviews complete with all accepted findings resolved.

## Assumptions

No unverified assumptions remain.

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
