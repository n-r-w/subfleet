# Project Rules

## Goal

`subfleet` is a local MCP daemon for managing heterogeneous CLI coding subagents. Describe and test Subfleet as a standalone product.

## Antigravity Authentication

Only Antigravity itself may use its authentication token during a standard `agy` or `agy acp` launch. Never access or handle the token or its file separately, even for testing or diagnostics (for example, reading, copying, mounting, or passing either one to another process).

## Universal Principles

- Write all documentation and code comments in English.
- Subfleet is a personal local tool for a single developer; avoid multi-tenant abstractions or defensive complexity designed for untrusted public users.
- The local operator owns Subfleet: preserve complete diagnostics, internal error chains, causes, and internal metadata in durable storage, logs, and raw non-UI Operator API responses (supplemented with machine-readable codes), while keeping agent-facing MCP surfaces minimally sufficient (`docs/mcp-contract.md`) and human-facing Web Workbench views focused on actionable state (`docs/guidelines/web-ui.md`).
- Operations that may take noticeable time must be asynchronous; prefer async over sync APIs.
- Prefer the language standard library, existing project dependencies, or an established library over a custom implementation when they provide the required behavior.
- Separate logically related code into modular files; consider splitting files exceeding ~500 lines.
- Define named constants for strings representing stable UI text, commands, domain or protocol values, and formatting templates, even when used once. Keep incidental implementation text, including one-off error messages, inline.

## Repository Layout

- `cmd/`: CLI entry points
- `api/`: TypeSpec and generated OpenAPI contracts
- `internal/`: Go daemon implementation
- `web/`: React/TypeScript Web Workbench UI
- `tests/`: end-to-end `itestkit` suites
- `docs/`: user documentation, architecture, roadmap, specs, and guidelines

## Guidelines

Apply a guideline only when designing, changing, or reviewing its area:

- Go backend, daemon architecture, drivers/profiles, CLI, and Operator HTTP/TypeSpec API: `docs/guidelines/go-backend.md`
- Go unit/integration tests, mocks, E2E suites (`tests/`), and MCP test rules: `docs/guidelines/go-testing.md`
- Web Workbench UI, assets, user-facing web errors, web tests, and UI mockups: `docs/guidelines/web-ui.md`
- Agent-facing MCP tools, schemas, prompts, and tool errors: `docs/mcp-contract.md`
- Project documentation, roadmap, issues index, and feature/issue specs: `docs/guidelines/documentation.md`

## Verification

Run the checks matching the modified areas before completing code changes (documentation-only edits do not require code checks):

- `task fmt`: format Go and Web code
- `task fix_dry_run` then analyze and apply `task fix` or manual fixes: Go modernization checks (Go changes)
- `task build-web`: rebuild embedded Web UI assets and enforce startup bundle budgets (required after `web/` changes or before direct `go build`/`go test` on a fresh checkout)
- `task lint`: run Go linters, `ifaceguard`, vulnerability check, and Web Biome/TypeScript checks
- `npm --prefix web test`: run Web Vitest unit tests (`web/` changes)
- `task check`: run Go unit and integration tests and verify combined coverage (Go, API, or E2E changes)
- `task check-race`: run Go unit and integration tests with the race detector once at the end of the task after all Go/E2E edits and other checks pass
