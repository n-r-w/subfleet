import { useMemo, useRef } from 'react';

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
