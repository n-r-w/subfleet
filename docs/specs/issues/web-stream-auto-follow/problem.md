# ISS.52: Main Chat and Subagent Detail stop following live output without user input

[Issue register](../issues.md) · [Proposed fix and regression checks](solution.md)

## Key definitions and abbreviations

**Following** means keeping the newest activity visible as output arrives. **Reading history** means the operator deliberately moved away from the latest activity. The **tail** is the end of the live stream, not necessarily the end of the currently loaded page.

## Context

An operator watching a long-running task expects to see the next result without repeatedly clicking **Jump to latest**. The earlier [ISS.34](../web-chat-auto-follow/problem.md) concerned direct Send. The failures below do not require sending a message.

## Observed Problem

- **PRM.01: The stream stops following even though the operator never scrolled up.**
  - **PRB.01: Main Chat.** While the operator is at the bottom, groups of steps, a background command and a multiline answer arrive together. The end of the answer falls below the viewport. The next answer also stays out of view.
  - **PRB.02: Subagent Detail.** The operator leaves a session while following, then returns as new output arrives. The view moves back to the previously visible passage and stops following subsequent replies.

## Affected Audience

Workbench operators monitoring running chats and subagents, including those switching between them.

## Evidence

Both failures reproduced with Playwright Chromium 158.0.8127.18 at 720 × 620 on `16e5bf8c`, using the actual Workbench components, styles and react-virtuoso 4.18.27 with synthetic data. Both persisted without diagnostic instrumentation. These were browser component runs, not live daemon sessions.

- **PRB.01:** With 60 previous answers and progress visible, deliver two thoughts, a background command, two more thoughts and a six-line Markdown answer in one update. The viewport settled 27 CSS pixels short of the bottom. After another answer it was 67 pixels short and the last mounted row had not advanced. The batch also failed without progress, at device pixel ratios 1 and 1.25, and with browser scroll anchoring disabled.
- **PRB.02:** Reopen a 60-answer transcript with its previous data. Deliver ten more answers 80 ms after reopening. The gap reached 498 CSS pixels and grew to 538 after another answer. With the same update after 450 ms, the final gap was zero. These timings describe the reproduction, not required delays.

The gap measures remaining scroll range, which can include estimated space for unmounted rows. It is not the measured height of the missing messages.

## Impact

**MEDIUM.** An active stream looks stalled. Operators can miss a result, a question or a failure until they manually catch up.

## Current State

The viewport can end up reading history after an automatic layout or positioning change. A separate stress case with synchronous code updates every frame fell behind during streaming but caught up when updates stopped.

## Desired State

As an operator, I can keep watching the latest output through live updates and view switches, deliberately scroll away to read earlier activity without being pulled back, and return to live output in one action.

## Problem Boundary

Main Chat and Subagent Detail, including changes to the available stream area, restoration and page navigation. This is not a request to redesign the scrollbar, change message delivery or alter scrolling inside the composer, queue or nested payloads.

## Assumptions

The reproductions establish reachable failures, not their frequency or the cause of every reported incident.

## Open Questions

Does a continuously mounted Subagent Detail also detach during ordinary live updates with default browser anchoring? Check it separately from PRB.02; the return-to-session reproduction does not establish that cause.
