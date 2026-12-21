# Technical Solution: Per-Agent Maximum Wait Timeout for `subagent_wait`

## Problem Statement

See [problem.md](problem.md) and [prd.md](prd.md).

Subfleet needs optional per-caller `max_wait_seconds` configuration so calling agents backed by models with short prompt cache TTLs advertise and enforce their own maximum `subagent_wait` window:

- Configurable on both delegated roles (`agents.<name>`) and managed Workbench launch profiles (`orchestrator.managed.<name>`).
- Resolved dynamically from the active configuration snapshot for delegated roles so live reloads apply immediately.
- Frozen with managed chat launch settings and combined with any driver-declared `ManagedWaitLimit` via `min(driver_limit, configured_limit)` so configuration can only tighten technical driver ceilings.
- External (unmanaged) orchestrators remain completely unchanged, and no SQLite schema migration is introduced.

## Proposed Solution

Reuse the existing domain `delegation.WaitPolicy`, MCP `tools/list` schema projection (`projectWaitSchema`), and server-side `WaitTimeoutError` handling by adding a pure ceiling-narrowing operation to `WaitPolicy`, an optional `MaxWaitSeconds mo.Option[int]` field to `domain/config.Agent` and `domain/config.ManagedOrchestrator`, dynamic role wait-policy lookup in `usecase/catalog`, and driver-plus-config combination in `usecase/execution`. This requires zero new cross-package imports across layers and zero database migrations.

### 1. Domain Wait Policy (`internal/domain/delegation/wait.go`)

Extend `WaitPolicy` with a single pure narrowing method so every layer shares one ceiling-combination rule:

```go
// Tighten applies an additional positive ceiling, keeping the stricter bound when both are present.
func (p WaitPolicy) Tighten(limit mo.Option[time.Duration]) WaitPolicy {
	candidate, ok := limit.Get()
	if !ok || candidate <= 0 {
		return p
	}
	if current, bounded := p.max.Get(); bounded {
		return WaitPolicy{max: mo.Some(min(current, candidate))}
	}
	return WaitPolicy{max: mo.Some(candidate)}
}
```

- `Default()`, `Max()`, `Resolve()`, and `WaitTimeoutError` stay unchanged: `Default()` automatically returns `min(1800s, effectiveMax)`, and `Resolve()` rejects any explicit value `<= 0` or `> effectiveMax` with `WaitTimeoutError{Policy: p}`.

### 2. Domain Configuration Model (`internal/domain/config/config.go`)

Add `MaxWaitSeconds mo.Option[int]` to both `Agent` and `ManagedOrchestrator`:

```go
// ManagedOrchestrator (existing fields unchanged)
// MaxWaitSeconds optionally caps subagent_wait duration in seconds for chats launched from this profile.
MaxWaitSeconds mo.Option[int]

// Agent (existing fields unchanged)
// MaxWaitSeconds optionally caps subagent_wait duration in seconds for delegated sessions of this role.
MaxWaitSeconds mo.Option[int]
```

**Design decision (integer seconds with `mo.Option[int]` instead of `time.Duration` or `int`):**

- Matches the existing YAML integer-seconds convention (`idle_ttl_seconds`) and `mo.Option[int]` usage (`WebConfig.Port`).
- Avoids `time.Duration` serialization formatting nuances when `ManagedSettings` (containing `Choice config.ManagedOrchestrator`) is marshaled and unmarshaled with `encoding/json/v2` in `internal/repository/execution/chat.go`.
- Because `MaxWaitSeconds` is always strictly positive when present, `mo.Option[int]` distinguishes `Some(n)` from `None` cleanly under `encoding/json/v2`, and pre-existing `managed_conversations.settings` JSON blobs lacking `MaxWaitSeconds` deserialize as `mo.None[int]()`.

### 3. YAML Decoding and Validation (`internal/config/`)

Add a named constant `maxWaitSecondsKey = "max_wait_seconds"` and a shared helper inside `internal/config/` for decoding an optional positive integer duration in seconds:

- If `!f.Has(maxWaitSecondsKey)`, return `mo.None[int](), nil`.
- Read into an `int` via `f.Read(maxWaitSecondsKey, &seconds)` (which uses `fields.Fields` strict `!!int` validation, rejecting floats, strings, booleans, and `null`).
- Reject `seconds <= 0` or `int64(seconds) > math.MaxInt64/int64(time.Second)` (preventing `time.Duration(seconds) * time.Second` overflow).
- Return `mo.Some(seconds), nil`.

Wire this helper into:

1. `readLaunch` (`internal/config/catalog.go`) for `agents.<name>`: accepted on every role regardless of whether the role currently grants nested `agents` permissions.
2. `readManagedChoice` (`internal/config/managed.go`) for `orchestrator.managed.<name>`: decoded before `f.CheckEmpty()`.

Unchanged boundary behavior:

- `internal/config/orchestrator_agent.go` already skips `orchestrator.managed` (`TakeNode`), so `subfleet setup` and `subfleet uninstall` remain unaffected.
- Placing `max_wait_seconds` directly under `orchestrator:` (outside `orchestrator.managed.<name>`) continues to be rejected as an unknown key by `top.CheckEmpty()`.

### 4. Delegated Role Policy Flow (`usecase/catalog` -> `usecase/mcp` -> `controller/mcp`)

```text
Delegated caller (X-Subfleet-Session-Id)
  |
  +--> tools/list
  |      controller/mcp.listTools
  |        -> usecase/mcp.ToolAccess(ctx, sessionID)
  |             -> orchestrators.IdentifyForDiscovery -> actor (Agent: "coder", SessionID: Some)
  |             -> catalog.ToolAccess(actor) -> {Subagents, Workflows, Init, WaitPolicy} (single snapshot)
  |        -> effective := principal.WaitPolicy.Tighten(access.WaitPolicy.Max())
  |        -> projectWaitSchema(list.Tools, effective)
  |
  +--> tools/call subagent_wait
         controller/mcp.wait
           -> usecase/mcp.WaitSubagents(ctx, creds, req, onProgress)
                -> verifyOwner(ctx, creds) -> actor (Agent: "coder", SessionID: Some)
                -> effective := creds.WaitPolicy.Tighten(catalog.WaitPolicy(actor).Max())
                -> timeout, err := effective.Resolve(req.Timeout)
```

Concrete changes across layers:

1. **`internal/usecase/catalog/service.go` and `discovery.go`**:
   - Add pure helper `waitPolicyFrom(cfg *config.Config, actor delegation.Identity) delegation.WaitPolicy`:
     - If `actor.SessionID.IsNone()`, return `delegation.WaitPolicy{}` (external and managed orchestrators never read role limits from `cfg.Agents`).
     - Look up `role, ok := cfg.Agents[actor.Agent]`; if `!ok`, return `delegation.WaitPolicy{}`.
     - If `secs, configured := role.MaxWaitSeconds.Get(); configured`, return `delegation.NewWaitPolicy(mo.Some(time.Duration(secs) * time.Second))`.
     - Otherwise return `delegation.WaitPolicy{}`.
   - Update `Service.ToolAccess(actor)` to read `cfg := s.active.Load().cfg` once and populate `WaitPolicy: waitPolicyFrom(cfg, actor)` alongside `Subagents`, `Workflows`, and `Init` so permissions and wait policy come from the exact same atomic configuration snapshot.
   - Update `Service.InitCatalog(ctx, actor)` (`discovery.go`) to populate `Access.WaitPolicy: waitPolicyFrom(snap.cfg, actor)`.
   - Add `Service.WaitPolicy(actor delegation.Identity) delegation.WaitPolicy` delegating to `waitPolicyFrom(s.active.Load().cfg, actor)`.
2. **`internal/usecase/mcp/interfaces.go`, `discovery.go`, and `delegation.go`**:
   - Add `WaitPolicy delegation.WaitPolicy` to `mcpuc.ToolAccess`.
   - Add `WaitPolicy(actor delegation.Identity) delegation.WaitPolicy` to the consumer-owned `mcpuc.Catalog` interface and regenerate `internal/usecase/mcp/interfaces_mock_test.go`.
   - `discovery.go` (`ToolAccess`) already converts `mcpuc.ToolAccess` to `mcpcontroller.ToolAccess`, so `WaitPolicy` passes through with no extra mapping glue.
   - In `delegation.go` (`WaitSubagents`), replace `creds.WaitPolicy.Resolve(req.Timeout)` with:
     ```go
     policy := creds.WaitPolicy.Tighten(s.catalog.WaitPolicy(actor).Max())
     timeout, err := policy.Resolve(req.Timeout)
     ```
3. **`internal/controller/mcp/interfaces.go` and `prompts.go`**:
   - Add `WaitPolicy delegation.WaitPolicy` to `mcpcontroller.ToolAccess` and regenerate `internal/controller/mcp/interfaces_mock_test.go`.
   - In `prompts.go` (`listTools`), replace `projectWaitSchema(list.Tools, principal.WaitPolicy)` with:
     ```go
     effectiveWait := principal.WaitPolicy.Tighten(access.WaitPolicy.Max())
     projectWaitSchema(list.Tools, effectiveWait)
     ```
   - `advertiseWaitPolicy` (`internal/controller/mcp/turns.go`) and `toolErrorMessage` (`internal/controller/mcp/presentation.go`) require no changes: they already render `default`, `maximum`, description, and `WaitTimeoutError` advice directly from `delegation.WaitPolicy`.
4. **Live reload behavior**:
   - On `POST /api/v1/reload`, `internal/app/service.go` already publishes the validated snapshot to `catalog.Service` and calls `mcpController.RefreshTools()`, which triggers `notifications/tools/list_changed` on connected 2025 MCP sessions.
   - Subsequent `tools/list` and `subagent_wait` calls from active delegated sessions immediately read the updated snapshot. If a role's `max_wait_seconds` is removed (or the role itself is removed while an old session still lives), `waitPolicyFrom` returns unbounded `WaitPolicy{}`.

### 5. Managed Orchestrator Policy Flow (`internal/usecase/execution/chat_handle.go`)

`catalog.Service.ManagedLaunch` already snapshots `p.cfg.ManagedOrchestrators[name]` into `ManagedSettings.Choice`, and `repository/execution/chat.go` persists `ManagedSettings` as JSON in `managed_conversations.settings`.

In `chatActor.openAttempt` (`internal/usecase/execution/chat_handle.go`), combine the optional driver host ceiling and the chat's frozen `Choice.MaxWaitSeconds` before calling `a.proof.SetWaitLimit`:

```go
var driverLimit mo.Option[time.Duration]
if limited, ok := d.(WaitLimitedDriver); ok {
	driverLimit = limited.ManagedWaitLimit(prepared)
}
configuredLimit := mo.None[time.Duration]()
if seconds, ok := r.Settings.Choice.MaxWaitSeconds.Get(); ok {
	configuredLimit = mo.Some(time.Duration(seconds) * time.Second)
}
effectiveMax := delegation.NewWaitPolicy(driverLimit).Tighten(configuredLimit).Max()
if a.proof.SetWaitLimit != nil {
	a.proof.SetWaitLimit(effectiveMax)
}
```

Consequences:

- `openAttempt` executes for fresh opens, provisional-session retries, idle evictions, and daemon-restart resumptions, so `effectiveMax` is always restored consistently.
- When `driverLimit` is `150s` (Antigravity ACP) and `configuredLimit` is `300s`, `effectiveMax` stays `150s`.
- When `driverLimit` is `3540s` (Codex or Pi) and `configuredLimit` is `240s`, `effectiveMax` becomes `240s` (`default: 240, maximum: 240`).
- When `driverLimit` is `None` (generic ACP) and `configuredLimit` is `300s`, `effectiveMax` becomes `300s`.
- `usecase/orchestrator/binding.go` and `usecase/mcp/managed.go` require no changes: `SetWaitLimit` already feeds `VerifiedBinding.MaxWait -> ManagedPrincipal.WaitPolicy`.
- `listTools` and `WaitSubagents` tighten `principal.WaitPolicy` with `access.WaitPolicy` (which is unbounded for `actor.SessionID.IsNone()`), preserving `effectiveMax` identically across discovery and execution.

### 6. Layer Boundaries and Dependency Verification

Verified via `go list`: every affected package (`internal/domain/config`, `internal/domain/delegation`, `internal/config`, `internal/usecase/catalog`, `internal/usecase/execution`, `internal/usecase/mcp`, `internal/controller/mcp`) already imports every package needed by this change. Zero new cross-package imports are added, no interfaces move away from their consumers, and no import cycles can occur.

### 7. Documentation and Verification Plan

- **Documentation updates**:
  - [docs/examples/config.full.yaml](../../../examples/config.full.yaml): document optional `max_wait_seconds` under `orchestrator.managed.<name>` and `agents.<name>`.
  - [docs/mcp-contract.md](../../../mcp-contract.md): update `subagent_wait.timeout_seconds` wording from "host maximum" to "caller maximum (host or configured)".
  - [docs/operation.md](../../../operation.md): document `max_wait_seconds`, reload semantics (live for `agents.*`, pinned at chat creation for `orchestrator.managed.*`), and driver-ceiling interaction.
- **Unit tests (`!integration`)**:
  - `internal/domain/delegation/wait_test.go`: `Tighten` combinations (unbounded, single-bounded, tighter, looser, non-positive).
  - `internal/config/service_test.go` and `catalog_test.go`: valid and invalid `max_wait_seconds` (zero, negative, float, string, `null`, duration overflow) under both `agents.<name>` and `orchestrator.managed.<name>`, plus confirmation that `LoadOrchestratorAgent` ignores `orchestrator.managed.<name>.max_wait_seconds`.
  - `internal/usecase/catalog/service_test.go` and `reload_test.go`: `ToolAccess` and `WaitPolicy` for delegated roles (configured, omitted, modified/removed across reload) and non-delegated orchestrator identity.
  - `internal/usecase/mcp/delegation_test.go` and `discovery_test.go`: `WaitSubagents` combining `creds.WaitPolicy` with `catalog.WaitPolicy(actor)` and rejecting out-of-range timeouts.
- **Package integration tests (`integration`)**:
  - `internal/controller/mcp/wait_integration_test.go` and `tools_list_integration_test.go`: delegated caller `tools/list` schema (`default`, `maximum`, description) and `subagent_wait` enforcement vs unbounded external caller.
  - `internal/app/workbench_integration_test.go`: managed chat combining driver `ManagedWaitLimit` (`150s`, `3540s`, `None`) with `orchestrator.managed.<name>.max_wait_seconds`, plus backward compatibility for legacy persisted `settings` JSON lacking `MaxWaitSeconds`.
- **End-to-end tests (`tests/`)**:
  - Add an `itestkit` case under `tests/cases/mcp/` (or extend `tests/cases/mcp/nested.jsonc`) exercising a delegated role with `max_wait_seconds` end to end through `tools/list`, rejected and defaulted `subagent_wait`, live `POST /api/v1/reload` changing and removing `max_wait_seconds`, and an unaffected sibling role and external orchestrator.
  - Extend managed Workbench integration coverage (for example `cmd/subfleet/managed_codex_integration_test.go`) to verify a managed profile tightening a driver ceiling across open and resume.
- **Quality gates**: run `task fmt`, `task fix_dry_run`, `task lint`, and `task check` (confirming wall time stays within 10% of the pre-change baseline).

## Performance and Resource Considerations

No material runtime overhead: delegated `tools/list` and `subagent_wait` already perform an atomic snapshot read on `catalog.Service`, and adding one map lookup plus integer-to-duration conversion is constant-time and allocation-free.

From an LLM billing standpoint, shorter wait caps cause calling agents to wake more frequently during long child runs (adding one compact tool-result/tool-call turn per wait window), intentionally trading a small incremental cache-read turn against avoiding full-context uncached prompt re-ingestion.

## Rollout and Data Migration

No SQLite DDL migration or staged rollout is required:

- Existing `managed_conversations.settings` JSON payloads without `MaxWaitSeconds` deserialize cleanly to `mo.None[int]()` under `encoding/json/v2`.
- Existing delegated session records are untouched because delegated role limits are resolved dynamically from the active configuration snapshot.
- Rollback requires no data cleanup: removing `max_wait_seconds` from `config.yaml` and reloading restores previous wait limits immediately for delegated roles and newly created managed chats.

## Security Considerations

No material impact on authentication or trust boundaries:

- `max_wait_seconds` is operator-authored in `config.yaml` and bound strictly to the server-verified delegated session identity (`X-Subfleet-Session-Id`) or server-persisted managed chat settings (`ManagedRecord`), never controllable via untrusted MCP arguments.
- Managed profile configuration can only tighten (`Tighten`) a driver's technical `ManagedWaitLimit`, preventing misconfiguration from pushing managed bridge waits beyond protocol deadlines.

## Overengineering and Overspecification Considerations

- **Minimal change set**: Reuses `delegation.WaitPolicy`, `projectWaitSchema`, `WaitTimeoutError`, `ManagedSettings` JSON persistence, and `SetWaitLimit` with no new database columns, no new MCP headers or bridge flags, no separate `default_wait_seconds` knob, and no dynamic mid-session model-switch recalculation.
- **Deliberately left to the implementer**: Exact config validation error wording (consistent with existing `idle_ttl_seconds` errors), internal helper naming inside `internal/config/`, and whether new tests are added to existing test files or placed in dedicated sibling test files.

## Open Questions

No open questions.

## References

- [problem.md](problem.md) - Problem statement
- [terms.md](terms.md) - Feature glossary
- [prd.md](prd.md) - Feature requirements and critical scenarios
- [docs/specs/features/workbench-headers-and-wait-handling/solution.md](../workbench-headers-and-wait-handling/solution.md) - Existing `WaitPolicy` and `ManagedWaitLimit` design
- [internal/domain/delegation/wait.go](../../../../internal/domain/delegation/wait.go) - Domain `WaitPolicy`
- [internal/domain/config/config.go](../../../../internal/domain/config/config.go) - `Agent` and `ManagedOrchestrator` domain config types
- [internal/config/catalog.go](../../../../internal/config/catalog.go) - Delegated agent YAML decoding
- [internal/config/managed.go](../../../../internal/config/managed.go) - Managed orchestrator YAML decoding
- [internal/usecase/catalog/service.go](../../../../internal/usecase/catalog/service.go) - Active config snapshot and `ToolAccess`
- [internal/usecase/execution/chat_handle.go](../../../../internal/usecase/execution/chat_handle.go) - Managed chat handle open and `SetWaitLimit`
- [internal/usecase/mcp/delegation.go](../../../../internal/usecase/mcp/delegation.go) - `WaitSubagents` validation and execution
- [internal/controller/mcp/prompts.go](../../../../internal/controller/mcp/prompts.go) - `listTools` and `projectWaitSchema`
- [internal/controller/mcp/turns.go](../../../../internal/controller/mcp/turns.go) - `advertiseWaitPolicy` schema projection
