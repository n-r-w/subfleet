# Problem Statement

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `operator`), see [docs/terms.md](../../../terms.md). Feature-specific definitions (`global setting`, `project override`, `effective value`, `namespace`, `setting source`) are recorded in [terms.md](terms.md).

## Context

Subfleet currently persists two feature-specific project preferences (`setup_script` and `memory_excluded`) in dedicated columns on the `projects` table in `subfleet.db`, while browser-local UI preferences (`Queue` / `Steer`, theme) live in `localStorage` and daemon configuration lives in `config.yaml`.

Upcoming and in-progress features such as [RM46](../web-workbench-git-operations/prd.md) (commit and MR/PR writing preferences), [RM33](../web-workbench-configuration/problem.md) (unified Workbench settings editor), [RM51](../web-workbench-prompt-suggestions/proposal.md), and [RM52](../web-workbench-chat-title-generation/proposal.md) require durable preferences that apply globally across all browsers connected to the daemon while allowing independent per-project overrides across a project's main checkout and linked worktrees.

## Observed Problem

- PRM.01: Subfleet has no shared persistence or inheritance mechanism for global and project-scoped operator preferences, forcing each feature to invent ad-hoc SQLite columns, fallback rules, and reset semantics.
  - PRB.01: Operators cannot configure default preferences once and override individual fields for specific projects without duplicating settings across worktrees or browsers. Scenario: An operator wants global Git commit and review drafting instructions across repositories, but needs a company-specific commit convention for one project's main checkout and all its worktrees. Step where it breaks: Neither global database preferences nor per-field project inheritance exists, so the feature would either hardcode global defaults in YAML or store ad-hoc per-table columns with inconsistent inheritance and reset behavior.
  - PRB.02: Adding new preference-bearing features requires repeated SQLite migrations, bespoke repository code, and separate settings endpoints, creating drift across settings views and consuming use cases.

## Affected Audience

- Subfleet operators who manage global and project-specific preferences across browsers and linked worktrees.
- Feature implementers adding new persistent preferences (`RM46`, `RM33`, `RM51`, `RM52`, and subsequent features).

## Evidence

- [docs/specs/features/shared-settings/proposal.md](proposal.md) captures the shared storage need across `RM46` and `RM33`.
- `internal/repository/sqlite/migrations/024_projects_and_worktrees.sql` and `028_project_memory_exclusion.sql` show one-off columns added per preference (`setup_script`, `memory_excluded`) with divergent empty-value and project-promotion rules.
- `docs/specs/features/web-workbench-prompt-suggestions/proposal.md` and `docs/specs/features/web-workbench-chat-title-generation/proposal.md` both declare direct dependencies on `RM50`.

## Impact

- **HIGH (Extensibility and consistency):** Without a common settings store and inheritance resolver, every preference-bearing feature duplicates persistence, validation, and reset logic and risks inconsistent behavior between settings editors and runtime consumers.

## Current State

- No shared SQLite settings table, namespace registry, or global-to-project inheritance resolver exists.
- Browser-local preferences do not sync across browsers; YAML daemon configuration has no per-project override layer.

## Desired State

Subfleet provides one durable, typed, namespace-based SQLite settings store and inheritance resolver supporting global values, independent per-project field overrides, explicit empty values, per-field reset, and feature-owned validation, so new features can register preferences without new tables or migrations.

## Problem Boundary

Covered:
- Durable storage, resolution, validation, reset, and HTTP exposure for global and registered-project preferences in `subfleet.db`.
- Cleanup of project-scoped settings when a project is deleted.

Not covered:
- Storing overrides of file-backed daemon configuration (`config.yaml`), browser-local UI state, Git working state, or transient drafts.
- Migrating existing `projects.setup_script` or `projects.memory_excluded` columns.
- Building the full `RM33` daemon configuration editor.

## Assumptions

- ASM.01: Registered project keys (`projects.key`, anchored by Git common directory for Git repositories) remain the stable cross-worktree project identity.

## Open Questions

None.
