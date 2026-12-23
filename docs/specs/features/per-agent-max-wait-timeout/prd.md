# Idea: Per-Agent Maximum Wait Timeout for `subagent_wait`

## Definitions

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Wait Handling glossary](../workbench-headers-and-wait-handling/terms.md).

## Context and Problem

See [problem.md](problem.md). Subfleet currently caps `subagent_wait` only through hardcoded managed-driver host limits (`150s` for Antigravity ACP, `3540s` for Codex and Pi) and leaves delegated roles unbounded with a `1800s` default. Operators need per-role and per-managed-orchestrator wait caps so calling agents backed by models with short prompt cache TTLs wake up in time to keep their prompt cache warm.

## Goal

Allow operators to configure an optional `max_wait_seconds` ceiling on individual delegated roles (`agents.<name>`) and managed Workbench orchestrator profiles (`orchestrator.managed.<name>`) so each caller advertises and enforces its own effective `default` and `maximum` `subagent_wait` timeout without weakening any driver-imposed safety ceiling.

## Affected Scenarios

- Daemon configuration loading, strict YAML validation, and live configuration reload (`POST /api/v1/reload`).
- MCP `tools/list` discovery schema projection for `subagent_wait` (`default`, `maximum`, and parameter description).
- MCP `subagent_wait` timeout resolution, server-side validation rejection, and `managed_calls.timeout_ns` journaling.
- Managed Workbench chat creation, open, daemon restart, and resumption.

## Scope and Non-Scope

### In Scope

- Adding optional `max_wait_seconds` (strictly positive YAML integer seconds) to both `agents.<name>` and `orchestrator.managed.<name>` in `config.yaml`.
- Resolving `agents.<name>.max_wait_seconds` dynamically from the active configuration snapshot on every delegated `tools/list` and `subagent_wait` request, taking effect immediately after live reload.
- Capturing `orchestrator.managed.<name>.max_wait_seconds` in managed chat launch settings and combining it with any driver-declared host wait limit via `min(driver_limit, configured_limit)`.
- Advertising effective `default` (`min(1800, effective_max)`) and `maximum` (`effective_max`) in `tools/list` and rejecting explicit `timeout_seconds > effective_max` with an invalid-argument tool error (no silent clamping).
- Unit, integration, and end-to-end test coverage, plus updates to [config.full.yaml](../../../examples/config.full.yaml), [mcp-contract.md](../../../mcp-contract.md), and [operation.md](../../../operation.md).

### Out of Scope

- External (unmanaged) orchestrators: no `orchestrator.max_wait_seconds` setting, no new CLI flag or HTTP header on `subfleet mcp`, and no behavior changes for external MCP connections.
- Dynamically recalculating wait limits when an operator switches models mid-session inside an already created Workbench chat.
- Applying managed-driver `ManagedWaitLimit` ceilings to delegated subagent roles (`agents.<name>`).
- Configuring `default` wait timeout independently of `maximum` (`default` always derives as `min(1800s, effective_max)`).
- Web UI or terminal monitor layout changes (existing wait views already display effective `timeout_seconds` and timeout status).

## Requirements

### Functional Requirements

- [X] **FRQ.01 (Optional `max_wait_seconds` setting on delegated roles and managed orchestrators):**
  - Both `agents.<name>` and `orchestrator.managed.<name>` accept an optional `max_wait_seconds` key.
  - When present, `max_wait_seconds` must be a strictly positive YAML integer representable as a Go `time.Duration` in seconds. Zero, negative, fractional, non-integer, `null`, or overflowing values fail configuration loading and live reload with a validation error identifying the section and key.
  - `agents.<name>.max_wait_seconds` is accepted on any configured role regardless of whether that role currently grants nested `agents` delegation permissions.
  - `orchestrator.managed.<name>.max_wait_seconds` does not affect client setup or uninstall configuration loading (`subfleet setup` / `subfleet uninstall`).
- [X] **FRQ.02 (Dynamic per-role wait policy for delegated MCP callers):**
  - For every delegated MCP caller bound to a session (`X-Subfleet-Session-Id`), Subfleet resolves `max_wait_seconds` dynamically from the active configuration snapshot using the caller's verified role name.
  - When the role configures `max_wait_seconds: N`:
    - `tools/list` advertises `subagent_wait.inputSchema.properties.timeout_seconds` with `default: min(1800, N)`, `maximum: N`, and matching parameter description.
    - Calling `subagent_wait` without `timeout_seconds` waits up to `min(1800, N)` seconds.
    - Calling `subagent_wait` with `timeout_seconds > N` is rejected with an invalid-argument tool error stating the allowed range (no silent clamping).
  - When `max_wait_seconds` is omitted on the role, no configured ceiling applies (`default: 1800`, no `maximum`). Removing the role also lifts the ceiling for authorized direct waits on its existing children, but does not restore discovery of `subagent_wait` in `tools/list`.
  - After a live reload (`POST /api/v1/reload`) updates `agents.<name>.max_wait_seconds`, running delegated sessions of that role immediately observe the updated limit on subsequent `tools/list` and `subagent_wait` calls (alongside the existing `notifications/tools/list_changed` notification).
- [X] **FRQ.03 (Per-profile wait policy for managed orchestrators combined with driver host limits):**
  - For a managed Workbench chat created from `orchestrator.managed.<name>`, `max_wait_seconds` is stored in the chat's frozen launch settings and preserved across daemon restarts and session resumptions.
  - Whenever the managed chat opens or resumes a handle, its effective wait ceiling is the tighter of its driver's host wait limit (if any) and the profile's configured `max_wait_seconds` (`min(driver_limit, configured_limit)` when both exist, or whichever single ceiling exists). Configuration can only tighten a driver's technical limit, never raise it above the driver's ceiling.
  - `tools/list` and `subagent_wait` advertise and enforce this effective ceiling (`default: min(1800, effective_max)`, `maximum: effective_max`), recording the effective duration in `managed_calls.timeout_ns` when `timeout_seconds` is omitted and rejecting explicit values above `effective_max`.
  - Pre-existing saved managed chats without a stored `max_wait_seconds` value continue operating with only their driver host limit (if any).
- [X] **FRQ.04 (Unchanged external orchestrator behavior):**
  - External (unmanaged) orchestrators continue to receive `default: 1800`, no `maximum`, and unchanged `subagent_wait` validation regardless of `max_wait_seconds` settings on `agents.*` or `orchestrator.managed.*`.

### Non-Functional Requirements

- [X] **NRQ.01 (Single source of wait-policy logic and Clean Architecture boundaries):**
  - Ceiling combination and timeout validation remain owned by `internal/domain/delegation` (`WaitPolicy`).
  - Configuration decoding stays in `internal/config`, delegated role lookup stays in `internal/usecase/catalog`, managed-chat limit combination stays in `internal/usecase/execution`, and MCP schema projection and error presentation stay in `internal/controller/mcp`, with no new cross-layer import edges or import cycles.
- [X] **NRQ.02 (No database migration and verification budget):**
  - No SQLite schema migration is required.
  - Full unit, integration, and end-to-end verification under `task check` passes without regressing wall time by more than 10% over the pre-change baseline.

## Justification of Requirements

- `FRQ.01` and `FRQ.02` close `PRM.01` (`PRB.01`) by giving every delegated role its own schema-advertised and server-enforced wait limit with instant live-reload updates.
- `FRQ.01` and `FRQ.03` close `PRM.01` (`PRB.02`) by allowing managed Workbench profiles to tighten their wait limit below long driver ceilings while preserving driver protocol safety.
- `FRQ.04` enforces the problem boundary by keeping external orchestrators free of ad-hoc overrides.
- `NRQ.01` and `NRQ.02` preserve existing layer boundaries, avoid unnecessary storage migrations, and keep verification fast.

## Critical Scenarios

- **SCN.01 (Delegated role with `max_wait_seconds < 1800`):** `agents.coder` defines `max_wait_seconds: 300` and delegation rights, while `agents.analyst` omits `max_wait_seconds`. A running `coder` session calls `tools/list` and sees `timeout_seconds` with `default: 300, maximum: 300`; calling `subagent_wait` with `timeout_seconds: 301` fails with an invalid-argument error citing `300`; calling `subagent_wait` with `timeout_seconds: 240` or omitting `timeout_seconds` succeeds (`240s` or `300s`). Simultaneously, an `analyst` session sees `default: 1800` with no `maximum` and can wait beyond `300s`.
- **SCN.02 (Delegated role with `max_wait_seconds > 1800`):** `agents.coder` defines `max_wait_seconds: 2400`. `tools/list` advertises `default: 1800, maximum: 2400`; omitting `timeout_seconds` uses `1800s`; `timeout_seconds: 2400` succeeds; `timeout_seconds: 2401` is rejected.
- **SCN.03 (Live reload updates an active delegated session):** While a `coder` session is active, configuration updates `agents.coder.max_wait_seconds` from `300` to `120` and reloads via `POST /api/v1/reload`. Subsequent `tools/list` advertises `default: 120, maximum: 120` and `subagent_wait` rejects `timeout_seconds: 150`. Removing only `max_wait_seconds` and reloading restores `default: 1800` with no `maximum` in discovery and execution. Deleting the role instead hides `subagent_wait` from discovery and lifts the ceiling for authorized direct waits on owned children.
- **SCN.04 (Managed orchestrator tightens a driver ceiling):** `orchestrator.managed.coding` on Codex (`3540s` host limit) defines `max_wait_seconds: 240`. Both a newly opened chat and the same chat resumed after restart advertise `default: 240, maximum: 240`, default omitted waits to `240s` (recorded in `managed_calls.timeout_ns`), and reject `timeout_seconds: 241`.
- **SCN.05 (Managed orchestrator cannot raise a driver ceiling):** `orchestrator.managed.design` on Antigravity ACP (`150s` host limit) defines `max_wait_seconds: 300`. Effective wait policy stays capped at `150s` (`default: 150, maximum: 150`) and rejects `timeout_seconds: 200`.
- **SCN.06 (Managed orchestrator on an unbounded driver):** `orchestrator.managed.alternate` on generic ACP (no driver host limit) defines `max_wait_seconds: 300`. `tools/list` advertises `default: 300, maximum: 300` and `subagent_wait` rejects `timeout_seconds: 301`.
- **SCN.07 (Invalid `max_wait_seconds` values rejected):** Configuring `max_wait_seconds` as `0`, `-10`, `1.5`, `"300"`, `null`, or an overflowing integer under `agents.<name>` or `orchestrator.managed.<name>` fails daemon startup and causes `POST /api/v1/reload` to reject the candidate config while leaving the active snapshot intact.
- **SCN.08 (External orchestrator remains unaffected):** An external MCP client connecting through `subfleet mcp` sees `default: 1800`, no `maximum`, and accepts `timeout_seconds: 3600` even when roles and managed profiles specify `max_wait_seconds`.
- **NRQ.01, NRQ.02:** No runtime scenario beyond `SCN.01`-`SCN.08`; verified via static linting (`task lint`), deserialization tests for legacy managed settings JSON without `MaxWaitSeconds`, and `task check` wall-time comparison.

## Open Questions

No open questions.

## Technical Supplement

None. Technical design and layer contracts live in [solution.md](solution.md).

## References

- [problem.md](problem.md) - Problem statement and observed failure modes
- [terms.md](terms.md) - Feature-specific glossary
- [solution.md](solution.md) - Technical solution
- [docs/specs/features/workbench-headers-and-wait-handling/prd.md](../workbench-headers-and-wait-handling/prd.md) - Baseline host-aware `subagent_wait` policy (`FRQ.06`)
- [docs/mcp-contract.md](../../../mcp-contract.md) - Agent-facing MCP tool and error contract
- [docs/examples/config.full.yaml](../../../examples/config.full.yaml) - Full YAML configuration reference
