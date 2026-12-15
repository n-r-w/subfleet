# Subfleet roadmap

## RM01[implemented]: Portable MCP workflows
Agents can start workflows manually or by assignment. Operators can follow active and recently closed runs, browse recent workflow errors and inspect session write failures in the Operator API and [`sfw`](operation.md#monitor-sessions-and-workflows), even when the catalog is disabled.

## RM02[implemented]: External clients share standalone runs
[One MCP registration for external and delegated work](specs/features/workflows/prd.md). External clients share standalone runs. Each delegated CLI must forward its own session ID to the stdio bridge, including on resume. See [client setup](../README.md#connect-to-an-mcp-client).

## RM03[implemented]: Review and refactor `internal/usecase/session` by responsibility
Separated responsibilities that change independently of session execution into `internal/usecase/orchestrator` (agent authentication and orchestrator management) and `internal/usecase/status` (owner-scoped status and wait queries), leaving a narrowed `internal/usecase/session` as the single owner of session state transitions and consumer-owned driver contracts while preserving public behavior.

## RM04[implemented]: Address cross-layer package boundary mismatches (over-consolidation and over-fragmentation)
Resolved structural boundary issues from [problem.md](specs/features/package-boundaries-refactoring/problem.md) while preserving all public behavior: decomposed `internal/controller/watch` into `watch/{transport,history,theme,render}` plus narrowed `watch` (with `prefs.go` moved from `internal/config`); split `internal/controller/client*` into `internal/controller/setup*` and `internal/controller/hook*`; split `internal/config/{env,fields}` from daemon `internal/config`; decomposed `internal/driver/common` into `driver/{proc,compat,manageddef,common}` and consolidated `internal/driver/acp/antigravity/*` into `internal/driver/acp/antigravity`; extracted stateless Antigravity frontmatter encoding to `internal/infra/antigravity`, relocated `projectdir` to `internal/infra/projectdir` (removing `watch.ProjectDirResolver` so `internal/app` drops transitive TUI dependencies), extracted `internal/repository/visibility` from `internal/repository/sqlite`, moved `SavedLaunch`/`LaunchSelection` to `internal/domain/driver` and `Credentials` to `internal/domain/session`, and decoupled `internal/usecase/hook` from `internal/controller/mcp` via consumer-owned hook DTOs.

## RM05[implemented]: Codex CLI orchestrator integration and client-scoped orchestrator config
Added first-class Codex CLI orchestrator support (`subfleet setup codex` and `subfleet hook codex <event>`) and separated shared `orchestrator:` settings from strictly validated `orchestrator.clients.<client>` subsections (`antigravity`, `codex`). See [docs/specs/features/codex-orchestrator/](specs/features/codex-orchestrator/problem.md).

## RM06[planned]: Audit and separate responsibilities across `internal/controller/` subpackages
Audit all non-daemon subpackages under `internal/controller/` (`setup`, `hook`, `watch`, `bridge`) alongside inbound daemon transports (`http`, `mcp`) to separate CLI/business use-case orchestration and outbound infrastructure or host-client adapters (filesystem config/profile editors, `codex app-server --stdio` RPC, `flock`-backed hook state store, HTTP/SSE clients, TUI) from thin controllers without changing public behavior.
