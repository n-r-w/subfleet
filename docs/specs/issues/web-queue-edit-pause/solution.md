# ISS.23: Finishing an edit leaves the queue paused

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Remove Resume from ordinary editing. Distinguish an edit-owned pause from a pre-existing or newly imposed recovery hold. Release only the edit pause on successful save or cancel. If idle, dispatch eligible work immediately; otherwise wait for successful settlement. Switching edits must not release the pause.

## Constraints and alternatives

For Stop or failure, prefer an explicit compact send action limited to the held state. Alternatively include held messages with the next manual send after making that behavior clear. Decide how to recover from a closed editing tab without releasing another tab’s hold. Reconcile the idle-only wording with actual behavior.

## Verification scenarios

- SCN.01: Save, cancel and remove the final item both during work and after settlement. Check that the ordinary path never needs Resume and that each message is delivered at most once.
- SCN.02: Stop while editing, fail a save, disconnect a tab and send directly during a pre-existing hold. No stale edit completion may override a newer stop.

## Open questions

QST.01: After a stop or failure, require a dedicated send action or include held messages with the next direct send?
