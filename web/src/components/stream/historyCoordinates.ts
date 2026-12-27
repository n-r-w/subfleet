import type { groupStreamItems } from '../../state/stepGroups';

// The last authoritative loaded window in the stream's ordinal coordinate.
export interface HistoryPosition {
  /** Committed facts before the window. */
  before: number;
  /** Committed facts in the window, including facts without visible rows. */
  within: number;
  /** Committed facts after the window. */
  after: number;
  /** Absolute ordinal for each cursor present in the window. */
  indices: ReadonlyMap<number, number>;
}

// A server-resolved navigation, distinct even when visiting the same rank twice.
export type HistoryTarget = {
  /** Identity of the successful navigation. */
  version: number;
} & (
  | { /** Requested ordinal (the server may return neighboring visible content). */ index: number }
  | { /** Exact zero-based index in the rendered virtual list. */ displayIndex: number }
);

// Renderer inputs for history-wide navigation.
export interface HistoryNavigation {
  /** Current window scale. */
  historyPosition?: HistoryPosition;
  /** Requests a replacement window without draining adjacent pages. */
  seekHistory?: (index: number) => Promise<boolean>;
  /** Last successful disjoint seek, including a retry. */
  historyTarget?: HistoryTarget | null;
}

// Converts each visual row to its ordinal-contributing members, never counting expanded headers.
export function displayCursors<T extends { key: string }>(
  rows: ReturnType<typeof groupStreamItems<T>>,
  cursor: (item: T) => number,
) {
  return rows.map((row) =>
    row.kind === 'group-header'
      ? row.expanded
        ? []
        : row.members.map(cursor)
      : [cursor(row.item)],
  );
}

// The portion of the ordinal axis assigned to one virtual row.
export interface HistorySpan {
  /** Beginning of the row in the history axis. */
  start: number;
  /** End of the row in the history axis. */
  end: number;
}

// Builds row spans from the displayed cursors in each virtual row.
export function historySpans(position: HistoryPosition, rows: readonly (readonly number[])[]) {
  const spans = new Array<HistorySpan | undefined>(rows.length).fill(undefined);
  const anchors: { index: number; rank: number }[] = [];
  let previous = position.before;
  rows.forEach((cursors, index) => {
    for (const cursor of cursors) {
      const rank = position.indices.get(cursor);
      if (rank === undefined) continue;
      // A late update can fold into an earlier row; the axis still follows display order.
      previous = Math.max(previous, rank);
      anchors.push({ index, rank: previous });
    }
  });
  for (let first = 0; first < anchors.length; ) {
    const anchor = anchors[first];
    if (!anchor) break;
    const { rank } = anchor;
    let next = first + 1;
    while (anchors[next]?.rank === rank) next++;
    for (let i = first; i < next; i++) {
      const member = anchors[i];
      if (!member) break;
      const { index } = member;
      const start = i === 0 ? position.before : rank + (i - first) / (next - first);
      const end =
        i + 1 < next
          ? rank + (i + 1 - first) / (next - first)
          : (anchors[next]?.rank ?? position.before + position.within);
      // A collapsed group gets the union of its member spans; an expanded header gets none.
      spans[index] = { start: spans[index]?.start ?? start, end };
    }
    first = next;
  }
  return spans;
}

// Resolves a history position to a virtual row and fraction of that row's measured height.
export function historyDestination(spans: readonly (HistorySpan | undefined)[], position: number) {
  let last: number | undefined;
  for (const [index, span] of spans.entries()) {
    if (!span) continue;
    if (position < span.end)
      return { index, fraction: Math.max(0, (position - span.start) / (span.end - span.start)) };
    last = index;
  }
  return last === undefined ? undefined : { index: last, fraction: 1 };
}

// Clamps a fraction to the closed unit interval.
export function unit(value: number) {
  return Math.min(1, Math.max(0, value));
}

// The virtual list exposes row rectangles before any inner content or nested scrollers.
const VIRTUAL_LIST = '[data-testid="virtuoso-item-list"]';

// Locates the virtual list used for both viewport measurement and landing.
export function historyList(viewport: HTMLElement) {
  return viewport.querySelector<HTMLElement>(VIRTUAL_LIST);
}

// Projects the physical viewport onto the same spans used to resolve navigation.
export function visibleHistory(viewport: HTMLElement, spans: readonly (HistorySpan | undefined)[]) {
  const top = viewport.getBoundingClientRect().top + viewport.clientTop;
  const bottom = top + viewport.clientHeight;
  let start: number | undefined;
  let end: number | undefined;
  for (const row of historyList(viewport)?.children ?? []) {
    const index = row.getAttribute('data-index');
    if (index === null) continue;
    const span = spans[Number(index)];
    if (!span) continue;
    const rect = row.getBoundingClientRect();
    if (!rect.height || rect.bottom <= top || rect.top >= bottom) continue;
    start ??= span.start + (span.end - span.start) * unit((top - rect.top) / rect.height);
    end = span.start + (span.end - span.start) * unit((bottom - rect.top) / rect.height);
  }
  return start !== undefined && end !== undefined ? { start, end } : undefined;
}
