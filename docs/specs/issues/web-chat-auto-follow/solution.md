# ISS.34: Preserve follow mode across message submission

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

[History](../../../../web/src/components/transcript/History.tsx) schedules a scroll to the latest activity when the live tail changes or the viewport resizes while following. A shrinking list can move the viewport up, then grow again before the browser delivers the scroll event. While that frame is pending, the offset alone cannot distinguish this sequence from an operator scrolling up. [Stream input handling](../../../../web/src/components/stream/useStreamScroll.ts) still cancels the scheduled scroll on upward input. Sending from history does not force a return to the bottom.

## Verification

[HistoryScroll tests](../../../../web/src/components/transcript/HistoryScroll.test.tsx) simulate shrink and regrowth before one scroll event, and verify that an upward wheel gesture still interrupts a pending scroll. The exact sequence during a live Send has not been captured.
