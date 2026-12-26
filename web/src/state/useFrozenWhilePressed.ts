import { type PointerEvent, useCallback, useEffect, useRef, useState } from 'react';

/**
 * Snapshot state returned by useFrozenWhilePressed so callers can render a
 * stable value during a pointer press and attach the press handler to the
 * interactive container.
 */
export interface FrozenWhilePressed<T> {
  /** Current value, or the snapshot captured when the pointer went down. */
  value: T;
  /** Attach to the list container to freeze updates for the duration of a supported press. */
  onPointerDown: (event: PointerEvent) => void;
}

/**
 * Defers updates to a live-sorted list value while an activation or context button
 * is held down inside the container so rows do not shift between pointerdown
 * and click or contextmenu.
 */
export function useFrozenWhilePressed<T>(
  value: T,
  includeSecondary = false,
): FrozenWhilePressed<T> {
  const [frozen, setFrozen] = useState<{ snapshot: T } | null>(null);
  const latestRef = useRef(value);
  latestRef.current = value;
  const releaseTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const release = useCallback(() => {
    if (releaseTimerRef.current !== null) {
      clearTimeout(releaseTimerRef.current);
      releaseTimerRef.current = null;
    }
    setFrozen(null);
  }, []);

  const scheduleRelease = useCallback(() => {
    // Defer unfreeze past the browser's pointerup -> mouseup -> click dispatch
    // so a pending reorder cannot move the target before click fires.
    if (releaseTimerRef.current !== null) return;
    releaseTimerRef.current = setTimeout(release, 0);
  }, [release]);

  const onPointerDown = useCallback(
    (event: PointerEvent) => {
      if (event.button !== 0 && !(includeSecondary && event.button === 2)) return;
      if (releaseTimerRef.current !== null) {
        clearTimeout(releaseTimerRef.current);
        releaseTimerRef.current = null;
      }
      setFrozen({ snapshot: latestRef.current });
    },
    [includeSecondary],
  );

  const isFrozen = frozen !== null;
  useEffect(() => {
    if (!isFrozen) return;
    // Capture-phase pointerup/pointercancel ensure release even when a nested
    // control stops event propagation; window click releases immediately after
    // normal activation without waiting for the fallback timer.
    window.addEventListener('pointerup', scheduleRelease, true);
    window.addEventListener('pointercancel', release, true);
    window.addEventListener('blur', release);
    window.addEventListener('click', release);
    return () => {
      window.removeEventListener('pointerup', scheduleRelease, true);
      window.removeEventListener('pointercancel', release, true);
      window.removeEventListener('blur', release);
      window.removeEventListener('click', release);
    };
  }, [isFrozen, release, scheduleRelease]);

  useEffect(
    () => () => {
      if (releaseTimerRef.current !== null) {
        clearTimeout(releaseTimerRef.current);
      }
    },
    [],
  );

  return { value: frozen ? frozen.snapshot : value, onPointerDown };
}
