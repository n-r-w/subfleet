# RM50: Shared settings in SQLite

## Definitions

- **Global setting:** an owner preference shared across projects and browsers connected to this daemon.
- **Project override:** a value for one registered project, shared by its main checkout and worktrees.
- **Effective value:** the value used after resolving the applicable defaults and overrides.

## Context and Problem

Subfleet already stores a [setup script per project](../web-workbench-worktrees/prd.md) in a [dedicated project column](../../../../internal/repository/workspace/projects.go). Git writing preferences introduce a different need: an owner may want the same defaults in most repositories, but a different commit convention in one company's projects. Implementing storage, fallback and reset independently for each feature risks inconsistent results across settings screens and the actions that use them.

## Goal

Provide one way to persist and resolve global and project settings without making each feature design its own storage or requiring the full Workbench configuration editor first.

## Affected Scenarios

- [RM46](../web-workbench-git-operations/proposal.md#writing-preferences): generate commit and review text using the selected project's conventions.
- [RM33](../web-workbench-configuration/problem.md#desired-state): inspect, edit and reset persistent preferences alongside file configuration and browser preferences.

## Scope and Non-Scope

The scope excludes overrides of daemon configuration, browser-local preferences, Git working state and generated drafts. Existing project data such as setup scripts does not need to migrate as part of this task. Feature-specific controls and writing policies belong to the consuming features.

## Requirements

### Functional Requirements

- [X] FRQ.01: Provide shared SQLite settings independently of RM33 and RM46. Both features use this mechanism for their database-backed preferences. Neither needs a separate store.
- [ ] FRQ.02: Resolve each inheritable setting independently: explicit project value, then global value, then built-in default. A global edit affects only projects inheriting that setting. Do not copy defaults into projects.
- [ ] FRQ.03: Distinguish an explicit value from inheritance. Show the effective value and its source. Reset removes only the selected override; resetting a global value restores the built-in default.
- [ ] FRQ.04: Validate changes against the owning feature's rules before saving. Report invalid input without changing the last valid settings or unrelated preferences.

### Non-Functional Requirements

- [ ] NRQ.01: Settings survive daemon restarts and are consistent across browsers. Adding an ordinary preference within an existing scope should not require a new table or column.

## Justification of Requirements

FRQ.01 and NRQ.01 prevent each feature from introducing its own persistence conventions. FRQ.02 and FRQ.03 allow a company-specific exception without losing other shared defaults. FRQ.04 keeps a failed edit from disrupting other features.

## Critical Scenarios

- SCN.01 (FRQ.01, FRQ.02, NRQ.01): Set global commit and review instructions. Override only commit instructions in project A. After restarting and opening another browser, A's worktrees use its commit instructions and the global review instructions. Project B uses both global values. Generation and the settings view agree.
- SCN.02 (FRQ.02, FRQ.03): Change both global values. A inherits only the new review instructions. Reset its commit override: A now uses the latest global commit instructions. Reset the global commit value: both projects use the built-in commit default.
- SCN.03 (FRQ.04): Submit a value rejected by its feature. The editor identifies the invalid setting; subsequent reads and operations still use the previous values.

## Open Questions

- QST.01 (MEDIUM): For each consuming feature, which values allow project overrides, and is an empty value meaningful? Define this before building its editor so clearing text cannot silently change inheritance. RM46 supplies the first example; its exact writing policy is still open.

## Technical Supplement

Candidate, not a settled schema: store a JSON document per scope and feature namespace, for example `git.commit` or `git.review`. Keep typed decoding, defaults and validation with the feature. Share persistence and resolution, not an unrestricted key-value API. Persist explicit values only, including valid `false` or empty values. Identify projects by their registered identity, not a worktree path.

## References

See the linked feature scenarios and existing project storage above.
