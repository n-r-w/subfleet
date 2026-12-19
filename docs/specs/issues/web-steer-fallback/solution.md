# ISS.21: The composer does not explain why Steer becomes Queue

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Keep the button labeled with the actual action. When Steer was requested but the session does not support it, show a compact explanation beside the action, for example “This chat cannot steer. Sends after the current reply.” Use the same accessible description for keyboard users.

## Constraints and alternatives

Do not change the stored preference. Keep temporary unavailability and unsupported attachments distinct from absent steering support. Avoid switching an already initiated submission to a later turn when capabilities change.

## Verification scenarios

- SCN.01: Compare Queue preference, supported Steer, unsupported Steer and idle Send. Only the unsupported preference needs a fallback explanation.
- SCN.02: Switch chats with a draft, add an unsupported image and finish the active turn. Verify correct labels, timing, preserved input and absence of stale notices.

## Open questions

QST.01: Should the explanation be shown continuously or only when the action first changes?
