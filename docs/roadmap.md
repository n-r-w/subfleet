# Subfleet roadmap

## RM01[implemented]: Portable MCP workflows
Agents can start workflows manually or by assignment. Operators can follow active and recently closed runs, browse recent workflow errors and inspect session write failures in the Operator API and [`sfw`](operation.md#monitor-sessions-and-workflows), even when the catalog is disabled.

## RM02[implemented]: External clients share standalone runs
[One MCP registration for external and delegated work](specs/features/workflows/prd.md). External clients share standalone runs. Each delegated CLI must forward its own session ID to the stdio bridge, including on resume. See [client setup](../README.md#connect-to-an-mcp-client).

## RM03[implemented]: Review and refactor `internal/usecase/session` by responsibility
Separated responsibilities that change independently of session execution into `internal/usecase/orchestrator` (agent authentication and orchestrator management) and `internal/usecase/status` (owner-scoped status and wait queries), leaving a narrowed `internal/usecase/session` as the single owner of session state transitions and consumer-owned driver contracts while preserving public behavior.
