# MCP tool contract

This document is a reference for operators, users, and integration developers describing Subfleet's MCP server contract. Subfleet exposes seven delegation tools, up to six [workflow tools](#workflow-tools), and five [memory tools](#memory-tools) when permitted for the connected caller. Connected MCP clients discover the caller's exact tool descriptions and input schemas through the MCP `tools/list` method. All input fields are required unless marked optional. Examples show the JSON payload without the MCP transport envelope. Treat descriptions and guidance as explanatory text, not strings to match.

All agent-facing surfaces (tool and parameter descriptions, input schemas, prompts, tool replies, and tool errors) apply minimal sufficiency and rely only on facts visible to the calling agent. They omit internal Subfleet connection-mode terminology (such as `external standalone`, `managed`, `delegated`, or `non-delegated`). Instead of explaining in prose when a parameter does not apply to a caller, `tools/list` projects caller-scoped schemas that include only applicable arguments and mark `orchestrator_token` as required when that caller must supply it.

Connect through [the stdio bridge](operation.md#connect-a-client). It keeps the same external, delegated or managed context on reconnect. Tools take no session credential. Omit extra arguments.

A delegated client may connect and list tools during startup. Acting or previewing workflows requires acceptance of its first task. If acceptance is pending, wait briefly and retry on the same connection. A failed or stopped first submission does not grant access.

Managed Pi chats receive subagent results automatically. When results arrive as new input, the model's tool list omits `subagent_wait`; it can continue working and use each result when it arrives. When `subagent_wait` is available, callers still use it to receive results. The tool examples below describe callers that have that tool.

## `init`

> Initialize your Subfleet session and return orchestrator_token along with your currently available subagents and workflows (no separate list call needed). Reuse orchestrator_token for tools that accept it; calling init again starts a separate session that cannot access earlier work.

**Input:** `{}` or `{"cwd":"/abs/path"}` for external standalone sessions (`cwd` is advertised in `tools/list` only for external standalone sessions); `{}` in delegated or managed sessions (`cwd` is omitted from `tools/list`).

**Output:** `{"orchestrator_token":"<token>","subagents":[{"name":"reviewer","description":"Reviews code changes."}],"workflows":[{"id":"review","description":"Review a change"}]}`. For external and delegated clients, each call creates an independent owner (`orch-N`). Keep its token private and out of prompts to children. `subagents` and `workflows` match what `subagent_list` and `workflow_list` return for the caller at that moment, and are always present as arrays (`[]` when the caller lacks access to that family, has reached `max_depth`, or when the workflow catalog is disabled). All six `subagent_*` tools require this token in the same context (external for a top-level owner, or the same delegated session for a nested owner). Standalone top-level `workflow_*` operations (except `workflow_list`) also require this token; delegated sessions omit it because they are already identified by their bound session. Reuse the token after reconnecting to manage existing children and standalone workflow runs, even after the role loses its grants or is removed. New discovery and launches require current permission and available depth.

In a managed chat, `tools/list` advertises `init` as read-only without `cwd`; call `init` with `{}` to rediscover the current catalogs. Repeated calls keep the same owner and workspace. Pass the returned `managed` marker wherever a token is required. It authorizes nothing outside that chat's bound connection. Use `subagent_status` and `workflow_find` to recover existing work. Removing grants disables new starts and replacements, but the chat retains access to its children and saved runs, even with the workflow catalog disabled. Refresh the tool list after a configuration change.

## `subagent_list`

> List the subagents you can start and what each one does.

**Input fields:**

- `orchestrator_token` (string): Orchestrator token from init or session context.

**Input:** `{"orchestrator_token":"<token>"}`

**Output:** `{"subagents":[{"name":"reviewer","description":"Reviews code changes."}]}`. Use `name` in `subagent_start` and `description` to choose a subagent. An empty list is `{"subagents":[]}`.

## `subagent_start`

> Start a subagent on a task in the background and return its session_id. When asking the subagent to write temporary files outside cwd, pass paths under the system temporary directory rather than a backend session or artifact directory (which other sessions or sandboxed backends cannot write to). If the result is uncertain, call subagent_status without session_id before retrying to avoid duplicate sessions.

**Input fields:**

- `orchestrator_token` (string): Orchestrator token from init or session context.
- `subagent` (string): Name of an available subagent.
- `prompt` (nonblank string): Task for the subagent.
- `cwd` (string): Absolute path to an existing directory where the subagent should work.
- `description` (nonblank string): Concise human-readable task title shown to the user and in subagent_status (not sent to the subagent). Describe the work in a short phrase rather than a single-word label.

**Input:**

```json
{
  "orchestrator_token": "<token>",
  "subagent": "reviewer",
  "prompt": "Review the changes in internal/config.",
  "cwd": "/work/project",
  "description": "Review configuration changes."
}
```

**Output:** `{"session_id":"sf-1"}`. The task was accepted. Use `subagent_wait` for the answer. A session ID is local to the orchestrator that received it. If the start is uncertain, use `subagent_status` without `session_id` to check your sessions. Do not start the same task again unless you can rule out duplicate work.

When the target has an `initial_workflow`, the subagent receives the [activation result](#workflow_activate) with its first ordinary task. It does not need to activate the run again. If the session starts with a native command and the first ordinary task is queued without confirmed delivery, the next ordinary message carries the activation while that assignment remains active. Subfleet does not replay the uncertain task.

After confirmed delivery, use the supplied run ID with `workflow_inspect` before acting on later ordinary messages, including native resume. A disabled catalog suspends this guidance, not the conversation.

## `subagent_send`

> Send a follow-up message to an idle, suspended, or running session in the background. Read any unread result with subagent_wait first. If the result is uncertain, check subagent_status before retrying to avoid duplicate messages.

**Input fields:**

- `orchestrator_token` (string): Orchestrator token from init or session context.
- `session_id` (string): ID of a subagent session under this orchestrator_token.
- `message` (nonblank string): Follow-up prompt.

**Input:** `{"orchestrator_token":"<token>","session_id":"sf-1","message":"Also check the default timeout."}`

**Output:** `{}`. The message was accepted or queued for steering; use `subagent_wait` for the result in the same session.

If a resumable session has an unread result, the message is rejected. Call `subagent_wait` to read that result before sending a follow-up. Running sessions still accept steering; sending to an inactive resumable session starts a new turn.

If delivery cannot be confirmed, the tool returns an error with this payload:

```json
{"error":"Could not confirm message delivery. Check the session with subagent_status before retrying to avoid duplicate messages."}
```

## `subagent_status`

> Show summary status and outcome for one session or all your sessions. Does not return subagent responses; use subagent_wait to wait for and read results.

**Input fields:**

- `orchestrator_token` (string): Orchestrator token from init or session context.
- `session_id` (optional string): ID of a subagent session under this orchestrator_token; omit to list all your sessions.

**Input:** `{"orchestrator_token":"<token>","session_id":"sf-1"}` for one session, or `{"orchestrator_token":"<token>"}` for all owned sessions.

**Output:**

```json
{"sessions":[{"session_id":"sf-1","subagent":"reviewer","description":"Review configuration changes.","status":"idle","outcome":"completed"}]}
```

Both calls return a `sessions` array. The list is empty if the orchestrator has no sessions. Each entry contains `session_id`, `subagent`, the original `description`, and `status` (`starting`, `running`, `idle`, `suspended`, or `error`). The optional `outcome` describes the task (`completed`, `failed`, or `stopped`); omit it while the outcome is unknown. For stopped work, `stopped_by` identifies `user` (operator) or `parent` (MCP Stop) when known. Do not retry operator-stopped work unless asked. Use `subagent_wait` to read the answer.

## `subagent_wait`

> Wait until at least one requested active session settles, then return all available results once; inactive sessions return immediately without blocking. Continue waiting with subagent_wait for sessions still running instead of polling subagent_status. Retry work stopped by the user only if the user asks.

A session that settled before the call can return its result immediately. Retry work with `stopped_by: "user"` only if the user asks.

**Input fields:**

- `orchestrator_token` (string): Orchestrator token from init or session context.
- `session_ids` (nonempty array of strings, `minItems: 1`): One or more subagent session IDs under this orchestrator_token.
- `timeout_seconds` (optional positive number, `exclusiveMinimum: 0`): Wait limit in seconds. Omit it to use `1800` seconds or your connection’s maximum, whichever is lower. Check `tools/list` for your connection’s `default` and, when present, `maximum`. Values above the maximum are rejected, not clamped. A timeout does not stop work.

**Input:** `{"orchestrator_token":"<token>","session_ids":["sf-1","sf-2"]}`

**Output:** `results` is always an array. A completed result includes `response`, even when empty. A failed task is a result, not a tool error. A stopped result includes `stopped_by` when known.

Each turn's result is delivered at most once, even across concurrent waits or daemon restarts. If the connection drops after the server records delivery, another wait does not replay the result. Inactive sessions have no running turn or unread result; when requested, they appear in `inactive_session_ids` in request order, with a `notice`. Both fields are omitted when none are inactive.

Mixed batch (an active session settles; an inactive session has no result to return):

```json
{"results":[{"session_id":"sf-2","outcome":"completed","response":"The default timeout is correct."}],"inactive_session_ids":["sf-1"],"notice":"Inactive sessions have no running task and no unread result; no response will arrive."}
```

All requested sessions inactive (returns immediately):

```json
{"results":[],"inactive_session_ids":["sf-1"],"notice":"Inactive sessions have no running task and no unread result; no response will arrive."}
```

Mixed batch that times out (the remaining active session is still eligible for a later wait):

```json
{"results":[],"timed_out":true,"inactive_session_ids":["sf-1"],"notice":"Inactive sessions have no running task and no unread result; no response will arrive."}
```

For another wait, pass only the sessions that did not return a result and were not reported inactive. Do not poll `subagent_status` for answers.

## `subagent_stop`

> Stop work in a subagent session and return its outcome without response text. A successful stop consumes stopped or failed outcomes; use subagent_wait for an unread completed result. If the result is uncertain, check subagent_status. Stopped sessions remain available for follow-ups with subagent_send.

**Input fields:**

- `orchestrator_token` (string): Orchestrator token from init or session context.
- `session_id` (string): ID of a subagent session under this orchestrator_token.

**Input:** `{"orchestrator_token":"<token>","session_id":"sf-1"}`

**Output:** `{"outcome":"stopped"}` if the work was stopped. If the task had already finished, the tool returns its actual outcome: `{"outcome":"completed"}` or `{"outcome":"failed"}`.

A successful stop that returns `stopped` or `failed` consumes that result, so a pending or later `subagent_wait` sees the session as inactive. A stop that returns `completed` leaves an unread answer available to `subagent_wait` once. An interrupt that fails before settling the turn does not consume its result.

A stop from the Web UI or Operator API is different: `subagent_wait` returns the stop once with `stopped_by: "user"`, unless the parent calls `subagent_stop` first.

## Memory tools

All five tools are read-only and use only Subfleet's conversation history. None takes `orchestrator_token`. They are available for managed conversations and their authorized subagents when memory is enabled and the root project is not excluded. They are unavailable to standalone sessions and subagents whose `memory_scope` is `none`.

**Scope.** `current` covers the current conversation tree (the main conversation and its subagents), `workspace` covers the current project, and `all` covers all available projects. `memory_recall` and `memory_sessions` default to `workspace`, or to `current` when that is the only allowed scope. When `current` is the only allowed scope, `memory_sessions` omits `scope` and `memory_recall` omits both `scope` and `exclude_current`. Both tools omit the `all` choice from `scope` for callers capped at `workspace`.

**Dates.** Both tools accept optional inclusive `since` and `until` bounds in RFC 3339 or `YYYY-MM-DD`. A date alone means the beginning of that UTC day for `since` and the end of that UTC day for `until`. The upper bound must not precede the lower bound.

**References.** Pass an `mref_...` from recall, sessions, a `memory_get` block's or `memory_scan` hit's `subagent_target_id`, or conversation context to `memory_recall`, `memory_get`, `memory_sketch`, or `memory_scan`. Omit `target_id` on `memory_get`, `memory_sketch`, or `memory_scan` to read the current conversation. Callers with access to delegation can also pass a direct subagent's `session_id`; use the `mref_...` instead if that local ID is ambiguous. `memory_recall` tailors its `target_id` description to match whether delegation access and broader location selectors are available to the caller.

**Worktree provenance.** `branch` names the last-known registered linked worktree branch. `other_worktree` is `true` when the last-known registry state places the root in a different active linked worktree than the caller. These fields do not verify the current checkout or its contents.

### `memory_recall`

Searches by meaning and keywords. Supply a nonblank `query`; optional `subagent` matches only sessions of that subagent name, excluding main conversations. Optional `block_types` is a nonempty array of `conversation`, `thinking`, `tool_call`, or `tool_output`; it defaults to `["conversation"]` (messages and outcomes). Optional `target_id` searches one user chat and its subagents, or one subagent session; it is mutually exclusive with `scope` and `exclude_current: true`. Only `exclude_current: true` excludes the current user chat and its subagents and requires a scope wider than `current`; `false` (the default) adds no selector constraints. Optional `scope`, `since`, and `until` narrow the search by location and passage time. `limit` is 1–10 (default 5).

Returns ranked `hits` with `target_id`, `title`, `block_type`, one-based `turn`, `timestamp`, and a `snippet` of at most 500 characters. A subagent hit includes `subagent`. Worktree provenance is optional (`branch`, `other_worktree`). `project` appears only for effective scope `all` (omitted when `target_id` is set), `archived` only for archived conversations, and `has_more` only when more hits are available. Results may come from other branches or worktrees: check `branch` and `other_worktree`, and verify against local files before assuming changes exist in the current checkout.

### `memory_sessions`

Lists conversations newest first by last activity. Optional `scope`, `since`, and `until` narrow the listing; `include_archived` defaults to true. Use `limit` (1–20; default 10) and `offset` (at least 0; default 0) to page through results.

Returns `sessions` with `target_id`, `title` (a short opening prompt excerpt if no title is set), `updated_at`, and `turns`, with optional worktree provenance (`branch`, `other_worktree`). `project` appears only for effective scope `all`, `archived` only for archived conversations, and `has_more` only when another page is available.

### `memory_sketch`

Returns a chronological overview of the opening, key turns, and conclusion using conversation-only excerpts (`user`, `assistant`, and `outcome` blocks). Turns without conversation blocks are skipped while keeping `total_turns` and one-based `turn` numbering aligned with `memory_get`. Accepts optional `target_id` and `max_chars` (1–10000; default 4000). The result contains `title`, `total_turns`, and `entries` with `turn`, `timestamp`, `block_type`, and `excerpt`. A subagent conversation also includes `subagent`. Worktree provenance is optional (`branch`, `other_worktree`).

The sketch scales the number of milestones with `max_chars`, targeting about 360 characters per entry in long chats. Word-boundary clipping is best-effort. Excerpts balance prompt and reply when the budget leaves room for both. When the budget allows, the sketch anchors the opening turn, the final turn, and—if the final turn ended without an assistant reply—the last earlier turn that has one.

### `memory_scan`

Finds a nonblank `query` as a case-insensitive literal substring, not a regular expression, in one conversation. Accepts optional `target_id`, `block_type` (`all` default, `conversation`, `thinking`, `tool_call`, or `tool_output`), inclusive one-based `from` and `to` turn bounds (`to` must not precede `from`), `offset` (at least 0; default 0), and `limit` (1–20; default 10). Returns filtered `total_matches` and `hits` with `turn`, `block_type`, `timestamp`, and `snippet`. A verified delegation marker hit can include `subagent_target_id`, and `has_more` appears only when more filtered matches remain. Use the turn number with `memory_get`.

### `memory_get`

A block reference in `target_id` without `from`, `to` or `tail` starts a read of only that block, with its original turn number and block timestamp. An unavailable block returns an error, not nearby text. Use the same token with turn selectors, `memory_sketch`, `memory_scan` or `memory_recall` to address the containing conversation under the tool's normal scope. A continuation retains the original selection. Previously issued text-format references are invalid; copy a new one.

For conversation reads, choose one selector: the inclusive `from`/`to` range (defaults to the first through the last turn), `tail` for recent turns, or `cursor` to continue a previous read. Turn numbers and `tail` are at least 1, and `to` must not precede `from`. Optional `block_type` is `all` (default), `conversation`, `thinking`, `tool_call`, or `tool_output`. `max_chars` is 1–16000 (default 8000).

The result has `title`, `total_turns`, optional `subagent`, optional worktree provenance (`branch`, `other_worktree`), and `turns` with `turn`, `timestamp`, and `blocks`. Each block has `block_type` and `text`, and a verified subagent start can include its `subagent_target_id`. When the read is incomplete, pass `next_cursor` as `cursor` with the same `target_id` and omit `block_type` or repeat the original filter. If the cursor is invalid, start a new read without it.

## Workflow tools

`workflow_list` takes no arguments. In `tools/list`, the remaining five workflow tools (`workflow_activate`, `workflow_find`, `workflow_inspect`, `workflow_transition`, and `workflow_exit`) project caller-scoped schemas:

- External standalone clients see `orchestrator_token` as required on all five tools and `cwd` on `workflow_activate` and `workflow_find`. Runs are isolated strictly to that orchestrator (`orch-N`), with at most one active run at a time.
- Managed chats see `orchestrator_token` as required on all five tools and omit `cwd` on `workflow_activate` and `workflow_find` because their workspace is already bound.
- Delegated sessions omit `orchestrator_token` on all five tools and omit `cwd` on `workflow_activate` and `workflow_find` because ownership and workspace are bound to their session (`sf-N`), with at most one active run at a time.

A run ID selects work but does not authorize access.

### `workflow_list`

Call with `{}` to list workflows you can start. For example, `{"workflows":[{"id":"review","description":"Review a change"}]}`. For definitions and permissions see [Workflows](operation.md#workflows).

`prompts/list` lists permitted workflows in ID order. Pass `nextCursor` as `cursor` for another page. `prompts/get` takes the workflow ID as `name`, without arguments, and returns a user message describing how to activate it. Preview does not create work. Refresh menus after reload; neither tools nor prompts promise change notifications.

### `workflow_activate`

Start an independent standalone task:

```json
{"orchestrator_token":"<token>","workflow_id":"review","cwd":"/work/project","description":"Review auth changes"}
```

Choose a `workflow_id` from `init` or `workflow_list`. For standalone work, supply `orchestrator_token` (from `init`), the task's accessible absolute working directory as `cwd`, and an optional concise human-readable `description` (short phrase shown to the user and in `workflow_find`). For delegated work, omit `orchestrator_token` and `cwd`: the session uses its saved directory and permits at most one active run. Each orchestrator likewise permits at most one active standalone run.

If a response is lost, check `workflow_find` before starting again.

To replace an active run instead, supply its `run_id` and the latest `revision` returned for it (plus `orchestrator_token` for standalone runs). Omit `cwd`:

```json
{"orchestrator_token":"<token>","workflow_id":"review","run_id":"<existing-run>","revision":2}
```

Only a different currently permitted workflow can replace the selected run. The new run has its own ID and keeps the original workspace, initiator, orchestrator/session binding, and task description (unless a new `description` is provided).

Activation returns `run_id`, `revision` (integer), `status`, `workflow_id`, `shared_prompt` when defined, a `map` of stages and transitions, and the active `stage` with its ID, goal, full prompt, final flag and eligible transitions. Each transition lists its destination (`to`), type and grounds.

### `workflow_find` and `workflow_inspect`

Use the `run_id` from your task or `workflow_activate`. If the ID is lost, call `workflow_find` with `{"orchestrator_token":"<token>"}` (optionally filtering by `cwd`) for standalone work, or `{}` for delegated work. The returned `runs` list contains unfinished candidates owned by the caller, newest first, with `run_id`, `workflow_id`, `stage_id`, `cwd`, optional `description`, and `updated_at`. When `cwd` is supplied for standalone lookup, it matches the physical directory exactly, not every worktree.

Choose a run explicitly, even for one match. Call `workflow_inspect` with `{"orchestrator_token":"<token>","run_id":"<run>"}` (or `{"run_id":"<run>"}` when delegated) to recover the full current instructions, revision and moves without looking up the directory. A closed run reports its last stage and outcome: `exited` with `reason`, or `replaced` with `successor_id`.

### `workflow_transition` and `workflow_exit`

To change stage, select `to` from the current `stage.transitions` and give a nonblank `basis` explaining why the transition applies (include `orchestrator_token` for non-delegated runs):

```json
{"orchestrator_token":"<token>","run_id":"<run>","revision":1,"to":"verify","basis":"Checked all changed callers."}
```

If the transition has multiple grounds, supply the matching ID in `ground`. Otherwise omit `ground`: a sole ground is implicit, and a transition without grounds rejects the argument. A rework rewinds the route to an eligible earlier stage. A first visit includes full instructions; on a revisit use `workflow_inspect` to retrieve them.

A final stage stays active until explicit exit or replacement and may offer rework. To exit at any stage, call `workflow_exit` with a nonblank reason:

```json
{"orchestrator_token":"<token>","run_id":"<run>","revision":3,"reason":"Reported findings."}
```

Use the returned revision for the next change. Only one competing change at a given revision can succeed. A refused move or exit on an accessible active run includes its actual stage, goal and choices. If a transition, exit or replacement has an uncertain result, call `workflow_inspect` on the original run before retrying. No request selects an active run implicitly.

MCP requests are limited to 1 MiB. The stdio bridge accepts up to 16 MiB per JSON response or event, including escaped framing and both copies of tool results. A response too large for the bridge does not undo a change. If you cannot confirm the result, check the original run with `workflow_inspect` or, for a new activation with no returned run ID, check `workflow_find`.

## Tool errors and operator diagnostics

A tool-level failure returns `isError: true`. The model-visible payload contains one string field, `error`. For ordinary callers, both the text and structured MCP representations contain only that field. Connections used for automatic result delivery may also receive an internal hint in the structured payload; the hint is not shown to the model. JSON-RPC protocol errors (for example, an unknown tool) and transport failures are reported separately, outside this tool result. If a tool is unknown, choose one from `tools/list`. For a preview, use a name from `prompts/list` and omit arguments.

Base guidance on the task, tool inputs and results the calling agent can see. Name the correction it can make, without referring to connection settings, operators, logs or diagnostic APIs. For example, a blank prompt returns `{"error":"prompt must not be blank"}`, and requests that violate constraints in the static registered schema (such as empty `session_ids`, an unknown argument, or non-positive `timeout_seconds` on `subagent_wait`) are rejected by schema validation before reaching the handler, while a caller-specific `maximum` on `timeout_seconds` is enforced server-side. If there is no corrective action, report the failure without speculating about its cause or recommending a retry. For example, a failed workflow lookup returns `{"error":"Could not read the workflow."}`.

For invalid tool arguments, report the corrections together. Use only argument names and constraints from the caller's projected input schema, never unrecognized keys or submitted values. For a case mismatch, give the correctly spelled name. For other extra arguments, list the accepted names. If a violation cannot be identified, give general guidance rather than quoting the validator.

Do not add `code`, `uncertain`, `retry_guidance`, backend or process names, exit status, stderr, or storage diagnostics to the tool reply. See [logs and saved state](operation.md#logs-and-saved-state) for the operator's original evidence. This separation applies to daemon-generated messages; it does not rewrite workflow content or a subagent's answer.
