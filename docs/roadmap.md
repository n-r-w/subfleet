# Subfleet roadmap

Implemented: portable MCP workflows. Agents can start workflows manually or by assignment. Operators can follow active and recently closed runs, browse recent workflow errors and inspect session write failures in the Operator API and [`sfw`](operation.md#monitor-sessions-and-workflows), even when the catalog is disabled.

Implemented: [one MCP registration for external and delegated work](specs/features/workflows/prd.md). External clients share standalone runs. Each delegated CLI must forward its own session ID to the stdio bridge, including on resume. See [client setup](../README.md#connect-to-an-mcp-client).

Planned after MCP workflows: **Review and refactor `internal/usecase/session` by responsibility.** Identify which responsibilities can change independently of session execution, especially agent authentication, orchestrator management, status queries, and driver contracts. Separate those responsibilities while keeping one owner of session state transitions. Preserve public behavior and avoid adding layers solely to reduce package size.
