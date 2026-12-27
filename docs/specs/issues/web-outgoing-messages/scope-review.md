# Assessment results: proportionality of outgoing-message requirements and checks

Scope: all 14 approved items in [the PRD](prd.md), the initial 14 [scenario sections](scenarios.md), and the [approved problem](problem.md). The decision criterion is whether removing a condition would permit a real regression for a local Workbench operator. A distinct observable outcome earns a check, not necessarily a separate feature, test suite or end-to-end run. This assessment does not change the approved documents.

## Key definitions and abbreviations

- **Keep:** an observable outcome that must survive simplification.
- **Preserve:** existing behavior to protect when touching it, not a new feature to implement again.
- **Combine:** observe several outcomes in one realistic interaction. Mutually exclusive outcomes remain separate runs where necessary.

## Summary

Counts: 0 strongly recommended, 3 recommended (0 rare-condition findings), 0 optional; 1 limitation. These counts concern scope and verification overhead, not the underlying product defects.

- FND.01: Keep all 14 outcomes. Do not organize implementation or verification as 14 independent workstreams.
- FND.02: Preserve existing recovery and queue behavior. Remove repeated setup and provider-independent permutations, not the checks that catch loss or duplicate dispatch.
- FND.03: Keep refusal discoverable without introducing a second permanent indication or a notification subsystem.

## Issues overview

- **Recommended FND.01:** The same acceptance-to-history transition is specified from several perspectives. It can be observed once per distinct path.
- **Recommended FND.02:** The initial proposal repeated unaffected queue policy, settings and restart checks. Testing the boundaries that change the outcome is more useful.
- **Recommended FND.03:** The operator needs to learn that a correction failed, not to monitor its delivery progress.

## Findings

### Strongly recommended

None for the scope of the documents.

### Recommended

#### FND.01: Trace requirements separately, exercise them together

- **Location:** PRD FRQ.01, .02, .06, .07, NRQ.01; [flows A–C](scenarios.md#approved-acceptance-flows).
- **Issue:** Repeating a slow submission, a fresh-device read and successful confirmation in separate scenarios adds work without distinguishing another outcome. Conversely, observing just the final history would miss the reported failures.
- **Impact:** Repeated checks cost time and can still miss a transient disappearance or two simultaneous copies.
- **Case:** A queue member can be absent while the next reply is preparing, or appear twice if the conversation refreshes before the editable list. Those are different regressions on the same path.
- **Evidence:** [Controlled observations](assessment.md#findings), including the [delayed read](evidence/delayedRead.png). The [fresh-client Send run](evidence/direct-fresh.png) also shows why a reload of the submitting tab alone is insufficient.
- **Recommendation:** Use the seven flows below. Check visibility, delivery count and recovery within the flow that owns the transition. Keep the 14 IDs as traceability, not 14 separate assignments.
- **Verification:** Each of the seven observed defects must cause a concrete failure in at least one flow. Count visible copies and actual submissions separately.

#### FND.02: Avoid repeating coverage without a new failure mode

- **Location:** Scenarios FRQ.05–06, FRQ.09–11 and NRQ.01; [flows B–D, F and G](scenarios.md#approved-acceptance-flows).
- **Issue:** The initial FRQ.10 scenario asked for separate restart runs on both sides of sending and after confirmation for all three modes. FRQ.09 repeated settings changes already exercised elsewhere. FRQ.06 repeated the full queue policy. These sections overlap even though the document already excludes a full provider cross-product.
- **Impact:** More runs, slower checks and a risk of treating existing behavior as new scope.
- **Case:** Once a queued group starts an ordinary reply, the extra queue risk is its safe return or duplication, not every ordinary settings transition again. A new Steer awaiting its first opportunity is different from one possibly already sent.
- **Evidence:** `internal/usecase/execution/chat_commands.go:136–155` and `chat.go:283–325` distinguish preparing work from interrupted work. `tests/cases/drivers/pi/managed_queue.jsonc:19–97` already exercises edit ownership, overflow, group recovery and membership. `tests/cases/workbench/managed_codex_lifecycle.jsonc:46–69` checks settings on the current and next reply; it changes settings **before** steering, not in the [reproduced duplicate-request window](assessment.md#findings). `web/src/integration/workbenchJournal.test.tsx:90–147,194–325` addresses lost replies, original-request recovery and later drafts. These are existing checks, not proof of the new behavior.
- **Recommendation:** Retain existing assertions. Drop the obligation to repeat them in every new flow. Exercise ordinary preparation, a claimed group, an unsent correction and a possibly sent correction distinctly. Keep confirmation followed by interruption, with no replay, as a control. Repeat a setting or provider variant only for a distinct behavior or risk. Keep public end-to-end coverage of changed public behavior and the required UI and theme checks.
- **Verification:** The selected runs distinguish safe continuation from replay, original retries from new submissions, and a real second native request from a duplicate on screen. Each supported assistant retains its existing capability checks.

#### FND.03: Bound delivery feedback to the actual need

- **Location:** PRD FRQ.08 and .08.1; [flow E](scenarios.md#approved-acceptance-flows); [mockup](mockup.html) views 3, 4, 7 and 9.
- **Issue:** The genuine need to notice an off-screen failure could be misread as a second general notification feature. Conversely, a status only on an invisible row leaves the operator unaware of a missed correction during ongoing work.
- **Impact:** One extreme adds noise; the other undermines the approved notification goal.
- **Case:** The operator is reading an earlier log when a correction is refused or expires. The conversation may continue normally.
- **Evidence:** [Problem, Desired State](problem.md#desired-state) requires notification. The approved mockup already distinguishes on-screen metadata from an off-screen cue. No separate user need for notification history, read receipts or device-wide alert synchronization was identified.
- **Recommendation:** Keep one contextual cue in the open chat when the failed message is out of view. Once visible, show only the compact status, Restore draft and time. No additional center, persistent banner, new message-level unread tracking or background alerts. Do not equate delayed confirmation with an error.
- **Verification:** Use the same reading-position check for refusal and expiry. Confirm the operator can locate the message without a forced jump and that the cue does not duplicate visible metadata.

### Optional

None.

## Decision for every requirement and its scenario

| Item | Decision and reason | Flow |
| --- | --- | --- |
| FRQ.01 | Keep. A fresh client demonstrably misses accepted content. Check it during preparation and recovery, not as a separate synchronization product. | A, B, C, E |
| FRQ.02 | Preserve original-request recovery and newer drafts. Test lost request versus lost response once each; do not expand offline operation. | A, F |
| FRQ.03 | Preserve the existing choice of capabilities. Keep action-versus-label and stale-target checks; the wrong route was reproduced. | B, D |
| FRQ.04 | Keep. A busy but supported correction must not silently become later work, even after the browser closes. | B |
| FRQ.05 | Keep order, separate outcomes and continuation after refusal. Two consecutive corrections are enough for the basic failure. A three-item case is useful only for the mixed outcome. Exercise shared Edit and Withdraw controls before the dispatch cutoff, without converting corrections to Queue. | B, D |
| FRQ.06 | Keep both directions of the Queue handoff. Check partial grouping before an edit and independent recovery pauses; avoid repeating unrelated policy permutations. | C, F |
| FRQ.07 | Check silent ordinary delivery and the Steering to history transition under [FRQ.07](prd.md#functional-requirements). | A, B, C, G |
| FRQ.08 | Keep distinct actionable outcomes. Limit off-screen feedback as in FND.03. Do not create a new state for each failure cause. | B, E, G |
| FRQ.08.1 | Keep visible Restore draft and separate copy semantics: an automatic resend could target different work. Check text, images and a newer draft in the same recovery flow. | E |
| FRQ.09 | Keep. Two actual native requests were observed. One repeated deliberate submission is a necessary counterexample to text-based deduplication. | C, D |
| FRQ.10 | Keep no blind replay. A safely unsent item may continue only at its original eligible destination. No guarantee to finish interrupted work. Reduce the restart matrix, not the safety rule. | F |
| FRQ.11 | Keep existing support and truthful reporting. Test distinct evidence sequences, not provider-specific UI variants. Do not require inferring which words the model acted on. | B, D, G |
| NRQ.01 | Keep delayed-update checks inside the affected handoffs. Do not demand identical state on an offline device at the same instant. | A, B, C, F |
| NRQ.02 | Preserve existing layout, controls and scrolling. Inspect every changed visual state in both themes and widths, not every backend timing permutation in each theme. | A–G, especially E |

## Acceptance scope

[Approved flows A–G](scenarios.md#approved-acceptance-flows) and [binding scope decisions](prd.md#approved-scope-decisions) are maintained with the requirements and scenarios.

## Limitations and rare risks

- [Antigravity observations](../acp-antigravity-steering-delivery/problem.md#evidence): event order cannot prove a particular model used the correction. Verify what Subfleet reports and which requests were sent, not unobservable model reasoning.

## Assumptions

Single-owner local Workbench, multiple browser contexts, current supported assistants. Controlled runs establish reachability, not production frequency. This is a review of scope and redundancy, not new runtime testing or an assessment of an implementation that does not yet exist.

## Open Questions

No additional product behavior decision is needed for this consolidation. The approved grouping is recorded in the scenarios.

## Outside the scope of the check

No additional unrelated defect identified. No implementation architecture or work breakdown proposed.

## Next Steps

Use the seven groups as the acceptance scope while retaining the approved requirements and their IDs. Preserve the existing Workbench rather than reproducing the illustrative mockup.

## References

[Requirements](prd.md), [detailed scenarios](scenarios.md), [controlled assessment and artifacts](assessment.md), [existing Workbench operation guide](../../../operation.md#direct-work-and-recover-a-chat). Source locations in this review refer to the assessed revision `96d381a`.
