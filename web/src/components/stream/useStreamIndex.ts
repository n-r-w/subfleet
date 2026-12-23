import { useRef } from 'react';

// Virtuoso reserves lower indices for rows prepended to the initial page.
const INITIAL_INDEX = 1_000_000;

// A rendered row index can come from an Immutable.js projection or a native map.
interface RowIndices {
  /** Find the current rendered index of a retained member. */
  get(key: string): number | undefined;
}

// Keep a retained member's virtual index stationary across adjacent window changes.
export function useStreamIndex(indices: RowIndices, keys: readonly string[], version = 0) {
  const previous = useRef({ indices, version, origin: INITIAL_INDEX });
  if (previous.current.version !== version) {
    previous.current = { indices, version, origin: INITIAL_INDEX };
  } else if (previous.current.indices !== indices) {
    let origin = previous.current.origin;
    for (const key of keys) {
      const old = previous.current.indices.get(key);
      if (old === undefined) continue;
      origin += old - (indices.get(key) ?? old);
      break;
    }
    previous.current = { indices, version, origin };
  }
  return previous.current.origin;
}
