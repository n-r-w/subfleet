import { useEffect, useRef, useState } from 'react';

export interface DelayedValueOptions {
  /** Also delay a value present at mount or when the identity resets. */
  delayInitial?: boolean;
  /** Wait before revealing a newly active transient value (default 200ms). */
  showDelayMs?: number;
  /** Once revealed, keep visible for at least this duration before hiding (default 400ms). */
  minVisibleMs?: number;
  /** Identity key (e.g. task id); changing it resets state immediately without cross-chat bleed. */
  resetKey?: string;
  /** Bypass showDelayMs when the current value must appear immediately (e.g. an error/recovery banner). */
  immediateShow?: boolean;
  /** Bypass minVisibleMs when hiding (e.g. chat transitioned to an error/failed state). */
  immediateHide?: boolean;
}

/**
 * Delays showing transient values and holds them visible for a minimum duration
 * so short-lived operations never flash briefly on screen.
 */
export function useDelayedValue<T>(
  value: T | undefined,
  options?: DelayedValueOptions,
): T | undefined {
  const showDelayMs = options?.showDelayMs ?? 200;
  const minVisibleMs = options?.minVisibleMs ?? 400;
  const resetKey = options?.resetKey;
  const immediateShow = options?.immediateShow ?? false;
  const immediateHide = options?.immediateHide ?? false;
  const delayInitial = options?.delayInitial ?? false;
  const initialValue = delayInitial && !immediateShow && showDelayMs > 0 ? undefined : value;

  const [state, setState] = useState<{
    key: string | undefined;
    displayed: T | undefined;
    shownAt: number | null;
  }>(() => ({
    key: resetKey,
    displayed: initialValue,
    shownAt: initialValue !== undefined ? Date.now() : null,
  }));
  const timerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  const displayed =
    delayInitial && value === undefined && immediateHide
      ? undefined
      : state.key === resetKey
        ? state.displayed
        : initialValue;

  useEffect(() => {
    if (timerRef.current !== undefined) {
      clearTimeout(timerRef.current);
      timerRef.current = undefined;
    }

    if (state.key !== resetKey) {
      setState({
        key: resetKey,
        displayed: initialValue,
        shownAt: initialValue !== undefined ? Date.now() : null,
      });
      return;
    }

    if (value !== undefined) {
      if (state.displayed !== undefined || immediateShow || showDelayMs <= 0) {
        if (state.displayed !== value) {
          setState({
            key: resetKey,
            displayed: value,
            shownAt: state.displayed === undefined ? Date.now() : state.shownAt,
          });
        }
        return;
      }
      timerRef.current = setTimeout(() => {
        timerRef.current = undefined;
        setState({ key: resetKey, displayed: value, shownAt: Date.now() });
      }, showDelayMs);
      return;
    }

    if (state.displayed === undefined) {
      return;
    }
    if (immediateHide || minVisibleMs <= 0) {
      setState({ key: resetKey, displayed: undefined, shownAt: null });
      return;
    }
    const elapsed = state.shownAt === null ? minVisibleMs : Date.now() - state.shownAt;
    const remaining = minVisibleMs - elapsed;
    if (remaining <= 0) {
      setState({ key: resetKey, displayed: undefined, shownAt: null });
      return;
    }
    timerRef.current = setTimeout(() => {
      timerRef.current = undefined;
      setState({ key: resetKey, displayed: undefined, shownAt: null });
    }, remaining);
  }, [
    value,
    state.key,
    state.displayed,
    state.shownAt,
    resetKey,
    showDelayMs,
    minVisibleMs,
    immediateShow,
    immediateHide,
    initialValue,
  ]);

  useEffect(() => {
    return () => {
      if (timerRef.current !== undefined) {
        clearTimeout(timerRef.current);
      }
    };
  }, []);

  return displayed;
}
