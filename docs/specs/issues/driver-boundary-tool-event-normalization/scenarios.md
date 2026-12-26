# ISS.53: Critical tool event scenarios

## FRQ.01: A quoted search has a separate name and subject

### Scenario

**Actor:** Driver and applicable profile.

**Pre-conditions:** The backend identifies an operation and supplies a target and a descriptive title.

**Triggers:** A call arrives with extra quoting in the title.

**Shall:** Emit the identified name and the target without the title's extra quoting, retaining literal characters in the target.

### How to test

Compare the emitted fields and persisted event with the decoded input. Repeat with a command containing literal backslashes.

### Examples

Given an explicit name `search_web` and query `"knights-analytics/hugot" rerank`, the name is `search_web` and the subject is `"knights-analytics/hugot" rerank`. A path such as `C:\work\repo` retains both separators.

## FRQ.02: Unknown formats remain useful without invented identities

### Scenario

**Actor:** Driver and history consumer.

**Pre-conditions:** The exact tool or server is not supplied.

**Triggers:** A descriptive title, a recognizable name-only title or an unfamiliar title arrives.

**Shall:** Use only the available evidence. Keep unclassified calls visible and preserve useful context.

### How to test

Replay generic ACP calls with and without a category, structured target or identifiable name. Compare the normalized event and visible row.

### Examples

- A quoted “on Web” description with reliable category `search` and a query yields a search label and the query, not an inferred `search_web` identity.
- An opaque description without a category or target yields a neutral label and the description as context.
- An identifiable `read_file` name stays intact. A bare `workflow_exit` without server evidence is not a verified Subfleet call.

## FRQ.03: Updates refine rather than degrade a call

### Scenario

**Actor:** Driver and history consumer.

**Pre-conditions:** An invocation is already visible.

**Triggers:** A title-only patch, a late identified result or a replacement input arrives.

**Shall:** Keep one invocation, the best supported identity and the latest supplied input. Preserve the final outcome.

### How to test

Compare the call, each update and the settled row after reload. Repeat with a failed result and with an explicit empty replacement input.

### Examples

A named search followed by a “Done” title retains its name and query. A previously unnamed call later identified as `github/create_issue` gains that identity without a second row. An explicit empty input clears stale argument-derived context.

## FRQ.04: Tool-owned fields survive normalization

### Scenario

**Actor:** Driver, storage and history readers.

**Pre-conditions:** A third-party MCP tool accepts fields resembling native backend aliases.

**Triggers:** The tool is invoked through a recognized wrapper or directly.

**Shall:** Preserve all tool-owned names and values after decoding the envelope, including on failure.

### How to test

Exercise Antigravity ACP and tmux with wrapped and eager calls. Compare the inner input with persisted and raw history and with expanded, non-redacted fields. Include a native command as a control.

### Examples

`{"command":"A","command_line":"B","options":{"exitCode":0,"enabled":false}}` retains both distinct strings and nested types. With only `command_line`, the key is not renamed. A native command may still provide its command line as the subject.

## FRQ.05: Group counts and individual calls agree

### Scenario

**Actor:** Web Workbench.

**Pre-conditions:** One activity group contains repeated invocations with different subjects.

**Triggers:** An operator reviews the live group, expands calls and reloads the same history.

**Shall:** Count calls by operation within the group, show each subject once per collapsed row and keep outcomes individually accessible.

### How to test

Check managed chat and delegated transcript views. Include a failed call and two servers offering the same tool name.

### Examples

Three identified searches produce `search_web (3)`, not three quoted query labels. The failed search remains separately inspectable. `alpha/find` and `beta/find` remain distinct.

## NRQ.01: Consumers do not depend on backend formatting

### Scenario

**Actor:** Driver and downstream consumers.

**Pre-conditions:** Equivalent calls have different backend encodings.

**Triggers:** A backend changes its title format without changing the operation or arguments.

**Shall:** Resolve the difference before publication. No consumer requires backend-specific interpretation.

### How to test

Inspect the driver output and downstream handling for all five paths in scope. Replay equivalent normalized records through storage and both Web Workbench projections. Verify the same presentation without provider-selected parsing.

### Examples

Changing a title's quotation style while keeping an explicit name and query does not change either field or require a new rendering rule.
