# MCP tool contract

Subfleet exposes seven delegation tools and up to six [workflow tools](#workflow-tools). Use `tools/list` for the current descriptions and input schemas. All input fields are required unless marked optional. Examples show the JSON payload without the MCP transport envelope. Treat descriptions and guidance as explanatory text, not strings to match.

Connect through [the stdio bridge](operation.md#connect-a-client). It keeps the same external, delegated or managed context on reconnect. Tools take no session credential. Omit extra arguments.

A delegated client may connect and list tools during startup. Acting or previewing workflows requires acceptance of its first task. If acceptance is pending, wait briefly and retry on the same connection. A failed or stopped first submission does not grant access.

## `init`

> Initialize your Subfleet session and return orchestrator_token with your currently available subagents and workflows, so you do not need to call subagent_list or workflow_list afterward. Reuse orchestrator_token for subagent_* and non-delegated workflow_* calls that accept it; calling init again creates a separate session that cannot access earlier subagents or workflow runs.

**Input:** `{}` or `{"cwd":"/abs/path"}` for external standalone sessions (optional absolute workspace directory); `{}` in delegated or managed sessions (`cwd` is omitted).

**Output:** `{"orchestrator_token":"<token>","subagents":[{"name":"reviewer","description":"Reviews code changes."}],"workflows":[{"id":"review","description":"Review a change"}]}`. For external and delegated clients, each call creates an independent owner (`orch-N`). Keep its token private and out of prompts to children. `subagents` and `workflows` match what `subagent_list` and `workflow_list` return for the caller at that moment, and are always present as arrays (`[]` when the caller lacks access to that family, has reached `max_depth`, or when the workflow catalog is disabled). All six `subagent_*` tools require this token in the same context (external for a top-level owner, or the same delegated session for a nested owner). Standalone top-level `workflow_*` operations (except `workflow_list`) also require this token; delegated sessions omit it because they are already identified by their bound session. Reuse the token after reconnecting to manage existing children and standalone workflow runs, even after the role loses its grants or is removed. New discovery and launches require current permission and available depth.

In a managed chat, call `init` with `{}` to rediscover the current catalogs. Repeated calls keep the same owner and workspace. Pass the returned `managed` marker wherever a token is required. It authorizes nothing outside that chat's bound connection. Use `subagent_status` and `workflow_find` to recover existing work. Removing grants disables new starts and replacements, but the chat retains access to its children and saved runs, even with the workflow catalog disabled. Refresh the tool list after a configuration change.

## `subagent_list`

> List the subagents you can start and what each one does.

**Input fields:**

- `orchestrator_token` (string): Orchestrator token from init or session context.

**Input:** `{"orchestrator_token":"<token>"}`

**Output:** `{"subagents":[{"name":"reviewer","description":"Reviews code changes."}]}`. Use `name` in `subagent_start` and `description` to choose a subagent. An empty list is `{"subagents":[]}`.

## `subagent_start`

> Start a subagent on a task in the background and return its session_id. If this call's response is lost, call subagent_status without session_id before retrying to avoid duplicate sessions.

**Input fields:**

- `orchestrator_token` (string): Orchestrator token from init or session context.
- `subagent` (string): Name of an available subagent.
- `prompt` (nonblank string): Task for the subagent.
- `cwd` (string): Absolute path to an existing directory where the subagent should work.
- `description` (nonblank string): Short task summary shown in subagent_status (not sent to the subagent).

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

> Send a follow-up message to an idle, suspended, or running session in the background; use subagent_wait for the new result. If this call's response is lost, repeat only if you can confirm the message was not processed.

**Input fields:**

- `orchestrator_token` (string): Orchestrator token from init or session context.
- `session_id` (string): ID of a subagent session under this orchestrator_token.
- `message` (nonblank string): Follow-up prompt.

**Input:** `{"orchestrator_token":"<token>","session_id":"sf-1","message":"Also check the default timeout."}`

**Output:** `{}`. The message was accepted or queued for steering; use `subagent_wait` for the result in the same session.

If delivery cannot be confirmed, return a tool error with this payload:

```json
{"error":"Could not confirm message delivery. Check the session with subagent_status. Retry only if you can confirm the message was not processed."}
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

> Wait for results from one or more subagents. Do not retry work with stopped_by=user unless the operator asks. Already-finished sessions return immediately, so after a timeout or a mode=any return, pass only the remaining session_ids. Do not poll subagent_status or other tools.

**Input fields:**

- `orchestrator_token` (string): Orchestrator token from init or session context.
- `session_ids` (nonempty array of strings, `minItems: 1`): One or more subagent session IDs under this orchestrator_token.
- `mode` (optional string, `enum: ["all", "any"]`, `default: "all"`): `all` (default): wait until every requested session finishes; `any`: return as soon as at least one is finished (may return multiple finished results).
- `timeout_seconds` (optional positive number, `exclusiveMinimum: 0`): Wait limit in seconds. Omit it to use `1800` seconds or the host maximum, whichever is lower. Check `tools/list` for your connection’s `default` and, when present, `maximum`. Values above the maximum are rejected, not clamped. A timeout does not stop work.

**Input:** `{"orchestrator_token":"<token>","session_ids":["sf-1","sf-2","sf-3"],"mode":"all"}`

**Output:** A `results` array. Each entry has one of these three shapes:

```json
{
  "results": [
    {"session_id":"sf-1","outcome":"completed","response":"The default timeout is correct."},
    {"session_id":"sf-2","outcome":"failed"},
    {"session_id":"sf-3","outcome":"stopped","stopped_by":"user"}
  ]
}
```

Only completed tasks include `response`, even when the answer is an empty string. A failed task is a result, not a tool error. Already-finished sessions return immediately, and `mode: "any"` may return multiple finished results without setting `timed_out`. On timeout, add `"timed_out":true` and return any results already available. If none are available, return `{"timed_out":true,"results":[]}`. After either a timeout or a `mode: "any"` return, call `subagent_wait` again with only the remaining `session_ids`.

## `subagent_stop`

> Stop work in a subagent session and return its outcome without response text. If this call's response is lost, check subagent_status. Stopped sessions remain available for follow-ups with subagent_send unless an error prevented clean release.

**Input fields:**

- `orchestrator_token` (string): Orchestrator token from init or session context.
- `session_id` (string): ID of a subagent session under this orchestrator_token.

**Input:** `{"orchestrator_token":"<token>","session_id":"sf-1"}`

**Output:** `{"outcome":"stopped"}` if the work was stopped. If the task had already finished, return its actual outcome: `{"outcome":"completed"}` or `{"outcome":"failed"}`.

## Workflow tools

`workflow_list` requires no `orchestrator_token`. For top-level standalone clients, `workflow_activate`, `workflow_find`, `workflow_inspect`, `workflow_transition`, and `workflow_exit` require the `orchestrator_token` returned by `init`; runs are isolated strictly to that orchestrator (`orch-N`), with at most one active standalone run per orchestrator. Delegated sessions omit `orchestrator_token` because ownership is bound to their session (`sf-N`), with at most one active run per session. A run ID selects work but does not authorize access.

### `workflow_list`

Call with `{}` to list workflows you can start. For example, `{"workflows":[{"id":"review","description":"Review a change"}]}`. For definitions and permissions see [Workflows](operation.md#workflows).

`prompts/list` lists permitted workflows in ID order. Pass `nextCursor` as `cursor` for another page. `prompts/get` takes the workflow ID as `name`, without arguments, and returns a user message describing how to activate it. Preview does not create work. Refresh menus after reload; neither tools nor prompts promise change notifications.

### `workflow_activate`

Start an independent standalone task:

```json
{"orchestrator_token":"<token>","workflow_id":"review","cwd":"/work/project","description":"Review auth changes"}
```

Choose a `workflow_id` from `init` or `workflow_list`. For standalone work, supply `orchestrator_token` (from `init`), the task's accessible absolute working directory as `cwd`, and an optional short `description`. For delegated work, omit `orchestrator_token` and `cwd`: the session uses its saved directory and permits at most one active run. Each orchestrator likewise permits at most one active standalone run.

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

To change stage, select `to` from the current `stage.transitions` and give a nonblank `basis` explaining what you completed or why rework is needed (include `orchestrator_token` for standalone runs):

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

A tool-level failure returns `isError: true` and a payload with one string field, `error`. JSON-RPC protocol errors (for example, an unknown tool) and transport failures are reported separately, outside this tool result. The text and structured MCP representations communicate the same information. If a tool is unknown, choose one from `tools/list`. For a preview, use a name from `prompts/list` and omit arguments.

Base guidance on the task, tool inputs and results the calling agent can see. Name the correction it can make, without referring to connection settings, operators, logs or diagnostic APIs. For example, a blank prompt returns `{"error":"prompt must not be blank"}`, and requests that violate constraints in the static registered schema (such as empty `session_ids`, invalid `mode`, or non-positive `timeout_seconds` on `subagent_wait`) are rejected by schema validation before reaching the handler, while a caller-specific `maximum` on `timeout_seconds` is enforced server-side. If there is no corrective action, report the failure without speculating about its cause or recommending a retry. For example, a failed workflow lookup returns `{"error":"Could not read the workflow."}`.

For invalid tool arguments, report the corrections together. Use only argument names and constraints from the tool's input schema, never unrecognized keys or submitted values. For a case mismatch, give the correctly spelled name. For other extra arguments, list the accepted names. If a violation cannot be identified, give general guidance rather than quoting the validator.

Do not add `code`, `uncertain`, `retry_guidance`, backend or process names, exit status, stderr, or storage diagnostics to the tool reply. See [logs and saved state](operation.md#logs-and-saved-state) for the operator's original evidence. This separation applies to daemon-generated messages; it does not rewrite workflow content or a subagent's answer.
