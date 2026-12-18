# Idea: Minimally Sufficient MCP Tool Descriptions, Input Schemas, Annotations, and Companion Guidance

## Definitions

See [problem.md](problem.md#key-definitions-and-abbreviations), [docs/terms.md](../../../terms.md), and [docs/mcp-contract.md](../../../mcp-contract.md).

## Context and Problem

Full problem statement and evidence: [problem.md](problem.md) (`ISS.07`).

## Goal

Make Subfleet's entire MCP tool surface and companion agent-facing texts minimally sufficient, environment-neutral across all caller modes (external standalone, hook-managed, delegated, managed chat), and accurate to runtime behavior, while exposing standard JSON Schema constraints and MCP `ToolAnnotations` for clients and structured tool callers.

## Affected Scenarios

- Parallel delegation with `subagent_wait` in `mode: "all"` and `mode: "any"`, including timeouts and reading already-finished sessions.
- Multi-turn delegation with `subagent_start`, `subagent_send` (on `idle`, `suspended`, and `running` sessions), `subagent_status`, and `subagent_stop`.
- Session initialization via `init` in external standalone, delegated, and managed-chat sessions, and hook-managed sessions where discovery tools are hidden.
- Workflow lifecycle operations (`workflow_list`, `workflow_activate` start and replacement, `workflow_find` with and without `cwd`, `workflow_inspect`, `workflow_transition`, `workflow_exit`) and MCP workflow previews (`prompts/get`).
- Client permission handling and tool classification via MCP `ToolAnnotations`.

## Scope and Non-Scope

**In scope:**
- Revising MCP tool and input parameter descriptions for all 13 registered tools (including the managed-chat `init` override) to be minimally sufficient and free of broken discovery-tool references, unobservable conditions, and unmarked closed lists.
- Updating companion agent-facing texts (`prompts/get`, controller error messages referencing hidden discovery tools, and external `SessionStart` hook token rules) so they align with the updated tool contracts.
- Adding JSON Schema constraints to `subagent_wait`'s `inputSchema` (and updating validation tests affected by SDK-level validation routing).
- Adding MCP `ToolAnnotations` (`readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`) to all 13 tools (including the managed-chat `init` override).
- Updating [docs/mcp-contract.md](../../../mcp-contract.md) so documented descriptions, parameter contracts, and `subagent_wait` semantics stay aligned with the implementation.

**Out of scope:**
- Changing runtime behavior of delegation execution, `subagent_wait` observation, session resumption, or workflow state transitions.
- Adding field descriptions or custom non-nullable overrides to `outputSchema`.
- Resolving unrelated out-of-scope defects noted in [problem.md](problem.md#problem-boundary) (except fixing the adjacent `mcp-contract.md` wording if touched in the same section).
- Adding tests that assert exact mutable wording of descriptions or prompts (keep verification aligned with repository testing rules: verify schemas, annotations, availability, and behavior in automated tests, and review wording manually).

## Requirements

### Functional Requirements

- [ ] FRQ.01: `subagent_wait` and its `mode` and `session_ids` descriptions must state that already-finished sessions return immediately, `mode: "any"` returns as soon as at least one session finishes and may return multiple finished results, and callers must pass only remaining `session_ids` after either a timeout or a `mode: "any"` return.
- [X] FRQ.02: All non-discovery MCP tool parameter descriptions, `prompts/get` standalone guidance, controller tool-error advice, and external `SessionStart` hook rules must avoid requiring or naming hidden discovery tools (`init`, `subagent_list`, `workflow_list`) in ways that break under `--managed-by-hooks` or conflict with zero-argument `workflow_list`.
- [ ] FRQ.03: `subagent_send` must state that it sends follow-ups in the background to `idle`, `suspended`, or `running` sessions, that callers use `subagent_wait` for the new result, and that lost-response retry caution applies to the message rather than the call response.
- [ ] FRQ.04: Ordinary `init` must explain that calling `init` again creates a separate session without access to earlier subagents or workflow runs, remove redundant cross-tool tutorials and empty-array commentary, align token guidance with tools that accept `orchestrator_token`, and clarify `init.cwd` omission in delegated and managed sessions. Managed `init` must replace `"Repeat to rediscover this task."` with accurate catalog-refresh wording.
- [ ] FRQ.05: `subagent_status` must clarify that it returns summary status and outcome without subagent response text and direct callers to `subagent_wait` for results; `subagent_start` and `subagent_stop` must disambiguate lost call responses from task results, clarify `subagent_start.cwd` (existing directory) and `subagent_start.description` (status summary not sent to the subagent), and clarify `subagent_stop` outcome-only output and continuation without relying on an unobservable resumability flag.
- [ ] FRQ.06: `workflow_find` must state that it returns active runs without `revision` or instructions and that `cwd` is an exact directory filter for non-delegated runs; `workflow_activate` must specify inspecting the original `run_id` when replacement is uncertain, make both replacement and delegated `cwd` omission explicit, state that omitting `description` on replacement preserves the existing description, and use consistent `non-delegated` / `delegated subagent` terminology across all `workflow_*` parameters; `workflow_inspect` must align on `"transitions"` instead of `"allowed moves"`; `session_id`, `session_ids`, and `run_id` descriptions must avoid unmarked closed source lists.
- [X] FRQ.07: `subagent_wait`'s `inputSchema` must include machine-readable JSON Schema constraints (`enum: ["all", "any"]` and `default: "all"` on `mode`, `default: 1800` on `timeout_seconds`, plus `minItems: 1` and `exclusiveMinimum: 0` subject to `QST.01`), with affected validation error tests updated for SDK-level validation routing.
- [X] FRQ.08: All 13 registered MCP tools (including the managed-chat `init` override) must expose accurate MCP `ToolAnnotations` (`readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`) reflecting their actual state-modification semantics.
- [ ] FRQ.09: [docs/mcp-contract.md](../../../mcp-contract.md) must be updated to match the revised tool descriptions, parameter schemas, and `subagent_wait` semantics.

### Non-Functional Requirements

- [ ] NRQ.01: Every revised tool and parameter description must be concise and minimally sufficient: plain English, consistent terminology across sibling tools, no parenthetical clutter or redundant restatement of runtime errors or sibling tool descriptions, and no unobservable preconditions.
- [ ] NRQ.02: Automated tests must verify tool availability, parameter schemas, `ToolAnnotations`, and runtime/validation behavior without asserting exact prose wording of tool descriptions or prompt guidance.

## Justification of Requirements

- `FRQ.01` closes `PRM.01` (`PRB.01`, `PRB.02`).
- `FRQ.02` closes `PRM.02` (`PRB.03`, `PRB.04`) and `PRM.06` (`PRB.14`).
- `FRQ.03` closes `PRM.03` (`PRB.05`).
- `FRQ.04` closes `PRM.04` (`PRB.06`, `PRB.07`).
- `FRQ.05` closes `PRM.05` (`PRB.08`, `PRB.09`).
- `FRQ.06` closes `PRM.05` (`PRB.10`, `PRB.11`).
- `FRQ.07` closes `PRM.06` (`PRB.12`).
- `FRQ.08` closes `PRM.06` (`PRB.13`).
- `FRQ.09`, `NRQ.01`, and `NRQ.02` keep documentation aligned and preserve maintainability and minimal sufficiency.
- Omitted from scope by proportionality: `outputSchema` field descriptions/nullability rewrites, `minLength: 1` on free-text string parameters (would replace specific controller blank-field errors with the generic SDK schema error), `init` token-privacy warnings (transport binding already prevents cross-session token reuse), `timeout_seconds` ~292-year upper bound, sole-ground explicit-pass allowance, and workflow revisit/final-stage guidance (already returned inline in `guidance`).

## Critical Scenarios

- SCN.01 (`FRQ.01`, `FRQ.07`): In `tools/list`, `subagent_wait` exposes `mode` with `enum: ["all", "any"]` and `default: "all"`, `timeout_seconds` with `default: 1800` (and `minItems: 1` / `exclusiveMinimum: 0` if selected in `QST.01`). An agent inspecting the tool schema sees that already-finished sessions return immediately, `mode: "any"` may return multiple finished results, and follow-up waits after timeout or `mode: "any"` must pass only remaining `session_ids`.
- SCN.02 (`FRQ.02`, `FRQ.04`): In a hook-managed session (`--managed-by-hooks`), `tools/list` hides `init`, `subagent_list`, and `workflow_list`; none of the 10 visible tools, `prompts/get` responses, or validation/rejection errors require calling a hidden tool. In a non-hook session with hooks enabled, the `SessionStart` token rule does not instruct passing `orchestrator_token` to `workflow_list`.
- SCN.03 (`FRQ.04`, `FRQ.08`): In a managed chat, `tools/list` serves the managed `init` description and `readOnlyHint: true` annotation, whereas an external standalone client receives the ordinary `init` description (warning about separate-session isolation on repeat calls) and `readOnlyHint: false`, `destructiveHint: false`, `idempotentHint: false`.
- SCN.04 (`FRQ.08`): For every caller mode, `tools/list` includes `ToolAnnotations` where the 6 read-only tools (`subagent_list`, `subagent_status`, `subagent_wait`, `workflow_list`, `workflow_find`, `workflow_inspect`) set `readOnlyHint: true` and `openWorldHint: false`, while state-changing tools carry their corresponding non-read-only hints.
- SCN.05 (`FRQ.07`, `NRQ.02`): Calling `subagent_wait` with an invalid `mode` (or empty `session_ids` / non-positive `timeout_seconds` if constrained in schema) is rejected cleanly by SDK schema validation and mapped through `presentSDKToolErrors`, with unit and integration tests passing under `task check`.
- `FRQ.03`, `FRQ.05`, `FRQ.06`, `FRQ.09`, `NRQ.01`: no wording-assertion test scenario per `NRQ.02`; verified by manual inspection of live `tools/list` output and [docs/mcp-contract.md](../../../mcp-contract.md) against runtime behavior.

## Open Questions

### QST.01: Include `minItems: 1` and `exclusiveMinimum: 0` alongside `enum` and `default` in `waitInputSchema`
- Purpose: Decide whether `FRQ.07` constrains only `mode` (`enum` + `default`) and `timeout_seconds` (`default`), or also moves empty `session_ids` (`minItems: 1`) and non-positive `timeout_seconds` (`exclusiveMinimum: 0`) into JSON Schema.
- Impact: MEDIUM. Moving `minItems: 1` and `exclusiveMinimum: 0` into `waitInputSchema` makes all three constraints machine-readable in `tools/list`, at the cost of replacing specific controller messages (`session_ids must not be empty`, `timeout_seconds is out of range...`) with the generic `presentSDKToolErrors` message (`For subagent_wait, supply all required arguments, match the listed types and omit extra arguments.`) and updating existing tests asserting those messages.
- Expected answer: Confirmation of full schema constraints (`enum` + `default` + `minItems` + `exclusiveMinimum`) vs `enum` + `default` only.
- Done so far: Verified validation pipeline (`SDK` -> `presentSDKToolErrors` -> `waitInput.validate()`).

### QST.02: Final review of proposed English wording and `ToolAnnotations` matrix
- Purpose: Confirm the exact English descriptions in the Technical Supplement and the per-tool `ToolAnnotations` values before code edits start.
- Impact: LOW. Allows implementing all edits in one clean pass without rework.
- Expected answer: Approval or edits to any specific strings or annotation flags in the Technical Supplement.
- Done so far: Audited every tool, parameter, companion text, and SDK `ToolAnnotations` field against runtime code.

## Technical Supplement

### 1. Proposed MCP tool and parameter descriptions

All strings below are proposed drop-in English replacements verified against current runtime code in `internal/controller/mcp/`. Tools/parameters omitted from the change list are already minimally sufficient (`subagent_list` tool description, `subagent_start.prompt`, `subagent_send.message`, `subagent_wait.timeout_seconds` prose, `workflow_list` tool description, `workflow_transition` tool description and `revision`/`to`/`ground`/`basis`, `workflow_exit` tool description and `revision`/`reason`).

| File & symbol | Current | Proposed |
|---|---|---|
| `service.go:41-47` (`init` ordinary) | `"Call once per conversation to initialize your Subfleet session for subagents and standalone workflows. Returns orchestrator_token together with the subagents and workflows currently available to you (empty arrays when none are available or permitted), so you do not need to call subagent_list or workflow_list right after init. Pass orchestrator_token to subagent_* tools and standalone workflow_* tools; use subagent_start to assign a task, subagent_wait to get its answer, and workflow_activate to run a workflow."` | `"Initialize your Subfleet session and return orchestrator_token with your currently available subagents and workflows, so you do not need to call subagent_list or workflow_list afterward. Reuse orchestrator_token for subagent_* and non-delegated workflow_* calls that accept it; calling init again creates a separate session that cannot access earlier subagents or workflow runs."` |
| `service.go:90` (`init.cwd`) | `"Optional absolute working directory of the caller workspace for standalone sessions."` | `"Optional absolute workspace directory for external standalone sessions; omit in delegated or managed sessions."` |
| `prompts.go:93-94` (`init` managed override) | `"Get your current Subfleet catalogs and orchestrator_token. Repeat to rediscover this task. Where available, recover existing work with subagent_status and workflow_find using this token."` | `"Return your orchestrator_token and currently available subagents and workflows. Safe to call again to refresh catalogs without losing access to existing work. Pass orchestrator_token to subagent_* and workflow_* calls that accept it; where available, use subagent_status or workflow_find to recover existing work."` |
| `discovery.go:20`, `turns.go:50,81` (`subagent_*.orchestrator_token`) | `"Token returned by init."` | `"Orchestrator token from init or session context."` |
| `turns.go:22-23` (`subagent_start`) | `"Start a subagent on a task in the background and return its session_id. If the result is lost, check subagent_status before starting the same work again."` | `"Start a subagent on a task in the background and return its session_id. If this call's response is lost, call subagent_status without session_id before retrying to avoid duplicate sessions."` |
| `turns.go:35` (`subagent_start.subagent`) | `"Name from subagent_list."` | `"Name of an available subagent."` |
| `turns.go:37` (`subagent_start.cwd`) | `"Absolute path to the directory where the subagent should work."` | `"Absolute path to an existing directory where the subagent should work."` |
| `turns.go:38` (`subagent_start.description`) | `"Describe the task in one short sentence."` | `"Short task summary shown in subagent_status (not sent to the subagent)."` |
| `controls.go:14-15` (`subagent_send`) | `"Send a follow-up message to the subagent in an existing session. If the result is lost, repeat only if you can confirm the message was not processed."` | `"Send a follow-up message to an idle, suspended, or running session in the background; use subagent_wait for the new result. If this call's response is lost, repeat only if you can confirm the message was not processed."` |
| `controls.go:23` (`subagent_send`/`subagent_stop` `session_id`) | `"Session ID returned by subagent_start."` | `"ID of a subagent session under this orchestrator_token."` |
| `controls.go:16-17` (`subagent_stop`) | `"Stop work in a subagent session. If the result is lost, check subagent_status. Use subagent_send to continue a resumable session."` | `"Stop work in a subagent session and return its outcome without response text. If this call's response is lost, check subagent_status. Stopped sessions remain available for follow-ups with subagent_send unless an error prevented clean release."` |
| `turns.go:24` (`subagent_status`) | `"Show the status of one subagent session or list all your sessions."` | `"Show summary status and outcome for one session or all your sessions. Does not return subagent responses; use subagent_wait to wait for and read results."` |
| `turns.go:51` (`subagent_status.session_id`) | `"Session ID returned by subagent_start; omit to list sessions."` | `"ID of a subagent session under this orchestrator_token; omit to list all your sessions."` |
| `turns.go:25-26` (`subagent_wait`) | `"Wait for results from one or more subagents. If timed_out is true, call subagent_wait again for the remaining sessions. Do not poll subagent_status or other tools."` | `"Wait for results from one or more subagents. Already-finished sessions return immediately, so after a timeout or a mode=any return, pass only the remaining session_ids. Do not poll subagent_status or other tools."` |
| `turns.go:82` (`subagent_wait.session_ids`) | `"One or more session IDs returned by subagent_start."` | `"One or more subagent session IDs under this orchestrator_token."` |
| `turns.go:83` (`subagent_wait.mode`) | `"Wait for all results (all, default) or until one is ready (any)."` | `"all (default): wait until every requested session finishes; any: return as soon as at least one is finished (may return multiple finished results)."` |
| `workflows.go:33,49,63` (`workflow_*.orchestrator_token`) | `"Token returned by init. Required for standalone runs; omit for delegated work."` | `"Orchestrator token from init or session context. Required for non-delegated sessions; omit when running as a delegated subagent."` |
| `workflows.go:143-147` (`workflow_activate`) | `"Start a workflow to get a run_id and revision (at most one active run per orchestrator or delegated session). If the result is lost, check workflow_find before starting again. To replace an active run, supply its run_id and revision instead. If replacement is uncertain, call workflow_inspect before retrying."` | `"Start a workflow and return its run_id, revision, and initial stage (at most one active run per orchestrator or delegated session). If a start response is lost, check workflow_find before starting again. To replace an active run, supply its run_id and revision instead; if replacement is uncertain, call workflow_inspect on the original run_id before retrying."` |
| `workflows.go:35` (`workflow_activate.workflow_id`) | `"ID from workflow_list. For replacement, choose a different workflow."` | `"ID of an available workflow. For replacement, choose a different workflow."` |
| `workflows.go:37` (`workflow_activate.cwd`) | `"For a new standalone run use the absolute task directory. Omit otherwise."` | `"Existing absolute task directory for a new non-delegated run; omit when replacing or in delegated subagent sessions."` |
| `workflows.go:39` (`workflow_activate.description`) | `"Optional short description of the task."` | `"Optional short description of the task. When replacing, omit to keep the existing description."` |
| `workflows.go:41` (`workflow_activate.run_id`) | `"Only for replacement: ID of the run to end, from your task, workflow_activate or workflow_find."` | `"Only when replacing an active run: ID of the active run to end."` |
| `workflows.go:42` (`workflow_activate.revision`) | `"Only for replacement: use the latest revision returned for that run."` | `"Only when replacing an active run: latest revision returned for that run."` |
| `workflows.go:148` (`workflow_find`) | `"Find unfinished runs. Choose a run_id explicitly and call workflow_inspect."` | `"List your active workflow runs without revision or instructions; pass a returned run_id to workflow_inspect before acting."` |
| `workflows.go:88` (`workflow_find.cwd`) | `"Optional absolute working directory filter for standalone runs. Omit for delegated work."` | `"Optional exact absolute directory filter for non-delegated runs. Omit to search all directories or when running as a delegated subagent."` |
| `workflows.go:149` (`workflow_inspect`) | `"Get the current revision, full instructions and allowed moves, or check how a run ended."` | `"Get the current revision, full instructions, and available transitions, or check how a run ended."` |
| `workflows.go:50,94` (`workflow_inspect`/`transition`/`exit` `run_id`) | `"Use the run_id from your task, workflow_activate or workflow_find."` | `"ID of the target workflow run (for example, from workflow_activate, workflow_find, or session context)."` |

### 2. Proposed companion text updates (`FRQ.02`)

| File & line | Current | Proposed |
|---|---|---|
| [internal/controller/mcp/prompts.go](../../../../internal/controller/mcp/prompts.go#L173) (`prompts/get` standalone) | `"Supply orchestrator_token (from init) and the absolute task directory as cwd."` | `"Supply orchestrator_token (from init or session context) and the existing absolute task directory as cwd."` |
| [internal/controller/mcp/presentation.go](../../../../internal/controller/mcp/presentation.go#L228) (`invalidToken`) | `"Invalid orchestrator_token. Use the token returned by init."` | `"Invalid orchestrator_token. Use the token from init or session context."` |
| [internal/controller/mcp/presentation.go](../../../../internal/controller/mcp/presentation.go#L230) (`chooseRole`) | `"Choose a subagent from subagent_list."` | `"Choose an available subagent from your catalog."` |
| [internal/controller/mcp/workflow_error.go](../../../../internal/controller/mcp/workflow_error.go#L20) (`forbidden`) | `"Choose a permitted workflow from workflow_list."` | `"Choose a permitted workflow from your available workflows."` |
| [internal/controller/mcp/workflows.go](../../../../internal/controller/mcp/workflows.go#L212) (`missing`) | `"Supply a workflow_id from workflow_list."` | `"Supply an available workflow_id."` |
| [internal/usecase/clienthook/format.go](../../../../internal/usecase/clienthook/format.go#L52) (`rulePassTokenBoth`) | `"Pass the value of <orchestrator_token> to workflow_* and subagent_* calls."` | `"Pass the value of <orchestrator_token> to subagent_* and workflow_* calls that accept it."` |
| [internal/usecase/clienthook/format.go](../../../../internal/usecase/clienthook/format.go#L53) (`rulePassTokenWf`) | `"Pass the value of <orchestrator_token> to workflow_* calls."` | `"Pass the value of <orchestrator_token> to workflow_* calls that accept it."` |

### 3. `subagent_wait` JSON Schema constraints (`FRQ.07`)

In `waitInputSchema` ([internal/controller/mcp/turns.go](../../../../internal/controller/mcp/turns.go#L78-L86)):
- `mode`: add `"enum": ["all", "any"]` and `"default": "all"`.
- `timeout_seconds`: add `"default": 1800` (and `"exclusiveMinimum": 0` if confirmed in `QST.01`).
- `session_ids`: add `"minItems": 1` if confirmed in `QST.01`.
- Keep runtime validation in `waitInput.validate()` ([internal/controller/mcp/turns.go](../../../../internal/controller/mcp/turns.go#L231-L266)) as defense-in-depth (still required for blank IDs and `MaxInt64` overflow), and update unit/integration tests that expect specific error strings for cases now intercepted by SDK schema validation via `presentSDKToolErrors` ([internal/controller/mcp/presentation.go](../../../../internal/controller/mcp/presentation.go#L93-L103)).

### 4. Proposed MCP `ToolAnnotations` matrix (`FRQ.08`)

Uses `github.com/modelcontextprotocol/go-sdk/mcp.ToolAnnotations`. Per the MCP specification, `DestructiveHint` and `IdempotentHint` apply only when `ReadOnlyHint == false` (left `nil`/`false` on read-only tools).

| Tool | `ReadOnlyHint` | `DestructiveHint` | `IdempotentHint` | `OpenWorldHint` | Notes |
|---|---|---|---|---|---|
| `init` (ordinary) | `false` | `false` | `false` | `false` | Creates a new persisted orchestrator row on each call (additive, non-idempotent). |
| `init` (managed override) | `true` | `nil` | `false` | `false` | Per-list copy in `prompts.go:92-98`; reuses bound owner and reads catalogs only. |
| `subagent_list` | `true` | `nil` | `false` | `false` | Reads current permitted/available roles. |
| `subagent_start` | `false` | `true` | `false` | `true` | Starts a new subagent process that can modify files/external state. |
| `subagent_send` | `false` | `true` | `false` | `true` | Submits a follow-up prompt to a subagent that can modify files/external state. |
| `subagent_status` | `true` | `nil` | `false` | `false` | Reads owner-scoped session summaries only. |
| `subagent_wait` | `true` | `nil` | `false` | `false` | Non-consuming observation of settled results. |
| `subagent_stop` | `false` | `true` | `true` | `false` | Interrupts active work and releases runtime; repeating on a stopped session has no extra effect. |
| `workflow_list` | `true` | `nil` | `false` | `false` | Lists permitted workflow definitions. |
| `workflow_activate` | `false` | `true` | `false` | `false` | Creates a run or permanently replaces an active run. |
| `workflow_find` | `true` | `nil` | `false` | `false` | Lists active workflow run summaries. |
| `workflow_inspect` | `true` | `nil` | `false` | `false` | Reads current stage or closed status of a run. |
| `workflow_transition` | `false` | `false` | `false` | `false` | Advances or rewinds tracked stage guarded by `revision` (inspect before retry on uncertainty). |
| `workflow_exit` | `false` | `true` | `false` | `false` | Permanently closes a workflow run. |

## References

- [problem.md](problem.md) - Problem statement and primary-source evidence for `ISS.07`.
- [docs/mcp-contract.md](../../../mcp-contract.md) - Public MCP contract documentation to synchronize.
- [internal/controller/mcp/](../../../../internal/controller/mcp/) - MCP server registration, tool schemas, prompts, and error presentation.
- [internal/usecase/clienthook/format.go](../../../../internal/usecase/clienthook/format.go) - `SessionStart` and restore hook rule templates.
