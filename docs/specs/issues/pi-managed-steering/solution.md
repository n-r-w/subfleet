# ISS.20: Managed Pi chats cannot steer an active reply

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Implement the existing optional steering operation on the managed Pi handle. Route it through the managed RPC stream using Pi’s native steer operation. Advertise text and image support separately, according to the active route and model. Flipping the capability flags alone would still leave no operation to call.

## Constraints and alternatives

Bind the request to the selected attempt and capability revision. Distinguish insertion into Pi’s native queue from actual consumption. A running tool may finish before Pi reads the correction. If the turn ends first, preserve the draft or show the known disposition; never submit it again automatically.

## Verification scenarios

- SCN.01: Send a text correction during a tool call, then repeat with a screenshot. Verify the fake Pi peer receives exactly one steer per accepted request, with the right attachments and no new ordinary prompt.
- SCN.02: Race settlement against steering, reject a stale attempt and simulate a lost acknowledgement. Reopen history and check that no guidance is attributed to the next turn.

## Open questions

QST.01: Which supported Pi routes can acknowledge steering with images?
