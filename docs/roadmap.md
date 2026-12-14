# Subfleet roadmap

Implemented: portable MCP workflows. Agents can start workflows manually or by assignment. Operators can follow active and recently closed runs in the Operator API and `sfw`, including when the catalog is disabled.

In progress: [one MCP registration for external and delegated work](specs/features/workflows/prd.md). The same CLI can work at both levels without separate client configurations or session credentials in task text.

Planned after MCP workflows: **Review and refactor `internal/usecase/session` by responsibility.** Identify which responsibilities can change independently of session execution, especially agent authentication, orchestrator management, status queries, and driver contracts. Separate those responsibilities while keeping one owner of session state transitions. Preserve public behavior and avoid adding layers solely to reduce package size.
