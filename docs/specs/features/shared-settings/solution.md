# Technical Solution: RM50 Shared Settings in SQLite

## Problem Statement

See [problem.md](problem.md), [prd.md](prd.md), [scenarios.md](scenarios.md), and [architecture.md](architecture.md).

## Proposed Solution

Implement an extensible namespace-based shared settings subsystem stored in `subfleet.db` (`shared_settings` table) with typed field specifications (`string` and `bool`), pure domain inheritance resolution (`project -> global -> default`), single-transaction merge writes, live SSE invalidation, and OpenAPI-generated Operator endpoints.

### Folder structure

```txt
- internal/domain/settings (new) - Scope, Source, Namespace, ValueKind, Value, FieldSpec, NamespaceSpec, ResolvedNamespace, ResolveNamespace, Patch, ValidationError
- internal/repository/sqlite/migrations/029_shared_settings.sql (new) - creates shared_settings table
- internal/repository/settings (new) - atomic SQLite Store implementation (service.go, store.go, store_integration_test.go)
- internal/repository/workspace/workspacetx/registry.go (existing) - delete project shared_settings inside DeleteProjectRegistryTx
- internal/usecase/settings (new) - Service, NamespaceRegistration, update/reset, tests
- internal/controller/web/settings.go (new) - HTTP handlers and strict typed DTO mapping for global/project settings routes
- internal/controller/web/interfaces.go (existing) - add SettingsUsecase interface
- api/operator/main.tsp (existing) - add shared settings models and endpoints
- web/src/api/settings.ts (new) - typed frontend client for shared settings endpoints
```

### Data Models

1. **Migration `internal/repository/sqlite/migrations/029_shared_settings.sql`**:
   ```sql
   -- +goose Up
   CREATE TABLE shared_settings (
       scope TEXT NOT NULL CHECK (scope IN ('global', 'project')),
       project_key TEXT NOT NULL DEFAULT '',
       namespace TEXT NOT NULL CHECK (length(trim(namespace)) > 0),
       payload_json TEXT NOT NULL CHECK (json_valid(payload_json) AND json_type(payload_json) = 'object'),
       updated_at_ms INTEGER NOT NULL,
       PRIMARY KEY (scope, project_key, namespace),
       CHECK (
           (scope = 'global' AND project_key = '')
           OR (scope = 'project' AND length(trim(project_key)) > 0)
       )
   ) WITHOUT ROWID;

   -- +goose Down
   DROP TABLE shared_settings;
   ```
   Update `internal/repository/execution/migrate_integration_test.go` (`latest = 29`) and add an upgrade integration test from v28 to v29.

2. **Domain model (`internal/domain/settings`)**:
   - `Scope`: `ScopeGlobal = "global"`, `ScopeProject = "project"`.
   - `Source`: `SourceDefault = "default"`, `SourceGlobal = "global"`, `SourceProject = "project"`.
   - `ValueKind`: `KindString = "string"`, `KindBool = "bool"` (extensible without schema changes).
   - `Value`: tagged struct with `Kind ValueKind`, `String string`, `Bool bool`, plus constructors `StringValue(string)` and `BoolValue(bool)` and `Equal(other Value) bool`.
   - `FieldSpec`: `Key string`, `Kind ValueKind`, `Default Value`, `AllowProjectOverride bool`, `AllowEmpty bool`, `MaxLength int`.
   - `NamespaceSpec`: `Namespace Namespace`, `Fields []FieldSpec`.
   - `ResolvedField`: `Key`, `Kind`, `Value`, `Source`, `Explicit bool`, `InheritedValue Value`, `DefaultValue Value`, `AllowProjectOverride bool`, `AllowEmpty bool`.
   - `ResolvedNamespace`: `Namespace`, `Scope`, `ProjectKey mo.Option[string]`, `Fields []ResolvedField`, plus `Field(key)`, `String(key)`, `Bool(key)`.
   - Pure resolver `ResolveNamespace(spec NamespaceSpec, scope Scope, projectKey mo.Option[string], globalExplicit, projectExplicit map[string]Value) ResolvedNamespace`.
   - `Patch`: `Values map[string]Value`, `Reset []string`.
   - `FieldError`: `Field string`, `Message string`; `ValidationError`: `Errors []FieldError`.
   - Sentinels: `ErrUnknownNamespace` (project errors reuse `domain/workspace.ErrProjectNotFound` and `ErrProjectDeleting`).
   - Pure patch validation `ValidatePatch(spec NamespaceSpec, scope Scope, patch Patch) []FieldError` validates field membership, value kind, empty-string rules, max length, `AllowProjectOverride`, and `Values`/`Reset` overlap.

3. **Repository-local JSON persistence (`internal/repository/settings`)**:
   - Uses `encoding/json/v2` and `encoding/json/jsontext` strictly inside `repository/settings`.
   - `Get(ctx, scope, projectKey, namespace, kinds)` reads from the SQLite reader pool, decodes only keys present in `kinds` into `map[string]settings.Value`, and ignores unknown keys cleanly.
   - `ProjectExists(ctx, projectKey)` checks whether `projects.key = ?` exists on the reader pool (so `GET /projects/{projectKey}/settings` returns `404` for unknown projects).
   - `ApplyPatch(ctx, mutation)` executes inside one `sqlite.Transact`:
     - For `scope == ScopeProject`: checks `taskroot.CheckProjectDeleting(ctx, tx, mutation.ProjectKey)` (`ErrProjectDeleting`); verifies `projects.key = ?` exists (`ErrProjectNotFound`).
     - Reads existing `payload_json` (if any) as `map[string]jsontext.Value` (preserving unknown keys untouched).
     - Applies `mutation.Set` (encoding each `settings.Value` to JSON) and deletes `mutation.Reset` keys (or deletes all `mutation.KnownKeys` when `mutation.ResetAll == true`).
     - If the resulting map is empty, executes `DELETE FROM shared_settings WHERE scope = ? AND project_key = ? AND namespace = ?`; otherwise upserts `payload_json` and `updated_at_ms`.
   - Zero raw JSON bytes ever cross the `usecase/settings.Store` boundary.

### Programming Interfaces

- `internal/usecase/settings/interfaces.go`:
  - `PatchMutation`: `{ Scope settings.Scope; ProjectKey string; Namespace settings.Namespace; Set map[string]settings.Value; Reset []string; ResetAll bool; KnownKeys []string; UpdatedAtMs int64 }`.
  - `Store`:
    - `ProjectExists(ctx context.Context, projectKey string) (bool, error)`
    - `Get(ctx context.Context, scope settings.Scope, projectKey string, namespace settings.Namespace, kinds map[string]settings.ValueKind) (map[string]settings.Value, error)`
    - `ApplyPatch(ctx context.Context, mutation PatchMutation) error`
  - `LiveNotifier`:
    - `NotifyWorkspaceChanged()`
  - `NamespaceRegistration`:
    - `Spec settings.NamespaceSpec`
    - `Validate func(ctx context.Context, scope settings.Scope, effective map[string]settings.Value, explicit map[string]settings.Value) []settings.FieldError`
- `internal/controller/web/interfaces.go`:
  - `SettingsUsecase`: `ListGlobal`, `UpdateGlobal`, `ResetGlobal`, `ListProject`, `UpdateProject`, `ResetProject`.

### Contracts

In `api/operator/main.tsp`:
- Models:
  - `WebSettingSource`: `"default" | "global" | "project"`
  - `WebSettingValueKind`: `"string" | "bool"`
  - `WebSettingValue`: `{ kind: WebSettingValueKind; string_value?: string; bool_value?: boolean; }`
    - Controller enforces strict single-arm presence: `kind == "string"` requires non-nil `string_value` (where `""` is valid and explicit) and nil `bool_value`; `kind == "bool"` requires non-nil `bool_value` (where `false` is valid and explicit) and nil `string_value`. Violations return HTTP `400` `WebSettingsValidationError` pointing at the offending field.
  - `WebResolvedSettingField`: `{ key: string; kind: WebSettingValueKind; value: WebSettingValue; source: WebSettingSource; explicit: boolean; inherited_value: WebSettingValue; default_value: WebSettingValue; allow_project_override: boolean; allow_empty: boolean; }`
  - `WebResolvedSettingsNamespace`: `{ namespace: string; scope: "global" | "project"; project_key?: string; fields: WebResolvedSettingField[]; }`
  - `WebSettingsListResponse`: `{ namespaces: WebResolvedSettingsNamespace[]; }`
  - `WebSettingsPatchRequest`: `{ values?: Record<WebSettingValue>; reset?: string[]; }`
  - `WebSettingFieldError`: `{ field: string; message: string; }`
  - `WebSettingsValidationError`: `{ error: string; code: "validation_failed"; field_errors: WebSettingFieldError[]; }`
  - `WebSettingsError`: `{ error: string; code: "unknown_namespace" | "project_not_found" | "project_deleting"; }`
- Routes (all tagged `@tag("web")`):
  - `GET /api/v1/web/settings` (`?namespace=...`) → 200 `WebSettingsListResponse` | 404 `WebSettingsError`
  - `PATCH /api/v1/web/settings/{namespace}` → 200 `WebResolvedSettingsNamespace` | 400 `WebSettingsValidationError` | 404 `WebSettingsError`
  - `DELETE /api/v1/web/settings/{namespace}` → 200 `WebResolvedSettingsNamespace` | 404 `WebSettingsError`
  - `GET /api/v1/web/projects/{projectKey}/settings` (`?namespace=...`) → 200 `WebSettingsListResponse` | 404 `WebSettingsError`
  - `PATCH /api/v1/web/projects/{projectKey}/settings/{namespace}` → 200 `WebResolvedSettingsNamespace` | 400 `WebSettingsValidationError` | 404 `WebSettingsError` | 409 `WebSettingsError`
  - `DELETE /api/v1/web/projects/{projectKey}/settings/{namespace}` → 200 `WebResolvedSettingsNamespace` | 404 `WebSettingsError` | 409 `WebSettingsError`

### Behavior and Configuration

1. **Update flow (`usecase/settings`)**:
   - Look up registered namespace (`ErrUnknownNamespace` → `404`).
   - Validate patch keys against `Spec.Fields` (unknown field, overlap between `Values` and `Reset`, project override disallowed, value kind mismatch, empty string when `!AllowEmpty`, `MaxLength`).
   - Read current global and (for project scope) project explicit maps from `Store.Get`, construct candidate explicit and effective maps via `domain/settings.ResolveNamespace`, and run `reg.Validate` (if configured) before opening the SQLite writer transaction.
   - If any `FieldError` exists, return `&settings.ValidationError{Errors: errs}` (`400`) without touching SQLite or emitting SSE.
   - Call `Store.ApplyPatch` (single immediate SQLite transaction checking project existence and `CheckProjectDeleting`, merging known keys while preserving unknown keys, deleting empty rows).
   - Read newly resolved namespace, call `LiveNotifier.NotifyWorkspaceChanged()`, and return resolved state.
2. **Project deletion cleanup**:
   - Inside `DeleteProjectRegistryTx` (`internal/repository/workspace/workspacetx/registry.go`), execute `DELETE FROM shared_settings WHERE scope = 'project' AND project_key = ?`.
3. **Frontend cache invalidation**:
   - Add `'settings'` to the workspace refresh family in `web/src/state/fleetRefresh.ts`.

## Performance and Resource Considerations

Indexed primary-key lookups on `shared_settings` complete quickly; validation runs outside SQLite write transactions so writer lock hold time stays minimal.

## Rollout and Data Migration

Forward-only Goose migration `029_shared_settings.sql` adds `shared_settings` cleanly on startup. Existing databases upgrade automatically with zero data loss; no existing columns are migrated or removed.

## Security Considerations

No new trust boundaries. Settings values are never interpolated into shell commands, and no credentials or auth tokens are stored in `shared_settings`.

## Overengineering and Overspecification Considerations

- **Complexity:** Keeping `ValueKind` to `string | bool`, handling unknown-key JSON preservation inside `repository/settings`, and using one SQLite writer transaction (`ApplyPatch`) without extra locking or cross-repository project insertion keeps RM50 minimal and clean.
- **Accepted limits / rejected assessment additions:**
  - Rejected adding a separate service-level mutex around `Update`/`Reset` (the single SQLite writer transaction already serializes patches atomically for a single-owner tool; cross-field contextual re-validation under two simultaneous browser clicks on the same namespace is an accepted rare limit).
  - Rejected duplicating `INSERT INTO projects` inside `repository/settings` for non-registered inferred historical projects; project settings require an existing `projects` row (backfilled/registered projects already have rows in `projects`; non-existent keys return `404`, and `Resolve` for a checkout without a `projects` row cleanly falls back to global/default settings).
- **Overall assessment:** Proportionate and directly serves `RM46`, `RM33`, `RM51`, and `RM52`.
- **Implementation discretion:** Internal helper names, JSON key ordering in `payload_json`, and test fixture layout are left to the implementer.

## Open Questions

None.

## References

- [problem.md](problem.md)
- [prd.md](prd.md)
- [scenarios.md](scenarios.md)
- [architecture.md](architecture.md)
