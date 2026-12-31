# Go Backend Guidelines

Conventions for designing, implementing, and reviewing Go backend code, daemon architecture, drivers and profiles, CLI commands, and Operator HTTP or TypeSpec API contracts.

## Tech Stack

- Go 1.27
- `github.com/alecthomas/kong` for CLI command and flag parsing
- `github.com/caarlos0/env/v11` for loading configuration from environment variables
- `log/slog` for structured logging via the global context logger (for example, `slog.DebugContext`) instead of passing logger instances around
- `github.com/cenkalti/backoff/v7` for retry strategies
- `github.com/samber/lo` for slice, map, string, channel, and function helpers when the standard library does not cover the operation
- `github.com/samber/mo` (`mo.Option`) for optional fields instead of pointers or zero-value sentinels
- `encoding/json/v2` and `encoding/json/jsontext`; do not import `encoding/json` (v1) in project Go code, tests, or fixtures
- `typespec.io` and `github.com/oapi-codegen/oapi-codegen/v2` for HTTP/REST contract specifications and code generation
- `github.com/modelcontextprotocol/go-sdk` for the MCP server implementation

## Architecture and Module Boundaries

Follow Clean Architecture across the Go backend layout:

- `cmd/`: minimal process entry points
- `api/`: external contracts (TypeSpec and OpenAPI)
- `internal/app/`: application assembly and composition root
- `internal/config/`: configuration loading and validation
- `internal/controller/`: external input handling and validation
- `internal/usecase/`: business scenarios
- `internal/domain/`: domain model without external dependencies
- `internal/repository/`: storage access
- `internal/infra/`: infrastructure I/O adapters (for example, logging and `driver/`)
- `internal/pkg/`: shared pure in-memory helpers and projections
- `internal/testutil/`: test-only helpers and fixtures

Boundary rules:

- Interfaces and their contract types belong to the consuming package.
- Do not suppress `ifaceguard` warnings in production code; a warning indicates an invalid dependency direction.
- When an import cycle appears, inspect the full dependency chain and responsibility boundaries and resolve the architectural cause; do not bypass the cycle by moving interfaces away from consumers.

## Driver and Profile Boundaries

- Keep backend-specific behavior in the driver and profile-specific behavior in the profile. Outside driver or profile registration and composition wiring, upper and shared layers must not encode provider-specific names, config keys, failure modes, protocol quirks, or auxiliary artifacts in shared logic, structs, or contracts.
- Model optional capabilities separately from base contracts. A profile owns its configuration and per-launch or per-session state behind generic driver lifecycle hooks instead of passing profile-specific fields or parameters through the shared driver.
- Keep generic orchestration, config decoding, and version-routing tables in the driver or profile root package; place version-specific algorithms in per-operation subpackages with files named after the algorithm, not the CLI version.

## Operator HTTP and Streaming Contracts

- Define all custom daemon HTTP/REST endpoints in TypeSpec (`api/operator/main.tsp`) and generate their types, server handlers, and clients with `oapi-codegen` (`task generate`).
- Do not add hand-written REST endpoints outside the generated contract. Only protocol transports owned by an external SDK (such as MCP via `modelcontextprotocol/go-sdk`) bypass OpenAPI generation; streaming endpoints must still be specified in TypeSpec.
- Bound initial API and SSE payloads for direct remote access over constrained links: keep startup snapshots and list endpoints bounded (using summaries or pagination) and fetch large records on demand (for example, paginated transcript windows or file contents), preserving complete diagnostic fields within each fetched detail response.

## Go Coding Rules

- Empty structs may use `T{}`. If any field is set, the struct literal must initialize every field explicitly; do not assign fields after `T{}` to bypass `exhaustruct_v5`.
- Do not suppress `//nolint:exhaustruct_v5` except when partial struct initialization is intentional (for example, Protobuf `oneof` builders that set only the active field).
- Use `mo.Option[T]` directly for required JSON fields; use `*T` with `omitempty` when `Some` zero values must remain distinguishable from `None`.
- An unused parameter such as `_ name` is allowed only when implementing a shared interface whose parameter is used by another implementation, or during an intermediate compile state where a later approved stage uses the parameter.
