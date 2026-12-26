import { useCallback, useLayoutEffect, useRef, useState } from 'react';

// Proximity to an edge in CSS pixels.
const SCROLL_THRESHOLD_PX = 20;
// Residual distance allowed after scrollTop clamping on fractional-DPI displays.
const TAIL_PIN_EPSILON_PX = 2;
// Default virtualized row estimate shared across stream renderers.
export const STREAM_DEFAULT_ITEM_HEIGHT = 40;
// One scroll gesture cannot recursively drain a collapsed historical run.
const UNDERFILL_CAP = 2;
// Native scroll events may arrive after the wheel, key, or pointer event that initiated them.
const SCROLL_INPUT_MS = 250;
// Virtuoso's probe rows have zero known size until the virtualizer measures them.
const MEASURED_ITEM = '[data-known-size]:not([data-known-size="0"])';

// A return toward the tail must make progress and land within the follow threshold.
function approachesTail(bottom: number, prevBottom: number) {
  return bottom < prevBottom && bottom <= SCROLL_THRESHOLD_PX;
}

// Geometry is measured at the scroll viewport, not at an overscanned virtual row.
interface StreamGeometry {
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

// Window availability and requests supplied by the stream's pagination owner.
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
  /** Load the first window; return true only when it replaces the previous window. */
  top?: () => Promise<boolean | undefined>;
  /** Load the live window; return true only when it replaces the previous window. */
  latest?: () => Promise<boolean | undefined>;
}

// View-specific consumers of viewport geometry and scroll intent.
interface StreamOptions extends StreamPages {
  /** Whether this stream should restore follow intent instead of reading history. */
  initialFollowing?: boolean;
  /** Reports the current viewport and the authoritative follow intent. */
  onViewportChange?: (viewport: HTMLElement, following: boolean) => void;
  /** Preserves the reading offset when the viewport changes size. */
  onResize?: (viewport: HTMLElement, following: boolean) => void;
}

// The current continuation direction, determined by the last navigation action.
type Direction = 'older' | 'newer';

// Native input that can move the viewport to an edge.
interface ScrollInput {
  /** Wheel, key or touch direction; a scrollbar drag may move either way. */
  direction?: Direction;
  /** Expiration if no scroll arrives, or Infinity while dragging the scrollbar. */
  until: number;
}

// Let nested vertical scrollers consume gestures until their matching edge.
function innerCanScroll(target: EventTarget | null, viewport: HTMLElement, next: Direction) {
  for (
    let element = target instanceof Element ? target : null;
    element && element !== viewport;
    element = element.parentElement
  ) {
    const { scrollHeight, scrollTop, clientHeight } = element;
    if (scrollHeight <= clientHeight + 1) continue;
    const { overflowY, overscrollBehaviorY } = getComputedStyle(element);
    if (overflowY !== 'auto' && overflowY !== 'scroll') continue;
    if (overscrollBehaviorY === 'contain' || overscrollBehaviorY === 'none') return true;
    if (next === 'older' ? scrollTop > 0 : scrollTop + clientHeight < scrollHeight - 1) return true;
  }
  return false;
}

// Coordinate physical scroll measurements with bounded automatic and intentional paging.
export function useStreamScroll(pages: StreamOptions, items: readonly unknown[], error?: Error) {
  const following = useRef(pages.initialFollowing ?? !pages.after);
  const isFollowing = useCallback(() => following.current, []);
  // Initial placement is fixed for this virtualizer mount, even if follow intent later changes.
  const [placement, setPlacement] = useState(() => ({
    version: 0,
    atTail: following.current && !pages.after,
  }));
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
  const options = useRef({ pages, error, itemCount: items.length });
  options.current = { pages, error, itemCount: items.length };
  const input = useRef<ScrollInput | undefined>(undefined);
  const geometryFrame = useRef(0);
  const retryAction = useRef<(() => void) | undefined>(undefined);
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
    options.current.pages.onViewportChange?.(viewport, following.current);
  }, [viewport]);
  const restoreOffset = useCallback(
    (offset: number | undefined) => {
      if (!viewport || offset === undefined) return;
      viewport.scrollTop = offset;
      measure();
    },
    [viewport, measure],
  );
  const run = useCallback(
    async (
      action: (() => unknown) | undefined,
      next: Direction,
      user: boolean,
      jump?: 'top' | 'latest',
    ): Promise<void> => {
      if (!action || (!jump && (pending.current || options.current.pages.busy))) return;
      input.current = undefined;
      if (jump === 'top' && following.current) {
        following.current = false;
        measure();
      }
      if (user) budget.current = UNDERFILL_CAP;
      direction.current = next;
      feedbackAtTop.current = jump ? next === 'newer' : next === 'older';
      retryAction.current = () => void run(action, next, true, jump);
      const ticket = {};
      pending.current = ticket;
      try {
        const moved = await action();
        if (jump && moved === true && pending.current === ticket) {
          following.current = jump === 'latest';
          setPlacement((old) => ({ version: old.version + 1, atTail: jump === 'latest' }));
        }
      } finally {
        if (pending.current === ticket) {
          pending.current = undefined;
          // A successful window jump reports from the replacement viewport, not the old rows.
          if (!jump) measure();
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

  const listChanged = useCallback(() => {
    if (!viewport || geometryFrame.current) return;
    // Virtuoso reports both rendered list and footer measurements. Coalesce them with viewport changes.
    geometryFrame.current = requestAnimationFrame(() => {
      geometryFrame.current = 0;
      const { pages, error, itemCount } = options.current;
      if (following.current && !pages.after && viewport.clientHeight > 0) {
        const max = viewport.scrollHeight - viewport.clientHeight;
        if (max - viewport.scrollTop > TAIL_PIN_EPSILON_PX) viewport.scrollTop = max;
      }
      measure();
      if (
        pages.busy ||
        error ||
        pending.current ||
        !viewport.clientHeight ||
        viewport.scrollHeight > viewport.clientHeight ||
        budget.current <= 0 ||
        (itemCount > 0 && !viewport.querySelector(MEASURED_ITEM))
      )
        return;
      if (direction.current === 'older' ? !pages.before : !pages.after) return;
      budget.current -= 1;
      continueAt(direction.current, false);
    });
  }, [viewport, measure, continueAt]);

  const jump = useCallback(
    (target: 'top' | 'latest') => {
      const { pages } = options.current;
      const action = target === 'top' ? pages.top : pages.after ? pages.latest : undefined;
      if (action) {
        void run(action, target === 'top' ? 'newer' : 'older', true, target);
      } else if (target === 'top' || !pages.after) {
        input.current = undefined;
        following.current = target === 'latest';
        if (target === 'top' && viewport) viewport.scrollTop = 0;
        measure();
        listChanged();
      }
    },
    [viewport, run, measure, listChanged],
  );

  useLayoutEffect(() => {
    if (!viewport) return;
    let last = viewport.scrollTop;
    let height = viewport.scrollHeight;
    let clientHeight = viewport.clientHeight;
    let touchY: number | undefined;
    const nearTop = () => viewport.scrollTop <= SCROLL_THRESHOLD_PX;
    const nearBottom = () =>
      viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight <= SCROLL_THRESHOLD_PX;
    const arm = (direction?: Direction, dragging = false) => {
      last = viewport.scrollTop;
      height = viewport.scrollHeight;
      clientHeight = viewport.clientHeight;
      input.current = {
        direction,
        until: dragging ? Infinity : performance.now() + SCROLL_INPUT_MS,
      };
    };
    const scrollEnd = () => {
      if (input.current?.until !== Infinity) input.current = undefined;
    };
    const scroll = () => {
      const top = viewport.scrollTop;
      const next = top < last ? 'older' : top > last ? 'newer' : undefined;
      const gesture = input.current;
      const userScroll =
        next &&
        gesture &&
        gesture.until >= performance.now() &&
        (!gesture.direction || gesture.direction === next);
      const bottom = Math.max(0, viewport.scrollHeight - viewport.clientHeight - top);
      const prevBottom = Math.max(0, height - clientHeight - last);
      // Touch and scrollbar input must actually move away from the bottom, not just accompany a clamp.
      if (userScroll && next === 'older' && bottom > prevBottom) following.current = false;
      // Compare with geometry sampled at input time, including any silent growth before the gesture.
      if (
        userScroll &&
        next === 'newer' &&
        !options.current.pages.after &&
        approachesTail(bottom, prevBottom)
      )
        following.current = true;
      // Ignore layout jumps, but allow small estimate corrections during virtual scrolling.
      if (userScroll && Math.abs(height - viewport.scrollHeight) <= SCROLL_THRESHOLD_PX) {
        arm(gesture.direction, gesture.until === Infinity);
        if (next === 'older' ? nearTop() : nearBottom()) continueAt(next, true);
      }
      last = top;
      height = viewport.scrollHeight;
      clientHeight = viewport.clientHeight;
      // A late virtualizer scroll can invalidate the last correction with no size notification.
      measure();
      if (following.current && !options.current.pages.after && bottom > TAIL_PIN_EPSILON_PX)
        listChanged();
    };
    const wheel = (event: WheelEvent) => {
      if (!event.deltaY) return;
      const next = event.deltaY < 0 ? 'older' : 'newer';
      if (event.defaultPrevented || event.ctrlKey || innerCanScroll(event.target, viewport, next)) {
        input.current = undefined;
        return;
      }
      arm(next);
      noteDirectInput(next);
      if (next === 'older' ? nearTop() : nearBottom()) continueAt(next, true);
    };
    const touchStart = (event: TouchEvent) => {
      touchY = event.touches.length === 1 ? event.touches[0]?.clientY : undefined;
      input.current = undefined;
    };
    const touchMove = (event: TouchEvent) => {
      const previousY = touchY;
      touchY = event.touches.length === 1 ? event.touches[0]?.clientY : undefined;
      if (touchY === undefined || event.defaultPrevented) {
        input.current = undefined;
      } else if (previousY !== undefined && touchY !== previousY) {
        const next = touchY > previousY ? 'older' : 'newer';
        if (innerCanScroll(event.target, viewport, next)) input.current = undefined;
        else arm(next);
      }
    };
    const touchCancel = () => {
      input.current = undefined;
      touchY = undefined;
    };
    const pointer = (event: MouseEvent) => {
      if (event.button === 0 && event.target === viewport) arm(undefined, true);
    };
    const mouseUp = () => {
      // The final drag scroll can be delivered after mouseup.
      if (input.current?.until === Infinity)
        input.current = { direction: undefined, until: performance.now() + SCROLL_INPUT_MS };
    };
    const noteDirectInput = (next: Direction) => {
      const { pages } = options.current;
      if (next === 'older' && (viewport.scrollTop > 0 || pages.before) && following.current) {
        following.current = false;
        measure();
      } else if (
        next === 'newer' &&
        !pages.after &&
        !following.current &&
        viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop <= TAIL_PIN_EPSILON_PX
      ) {
        // A reader can already be at the exact bottom after a clamp, with no possible downward scroll event.
        following.current = true;
        measure();
      }
    };
    const key = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.ctrlKey || event.altKey || event.metaKey) return;
      const { target } = event;
      // Space activates row controls, while editors and form fields own their navigation keys.
      if (
        (event.key === ' ' && target !== viewport) ||
        (target instanceof HTMLElement && target.isContentEditable) ||
        (target instanceof Element && target.closest('input, select, textarea'))
      )
        return;
      const { pages } = options.current;
      const isScrollUpKey =
        event.key === 'Home' ||
        event.key === 'PageUp' ||
        event.key === 'ArrowUp' ||
        (event.key === ' ' && event.shiftKey);
      const next = isScrollUpKey
        ? 'older'
        : ['End', 'PageDown', 'ArrowDown', ' '].includes(event.key)
          ? 'newer'
          : undefined;
      if (!next || innerCanScroll(target, viewport, next)) return;
      // End targets the live tail, which can move as the virtualizer measures the last rows.
      if (event.key === 'End' && !pages.after && !following.current) {
        event.preventDefault();
        jump('latest');
        return;
      }
      noteDirectInput(next);
      if (event.key === 'Home' && nearTop() && pages.before && pages.top) {
        event.preventDefault();
        jump('top');
      } else if (
        (event.key === 'PageUp' ||
          event.key === 'ArrowUp' ||
          (event.key === ' ' && event.shiftKey)) &&
        nearTop() &&
        pages.before
      ) {
        event.preventDefault();
        continueAt('older', true);
      } else if (
        (event.key === 'PageDown' || event.key === 'ArrowDown') &&
        nearBottom() &&
        pages.after
      ) {
        event.preventDefault();
        continueAt('newer', true);
      } else arm(next);
    };
    const resize = new ResizeObserver(() => {
      options.current.pages.onResize?.(viewport, following.current);
      listChanged();
    });
    resize.observe(viewport);
    viewport.addEventListener('scroll', scroll);
    viewport.addEventListener('scrollend', scrollEnd);
    viewport.addEventListener('wheel', wheel, { passive: true });
    viewport.addEventListener('touchstart', touchStart, { passive: true });
    viewport.addEventListener('touchmove', touchMove, { passive: true });
    viewport.addEventListener('touchcancel', touchCancel);
    viewport.addEventListener('mousedown', pointer);
    window.addEventListener('mouseup', mouseUp);
    viewport.addEventListener('keydown', key);
    measure();
    return () => {
      cancelAnimationFrame(geometryFrame.current);
      geometryFrame.current = 0;
      input.current = undefined;
      resize.disconnect();
      viewport.removeEventListener('scroll', scroll);
      viewport.removeEventListener('scrollend', scrollEnd);
      viewport.removeEventListener('wheel', wheel);
      viewport.removeEventListener('touchstart', touchStart);
      viewport.removeEventListener('touchmove', touchMove);
      viewport.removeEventListener('touchcancel', touchCancel);
      viewport.removeEventListener('mousedown', pointer);
      window.removeEventListener('mouseup', mouseUp);
      viewport.removeEventListener('keydown', key);
    };
  }, [viewport, measure, listChanged, continueAt, jump]);

  const { before, after, busy } = pages;
  useLayoutEffect(() => {
    // Re-measure after any stream update so floating controls track growth even without adjacent pages.
    void items;
    void before;
    void after;
    void busy;
    void error;
    listChanged();
  }, [items, before, after, busy, error, listChanged]);
  return {
    ...streamEdges(geometry, before, after),
    feedbackAtTop: feedbackAtTop.current,
    scrollerRef,
    measure,
    listChanged,
    restoreOffset,
    placement,
    isFollowing,
    jumpTop: () => jump('top'),
    jumpLatest: () => jump('latest'),
    retry: () => retryAction.current?.(),
  };
}
