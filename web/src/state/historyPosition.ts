import type { HistoryPageRanks } from '../api/types';

// Positions count committed source cursors, not projected rows or transport frames.
export interface HistoryPosition {
  /** Source records before the loaded cut. */
  before: number;
  /** Source records inside the loaded cut. */
  within: number;
  /** Source records after the loaded cut. */
  after: number;
  /** Absolute source rank of each loaded cursor; slots share one rank. */
  indices: ReadonlyMap<number, number>;
}

// The empty position is also used before the first snapshot arrives.
export const emptyHistoryPosition: HistoryPosition = {
  before: 0,
  within: 0,
  after: 0,
  indices: new Map(),
};

// A positioned cut and the order of its latest authoritative read.
export interface HistoryWindow {
  /** Partition and rank lookup for the visible window. */
  position: HistoryPosition;
  /** Read order used to keep overlapping results from reverting newer totals. */
  sequence: number;
}

// Pair wire cursors with their supplied ranks without counting projection slots.
export function readHistoryWindow(
  page: HistoryPageRanks,
  rows: readonly { cursor: number }[],
  sequence: number,
): HistoryWindow {
  const indices = new Map<number, number>();
  for (const [offset, row] of rows.entries()) {
    const index = page.history_indices[offset];
    if (index !== undefined) indices.set(row.cursor, index);
  }
  return {
    position: {
      before: page.count_before,
      within: page.count_within,
      after: page.count_after,
      indices,
    },
    sequence,
  };
}

// Use only the observed edges that replace an edge of the loaded cut.
export function mergeHistoryWindow(
  previous: HistoryWindow,
  observed: HistoryWindow,
  rows: Iterable<{ cursor: number }>,
  edge?: 'left' | 'right' | 'both',
): HistoryWindow {
  const old = previous.position;
  const next = observed.position;
  const newer = observed.sequence >= previous.sequence;
  const scale = newer ? next : old;
  const before = edge === 'left' || edge === 'both' ? next.before : old.before;
  const end =
    edge === 'right' || edge === 'both' ? next.before + next.within : old.before + old.within;
  const indices = new Map<number, number>();
  for (const { cursor } of rows) {
    const index = newer
      ? (next.indices.get(cursor) ?? old.indices.get(cursor))
      : (old.indices.get(cursor) ?? next.indices.get(cursor));
    if (index !== undefined) indices.set(cursor, index);
  }
  return {
    position: {
      before,
      within: end - before,
      // A newer estimate or an older, longer cut can outlive a snapshot's total.
      after: Math.max(0, scale.before + scale.within + scale.after - end),
      indices,
    },
    sequence: Math.max(previous.sequence, observed.sequence),
  };
}

// Until a snapshot ranks an appended tail fact, give it the next local rank.
export function estimateHistoryAppend(window: HistoryWindow, cursor: number): HistoryWindow {
  const { position } = window;
  if (position.indices.has(cursor)) return window;
  const { before, within, after, indices } = position;
  return {
    ...window,
    position: {
      before,
      within: within + after + 1,
      after: 0,
      indices: new Map(indices).set(cursor, before + within + after),
    },
  };
}

/** Removes projected ranks for positively returned placements without counting the change frame. */
export function retractHistoryRanks(
  window: HistoryWindow,
  cursors: ReadonlySet<number>,
): HistoryWindow {
  const { position } = window;
  if (!cursors.size) return window;
  let dropped = 0;
  const indices = new Map<number, number>();
  for (const [cursor, index] of [...position.indices].sort(([a], [b]) => a - b)) {
    if (cursors.has(cursor)) dropped++;
    else indices.set(cursor, index - dropped);
  }
  return dropped
    ? {
        ...window,
        position: { ...position, indices, within: Math.max(0, position.within - dropped) },
      }
    : window;
}

// A successful disjoint seek publishes a new landing even at a repeated rank.
export interface HistoryTarget {
  /** Requested source rank. */
  index: number;
  /** Unique successful read version. */
  version: number;
}

// A landing belongs only to the selection and window in which it was accepted.
export interface HistoryLanding {
  /** Task or session selected when the seek finished. */
  id: string;
  /** Generation installed by the successful seek. */
  generation: number;
  /** Position to land on in that window. */
  target: HistoryTarget;
}
