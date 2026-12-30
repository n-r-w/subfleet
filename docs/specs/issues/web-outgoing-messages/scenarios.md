# Test scenarios for outgoing messages in Web Workbench

[Approved requirements](prd.md) · [Problem](problem.md) · [Terms](terms.md) · [Interaction reference](mockup.html)

These are approved acceptance checks, not test results. The [scope decisions](prd.md#approved-scope-decisions) govern execution.

## Approved acceptance flows

1. **A. Direct Send:** Hold initial launch of a newly created chat. Submit before readiness, inspect from a fresh device and type a newer draft. Release launch for success or fail launch after acceptance. Check immediate visibility, no second copy, no automatic resend after failure and preservation of the newer draft. Refusal before acceptance and Send that reopens a released chat are separate controls, not substitutes for this case. **Checks:** FRQ.01–03, .06–07, NRQ.01–02.
2. **B. Busy Steer:** During a Pi tool call accept two corrections. Include editing and withdrawal on either side of the dispatch cutoff. Check the actual route, ordering, closing the first browser, and transfer from above the editor into history without splitting output. Alternate endings: safe refusal followed by the next correction, or expiry while still unsent. Include supported preparation, a stale submission gesture and an image-only input. Never deliver to a successor. **Checks:** FRQ.01, .03–05, .07–08, .11, NRQ.01–02.
3. **C. Queue handoff:** Observe insertion, edit or withdrawal, grouped claim up to an edit boundary, preparation, delivery and the safe return of a never-sent group. Delay the queue view versus history in both orders. Verify membership, attachments and one representation throughout, including intentional equal texts. **Checks:** FRQ.01, .06–07, .09, NRQ.01–02.
4. **D. One user action, one dispatch:** In the Codex response-before-confirmation window change a next-reply setting. Count actual requests and check the new setting on the next reply. Deliberately submit equal text twice as a control. Count requests during A and C too, without repeating the Codex-specific timing everywhere. **Checks:** FRQ.05, .09–10.
5. **E. Failure and recovery:** Compare pre-dispatch Stop, refusal, cancellation and uncertain delivery, including from earlier history and a second device. Verify status details, copy, restoration without sending or overwriting, and explicit resubmission as new work. Check both direct restoration and inspection of uncertain content. A confirmed message remains normal after a later failure. **Checks:** FRQ.01, .08, .08.1, NRQ.02.
6. **F. Interrupted work:** Distinguish unanswered acceptance from uncertain delivery. Reconnect or retry only the original request. Check restart for known-unsent ordinary work, the held-group return, an unsent Steer whose target disappears and a possibly sent Steer. Check the confirmed control. Reopening, restoring and resuming Queue remain independent. **Checks:** FRQ.02, .04, .06, .08, .10, NRQ.01.
7. **G. Provider-specific evidence:** Retain Pi buffering and Codex confirmation observations from B and D. Exercise the recorded Antigravity response and output ordering independently, including loss before conclusive evidence. Verify generic ACP offers Queue. Preserve existing support. Do not claim the assistant used a correction based solely on a later output fragment. **Checks:** FRQ.03–04, .07, .11.

The 14 sections below describe the outcomes to check **within these flows**. They are not 14 separate suites. Use alternate runs when outcomes are mutually exclusive. Reuse an existing check where it already establishes the same result.

## Observation rules

- Use a managed Workbench chat. Compare what the operator can see with what a controllable assistant actually receives, in which reply and in what order. Count deliberate submissions, not matching text. A grouped request can carry several distinct messages. No real model response is needed.
- Inspect the conversation during each pause, not just at the end. Observe the transition itself for disappearance or overlapping copies. When the check calls for a second device, open the same chat with no browser data from the submitting device. A reload in the original tab is a separate check.
- Cover Send and Queue on Pi, Codex and both generic and Antigravity ACP. Cover Steer on Pi, Codex and Antigravity ACP where currently supported. Check the unsupported route on generic ACP. Use each assistant's existing capabilities for attachments and settings. Exercise distinct provider behavior where specified; common presentation cases do not require a full cross-product.
- For every UI check, use the existing Workbench as the visual baseline. The mockup illustrates only the agreed behavior. Do not copy its page layout or omit existing controls. Check the changed views in dark and light themes, at desktop and narrow widths.

## FRQ.01: The same accepted content is accessible from a fresh device

### Scenario
**Actor:** Operator moving between devices.

**Pre-conditions:** The first device can submit a message. The assistant can delay taking it in.

**Triggers:** Submit a message, close the first browser after acceptance, and open the chat elsewhere before and after the assistant receives it.

**Shall:** The second device shows each non-withdrawn message once with its latest saved content, attachment association and any final exception. It needs no local draft or previous visit. Private unsent text is not transferred.

### How to test
Repeat for a direct Send held during preparation, an accepted Steer during tool use and an editable Queue item. Open the attachment on the second device. Repeat after a known failure. Check the original browser again after reconnecting.

### Examples
Send `Check the highlighted line` with a screenshot. Type `private notes` without submitting. Only the instruction and its screenshot are available in the second browser.

## FRQ.02: Acceptance, refusal and an unanswered submission are distinct

### Scenario
**Actor:** Operator submitting a message while the connection is slow or unreliable.

**Pre-conditions:** A valid sending action is offered. The operator can continue typing before the result arrives.

**Triggers:** Delay acceptance, refuse the submission, lose the request before acceptance, or lose the response after acceptance. Reconnect and resolve the original submission.

**Shall:** Until acceptance is known the original is accessible, not falsely recorded as sent or refused. Acceptance shows the content immediately in its proper place and clears only the submitted draft. Refusal explains the problem and retains the input. Reconciliation or retry of the original request never creates a second message or redirects it to a new reply.

### How to test
Run each alternative independently. Type a different draft while submitting. On connection loss, check the originating browser while offline and on return. Where acceptance remains unknown, use **Retry original request**. Compare the number of messages at the assistant and in Workbench. Repeat with the target reply ending before retry.

### Examples
The response to `Check permissions` is lost, but Subfleet accepted the correction. Recovery finds one correction; `Also check ownership` remains in the editor. If the original request never arrived and the reply ended, retry delivers nothing to its successor and the operator can recover the text.

## FRQ.03: The displayed action matches Enter and click

### Scenario
**Actor:** Operator using keyboard or pointer.

**Pre-conditions:** A chat is starting, idle, working with known capabilities, or finishing a reply.

**Triggers:** Submit through the displayed button and, in an equivalent run, Enter. Switch the sending preference with a populated editor. Change the active reply during a submission gesture.

**Shall:** Both gestures perform the indicated action or safely decline a stale gesture. Idle and initial input use Send. During work, unsupported or not-yet-known support offers Queue by name. Temporarily busy supported Steer remains Steer. Switching preferences preserves the draft and does not change accepted work. No stale gesture starts different work.

### How to test
Keep the new assistant unavailable until the first submission has been accepted. Check that the ordinary message and any attached image appear immediately on both devices, that the assistant has received no input yet, and that no second launch occurs. Close the submitting tab. On readiness the assistant receives the original input once without further interaction. In a separate run, fail the launch after acceptance: the message stays in place with Not delivered and Restore draft; retrying the launch alone does not resend it. Check the next action before capabilities are known and again after discovery. In a supported chat, switch between Queue and Steer. Hold the pointer down on Steer, finish the reply, then release. Separately let a submitted correction arrive too late.

### Examples
`Only inspect files` must not become a new Send or Queue entry when the button changes during the gesture. A refused late submission leaves its content available.

## FRQ.04: A temporarily blocked correction belongs only to the same reply

### Scenario
**Actor:** Operator directing a busy assistant.

**Pre-conditions:** Steer support is established. The reply is preparing or an earlier correction prevents immediate delivery.

**Triggers:** Submit a correction, close the submitting browser and either make delivery possible or finish the reply first.

**Shall:** Subfleet accepts it immediately as Steer. It appears above the editor under Steering and never enters Queue. At the first safe opportunity it reaches that reply without another user action. If the reply ends before dispatch, the operator sees non-delivery; a later reply never receives it.

### How to test
Hold each prerequisite separately. Check a fresh device during the wait. Release only the relevant prerequisite, leaving the reply active and unrelated output quiet. In the alternate run, end the reply while the correction is definitely unsent and allow a legitimate queued follow-up to start.

### Examples
`Skip Windows` is accepted during Linux analysis. It reaches that analysis once, or is marked not delivered. The later `Write the report` task never includes it.

## FRQ.05: Consecutive corrections have separate outcomes

### Scenario
**Actor:** Operator submitting several corrections to one reply.

**Pre-conditions:** The assistant supports Steer and is still working. A previous correction has not yet been confirmed.

**Triggers:** Submit further corrections, change next-reply settings, then deliver or refuse individual corrections.

**Shall:** Each accepted correction appears immediately and once, retains its latest saved content unless withdrawn and has its own outcome. Eligible corrections reach the same reply separately in acceptance order. A definitive refusal does not discard the next eligible correction. Settings changes neither retarget nor repeat them.

### How to test
Observe three corrections one at a time. Confirm the first, refuse the second and allow the third. Repeat with the reply ending while one may have reached it and another is known unsent. Check both device views and the assistant's received instructions.

- Hold B for editing while A can still dispatch and C waits. Keep an independent Queue edit and a main draft. Confirm A and stream more output. B and C must not dispatch. Save B with changed text and an attachment; verify only the saved version reaches the original reply, then C. Repeat with Cancel: only the previous saved B is eligible. Verify Queue remains held. Reverse the order of releasing the holds.
- Withdraw B instead. Verify zero writes for B, no failure or historical copy, and C proceeds when eligible. Replay a stale receipt, an old page and a duplicate withdrawal after reconnect. A stale editor on another device cannot restore B or overwrite a newer revision.
- Race Edit and Withdraw separately against dispatch authorization, including preflight with the old text already loaded. If the action wins, the old job cannot write. If authorization wins, **Sending** replaces both controls before confirmation even during streaming; a stale click explains the conflict without claiming success. Check actual write counts and persisted content.
- Close or disconnect the editing tab. Verify the hold persists and another client can explicitly release it without receiving private edits. Separately let the reply end with the editor open. Show the last saved B as not delivered, preserve unsaved text and attachments locally, and keep the main draft untouched. Neither B nor C moves to a successor.

### Examples
`Read A`, `Read B`, `Read C` are separate corrections. Refusing B does not mark A or C failed. If B's outcome instead remains unknowable and C was never sent, only B is uncertain; C was not delivered.

## FRQ.06: Queue transfers each message exactly once to the conversation

### Scenario
**Actor:** Operator managing later work.

**Pre-conditions:** A reply is active with ordinary follow-ups and a supported prompt-bound instruction that must run separately.

**Triggers:** Append, edit and withdraw pending work. Complete the reply, pause preparation of the next group, then either proceed or interrupt before any member was sent.

**Shall:** Pending later work is individually editable in Queue. On claim, the selected members appear once as ordinary conversation messages, in order, without an editable duplicate or a blank interval. Unclaimed items remain in Queue. A safely unsubmitted group returned to a held Queue appears only there. An explicit resume continues from the oldest eligible work. An uncertain submission is not silently returned for replay. Editing blocks only that member and its successors, without overriding other claim restrictions.

### How to test
Inspect the list immediately after acceptance and while its refresh is delayed. Exercise automatic claim and manual resume. Open a second device during preparation. Compare actual content, grouping and image order at the assistant. Check safe return on interruption before sending. Reuse existing edit, pause and overflow checks; extend only for a changed outcome.

Queue A, B, C and D as ordinary messages. Edit C while a reply runs. Finish that reply: only A and B form the next request. Verify C stays editable by its owner, D never passes it, and a fresh client sees the hold. Save C as C2: on the next opportunity claim C2 and D. With Cancel, claim C and D. If the edit ends before the first claim, all four may still form one group.

Repeat with A held (no empty request), an earlier prompt boundary, and attachments that exceed the group budget only beyond the hold. Switch the edit from C to B before claim: only A may leave. Race a stale edit against claim. Check both recovery pause and safe return of the prefix: neither Save nor Cancel clears a recovery pause, and Resume never sends a held item. Verify the same no-overtaking rule with consecutive Steers in B.

### Examples
Enqueue `A` with image A, `B` with image B, then a skill invocation. Edit B to `B2`, append and withdraw `C`. A and B2 form one reply with two visible messages and the correct images. The skill remains separate. If the group is stopped before sending, A and B2 return in order, paused, with no second recovery copy.

## FRQ.07: Visible corrections without splitting the answer

### Scenario
**Actor:** Operator following a live chat.

**Pre-conditions:** Workbench is showing the latest messages. The assistant can keep working without confirming a new instruction.

**Triggers:** Accept a correction during streaming. Deliver confirmation and the end of the message in either order.

**Shall:** The correction is immediately accessible under Steering above the editor, with controls only while withdrawal is safe and never counted in Queue. Keep the current answer intact. Neither confirmation during a message nor a break while delivery is unresolved moves it. Once both conditions hold, show it once in history at the next safe position with the original time, attachments and no success indicator. Direct Send and claimed Queue messages stay in history throughout. Compare confirmation before and after the output break. While the correction cannot be withdrawn, the same Sending pill stays visible without hover until transfer or an exception. Verify no intermediate confirmation label, no pill in history and no duplicate status on failure.

### How to test
Run the same placement checks for every supporting backend using its native evidence where available. Split a sentence across chunks, accept two corrections between chunks and keep an editable Queue item. Confirm before the suffix, or finish the block first and delay evidence, including until another message is streaming. Check an idle gap, tool use, an image-only correction and an unresolved outcome at final drain. Show a definitive refusal immediately even if an earlier correction is unresolved. Inspect both devices before and after transfer, reversing receipt and stream order, reloading during the wait and after placement. Check no missing frame, duplicate, reordered correction or changed Queue count. Compare slow Send and claimed Queue controls.

### Examples
`The runner uses Node ` + `22.` remains one message, followed by `Check the Linux runner first.` and `Skip the Windows job.` in that order. Compare the streaming, confirmed, waiting and history views in the mockup.

## FRQ.08: Exceptions describe the affected message, not the whole reply

### Scenario
**Actor:** Operator following the reply or reading older history.

**Pre-conditions:** Subfleet accepted the message. It is still possible to distinguish confirmed, definitely unsent and possibly sent input.

**Triggers:** Refuse a correction while work continues, end a reply before an unsent correction, stop a direct Send during preparation, or lose contact after a possible delivery. Separately, stop after confirmed delivery.

**Shall:** Only an established problem adds exception metadata. Inspect it before and after transfer. Distinguish non-delivery, cancellation and a genuinely unknowable outcome. A confirmed message remains normal even if the reply fails. The operator can notice and locate an off-screen refusal without a forced scroll or duplicate notice when it is visible. The original explanation is accessible on demand, even after reopening.

### How to test
Run the alternatives independently. Wait through a long tool call first to exclude delay alone as a failure. Inspect the error by selecting the status. Reopen from another device. For uncertainty, check that the risk of duplicate work is explained when inspecting or reusing the input, not as permanent prose under it.

### Examples
`Skip Windows` is refused but the Linux analysis continues. Its message shows **Not delivered**; the whole reply is not marked failed. A stopped direct Send known not to have left Subfleet is recoverable as canceled. Loss after possible delivery instead shows **Delivery uncertain**.

## FRQ.08.1: Restore draft is visible, editable and never a resend

### Scenario
**Actor:** Operator recovering an instruction from history.

**Pre-conditions:** A message with text and images was not delivered. The current reply has ended. The editor is empty or contains newer work.

**Triggers:** Copy the message, inspect its status, select **Restore draft**, edit the restored copy, and optionally submit it again.

**Shall:** The metadata shows a compact status, a separate visible Restore draft link and the time. No explanation is permanently appended. Copy includes only the original text. Restore puts an editable copy with the original attachments in the lower editor and sends nothing. Newer work is not overwritten. The original remains in place with its outcome. Only explicit submission creates a separate message using the indicated action.

### How to test
From a second device, select Restore draft directly without opening details. Check assistant input count before and after restoration. Edit text and remove an image; inspect the original. Repeat with a nonempty editor and with an image-only message. For an uncertain message, restore directly without ever opening the status. Verify that the operator learns of possible duplicate work before sending again, that restoration alone sends nothing and that the warning is not permanently appended to history. Check the metadata and the restored content on a narrow screen.

### Examples
Restore `Run A` with a screenshot, edit to `Run B`, then choose Send. Only `Run B` is new at the end. `Run A` still shows its original failure and screenshot. Copying A does not include its status, action or time.

## FRQ.09: One deliberate submission is not dispatched twice

### Scenario
**Actor:** Operator changing settings while work continues.

**Pre-conditions:** The assistant has received one correction but has not yet confirmed taking it into the current reply.

**Triggers:** Change the next model or thinking setting before confirmation, allow the original confirmation, then submit identical text intentionally a second time.

**Shall:** The first action reaches the assistant once, regardless of settings changes. A second intentional submission is distinct even when its text and images match. Count actual requests separately from displayed messages.

### How to test
Recreate the Codex case: let the assistant acknowledge the request while withholding the matching user item. Change next-reply settings, release confirmation and allow the next reply. Verify the current reply keeps its original settings and receives the correction once. Check that the next ordinary reply actually uses the new selection, not just that the editor displays it. Exercise settings separately only if their behavior differs. Count requests through completion. Include ordinary Send and grouped Queue counts in A and C, not in repeats of the Codex timing case. Separately submit identical content twice.

### Examples
One `Check this` and a model change yield one correction, not two. Two deliberate `Check this` submissions yield two separate instructions. Two identical grouped Queue members appear twice in order within one ordinary request.

## FRQ.10: Stop, reopening and restart do not replay work

### Scenario
**Actor:** Operator recovering a chat after interruption.

**Pre-conditions:** A chat has an active submission and later work. The assistant can establish whether it has seen a request.

**Triggers:** Restart Subfleet before sending, after possible sending but before confirmation, and after confirmed delivery. Separately stop the chat, reopen it, restore a draft and explicitly resume the held Queue when eligible.

**Shall:** Only known unsent, still eligible work may continue automatically. No already or possibly sent submission is dispatched again. A correction cannot cross to a replacement reply. Stop prevents automatic continuation. Reopening, restoring and resuming Queue have separate effects. The operator can account for the original content and any exception after recovery.

### How to test
Cover each distinct recovery decision using the cases in flow F, not a restart matrix across all modes. Inspect assistant input before and after restart and the chat on a fresh device. Compare a safe return to a paused queue with uncertain delivery. Reopen without resuming; then explicitly resume. Verify that settings changes and delayed confirmations cause no extra work.

### Examples
A stopped chat has a possibly sent correction and a held `Write the report` item. Resume chat sends neither. Restoring the correction sends nothing. Resume queue sends only the eligible report request.

## FRQ.11: Existing capabilities and truthful outcomes across assistants

### Scenario
**Actor:** Operator working with different assistants.

**Pre-conditions:** Use the same previously supported configurations and inputs before and after the change. Separate supported but temporarily busy sessions from unsupported ones.

**Triggers:** Submit follow-ups while work continues. Allow progress, an earlier response ending, or buffering without evidence about the correction. Then supply a conclusive outcome or end observation without one.

**Shall:** Existing support is preserved. Unsupported configurations explicitly offer Queue. Where supported, only evidence about that correction establishes delivery. Earlier output remains attributed to the original work. Insufficient evidence at the final outcome is not success; ordinary waiting is not an error.

### How to test
For Pi, hold consumption after insertion. For Codex, withhold the matching user item after the request response. For Antigravity ACP, verify clean original `end_turn` handover to an in-flight correction (including consecutive steers without splitting contiguous prose across usage notifications), decline handover on Stop/failure/session poison, and verify direct correction refusal, uncertainty, and clean `end_turn` responses. Compare generic ACP's explicit Queue route. Do not use the absence of a success badge as proof of delivery.

### Examples
The tail of an existing answer continues after `Focus on the failing job`. It is not labelled as the answer to that correction. If the assistant disconnects before its receipt can be established and it may already have arrived, the correction is uncertain, not confirmed or definitely rejected.

## NRQ.01: Independent updates do not create gaps or duplicate copies

### Scenario
**Actor:** Operator moving between live and reopened chats.

**Pre-conditions:** Two clients view the same conversation. Updates can reach them at different times.

**Triggers:** Delay a refreshed chat view while new conversation entries arrive; reverse that order. Delay the submission response separately. Switch chats, disconnect, then reconnect.

**Shall:** Once acceptance is known, each non-withdrawn accepted message remains accessible once in its proper place. A late update never restores an obsolete editable copy, resurrects a withdrawn entry, clears a newer draft or mixes two chats. Disconnected clients show that their information may be stale and converge after reconnecting.

### How to test
In A–C observe both clients at the relevant handoff. Exercise delayed reads in both orders at Queue claim; repeat elsewhere only for distinct failure modes. Record the visible state before releasing each delayed update. Use repeated identical text with distinct attachments. Compare both clients with the actual assistant inputs.

### Examples
An item enters the conversation while a refreshed queue view is delayed. It must not also appear under Queue with Edit or Withdraw. If the queue changes first, the item must not vanish until another assistant event.

## NRQ.02: Preserve Workbench usability while messages change

### Scenario
**Actor:** Operator reading, composing and inspecting errors on desktop and a narrow screen.

**Pre-conditions:** The conversation spans several screens and includes long text, multiple images and enough queued work to scroll.

**Triggers:** Submit and receive messages while following the latest output and while reading earlier pages. Switch themes, inspect an exception and navigate back to the latest messages.

**Shall:** Following remains active at the live end. Deliberate reading is not interrupted. The editor, Queue actions, attachment access and navigation remain usable. Message text is readable and separate from metadata. Exceptions are understandable without relying on color. Existing controls, layout and gestures outside the agreed changes remain intact.

Compare Queue and Steering side by side with one and several messages, long text and images. Check matching disclosure, count, attachment indicator, time and actions for equally eligible rows. Collapse either group during an edit: its count and Editing indicator remain, the other group stays independent, and reopening preserves unsaved text. Change theme while collapsed. Save, cancel, withdraw and transfer; check counts, original acceptance time on both devices and in history, and disappearance of the last empty group. Verify a non-retractable correction shows Sending instead of actions alongside its original time, including after reload. A temporary edit hold alone must not show Sending. A hidden exception must remain discoverable.

### How to test
Compare with the current Workbench in both themes and widths. Include long uninterrupted text, image-only messages, multiple corrections with and without actions, an active edit, a rejected late click, an expired edit, a held Queue and off-screen refusal. In a separate run, keep the reader on an older page while the active reply ends before a correction can be sent. Verify that expiry is noticeable without scrolling, leads to the correct message on request and leaves no duplicate notice once the message is in view. Use keyboard, pointer and narrow-screen touch controls. Inspect the rendered views, not just text content.

### Examples
While reading an earlier log, a correction fails. The reader can keep reading or locate the failed item. Once it is visible, there is one exception indication and one direct Restore draft action; no persistent explanation or second notice obscures the composer.
