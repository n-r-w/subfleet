import { useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { FlatIndexLocationWithAlign } from 'react-virtuoso';

// Virtuoso reserves lower indices for rows prepended to the initial page.
const INITIAL_INDEX = 1_000_000;

// A rendered row and, for headers, the members it can stand in for.
interface IndexedRow {
  /** Key of the virtual row, synthetic for headers. */
  key: string;
  /** Source members of a group in reading order. */
  members?: readonly { key: string }[];
}

// Resolve a saved member to its visible child or, if folded, its group header.
export function useStreamIndex(rows: readonly IndexedRow[], version: number | string = 0) {
  const indices = useMemo(() => {
    const result = new Map<string, number>();
    for (const [index, row] of rows.entries()) {
      result.set(row.key, index);
      // Expanded children follow the header and replace its member indices.
      for (const member of row.members ?? []) result.set(member.key, index);
    }
    return result;
  }, [rows]);
  const previous = useRef({ indices, version, origin: INITIAL_INDEX });
  if (previous.current.version !== version) {
    previous.current = { indices, version, origin: INITIAL_INDEX };
  } else if (previous.current.indices !== indices) {
    let origin = previous.current.origin;
    // Keep an unchanged virtual row in place; a coalesced header can match by member instead.
    for (const [index, row] of rows.entries()) {
      let old = previous.current.indices.get(row.key);
      if (old === undefined) {
        for (const member of row.members ?? []) {
          old = previous.current.indices.get(member.key);
          if (old !== undefined) break;
        }
      }
      if (old === undefined) continue;
      origin += old - index;
      break;
    }
    previous.current = { indices, version, origin };
  }
  return { origin: previous.current.origin, indices };
}

// A detached stream's saved row and physical fallback, independent of the view.
export interface SavedReadingPosition {
  /** First visible source member, or a member of its group if the header was visible. */
  anchor?: string;
  /** Exact virtual key of a group header, distinct from its first child. */
  groupKey?: string;
  /** Offset into the visible row. */
  offset: number;
  /** Offset into the loaded window when the row cannot be resolved. */
  top: number;
}

// Prefer the exact header, but recover by member when older rows change the grouping.
export function readingRowIndex(
  indices: ReadonlyMap<string, number>,
  saved: SavedReadingPosition | undefined,
) {
  return (
    (saved?.groupKey === undefined ? undefined : indices.get(saved.groupKey)) ??
    (saved?.anchor === undefined ? undefined : indices.get(saved.anchor))
  );
}

// Sample only physical viewport members, not every overscanned virtual row.
export function visibleStreamMembers(
  viewport: HTMLElement,
  selector: string,
  key: (node: HTMLElement) => string | undefined,
) {
  const { top, bottom } = viewport.getBoundingClientRect();
  const members = new Set<string>();
  for (const node of viewport.querySelectorAll<HTMLElement>(selector)) {
    const rect = node.getBoundingClientRect();
    const member = key(node);
    if (member && rect.bottom > top && rect.top < bottom) members.add(member);
  }
  return members;
}

// Keep visibility changes local to rows entering or leaving the measured viewport.
export function sameStreamMembers(previous: ReadonlySet<string>, next: ReadonlySet<string>) {
  return previous.size === next.size && [...next].every((key) => previous.has(key));
}

// Align the final row with the viewport bottom on arrival at the live tail.
const TAIL_ITEM: FlatIndexLocationWithAlign = { index: 'LAST', align: 'end' };

// Choose the saved target once; live membership updates must not restore it again.
export function useStreamInitialTarget(
  placement: {
    /** Virtual list mount, incremented after a disjoint page jump. */
    version: number;
    /** External tail replacement generation. */
    resetGen?: number;
    /** Whether this mount starts at the live tail. */
    atTail: boolean;
  },
  indices: ReadonlyMap<string, number>,
  saved: SavedReadingPosition | undefined,
  restoreOffset: (offset: number | undefined) => void,
  seekIndex?: number,
) {
  const initialGen = useRef(placement.resetGen);
  const [initialReading] = useState(() => {
    if (placement.atTail || !saved) return undefined;
    const index = readingRowIndex(indices, saved);
    return index === undefined
      ? { top: saved.top }
      : { item: { index, align: 'start' as const, offset: saved.offset } };
  });

  // Explicit page jumps choose the head or tail of the replacement window, never saved history.
  const reading =
    !placement.atTail &&
    placement.version === 0 &&
    placement.resetGen === initialGen.current &&
    seekIndex === undefined
      ? initialReading
      : undefined;
  const fallbackTop = reading?.top;
  useLayoutEffect(() => restoreOffset(fallbackTop), [restoreOffset, fallbackTop]);
  return seekIndex ?? (placement.atTail ? TAIL_ITEM : reading?.item);
}
