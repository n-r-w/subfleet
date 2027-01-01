/** Optional one-based range in a granted file URL. */
export interface LineLocator {
  /** First selected line. */
  lineStart?: number;
  /** Inclusive final line. */
  lineEnd?: number;
}

/** A line fragment can change without changing the granted document. */
export function formatLineHash({ lineStart, lineEnd }: LineLocator) {
  return lineStart ? `#L${lineStart}${lineEnd ? `-L${lineEnd}` : ''}` : '';
}

/** Read a canonical grant fragment independently of its route. */
export function parseLineHash(hash: string) {
  const lines = /^#L([1-9]\d*)(?:-L([1-9]\d*))?$/.exec(hash);
  return {
    lineStart: lines ? Number(lines[1]) : undefined,
    lineEnd: lines?.[2] ? Number(lines[2]) : undefined,
  };
}
