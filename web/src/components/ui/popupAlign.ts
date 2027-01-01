import { useSyncExternalStore } from 'react';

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

/** Flip to the roomier side, then shift into view if neither side fits. */
export const pickerAlign = {
  // rc-trigger includes the placement offset even when shifting against an edge.
  offset: [0, 0],
  overflow: { adjustX: true, shiftX: true, adjustY: true, shiftY: true },
};
