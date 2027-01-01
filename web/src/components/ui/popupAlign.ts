import { type RefObject, useEffect, useState, useSyncExternalStore } from 'react';

/** Recalculate the virtual list budget when the viewport changes. */
function subscribeResize(notify: () => void) {
  window.addEventListener('resize', notify);
  return () => window.removeEventListener('resize', notify);
}

/** Leave the search input visible even when it sits midway down the viewport. */
export function useSearchListHeight() {
  // Reserve half the trigger height plus popup padding on the roomier side.
  return useSyncExternalStore(subscribeResize, () =>
    Math.max(32, Math.min(256, Math.floor(window.innerHeight / 2) - 32)),
  );
}

/** Measure the roomier side of a checkout trigger, reserving popup chrome. */
export function availablePopupHeight(trigger: HTMLElement | null) {
  if (!trigger) return undefined;
  const { top, bottom } = trigger.getBoundingClientRect();
  return Math.max(0, Math.floor(Math.max(top, window.innerHeight - bottom)) - 16);
}

/** Follow available space while a checkout menu is open. */
export function usePopupHeight(open: boolean, triggerRef: RefObject<HTMLElement | null>) {
  const [maxHeight, setMaxHeight] = useState<number>();
  // Measure available height on open and keep it synced while the viewport resizes.
  useEffect(() => {
    if (!open) return;
    const measure = () => setMaxHeight(availablePopupHeight(triggerRef.current));
    measure();
    window.addEventListener('resize', measure);
    return () => window.removeEventListener('resize', measure);
  }, [open, triggerRef]);
  return maxHeight;
}

/** Flip to the roomier side, then shift into view if neither side fits. */
export const pickerAlign = {
  // rc-trigger includes the placement offset even when shifting against an edge.
  offset: [0, 0],
  overflow: { adjustX: true, shiftX: true, adjustY: true, shiftY: true },
};
