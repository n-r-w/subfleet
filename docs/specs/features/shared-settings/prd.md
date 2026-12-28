# Idea: RM50 Shared Settings in SQLite

## Definitions

See [terms.md](terms.md) and [docs/terms.md](../../../terms.md).

## Context and Problem

See [problem.md](problem.md).

## Goal

Provide one extensible SQLite-backed persistence, typed validation, and inheritance resolution mechanism for global and project-scoped operator preferences so features such as [RM46](../web-workbench-git-operations/prd.md), [RM33](../web-workbench-configuration/problem.md), [RM51](../web-workbench-prompt-suggestions/proposal.md), and [RM52](../web-workbench-chat-title-generation/proposal.md) can add and evolve preferences without new tables, migrations, or duplicate storage code.

## Affected Scenarios

- Configuring global and per-project Git commit and MR/PR writing preferences in [RM46](../web-workbench-git-operations/prd.md).
- Inspecting, editing, and resetting durable preferences across browsers and worktrees without rewriting `config.yaml` or triggering a daemon reload.
- Adding future preference namespaces (`prompt_suggestions`, `chat_titles`, `notifications`, etc.) with typed schemas and validation.

## Scope and Non-Scope

In scope:
- Durable SQLite table and repository for sparse namespace preference documents keyed by scope (`global` or `project`), project identity (`project_key`), and registered `namespace`.
- Extensible namespace registry where each consuming feature registers its namespace ID, typed field specifications (value kind, built-in default, whether project overrides are allowed, whether empty values are allowed), and custom validation logic.
- Field-level resolution (`project -> global -> default`) exposing effective value, source (`project | global | default`), explicitness, and inherited/default reference values.
- Atomic partial update (`set` + `reset` per field) and whole-namespace reset with structured per-field validation errors.
- Live cross-tab invalidation via existing workspace SSE notifications when settings change.
- Automatic cleanup of project-scoped settings when a project is deleted.
- Operator HTTP API endpoints in `api/operator/main.tsp` for reading, updating, and resetting global and project settings.

Out of scope:
- Overrides of daemon YAML configuration (`config.yaml`), browser-local preferences (`Queue`/`Steer`, theme), Git working state, or transient drafts.
- Unrestricted untyped key-value storage accepting arbitrary unregistered namespaces or fields.
- Migrating existing `projects.setup_script` or `projects.memory_excluded` columns.
- The full `RM33` configuration editor UI.

## Requirements

### Functional Requirements

- [X] FRQ.01: Provide shared SQLite settings independently of RM33 and RM46. Both features and future consumers use this mechanism for their database-backed preferences without separate per-feature tables.
- [ ] FRQ.02 (Decided under delegated authority): Resolve each inheritable field independently in precedence order: explicit project value, then explicit global value, then built-in default. Changing a global value affects only projects that do not explicitly override that field. Never copy defaults or inherited values into project records automatically.
- [ ] FRQ.03 (Decided under delegated authority): Distinguish explicit values from inheritance using sparse storage and explicit `set` vs `reset` operations. Expose each field's effective value, source (`project`, `global`, or `default`), whether it is explicitly set at the requested scope, and its inherited value so clearing text (when empty is valid) never silently turns into inheritance. Resetting a project field removes only that project override; resetting a global field restores the built-in default.
- [ ] FRQ.04 (Decided under delegated authority): Validate every update against the owning namespace's field schema and feature-specific validator before writing. Reject unknown namespaces, unknown fields, non-overridable fields at project scope, conflicting set+reset of the same field, invalid value kinds, or feature validation errors atomically with structured per-field error details without modifying the last valid settings or unrelated namespaces.
- [ ] FRQ.05 (Decided under delegated authority): Identify projects by their registered project key (`projects.key`, shared across a Git repository's main checkout and all linked worktrees). Reject project-scoped writes for unknown or deleting projects, and delete a project's stored setting overrides atomically when the project registry entry is removed.
- [ ] FRQ.06 (Decided under delegated authority): Support flexible extension for future namespaces by keeping persistence, resolution, provenance projection, and HTTP transport generic over registered typed namespace descriptors, while preserving forward compatibility by tolerating unknown stored keys in existing JSON documents on read.

### Non-Functional Requirements

- [ ] NRQ.01 (Decided under delegated authority): Settings survive daemon restarts, remain consistent across connected browsers via workspace SSE invalidation, and allow adding new namespaces or fields within existing scopes without new SQLite tables or schema migrations.

## Justification of Requirements

- `FRQ.01` and `NRQ.01` directly close `PRM.01` / `PRB.02` by eliminating per-feature tables and migrations.
- `FRQ.02` and `FRQ.03` close `PRB.01` by enabling independent field overrides across worktrees while preventing ambiguous blank-vs-reset semantics.
- `FRQ.04` ensures invalid edits never corrupt persisted preferences or disrupt unrelated features.
- `FRQ.05` aligns settings lifecycle with existing project identity and guarded project deletion.
- `FRQ.06` guarantees future features (`RM33`, `RM51`, `RM52`, and beyond) plug in with minimal boilerplate and safe schema evolution.

## Critical Scenarios

See [scenarios.md](scenarios.md) for detailed EARS scenarios:
- `SCN.01`: Independent global/project inheritance across worktrees, daemon restarts, and multiple browsers (`FRQ.01`, `FRQ.02`, `FRQ.05`, `NRQ.01`).
- `SCN.02`: Live inheritance updates, explicit empty value preservation, and granular field/namespace reset (`FRQ.02`, `FRQ.03`).
- `SCN.03`: Atomic validation rejection reporting per-field errors without mutating stored settings (`FRQ.04`).
- `SCN.04`: Project deletion cleanup and guard enforcement (`FRQ.05`).
- `SCN.05`: Forward-compatible read tolerance for unknown stored keys and zero-migration namespace extension (`FRQ.06`, `NRQ.01`).

## Open Questions

None. (`proposal.md` `QST.01` is resolved by `FRQ.03`: each registered field explicitly declares `allow_project_override` and `allow_empty`, and updates separate `values` from `reset` so clearing text cannot silently change inheritance.)

## Technical Supplement

No additional technical supplement beyond [architecture.md](architecture.md) and [solution.md](solution.md).

## References

- [proposal.md](proposal.md)
- [RM46 PRD](../web-workbench-git-operations/prd.md)
- [RM33 Problem Statement](../web-workbench-configuration/problem.md)
- [RM51 Proposal](../web-workbench-prompt-suggestions/proposal.md)
- [RM52 Proposal](../web-workbench-chat-title-generation/proposal.md)
