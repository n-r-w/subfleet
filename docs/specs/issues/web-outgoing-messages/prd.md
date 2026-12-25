# Outgoing messages in Web Workbench

## Definitions

[Outgoing messages: terms](terms.md). A submission means one deliberate sending action, not each attempt to find out its outcome. A waiting correction is not a Queue entry.

## Context and Problem

[Approved problem statement](problem.md). [Conceptual chat views](mockup.html) illustrate the proposed interactions in both themes. The mockup opens in dark mode; this does not change the application's theme preference. The requirements and conceptual interactions are approved.

### Design boundary for every UI task

Use the existing Workbench as the visual baseline. The mockup illustrates only the message behavior and recovery interactions specified here. Do not reproduce the example screen or remove controls it omits. Each UI task must explicitly name the intended changes, require preservation of the surrounding layout, controls and interactions, and check the result against the existing Workbench in both themes and at narrow and desktop widths.

## Goal

The operator sees a sent message immediately and only needs to consider delivery when something goes wrong. A sent message records what the operator submitted, not proof that the assistant has acted on it.

## Affected Scenarios

Starting a chat, submitting several corrections during tool use, moving later work from Queue into a reply, changing settings, stopping work and returning to the same conversation after a disconnect or from another device.

## Scope and Non-Scope

See [problem boundary](problem.md#problem-boundary). This covers managed chats with any supported assistant. It does not add unsupported input types, change how a model interprets messages or promise exactly one execution by a third-party service. Existing explicit queue edits and withdrawals and deliberate chat deletion remain effective. No synchronization of private drafts.

## Requirements

### Functional Requirements

- [X] FRQ.01: From acceptance, each message remains identifiable once in the chat. Another device shows the same content and exceptions from Subfleet. A normal sent message looks the same before and after the assistant receives it.
- [X] FRQ.02: Show the submitted content as soon as acceptance is known, without waiting for any other assistant activity. Clear only the submitted draft, never later edits. Until acceptance is known, keep the original accessible and distinct from accepted work. If acceptance is refused, retain the input and explain why. If the connection breaks, show the unresolved submission in the originating browser; reconcile it when possible without treating silence as refusal or inviting a second send. If acceptance is still unknown after reconnecting, preserve the existing option to retry the original request against the original target, not a new submission. If that target has gone, retain the input and explain the outcome.
- [X] FRQ.03: When submitting a message, the button and Enter perform the same indicated action. Switching the existing sending preference preserves the draft and does not change any accepted message. Send is available as soon as the operator can compose the first message in a starting chat. The operator can submit it immediately, without waiting for the assistant to be ready. Subfleet accepts and shows it as an ordinary sent message and proceeds automatically when ready. While work is active, Queue means later work and Steer means the current reply only. For subsequent messages while a reply is pending, if Steer support is unknown at startup or absent, offer Queue by name, not Steer. A change of availability or reply during a submission must not redirect that submission. If no valid target remains, explain and preserve the input.
- [X] FRQ.04: When the chat supports Steer but it is temporarily unavailable, accept the correction immediately. Automatically send it at the first opportunity for that reply only, even if the submitting browser closes. Never change it into Queue or start another reply. If the reply ends before the correction can be sent, notify the operator of non-delivery.
- [X] FRQ.05: Allow consecutive corrections, including while a previous one awaits confirmation. Handle them in Subfleet acceptance order within the same reply, keeping individual content and outcomes. Do not combine them into one correction or allow a later one to overtake an earlier unsent one. A known refusal of one does not cancel the others if their target is still available. When no further safe opportunity exists, resolve each separately under FRQ.08. Model or thinking changes apply to later work, not to the target of an accepted correction.
- [X] FRQ.06: Show direct messages during preparation. Keep queued messages separately visible and editable until claimed for a reply. On claim, show each member once as an ordinary sent message in the conversation. Remove it from the editable Queue without an empty interval or a second copy. Preserve the existing order, grouping, pauses and explicit resume rules. Return a safely unsubmitted claimed group to a held Queue where those rules require it, not to a second recovery list. Only intentional edits change the content; withdrawing an item ends its pending status.
- [X] FRQ.07: Show accepted Send and Steer messages immediately in the conversation as ordinary sent messages, including image-only inputs. No separate waiting area, delivery progress, indicator or success badge. Confirmation alone changes neither appearance nor position. Only an actual delivery problem changes the normal presentation.
- [X] FRQ.08: Show an exception on the affected message only when a delivery problem is known: non-delivery, cancellation before delivery or a final outcome that cannot be established. Waiting for confirmation is not an exception. Stop or loss of the chat does not undo confirmed delivery. A correction that definitely never reached its target is not delivered; if it may already have reached it, report uncertainty instead. Make refusal or expiry of a correction noticeable in Workbench even while the reply continues and the operator is reading earlier output. Let the operator locate that message without forcing a scroll or marking the whole reply failed. Make the original error available on demand through the status. A notice for an off-screen message must not duplicate a visible exception. Do not overwrite a newer draft. Warn about possible duplicate work only when the operator chooses to inspect or reuse uncertain input. Keep the exception and its content available on reopening the chat, independently of any local notice.
- [X] FRQ.08.1: Keep the message body unchanged. In its metadata, show the exception status, a separate visible Restore draft link and the timestamp, without explanatory text below. Copying the message includes only its text. Restore draft puts an editable copy of the text and attachments into the composer; it does not send anything. The original stays in place with its outcome. Submitting the draft later is a new message, not a change to the original. It follows the selected action and appears at the end of the conversation when sent.
- [X] FRQ.09: Subfleet does not send one submission twice. Identical messages deliberately submitted separately remain distinct.
- [X] FRQ.10: Settings changes, delayed confirmations, recovery of a lost response, reconnection and restart must not cause another dispatch of an already sent or possibly sent message. Automatic continuation is allowed only for known unsent work still eligible for its original target. A later reply or a different chat is never an equivalent target. Stopping prevents further automatic submissions. Reopening the chat alone neither resends corrections nor releases a held queue. Preserve separate actions to restore a draft, resume a chat and resume eligible queued work.
- [X] FRQ.11: Preserve which assistants support Steer. Continue to offer Queue for follow-ups where Steer is unsupported. Lack of immediate readiness with established support follows FRQ.04, not the unsupported case. When the outcome of an individual submission is finally unknowable, report uncertainty rather than success. Neither an earlier request ending, a tool finishing nor the provider buffering a message proves delivery. Preserve the attribution of ongoing assistant output without making it appear to answer a correction it has not received.

### Non-Functional Requirements

- [X] NRQ.01: Across managed assistants and clients, the same accepted work has the same meaning. Independent updates, delayed reads, reloading or switching chats must not reintroduce a superseded copy, lose a waiting message, or make dispatched work appear editable. A disconnected device need not have current information; label stale or unresolved state and reconcile upon returning.
- [X] NRQ.02: Keep the composer usable while messages wait. Preserve deliberate reading position, following at the live end, access to the latest messages and existing Queue controls on narrow screens. Long messages, groups and attachments must remain inspectable without pushing the editor off screen. Keep ordinary chat activity separate from message delivery. Do not repeat an exception in several places. Preserve readability and the same actions in dark and light themes. Do not depend on color alone.

## Justification of Requirements

- PRM.01, PRB.01–03: FRQ.01–02, FRQ.06–08.1 and NRQ.01–02 cover continuous visibility, recovery and conflicting views. Cross-device recovery concerns accepted content, not unsent drafts or a revision archive of edited queue items.
- PRM.02, PRB.04–05: FRQ.03–05, FRQ.07–08 and FRQ.11 separate availability from support and delivery evidence. The visible order follows submission to the conversation, not subsequent delivery confirmation. The earlier Steer-labelled fallback to later work contradicts the agreed outcome. The existing startup case before support is known is distinct.
- PRM.03, PRB.06: FRQ.09–10 distinguish duplicate dispatch from a duplicate on screen. Provider-side execution counts are outside Subfleet's control.

## Approved scope decisions

These decisions constrain the solution, implementation tasks and verification. They do not replace the 14 approved requirements.

- **DEC.01 · Acceptance scope.** Use the [seven flows A–G](scenarios.md#approved-acceptance-flows) to check all 14 outcomes. Treat the requirement IDs as coverage references, not separate features or mandatory suites.
- **DEC.02 · Minimal feedback.** No new notification system, message read tracking or permanent banner. While the affected message is outside the visible conversation, give one contextual cue in the open chat; on screen use the agreed exception metadata only. Normal delivery is silent.
- **DEC.03 · One editable Queue.** Consecutive Steers may wait for the same reply in acceptance order. This does not create a second user-managed queue: no separate panel, edit, withdrawal, pause or resume for corrections. Do not mix them with later work.
- **DEC.04 · Recovery without guaranteed delivery.** Preserve content and truthful outcomes after restart. Never promise that interrupted work will finish. Only definitely unsent work still eligible for its original target may continue automatically.
- **DEC.05 · Proportionate verification.** Keep existing assertions and extend relevant coverage rather than duplicating it. Test shared behavior once per distinct failure mode and add provider-specific checks where behavior differs. No full combination matrix. Changed public behavior still needs end-to-end coverage. The [UI baseline rule](#design-boundary-for-every-ui-task) applies to every UI task.
- **DEC.06 · No duplicate dispatch.** Keep the real request-count check independently of visible copy counts. Settings changes, recovery and delayed evidence are not new instructions. A deliberate second submission, even with identical content, is new work.
- **DEC.07 · First Send during launch.** Startup delays execution, not submission. The first message is a direct Send, not a local draft or a Queue item. If launch ultimately fails, preserve the accepted content and show the delivery exception on that message. No automatic resend on a later launch. This decision changes Send eligibility only, not workflow selection or the other launch controls.

## Critical Scenarios

[Approved acceptance flows and outcome checks](scenarios.md). See the [scope review](scope-review.md) for the reasoning behind DEC.01–06.

## Open Questions

No open requirements questions.

## References

- [Antigravity observations](../acp-antigravity-steering-delivery/problem.md): evidence for the delivery reporting problem in FRQ.11, not a change to supported modes.
- [Existing Workbench behavior](../../features/web-workbench/prd.md), especially FRQ.05–10 and FRQ.13 for history, grouped queue, Stop and attachments.
- [Startup context](../web-starting-composer-and-images/prd.md) and [operating guide](../../../operation.md#direct-work-and-recover-a-chat). DEC.07 governs the first Send; the current guide's instruction to wait for readiness does not apply to the proposed behavior.
- [Evidence and controlled observations](assessment.md).
