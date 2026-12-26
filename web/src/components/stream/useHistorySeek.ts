import { useLayoutEffect, useRef } from 'react';
import {
  type HistorySpan,
  type HistoryTarget,
  historyDestination,
  historyList,
} from './historyCoordinates';

// Combines the state owner's successful target with the UI-only fraction and row placement.
export function useHistorySeek(
  target: HistoryTarget | null | undefined,
  seek: ((index: number) => Promise<boolean>) | undefined,
  spans: readonly (HistorySpan | undefined)[],
  edgeVersion: number,
  onArrive: () => void,
  onScrollPosition: (viewport: HTMLElement) => void,
) {
  const request = useRef<{ index: number; fraction: number }>(undefined);
  const running = useRef<object>(undefined);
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
    previous.current.edge = edgeVersion;
    placement.current = undefined;
  }
  if (target && target.version !== previous.current.target) {
    previous.current.target = target.version;
    const fraction = request.current?.index === target.index ? request.current.fraction : 0;
    placement.current = {
      version: target.version,
      row: historyDestination(spans, target.index + fraction),
      pending: true,
    };
  }
  const landing = placement.current;
  const arrive = useRef(onArrive);
  arrive.current = onArrive;
  useLayoutEffect(() => {
    if (landing) arrive.current();
  }, [landing]);

  return {
    landing,
    isRunning: () => Boolean(running.current),
    isPlacing: () => Boolean(landing?.pending),
    interrupt: () => {
      if (landing) landing.pending = false;
    },
    seek:
      seek &&
      (async (position: number) => {
        const index = Math.floor(position);
        request.current = { index, fraction: position - index };
        const ticket = {};
        running.current = ticket;
        try {
          return await seek(index);
        } finally {
          if (running.current === ticket) running.current = undefined;
        }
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
      // Virtuoso positions by index first. Fine-tune only once its actual row is ready.
      viewport.scrollTop +=
        bounds.top -
        viewport.getBoundingClientRect().top -
        viewport.clientTop +
        fraction * bounds.height;
      onScrollPosition(viewport);
    },
  };
}
