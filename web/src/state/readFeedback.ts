import { useCallback, useRef, useState } from 'react';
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

/** Scoped state for an explicit manual continuation attempt, isolated from background refreshes. */
export function useManualContinuation<Source extends string = string>(
  scopeKey: string,
  hasMore: boolean,
) {
  const [state, setState] = useState<{
    scope: string;
    active: Source | null;
    failed: { source: Source; error: Error } | null;
  }>({ scope: scopeKey, active: null, failed: null });
  const runId = useRef(0);
  const scopeRef = useRef(scopeKey);
  scopeRef.current = scopeKey;
  const inScope = state.scope === scopeKey && hasMore;

  const run = useCallback(async (source: Source, load: () => Promise<{ error: Error | null }>) => {
    const targetScope = scopeRef.current;
    const id = ++runId.current;
    setState({ scope: targetScope, active: source, failed: null });
    const result = await load();
    if (runId.current !== id || scopeRef.current !== targetScope) return;
    setState({
      scope: targetScope,
      active: null,
      failed: result.error ? { source, error: result.error } : null,
    });
  }, []);

  return {
    active: inScope ? state.active : null,
    failed: inScope ? state.failed : null,
    run,
  };
}
