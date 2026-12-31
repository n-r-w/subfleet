# ISS.59: Keep nested Pi tool calls inside `codemode`

In Web Workbench, show one top-level invocation for each `codemode` call, even when its script starts background work.

## Key definitions

A **nested call** is a tool invoked by a `codemode` script. A **direct call** is a tool invoked independently of that script. A background command can keep running after the script returns.

## Problem statement

As an operator following a Pi session, I want to see what a script is still running without mistaking its internal commands for additional top-level calls.

## Current state

In Subagent Detail, a `codemode` script that launches a background `bash` command can split a collapsed group into two groups separated by a bare `bash` row. The row does not identify the command. When the command succeeds, the groups merge and the `bash` count includes that nested call. Ordinary nested calls in the same session did not appear separately.

The Pi session journal showed a background `bash` invocation without arguments. The parent `codemode` result identified the same invocation and included a command excerpt. The standalone row therefore obscured both the command and its relationship to the script.

## Target picture and scope

Apply the same nesting rules to newly recorded Pi calls in Main Chat and Subagent Detail. Leave previously recorded history unchanged. Keep direct calls, including direct background `bash` commands, under the [existing background command rules](../../features/background-command-results/prd.md). This issue narrows the individual visibility rule in FRQ.02 for nested calls only. Tool execution and result delivery to the agent are unchanged.

## Dependencies and preconditions

Pi identifies nested calls by their parent. A script returning and its background commands finishing are separate events.

## Requirements

- FRQ.01: Count each `codemode` invocation once. Nested calls, foreground or background, must neither create top-level rows nor contribute to top-level tool counts or split step groups.
- FRQ.02: Show activity on the parent while any nested command is running, including in a collapsed step group. Returning from the script alone must not clear that activity. Stop indicating activity when all work finishes or the session stops.
- FRQ.03: Expanding `codemode` must expose the nested commands, their individual states and available results. Keep failures and missing results distinguishable from success even when the script itself succeeded.
- FRQ.04: Preserve the independent display and counting of direct calls, including a direct `bash` running concurrently with an identical nested command.
- NRQ.01: Keep parentage, counts and outcomes consistent across live updates, reloads and history pagination in both views.

## Acceptance scenarios

Run each scenario in both Pi views.

- SCN.01 (FRQ.01, FRQ.02, FRQ.03): A script reads a file and starts `task check` in the background. After the script returns, the group shows one `codemode` and no additional `read` or `bash` count. The parent remains active. Expand it to see `task check` running, then its result without a change in group membership.
- SCN.02 (FRQ.02, FRQ.03, NRQ.01): Two nested commands finish in reverse order. The second fails first. Reload while the first is running, then revisit the group through history. The failure stays with the second command and the first retains its own status and output. If the session stops before the first reports a result, show it as unresolved rather than successful or still running.
- SCN.03 (FRQ.01, FRQ.04): Run the same command directly and through `codemode`. Only the direct invocation gets its own running `bash` row and contributes to the `bash` count after success.

## Expected behavior change

The operator follows the script in the timeline and inspects its work inside the script details. A nested background command finishing changes its status, not the structure of the timeline.

## Constraints and risks

- Treating script completion as command completion would hide outstanding work or failures (impact: medium).

## Assumptions

None.

## Open questions

None.

## References

- [Background command scenarios](../../features/background-command-results/scenarios.md): direct command lifecycle and result pairing.
- [Pi delegated stream](../../../../internal/infra/driver/pi/submission/rpc_stream.go) and [Pi managed stream](../../../../internal/infra/driver/pi/submission/managed_stream.go): the two event paths to verify.
