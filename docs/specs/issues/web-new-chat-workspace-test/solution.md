# ISS.33: The /new workspace test intermittently observes the home directory

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Fixed the `/new` workspace test fixture and settled listing assertion in `web/src/components/Composer.test.tsx` (and `web/src/test/workbench.ts`) so the requested directory response settles deterministically before assertions run.

## Constraints and alternatives

If the fixture is inconsistent, return a listing corresponding to the requested folder and reserve home for an unscoped browse. If the correct response is overwritten, trace request ordering and fix the owner of the stale update. Do not use sleeps, retries or an assertion accepting either path.

## Verification

Covered by `web/src/components/Composer.test.tsx`.
