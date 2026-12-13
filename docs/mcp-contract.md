# MCP tool contract

Subfleet exposes seven delegation tools and, when a catalog is configured, six [workflow tools](#workflow-tools). Use `tools/list` for the current descriptions and input schemas. All input fields are required unless marked optional. Examples show the JSON payload without the MCP transport envelope. Treat descriptions and guidance as explanatory text, not strings to match.

Register the main agent with `/mcp?agent=host`, replacing `host` with its exact configured name. Register a delegated client with `/mcp?delegated=*` or restrict it to a single executor, for example `/mcp?delegated=reviewer`. Both direct HTTP and `subfleet mcp --url 'http://127.0.0.1:7337/mcp?agent=host'` use the same registration URLs. The bridge preserves the registration when reconnecting. There are no tool aliases or implicit agents.

**All tools** accept `session_token` (string). If you received a delegated task, include the token from your latest ordinary task message in every call, including `subagent_init`. Otherwise omit it, as in the main agent examples below. Each session has its own token even when two sessions share the same agent, connection and working directory.

The token becomes usable when the first input is accepted. If acceptance is pending, wait briefly, then retry the same call with the same token. A failed or stopped first submission does not grant access. If the token is lost, the next ordinary task message supplies it again. Keep both tokens private; do not include either in prompts to children.

## `subagent_init`

> Call once per conversation to delegate coding tasks to subagents. Pass the returned orchestrator_token only to the other subagent_* tools. Use subagent_list to choose a subagent, subagent_start to assign a task, and subagent_wait to get its answer.

**Input:** `{}` for a main agent or `{"session_token":"<proof>"}` for a delegated session.

**Output:** `{"orchestrator_token":"<token>"}`. Treat the token as an opaque string. The other six delegation tools use it to identify the orchestrator and its sessions. To reconnect as a main agent, use the same name with current direct access. To manage existing children after a delegated reconnect, use the original `orchestrator_token` and matching `session_token`. A fixed delegated registration still works for an accepted session after the agent is removed or becomes main-only. This does not grant discovery or launch permissions.

## `subagent_list`

> List the subagents you can start and what each one does.

**Input fields:**

- `orchestrator_token` (string): Token returned by subagent_init.

**Input:** `{"orchestrator_token":"<token>"}`

**Output:** `{"subagents":[{"name":"reviewer","description":"Reviews code changes."}]}`. Use `name` in `subagent_start` and `description` to choose a subagent. An empty list is `{"subagents":[]}`.

## `subagent_start`

> Start a subagent on a task in the background and return its session_id.

**Input fields:**

- `orchestrator_token` (string): Token returned by subagent_init.
- `subagent` (string): Name from subagent_list.
- `prompt` (nonblank string): Task for the subagent.
- `cwd` (string): Absolute path to the directory where the subagent should work.
- `description` (nonblank string): Describe the task in one short sentence.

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

**Output:** `{"session_id":"sf-1"}`. The task was accepted. Use `subagent_wait` for the answer. A session ID is local to the orchestrator that received it.

When the target has an `initial_workflow`, the subagent receives the [activation result](#workflow_activate) with its first ordinary task and `session_token`. It does not need to activate the run again. On later ordinary messages, including native resume, use the supplied run ID with `workflow_inspect` before acting. A disabled catalog suspends this guidance, not the conversation.

## `subagent_send`

> Send a follow-up message to the subagent in an existing session.

**Input fields:**

- `orchestrator_token` (string): Token returned by subagent_init.
- `session_id` (string): Session ID returned by subagent_start.
- `message` (nonblank string): Follow-up prompt.

**Input:** `{"orchestrator_token":"<token>","session_id":"sf-1","message":"Also check the default timeout."}`

**Output:** `{}`. The message was accepted or queued for steering; use `subagent_wait` for the result in the same session.

If delivery cannot be confirmed, return a tool error with this payload:

```json
{"error":"Could not confirm message delivery. Check the session with subagent_status. Retry only if you can confirm the message was not processed."}
```

## `subagent_status`

> Show the status of one subagent session or list all your sessions.

**Input fields:**

- `orchestrator_token` (string): Token returned by subagent_init.
- `session_id` (optional string): Session ID returned by subagent_start; omit to list sessions.

**Input:** `{"orchestrator_token":"<token>","session_id":"sf-1"}` for one session, or `{"orchestrator_token":"<token>"}` for all owned sessions.

**Output:**

```json
{"sessions":[{"session_id":"sf-1","subagent":"reviewer","description":"Review configuration changes.","status":"idle","outcome":"completed"}]}
```

Both calls return a `sessions` array. The list is empty if the orchestrator has no sessions. Each entry contains `session_id`, `subagent`, the original `description`, and `status` (`starting`, `running`, `idle`, `suspended`, or `error`). The optional `outcome` describes the task (`completed`, `failed`, or `stopped`); omit it while the outcome is unknown. Use `subagent_wait` to read the answer.

## `subagent_wait`

> Wait for results from one or more subagents. If timed_out is true, call subagent_wait again for the remaining sessions. Do not poll subagent_status or other tools.

**Input fields:**

- `orchestrator_token` (string): Token returned by subagent_init.
- `session_ids` (nonempty array of strings): One or more session IDs returned by subagent_start.
- `mode` (optional string): Wait for all results (`all`, default) or until one is ready (`any`).
- `timeout_seconds` (optional positive number): Wait limit in seconds (default `1800`). Omit unless you need a different limit. A timeout does not stop work.

**Input:** `{"orchestrator_token":"<token>","session_ids":["sf-1","sf-2","sf-3"],"mode":"all"}`

**Output:** A `results` array. Each entry has one of these three shapes:

```json
{
  "results": [
    {"session_id":"sf-1","outcome":"completed","response":"The default timeout is correct."},
    {"session_id":"sf-2","outcome":"failed"},
    {"session_id":"sf-3","outcome":"stopped"}
  ]
}
```

Only completed tasks include `response`, even when the answer is an empty string. A failed task is a result, not a tool error. On timeout, add `"timed_out":true` and return any results already available. If none are available, return `{"timed_out":true,"results":[]}`. Call `subagent_wait` again for the outstanding sessions.

## `subagent_stop`

> Stop work in a subagent session. Use subagent_send to continue a resumable session.

**Input fields:**

- `orchestrator_token` (string): Token returned by subagent_init.
- `session_id` (string): Session ID returned by subagent_start.

**Input:** `{"orchestrator_token":"<token>","session_id":"sf-1"}`

**Output:** `{"outcome":"stopped"}` if the work was stopped. If the task had already finished, return its actual outcome: `{"outcome":"completed"}` or `{"outcome":"failed"}`.

## Workflow tools

These tools never require an `orchestrator_token`. A standalone run belongs to the main agent's name across all connections and chats. A delegated run belongs only to the session identified by its `session_token`, even when the same role has a direct registration. A run ID selects work but does not authorize access.

### `workflow_list`

Call with `{}` to list workflows you can start. For example, `{"workflows":[{"id":"review","description":"Review a change"}]}`. For definitions and permissions see [Workflows](operation.md#workflows).

On named registrations, `prompts/list` lists permitted workflows in ID order. Pass `nextCursor` as `cursor` for another page. `prompts/get` takes the workflow ID as `name`, without arguments, and returns a user message describing how to activate it. Preview does not create work. A wildcard delegated registration has no prompts. Refresh menus after reload; neither tools nor prompts promise change notifications.

### `workflow_activate`

Start an independent main task:

```json
{"workflow_id":"review","start_key":"review-63f4d","cwd":"/work/project"}
```

Choose a `workflow_id` from `workflow_list` and a fresh nonblank `start_key` for each new task. Supply the task's accessible absolute working directory as `cwd`. If your task supplied a `session_token`, omit `cwd`: the session uses its saved directory and permits only one active run.

If a response is lost, retry the same key with the same workflow and exact original main directory string. This returns the accepted run's ID and current state even after closure, directory removal or revocation. A different path, including an alias, conflicts. A new key can create duplicate work.

To replace an active run instead, supply its `run_id` and the latest `revision` returned for it. Omit `start_key` and `cwd`:

```json
{"workflow_id":"review","run_id":"<existing-run>","revision":2}
```

Only a different currently permitted workflow can replace the selected run. The new run has its own ID and keeps the original working directory.

Activation returns `run_id`, `revision` (integer), `status`, `workflow_id`, `shared_prompt` when defined, a `map` of stages and transitions, and the active `stage` with its ID, goal, full prompt, final flag and eligible transitions. Each transition lists its destination (`to`), type and grounds.

### `workflow_find` and `workflow_inspect`

Use the `run_id` from your task or `workflow_activate`. If the ID is lost, call `workflow_find` with `{"cwd":"/work/project"}` or, if your task supplied a `session_token`, with just that token. The returned `runs` list contains unfinished candidates, newest first, with `run_id`, `workflow_id`, `stage_id`, `cwd` and `updated_at`. Main lookup matches the physical directory exactly, not every worktree.

Choose a run explicitly, even for one match. Call `workflow_inspect` with `{"run_id":"<run>"}` to recover the full current instructions, revision and moves without looking up the directory. A closed run reports its last stage and outcome: `exited` with `reason`, or `replaced` with `successor_id`.

### `workflow_transition` and `workflow_exit`

To change stage, select `to` from the current `stage.transitions` and give a nonblank `basis` explaining what you completed or why rework is needed:

```json
{"run_id":"<run>","revision":1,"to":"verify","basis":"Checked all changed callers."}
```

If the transition has multiple grounds, supply the matching ID in `ground`. Otherwise omit `ground`: a sole ground is implicit, and a transition without grounds rejects the argument. A rework rewinds the route to an eligible earlier stage. A first visit includes full instructions; on a revisit use `workflow_inspect` to retrieve them.

A final stage stays active until explicit exit or replacement and may offer rework. To exit at any stage, call `workflow_exit` with a nonblank reason:

```json
{"run_id":"<run>","revision":3,"reason":"Reported findings."}
```

Use the returned revision for the next change. A refused move or exit on an accessible active run includes its actual stage, goal and choices. If a transition, exit or replacement has an uncertain result, call `workflow_inspect` on the original run before retrying. No request selects an active run implicitly.

MCP requests are limited to 1 MiB. The stdio bridge accepts up to 16 MiB per JSON response or event, including escaped framing and both copies of tool results. A response too large for the bridge does not undo a change. Use a client and transport that can receive the complete result with the original identity, key or ID.

## Tool errors and operator diagnostics

A tool-level failure returns `isError: true` and a payload with one string field, `error`. JSON-RPC protocol errors (for example, an unknown tool) and transport failures are reported separately, outside this tool result. The text and structured MCP representations communicate the same information.

Base guidance on the task, tool inputs and results the calling agent can see. Name the correction it can make, without referring to connection settings, operators, logs or diagnostic APIs. For example, an empty wait list returns `{"error":"session_ids must not be empty"}`. If there is no corrective action, report the failure without speculating about its cause or recommending a retry. For example, a failed workflow lookup returns `{"error":"Could not read the workflow."}`.

Do not add `code`, `uncertain`, `retry_guidance`, backend or process names, exit status, stderr, or storage diagnostics to the tool reply. Preserve the underlying facts for operators in logs, history and monitoring. This separation applies to daemon-generated messages; it does not rewrite workflow content or a subagent's answer.
