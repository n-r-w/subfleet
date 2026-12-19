# ISS.33: The /new workspace test intermittently observes the home directory

[Problem and evidence](problem.md) · Investigation proposal · Not approved

## How to isolate the failure

Record the requested directory in the existing test peer. Control completion of the directory response and inspect the visible path before and after it arrives. Compare the fixture response with the endpoint contract before deciding whether the fixture or UI is wrong.

## Constraints and alternatives

If the fixture is inconsistent, return a listing corresponding to the requested folder and reserve home for an unscoped browse. If the correct response is overwritten, trace request ordering and fix the owner of the stale update. Do not use sleeps, retries or an assertion accepting either path.

## Verification scenarios

- SCN.01: Run the same `/new` scenario with an immediate and a deliberately deferred directory response. Verify the requested folder and final selection, retained draft attachments and absence of an unintended send.
- SCN.02: Exercise ordinary new-chat browsing without a preset directory and a canonicalized path. Repeat the focused test and full suite; report separately whether a real UI failure was reproduced.

## Open questions

QST.01: Which directory should the browser display when the server canonicalizes a requested path?
