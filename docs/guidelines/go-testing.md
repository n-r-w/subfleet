# Go and End-to-End Testing Guidelines

Conventions for Go unit tests, integration tests, mocks, end-to-end `itestkit` suites, and testing MCP tool surfaces.

## Unit and Integration Tests

- Use `t.Context()` instead of `context.Background()`.
- Use `github.com/stretchr/testify` and `testify/suite`.
- Use `t.Parallel()` when tests do not contend on shared state.
- Describe each Go test scenario in a function comment. In Go tests and public JSONC cases, place descriptive `// Arrange ...`, `// Act ...`, and `// Assert ...` comments next to the setup, interaction, and checks they explain; repeat the relevant phases across successive interactions and keep each check with the interaction it verifies (these comments describe the scenario and do not have to match JSONC runner step kinds).
- Tag any test that combines production components or exercises a production adapter against a real filesystem, network, process, or terminal with `//go:build integration` (run via `task check`).
- Tag all non-integration Go tests with `//go:build !integration` (run via `task test`).
- Do not test incidental logs; assert log output only when its format is an explicit requirement.
- Investigate causes of flaky tests instead of masking them.
- Keep integration tests fast: wait for events through signals rather than fixed sleeps. Before completing changes, compare the wall time of `task check` against its baseline before the changes and remove or justify any growth above 10%.

## Mocking

- Generate mocks with `go.uber.org/mock` using `//go:generate go tool mockgen ...`; use `mockgen`-generated mocks rather than hand-written custom mocks.
- Do not create interfaces or production abstractions solely for tests or mocking; mocks must target interfaces consumed by production code.

## End-to-End Tests

- Keep end-to-end suite wiring and assertions in the `tests/` root and test infrastructure in `tests/internal/`.
- Use `github.com/n-r-w/itestkit` to test Subfleet through its public API. Replace external dependencies with mocks or test processes according to what the scenario verifies.
- `task itest`, `task check`, and `task check-race` must run without real LLM requests or provider API keys; tests calling a real model run separately and only when explicitly requested.
- When adding or changing behavior exposed through a public API (for example, MCP tools, Operator HTTP endpoints, driver lifecycle, or CLI commands), add or update end-to-end tests in `tests/` covering the full request-to-persistence chain, extending `tests/internal/` handlers or fixtures when needed. Do not rely on unit or package-level integration tests alone, because they do not exercise full daemon wiring, transport, and API contracts end to end.
- Keep end-to-end assertions that establish a scenario's outcome, including persisted effects; do not remove or weaken an end-to-end assertion because a package test already checks the same behavior.

## MCP Surface Testing

- Review prompts, generated guidance, and descriptions of MCP tools and their parameters manually.
- Do not assert their wording in tests, including via substrings, regular expressions, snapshots, or comparisons between transports.
- Test MCP tools by verifying availability, names, parameter schemas, and runtime behavior.
