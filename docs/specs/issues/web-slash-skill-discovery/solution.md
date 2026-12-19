# ISS.32: The slash menu omits skills available in the active assistant

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Publish the skills available in the active session with their names, descriptions and invocation behavior. Keep backend-specific parsing in the driver. Present them in the existing searchable slash menu without confusing them with immediately executed commands.

## Constraints and alternatives

For Pi, preserve `/skill:<name>` and following text as a model-bound prompt. Selection should allow completion of the draft before sending. Refresh the catalog on session changes and avoid stale suggestions or collisions with local commands.

## Verification scenarios

- SCN.01: Advertise an extension command and a skill with similar names. Select the skill, append a task and verify one model turn containing the intended invocation, not a standalone command request.
- SCN.02: Switch to a chat with no skills. Verify no stale entries, no broken local commands and no loss of draft text. Check the behavior of a skill removed before submission.

## Open questions

QST.01: How should skill invocations behave during an active turn when the route does not support steering?
