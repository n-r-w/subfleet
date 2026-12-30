import { useLayoutEffect, useRef } from 'react';
import {
  type HistorySpan,
  type HistoryTarget,
  historyDestination,
  historyList,
} from './historyCoordinates';

// Leave the sought content below the top jump button, including its focus outline.
const LANDING_CLEARANCE = 48;

// Exposes the completed placement version to overlays that refine the selected row position.
export const historyPlacementAttribute = 'data-history-placement';

// Combines the state owner's successful target with the UI-only fraction and row placement.
export function useHistorySeek(
  target: HistoryTarget | null | undefined,
  seek: ((index: number) => Promise<boolean>) | undefined,
  spans: readonly (HistorySpan | undefined)[],
  edgeVersion: string | number,
  onArrive: () => void,
  onScrollPosition: (viewport: HTMLElement) => void,
) {
  const request = useRef<{ index: number; fraction: number }>(undefined);
  const previous = useRef({ target: target?.version, edge: edgeVersion });
  const placement = useRef<{
    /** Version is also the identity of the replacement virtual list. */
    version: number;
    /** Resolved destination in the replacement list. */
    row?: ReturnType<typeof historyDestination>;
    /** Whether the final pixel placement still needs real row measurements. */
    pending: boolean;
  }>(undefined);
  if (previous.current.edge !== edgeVersion) {
    previous.current = { edge: edgeVersion, target: target?.version };
    placement.current = undefined;
    request.current = undefined;
  } else if (target && target.version !== previous.current.target) {
    previous.current.target = target.version;
    const row =
      'displayIndex' in target
        ? { index: target.displayIndex, fraction: 0 }
        : historyDestination(
            spans,
            target.index + (request.current?.index === target.index ? request.current.fraction : 0),
          );
    placement.current = { version: target.version, row, pending: true };
  }
  const landing = placement.current;
  const arrive = useRef(onArrive);
  arrive.current = onArrive;
  useLayoutEffect(() => {
    if (landing) arrive.current();
  }, [landing]);

  return {
    landing,
    isPlacing: () => Boolean(landing?.pending),
    interrupt: () => {
      if (landing) landing.pending = false;
    },
    seek:
      seek &&
      ((position: number) => {
        const index = Math.floor(position);
        request.current = { index, fraction: position - index };
        return seek(index);
      }),
    place: (viewport: HTMLElement) => {
      if (!landing?.pending || !viewport.isConnected) return;
      if (!landing.row) {
        landing.pending = false;
        return;
      }
      const list = historyList(viewport);
      if (!list || list.style.visibility === 'hidden') return;
      const { index, fraction } = landing.row;
      const row = list.querySelector(`:scope > [data-index="${index}"]`);
      if (!row) return;
      const bounds = row.getBoundingClientRect();
      if (!bounds.height) return;
      landing.pending = false;
      const point = fraction * bounds.height;
      const available = viewport.clientHeight - LANDING_CLEARANCE;
      // Expose the opening when the row fits below the button or the target is close to it.
      // Deep in a tall row, keep the fractional destination instead of snapping to its opening.
      const alignOpening =
        bounds.height <= available || point <= Math.min(LANDING_CLEARANCE, available);
      viewport.scrollTop +=
        bounds.top -
        viewport.getBoundingClientRect().top -
        viewport.clientTop +
        (alignOpening ? 0 : point) -
        LANDING_CLEARANCE;
      onScrollPosition(viewport);
      viewport.setAttribute(historyPlacementAttribute, String(landing.version));
    },
  };
}
