# ISS.21: The composer does not explain why Steer becomes Queue

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Kept the composer button labeled with the actual action (`Queue`) and added a non-blocking muted fallback caption beside it when Steer is preferred but unsupported in the active chat (`web/src/components/Composer.tsx`, `ManagedControls.tsx`, `web/src/styles.css`).

## Constraints and alternatives

Do not change the stored preference. Keep temporary unavailability and unsupported attachments distinct from absent steering support. Avoid switching an already initiated submission to a later turn when capabilities change.

## Verification

Covered by `web/src/components/Composer.test.tsx`.
