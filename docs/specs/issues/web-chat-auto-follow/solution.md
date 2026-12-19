# ISS.34: Preserve follow mode across message submission

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Diagnose the transition

Start with two browser runs at the bottom of a scrollable history, using the same viewport and message. Use direct Send while idle in one and Queue during an active turn in the other. Follow the queued message through actual dispatch, not just insertion into the queue. Compare the distance to the bottom, visible last item, row count and follow-state changes before Send, during pending delivery, after acknowledgement and during streaming. Repeat with a multiline draft and an image. Distinguish an actual user scroll from a temporary change in content or viewport height.

Virtuoso follows appended items when already at the bottom. A changing footer, a resized composer or a growing answer can move the bottom without an append. These are hypotheses to test, not confirmed causes.

## Recommended approach

Preserve the operator’s intent across the confirmed layout transition. If following before submission, keep the end visible as the pending message becomes a persisted row and as the active reply grows. Use the existing virtual list’s measurement and follow mechanisms. Verify the footer itself is visible, not just the last indexed row.

If the operator scrolls up during delivery, stop following immediately. Latest should restore following, not just jump once. Keep reading positions scoped to the task. Avoid unconditional scrolling on every event, fixed delays or clearing all saved positions.

## Verification scenarios

- SCN.01: From the bottom, send twice in a long conversation. Delay acknowledgement, stream several updates into one answer and append a tool result. Check the newest content stays visible without pressing Latest.
- SCN.02: Send a multiline draft with an image. Let its preview load late and replace the pending footer with the accepted message. Check the viewport does not remain above the newest content.
- SCN.03: Scroll up while the response streams. The visible passage stays stable. Press Latest and verify subsequent updates follow again.
- SCN.04: Compare an initially empty chat, a rejected send and switching back to a task with a saved reading position. Use a real layout engine; a test that only counts rendered messages cannot establish scroll behavior.

- SCN.05: Compare direct Send and Queue through completion of their respective replies. Record when Latest first appears without user scrolling. Both paths should keep following; check that a fix for direct Send preserves the working Queue path.

## Open questions

QST.01: If the operator is already reading older messages before pressing Send, should that explicit action return to the bottom? Treat this as a separate policy decision from losing an existing follow state.
