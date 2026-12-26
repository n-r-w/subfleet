import { expect, it } from 'vitest';
import { historyDestination, historySpans } from './historyCoordinates';

// Ordinal gaps, shared cursor slots, and expanded headers occupy the axis only once.
it('assigns contiguous spans in display order and lands inside the matching span', () => {
  // Arrange two equal-rank slots inside separate rows and a folded group after a gap.
  const position = {
    before: 2,
    within: 12,
    after: 3,
    indices: new Map([
      [101, 2],
      [109, 6],
      [201, 10],
      [350, 12],
    ]),
  };
  // Act by mapping visible rows and selecting the second slot and a folded member.
  const spans = historySpans(position, [[101], [], [109], [109], [201, 350]]);
  // Assert headers add no rank, and the gap before the group belongs to the preceding anchor.
  expect(spans).toEqual([
    { start: 2, end: 6 },
    undefined,
    { start: 6, end: 6.5 },
    { start: 6.5, end: 10 },
    { start: 10, end: 14 },
  ]);
  expect(historyDestination(spans, 6.5)).toEqual({ index: 3, fraction: 0 });
  expect(historyDestination(spans, 12)).toEqual({ index: 4, fraction: 0.5 });
});
