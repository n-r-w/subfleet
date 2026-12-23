import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';

// Proximity to an edge in CSS pixels.
const SCROLL_THRESHOLD_PX = 20;
// Quiet period after reaching the bottom before ending programmatic tail-jump settling.
const TAIL_SETTLE_QUIET_MS = 200;
// Upper bound on programmatic tail-jump settling so continuous layout churn cannot hold it indefinitely.
const TAIL_SETTLE_CAP_MS = 1200;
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

// Scroll positions and window state evaluated to update tail-follow behavior.
export interface StreamFollowParams {
  /** Whether tail auto-follow is currently active. */
  following: boolean;
  /** Whether newer pages exist after the loaded window. */
  hasAfter: boolean;
  /** Current scrollTop offset. */
  top: number;
  /** Current maximum scrollable offset. */
  max: number;
  /** Previous scrollTop offset. */
  prevTop: number;
  /** Previous maximum scrollable offset. */
  prevMax: number;
}

// A return toward the tail must make progress and land within the follow threshold.
function approachesTail(bottom: number, prevBottom: number) {
  return bottom < prevBottom && bottom <= SCROLL_THRESHOLD_PX;
}

// Determine whether a scroll event should pause, resume, or preserve tail follow.
export function nextStreamFollow({
  following,
  hasAfter,
  top,
  max,
  prevTop,
  prevMax,
}: StreamFollowParams): 'pause' | 'resume' | 'keep' {
  const bottom = Math.max(0, max - top);
  const prevBottom = Math.max(0, prevMax - prevTop);
  const movedUp = top < prevTop;
  const movedDown = top > prevTop;
  const awayFromBottom = bottom > prevBottom + 1;
  if (hasAfter) return 'pause';
  if (following) {
    // Pure bottom layout clamps keep bottom <= SCROLL_THRESHOLD_PX; genuine upward travel cancels follow even during shrink.
    return movedUp && awayFromBottom && bottom > SCROLL_THRESHOLD_PX ? 'pause' : 'keep';
  }
  // Require progress toward the bottom (or exact arrival from a prior bottom clamp) so upward size compensation cannot resume follow.
  return movedDown && (approachesTail(bottom, prevBottom) || (bottom === 0 && prevBottom === 0))
    ? 'resume'
    : 'keep';
}

// Coordinates programmatic Jump to latest settling across virtualized height updates.
export function useTailJump(initiallyActive = false) {
  const active = useRef(initiallyActive);
  // Becomes true only after a post-jump frame or scroll confirms arrival at the bottom.
  const settled = useRef(false);
  const quietTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const capTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  const cancel = useCallback(() => {
    active.current = false;
    settled.current = false;
    if (quietTimer.current !== null) {
      clearTimeout(quietTimer.current);
      quietTimer.current = null;
    }
    if (capTimer.current !== null) {
      clearTimeout(capTimer.current);
      capTimer.current = null;
    }
  }, []);

  const start = useCallback(() => {
    cancel();
    active.current = true;
    capTimer.current = setTimeout(cancel, TAIL_SETTLE_CAP_MS);
  }, [cancel]);

  // Arm or extend the short quiet timer once the viewport is within the bottom threshold.
  const noteAtBottom = useCallback(
    (bottom: number) => {
      if (!active.current || bottom > SCROLL_THRESHOLD_PX) return;
      settled.current = true;
      if (quietTimer.current !== null) clearTimeout(quietTimer.current);
      quietTimer.current = setTimeout(cancel, TAIL_SETTLE_QUIET_MS);
    },
    [cancel],
  );

  // Keep the settle window open when newly mounted tail items change list height.
  const noteGrowth = useCallback(() => {
    if (!active.current) return;
    settled.current = false;
    if (quietTimer.current !== null) {
      clearTimeout(quietTimer.current);
      quietTimer.current = null;
    }
  }, []);

  // Arm the cap timer if mounted directly into a cross-page tail jump, and clean up on unmount.
  useEffect(() => {
    if (initiallyActive) start();
    return cancel;
  }, [initiallyActive, start, cancel]);

  // Inspect a scroll update during programmatic settling: repin when short of bottom, or cancel on upward jump from settled bottom.
  const handleScroll = useCallback(
    ({
      top,
      max,
      prevTop,
      prevMax,
    }: Pick<StreamFollowParams, 'top' | 'max' | 'prevTop' | 'prevMax'>):
      | 'ignore'
      | 'repin'
      | 'fallthrough' => {
      if (!active.current) return 'fallthrough';
      const bottom = Math.max(0, max - top);
      const prevBottom = Math.max(0, prevMax - prevTop);
      // An upward scroll after settling at bottom with unchanged height is not tail growth.
      if (
        settled.current &&
        prevBottom <= SCROLL_THRESHOLD_PX &&
        top < prevTop &&
        max === prevMax
      ) {
        cancel();
        return 'fallthrough';
      }
      if (bottom > TAIL_PIN_EPSILON_PX || max !== prevMax) {
        noteGrowth();
        return 'repin';
      }
      noteAtBottom(bottom);
      return 'ignore';
    },
    [cancel, noteAtBottom, noteGrowth],
  );

  return useMemo(
    () => ({
      active,
      start,
      cancel,
      noteAtBottom,
      noteGrowth,
      handleScroll,
    }),
    [start, cancel, noteAtBottom, noteGrowth, handleScroll],
  );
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
  /** Called synchronously when user input scrolls upward so callers can cancel tail follow. */
  onUserScrollUp?: () => void;
  /** Called when downward user input brings the viewport within the live-tail threshold. */
  onUserScrollBottom?: () => void;
  /** Called when the scroll viewport is resized. */
  onResize?: () => void;
}

// The current continuation direction, determined by the last navigation action.
type Direction = 'older' | 'newer';

// Native input that can move the viewport to an edge.
interface ScrollInput {
  /** Direction of wheel/key movement; touch and scrollbar dragging can move either way. */
  direction?: Direction;
  /** Expiration if no scroll arrives, or Infinity while dragging the scrollbar. */
  until: number;
}

// Let nested vertical scrollers consume a wheel gesture until their matching edge.
function innerCanScroll(event: WheelEvent, viewport: HTMLElement) {
  for (
    let element = event.target instanceof Element ? event.target : null;
    element && element !== viewport;
    element = element.parentElement
  ) {
    const { scrollHeight, scrollTop, clientHeight } = element;
    if (scrollHeight <= clientHeight + 1) continue;
    const { overflowY } = getComputedStyle(element);
    if (
      (overflowY === 'auto' || overflowY === 'scroll') &&
      (event.deltaY < 0 ? scrollTop > 0 : scrollTop + clientHeight < scrollHeight - 1)
    )
      return true;
  }
  return false;
}

// Coordinate physical scroll measurements with bounded automatic and intentional paging.
export function useStreamScroll(pages: StreamPages, items: readonly unknown[], error?: Error) {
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
  const fillFrame = useRef(0);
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
      input.current = undefined;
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

  const listChanged = useCallback(() => {
    if (!viewport || fillFrame.current) return;
    fillFrame.current = requestAnimationFrame(() => {
      fillFrame.current = 0;
      measure();
      const { pages, error, itemCount } = options.current;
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

  useLayoutEffect(() => {
    if (!viewport) return;
    let last = viewport.scrollTop;
    let height = viewport.scrollHeight;
    const nearTop = () => viewport.scrollTop <= SCROLL_THRESHOLD_PX;
    const nearBottom = () =>
      viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight <= SCROLL_THRESHOLD_PX;
    const arm = (direction?: Direction, dragging = false) => {
      last = viewport.scrollTop;
      height = viewport.scrollHeight;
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
      const prevBottom = Math.max(0, height - viewport.clientHeight - last);
      // Pause follow on genuine upward drag/touch travel even when virtual row heights shift, while ignoring shrink clamps.
      if (userScroll && next === 'older' && bottom > prevBottom)
        options.current.pages.onUserScrollUp?.();
      // Compare with geometry sampled at input time, including any silent growth before the gesture.
      if (
        userScroll &&
        next === 'newer' &&
        !options.current.pages.after &&
        approachesTail(bottom, prevBottom)
      )
        options.current.pages.onUserScrollBottom?.();
      // Ignore layout jumps, but allow small estimate corrections during virtual scrolling.
      if (userScroll && Math.abs(height - viewport.scrollHeight) <= SCROLL_THRESHOLD_PX) {
        arm(gesture.direction, gesture.until === Infinity);
        if (next === 'older' ? nearTop() : nearBottom()) continueAt(next, true);
      }
      last = top;
      height = viewport.scrollHeight;
      measure();
    };
    const wheel = (event: WheelEvent) => {
      if (
        event.defaultPrevented ||
        event.ctrlKey ||
        !event.deltaY ||
        innerCanScroll(event, viewport)
      )
        return;
      const next = event.deltaY < 0 ? 'older' : 'newer';
      if (next === 'older' && (viewport.scrollTop > 0 || options.current.pages.before))
        options.current.pages.onUserScrollUp?.();
      arm(next);
      if (next === 'older' ? nearTop() : nearBottom()) continueAt(next, true);
    };
    const touch = () => arm();
    const pointer = (event: MouseEvent) => {
      if (event.button === 0 && event.target === viewport) arm(undefined, true);
    };
    const mouseUp = () => {
      // The final drag scroll can be delivered after mouseup.
      if (input.current?.until === Infinity)
        input.current = { direction: undefined, until: performance.now() + SCROLL_INPUT_MS };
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
      const isScrollUpKey =
        event.key === 'Home' ||
        event.key === 'PageUp' ||
        event.key === 'ArrowUp' ||
        (event.key === ' ' && event.shiftKey);
      if (isScrollUpKey && (viewport.scrollTop > 0 || pages.before)) {
        pages.onUserScrollUp?.();
      }
      if (event.key === 'Home' && nearTop() && pages.before && pages.top) {
        event.preventDefault();
        void run(pages.top, 'newer', true, true);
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
      } else if (['Home', 'PageUp', 'ArrowUp'].includes(event.key)) {
        arm('older');
      } else if (['End', 'PageDown', 'ArrowDown'].includes(event.key)) {
        arm('newer');
      } else if (event.key === ' ') {
        arm(event.shiftKey ? 'older' : 'newer');
      }
    };
    const resize = new ResizeObserver(() => {
      options.current.pages.onResize?.();
      listChanged();
    });
    resize.observe(viewport);
    viewport.addEventListener('scroll', scroll);
    viewport.addEventListener('scrollend', scrollEnd);
    viewport.addEventListener('wheel', wheel, { passive: true });
    viewport.addEventListener('touchmove', touch, { passive: true });
    viewport.addEventListener('mousedown', pointer);
    window.addEventListener('mouseup', mouseUp);
    viewport.addEventListener('keydown', key);
    measure();
    return () => {
      cancelAnimationFrame(fillFrame.current);
      fillFrame.current = 0;
      input.current = undefined;
      resize.disconnect();
      viewport.removeEventListener('scroll', scroll);
      viewport.removeEventListener('scrollend', scrollEnd);
      viewport.removeEventListener('wheel', wheel);
      viewport.removeEventListener('touchmove', touch);
      viewport.removeEventListener('mousedown', pointer);
      window.removeEventListener('mouseup', mouseUp);
      viewport.removeEventListener('keydown', key);
    };
  }, [viewport, measure, listChanged, continueAt, run]);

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
    jumpTop: () => void run(pages.top, 'newer', true, true),
    jumpLatest: () => void run(pages.latest, 'older', true, true),
    retry: () => void run(failedAction.current, direction.current, true),
  };
}
