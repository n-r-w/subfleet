# Test scenarios for RM50 Shared Settings in SQLite

## SCN.01: Independent global and project inheritance across worktrees and restarts

Global preferences and per-project field overrides resolve independently, apply consistently across a project's main checkout and linked worktrees, and persist across daemon restarts.

### Scenario

**Actor:** Operator and Subfleet daemon

**Pre-conditions:**
- WHILE two registered Git projects `A` (with a linked worktree `A-wt`) and `B` exist and namespaces `git.commit` and `git.review` are registered

**Triggers:**
- WHEN the operator saves global `instructions` in `git.commit` and `git.review`, overrides only `git.commit.instructions` in project `A`, and restarts the daemon

**Shall:**
- THE daemon SHALL resolve project `A` (from both its main checkout and `A-wt`) with `git.commit.instructions` sourced from `project` and `git.review.instructions` sourced from `global`
- THE daemon SHALL resolve project `B` with both fields sourced from `global`
- THE daemon SHALL return identical resolved values to every browser reading settings and every feature use case consuming them

### How to test
- Write global values for `git.commit` and `git.review` via HTTP `PATCH /api/v1/web/settings/{namespace}`.
- Write a project override for `git.commit.instructions` via `PATCH /api/v1/web/projects/{projectA}/settings/git.commit`.
- Reopen SQLite / restart daemon and query `GET /api/v1/web/projects/{projectA}/settings` and `GET /api/v1/web/projects/{projectB}/settings`, plus verify SQLite rows contain only explicit keys.

### Examples
- `PATCH /api/v1/web/projects/{projectA}/settings/git.commit` with `{"values":{"instructions":{"kind":"string","string_value":"Company commit style"}}}`:
  - Project `A` `git.commit.instructions`: `value = {"kind":"string","string_value":"Company commit style"}`, `source = "project"`, `explicit = true`, `inherited_value = {"kind":"string","string_value":"Global commit style"}`.
  - Project `A` `git.review.instructions`: `value = {"kind":"string","string_value":"Global review style"}`, `source = "global"`, `explicit = false`.

## SCN.02: Live inheritance updates, explicit empty values, and field reset

Updating a global setting propagates to inheriting fields, explicit empty values remain distinct from inheritance, and reset removes only the targeted override.

### Scenario

**Actor:** Operator and Subfleet daemon

**Pre-conditions:**
- WHILE project `A` explicitly overrides `git.commit.instructions` and inherits `git.review.instructions` from `global`

**Triggers:**
- WHEN the operator updates both global `instructions` values, sets `git.commit.instructions` on project `A` to `""`, then resets `git.commit.instructions` on project `A`, and finally resets `git.commit.instructions` globally

**Shall:**
- THE daemon SHALL reflect the updated global `git.review.instructions` in project `A` immediately while preserving project `A`'s override for `git.commit.instructions`
- THE daemon SHALL persist `""` on project `A` as an explicit project value (`source = "project"`, `explicit = true`) rather than falling back to `global`
- THE daemon SHALL remove only `git.commit.instructions` on project reset so project `A` resolves to the latest global value (`source = "global"`)
- THE daemon SHALL restore the built-in default (`source = "default"`) for both projects after global reset and remove empty override rows from SQLite

### How to test
- Exercise `PATCH` with `values: {"instructions": {"kind": "string", "string_value": ""}}`, verify `source: "project"`, `explicit: true`, and `value.string_value: ""`.
- Exercise `PATCH` with `reset: ["instructions"]` at project scope, then at global scope, verifying effective value, source, and absence of empty rows in `shared_settings`.

### Examples
- `PATCH /api/v1/web/projects/{projectA}/settings/git.commit` with `{"values":{"instructions":{"kind":"string","string_value":""}}}` → `value: {"kind":"string","string_value":""}`, `source: "project"`, `explicit: true`.
- `PATCH /api/v1/web/projects/{projectA}/settings/git.commit` with `{"reset":["instructions"]}` → `value: {"kind":"string","string_value":"<global>"}`, `source: "global"`, `explicit: false`.

## SCN.03: Atomic validation rejection without partial writes

Invalid updates are rejected atomically with consistent status codes and per-field error details while leaving existing settings untouched.

### Scenario

**Actor:** Operator and Subfleet daemon

**Pre-conditions:**
- WHILE valid global and project settings are already stored

**Triggers:**
- WHEN the operator submits an update for an unknown namespace, an unknown field, a non-overridable field at project scope, a field listed in both `values` and `reset`, a malformed typed value envelope (missing or mismatched value arm), or a value rejected by the owning feature's validator

**Shall:**
- THE daemon SHALL return HTTP `404` (`code: "unknown_namespace"`) for an unregistered namespace
- THE daemon SHALL return HTTP `400` (`code: "validation_failed"`) with structured `field_errors` identifying each invalid field and reason for field/value/constraint failures
- THE daemon SHALL leave previously persisted values for that namespace and all unrelated namespaces unchanged and emit no SSE notification on failure

### How to test
- Submit an unknown namespace (`404`) and invalid `PATCH` payloads mixing one valid field change and one invalid field change (`400`), verifying previous values remain intact and no SSE event fires.

### Examples
- `PATCH /api/v1/web/settings/unknown.ns` → HTTP `404`.
- `PATCH /api/v1/web/settings/git.commit` with `{"values":{"instructions":{"kind":"string","string_value":"Valid"},"backend":{"kind":"string","string_value":"missing-backend"}}}` → HTTP `400` with `field_errors: [{field: "backend", message: "..."}]`; `instructions` remains unchanged.

## SCN.04: Project lifecycle and deletion cleanup

Project settings follow the project's lifecycle and cannot orphan rows when a project is deleted.

### Scenario

**Actor:** Operator and Subfleet daemon

**Pre-conditions:**
- WHILE registered project `A` has explicit project overrides in `shared_settings`

**Triggers:**
- WHEN project `A` is deleted from the project registry, or a project-scoped setting write targets an unknown or currently-deleting project

**Shall:**
- THE daemon SHALL delete all `scope = 'project'` rows for project `A` inside the same project-deletion transaction
- THE daemon SHALL reject writes targeting unknown projects with HTTP `404` and writes targeting deleting projects with HTTP `409` without leaving orphan rows

### How to test
- Save project overrides for project `A`, delete project `A` via workspace API, verify `QuerySQL` returns 0 rows in `shared_settings` for `project_key = A`.
- Attempt `PATCH /api/v1/web/projects/p_unknown/settings/git.commit` and assert HTTP `404`.

### Examples
- After deleting `p_1234567890abcdef`, `SELECT count(*) FROM shared_settings WHERE project_key = 'p_1234567890abcdef'` returns `0`.

## SCN.05: Forward compatibility and migration-free extensibility

Unknown keys stored in a namespace JSON object do not break reads or get dropped by unrelated field edits, and registering a new typed namespace (including boolean fields with explicit `false`) requires no database migration.

### Scenario

**Actor:** Subfleet daemon

**Pre-conditions:**
- WHILE a `shared_settings` row contains a known field alongside an unrecognized future key (for example from a newer release)

**Triggers:**
- WHEN the daemon reads or updates a different known field in that namespace, or registers a new namespace with string and boolean fields

**Shall:**
- THE daemon SHALL ignore unrecognized keys during typed resolution and preserve them untouched in SQLite when updating other known fields
- THE daemon SHALL support registering additional typed namespaces (including explicit `false` boolean overrides distinct from inheritance) with no SQLite schema migration

### How to test
- Seed a `shared_settings` row with an extra JSON key in an integration test, update one known field, and assert both the updated known field and the preserved unknown key remain in SQLite.
- Register a test namespace containing `bool` and `string` fields in unit tests and verify explicit `false`, project override rejection for non-overridable fields, and reset without schema changes.

### Examples
- Row payload `{"instructions":"Custom","future_flag":true}` updated on `model` persists `{"instructions":"Custom","model":"fast","future_flag":true}`.
