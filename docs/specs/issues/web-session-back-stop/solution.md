# ISS.27: Back and Stop are adjacent in subagent details

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Move Back to the leading edge before the title. Keep Stop at the trailing edge. Let the title wrap or truncate between them rather than allowing both controls to collapse into a single cluster. Preserve a clear keyboard focus order.

## Constraints and alternatives

Keep Back anchored when the session finishes and Stop disappears. Retain the existing descendant review. Do not require an extra confirmation on every intentional leaf stop merely to compensate for adjacent targets.

## Verification scenarios

- SCN.01: Open a running leaf, use Back with pointer and keyboard, and verify navigation issues no stop request. Return and stop intentionally. Repeat with descendants and verify scope review.
- SCN.02: Check a long title, narrow width, zoom and live completion. Verify the controls stay separated and Back never moves under the pointer when status changes.

## Open questions

QST.01: Should the same leading Back placement apply to review views without Stop?
