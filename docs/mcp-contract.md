# MCP tool contract

Subfleet exposes seven tools to an orchestrator. Each tool description and each input description below is the text advertised by `tools/list`. All input fields are required unless marked optional. Examples show the JSON payload, without the MCP transport envelope.

A stdio host can run `subfleet mcp [--url daemon-url]` to connect to the running daemon. The default origin is `http://127.0.0.1:7337`; a bare origin selects `/mcp`. Supply `--url` for a daemon on a different loopback listener. The bridge inherits `SUBFLEET_CALLER` and `SUBFLEET_DEPTH` and lets the daemon bind them to the MCP connection. It does not start a daemon or change tool inputs or results. See the [transport architecture](arch.md#components) for the bridge lifecycle.

## `init`

> Call once per conversation to delegate coding tasks to subagents. Pass the returned orchestrator_token only to the other tools in this group. Use list_subagents to choose a subagent, start to assign a task, and wait to get its answer.

**Input:** `{}` (no parameters).

**Output:** `{"orchestrator_token":"<token>"}`. Treat the token as an opaque string. The other six tools use it to identify the orchestrator and its sessions.

## `list_subagents`

> List the subagents you can start and what each one does.

**Input fields:**

- `orchestrator_token` (string): Bearer returned by init.

**Input:** `{"orchestrator_token":"<token>"}`

**Output:** `{"subagents":[{"name":"reviewer","description":"Reviews code changes."}]}`. Use `name` in `start` and `description` to choose a subagent. An empty list is `{"subagents":[]}`.

## `start`

> Start a subagent on a task in the background and return its session_id.

**Input fields:**

- `orchestrator_token` (string): Bearer returned by init.
- `subagent` (string): Name from list_subagents.
- `prompt` (nonblank string): Task for the subagent.
- `cwd` (string): Absolute working directory.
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

**Output:** `{"session_id":"sf-1"}`. The task was accepted. Use `wait` for the answer. A session ID is local to the orchestrator that received it.

## `send`

> Send a follow-up message to the subagent in an existing session.

**Input fields:**

- `orchestrator_token` (string): Bearer returned by init.
- `session_id` (string): Session ID returned by start.
- `message` (nonblank string): Follow-up prompt.

**Input:** `{"orchestrator_token":"<token>","session_id":"sf-1","message":"Also check the default timeout."}`

**Output:** `{}`. The message was accepted; use `wait` for the result in the same session.

If delivery cannot be confirmed, return a tool error with this payload:

```json
{"error":"Could not confirm message delivery. Check the session with status. Retry only if you can confirm the message was not processed."}
```

## `status`

> Show the status of one subagent session or list all your sessions.

**Input fields:**

- `orchestrator_token` (string): Bearer returned by init.
- `session_id` (optional string): Session ID returned by start; omit to list owned sessions.

**Input:** `{"orchestrator_token":"<token>","session_id":"sf-1"}` for one session, or `{"orchestrator_token":"<token>"}` for all owned sessions.

**Output:**

```json
{"sessions":[{"session_id":"sf-1","subagent":"reviewer","description":"Review configuration changes.","status":"idle","outcome":"completed"}]}
```

Both calls return a `sessions` array. The list is empty if the orchestrator has no sessions. Each entry contains `session_id`, `subagent`, the original `description`, and `status` (`starting`, `running`, `idle`, `suspended`, or `error`). The optional `outcome` describes the task (`completed`, `failed`, or `stopped`); omit it while the outcome is unknown. Use `wait` to read the answer.

## `wait`

> Wait for results from one or more subagents. When wait returns timed_out: true, subagents are still running: call wait again and do not poll status or other tools.

**Input fields:**

- `orchestrator_token` (string): Bearer returned by init.
- `session_ids` (nonempty array of strings): Session IDs returned by start.
- `mode` (optional string, `all` or `any`, default `all`): Return when any or all of the requested subagents finish.
- `timeout_seconds` (optional positive number in seconds, default `1800`): Wait limit in seconds (default 1800). Omit unless a specific limit is needed. Timing out does not stop work.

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

Only completed tasks include `response`, even when the answer is an empty string. A failed task is a result, not a tool error. On timeout, add `"timed_out":true` and return any results already available. If none are available, return `{"timed_out":true,"results":[]}`. Call `wait` again for the outstanding sessions.

## `stop`

> Stop work in a subagent session. Use send to continue the same session later.

**Input fields:**

- `orchestrator_token` (string): Bearer returned by init.
- `session_id` (string): Session ID returned by start.

**Input:** `{"orchestrator_token":"<token>","session_id":"sf-1"}`

**Output:** `{"outcome":"stopped"}` if the work was stopped. If the task had already finished, return its actual outcome: `{"outcome":"completed"}` or `{"outcome":"failed"}`.

## Tool errors and operator diagnostics

A tool-level failure returns `isError: true` and a payload with one string field, `error`. JSON-RPC protocol errors (for example, an unknown tool) and transport failures are reported separately, outside this tool result. Tell the orchestrator what it can correct or do next. For example, an empty wait list returns `{"error":"session_ids must not be empty"}`. If there is no corrective action, report the failure without speculating about its cause or recommending a retry. The text and structured MCP representations communicate the same information.

Do not add `code`, `uncertain`, `retry_guidance`, backend or process names, exit status, stderr, or storage diagnostics to the tool reply. Preserve the underlying facts for operators in logs, history and monitoring. This separation applies to daemon-generated messages; it does not rewrite a subagent's answer.
