import { useCallback, useLayoutEffect, useRef, useState } from 'react';

// Proximity to an edge in CSS pixels.
const SCROLL_THRESHOLD_PX = 20;
// One scroll gesture cannot recursively drain a collapsed historical run.
const UNDERFILL_CAP = 2;

// Geometry is measured at the scroll viewport, not at an overscanned virtual row.
export interface StreamGeometry {
  /** Offset into the currently loaded window. */
  scrollTop: number;
  /** Full physical height of the loaded window. */
  scrollHeight: number;
  /** Height of the scroll viewport. */
  clientHeight: number;
}

// Derive navigation state from the real stream edges.
export function streamEdges(
  { scrollHeight, scrollTop, clientHeight }: StreamGeometry,
  hasBefore: boolean,
  hasAfter: boolean,
) {
  const overflowing = hasBefore || hasAfter || scrollHeight - clientHeight > SCROLL_THRESHOLD_PX;
  const atTop = !hasBefore && scrollTop <= SCROLL_THRESHOLD_PX;
  const atBottom = !hasAfter && scrollHeight - scrollTop - clientHeight <= SCROLL_THRESHOLD_PX;
  return {
    overflowing,
    atTop,
    atBottom,
    showTop: overflowing && !atBottom && !atTop,
    showLatest: overflowing && !atBottom,
  };
}

// Load and jump actions are supplied by whichever stream owns pagination.
export interface StreamPages {
  /** Whether another page exists before the window. */
  before: boolean;
  /** Whether another page exists after the window. */
  after: boolean;
  /** Whether a page request is already in progress. */
  busy: boolean;
  /** Load an adjacent older page. */
  older?: () => void | Promise<void>;
  /** Load an adjacent newer page. */
  newer?: () => void | Promise<void>;
  /** Navigate to the beginning. */
  top?: () => unknown;
  /** Navigate to the live tail. */
  latest?: () => unknown;
}

// The current continuation direction, determined by the last navigation action.
type Direction = 'older' | 'newer';

// Coordinate physical scroll measurements with bounded automatic and intentional paging.
export function useStreamScroll(pages: StreamPages, version: unknown, error?: Error) {
  const [viewport, setViewport] = useState<HTMLElement | null>(null);
  const [geometry, setGeometry] = useState<StreamGeometry>({
    scrollTop: 0,
    scrollHeight: 0,
    clientHeight: 0,
  });
  const pending = useRef<object | undefined>(undefined);
  const budget = useRef(UNDERFILL_CAP);
  const direction = useRef<Direction>(pages.after ? 'newer' : 'older');
  const feedbackAtTop = useRef(!pages.after);
  const options = useRef({ pages, error });
  options.current = { pages, error };
  const failedAction = useRef<(() => unknown) | undefined>(undefined);
  const scrollerRef = useCallback((node: HTMLElement | Window | null) => {
    setViewport(node instanceof HTMLElement ? node : null);
  }, []);
  const measure = useCallback(() => {
    if (!viewport) return;
    const { scrollTop, scrollHeight, clientHeight } = viewport;
    setGeometry((old) =>
      old.scrollTop === scrollTop &&
      old.scrollHeight === scrollHeight &&
      old.clientHeight === clientHeight
        ? old
        : { scrollTop, scrollHeight, clientHeight },
    );
  }, [viewport]);
  const run = useCallback(
    async (action: (() => unknown) | undefined, next: Direction, user: boolean, jump = false) => {
      if (!action || (!jump && (pending.current || options.current.pages.busy))) return;
      if (user) budget.current = UNDERFILL_CAP;
      direction.current = next;
      feedbackAtTop.current = jump ? next === 'newer' : next === 'older';
      failedAction.current = action;
      const ticket = {};
      pending.current = ticket;
      try {
        await action();
      } finally {
        if (pending.current === ticket) {
          pending.current = undefined;
          measure();
        }
      }
    },
    [measure],
  );
  const continueAt = useCallback(
    (next: Direction, user: boolean) => {
      const { pages } = options.current;
      if (next === 'older' && pages.before) void run(pages.older, next, user);
      if (next === 'newer' && pages.after) void run(pages.newer, next, user);
    },
    [run],
  );

  useLayoutEffect(() => {
    if (!viewport) return;
    let last = viewport.scrollTop;
    const nearTop = () => viewport.scrollTop <= SCROLL_THRESHOLD_PX;
    const nearBottom = () =>
      viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight <= SCROLL_THRESHOLD_PX;
    const scroll = () => {
      const top = viewport.scrollTop;
      if (top < last && nearTop()) continueAt('older', true);
      if (top > last && nearBottom()) continueAt('newer', true);
      last = top;
      measure();
    };
    const wheel = (event: WheelEvent) => {
      if (event.defaultPrevented || event.ctrlKey) return;
      if (event.deltaY < 0 && nearTop()) continueAt('older', true);
      if (event.deltaY > 0 && nearBottom()) continueAt('newer', true);
    };
    const key = (event: KeyboardEvent) => {
      if (
        event.defaultPrevented ||
        event.ctrlKey ||
        event.altKey ||
        event.metaKey ||
        event.target !== viewport
      )
        return;
      const { pages } = options.current;
      if (event.key === 'Home' && nearTop() && pages.before && pages.top) {
        event.preventDefault();
        void run(pages.top, 'newer', true, true);
      } else if ((event.key === 'PageUp' || event.key === 'ArrowUp') && nearTop() && pages.before) {
        event.preventDefault();
        continueAt('older', true);
      } else if (
        (event.key === 'PageDown' || event.key === 'ArrowDown') &&
        nearBottom() &&
        pages.after
      ) {
        event.preventDefault();
        continueAt('newer', true);
      }
    };
    const resize = new ResizeObserver(measure);
    resize.observe(viewport);
    viewport.addEventListener('scroll', scroll);
    viewport.addEventListener('wheel', wheel, { passive: true });
    viewport.addEventListener('keydown', key);
    measure();
    return () => {
      resize.disconnect();
      viewport.removeEventListener('scroll', scroll);
      viewport.removeEventListener('wheel', wheel);
      viewport.removeEventListener('keydown', key);
    };
  }, [viewport, measure, continueAt, run]);

  const { before, after, busy } = pages;
  useLayoutEffect(() => {
    // Wait for the virtualizer to commit its new measurements before spending a page.
    void version;
    if (!viewport || busy || error) return;
    const frame = requestAnimationFrame(() => {
      measure();
      if (
        pending.current ||
        !viewport.clientHeight ||
        viewport.scrollHeight > viewport.clientHeight ||
        budget.current <= 0
      )
        return;
      if (direction.current === 'older' ? !before : !after) return;
      budget.current -= 1;
      continueAt(direction.current, false);
    });
    return () => cancelAnimationFrame(frame);
  }, [viewport, before, after, busy, error, version, measure, continueAt]);
  return {
    ...streamEdges(geometry, before, after),
    feedbackAtTop: feedbackAtTop.current,
    scrollerRef,
    measure,
    jumpTop: () => void run(pages.top, 'newer', true, true),
    jumpLatest: () => void run(pages.latest, 'older', true, true),
    retry: () => void run(failedAction.current, direction.current, true),
  };
}
