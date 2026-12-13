# Subfleet roadmap

Implemented: [portable MCP workflows](specs/features/workflows/delivery-plan.md). Named agents can delegate tasks and run workflows manually or by assignment. Operators can follow active and recently closed runs in the Operator API and `sfw`, including when the catalog is disabled.

Planned after MCP workflows: **Review and refactor `internal/usecase/session` by responsibility.** Identify which responsibilities can change independently of session execution, especially agent authentication, orchestrator management, status queries, and driver contracts. Separate those responsibilities while keeping one owner of session state transitions. Preserve public behavior and avoid adding layers solely to reduce package size.
