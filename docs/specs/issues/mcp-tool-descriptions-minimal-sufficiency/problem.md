# Problem Statement

**ISS.07 · Fixed.** Subfleet's MCP tool descriptions, input schemas, missing tool annotations, and companion agent-facing texts (`prompts/get`, tool error advice, and `SessionStart` hook rules) contain behavioral omissions, references to hidden discovery tools, and inconsistencies that cause agent loops, stranded sessions, unnecessary tool calls, and avoidable validation failures.

See [prd.md](prd.md) for the agreed requirements, critical scenarios, and detailed specification supplement.

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `orchestrator`, `subagent`, `session`, `turn`, `workflow`), see [docs/terms.md](../../../terms.md). For the public MCP surface, see [docs/mcp-contract.md](../../../mcp-contract.md).

- **Non-delegated session:** Either an external standalone orchestrator client or an authenticated managed chat session. Both require `orchestrator_token` and `cwd` for `workflow_*` operations that accept them.
- **Delegated session:** A child subagent session bound to its Subfleet session identity at the bridge. It omits `orchestrator_token` and `cwd` on `workflow_*` calls and uses its own `orchestrator_token` only for nested `subagent_*` calls.
- **Hook-managed discovery (`--managed-by-hooks`):** The bridge mode installed by all four official `subfleet setup` client integrations (Claude Code, Codex, Pi, Antigravity), which hides `init`, `subagent_list`, and `workflow_list` from `tools/list` and injects the token and catalogs through session context (`<subfleet>`).
- **MCP `ToolAnnotations`:** Standard optional per-tool metadata hints (`readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`, `title`) exposed in `tools/list` for MCP clients and permission prompts.

## Context

Subfleet exposes 13 MCP tools (7 delegation tools, including a managed-chat description override on `init`, and 6 workflow tools) plus workflow preview prompts (`prompts/list`, `prompts/get`) and client lifecycle hooks. Across MCP clients, agents generally see only each tool's `description`, `inputSchema`, and any injected session context (not `outputSchema` or server documentation). Effective autonomous operation depends on every tool description and schema being minimally sufficient: carrying every runtime boundary an agent cannot infer from responses alone, while omitting redundant text and avoiding references to tools absent from the agent's `tools/list`.

## Observed Problem

- PRM.01: Orchestrators using `subagent_wait` (especially with `mode: "any"`) can loop indefinitely or miss ready results because non-consuming snapshot semantics, multi-result `any` returns, and the remaining-ID rule are undocumented in the tool and `mode` descriptions.
  - PRB.01: An orchestrator starts three subagents (`sf-1`, `sf-2`, `sf-3`) and calls `subagent_wait` with `mode: "any"`. When `sf-1` and `sf-2` both finish, `subagent_wait` returns both entries in `results` without setting `timed_out`. Because the tool description only mentions passing remaining sessions when `timed_out` is `true` and `mode` says `"until one is ready (any)"`, the orchestrator either processes only one entry or calls `subagent_wait` again with all three IDs and receives `sf-1` and `sf-2` immediately in a tight loop.
  - PRB.02: Because `subagent_wait` does not state that already-finished sessions return immediately, agents seeing a completed session in `subagent_status` cannot tell whether `subagent_wait` will immediately read its response or block waiting for a new turn.
- PRM.02: Across 10+ non-discovery tools and companion agent messages, parameter descriptions and error advice direct agents to call `init`, `subagent_list`, or `workflow_list`, even though those tools are hidden in all official hook-managed setups and redundant immediately after `init`.
  - PRB.03: In Claude Code, Codex, Pi, or Antigravity configured via `subfleet setup`, `tools/list` omits `init`, `subagent_list`, and `workflow_list`. Every `subagent_*` and `workflow_*` tool still tells the agent `"Token returned by init."`, `"Name from subagent_list."`, or `"ID from workflow_list."`, and `prompts/get` plus error responses (`Invalid orchestrator_token`, `UnavailableRole`, `ErrWorkflowForbidden`, blank `workflow_id`) instruct the agent to call tools that do not exist in its visible tool list.
  - PRB.04: In manual (non-hook) clients, `init` explicitly advises not to call `subagent_list` or `workflow_list` right away, yet `subagent_start.subagent` and `workflow_activate.workflow_id` still point exclusively to `subagent_list` and `workflow_list`, nudging extra discovery calls.
- PRM.03: Agents calling `subagent_send` lack key operational boundaries: asynchronous return (`{}` plus `subagent_wait`), supported session states (`idle`, `suspended`, `running`), and unambiguous lost-response recovery.
  - PRB.05: An agent calls `subagent_send` expecting either a synchronous answer or failure on a `suspended` or `running` session. Receiving `{}` with no mention of background execution or `subagent_wait` causes confusion; not knowing that `suspended` and `running` sessions accept follow-ups causes agents to spawn redundant fresh sessions via `subagent_start` instead of continuing or steering existing context.
- PRM.04: `init` fails to explain the destructive consequence of repeated calls while overloading its 80-word description with cross-tool duplication, conflicting token guidance for `workflow_list`, and unclear managed-chat wording.
  - PRB.06: An external or delegated orchestrator calls `init` a second time (for example, after context compaction or to refresh catalogs). Subfleet silently creates a new isolated orchestrator with a new token that cannot access any subagents or standalone workflow runs owned by the earlier token.
  - PRB.07: Ordinary `init` tells callers to pass `orchestrator_token` to `"standalone workflow_* tools"` without excluding `workflow_list` (which rejects all arguments), recites usage of `subagent_start`, `subagent_wait`, and `workflow_activate` even when only one tool family is permitted, and leaves `init.cwd` silent on being ignored in delegated and managed sessions. Managed `init` says `"Repeat to rediscover this task."` even though `init` refreshes catalogs rather than returning task content.
- PRM.05: `subagent_status`, `subagent_start`, `subagent_stop`, `workflow_find`, `workflow_activate`, and `workflow_inspect` contain wording ambiguities, unobservable conditions, unmarked closed lists, and missing behavioral caveats that cause wasted calls or failed lookups.
  - PRB.08: `subagent_status` does not state that it omits subagent responses (and that `subagent_wait` reads results); agents reading `subagent_status` first attempt to poll or read answers through it.
  - PRB.09: `subagent_start` and `subagent_stop` say `"If the result is lost"`, blurring a lost MCP call response with a subagent task answer. `subagent_start` omits that `description` is a status label not sent to the subagent, omits that `cwd` must already exist, and omits `without session_id` for duplicate-avoidance checks. `subagent_stop` omits that it returns only `outcome` without response text and references an unobservable `"resumable"` property.
  - PRB.10: `workflow_find` does not warn that `cwd` matches the exact physical directory (not subdirectories or other Git worktrees), even though only one active run is permitted per orchestrator across all directories, nor that `workflow_find` returns summaries without `revision` or stage instructions. A caller filtering by a subdirectory gets `runs: []` and then hits an active-run collision on `workflow_activate`.
  - PRB.11: `workflow_activate` does not specify calling `workflow_inspect` on the original `run_id` when replacement is uncertain, hides both replacement and delegated cases under `"Omit otherwise"` on `cwd`, omits that omitting `description` on replacement preserves the existing description, and uses `"standalone"` wording that leaves managed-chat callers unsure whether it applies to them. `workflow_inspect` uses `"allowed moves"` instead of `"transitions"` (`stage.transitions`), and `session_id` / `run_id` parameters present unmarked closed source lists that omit restored session context and replacement `successor_id`.
- PRM.06: Machine-readable JSON Schema constraints (`enum`, `default`, `minItems`, `exclusiveMinimum`) and MCP `ToolAnnotations` are missing from `tools/list`, and the external `SessionStart` hook conflicts with `workflow_list`.
  - PRB.12: `subagent_wait` declares `mode` as an unconstrained string (`{"type":"string"}`), `session_ids` without `minItems`, and `timeout_seconds` without `default` or `exclusiveMinimum`, depriving structured tool-call decoders of schema-level enforcement and defaults.
  - PRB.13: All 13 tools omit MCP `ToolAnnotations`, causing MCP clients to treat all 6 read-only tools (`subagent_list`, `subagent_status`, `subagent_wait`, `workflow_list`, `workflow_find`, `workflow_inspect`) as potentially state-changing and destructive by default.
  - PRB.14: In external sessions with hooks enabled without `--managed-by-hooks`, the `SessionStart` hook instructs `"Pass the value of <orchestrator_token> to workflow_* ... calls."`, directly contradicting `workflow_list`'s zero-argument schema (`workflow_list takes no arguments.`).

## Affected Audience

- Top-level and nested orchestrator agents using Subfleet across all caller modes (external standalone, hook-managed, delegated, and managed chat).
- Operators and developers connecting manual or third-party MCP clients that rely on `tools/list` schemas and `ToolAnnotations` for permission handling and tool selection.

## Evidence

Verified against the local `master` checkout (`d292c6e`) and live SDK `tools/list` schema output (protocol `2025-11-25`):

1. **`subagent_wait` snapshot and `any` behavior (`PRM.01`, `PRM.06`)**:
   - [internal/usecase/status/read.go](../../../../internal/usecase/status/read.go#L49-L65) and [lines 114-129](../../../../internal/usecase/status/read.go#L114-L129): `observeBatch` collects every view with `Outcome.IsSome()`, and `req.Any && len(results) > 0` returns all ready entries immediately without consuming them or setting `TimedOut`.
   - [internal/controller/mcp/turns.go](../../../../internal/controller/mcp/turns.go#L25-L26) and [lines 78-86](../../../../internal/controller/mcp/turns.go#L78-L86): `waitDescription` mentions remaining sessions only for `timed_out`, `mode` says `"until one is ready (any)"`, and `waitInputSchema` omits `enum`, `default`, `minItems`, and `exclusiveMinimum`.
2. **Hidden discovery tools vs parameter and error references (`PRM.02`, `PRM.06`)**:
   - [internal/controller/mcp/prompts.go](../../../../internal/controller/mcp/prompts.go#L84-L102): `filterTools` hides `init`, `subagent_list`, and `workflow_list` whenever `hideDiscovery` (`--managed-by-hooks`) is true. All four `subfleet setup` implementations enable hook-managed discovery.
   - References to `init`, `subagent_list`, and `workflow_list` appear in [internal/controller/mcp/discovery.go](../../../../internal/controller/mcp/discovery.go#L20), [internal/controller/mcp/turns.go](../../../../internal/controller/mcp/turns.go#L35), [line 50](../../../../internal/controller/mcp/turns.go#L50), [line 81](../../../../internal/controller/mcp/turns.go#L81), [internal/controller/mcp/workflows.go](../../../../internal/controller/mcp/workflows.go#L33-L35), [line 49](../../../../internal/controller/mcp/workflows.go#L49), [line 63](../../../../internal/controller/mcp/workflows.go#L63), [line 212](../../../../internal/controller/mcp/workflows.go#L212), [internal/controller/mcp/prompts.go](../../../../internal/controller/mcp/prompts.go#L173), [internal/controller/mcp/presentation.go](../../../../internal/controller/mcp/presentation.go#L228-L230), and [internal/controller/mcp/workflow_error.go](../../../../internal/controller/mcp/workflow_error.go#L20).
   - [internal/usecase/clienthook/format.go](../../../../internal/usecase/clienthook/format.go#L52-L53): external hook rules tell callers to pass `<orchestrator_token>` to `workflow_*` calls without accounting for zero-argument `workflow_list` ([internal/controller/mcp/workflows.go](../../../../internal/controller/mcp/workflows.go#L189-L194)).
3. **`subagent_send`, `subagent_start`, `subagent_status`, `subagent_stop`, and `init` (`PRM.03`, `PRM.04`, `PRM.05`)**:
   - [internal/controller/mcp/controls.go](../../../../internal/controller/mcp/controls.go#L14-L30), [internal/usecase/execution/runtime.go](../../../../internal/usecase/execution/runtime.go#L114-L136), [internal/usecase/execution/steering.go](../../../../internal/usecase/execution/steering.go#L10-L57), and [internal/domain/execution/turn.go](../../../../internal/domain/execution/turn.go#L142-L168): verify async acceptance/queuing, `idle`/`suspended`/`running` support, `Stop` preserving completed outcome without returning response text, and `AfterRelease` transitioning cleanly released sessions to `suspended` (or `error` on failure).
   - [internal/controller/mcp/service.go](../../../../internal/controller/mcp/service.go#L41-L47), [line 90](../../../../internal/controller/mcp/service.go#L90), [internal/controller/mcp/prompts.go](../../../../internal/controller/mcp/prompts.go#L92-L98), and [internal/usecase/mcp/discovery.go](../../../../internal/usecase/mcp/discovery.go#L25-L61): verify independent orchestrator creation on every external/delegated `init`, ignored `cwd` in delegated/managed modes, and managed `init` wording.
   - [internal/controller/mcp/turns.go](../../../../internal/controller/mcp/turns.go#L22-L73) and [internal/usecase/execution/start.go](../../../../internal/usecase/execution/start.go#L81-L183): verify `description` is stored only as a session label, `cwd` must exist, and `subagent_status` omits responses.
4. **Workflow tools and exact directory matching (`PRM.05`)**:
   - [internal/controller/mcp/workflows.go](../../../../internal/controller/mcp/workflows.go#L29-L161), [internal/repository/sqlite/migrations/004_workflow_orchestrator.sql](../../../../internal/repository/sqlite/migrations/004_workflow_orchestrator.sql#L10-L12), [internal/usecase/workflow/activate.go](../../../../internal/usecase/workflow/activate.go#L71-L103), and [internal/usecase/workflow/read.go](../../../../internal/usecase/workflow/read.go#L48-L70): verify the single active run per orchestrator across all directories, exact `physical_cwd` filtering in `workflow_find`, `description` preservation on replacement, and `allowed moves` vs `transitions`.
5. **Missing `ToolAnnotations` (`PRM.06`)**:
   - [internal/controller/mcp/service.go](../../../../internal/controller/mcp/service.go#L135), [discovery.go](../../../../internal/controller/mcp/discovery.go#L47), [turns.go](../../../../internal/controller/mcp/turns.go#L112-L124), [controls.go](../../../../internal/controller/mcp/controls.go#L40-L42), and [workflows.go](../../../../internal/controller/mcp/workflows.go#L170): register all 13 tools with nil `Annotations`.
6. **Documentation mirror**: [docs/mcp-contract.md](../../../mcp-contract.md) quotes delegation tool descriptions verbatim and mirrors the same `subagent_wait` omissions.

## Impact

**HIGH.**

- Agents using `subagent_wait` with `mode: "any"` can enter immediate infinite loops or drop ready parallel results.
- Agents in every hook-managed setup receive broken tool references on every invocation, and agents calling `init` twice silently strand active subagents and standalone workflows.
- Agents waste turns polling `subagent_status`, spawning redundant subagents instead of continuing `suspended`/`running` sessions via `subagent_send`, or hitting avoidable `workflow_find`/`workflow_activate` mismatches.
- Third-party MCP clients without custom allowlists prompt operators unnecessarily for read-only calls because `ToolAnnotations` are absent.

## Current State

All 13 MCP tools are exposed with text-only parameter constraints, no `ToolAnnotations`, and descriptions written before hook-managed discovery suppression, managed chats, and incremental `mode: "any"` wait patterns converged. Companion error messages, `prompts/get`, and external `SessionStart` hook rules share the same outdated discovery-tool assumptions.

## Desired State

Every MCP tool description, input schema, `ToolAnnotations` block, companion agent-facing message (`prompts/get`, controller errors, `SessionStart` hook rule), and [docs/mcp-contract.md](../../../mcp-contract.md) entry is concise, minimally sufficient, internally consistent across all caller modes, and faithful to Subfleet's runtime behavior so agents invoke tools accurately on the first attempt without loops, broken tool references, or unnecessary round-trips.

## Problem Boundary

**Inside boundary:**
- Tool descriptions, parameter descriptions, `inputSchema` constraints, and `ToolAnnotations` for all 13 Subfleet MCP tools (including the managed-chat `init` override).
- Companion agent-facing texts that interact directly with those tool contracts: `prompts/get` guidance, controller tool-error advice referencing hidden discovery tools, external `SessionStart` token-passing hook rules, and [docs/mcp-contract.md](../../../mcp-contract.md).

**Outside boundary:**
- Changing runtime execution, wait, session, or workflow state-machine semantics (other than schema-level validation routing for `subagent_wait` constraints).
- Adding descriptions or custom non-nullable overrides to `outputSchema` (not rendered to models by most MCP clients; response JSON keys are self-evident).
- Separate defects spotted outside this scope during inspection:
  - [docs/mcp-contract.md](../../../mcp-contract.md#L15) overstates `max_depth` as emptying `workflows` (depth gates only `subagents`) and equates `init` arrays with `workflow_list` even when the workflow catalog is disabled (`init` returns `[]` while `workflow_list` errors).
  - [internal/usecase/clienthook/format.go](../../../../internal/usecase/clienthook/format.go#L59-L60) emits `"Context compaction occurred..."` even on direct session resume without compaction.
  - [internal/repository/registration/managed.go](../../../../internal/repository/registration/managed.go#L65-L75) checks `EXISTS` across closed workflow rows for `HasRuns`, keeping workflow continuation tools listed in managed chats when `workflow_find` returns `[]`.

## Assumptions

- Most MCP clients expose `description` and `inputSchema` (including `enum`) to models while omitting `outputSchema` and using `ToolAnnotations` primarily for client UI and permission policy.
- Exact live rendering and truncation behavior varies across external MCP clients and was not tested against live model sessions.

## Open Questions

No open questions regarding the observed problem; solution-level confirmation items are tracked in [prd.md](prd.md#open-questions).
