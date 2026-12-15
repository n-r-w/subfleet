# Problem Statement

## Key definitions and abbreviations
- **Over-consolidation**: Grouping multiple responsibilities that change for independent reasons into one package, causing unrelated callers and features to couple to the same namespace and dependencies.
- **Over-fragmentation**: Splitting closely coupled logic that always changes together into separate single-caller subpackages without an independent reuse or version-routing boundary.
- **Version-routing boundary**: Package separation used by drivers (`codex`, `pi`, `tmux/antigravity`) to route version-specific algorithms through a compatibility table, distinct from ordinary single-caller helpers.
- **LOC**: Lines of non-test Go source code (`*_test.go` excluded).

## Context
Following the responsibility-based refactoring of `internal/usecase/session` (`RM03`), a repository-wide structural audit was conducted across the remaining packages (`internal/domain`, `internal/repository`, `internal/usecase`, `internal/controller`, `internal/driver`, `internal/config`, `internal/infra`, `internal/utils`) to determine whether similar boundary mismatches exist elsewhere in the codebase, covering both over-consolidation and over-fragmentation.

While `internal/domain`, core persistence repositories (`internal/repository/session`, `internal/repository/workflow`), `internal/usecase/*`, `internal/controller/{mcp,http,bridge}`, `internal/infra/logging`, and `internal/utils/jsonopts` are largely well-proportioned, concrete boundary mismatches were found across controllers, configuration loading, shared driver utilities, shared DTO placement, supporting repository packages, and `internal/driver/acp/antigravity/*`.

## Observed Problem
- `PRM.01`: Oversized, multi-responsibility packages in `internal/controller` (`watch` and `client`/`client/antigravity`) mix independent subsystems in flat namespaces, increasing cognitive load and cross-subsystem coupling during UI, transport, setup, and hook changes.
  - `PRB.01`: In `internal/controller/watch` (22 files, 4,748 LOC), modifying terminal styling/Markdown rendering, HTTP/SSE transport, history aggregation, or BubbleTea UI layout requires navigating one shared package where transport already returns `tea.Msg` and state models embed rendering types (`tone`, `historyRow`). Examples: `internal/controller/watch/subscription.go:90-120`, `internal/controller/watch/history.go:53,65`, `internal/controller/watch/subagent_render.go` (551 LOC).
  - `PRB.02`: In `internal/controller/client` (858 LOC) and `internal/controller/client/antigravity` (1,226 LOC), one-time installation (`setup.go`, `setup_agent.go`) is coupled with latency-sensitive runtime hooks (`hook.go`, `checkpoint.go`), local `flock` state persistence (`state.go`), daemon HTTP calls (`daemon.go`), and prompt formatting (`format.go`), amplifying churn when modifying hooks or adding a second client adapter.
- `PRM.02`: Shared configuration and driver utility packages (`internal/config` and `internal/driver/common`) act as catch-all dependencies for unrelated callers, pulling CLI/setup/profile-specific concerns into generic layers.
  - `PRB.03`: `internal/config` (9 files, 1,386 LOC, 10 importers) bundles daemon YAML loading, reusable driver `Fields` decoding, `setup`-only Markdown file reading (`orchestrator_agent.go`), `watch`-only theme preferences (`watch.go`), and the `SessionIDEnv` constant, forcing `internal/driver/common` to import all of `internal/config` for one environment variable name and 7 driver packages to pull in CLI config code for `Fields`.
  - `PRB.04`: `internal/driver/common` (12 files, 1,794 LOC, 18 importers) mixes subprocess/process-tree reaping (980 LOC), CLI probing/SemVer compatibility (337 LOC), managed-agent definitions used by only 2 of 4 drivers (277 LOC), unused exports (`NewDiagnosticTail`, `StderrText`), and Antigravity-only `log_tail.go` (60 LOC).
- `PRM.03`: Shared value types and supporting repository helpers are placed in packages owned by specific consumers or layers, creating unnecessary inward or inverted dependencies.
  - `PRB.05`: `internal/usecase/operator` is imported by 7 driver/profile packages solely for `SavedLaunch`/`LaunchSelection` (`internal/usecase/operator/interfaces.go:72-84`) and by `internal/repository/sqlite/visibility.go` solely for `operator.Scope`.
  - `PRB.06`: `internal/repository/sqlite/visibility.go` (94 LOC) embeds domain-table SQL (`orchestrators`, `sessions`, `workflow_runs`) inside generic SQLite plumbing, and `internal/repository/projectdir` (142 LOC) lives under `repository/` despite being an OS/Git infrastructure adapter that imports 5 upper-layer packages (including `internal/controller/watch`) for interface assertions.
  - `PRB.07`: `internal/usecase/hook` (an HTTP-only use case) imports `internal/controller/mcp` because `catalog`, `orchestrator`, and `workflow` expose `controller/mcp`-owned structs across inter-usecase boundaries.
- `PRM.04`: Non-version-routed single-caller subpackages in `internal/driver/acp/antigravity/*` incur cross-package export and navigation overhead without an independent reuse or version-routing boundary.
  - `PRB.08`: Five subpackages under `internal/driver/acp/antigravity/` (`agents` 74 LOC, `permissions` 96 LOC, `launch` 131 LOC, `tools` 201 LOC, `outcome` 446 LOC; 948 LOC total) each have exactly one production caller (`internal/driver/acp/antigravity`), while `acp/antigravity/profile.go:37-60` uses `common.Compatibility[struct{}]` with zero version-routed operations.

## Affected Audience
- Subfleet maintainers evolving TUI views (`subfleet watch`), client setup/hooks (`subfleet setup`, `subfleet hook`), configuration schemas, driver profiles, and storage adapters.

## Evidence
Repository-wide structural audit (excluding `*_test.go` and the completed `RM03` refactoring):

### Layer-by-Layer Overview
| Layer | Packages / LOC | Assessment |
|---|---:|---|
| `internal/domain` | 5 pkgs / 792 LOC | Clean overall; only mild over-fragmentation in `domain/catalog` (1 file, 10 LOC; all 9 importers already import `domain/config`). Note: `domain/session/history.go` carries tmux-specific `AttachHint`/`PaneScreen` matching `api/operator/main.tsp`. |
| `internal/repository` | 4 pkgs / 2,138 LOC | `repository/session` (1,155 LOC) and `repository/workflow` (601 LOC) are clean; `repository/sqlite/visibility.go` (94 LOC) and `repository/projectdir` (142 LOC) have layer/ownership mismatches. |
| `internal/usecase` | 8 pkgs / 5,725 LOC | Well-partitioned with zero over-fragmentation; friction limited to shared DTO placement (`operator.SavedLaunch`/`LaunchSelection`, `hook -> controller/mcp`) and mild mixing in `usecase/workflow` (555 LOC). |
| `internal/controller` | 6 pkgs / 11,191 LOC | Two major over-consolidation hotspots: `watch` (4,748 LOC) and `client` + `client/antigravity` (2,084 LOC). `mcp` (2,072), `http` (1,312), and `bridge` (975) are cohesive (minor constant-only import `bridge -> mcp`). |
| `internal/driver` | 33 pkgs / 16,250 LOC | `codex/*`, `pi/*`, and 7 of 8 `tmux/antigravity/*` subpackages follow intentional version routing. Genuine issues: `acp/antigravity/*` over-fragmentation (5 single-caller subpackages, 0 version-routed) and `driver/common` over-consolidation (1,794 LOC, 5 concerns). Also 8 leaf protocol subpackages (`acp/submission`, `codex/*`, `pi/*`) import `usecase/session` directly, unlike `tmux/antigravity/*`. |
| `internal/config`, `infra`, `utils` | 3 pkgs / 1,504 LOC | `infra/logging` (95 LOC) and `utils/jsonopts` (23 LOC) are clean; `internal/config` (1,386 LOC, 10 importers) is over-consolidated. |

### Ranked Findings Summary
- **HIGH:**
  1. `internal/controller/watch` (4,748 LOC, 22 files; `subagent_render.go` 551 LOC) — over-consolidation of HTTP/SSE transport, pure rendering/theming, history aggregation, and BubbleTea TUI.
  2. `internal/controller/client` & `internal/controller/client/antigravity` (2,084 LOC, 9 files) — over-consolidation of setup, runtime hooks, `flock` state storage, daemon HTTP client, and prompt formatting; Antigravity agent frontmatter rendering is also duplicated across `controller/client/antigravity/setup_agent.go`, `driver/acp/antigravity/agents/definition.go`, and `driver/tmux/antigravity/agents/managed_definition.go`.
- **MEDIUM:**
  3. `internal/config` (1,386 LOC, 10 importers) — over-consolidation of daemon YAML loading, driver `Fields`, CLI `setup`/`watch` logic, and `SessionIDEnv`.
  4. `internal/driver/acp/antigravity/*` (5 subpackages, 948 LOC) — over-fragmentation of non-version-routed single-caller helpers.
  5. `internal/driver/common` (1,794 LOC, 18 importers) — over-consolidation of 5 concerns, including Antigravity-only `log_tail.go` and 2 unused production exports (`NewDiagnosticTail`, `StderrText`).
  6. Shared DTO placement — 7 driver/profile packages import `usecase/operator` for `SavedLaunch`/`LaunchSelection`; `usecase/hook` imports `controller/mcp` for shared DTOs; 8 leaf driver subpackages import `usecase/session`.
  7. `internal/repository/sqlite` & `internal/repository/projectdir` — domain SQL + `usecase/operator` import inside `sqlite/visibility.go`; OS/Git infra adapter placed in `repository/projectdir`.
- **LOW (minor, generally leave alone unless touching nearby code):**
  8. `internal/driver/tmux` root (16 files, 2,296 LOC, all files <= 293 LOC) — mild over-consolidation.
  9. `internal/usecase/workflow` (6 files, 555 LOC) — mild mixing of run lifecycle, MCP prompt wording (`read.go:98`), and 20-entry diagnostic ring buffer.
  10. `internal/domain/catalog` (1 file, 10 LOC) — mild over-fragmentation.
  11. `internal/driver/tmux/antigravity/transcript` (1 file, 251 LOC, 1 importer) — non-version-routed helper subpackage of `observation`.
  12. `internal/controller/bridge` -> `internal/controller/mcp` — imports full MCP controller solely for 7 string constants.

## Impact
- **HIGH** maintainability and change-amplification impact in `internal/controller/watch` and `internal/controller/client*` as TUI features or additional client adapters are added.
- **MEDIUM** coupling and dependency-direction friction in `internal/config`, `internal/driver/acp/antigravity/*`, `internal/driver/common`, shared DTO placement (`usecase/operator`, `usecase/hook`), and `internal/repository/{sqlite,projectdir}`.
- **LOW** impact for minor items (#8–#12); **NONE** for runtime correctness or data safety today.

## Current State
The system operates correctly and passes all tests and linter checks, but the packages listed in Evidence combine unrelated responsibilities or split single-caller logic inconsistently, creating avoidable import coupling and maintenance friction.

## Desired State
Package boundaries across controllers, configuration, drivers, shared DTOs, and infrastructure adapters align with independent reasons to change: unrelated concerns do not share flat namespaces or catch-all utility packages, single-caller helpers are not artificially split without a version-routing or reuse boundary, and clean layers (`domain`, core `repository`, `usecase`) remain free of unnecessary extra layers.

## Problem Boundary
- **Included**: Structural package boundaries, ownership of shared value types, and layer placement across `internal/controller/{watch,client*}`, `internal/config`, `internal/driver/{common,acp/antigravity/*}`, `internal/repository/{sqlite,projectdir}`, and cross-layer DTO imports (`usecase/operator`, `usecase/hook`).
- **Excluded**: Public MCP/HTTP/CLI API contracts, SQLite schema changes, runtime behavior changes, `internal/usecase/session` (already addressed by `RM03`), and low-priority items (#8–#12) unless addressed opportunistically while modifying nearby code.

## Assumptions
- No external consumers depend on internal Go package paths under `internal/`.
- Test-only importers (`*_test.go`) were excluded from production consumer counts; symbols with zero external production callers may still be referenced by external tests.

## Open Questions
- `QST.01`: Will `internal/driver/acp/antigravity` need version-routed algorithms across Antigravity CLI versions in the near term?
  - Purpose: Determines whether `acp/antigravity/*` subpackages should be wired into `common.Compatibility[operations]` or folded back into `acp/antigravity`.
  - Risk if unanswered: Prematurely collapsing subpackages that soon need version routing, or keeping unnecessary indirection indefinitely.
- `QST.02`: Is onboarding a second client adapter (beyond Antigravity) planned soon for `subfleet setup` and `subfleet hook`?
  - Purpose: Determines the priority of splitting `internal/controller/client` and `internal/controller/client/antigravity` into setup vs runtime hook components.
  - Risk if unanswered: Either over-investing in client refactoring while Antigravity remains the only adapter, or incurring higher refactoring cost when a second client is added.
- `QST.03`: Should the prioritized items be tackled as one combined refactoring initiative or split into separate focused roadmap items (e.g., `watch`, `client`, `config`/`driver`/`repository` cleanup)?
  - Purpose: Establishes delivery granularity and review scope before technical solution design.
  - Risk if unanswered: Oversized refactoring PRs touching unrelated subsystems simultaneously.
