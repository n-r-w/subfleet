# Delivery Plan: Controller Boundaries Refactoring (`RM06`)

Transition plan for separating `controller -> usecase -> infra/repository` boundaries across `internal/controller/` and relocating `internal/driver/` to `internal/infra/driver/` in 7 vertical-slice assignments.

## Key definitions and abbreviations
- **Vertical slice**: An end-to-end unit of work covering entry point, use case, outbound adapter/repository, and tests that leaves the repository compilable and passing checks.
- **Disjoint file guarantee**: Parallel assignments modify strictly non-overlapping sets of files so they merge cleanly without conflicts.

## Delivery Strategy
See [solution.md](solution.md#rollout-and-data-migration). Delivered as a single cohesive set of changes with zero behavior or schema changes.

## Main Changes
See [solution.md](solution.md#proposed-solution).

## Entities and Invariants
See [solution.md](solution.md#1-core-architectural-invariants).

## New Folders and Components
- `internal/config/watch`
- `internal/controller/watch/viewdata`
- `internal/usecase/{bridge,clienthook,setup,setup/antigravity,setup/codex,watch}`
- `internal/repository/hookstate`
- `internal/infra/{loopbackhttp,mcpwire,antigravity/config,antigravity/checkpoint,codex,codex/config,setup,setup/antigravity,setup/codex,hookclient,mcpbridge,operatorclient,driver}`

## Backward Compatibility
No backward compatibility shims for internal Go package paths; all external CLI, HTTP/SSE, MCP, TUI, and on-disk contracts are preserved unchanged.

## Order of Work

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart LR
  Base["Baseline: lint + check"] --> A1["1: infra/driver"]
  A1 --> A2["2: loopbackhttp, mcpwire, http/mcp/orchestrator/workflow"]
  A2 --> A3["3: bridge"]
  A2 --> A4["4: hook"]
  A3 --> M1["Merge 3+4"]
  A4 --> M1
  M1 --> A5["5: setup + client config"]
  M1 --> A6["6: watch + operatorclient + config/watch"]
  A5 --> M2["Merge 5+6"]
  A6 --> M2
  M2 --> A7["7: docs + full verification"]
```

### Delivery Boundaries
All 7 assignments ship together as one cohesive refactoring (`RM06`). Assignments 3 and 4 run in parallel on disjoint files (`bridge` vs `hook`), and Assignments 5 and 6 run in parallel on disjoint files (`setup` vs `watch`).

## Overengineering and Overspecification Considerations
No extra abstractions beyond the vertical slices defined in [solution.md](solution.md#overengineering-and-overspecification-considerations).

## Deliveries

### Unit `UNT.01`: Relocate `internal/driver/` to `internal/infra/driver/`
- **Goal**: Move all 33 driver packages to `internal/infra/driver/` with zero behavior changes.
- **Work**: Move packages, update `//go:generate` mockgen directives (`acp/interfaces.go`, `tmux/interfaces.go`) and regenerated mocks, update imports in `internal/infra/driver/**`, `internal/app/*`, `tests/*`, and `AGENTS.md`.
- **Verification**: `task generate`, `go test ./internal/infra/driver/... ./internal/app/...`, `task lint`.

### Unit `UNT.02`: Shared Outbound Primitives & Daemon Controllers
- **Goal**: Deduplicate loopback HTTP client creation, bridge wire constants, `initialize` composition, and workflow active-stage gating.
- **Work**: Create `internal/infra/loopbackhttp` and `internal/infra/mcpwire`; update `controller/{http,mcp}` and `internal/app/service.go`; add `ActiveStageProjection(full bool) StageProjection` (`FinalActive`) to `domain/workflow.Run`; move `initialize` composition from `controller/mcp/service.go` into `usecase/orchestrator` (`Catalog` interface).
- **Verification**: `task generate`, unit tests on affected packages, `task lint`.

### Unit `UNT.03`: `subfleet mcp` Bridge (`controller/bridge` -> `usecase/bridge` -> `infra/mcpbridge`)
- **Goal**: Separate stdio framing, session/recovery state machine, and HTTP/SSE upstream transport.
- **Work**: Create `internal/infra/mcpbridge` and `internal/usecase/bridge`; thin `internal/controller/bridge`; wire in `cmd/subfleet/mcp.go`; migrate unit and integration tests.
- **Verification**: `task generate`, unit + integration tests on `controller/bridge`, `usecase/bridge`, `infra/mcpbridge`, `task lint`.
- **Relation**: Depends on `UNT.02`; parallel with `UNT.04`.

### Unit `UNT.04`: `subfleet hook` (`controller/hook/*` -> `usecase/clienthook` -> `infra/hookclient`, `repository/hookstate`, `infra/antigravity/checkpoint`)
- **Goal**: Separate fail-open stdin/stdout JSON codecs, provider-neutral hook orchestration, daemon HTTP client, `flock` state store, and JSONL checkpoint reader.
- **Work**: Add leaf constants in `internal/infra/{antigravity,codex}`; create `infra/antigravity/checkpoint`, `infra/hookclient`, `repository/hookstate`, `usecase/clienthook`; thin `controller/hook/*`; wire in `cmd/subfleet/hook.go`.
- **Verification**: `task generate`, unit + integration tests on hook/clienthook/hookclient/hookstate/checkpoint packages, `task lint`.
- **Relation**: Depends on `UNT.02`; parallel with `UNT.03`.

### Unit `UNT.05`: `subfleet setup` & Host-Client Config Decoders (`controller/setup` -> `usecase/setup/*` -> `infra/setup/*`, `infra/{antigravity,codex}/config`)
- **Goal**: Separate setup CLI, setup orchestration, and filesystem/`codex app-server` RPC adapters, and remove `controller/*` imports from `internal/app/config.go`.
- **Work**: Move `DefaultOrchestratorAgentName` to `domain/config`; create `infra/{antigravity,codex}/config`, `infra/setup/*`, and `usecase/setup/*`; thin `controller/setup`; remove old `controller/setup/{antigravity,codex}`; update `internal/app/config.go` and `cmd/subfleet/setup.go`.
- **Verification**: `task generate`, unit + integration tests across `controller/setup`, `usecase/setup/...`, `infra/setup/...`, `infra/{antigravity,codex}/config`, `internal/app`, `cmd/subfleet`, `task lint`.
- **Relation**: Depends on `UNT.04`; parallel with `UNT.06`.

### Unit `UNT.06`: `subfleet watch` (`controller/watch` -> `usecase/watch` -> `infra/operatorclient`, `infra/projectdir/watch`, `config/watch`)
- **Goal**: Separate Bubble Tea TUI, watch view-data/rendering, history projection/polling/SSE orchestration, Operator HTTP/SSE client, and theme preferences.
- **Work**: Create `internal/config/watch`, `internal/controller/watch/viewdata`, `internal/usecase/watch`, `internal/infra/operatorclient`, and `internal/infra/projectdir/watch`; move `Clean`/`SingleLine` to `controller/watch/theme`; update `controller/watch/render`, `controller/watch`, and `cmd/subfleet/watch.go`; remove `controller/watch/{history,transport}`.
- **Verification**: `task generate`, unit + integration tests across `config/watch`, `controller/watch/...`, `usecase/watch`, `infra/operatorclient`, `infra/projectdir`, `cmd/subfleet`, `task lint`.
- **Relation**: Depends on `UNT.02`; parallel with `UNT.05`.

### Unit `UNT.07`: Documentation & Combined Verification
- **Goal**: Update project architecture and roadmap documentation and run the full verification suite.
- **Work**: Create `docs/specs/features/controller-boundaries-refactoring/{problem,solution,plan}.md`; update `docs/arch.md` and `docs/roadmap.md`; run `task fmt`, `task fix_dry_run`, `task lint`, and `task check`.
- **Verification**: Clean `task lint` (including `ifaceguard`) and passing `task check` with wall time within `<= 10%` of baseline.

## Test Strategy
Each vertical slice runs package unit and integration tests plus `task lint`. Combined verification runs `task fmt`, `task fix_dry_run`, `task lint`, and `task check` (unit + integration + `itestkit` e2e suite with `-race`).

## Project Definition of Done
- Zero `controller/*` imports in `internal/app`.
- Zero cross-controller imports and zero direct `infra`/`repository` I/O in `internal/controller/*`.
- Zero `infra/*`, `repository/*`, or serialization tags in `internal/usecase/*`.
- `internal/infra/driver/` canonical placement.
- `task lint` and `task check` pass on the combined working tree.

## Assumptions
No external assumptions beyond [problem.md](problem.md#assumptions).

## Open Questions
No open questions.

## References
- [problem.md](problem.md) - Problem statement.
- [solution.md](solution.md) - Target architecture and design decisions.
