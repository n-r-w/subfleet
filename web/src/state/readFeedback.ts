import { useCallback, useState } from 'react';
import { ApiError } from '../api/transport';

/** Reattempt temporary read failures without repeating rejected requests or mutations. */
export function retryRead(count: number, error: Error) {
  if (count >= 2) return false;
  if (!(error instanceof ApiError)) return true;
  return !error.status || error.status === 408 || error.status === 429 || error.status >= 500;
}

/** Tie detailed feedback to the exact failed result requested by this control, not future automatic reads. */
export function useManualRead<T extends { error: Error | null }>(refetch: () => Promise<T>) {
  const [failure, setFailure] = useState<Error | null>(null);
  const refresh = useCallback(async () => {
    const result = await refetch();
    setFailure(result.error);
    return result;
  }, [refetch]);
  return { refresh, failure };
}
