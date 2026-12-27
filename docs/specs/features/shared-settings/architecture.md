# Architecture: RM50 Shared Settings in SQLite

## Architectural Goals and Constraints

- Provide a single, extensible SQLite persistence and inheritance engine for global and per-project operator preferences ([prd.md](prd.md)).
- Keep the mechanism strictly typed and feature-validated (not an untyped key-value store), while adding new namespaces or fields with zero SQLite migrations and zero repository or generic HTTP route changes.
- Enforce strict Clean Architecture import directions: consumer-owned interfaces, pure domain resolution rules, zero serialization tags in `domain`/`usecase`, and repository-local JSON persistence.
- Stay completely separate from file-backed daemon YAML configuration (`config.yaml`), browser-local preferences, and transient Git working state.

## Key definitions and abbreviations

See [terms.md](terms.md) and [docs/terms.md](../../../terms.md).

## System Context

- **SQLite (`subfleet.db`)**: Durable single-writer/multi-reader state database owned by the daemon.
- **Feature domains and use cases** (first consumer: `gitops` for `git.commit` and `git.review`; future consumers: `RM33`, `RM51`, `RM52`): define their own typed namespace schemas, built-in defaults, and validation rules, and consume resolved settings through narrow consumer interfaces.
- **Web Workbench / Operator HTTP API**: Reads resolved settings with per-field provenance (`default | global | project`), submits atomic `set`/`reset` patches, and receives workspace invalidation over SSE.

## Solution Overview

- **Pure Domain & Resolution (`internal/domain/settings`)**: Owns the typed value union (`string`, `bool` today; additive for future kinds without DB migrations), declarative `NamespaceSpec`, `FieldSpec`, pure `ResolveNamespace` inheritance function (`project -> global -> default`), and structured `ValidationError`.
- **Atomic SQLite Repository (`internal/repository/settings`)**: Owns `shared_settings` persistence in `subfleet.db`. Executes read-merge-write and delete inside one immediate SQLite transaction (`sqlite.Transact`) while checking `taskroot.CheckProjectDeleting` and `projects` existence, preserving unrecognized JSON keys inside repository-local storage so raw JSON bytes never cross into `usecase/settings`. Project deletion in `internal/repository/workspace/workspacetx` cleans up matching project rows inside the same deletion transaction.
- **Registry & Orchestration (`internal/usecase/settings`)**: Holds a startup-registered map of typed namespace registrations (`domain/settings.NamespaceSpec` + optional contextual validator). Runs schema + contextual feature validation before writing SQLite, delegates atomic patch persistence to `Store.ApplyPatch`, and emits `workspace_changed` SSE invalidation only after commit succeeds.
- **API (`api/operator/main.tsp` + `internal/controller/web`)**: Exposes generic typed settings endpoints for global and project scopes (`GET`/`PATCH`/`DELETE`) with strict typed envelope validation at the controller boundary.

## Components

- `internal/domain/settings`: Pure value model (`Scope`, `Source`, `Namespace`, `ValueKind` = `string | bool`, `Value`, `FieldSpec`, `NamespaceSpec`, `ResolvedField`, `ResolvedNamespace`, `ResolveNamespace`, `Patch`, `FieldError`, `ValidationError`, domain sentinels). Zero I/O, zero serialization tags.
- `internal/repository/settings`: SQLite repository implementing `usecase/settings.Store`. Performs typed read and single-transaction merge/delete over `payload_json` using `encoding/json/v2`, preserves unknown JSON keys locally, checks project existence and `taskroot.CheckProjectDeleting`, and deletes empty rows.
- `internal/usecase/settings`: Owns the namespace registry, schema + feature validation pipeline, inheritance resolution via `domain/settings.ResolveNamespace`, and post-commit live invalidation. Consumes `Store` (`repository/settings`) and `LiveNotifier` (`usecase/live`). Implements `controller/web.SettingsUsecase` and `usecase/gitops.SettingsReader`.
- `internal/controller/web` (settings handlers): Thin HTTP transport mapping TypeSpec-generated global/project settings endpoints to `SettingsUsecase`, strictly validating `WebSettingValue` arm presence/exclusivity, and mapping domain sentinels (`404 unknown_namespace`, `404 unknown_project`, `409 project_deleting`, `400 validation_failed`).

## Component diagram

```mermaid
flowchart LR
    WebUI["Web Workbench Settings UI"] -->|Operator HTTP API| WebCtrl["controller/web"]
    WebCtrl -->|SettingsUsecase| SettingsUC["usecase/settings"]
    GitOpsUC["usecase/gitops"] -->|SettingsReader| SettingsUC
    SettingsUC -->|Store| SettingsRepo["repository/settings"]
    SettingsUC -->|LiveNotifier| LiveUC["usecase/live"]
    SettingsRepo -->|SQLite TX| SQLite["repository/sqlite (subfleet.db)"]
    WorkspaceTX["repository/workspace/workspacetx"] -->|Delete project cleanup| SQLite
```

## Overengineering and Overspecification Considerations

- **Complexity:** Limiting `ValueKind` to `string` and `bool` (the exact kinds needed by `RM46`, `RM51`, and `RM52`), keeping unknown-key preservation inside `repository/settings`, and relying on SQLite's single-writer transaction (`ApplyPatch`) without adding a separate service mutex or duplicating `projects` insert logic keep RM50 compact and clean.
- **Overall assessment:** Proportionate; zero unnecessary ports, zero extra locking layers, and zero migrations required to add future namespaces.
- **Specification boundary:** Exact JSON wire DTO shapes, SQL DDL constraints, and concrete error mappings live in [solution.md](solution.md).

## Folder structure

```txt
- internal/domain/settings (new) - pure settings value model, namespace specs, pure resolver, and validation errors
- internal/repository/settings (new) - atomic SQLite persistence for shared_settings
- internal/repository/sqlite/migrations (existing) - add 029_shared_settings.sql
- internal/repository/workspace/workspacetx (existing) - delete project shared_settings on project registry deletion
- internal/usecase/settings (new) - namespace registry, validation/update orchestration, and SSE notify
- internal/controller/web (existing) - add settings HTTP handlers and strict envelope mapping
- api/operator/main.tsp (existing) - add shared settings REST endpoints and DTOs
```

## Data Models

- `shared_settings` table in `subfleet.db`: keyed by `(scope, project_key, namespace)`, storing sparse `payload_json` (JSON object of explicit field overrides only) and `updated_at_ms`.
- `domain/settings.ResolvedNamespace`: namespace ID and ordered slice of `ResolvedField` carrying key, kind, effective value, source (`default|global|project`), `explicit` flag, `inherited_value`, `default_value`, `allow_project_override`, and `allow_empty`.

## Programming Interfaces

- `controller/web.SettingsUsecase`: located in `internal/controller/web/interfaces.go`, consumed by `controller/web`, provided by `usecase/settings`.
- `usecase/settings.Store`: located in `internal/usecase/settings/interfaces.go`, consumed by `usecase/settings`, provided by `repository/settings`.
- `usecase/settings.LiveNotifier`: located in `internal/usecase/settings/interfaces.go`, consumed by `usecase/settings`, provided by `usecase/live`.
- `usecase/gitops.SettingsReader`: located in `internal/usecase/gitops/interfaces.go`, consumed by `usecase/gitops`, provided by `usecase/settings`.

## Contracts

- Operator Web API (`api/operator/main.tsp`):
  - `GET /api/v1/web/settings` (optional `?namespace=`)
  - `PATCH /api/v1/web/settings/{namespace}`
  - `DELETE /api/v1/web/settings/{namespace}`
  - `GET /api/v1/web/projects/{projectKey}/settings` (optional `?namespace=`)
  - `PATCH /api/v1/web/projects/{projectKey}/settings/{namespace}`
  - `DELETE /api/v1/web/projects/{projectKey}/settings/{namespace}`
- Workspace SSE (`workspace_changed`): emitted only after committed mutations so open browser tabs refresh resolved settings.

## Key Behavior

- **Sparse persistence & explicit empty values:** Absence of a key in `payload_json` means inherit; presence with `""` or `false` means explicit override.
- **Single-transaction patch merge:** Schema and contextual validation run before the SQLite write transaction; inside one `sqlite.Transact`, `repository/settings` checks project existence and `CheckProjectDeleting`, merges known keys while preserving unknown keys, and writes or deletes the row atomically.
- **Idempotent reset:** Resetting an already-inherited field or empty namespace succeeds cleanly as a no-op.

## Configuration

No `config.yaml` keys are added. Shared settings live in `subfleet.db` under `server.state_dir`.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

Settings datasets are tiny (a few namespaces and a handful of projects per single-owner daemon). Reads execute via indexed primary-key lookups on the SQLite reader pool; writes keep SQLite writer transactions brief.

### Security

Follows Subfleet's single-owner trusted-network Workbench security model. Settings do not store secrets or authentication tokens.

### Reliability and Observability

All writes run in immediate SQLite transactions with schema constraints (`CHECK (json_valid(payload_json))`). Structured `slog` debug/error logs record namespace and scope without dumping user prompt text.

## Evolution, Compatibility, and Transition

Forward-only Goose migration `029_shared_settings.sql` adds the new table with zero impact on existing tables. Future features register new `NamespaceSpec` entries in `internal/app` without schema changes. Existing `projects.setup_script` and `projects.memory_excluded` remain untouched.

## Architectural Decisions

- `DEC.01`: Store sparse JSON objects per `(scope, project_key, namespace)` instead of an EAV table or per-feature columns. Rationale: atomic per-namespace reads/writes and zero-migration extensibility.
- `DEC.02`: Separate `values` and `reset` in `PATCH` requests with strict single-arm typed `WebSettingValue` validation instead of overloading `null` or `""`. Rationale: cleanly preserves meaningful explicit empty strings and `false` values while staying type-safe in OpenAPI/Go/TS.
- `DEC.03`: Clean up project settings inside `DeleteProjectRegistryTx` and verify `projects` row existence + `CheckProjectDeleting` inside `ApplyPatch` without adding a service mutex or duplicating `projects` insert SQL across repositories. Rationale: SQLite's single-writer transaction already serializes merges atomically for a single-owner daemon, and project settings target registered projects (`projects` table rows) cleanly.

## Architecture Risks

- `RSK.01` (`LOW`): A consuming feature might bypass `usecase/settings` and read `shared_settings` directly. Mitigation: keep `repository/settings` scoped to `usecase/settings.Store` only.
- `RSK.02` (`LOW`): Future features might need a value kind beyond `string | bool`. Mitigation: `ValueKind` is an additive enum in `domain/settings` with JSON payload storage requiring no DB migration.

## Trade-off/technical debt

- Generic `Value` union adds a small typed-decoding helper in each consuming feature (`DecodeCommitWritingSettings`), trading minimal boilerplate for one universal API, UI provenance model, and zero-migration persistence.

## Assumptions

- ASM.01: Existing `workspace_changed` SSE invalidation is sufficient to synchronize settings across browser tabs.

## Open Questions

None.

## Standards Deviations

None.

## References

- [prd.md](prd.md)
- [scenarios.md](scenarios.md)
- [solution.md](solution.md)
- [docs/arch.md](../../../arch.md)
