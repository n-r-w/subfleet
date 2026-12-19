# Delivery Plan: One MCP Registration for Delegation and Workflows

Deliver one working installation that meets the [approved requirements and 19 critical scenarios](prd.md), starting from `8bc002f`. The archived specification is historical, not a second contract.

## Key definitions and abbreviations

See the [Subfleet glossary](../../../terms.md) and [workflow terms](terms.md). MCP stands for Model Context Protocol. ACP stands for Agent Client Protocol. CAS means a change succeeds only if the stored revision matches the expected one.

## Delivery Strategy

See [Rollout and Data Migration](solution.md#rollout-and-data-migration).

## Main Changes

Use one stdio registration, derive delegated access from the saved session, keep independent child owners and share standalone runs across external clients. Show the correct initiator and executor throughout operator inspection. Warn about a missing Codex forwarding setting. Give agents actionable results and operators the original evidence, including session write failures and workflow errors in the monitor.

## Entities and Invariants

See [Identity and ownership](solution.md#identity-and-ownership), [First acceptance and continued control](solution.md#first-acceptance-and-continued-control) and [Workflow discovery, ownership and changes](solution.md#workflow-discovery-ownership-and-changes).

## New Folders and Components

See [Stdio entry and transport binding](solution.md#stdio-entry-and-transport-binding), [Configuration and catalog publication](solution.md#configuration-and-catalog-publication), [Operator API and watch](solution.md#operator-api-and-watch) and [Codex forwarding diagnostic](solution.md#codex-forwarding-diagnostic).

## Backward Compatibility

No backward compatibility. See [Rollout and Data Migration](solution.md#rollout-and-data-migration).

## Order of Work

Before code edits, time `task check` on the baseline, record coverage and any existing failures, and confirm the installed generators. Use the [live forwarding observations](prd.md#technical-supplement) as feasibility evidence, not as results for the changed bridge. For each changed behavior, adapt an existing case first where possible, observe the failure, implement the behavior and check it again. Keep tests, affected consumers and usage instructions with each behavior.

1. **Connect once and delegate without workflows.** From `subfleet serve` startup or reload through `subfleet mcp`, verify top-level grants and session-bound access, initialize separate owners, launch and control children through all four drivers. Include the shared catalog, initial storage schema, bridge recovery, admission, task delivery and public test harness needed for this path. Update the operator catalog and its generated contract when removing the role discriminator. Check SCN.01, SCN.05 and SCN.11-15 with workflows disabled: invalid settings, unsupported HTTP, unchanged identity on all HTTP methods, pending versus failed starts, parallel owners, depth two, grant changes, warm and cold continuation, stop, shutdown and restart. Verify the persisted outcomes and the owner's ability to inspect failed starts. Retain the reserved label distinction at both configuration and filter entry points.
2. **Use and recover the right workflows.** With the same binding and role policy, exercise all six tools, both prompt methods and automatic assignment from an actual delegated launch. Update every dependent caller of the removed identity contract together with step 1, without an interim compatibility path. Check SCN.02-07, SCN.10-12, SCN.14-15: top-level hiding, separate bridges for same-role siblings, cross-client standalone continuation, competing retries and CAS changes, immutable progression, exits and replacements, rollback, disablement, re-enablement and daemon recovery. Across all drivers observe the initial assignment, later active ID, unmodified native commands and successful delegated access, not only delivered text. Verify the distinction between caller guidance and operator causes.
3. **Inspect work by its actual initiator.** Use the actual sessions and runs from steps 1-2 to verify the generated Operator API, terminal display and filters together. Include configuration rejection of the reserved role name and successful selection of that label as an initiator. Check SCN.06, SCN.08-11 and SCN.13 across top-level, nested and case-distinct names, linked worktrees, history streams, scoped errors, removed roles and the `w` view. Verify no standalone executor is invented and no session selection is lost. Regenerate and check all affected contracts on the final combined model.
4. **Report unsafe Codex forwarding settings.** Independently of steps 1-3, exercise Codex availability through the operator health response with isolated user configurations. Check SCN.16 for missing, disabled, non-stdio, allowed and missing-forwarding entries, file selection, local structured names and coexistence with a log-only version warning. Confirm the warning does not block use. Verify the combined catalog response after step 3. Include the setup example and troubleshooting symptoms in both user guides.
5. **Verify the installed paths together.** With steps 1-4 integrated, execute SCN.16-17 with the rebuilt binary as described in [Test Strategy](#test-strategy). Check user examples and active documentation against the actual interfaces. Keep the original results as a comparison point for the remaining work.
6. **Keep the first assignment after an uncertain queued send.** Build on the verified command-first path in `f40c6bf`. Exercise SCN.07 through the Pi command inventory, concurrent steering, journal and explicit resume. When a competing queue obscures delivery, preserve the original uncertainty and both failure outcomes without replay. Verify full activation on the next ordinary delivery, then a reference. Check both orders of queue evidence, successful transfer and confirmed overlapping starts.
7. **Correct the remaining Codex warning cases.** Independently of step 6, build on `e97b6d9`. Check the selected file and local allowlist through the two availability responses and operator logs (SCN.16). Include remote-source entries alone and mixed with local entries, a nonlocal registration, and an absolute home with a symlink followed by a parent component. Keep the existing valid, absent, malformed and relative cases and preserve availability. Update the troubleshooting guide.
8. **Separate agent decisions from operator evidence.** With steps 6-7 integrated, exercise MCP calls, previews and failures against the actual daemon. For SCN.10, verify concise agent guidance and the complete unmodified operator result together. Include nested arguments, tool results, recovered batches, errors quoting token-shaped text, original causes in both logging destinations, workflow errors, stored events, live failures and expanded terminal details. Adapt old masking assertions to check preservation rather than deletion. Preserve owner checks, scope, protocol errors, uncertainty and ordinary answers. Update active developer and user documentation.
9. **Diagnose failures in the terminal.** With original diagnostic values available, exercise SCN.18-19 through the generated client and real `sfw` terminal. Check the selected session after a failed write with no journal event. Exercise the error count and details with and without sessions, long messages, scope changes, failed refresh, navigation and return to the same journal. Keep the run view and its controls working (SCN.08-10, SCN.13). Update controls and operator guidance. Complete all combined checks and independent assessments on the resulting installation.

### Delivery Boundaries

UNT.01 is the only delivery. The bridge, daemon, client configuration, tool schemas, database and monitor change together. Steps describe verifiable paths, not separately installable versions. Steps 1-3 share breaking contracts and fixtures; update them in one working tree and verify each path as soon as its consumers build. The independent Codex diagnostic can run in parallel in a separate temporary checkout. No intermediate release or acceptance is needed.

## Overengineering and Overspecification Considerations

Keep the current daemon, CLI, generated Operator contract and public test suite. Reuse the existing controlled backends and bridge launcher. No parallel legacy test suite, permanent live-account dependency, custom migration, extra service or synthetic production entry point. Test data, fixture organization, exact helper names and focused test commands remain local implementation decisions.

## Deliveries

### Unit UNT.01: One registration and durable session context

#### Goal

Meet [FRQ.01-14 and NRQ.01-02](prd.md#requirements) in one local installation. One client registration works at the top level and in a delegated process without a model-supplied session credential.

#### Behavior

An external client manages its children by owner token and can resume a selected standalone run from another client. A delegated caller can use only its session's work and current grants. An operator can identify the immediate initiator, inspect failures and notice missing Codex forwarding. The [critical scenarios](prd.md#critical-scenarios) define the outcomes.

#### Work

Include steps 1-9. Replace the old behavior throughout the command, all runtime consumers, SQLite, TypeSpec and generated artifacts, watch, controlled peers and public scenarios. Keep `README.md`, `docs/operation.md`, `docs/mcp-contract.md`, `docs/examples/`, the architecture, glossaries, roadmap and active feature documents consistent. Keep historical material in `outdated/` separate. Preserve unrelated edits and previous local commits. Record the verified change in local Git history only; do not publish or alter any installed configuration or existing database.

#### Requirements for the performer

- The identity change requires coordinating Go SDK transport binding, asynchronous first-turn failure and resume, current grants versus durable ownership, SQLite transactions and concurrent workflow updates. These decisions affect one another across real drivers, MCP and the operator views. Verification needs Go race tests, public JSONC cases, controlled CLI peers, protocol and terminal inspection, TypeSpec generation and documentation of client-visible behavior.
- The Codex diagnostic requires local TOML decoding, correct backend settings precedence, preserving independent diagnostic causes and isolating user files in tests. It uses existing availability reporting; no change to the shared driver contract is necessary.
- The remaining delivery corrections require distinguishing queue insertion, native delivery and durable acceptance, and checking actual local configuration semantics. The operator work requires following original and derived information across MCP, storage, logs and terminal display. The monitor must handle independent refresh results and shared navigation without losing journal state.
- Live verification requires isolated process and network contexts, checking the actual child environment and distinguishing session startup from MCP authorization. The combined assessments need independent expertise in runtime behavior and Go code quality, respectively.

#### Verification

Use the checks in each numbered step and [Test Strategy](#test-strategy). Verify the first acceptance transaction, failed reservations, ownership and workflow transitions through the public outcomes and their persisted effects. Verify generated contract consistency and terminal behavior against the same state. Keep CLI compatibility observations separate from proof of the daemon's authorization rules.

#### Exit criteria

All scenarios have supporting evidence at their stated level. Any remaining limitation requires an explicit decision before treating its scenario as covered. Current checks and both independent assessments cover the cumulative change, including local commits and new files. The final executable is available at `bin/subfleet`. No user settings, existing state or remote Git references are changed by delivery.

#### Relation

Edits: steps 1-3 share identity types, storage, generated files and public fixtures. The isolated work in step 4 owns the Codex diagnostic, dependency declaration and its dedicated checks. Coordinate the Codex user documentation with the broader registration rewrite to avoid competing edits. Integrate before step 5. Steps 6 and 7 can use separate working copies. Integrate in order. Step 8 uses the corrected outcomes of both; step 9 uses the resulting operator evidence. Keep changes to the common user guide sequential.

Checks: the independent diagnostic can use a controlled executable and a separate temporary state directory. Final generation, formatting, full race and coverage measurements, and building the deliverable run once on the integrated checkout. Do not run competing measurements, generators or writers against the same checkout. Repeat affected checks after corrections.

#### Risks

- HIGH: A missing or changed ID could select the wrong permissions. Check absence, explicit emptiness, malformed values, session mismatch, concurrent sessions and reconnect at the actual bridge boundary.
- HIGH: A failed first write could leave usable work or a resumable conversation. Check pre-acceptance stop, write failure, retained resources and restart before relying on cleanup.
- HIGH: A broader standalone scope could expose delegated runs or apply a retry to the wrong workspace. Check cross-scope reads and mutations, key conflicts and simultaneous changes through independent clients.
- HIGH: An initiator collision could mix operator results. Check rejection, case sensitivity and matching across session, run, history and error views.
- HIGH: Editing error text before storage destroys operator evidence, while returning it directly through MCP discloses irrelevant internal details. Compare both outcomes from the same failure using synthetic data.
- HIGH: Showing a stale or unrelated fault can mislead the operator. Check failed refreshes, journal selection and exact filters, including when a workflow has no session.
- MEDIUM: Starting many more bridge processes could slow the suite. Reuse the shared client executable, isolate state, wait on events and compare measured wall time with the baseline.

## Test Strategy

### Automated and manual evidence

- Use focused unit and integration checks for domain invariants, catalog validation and publication, SDK admission and lifecycle, storage, diagnostic scope and original causes, the Codex availability path and generated operator responses. Use mockgen for changed consumer interfaces. Keep existing end-to-end assertions, including persisted effects, adapting obsolete expectations to equivalent checks of the new contract.
- Exercise the public CLI and MCP tools with `itestkit` and the real daemon. Replace successful direct MCP clients with stdio clients; keep raw HTTP requests for explicit rejection and internal transport checks. Each delegated client uses its own bridge with the global ID observed at the launch boundary, not a token extracted from task text or a parent-local ID. Keep the two-owner, parallel sibling, disabled catalog, interrupted launch, worktree and restart cases. Use controlled backends, isolated SQLite state and event-driven waits. Do not contact a model.
- Check tool names, input schemas, behavior, run IDs and authorization, never mutable descriptions, guidance or prompt wording. Review text, setup examples and troubleshooting manually. Use only synthetic token values in diagnostic probes. Verify that only data appropriate to the caller is returned, without relying on fixed advice wording. Check that internal HTTP usage, the archived feature documents and deliberate negative cases are not mistaken for supported public registration paths.

### Live CLI verification

Use isolated disposable state and one global stdio entry per client pointing to the rebuilt `subfleet mcp`. Keep the actual user configuration unchanged and external networking disabled. Follow the [Antigravity authentication rule](../../../../AGENTS.md#antigravity-authentication). If isolation would require separate access to the token file, stop that check. Do not submit a prompt to a model. Observe the actual child process and the daemon's results separately. An absent child is not a successful forwarding check.

- For Antigravity 1.5.30 exercise both ACP with no client-supplied MCP entries and interactive `agy` through tmux, including native resume. For Pi 1.10.0 exercise RPC with its configured MCP wrapper and fresh discovery. Check the external launch and two delegated processes with different global IDs. Use deterministic controlled sessions for the corresponding authorization and resume checks without provider calls.
- For Codex **0.177.4** use the same `[mcp_servers.subfleet]` entry with `env_vars = ["SUBFLEET_SESSION_ID"]`. Verify that an absent host variable is absent in the bridge, not an empty string, and external work succeeds. Verify exact forwarding for two nonempty delegated IDs. Separately observe the refusal for an explicitly empty value. Omit the allowlist entry in a disposable configuration and confirm loss of the variable and the operator warning.
- Report versions, launch modes, what was observed and what was not exercised. A CLI environment check alone does not establish a successful tool call, and a mock peer alone does not establish vendor forwarding. If a necessary live path is blocked, stop at that boundary and report it rather than changing credentials or enabling model traffic.

### Combined checks and independent verification

Regenerate TypeSpec/OpenAPI and Go outputs with the installed pinned generators and verify reproducibility. Run `task fmt`, inspect `task fix_dry_run` and apply applicable fixes, then `task lint`, `task test`, `task check` and `task build`. Record combined coverage, race results and skipped cases. Compare `task check` wall time under equivalent conditions; remove or justify any increase above 10%. Verify the final binary and `sfw` launcher. Check the final diff, documentation links and remaining references to obsolete behavior.

Use deterministic checks before relying on each intermediate result. Where they leave a material behavior gap, obtain an independent assessment first, always for risks of serious harm. On the integrated version, first assess end-to-end behavior independently from each entry point through unchanged dependencies and persisted effects. Resolve findings. Then have a different independent reviewer assess the resulting production code, generated contracts, tests, comments and documentation against the design and project rules. Both assessments cover the cumulative changes from `8bc002f`, including new files and local commits but excluding unrelated changes. Neither reviewer authors the changes. Recheck affected behavior, quality and integration after corrections.

## Dependencies and Resourcing

Use Go 1.27.5, Task, Git, the installed Node 24 and pinned TypeSpec and Go generators, SQLite, tmux and the installed local clients. The Codex file check promotes the already pinned TOML module to a direct dependency without a version change. No new package installation is needed for generation in this checkout.

## Project Definition of Done

One local commit or a coherent set of local commits contains the accepted implementation, documentation and tests. The checked build is available locally. Setup, recovery, role grants and operator visibility match the delivered contracts. Final acceptance covers the whole unit.

## Assumptions

No unresolved feasibility assumptions. The client prerequisite and limits of earlier live evidence are recorded in the [requirements](prd.md#technical-supplement).

## Open Questions

None.

## Standards Deviations

The personal operator's diagnostic records retain original values, including credentials when present in errors and recorded tools. This is an explicit exception to general credential filtering, not authorization to expose internal diagnostics through MCP.

## References

- [Problem](problem.md), [requirements](prd.md) and [technical solution](solution.md)
- [Project checks](../../../../Taskfile.yml)
