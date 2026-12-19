# ISS.22: Related queued messages reach the assistant in separate turns

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Take a stable snapshot of the pending group when dispatch begins. Preserve each message ID, revision and attachment list in history. Submit one turn with ordered sections and explicit image references where the transport cannot interleave text and images. New arrivals belong to the next group. Revise FRQ.07 and its examples before changing dispatch.

## Constraints and alternatives

Validate the aggregate before consuming anything. Two valid three-image messages exceed the current four-image ceiling; the combined size limit is 12 MiB. Prefer keeping the whole group editable with an actionable explanation over silent splitting. An alternative is explicit user-approved splitting. Restore a definitely unsent group in order, and do not replay uncertain deliveries.

## Verification scenarios

- SCN.01: Queue A with image 1, B with image 2 and two replies. Edit B, withdraw one reply, finish the active turn and inspect the driver input and persisted history. Expect one submission, three distinct user messages and no orphaned image.
- SCN.02: Exercise overflow, a new arrival during dispatch, pre-send failure, lost acknowledgement and restart. Confirm there is neither silent loss nor a duplicate turn.

## Open questions

QST.01: If a group exceeds the host or model budget, keep it pending or offer explicit splitting?
