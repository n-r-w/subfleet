import { useEffect, useState } from 'react';

/** Minimal query slice needed to retain an error across in-flight retries without unmounting it. */
interface RetryableQuery {
  /** Successful query payload, if any. */
  data: unknown;
  /** Active error reported by the query. */
  error: Error | null;
  /** Current network activity state of the query. */
  fetchStatus: 'fetching' | 'paused' | 'idle';
}

/** Keeps the last error for the same logical key while a data-less query refetches in place. */
export function useRetainedQueryError(key: string, query: RetryableQuery): Error | null {
  const [retained, setRetained] = useState<{ key: string; error: Error }>();
  useEffect(() => {
    const error = query.error;
    if (error) {
      setRetained((current) =>
        current?.key === key && current.error === error ? current : { key, error },
      );
      return;
    }
    if (query.data !== undefined || query.fetchStatus === 'idle') {
      setRetained((current) => (current ? undefined : current));
    }
  }, [key, query.data, query.error, query.fetchStatus]);
  if (query.error) return query.error;
  if (query.data === undefined && query.fetchStatus === 'fetching' && retained?.key === key) {
    return retained.error;
  }
  return null;
}
