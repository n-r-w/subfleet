# Subfleet roadmap

In progress: [portable MCP workflows](specs/features/workflows/delivery-plan.md). Named agents, explicit delegation and initiator-based session monitoring work without a catalog. Catalog publication, prompt previews, durable manual runs, automatic assignment across all four backends and scoped workflow errors are implemented. Run monitoring is next.

Planned after MCP workflows: **Review and refactor `internal/usecase/session` by responsibility.** Identify which responsibilities can change independently of session execution, especially agent authentication, orchestrator management, status queries, and driver contracts. Separate those responsibilities while keeping one owner of session state transitions. Preserve public behavior and avoid adding layers solely to reduce package size.
