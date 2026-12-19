# ISS.24: A pending edit prevents opening another message

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Keep a single editor. Replace its local draft directly from the selected pending revision and transfer focus. Do not send a save, resume or second pause between A and B. Keep the saved version of A, including its original attachments.

## Constraints and alternatives

Recheck the target before discarding the current draft. If B was removed or changed in another tab, keep A visible and explain the conflict. Distinguish switching drafts from switching during an unacknowledged save.

## Verification scenarios

- SCN.01: Modify A, add an image and select B. Reopen A and verify its original text and images. Complete the active reply during the switch and check that nothing was dispatched.
- SCN.02: Remove B from another tab just before switching. Verify the operator can still recover A and no stale revision is saved.

## Open questions

QST.01: How should a pending save or remote conflict be represented during a switch?
