import { useCallback, useEffect, useRef, useState } from 'react';
import { useDelayedValue } from './useDelayedValue';

// Default timeout and anti-flicker spinner timings for scoped manual refreshes.
const defaultTimeoutMs = 25_000;
const defaultTimeoutMessage = 'Refresh timed out after 25s';
const spinnerDelayMs = 150;
const spinnerMinVisibleMs = 350;

/** Configuration for a cancellable, scope-isolated manual refresh request. */
export interface ScopedRefreshOptions<T> {
  /** Scope identity isolating active status, spinner timing, and inline errors. */
  scopeKey: string;
  /** Permits starting a refresh for the current scope. */
  enabled: boolean;
  /** Executes the cancellable refresh request for the current scope. */
  request: (signal: AbortSignal) => Promise<T>;
  /** Applies a non-stale refresh result before marking the refresh idle. */
  onSuccess?: (result: T) => void | Promise<void>;
  /** Optional request timeout in milliseconds (defaults to 25_000). */
  timeoutMs?: number;
  /** Error message surfaced when the timeout aborts the request. */
  timeoutMessage?: string;
}

/** Reactive status and actions for a scoped manual refresh lifecycle. */
export interface ScopedRefreshState {
  /** True while a manual refresh request is in flight for the current scope. */
  refreshing: boolean;
  /** Latest inline error for the current scope, if any. */
  error?: string;
  /** Delayed spinner state preventing flicker on fast refreshes. */
  showSpinner: boolean;
  /** Starts a refresh when enabled and not already in flight. */
  refresh: () => void;
  /** Clears any displayed inline error for the current scope without aborting active work. */
  clearError: () => void;
}

/** Manages cancellable, timeout-bounded manual refresh state isolated to one scope key. */
export function useScopedRefresh<T>({
  scopeKey,
  enabled,
  request,
  onSuccess,
  timeoutMs = defaultTimeoutMs,
  timeoutMessage = defaultTimeoutMessage,
}: ScopedRefreshOptions<T>): ScopedRefreshState {
  const [state, setState] = useState<{
    scope: string;
    active: boolean;
    error?: string;
  }>({ scope: scopeKey, active: false });
  const inScope = state.scope === scopeKey;
  const refreshing = inScope && state.active;
  const error = inScope ? state.error : undefined;

  const abortRef = useRef<AbortController | null>(null);
  const seqRef = useRef(0);
  const requestRef = useRef(request);
  requestRef.current = request;
  const onSuccessRef = useRef(onSuccess);
  onSuccessRef.current = onSuccess;

  // Abort in-flight work, invalidate pending completions, and clear scope state on scope change or unmount.
  useEffect(() => {
    void scopeKey;
    return () => {
      seqRef.current++;
      abortRef.current?.abort();
      abortRef.current = null;
      setState((prev) =>
        prev.scope === scopeKey && (prev.active || prev.error)
          ? { scope: scopeKey, active: false }
          : prev,
      );
    };
  }, [scopeKey]);

  const showSpinner = Boolean(
    useDelayedValue(refreshing ? true : undefined, {
      showDelayMs: spinnerDelayMs,
      minVisibleMs: spinnerMinVisibleMs,
      resetKey: scopeKey,
      immediateHide: !refreshing && !!error,
    }),
  );

  const clearError = useCallback(() => {
    setState((prev) =>
      prev.scope === scopeKey && prev.error ? { scope: scopeKey, active: prev.active } : prev,
    );
  }, [scopeKey]);

  const refresh = useCallback(() => {
    if (refreshing || !enabled) return;
    const seq = ++seqRef.current;
    const controller = new AbortController();
    abortRef.current = controller;
    let timedOut = false;
    const timer = setTimeout(() => {
      timedOut = true;
      controller.abort();
    }, timeoutMs);
    setState({ scope: scopeKey, active: true });
    void (async () => {
      try {
        const result = await requestRef.current(controller.signal);
        if (seqRef.current !== seq) return;
        if (onSuccessRef.current) {
          await onSuccessRef.current(result);
          if (seqRef.current !== seq) return;
        }
        setState({ scope: scopeKey, active: false });
      } catch (err) {
        if (seqRef.current !== seq) return;
        if (controller.signal.aborted && !timedOut) {
          setState({ scope: scopeKey, active: false });
          return;
        }
        const message = timedOut
          ? timeoutMessage
          : err instanceof Error
            ? err.message
            : String(err);
        setState({ scope: scopeKey, active: false, error: message });
      } finally {
        clearTimeout(timer);
        if (abortRef.current === controller) abortRef.current = null;
      }
    })();
  }, [enabled, refreshing, scopeKey, timeoutMessage, timeoutMs]);

  return { refreshing, error, showSpinner, refresh, clearError };
}
