# Test scenarios for background command results in Web Workbench

Sources: [requirements](prd.md) and [visual mockup](mockup.html).

## FRQ.01: Background launch stays unsettled

Confirming a background start must not settle the command row.

### Scenario

**Actor:** Subfleet Pi driver and Web Workbench.

**Pre-conditions:**
- WHILE a managed or delegated Pi session has background Bash enabled.

**Triggers:**
- WHEN the model invokes `bash` with `background: true` and Pi returns `tool_execution_end` with `structuredContent.backgrounded: true` and `task_id: "bg-1"`.

**Shall:**
- Subfleet SHALL retain the tool invocation as unsettled with background state marked, emit no premature `tool_result` containing launch receipt text, and ignore the matching `role: "toolResult"` launch message.

### How to test
- Start a gated background command in a managed Pi chat and inspect the Operator API task timeline before the command exits.
- Verify the command row remains `tool_call` with `tool_background: true`, empty result text, active icon state, and `Background` qualifier in Workbench.

### Examples
`bash` with `{"command":"sleep 30","background":true}` produces `tool_call` (`tool_background: true`), not `tool_result` with `"Bash command started in background as task bg-1"`.

## FRQ.02: Running background commands stay distinguishable alongside other work

Background commands must stay visibly running while the agent executes other tools.

### Scenario

**Actor:** Web Workbench timeline.

**Pre-conditions:**
- WHILE two background commands are running and the agent runs subsequent foreground tools (for example, `read` and `edit`).

**Triggers:**
- WHEN Web Workbench renders the active chat or subagent timeline.

**Shall:**
- Web Workbench SHALL render each running background command individually (not collapsed into an adjacent step group) with an active pulsing tool icon, live elapsed duration, and the `Background` qualifier.

### How to test
- Render a timeline containing two running background `bash` calls interleaved with completed `read` and `edit` calls in both dark and light themes at narrow and desktop widths.
- Verify both background calls remain ungrouped with `Background` and active timing while completed foreground calls group normally.

### Examples
`bash · make test` (`Background`, active) and `bash · lint` (`Background`, active) remain visible outside a `2 steps · read, edit` group.

## FRQ.03: Out-of-order and identical-command completion pairing

Each completion must pair with the exact originating invocation regardless of finish order.

### Scenario

**Actor:** Subfleet Pi driver, storage, and Web Workbench.

**Pre-conditions:**
- WHILE two background commands (`bg-1` slow, `bg-2` fast, including a variant with identical command strings) are active in the same request.

**Triggers:**
- WHEN `bg-2` finishes first and `bg-1` finishes later (including after a subsequent model continuation or Steer within the same request).

**Shall:**
- Subfleet SHALL emit `tool_result` for `bg-2` using `call_2`'s `tool_id` first, then emit `tool_result` for `bg-1` using `call_1`'s `tool_id` when it finishes, without swapping outputs or dropping either result.

### How to test
- Run a managed Pi integration test and driver unit tests where `call_1` (`bg-1`) and `call_2` (`bg-2`) finish in reverse order across turns and across a Steer.
- Also verify delegated Pi sessions (including across delegated steering) and Antigravity tmux out-of-order `SYSTEM_MESSAGE` completions.

### Examples
`call_1` (`bg-1`) receives `"slow-output"`; `call_2` (`bg-2`) receives `"fast-output"` even though `bg-2` finished first.

## FRQ.04: In-place completion update with output, status, and duration

Completion updates the original row rather than appending a disconnected row.

### Scenario

**Actor:** Web Workbench timeline.

**Pre-conditions:**
- WHILE a chat displays running background commands `cmd-ok` (succeeds with output), `cmd-empty` (succeeds with empty output), and `cmd-fail` (fails with exit code 1).

**Triggers:**
- WHEN completion events arrive for each command.

**Shall:**
- Web Workbench SHALL update each original row in place, remove its `Background` qualifier, display the clean success icon for `cmd-ok` and `cmd-empty` and red failure icon for `cmd-fail`, freeze duration at actual start-to-completion time, show `Result` (`(no output)` for empty stdout/stderr) or `Error` alongside original `Arguments`, and keep failed commands ungrouped.

### How to test
- Drive live SSE updates and cold snapshot loads for success, empty-output success, and failure completions; verify row position, icon state, duration, and expanded body.

### Examples
`cmd-fail` displays red failure icon, `Error` block with `"boom\n\nCommand exited with code 1"`, and original `command` argument.

## FRQ.05: Persistence without extra turns or agent repetition

History must retain command results across reloads without creating new turns.

### Scenario

**Actor:** Subfleet persistence, webmonitor, and Web Workbench.

**Pre-conditions:**
- WHILE a background command completed and the agent's final answer does not repeat the command output.

**Triggers:**
- WHEN the user reloads the chat or navigates paginated history spanning the original call and its late completion.

**Shall:**
- Subfleet SHALL return the original command row paired with its completion output, status, and timestamps, with no synthetic user prompt, assistant turn, or standalone system turn created for the `entry_appended` event.

### How to test
- Complete a managed Pi E2E request whose assistant answer omits the command output; query `GetTask` (including pagination across many intervening events) and confirm one attempt, one command row with real output and timestamps, and no extra turn.

### Examples
Assistant replies `"Done."`; reloading the chat still shows `bash · printf secret-42` expanded with `Result: secret-42`.

## FRQ.06: Isolation from foreground commands, launch errors, and other custom entries

Unrelated tool calls and custom entries must keep their existing behavior.

### Scenario

**Actor:** Subfleet Pi driver.

**Pre-conditions:**
- WHILE a Pi session executes foreground `bash`, a failing background launch (`isError: true`), and other `entry_appended` custom entries (such as RM41 subagent result messages).

**Triggers:**
- WHEN those events arrive on the RPC stream.

**Shall:**
- Subfleet SHALL settle foreground `bash` and immediate launch errors normally on `tool_execution_end`, and SHALL ignore `entry_appended` entries whose `type` is not `custom_message` or whose `customType` is not `background-task-result`.

### How to test
- Exercise driver unit tests with foreground `bash`, immediate launch error, and non-matching `entry_appended` (`customType: "subfleet-subagent-result"` and non-custom entry types).

### Examples
A `subfleet-subagent-result` `entry_appended` produces zero `ToolResult` progress events.

## FRQ.07: Unsettled background command after Stop or terminal failure

Stopping or failing before completion must not display a false success.

### Scenario

**Actor:** Web Workbench timeline.

**Pre-conditions:**
- WHILE a command has started in the background (`tool_background: true`) and has not reported a completion result.

**Triggers:**
- WHEN the owning attempt or turn settles (for example, Stop or terminal model failure).

**Shall:**
- Web Workbench SHALL stop animating the command as pending, render a calm muted `No result` qualifier instead of a completion state, omit a bogus completion duration, and keep the row outside succeeded step groups.

### How to test
- Render a settled attempt (stopped and failed) containing an unsettled `tool_call` with `tool_background: true` in both Main Chat (`History`) and Subagent Detail (`TranscriptView`), and verify in a managed Pi Stop E2E scenario.

### Examples
Stopped chat displays `[tool] bash · sleep 60   No result  01:21` with original arguments and no fake `Result` block.
