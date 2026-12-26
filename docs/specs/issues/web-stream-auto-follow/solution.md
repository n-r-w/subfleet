# ISS.52: Preserve follow intent across layout changes and stream restoration

[Problem and Chromium reproductions](problem.md) · Status: Implemented

## Problem statement

Before the fix, both streams called `nextStreamFollow` on scroll events. A decreasing offset and a growing distance from the bottom beyond 20 px can pause following without evidence of user input. The two reproductions reach that decision differently:

- **Main Chat:** [History](../../../../web/src/components/transcript/History.tsx) pinned to the estimated maximum of 2237 px. During the resulting scroll event, Virtuoso mounted the rows. [Payload measurement](../../../../web/src/components/ui/BoundedPayloadBlock.tsx) saw the offset clamped to 2211 px before [Markdown insertion](../../../../web/src/components/transcript/TranscriptEntryBody.tsx) raised the maximum to 2315 px. History paused at a 104 px gap. Virtuoso compensated by 77 px only afterwards. The [ISS.34 guard](../web-chat-auto-follow/solution.md) covers a pending pin, but this pin had already run.
- **Subagent Detail:** [TranscriptView](../../../../web/src/components/transcript/TranscriptView.tsx) saved both follow intent and a reading anchor. On remount it preferred the anchor. After the application pinned to 2816 px, Virtuoso retried the initial position at 2318 px. The resulting scroll paused following and reported that state to [session detail](../../../../web/src/state/useSessionDetail.ts).

Neither view enables Virtuoso's `followOutput`. Disabling it does not disable row measurement, compensation or initial positioning retries.

## Implementation

Virtuoso handles virtualization and measurement. Both views use one [scroll controller](../../../../web/src/components/stream/useStreamScroll.ts) per mounted stream. It combines viewport resize observations, Virtuoso's rendered-item and total-height notifications, and late scroll events into one pending animation frame. A detached stream can still measure navigation controls without moving the viewport. Keep the [floating navigation conventions](../../../guidelines/ui-controls-and-navigation.md#4-stream-scroll-navigation-symmetrical-floating-viewport-controls).

### State and ownership

- Give the controller one authoritative follow intent. Expose that intent to the parent, saved positions and session viewport reporting without competing prop, state and ref transitions. Keep page availability distinct from intent: a window with newer pages is not the live tail.
- Pause on deliberate upward wheel or keyboard input, confirmed upward touch or scrollbar movement, or explicit navigation into history. Cancel pending corrections immediately. Allow small pixel-wheel ticks to accumulate within the 20 px live-edge tolerance. Count actual travel, including movement already applied before passive wheel delivery, not simultaneous output growth. Keep Latest available while detached, even at a clamped bottom. Respect nested scrolling and zoom. Geometry alone must neither pause following nor pull a reader back into follow mode.
- Resume on a user-driven return to the live bottom or a successful **Jump to latest**, including across pages. A failed page request must not claim arrival. Preserve reading position, disclosure choices and pagination while reading.
- On return, use exactly one initial target: the live tail when following, otherwise the saved passage and offset. Do not restore a stale reading anchor while following. Resolve a saved group header before falling back to its source member. Use saved intent before the first measured session viewport, and suspend automatic paging while the stream is covered. Keep viewport reporting consistent with [tail reconciliation](../../../../web/src/state/sessionCache.ts).

### Geometry and scheduling

Observe actual changes to the scroll viewport, rendered list and footer, including late measurements and virtualizer corrections. Recheck the live bottom after layout settles. Coalesce pending work without repeatedly canceling the next frame under continuous output. Stop correcting once aligned or detached; do not poll continuously or extend fixed settling timers.

Remove content-specific follow triggers such as message identity, text length and attachment count as a proxy for layout. In [TaskActivity](../../../../web/src/components/task/TaskActivity.tsx), the pending message is inside the footer; delayed progress is outside the list and changes the space available to it. Both must work without special cases for particular event kinds.

## Regression checks

First reproduce PRB.01 and PRB.02 on the unfixed version. In real Chromium, verify actual latest content is visible during growth and after settling, then deliver another update to prove following survived. Check the end of a tall answer, not whether the entire answer fits. A scrollbar at an estimated maximum alone is not proof.

- **Main Chat:** replay PRB.01 with and without progress. Exercise direct Send, pending footer appearance, growth and replacement by a durable row, composer expansion and clearing, and Send while reading history.
- **Subagent Detail:** replay PRB.02 with an early refresh, a late refresh and fresh data already present on return. Repeat after leaving while reading history. Exercise live updates without unmounting.
- **Both streams:** grow Markdown and fenced code in the same row, including sustained bursts. Trigger late height changes through loading, disclosure and width-dependent wrapping. Check in-place background results (RM39), out-of-order completion, merging, expanding and collapsing step groups in the middle and at the tail.
- **Progress:** exercise delayed appearance, changes and disappearance through [useDelayedValue](../../../../web/src/state/useDelayedValue.ts), including RM41 waiting and command counts refreshed by `task_changed` without cursor advancement.
- **Input and layout races:** interleave native scrolling, measurement and programmatic positioning at normal and fractional device scales. Compare default anchoring with `overflow-anchor: none`. Verify intentional wheel, keyboard, touch and scrollbar detachment during a pending correction, nested scrolling, stable reading through updates, manual return, **Jump to top** and **Jump to latest** across page boundaries.

Keep fast tests for intent transitions. Revisit tests that equate a synthetic offset change with user input. The [fixed-height jsdom fixture](../../../../web/src/components/transcript/historyTestUtils.tsx) and [simulated resize sequence](../../../../web/src/components/transcript/HistoryScroll.test.tsx) cannot establish native event ordering or real variable-height layout.

## Performance and scope

Chromium component checks used a temporary Playwright harness with synthetic data, outside `task check` and `npm test`. No virtualizer replacement, API change, data migration or new operator setting is required.

Both original failures reproduced on `3c8bad99`. After the fix, the final line and the next answer were visible at 720 × 620, with device scales 1 and 1.25, both with default anchoring and with anchoring disabled. This included Main Chat with and without progress and Subagent Detail with early, late and already available updates. A separate continuously mounted Subagent Detail run did not reproduce detachment on the original build.

## Open questions

The permanent browser test setup and invocation policy remain to be agreed. The two browser reproductions and regression checks do not depend on adopting a new default test command.
