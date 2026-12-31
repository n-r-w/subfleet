# Project Rules

## Goal

`subfleet` is a local MCP daemon for managing heterogeneous CLI coding subagents. Describe and test Subfleet as a standalone product.

## Antigravity authentication
Only Antigravity itself may use its authentication token during a standard `agy` or `agy acp` launch. Never access or handle the token or its file separately, even for testing or diagnostics. This includes reading, copying, mounting or passing either one to another process.

## Language
1. All documentation and code comments must be written in English.

## Documentation
Write for the reader's task:
- **User documentation** helps the reader use Subfleet. Keep implementation details and links to development documents out of user-facing material, including the README.
- **Development documentation** helps the reader work on Subfleet itself.

1. `docs/terms.md`: domain glossary
2. `docs/arch.md`: architecture overview (keep it high-level)
3. `docs/artefacts/`: various artefacts (external research, etc.)
4. `docs/roadmap.md`: project roadmap for planned and implemented features and structural refactorings. Keep up to date.
5. `docs/specs/features/`: features
6. `docs/specs/issues/`: defects and UI or behavioral inconsistencies. `docs/specs/issues/issues.md` lists all issues with status; keep up to date.
7. `docs/guidelines/`: user and developer guidelines

For regular features and issues:
1. `docs/specs/{features or issues}/{feature/issue name}/problem.md`: problem statement and user story
2. `docs/specs/{features or issues}/{feature/issue name}/terms.md`: feature/issue-specific terminology
3. `docs/specs/{features or issues}/{feature/issue name}/prd.md`: feature/issue-specific requirements
4. `docs/specs/{features or issues}/{feature/issue name}/solution.md`: technical solution

For complex features:
1. `docs/specs/features/{feature name}/problem.md`: problem statement and user story
2. `docs/specs/features/{feature name}/terms.md`: feature-specific terminology
3. `docs/specs/features/{feature name}/prd.md`: feature-specific requirements
4. `docs/specs/features/{feature name}/delivery-plan.md`: phase order and dependencies
5. `docs/specs/features/{feature name}/phases/<phase>/ticket.md`: phase requirements and completion criteria
6. `docs/specs/features/{feature name}/phases/<phase>/solution.md`: phase technical solution

Do not duplicate information. Instead, provide links to existing documents.

### Web Workbench mockups
1. Show every state in both dark and light themes, including in temporary mockups. Open interactive mockups in dark mode regardless of the device theme and let reviewers switch themes without changing the selected state. Present dark mode first in static previews.
2. Before presenting a mockup, visually inspect each state in both themes at the intended viewport sizes.

## Tech stack
1. go 1.27
2. `github.com/stretchr/testify` for tests
3. `github.com/caarlos0/env/v11` for loading configuration from environment variables
4. `log/slog` for logging (use structured logging with context). Use global logger with context, instead of passing logger instances around. E.g. `slog.DebugContext`.
5. `github.com/cenkalti/backoff/v7` for retry strategies
6. `github.com/samber/lo` for slices/maps/strings/channels/functions (if no standard library functions available)
7. `github.com/samber/mo` and `mo.Option` for optional fields instead of pointers or empty values.
8. `encoding/json/v2` and `encoding/json/jsontext`; do not import `encoding/json` (v1) in project Go code, tests, or fixtures.
9. `typespec.io` and `github.com/oapi-codegen/oapi-codegen/v2` for type specifications and code generation
10. `github.com/modelcontextprotocol/go-sdk` for MCP server implementation
11. `github.com/n-r-w/itestkit` for end-to-end tests
12. `github.com/alecthomas/kong` for CLI command and flag parsing

## Architecture

### Architecture Decisions
1. We aren’t building a “spaceship” - it’s just a personal tool for a single developer.
2. Don't hide errors from user, etc. User is only owner of this tool.
3. Separate agent-facing, diagnostic, and human-facing UI information visibility:
    1) Agent-facing surfaces (MCP tool and parameter descriptions, input schemas, prompts, tool replies, and tool errors): apply minimal sufficiency and include only what helps the calling agent act, following `docs/mcp-contract.md`. Base every condition and instruction only on facts visible to that caller; keep internal Subfleet concepts and connection modes (for example, `managed`, `external standalone`, `delegated`, or `non-delegated`) out of agent-facing text. When an argument does not apply to a caller's connection mode, omit it from that caller's `tools/list` schema instead of explaining in prose when to omit it.
    2) Durable storage, logs, diagnostics, and raw non-UI Operator API responses: preserve complete information, internal error chains, causes, and internal metadata across internal layers without hiding data from the owner; machine-readable codes supplement that text.
    3) Web Workbench and user-facing web error messages:
        - Display only information that helps the user understand state or take action; omit internal technical mechanics that the user cannot filter, search, or act on (for example, opaque internal identifiers such as workflow run IDs, optimistic-concurrency revision counters, or raw protocol wrappers) in both collapsed summaries and expanded detail views, keeping them in durable storage, logs, and diagnostics instead.
        - Preserve verbatim diagnostics originating from external tools, providers, remote services, or the OS (for example, CLI `stderr`, upstream HTTP responses, authentication refusals, or Git output) rather than replacing them with generic placeholders. Translate Subfleet's own runtime or transport error strings (for example, Go context deadline/cancellation errors, timeout-induced process kill signals, or internal RPC wrapper prefixes) into a plain statement of the failed action and condition (for example, `"Git fetch timed out after 30s"`), appending any captured external diagnostic when present while logging the raw error chain.
        - Format human-facing dates, times, durations, entity icons, lifecycle statuses, disclosure rows, entity cards, and metadata strips consistently through the shared formatting and icon modules following `docs/guidelines/ui-time-and-metadata.md`, and keep buttons, header layouts, navigation transitions, and stream scroll controls consistent with `docs/guidelines/ui-controls-and-navigation.md`.
4. All operations that may take a noticeable amount of time must be asynchronous. Always prefer async over sync APIs.
5. If an import cycle appears, stop and inspect the full dependency chain and responsibility boundaries. Resolve the architectural cause; do not bypass the cycle, for example by moving interfaces away from consumers.
6. Define all custom daemon HTTP/REST endpoints in TypeSpec (`api/operator/main.tsp`) and generate their types, server handlers, and clients with `oapi-codegen` (`task generate`). Do not add hand-written REST endpoints outside the generated contract; only protocol transports owned by an external SDK (such as MCP via `modelcontextprotocol/go-sdk`) bypass OpenAPI generation, while streaming endpoints must still be specified in TypeSpec.
7. Bound initial network transfers for direct remote access over constrained links without a compressing reverse proxy:
    1) Web UI static assets: serve pre-compressed static assets (`br`/`gzip`) via content negotiation, group heavy stable third-party libraries into coarse vendor chunks in `web/vite.config.ts` separately from volatile application entry chunks so application edits preserve vendor cache hashes, and defer heavy views or dependencies not required for initial render or primary input (for example, embedded terminals or standalone preview panels) behind lazy loading with inline chunk-failure recovery (`ChunkErrorBoundary`).
    2) Initial API and SSE payloads: keep startup snapshots and list endpoints bounded (using summaries or pagination) and fetch large records on demand (for example, paginated transcript windows or file contents), preserving complete diagnostic fields within each fetched detail response.

### Architecture Principles
1. Clean Architecture
2. Interfaces and their contract types belong to the consuming package.
3. Low coupling, high cohesion.
4. Keep backend-specific behavior in the driver and profile-specific behavior in the profile. Outside driver/profile registration and composition wiring, upper and shared layers must not encode provider-specific names, config keys, failure modes, protocol quirks, or auxiliary artifacts in shared logic, structs, or contracts.
5. Model optional capabilities separately from base contracts. A profile owns its configuration and per-launch or per-session state behind generic driver lifecycle hooks instead of passing profile-specific fields or parameters through the shared driver.
6. Keep generic orchestration, config decoding, and version-routing tables in the driver or profile root package; place version-specific algorithms in per-operation subpackages with files named after the algorithm, not the CLI version.

### Modules
```text
├── cmd/                                      # process entry points; minimal code
├── api/                                      # external contracts: proto, Swagger
└── internal/
│   ├── app/                                  # application assembly
│   ├── config/                               # application configuration
│   ├── controller/                           # external input handling and validation
│   ├── usecase/                              # business scenarios
│   ├── domain/                               # domain model without external dependencies
│   ├── repository/                           # storage access
│   ├── infra/                                # infrastructure I/O adapters (logging, driver/, etc.)
│   ├── pkg/                                  # shared pure in-memory helpers and projections
│   └── testutil/                             # test-only helpers and fixtures
└── tests/                                    # end-to-end tests
```

## Coding rules
Prefer the Go standard library, existing project dependencies, or an established library over a custom implementation when they provide the required behavior. Keep project-specific code for what those solutions do not cover.

1. Run before completing changes in code:
    1) `task fmt`
    2) `task fix_dry_run` -> analyze proposal -> `task fix` or manually fix issues
    3) `task lint`
    4) `task check`: run unit and integration tests and check combined coverage.
    5) After all code changes and other checks for the entire task are complete, run `task check-race` once.
2. Empty structs may use `T{}`. If any field is set, struct literal must initialize every field explicitly. Must not assign fields after `T{}` to bypass `exhaustruct_v5`.
3. Suppressing `//nolint:exhaustruct_v5` is prohibited except when partial struct initialization is intentional, such as in Protobuf `oneof` builders that set only active field.
4. Use `mo.Option[T]` directly for required JSON fields, but use `*T` with `omitempty` when `Some` zero values must remain distinguishable from `None`.
5. Do not suppress ifaceguard warnings in production code. If they appear, it means dependency direction is incorrect.
6. Define named constants for strings that represent stable UI text, commands, domain or protocol values, and formatting templates, even when used once. Keep incidental implementation text, including one-off error messages, inline.
7. Unused parameter such as `_ name` is allowed only in these cases:
    1) Current stage is an intermediate compile state and parameter will be used by a later approved stage
    2) Function implements a shared interface whose parameter is used by another implementation
8. `internal/controller/web/dist/` is a gitignored build output embedded via `//go:embed dist`. Run `task build-web` after changing files under `web/` or before invoking `go build` or `go test` on a fresh checkout (`task build-web` also enforces the startup bundle budget and lazy-load boundaries in `web/vite.config.ts`); `task build`, `task lint`, `task test`, `task itest`, `task check`, and `task check-race` populate it automatically.

## Code structure
1. Avoid large files. More than 500 lines of code is a reason to consider splitting.
2. Separate logically related functionality into separate files of reasonable size.

## Testing rules
1. Use `t.Context()` instead of `context.Background()`
2. Use `github.com/stretchr/testify` and `testify/suite`
3. Use `t.Parallel()` if possible
4. Describe each Go test scenario in a function comment. In Go tests and public JSONC cases, use descriptive `// Arrange ...`, `// Act ...`, and `// Assert ...` comments next to the setup, interaction, and checks they explain. In cases with successive interactions, repeat the relevant phases and keep each check with the interaction it verifies. These phases describe the scenario; they do not have to match JSONC runner step kinds.
5. Any test that combines production components or exercises a production adapter against a real filesystem, network, process, or terminal must use `//go:build integration` and run through `task check`.
6. All non integration tests must use `//go:build !integration` and run through `task test`.
7. Review prompts, generated guidance, and descriptions of MCP tools and their parameters manually. Never check their wording in tests, even through substrings, regular expressions, snapshots, or comparisons between transports. For MCP tools, check availability, names, parameter schemas and behavior.
8. Do not test incidental logs. Test log output only when its format is an explicit requirement.
9. Investigate causes of flaky tests.
10. Integration tests must not slow down `task check`. Before completing changes, compare the wall time of `task check` with its time before the changes, and remove or justify any growth above 10%. Integration tests wait for events through signals, not fixed sleeps.

### End-to-end tests
Keep end-to-end suite wiring and assertions in the `tests/` root and test infrastructure in `tests/internal/`.

Use `itestkit` to test Subfleet through its public API. External dependencies may be replaced with mocks or test processes, depending on what the scenario needs to verify. `task itest`, `task check`, and `task check-race` run without real LLM requests or provider API keys. Tests that call a real model run separately and only when explicitly requested.

When adding or changing behavior exposed through a public API (for example, MCP tools, Operator HTTP endpoints, driver lifecycle, or CLI commands), add or update end-to-end tests in `tests/` covering the full request-to-persistence chain, extending `tests/internal/` handlers or fixtures when needed. Do not rely on unit tests or package-level integration tests alone, because they do not exercise the full daemon wiring, transport, and API contract end to end.

End-to-end tests and package tests may cover the same behavior. Keep the assertions that establish the outcome of an end-to-end scenario, including its persisted effects. Do not remove or weaken an end-to-end assertion because a package test already checks it.

### Mocking
1. Use `go.uber.org/mock` and `//go:generate go tool mockgen ...` to generate.
2. Do not create custom mocks, ONLY mockgen-generated.
3. Do not create interfaces or production abstractions solely for tests or mocking. Mocks must target interfaces consumed by production code.