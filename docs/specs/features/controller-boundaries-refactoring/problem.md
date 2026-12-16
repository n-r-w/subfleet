# Problem Statement

## Key definitions and abbreviations
- **Controller**: An inbound transport, CLI, or TUI adapter under `internal/controller/` responsible only for input reception, validation, DTO conversion, and delegation to a `usecase` interface.
- **Consumer-owned interface**: A behavioral Go interface declared by its consuming package alongside its command and response types, implemented by an outer or sibling layer with compile-time `ifaceguard` verification.

## Context
Following `RM04` ([package-boundaries-refactoring](../package-boundaries-refactoring/problem.md)) and `RM05` ([codex-orchestrator](../codex-orchestrator/problem.md)), a structural audit of `internal/controller/` (`setup`, `hook`, `watch`, `bridge`, `http`, `mcp`) and the top-level `internal/` layout identified remaining Clean Architecture boundary violations.

## Observed Problem
- `PRM.01`: Non-daemon controller packages under `internal/controller/` (`setup`, `hook`, `watch`, `bridge`) mix thin inbound adaptation with business orchestration, state machines, and outbound I/O.
  - `PRB.01`: `internal/controller/setup` (with `setup/antigravity` and `setup/codex`) owns installation/uninstallation rules, ownership checks, `hooks.state` diffing, rollback policy, JSON/TOML file I/O, and `codex app-server --stdio` RPC directly inside `internal/controller/`.
  - `PRB.02`: `internal/controller/hook` (with `hook/antigravity` and `hook/codex`) embeds provider-neutral hook orchestration, `syscall.Flock`-serialized `hook-state.json` persistence, daemon HTTP calls, and Antigravity JSONL checkpoint scanning directly inside `internal/controller/`.
  - `PRB.03`: `internal/controller/bridge` combines stdio `mcp.Connection` framing with Streamable HTTP/SSE transport, `ErrUnknownSession` recovery state machine, and disconnect teardown.
  - `PRB.04`: `internal/controller/watch` mixes Bubble Tea TUI state with HTTP/SSE transport (`watch/transport`), transcript history projection and token redaction (`watch/history`), and YAML theme preferences (`prefs.go`).
- `PRM.02`: Inverted and cross-controller dependencies break layer isolation.
  - `PRB.05`: `internal/app/config.go` imports `internal/controller/setup/antigravity` and `internal/controller/setup/codex` for `orchestrator.clients.*` config decoders, pulling CLI controller packages into the daemon composition root.
  - `PRB.06`: `internal/controller/bridge` imports `internal/controller/mcp` for shared wire constants and protocol guidance strings.
- `PRM.03`: Duplicated transport, initialization, and workflow-stage logic across controllers.
  - `PRB.07`: Loopback URL validation and proxy-free, redirect-rejecting HTTP client construction are duplicated across `controller/hook`, `controller/bridge`, and `controller/watch/transport`.
  - `PRB.08`: Multi-usecase `initialize` composition resides in `internal/controller/mcp/service.go` rather than `internal/usecase/orchestrator`.
  - `PRB.09`: Active workflow-stage gating and exit guidance are duplicated between `internal/controller/http/hooks.go` and `internal/controller/mcp/workflow_result.go`.
- `PRM.04`: Backend CLI drivers live at top-level `internal/driver/` instead of `internal/infra/driver/`, leaving `internal/` inconsistent with the canonical `app`, `config`, `controller`, `domain`, `infra`, `repository`, `usecase`, `utils` layout.

## Affected Audience
- Subfleet maintainers evolving CLI commands (`setup`, `hook`, `mcp`, `watch`), daemon inbound transports (`http`, `mcp`), host-client integrations, and backend drivers.

## Evidence
- Structural inspection of `internal/controller/{setup,hook,watch,bridge,http,mcp}`, `internal/app/config.go`, and `internal/driver/` (33 packages) prior to `RM06`.

## Impact
- **HIGH** maintainability and coupling impact: changes to CLI protocols, host-client config formats, TUI views, or HTTP/SSE transport affect oversized controller packages and leak CLI dependencies into `internal/app`.
- **NONE** on runtime behavior when invariants are preserved.

## Current State
All public CLI, MCP, HTTP/SSE, and TUI behaviors work and pass checks, but `internal/controller/` packages own use-case and infrastructure logic, `internal/app/config.go` depends on `controller/setup/*`, and `internal/driver/` sits outside `internal/infra/`.

## Desired State
Every controller under `internal/controller/` is a thin inbound adapter delegating to `internal/usecase/*` over consumer-owned interfaces; outbound adapters and persistence live under `internal/infra/*` and `internal/repository/*`; `internal/app` has zero CLI-controller imports; and `internal/driver/` lives at `internal/infra/driver/`.

## Problem Boundary
- **Included**: Layer separation across `internal/controller/{setup,hook,watch,bridge,http,mcp}`, `internal/usecase/*`, `internal/infra/*`, `internal/repository/*`, `internal/config/watch`, and relocating `internal/driver/` to `internal/infra/driver/`.
- **Excluded**: Any changes to CLI flags, exit codes, fail-open hook behavior, stdout/stderr formats, on-disk schemas, `codex app-server` RPC, daemon HTTP/SSE/MCP protocols, or TUI behavior.

## Assumptions
- No external Go modules import packages under `internal/`.

## Open Questions
No open questions.
