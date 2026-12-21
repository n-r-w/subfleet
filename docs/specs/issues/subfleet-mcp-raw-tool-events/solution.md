# Technical Solution: ISS.37 — Canonical Subfleet MCP Normalization, Deduplication, and Compact Workflow Read Rows

## Problem Statement

See [problem.md](problem.md) and [prd.md](prd.md).

Key architectural defects to resolve:
- `execution.Progress`, `execution.HistoryFacts`, `chat.Item`, persistent storage, and Operator/Web APIs carry only a flat tool string without canonical MCP server identity or lossless separation between raw diagnostic output and unwrapped MCP payload text.
- Drivers flatten or discard structured MCP server/tool metadata (`server + "/" + tool` in Codex, `"mcp_" + server + "_" + tool` in Antigravity ACP, raw `mcp__server__tool` in Pi, unparsed wrapper/prefixed names in Antigravity tmux), omit Pi start args and emit duplicate/premature tool results on Pi updates, and do not uniformly surface MCP `isError: true`.
- `LegacyToolSeq == 0` disables `Projector.toolOps` in `webmonitor`, breaking workflow mutation suppression and subagent read-card formatting for all new sessions while `subfleet watch` remains on legacy inference.
- Managed chat timelines emit duplicate rows from both `managed_calls` (for non-delegation workflow mutations) and `managed_events` (native driver observations), lack a single server-owned visibility/retraction contract across snapshot/pagination/SSE, and lack structured presentation for read-only workflow calls (`workflow_inspect`, `workflow_find`, `workflow_list`).
- Two additional shared-layer backend leaks exist outside MCP handling: Codex `fileChange` `changes` array parsing in Go/React file-link code, and hardcoded per-backend profile rules in `internal/config/catalog.go`.

## Proposed Solution

We introduce lossless canonical `(ToolServer, Tool)` and optional normalized `ToolOutput` at the driver boundary, remove all client-specific MCP parsing from upper layers, establish a single server-side matching and visibility owner across subagent transcripts, direct session streams, managed chat timelines, and TUI watch, and relocate the two remaining confirmed backend leaks (`fileChange` paths and backend profile rules) back to their owning drivers.

### 1. Canonical Domain, Storage, and API Contract

1. **Domain types (lossless observation contract)**:
   - `internal/domain/execution/state.go`: add `ToolServer string` and `ToolOutput string` to `execution.Progress` (following the existing empty-string absence convention on `Progress`; `ToolServer` is empty for non-MCP or unknown-server tools; `ToolOutput` is populated only when the driver unwrapped a backend-specific envelope into clean payload text that differs from raw `Text`). `Text` ALWAYS retains complete raw operator evidence.
   - `internal/domain/execution/history.go`: add `ToolServer mo.Option[string]` and `ToolOutput mo.Option[string]` to `execution.HistoryFacts`.
   - `internal/domain/chat/chat.go`: add `ToolServer string` and `ToolOutput string` to `chat.Item`, propagated through `internal/usecase/execution/chat_events.go`.
   - Reuse existing authoritative constants rather than creating a competing catalog: `client.SubfleetServerKey` (`"subfleet"`) for the server key, `delegation.Start`/`Send`/`Wait` for verified delegation tools (deriving inspection SQL `verifiedTools` from them), and MCP workflow operation names strictly within the focused pure helper package (`internal/pkg/subfleetmcp`) rather than adding wire vocabulary to `internal/domain`.
2. **Persistence & SQLite migration (`022_tool_server.sql`)**:
   - `internal/repository/execution/records.go` & `internal/repository/inspection/history_record.go`: persist `tool_server` (`omitempty`) and `tool_output` (`omitempty`) in `session_events.payload_json`; propagate through `internal/controller/http/history.go`, `internal/infra/operatorclient/mapping.go`, and `internal/usecase/watch/history.go`.
   - `internal/repository/sqlite/migrations/022_tool_server.sql`:
     - `ALTER TABLE managed_events ADD COLUMN tool_server TEXT;`
     - `ALTER TABLE managed_events ADD COLUMN tool_output TEXT;`
     - `ALTER TABLE sessions DROP COLUMN legacy_tool_seq;` (verified structurally against pinned `modernc.org/sqlite` SQLite 3.54.1: no trigger, index, or view references `legacy_tool_seq`).
   - Update `internal/repository/activity/managed.go`, `internal/repository/inspection/task_activity.go`, `internal/repository/inspection/webmonitor.go`, and `webmonitor_queries.go` together when removing `LegacyToolSeq`.
   - Complete raw events remain persisted in both `session_events` and `managed_events`; suppression occurs strictly at read/projection time.
3. **TypeSpec & Generated Contracts (`api/operator/main.tsp` + `task generate`)**:
   - Add optional `tool_server?: string` and `tool_output?: string` to `HistoryPayload` (raw Operator API); add optional `tool_server?: string` to `TranscriptEntry` and `WebChatItem`.
   - Add optional `hidden?: boolean` to `WebTaskActivity` (matching `TranscriptEntry.hidden` so server-owned visibility updates and live retractions share one stable keyed model).
   - Add `WorkflowCallOp` enum (`"workflow_inspect" | "workflow_find" | "workflow_list"`), `WorkflowCallState` enum (`"pending" | "succeeded" | "failed"`), `WorkflowCallRun` (`run_id`, `workflow_id`, `stage_id`, `cwd`, `description?`, `updated_at?`), `WorkflowCallDefinition` (`id`, `description?`), and `WorkflowCall` model (`op`, `state`, `run_id?`, `workflow_id?`, `stage_id?`, `stage_summary?`, `revision?`, `run_status?`, `reason?`, `successor_id?`, `cwd?`, `runs?: WorkflowCallRun[]`, `workflows?: WorkflowCallDefinition[]`, `error_text?`, `raw_result?`).
     - Note: distinguish absent vs empty `runs`/`workflows` (`nil` vs `[]` via pointer/optional slice so "Found 0 active runs" is distinct from unparseable output!).
     - Derive `stage_summary` from the actual nested `stage.goal` field returned by `workflow_inspect` (`internal/controller/mcp/workflow_result.go`).
   - Add optional `workflow_call?: WorkflowCall` to both `TranscriptEntry` (under `kind: "workflow"`, mutually exclusive with `workflow?: WorkflowEvent`) and `WebTaskActivity`.

### 2. Driver-Boundary MCP Normalization, Lossless Envelopes, and Tool Finality

Each runtime driver owns its wire conventions, guarantees one logical pending-to-terminal lifecycle per tool invocation, preserves complete raw `Text`, populates optional `ToolOutput` only when unwrapping differs from `Text`, and sets canonical `(ToolServer, Tool)` on BOTH `ToolCall` and `ToolResult`:

1. **Codex (`internal/infra/driver/codex/settlement/turn_settled.go`)**:
   - `mcpToolCall`: set `ToolServer = i.Server`, `Tool = i.Tool` on both start and completion (removing `i.Server + "/" + i.Tool`).
   - Keep `p.Text = i.mcpResult()` lossless (native `i.Error.Text()` + full raw `i.Result` JSON).
   - Inspect `i.Result` as an MCP result envelope (`content` blocks / `structuredContent` / `isError` boolean): set `p.Failed = nativeFailed || mcpIsError`; when extracted payload text differs from `p.Text`, store it in `p.ToolOutput` (never reinterpreting arbitrary non-MCP application JSON as a transport error).
   - `fileChange` (audit leak FND.02): add `"paths": paths` (string slice) to `p.Args` alongside `"changes": i.changeArguments()` so transcript file links use canonical `paths` while retaining `changes` as operation metadata.
2. **Antigravity ACP (`internal/infra/driver/acp/interfaces.go`, `updates/updates.go`, `antigravity/tools.go`)**:
   - Extend `updates.ToolCallPayload` and `updates.toolState` with `ToolServer string`, propagating it onto both `ToolCall` and `ToolResult`.
   - Evolve `Profile.NormalizeToolResult` to return a neutral `updates.NormalizedToolResult{Text, Output string; Failed bool}` so profile-specific envelope unwrapping and `isError` detection stay inside `antigravity`, not `acp/updates`.
   - ACP and tmux share `internal/infra/antigravity/mcptool` for MCP identity. In a lazy wrapper, strip the exact `mcp_<ServerName>_` prefix from `ToolName` before flattening `Arguments`. Replace a `subfleet_<8 lowercase ASCII hex digits>` server alias with `subfleet` only for an exact Subfleet operation; otherwise keep the explicitly supplied server.
   - Eager MCP names may have a `Run ` display prefix. Identify `mcp_subfleet_<tool>` and `mcp_subfleet_<8hex>_<tool>` only for exact Subfleet operations. Leave other eager names intact after removing the display prefix, without guessing a server.
   - Lazy title fallback (`MCP Tool <name>` without `ServerName`): strip `"MCP Tool "` into `Tool`, keeping `ToolServer = ""`.
   - Late `tool_call_update` identity/args: `updates.Coalescer` updates `st.toolServer`, `st.name`, and `st.updatedArgs` and emits them on the terminal `ToolResult`; upstream transcript projection reconciles late identity in place at the original entry index.
3. **Pi (`internal/infra/driver/pi/framing/lf_jsonl.go`, `settlement/agent_settled.go`, `submission/managed_stream.go`)**:
   - Decode `` Args jsontext.Value `json:"args"` `` on `framing.Envelope` so managed `EventToolStart` populates `Args` and `Subject` immediately.
   - Track per-turn `toolCallID -> {ToolServer, Tool, Settled bool}` inside Pi's stream/settlement observer (resetting at turn boundaries):
     - Resolve `(ToolServer, Tool)` from `details.server` / `details.tool` when provided by Pi's MCP extension, otherwise parse unambiguous `mcp__<server>__<tool>` (non-empty server and tool segments; rejecting ambiguous/empty splits by leaving `ToolServer = ""`).
     - Propagate `(ToolServer, Tool)` onto `EventToolStart` (`ToolCall`), `EventToolEnd` (`ToolResult`), delegated `role: "toolResult"` (`ToolResult`), and synthetic aborted/errored `ToolResult`.
     - **Finality fix**: do NOT emit a terminal `execution.ToolResult` for non-terminal `EventToolUpdate` progress frames, and on managed turns suppress redundant `message_end` `role: "toolResult"` after `EventToolEnd` already settled that `toolCallID`. Delegated Pi forwards both `EventMessageEnd` and `EventToolEnd`, but settles a tool result only once, at `message_end`.
   - Lossless envelope handling in `toolOutput`: keep complete raw output in `p.Text`, extract clean unwrapped payload (`structuredContent`, `details.structuredContent`, `details.error`, or plain `content` text blocks) into `p.ToolOutput` when it differs from `p.Text`, and set `p.Failed = record.IsError || m.IsError || outputIsError`.
4. **Antigravity tmux (`internal/infra/driver/tmux/antigravity/observation/checkpoint.go`, `tool_tracking.go`)**:
   - Share Antigravity's pure MCP name/wrapper helper strictly within Antigravity code (or keep a small Antigravity-specific helper; never in `driver/common`, `domain`, or UI) to unwrap lazy `ServerName`/`ToolName`/`Arguments` and exact eager `mcp_subfleet_<tool>` in `applyPlanner`.
   - Store `ToolServer` and `Tool` on `pendingCall` and `backgroundTask` and propagate them through `applyGeneric`, `SYSTEM_MESSAGE` completion/bulk-stop, `manage_task` kill, and turn-settlement background closure (`closingBackgroundProgress`). Note that synthetic closure on settlement is not treated as proof of a server-side workflow effect.
5. **Generic ACP (`internal/infra/driver/acp/generic/profile.go`)**:
   - Standard ACP notifications do not define a structured MCP server field; `ToolServer` remains empty and `Tool = cmp.Or(body.Title, body.Kind)` with no speculative parsing.

### 3. Pure Shared Subfleet MCP Projection Helpers (`internal/pkg/subfleetmcp/`)

Used by both `internal/usecase/transcript` and `internal/usecase/webmonitor` (zero I/O, zero ports, zero SDK/generated DTO imports):

- **Classification helpers**:
  - `IsSubfleet(server string) bool`: checks `server == client.SubfleetServerKey`.
  - `WorkflowMutationOp(server, tool string) string`: returns canonical op for `workflow_activate`, `workflow_transition`, `workflow_exit` iff `IsSubfleet(server)`.
  - `WorkflowReadOp(server, tool string) WorkflowCallOp`: returns canonical op for `workflow_inspect`, `workflow_find`, `workflow_list` iff `IsSubfleet(server)`.
  - `IsVerifiedDelegation(server, tool string) bool`: checks `IsSubfleet(server)` and `tool` in `{delegation.Start, delegation.Send, delegation.Wait}`.
- **Workflow read parser**:
  - `ParseWorkflowCall(op WorkflowCallOp, state WorkflowCallState, args map[string]any, payloadText string) WorkflowCall` (single `state` outcome input, no redundant `failed` boolean):
    - Parses Subfleet's `workflow_inspect` (`runOutput`, deriving `StageSummary` from `stage.goal`), `workflow_find` (`{runs: [...]}` preserving empty `[]` vs absent `nil`), and `workflow_list` (`{workflows: [...]}` preserving empty `[]` vs absent `nil`).
    - On `state == Failed`: extracts clean error text from `{"error": "..."}` or falls back to `payloadText`.
    - On `state == Succeeded` when JSON cannot be parsed into expected shape: preserves `payloadText` in `RawResult` so no data is silently lost.
- **Pure group correlation matcher**:
  - `MatchInvocations(invocations []InvocationFact, counterparts []CounterpartFact) map[int]bool`:
    - Pure deterministic 1-to-1 matching within one turn (`prompt`) or managed attempt (`attempt_id`):
      1. Excludes failed invocations (`Failed == true`).
      2. Prefers settled successful invocations over pending invocations.
      3. Requires exact canonical operation match (`workflow_activate` <-> `activate|replace`, `workflow_transition` <-> `transition`, `workflow_exit` <-> `exit`, `subagent_start|send|wait` <-> matching `WebAction.Tool`).
      4. Rejects candidates with conflicting discriminating fields when present on both sides (`run_id`, `to` stage, expected old `revision == event.Revision - 1`, `workflow_id`, `target_id`/`session_id`), and ranks exact discriminating-field matches strictly ahead of operation-only matches.
      5. Recomputes the full group on every update so late failures or reversed completion order release tentative matches and reassign the true succeeding invocation cleanly.
- **Shared redaction**:
  - Reuse `SanitizeToolArgs` (derived from `internal/usecase/transcript/tool_arguments.go`) to recursively strip `orchestrator_token` from displayed arguments on both transcripts and managed chats (never mutating durable storage).

### 4. Subagent Transcripts, Direct Session Streams, and `subfleet watch`

1. **Remove all client-prefix and Pi-envelope parsing from `internal/usecase/transcript/`**:
   - Delete `canonicalMCPToolName`, `matchMCPToolOp`, `matchesToolOp`, title/wrapper constants, `args["ToolName"]`/`args["Arguments"]` unwrapping, and Pi `details`/`structuredContent` parsing.
   - Classification uses strictly `ev.Facts.ToolServer.OrEmpty() == client.SubfleetServerKey` and exact canonical `ev.Facts.ToolName.OrEmpty()`.
   - Subagent/workflow payload parsers read `cmp.Or(ev.Facts.ToolOutput.OrEmpty(), ev.Facts.Text.OrEmpty())`.
   - When a paired `ToolResult` supplies late canonical `(ToolServer, Tool)` absent on the initial `ToolCall`, reclassify the entry in place at its stable `Index` and emit `PatchUpdate`.
   - Non-Subfleet MCP tools keep `Entry.ToolServer` populated and render as `<tool_server>/<tool_name>`.
2. **Retire `VerifiedAfter(legacyToolSeq)` in favor of explicit verified-action injection**:
   - `Projector.SetVerifiedActions(actions []delegation.Action) []Patch`: supplies the session's verified delegation actions (`subagent_start`, `subagent_send`, `subagent_wait`) to `Projector` and recomputes affected prompts, returning `PatchUpdate` patches for every entry whose `Hidden` state changed!
   - When `SetVerifiedActions` is used (`webmonitor` `GetSessionDetail` AND `webmonitor` `?session=<id>` SSE stream):
     - Workflow mutations (`workflow_activate`, `workflow_transition`, `workflow_exit`) match 1-to-1 per prompt against `workflow_events` via `subfleetmcp.MatchInvocations`.
     - Verified delegation calls (`subagent_start`, `subagent_send`, `subagent_wait`) match 1-to-1 per prompt against the supplied `delegation.Action` list via `subfleetmcp.MatchInvocations`.
     - Non-action Subfleet tools (`init`, `subagent_list`, `subagent_status`, `subagent_stop`) ALWAYS project as structured `Entry{Kind: Subagent}` cards (keeping `init` `RawResult` omitted so `orchestrator_token` is never exposed via fallback!).
     - Workflow read calls (`workflow_inspect`, `workflow_find`, `workflow_list`) ALWAYS project as `Entry{Kind: Workflow, WorkflowCall: mo.Some(...)}`.
   - **Direct `?session=<id>` SSE stream parity (`internal/usecase/webmonitor/stream.go`)**:
     - On stream open/silent replay, load the session's verified actions via existing `ReadSessionHistory` and call `stream.projector.SetVerifiedActions(...)`.
     - On `CallCommitted` / throttle refresh for that session, re-read verified actions, call `SetVerifiedActions(...)`, and emit any resulting `PatchUpdate` entries via `transcript_patches` alongside `session_updated` so direct `?session=<id>` subscribers stay 100% consistent with `GetSessionDetail` without relying on browser refetch!
   - When `SetVerifiedActions` is NOT called (`subfleet watch`):
     - Workflow mutations still match 1-to-1 against `workflow_events`; workflow reads project into compact `Entry{Kind: Workflow, WorkflowCall: ...}`; all canonical Subfleet delegation calls project into `Entry{Kind: Subagent}`.

### 5. Managed Chat Timelines: Single Server-Owned Projection, Pagination & SSE Parity

1. **Repository read layer (`internal/repository/inspection/task_activity.go`)**:
   - **Journal filter fix**: In `taskSlice`, replace `a.call_id IS NOT NULL AND (? OR a.phase='tool_call' OR t.tool NOT IN verifiedTools)` with:
     - Verified delegation rows: `(a.call_id IS NOT NULL AND t.tool IN verifiedTools AND (? OR a.phase='tool_call'))` (preserving snapshot phase filtering!).
     - Failed workflow operator diagnostics ONLY: `(a.call_id IS NOT NULL AND t.tool NOT IN verifiedTools AND a.phase='tool_result' AND a.diagnostic IS NOT NULL AND a.diagnostic != '' AND NOT EXISTS (SELECT 1 FROM session_activity eff WHERE eff.call_id=a.call_id AND eff.phase='tool_effect'))`.
     - This eliminates ALL routine `managed_calls` workflow chatter (`tool_call`, `tool_effect`, successful/canceled `tool_result`) while preserving post-admission operator-side workflow failure diagnostics!
   - **Return `more` from `ReadTaskActivity`**: stop discarding `taskSlice`'s `more` boolean so `task_stream.go` sets `s.drainTask = more` accurately.
   - **Split-invocation argument recovery & attempt counterpart evidence (inside the same read transaction)**:
     - For any returned `managed_events` `tool_result` row with `tool_id != ""` whose matching `tool_call` in `(owner, attempt_id, tool_id)` is outside the returned slice, query that `tool_call` row and enrich missing `ToolArgs`, `ToolSubject`, `ToolServer`, and `Tool` onto the returned row (so `limit=1` pages and failed results never lose their request arguments).
     - For all `attempt_id`s present in the returned slice, query the bounded attempt counterpart facts (committed `managed_calls` with `tool_effect` for workflow mutations, `managed_calls` for verified delegations, and all native Subfleet `(tool_id, tool, kind, tool_failed, tool_args)` invocations in those attempts) and return them as factual metadata to `usecase/webmonitor` (keeping business matching logic out of `repository`!).
2. **Single-owner server projection (`internal/usecase/webmonitor/`)**:
   - In `webmonitor` (`GetTask` and `task_stream.go`), compute on the projection output (not stored in repository `ActivityRow`):
     - **Visibility (`Hidden: true`)**: run `subfleetmcp.MatchInvocations` per attempt using the repository-supplied factual counterparts and native invocations. Matched non-failed native Subfleet rows receive `Hidden: true`; failed (`tool_failed == true`) and unmatched rows receive `Hidden: false`.
     - **Failed workflow journal diagnostic deduplication**: if a failed workflow `managed_calls` diagnostic row has a corresponding failed native `managed_events` row for the same attempt and tool, attach the operator diagnostic onto that failed row (if distinct) and mark the standalone journal row `Hidden: true`; if no native echo exists, emit the journal diagnostic row visibly!
     - **Workflow read rows**: for `ToolServer == "subfleet"` and `WorkflowReadOp(...) != ""`, compute `WorkflowCall` on the projected `WebTaskActivity` (`pending` on `tool_call`, `succeeded`/`failed` on `tool_result`, reading `cmp.Or(ToolOutput, Text)`).
     - **Subagent rows**: reuse `transcript.ParseSubagentCall` for canonical `init` and `subagent_*` on all managed delivery paths. Attach the structured call as `WebTaskActivity.subagent` and omit the generic display text so the initialization credential stays only in durable evidence. Matching and visibility are unchanged.
     - **Argument redaction**: apply `subfleetmcp.SanitizeToolArgs` on displayed `WebChatItem.ToolArgs`.
   - **Pagination safety (no empty-page stalls)**:
     - Because suppressed rows remain addressable in the returned page with `Hidden: true`, `timeline[0].cursor` stays valid and monotonic for `loadOlder` and `task_stream.go` cursor catch-up. If a backward page contains only `Hidden: true` rows while `has_more` is true, `GetTask` loops to prepend older slices (bounded) until at least one visible row is included or `has_more` is false.
   - **Live SSE retraction (`task_stream.go` + `web/src/state/taskHistory.ts`)**:
     - `task_stream.go` tracks previously streamed pending Subfleet native `tool_call` rows per `(attempt_id, tool_id)`. Whenever a subsequent `task_activity` batch introduces a matching committed counterpart or settled result that flips a previously streamed row to `Hidden: true`, `task_stream.go` emits a `task_activity` update carrying that row's `(attempt_id, tool_id)` and `hidden: true` (and `task_changed` refresh already reconciles snapshot state!).
     - `web/src/state/taskHistory.ts` contains **ZERO** Subfleet matching heuristics: it simply respects `row.hidden === true` in `project()`, preserves explicit `tool_failed` booleans (fixing the omitted-`false` merge bug in `mapTaskActivity` / `combine`), and merges `workflow_call` and `subagent` input fields when folding `tool_result` over `tool_call`, unless the result explicitly replaces the input.

### 6. Web UI and TUI Rendering

1. **Web UI (`web/src/components/`)** — matching [ui-mockup.html](ui-mockup.html):
   - Add `<WorkflowCallBody call={...} />` and `workflowCallPreview(call)` in `web/src/utils/format.ts` (avoiding duplicated status wording such as "Inspect failed Failed" or "Inspecting pending").
   - In `WorkflowCallBody`, render ONLY user-meaningful fields (stage ID/summary, workflow status, exit reason / successor workflow, found runs with workflow/stage/description/directory, available workflow definitions, and error message on failure); omit opaque internal identifiers (`run_id`) and concurrency counters (`revision`) from both collapsed summaries and expanded detail views.
   - Render visible managed `subagent` rows with a compact operation preview and the shared `SubagentCallBody`. Show the operation separately from state, retain original failure detail, and use raw fallback only for unparsed non-setup success payloads (an empty send acknowledgement is parsed).
   - Extract a shared structured key-value `<ToolArgumentsList />` component used by BOTH `TranscriptEntryBody.tsx` (Subagent Transcript) and `History.tsx` (Managed Chat Timeline) so ordinary, foreign, and failed tool calls render top-level arguments consistently as structured key-value pairs instead of raw `JSON.stringify(chat.tool_args)` dumps.
   - Reuse `<EntityIcon kind="workflow" title="Workflow" />` and align static vs expandable rows on a single vertical axis.
   - Update `TranscriptView.tsx`, `TranscriptEntryBody.tsx`, `History.tsx`, and `format.ts` to render `workflow_call` consistently across both surfaces, and format known foreign MCP tools (`tool_server && tool_server !== 'subfleet'`) as `${tool_server}/${tool}`.
2. **TUI (`internal/controller/watch/`)**:
   - Extend `internal/controller/watch/viewdata/entry.go`, `internal/usecase/watch/history.go`, `internal/controller/watch/render/entry.go` (dispatching `Entry.WorkflowCall` as well as `Entry.Workflow`), and `internal/controller/watch/render/workflow.go` to render compact workflow read rows (`◆  workflow_inspect`, `◆  workflow_find`, `◆  workflow_list`, omitting opaque `run_id` and `revision` from user-facing output) and `<tool_server>/<tool_name>` for foreign MCP tools.

### 7. Additional Backend-Leak Audit Fixes (FND.02 & FND.03)

1. **FND.02 — Remove Codex `changes` array parsing from shared Go & React file-link code**:
   - Codex `turn_settled.go`: emit `"paths": paths` alongside `"changes": i.changeArguments()` in `fileChange` `p.Args`.
   - `internal/usecase/webmonitor/file_links.go`: remove `argChanges` constant and `case argChanges:` branch completely (generic `argPaths` handles `"paths"` automatically).
   - `web/src/components/fileviewer/linkText.tsx`: remove only the `changes` special-case (`const changes = ... === 'changes'` and `pathValueAt` guard), preserving JSON token boundaries, key skipping, grants, and allowlisting.
   - Scope note: preserves clickable file links on transcript tool arguments without expanding file-link extraction to managed chat tool-argument JSON blocks.
2. **FND.03 — Move backend profile rules out of `internal/config/catalog.go`**:
   - Keep `map[driver.Kind]DriverConfigDecoder` and existing compile-time assertions in `internal/infra/driver/{pi,codex,acp,tmux}/config.go` intact (no new adapter abstraction, no concrete driver import in `internal/config`).
   - Add `AuthoredType() string` to `config.DriverConfigDecoder` (or derive authored-type -> `(driver.Kind, decoder)` lookup once from the registered decoders).
   - In `internal/config/catalog.go`, read `type` and optional `profile` (`if f.Has(profileKey) { f.ReadNonempty(profileKey, &profile) }` -> `mo.Some(driver.ProfileKind(profile))`, else `mo.None[driver.ProfileKind]()`, preserving blank/whitespace rejection on all four backends) and pass `mo.Option[driver.ProfileKind]` into `DecodeBackend`:
     - `pi` and `codex` decoders reject `profile.IsSome()`.
     - `tmux` decoder requires `profile.IsSome()` and validates against registered tmux profiles.
     - `acp` decoder defaults `profile.IsNone()` to `driver.Generic` and validates against registered ACP profiles.
   - Subsequent `DecodeAgent` continues looking up the decoder by `backend.Driver` (`driver.Kind`) unchanged.
3. **Deferred / Reviewed Audit Items**:
   - **FND.04 (`tmux` `AttachHint` / `pane_screen`)**: to be recorded in `docs/tech-debt.md` during implementation (if `QST.02` is confirmed) rather than refactored in ISS.37 (bounded maintenance impact, 25+ pass-through sites, no second attachable terminal driver).
   - **Reviewed and intentionally retained**: generic file-path key allowlist in `file_links.go` (cross-tool policy), `internal/pkg/codexpolicy` (shared solely by Codex host setup + Codex host hook), and `internal/domain/driver` registration key constants.

## Performance and Resource Considerations

- Adding two nullable `TEXT` columns (`tool_server`, `tool_output`) to `managed_events` and optional JSON keys to `session_events` adds negligible storage; `tool_output` is omitted whenever it equals `text`.
- Attempt counterpart lookup and split-invocation argument enrichment run inside the existing read-only SQLite transaction bounded to the attempts present on the requested page. Query cost will be verified during integration testing before considering any additional index on `managed_events(owner, attempt_id, tool_id)`.
- No extra background goroutines or network round-trips are introduced.

## Rollout and Data Migration

- SQLite migration `022_tool_server.sql` adds `tool_server` and `tool_output` to `managed_events` and drops `legacy_tool_seq` from `sessions` transactionally on daemon startup (forward-only per existing `internal/repository/sqlite/migrate.go` policy).
- Per the project's no-backwards-compatibility policy, pre-existing historical rows without `tool_server` simply render as ordinary tool rows (no legacy prefix guessing is retained).
- `task generate` regenerates OpenAPI, Go server/client/types, and TypeScript schemas before `task build-web`.

## Security Considerations

- **File-link authorization**: removing `argChanges` from `file_links.go` and relying on Codex's canonical `paths` array narrows candidate extraction to explicit path arrays without weakening path validation or bearer-grant issuance.
- **Credential redaction**: redacting `orchestrator_token` on displayed managed chat `tool_args` via shared `subfleetmcp.SanitizeToolArgs` and keeping `init` `RawResult` omitted prevents accidental credential exposure in Web UI without mutating durable storage.
- **Foreign server isolation**: requiring canonical `tool_server == "subfleet"` (and rejecting ambiguous delimiter splits) prevents an untrusted third-party MCP server from spoofing Subfleet workflow/delegation entries or hiding its own tool calls.

## Overengineering and Overspecification Considerations

- **Why a dedicated `WorkflowCall` contract instead of overloading `WorkflowEvent`**: `WorkflowEvent` models durable revision-advancing lifecycle mutations stored in `workflow_events` (keyed by `(run_id, revision)`). Read-only `workflow_find` returns 0..N runs with no revision, and `workflow_inspect` does not advance revision. Keeping `WorkflowCall` separate avoids corrupting `workflow_events` chronology and `GET /api/v1/workflow-runs`.
- **Why optional `ToolOutput` alongside raw `Text`**: satisfies complete operator diagnostic preservation (`AGENTS.md` Decision 4) without forcing upper layers to parse Pi `details` or Codex MCP wrappers.
- **Why single server-side visibility (`Hidden: true`) instead of dual Go+TS matchers**: guarantees parity across snapshot, pagination, and SSE without duplicating matching logic or losing pagination cursors.
- **Why `FND.04` (`AttachHint` / `pane_screen`) is excluded**: refactoring 25+ pass-through files and the Operator API schema without a second attachable terminal driver would add disproportionate churn.
- **Details left to implementers**: exact internal helper layout within each driver package, exact SQL CTE layout for attempt counterpart retrieval, and CSS token reuse matching existing workbench styles.

## Open Questions

No open questions.

## References

- [Problem Statement](problem.md)
- [Requirements](prd.md)
- [UI Conceptual Mockup](ui-mockup.html)
- [Operator API TypeSpec](../../../../api/operator/main.tsp)
