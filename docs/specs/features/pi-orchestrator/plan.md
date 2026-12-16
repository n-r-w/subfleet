# Delivery Plan: Pi CLI Orchestrator Integration

Implement first-class vanilla Pi CLI 1.10.0 orchestrator integration (`subfleet setup pi`, `subfleet hook pi <event>`, `orchestrator.clients.pi`, and managed `<config-dir>/extensions/subfleet.ts`) and update repository documentation.

## Key definitions and abbreviations

See [terms.md](terms.md) for feature-specific terminology and [docs/terms.md](../../../terms.md) for project-wide terms.

## Delivery Strategy

See [solution.md](solution.md#rollout-and-data-migration). Delivered across sequential vertical-slice units with verification after each slice.

## Main Changes

1. Create feature specifications under `docs/specs/features/pi-orchestrator/`.
2. Add `internal/domain/client/pi.go`, `internal/infra/pi/config/`, `internal/controller/hook/pi/`, and wire `internal/app/config.go` and `cmd/subfleet/hook.go`.
3. Add `internal/usecase/setup/pi/` (with `interfaces_mock_test.go`), `internal/infra/setup/pi/` (managing `mcp.json`, fixed-path `extensions/subfleet.ts`, and 42 reserved Pi 1.10.0 CLI flags), and wire `cmd/subfleet/setup.go` and CLI integration tests.
4. Update `docs/roadmap.md`, `docs/arch.md`, `README.md`, `docs/operation.md`, and `docs/examples/config.full.yaml`.

## Entities and Invariants

See [solution.md](solution.md#proposed-solution) and [solution.md](solution.md#security-considerations).

## New Folders and Components

See [solution.md](solution.md#proposed-solution):
- `docs/specs/features/pi-orchestrator/` (`problem.md`, `terms.md`, `prd.md`, `solution.md`, `plan.md`)
- `internal/domain/client/pi.go`
- `internal/infra/pi/config/`
- `internal/controller/hook/pi/`
- `internal/usecase/setup/pi/` (including `interfaces_mock_test.go`)
- `internal/infra/setup/pi/`

## Backward Compatibility

See [solution.md](solution.md#rollout-and-data-migration). No backwards compatibility constraints; `orchestrator.clients.pi` is additive.

## Order of Work

Execute 4 sequential steps:
1. **Step 1 (Unit UNT.01)**: Feature specification documents (`docs/specs/features/pi-orchestrator/{problem,terms,prd,solution,plan}.md`).
2. **Step 2 (Unit UNT.02)**: Slice 1 — Domain constants (`internal/domain/client/pi.go`), Pi config decoder (`internal/infra/pi/config/`), app config wiring (`internal/app/config.go`), Pi hook controller (`internal/controller/hook/pi/`), and CLI hook wiring (`cmd/subfleet/hook.go`).
3. **Step 3 (Unit UNT.03)**: Slice 2 — Pi setup usecase (`internal/usecase/setup/pi/` with `interfaces_mock_test.go`), Pi setup infra (`internal/infra/setup/pi/`), managed `extensions/subfleet.ts` generation, CLI setup wiring (`cmd/subfleet/setup.go`), and CLI integration tests (`cmd/subfleet/cli_setup_hook_integration_test.go`).
4. **Step 4 (Unit UNT.04)**: User, architecture, example, and roadmap documentation updates (`docs/roadmap.md`, `docs/arch.md`, `README.md`, `docs/operation.md`, `docs/examples/config.full.yaml`).

### Delivery Boundaries

Single combined feature accepted after full `task fmt`, `task fix_dry_run`, `task lint`, `task check`, and isolated live smoke verification against local `pi` 1.10.0 in a disposable `--agent-dir`.

## Overengineering and Overspecification Considerations

See [solution.md](solution.md#overengineering-and-overspecification-considerations).

## Deliveries

### Unit UNT.01: Feature Specifications

#### Goal
Record the problem statement, terminology, requirements, technical solution, and delivery plan in `docs/specs/features/pi-orchestrator/`.

#### Work
- Create `docs/specs/features/pi-orchestrator/{problem,terms,prd,solution,plan}.md`.

#### Requirements for the performer
Technical writing aligned with repository documentation templates and `AGENTS.md`.

#### Verification
Verify all settled technical details, 42 Pi 1.10.0 built-in CLI flags, Clean Architecture constraints, and Markdown links across the 5 files.

#### Exit criteria
All 5 specification documents are complete, internally consistent, and have valid links.

#### Relation
Prerequisite for `UNT.02`–`UNT.04`.

#### Risks
- Specification drift from Pi 1.10.0 runtime behavior (impact: `LOW`; mitigated by grounding in verified Pi 1.10.0 investigation findings).

### Unit UNT.02: Domain Constants, Config Decoder, and Hook Pipeline

#### Goal
Deliver `FRQ.01`, `FRQ.11`, `FRQ.12`, `NRQ.01`, `SCN.01`, `SCN.06`, `SCN.07`, and `SCN.08`.

#### Behavior
- `orchestrator.clients.pi` decodes `tools`, `exclude_tools`, and `replace_system_prompt` with strict unknown-key rejection and `tools: []` vs omitted distinction.
- `subfleet hook pi {session-start,compact,post-tool}` handles `startup`/`new`/`fork`, `resume`/`compact` restore with fallback, `reload`/unknown no-op, `post-tool` token extraction, delegated session binding, and fail-open `{}` replies.

#### Work
- Add `internal/domain/client/pi.go` (`Pi`, `EventSessionStart`, `EventCompact`, `EventPostTool` only).
- Add `internal/infra/pi/config/` and register in `internal/app/config.go`.
- Add `internal/controller/hook/pi/` (zero `internal/infra/*` imports, `ifaceguard` assertions) and register in `cmd/subfleet/hook.go`.
- Add unit and in-process integration tests.

#### Requirements for the performer
Go Clean Architecture, `ifaceguard`, `encoding/json/v2`, `mo.Option`, `exhaustruct_v5`, and `testify`.

#### Verification
Unit (`!integration`) and integration (`integration`) tests with `-race` on `internal/infra/pi/...`, `internal/app/...`, `internal/controller/hook/pi/...`, and `cmd/subfleet/...`, plus `task fmt` and `task lint`.

#### Exit criteria
All affected packages pass `-race` tests and `task lint`.

#### Relation
Depends on `UNT.01`; prerequisite for `UNT.03` and `UNT.04`.

#### Risks
- Package import cycle or `ifaceguard` failure if `controller/hook/pi` imports `internal/infra/*` (impact: `LOW`; prevented by keeping `controller/hook/pi` strictly decoupled from `infra`).

### Unit UNT.03: Setup Usecase, Setup Infra, Managed Extension, and CLI Integration

#### Goal
Deliver `FRQ.02`–`FRQ.10`, `NRQ.01`–`NRQ.03`, and `SCN.02`–`SCN.05`.

#### Behavior
- `subfleet setup pi` idempotently updates `<config-dir>/mcp.json` (`exposure: "direct"`, `timeout: 3600`), validates `agent_name` against generic syntax and all 42 Pi 1.10.0 reserved flags pre-flight, verifies ownership of fixed-path `extensions/subfleet.ts` via `os.Lstat`, and installs `extensions/subfleet.ts`.
- `--dry-run` validates and reports planned actions without disk writes; `--uninstall` skips `agent_name` and `DecodeSettings` validation and removes `mcpServers.subfleet` and ownership-marked `extensions/subfleet.ts`.
- `extensions/subfleet.ts` implements opt-in `--<agent_name>`, delegated `SUBFLEET_SESSION_ID` isolation, `systemPromptOptions.sections["subfleet"]` / `customPrompt`, `pi.setActiveTools` + `tool_call` filtering (`tools: []` keeps active MCP tools), compaction-retry delivery (`context` / `agent_end`), and fail-open `runHook`.

#### Work
- Add `internal/usecase/setup/pi/` (zero `internal/infra/*` imports, `interfaces_mock_test.go` via `mockgen`).
- Add `internal/infra/setup/pi/` (`ifaceguard` assertions, 42 reserved flags, fixed-path `InspectFile`, `mcp.json` merge, `extensions/subfleet.ts` template).
- Wire `cmd/subfleet/setup.go` and extend `cmd/subfleet/cli_setup_hook_integration_test.go`.
- Add unit, integration, and JS extension verification tests.

#### Requirements for the performer
Go Clean Architecture, `mockgen`, `ifaceguard`, `encoding/json/v2`, atomic file writes, and Node.js extension runtime verification.

#### Verification
Unit (`!integration`) and integration (`integration`) tests with `-race` on `internal/usecase/setup/pi/...`, `internal/infra/setup/pi/...`, and `cmd/subfleet/...`, JS extension verification tests, `task fmt`, and `task lint`.

#### Exit criteria
All setup and extension scenarios pass `-race` tests and `task lint`.

#### Relation
Depends on `UNT.02`; prerequisite for `UNT.04`.

#### Risks
- `builtin:mcp` registering `mcp__subfleet__*` after user extensions in `before_agent_start` on turn 1 (impact: `MEDIUM`; mitigated by calling `pi.setActiveTools(...)` without mutating `event.systemPromptOptions.selectedTools`).

### Unit UNT.04: User, Architecture, Example, and Roadmap Documentation

#### Goal
Deliver `FRQ.13` by updating user, example, architecture, and roadmap documentation.

#### Behavior
- Documentation accurately describes `subfleet setup pi`, `orchestrator.clients.pi`, `pi --subfleet`, and Pi architecture packages.

#### Work
- Update `docs/roadmap.md`, `docs/arch.md`, `README.md`, `docs/operation.md`, and `docs/examples/config.full.yaml`.

#### Requirements for the performer
English technical documentation aligned with `AGENTS.md` (keeping internal development details and links out of user-facing docs such as `README.md`).

#### Verification
Parse `docs/examples/config.full.yaml` with the configuration loader and verify all documented keys, flags, and paths against implemented code.

#### Exit criteria
All documentation files are accurate and consistent with the implementation.

#### Relation
Depends on `UNT.02` and `UNT.03`.

#### Risks
- Drift between documented YAML keys or CLI flags and implemented code (impact: `LOW`; mitigated by verifying against source files).

## Test Strategy

- Full repository quality gates (`NRQ.04`): `task fmt`, `task fix_dry_run`, `task lint`, and `task check` (`-race`, combined coverage `>= 88.0%`, wall time within +10% of the pre-change baseline).
- Automated JS extension runtime verification for `extensions/subfleet.ts` covering opt-in flag gating, `SUBFLEET_SESSION_ID` isolation, `tools: []` keeping active MCP tools, `replace_system_prompt`, `before_agent_start`/`context`/`agent_end` compaction retry, and `runHook` fail-open timeouts.
- Isolated live smoke test of `subfleet setup pi`, `--dry-run`, idempotent re-run, and `--uninstall` against local `pi` 1.10.0 in a disposable `--agent-dir`.

## Dependencies and Resourcing

Uses existing repository Go dependencies (`encoding/json/v2`, `github.com/samber/mo`, `github.com/stretchr/testify`, `go.uber.org/mock`) and Node.js for extension verification. No new Go module dependencies are added.

## Project Definition of Done

- `task fmt`, `task fix_dry_run`, `task lint`, and `task check` pass cleanly (`-race`, `>= 88%` coverage, wall time within +10% of baseline).
- Isolated live smoke verification against `pi` 1.10.0 in a disposable `--agent-dir` succeeds.
- All requirements (`FRQ.01`–`FRQ.13`, `NRQ.01`–`NRQ.04`) and scenarios (`SCN.01`–`SCN.08`) are verified.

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
- [AGENTS.md](../../../../AGENTS.md) - Repository engineering and testing rules.
