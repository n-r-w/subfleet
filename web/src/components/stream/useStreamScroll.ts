import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import {
  type HistoryPosition,
  type HistorySpan,
  type HistoryTarget,
  historyList,
  unit,
  visibleHistory,
} from './historyCoordinates';
import { useHistorySeek } from './useHistorySeek';

// Proximity to an edge in CSS pixels.
const SCROLL_THRESHOLD_PX = 20;
// Minimum touch displacement in CSS pixels to lock horizontal vs vertical paging intent.
const TOUCH_AXIS_LOCK_PX = 8;
// Residual distance allowed after scrollTop clamping on fractional-DPI displays.
const TAIL_PIN_EPSILON_PX = 2;
// Default virtualized row estimate shared across stream renderers.
export const STREAM_DEFAULT_ITEM_HEIGHT = 40;
// One scroll gesture cannot recursively drain a collapsed historical run.
const UNDERFILL_CAP = 2;
// Native scroll events may arrive after the wheel, key, or pointer event that initiated them.
const SCROLL_INPUT_MS = 250;
// Physical travel for an arrow key on the rail; page keys use the viewport height.
const ARROW_SCROLL_PX = 40;
// Empty geometry before the first ranked window is rendered.
const NO_SPANS: readonly (HistorySpan | undefined)[] = [];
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
  /** Whether another surface covers the stream and must suppress navigation. */
  covered?: boolean;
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
  /** A small upward wheel tick whose travel may stay inside the bottom tolerance. */
  gentleWheel?: boolean;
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

// Renderer-supplied ordinal geometry and navigation.
interface HistoryScrollOptions {
  /** Loaded window scale. */
  position?: HistoryPosition;
  /** Source spans in virtual row order. */
  spans: readonly (HistorySpan | undefined)[];
  /** Requests an ordinal destination. */
  seek?: (index: number) => Promise<boolean>;
  /** Accepted replacement window target. */
  target?: HistoryTarget | null;
}

// Display density and the last measured layout, tracked separately from ordinal seeks.
interface HistoryScale {
  /** First rank of the measured window. */
  before: number;
  /** Committed rank count of the measured window. */
  within: number;
  /** Number of displayed rows, including expanded headers. */
  rows: number;
  /** Estimated list height per committed rank. */
  pixelsPerRank: number;
}

// Coordinate physical scroll measurements with bounded automatic and intentional paging.
export function useStreamScroll(
  pages: StreamOptions,
  items: readonly unknown[],
  error?: Error,
  history?: HistoryScrollOptions,
) {
  const following = useRef(pages.initialFollowing ?? !pages.after);
  const isFollowing = useCallback(() => following.current, []);
  // Initial placement is fixed for this virtualizer mount, even if follow intent later changes.
  const [placement, setPlacement] = useState(() => ({
    version: 0,
    atTail: following.current && !pages.after,
  }));
  const [viewport, setViewport] = useState<HTMLElement | null>(null);
  const [geometry, setGeometry] = useState({
    scrollTop: 0,
    scrollHeight: 0,
    clientHeight: 0,
    detached: false,
  });
  const [visibleRanks, setVisibleRanks] = useState<HistorySpan>();
  const [historyScale, setHistoryScale] = useState<HistoryScale>();
  const pending = useRef<object | undefined>(undefined);
  const budget = useRef(UNDERFILL_CAP);
  const direction = useRef<Direction>(pages.after ? 'newer' : 'older');
  const feedbackAtTop = useRef(!pages.after);
  const input = useRef<ScrollInput | undefined>(undefined);
  // Preserve actual small wheel travel across frames, but not across changes in layout.
  const wheelNudge = useRef<StreamGeometry>(undefined);
  const seek = useHistorySeek(
    history?.target,
    history?.seek,
    history?.spans ?? NO_SPANS,
    placement.version,
    () => {
      following.current = false;
    },
    () => {
      input.current = undefined;
    },
  );
  const options = useRef({ pages, error, itemCount: items.length, history, seek, historyScale });
  options.current = { pages, error, itemCount: items.length, history, seek, historyScale };
  const scrollByKey = useRef<(next: Direction, page: boolean) => void>(undefined);
  const geometryFrame = useRef(0);
  const retryAction = useRef<(() => void) | undefined>(undefined);
  const scrollerRef = useCallback((node: HTMLElement | Window | null) => {
    setViewport(node instanceof HTMLElement ? node : null);
  }, []);
  const measure = useCallback(() => {
    if (!viewport) return;
    const { history, pages, seek, historyScale } = options.current;
    seek.place(viewport);
    if (history?.position) {
      const { position, spans } = history;
      const next = visibleHistory(viewport, spans);
      setVisibleRanks((old) => (old?.start === next?.start && old?.end === next?.end ? old : next));
      const { before, within } = position;
      const sameWindow =
        historyScale !== undefined &&
        historyScale.before === before &&
        historyScale.within === within;
      const rows = spans.length;
      if (next && within > 0 && (!sameWindow || rows !== historyScale?.rows)) {
        // A row-count change at unchanged ranks is a new display layout (e.g. group disclosure).
        // Across rank windows, record the new layout without importing its page density.
        const resample = !historyScale || sameWindow;
        const list = resample ? historyList(viewport) : null;
        const height = list && list.style.visibility !== 'hidden' ? list.offsetHeight : 0;
        const pixelsPerRank = resample ? height / within : historyScale?.pixelsPerRank;
        if (pixelsPerRank) setHistoryScale({ before, within, rows, pixelsPerRank });
      }
    }
    const { scrollTop, scrollHeight, clientHeight } = viewport;
    // Latest also reflects reading intent when geometry alone looks like the live tail.
    const detached = !following.current;
    setGeometry((old) =>
      old.scrollTop === scrollTop &&
      old.scrollHeight === scrollHeight &&
      old.clientHeight === clientHeight &&
      old.detached === detached
        ? old
        : { scrollTop, scrollHeight, clientHeight, detached },
    );
    if (!pages.covered && !seek.isPlacing()) pages.onViewportChange?.(viewport, following.current);
  }, [viewport]);
  const pauseFollow = useCallback(() => {
    wheelNudge.current = undefined;
    options.current.seek.interrupt();
    if (following.current) {
      following.current = false;
      measure();
    }
  }, [measure]);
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
      jump?: 'top' | 'latest' | 'seek',
    ): Promise<void> => {
      const { pages, seek } = options.current;
      if (
        !action ||
        pages.covered ||
        (!jump && (pending.current || pages.busy || seek.isPlacing()))
      )
        return;
      input.current = undefined;
      if (jump === 'top') pauseFollow();
      if (user) budget.current = UNDERFILL_CAP;
      direction.current = next;
      feedbackAtTop.current = jump ? next === 'newer' : next === 'older';
      retryAction.current = () => void run(action, next, true, jump);
      const ticket = {};
      pending.current = ticket;
      try {
        const moved = await action();
        // Seeks are placed from the accepted ordinal target, not as edge jumps.
        if ((jump === 'top' || jump === 'latest') && moved === true && pending.current === ticket) {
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
    [measure, pauseFollow],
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
      const { pages, error, itemCount, seek } = options.current;
      if (pages.covered) return;
      if (following.current && !pages.after && !seek.isPlacing() && viewport.clientHeight > 0) {
        const { scrollHeight, clientHeight, scrollTop } = viewport;
        const nudge = wheelNudge.current;
        if (
          !nudge ||
          nudge.scrollHeight !== scrollHeight ||
          nudge.clientHeight !== clientHeight ||
          nudge.scrollTop !== scrollTop
        ) {
          wheelNudge.current = undefined;
          const max = scrollHeight - clientHeight;
          if (max - scrollTop > TAIL_PIN_EPSILON_PX) viewport.scrollTop = max;
        }
      }
      measure();
      if (
        pages.busy ||
        error ||
        pending.current ||
        seek.isPlacing() ||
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

  const requiresLatest = useCallback(() => {
    const { pages, error } = options.current;
    // Even an attached cut needs an owner request to supersede a move or clear its failure.
    return pages.after || Boolean(pending.current || error);
  }, []);
  const jump = useCallback(
    (target: 'top' | 'latest') => {
      const { pages, seek } = options.current;
      if (pages.covered) return;
      wheelNudge.current = undefined;
      const action = target === 'top' ? pages.top : requiresLatest() ? pages.latest : undefined;
      if (action) {
        void run(action, target === 'top' ? 'newer' : 'older', true, target);
      } else if (target === 'top' || !requiresLatest()) {
        input.current = undefined;
        seek.interrupt();
        following.current = target === 'latest';
        if (target === 'top' && viewport) viewport.scrollTop = 0;
        measure();
        listChanged();
      }
    },
    [viewport, run, measure, listChanged, requiresLatest],
  );

  useLayoutEffect(() => {
    if (!viewport) return;
    let last = viewport.scrollTop;
    let height = viewport.scrollHeight;
    let clientHeight = viewport.clientHeight;
    let touchOrigin: { x: number; y: number } | undefined;
    let touchY: number | undefined;
    let touchAxis: 'horizontal' | 'vertical' | undefined;
    const nearTop = () => viewport.scrollTop <= SCROLL_THRESHOLD_PX;
    const nearBottom = () =>
      viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight <= SCROLL_THRESHOLD_PX;
    const arm = (direction?: Direction, dragging = false, gentleWheel = false) => {
      height = viewport.scrollHeight;
      clientHeight = viewport.clientHeight;
      // A passive wheel callback can see the new offset before scroll reports it. Keep the
      // last observed offset for gentle ticks, excluding any clamp to a smaller viewport range.
      const top = viewport.scrollTop;
      last = gentleWheel ? Math.max(top, Math.min(last, height - clientHeight)) : top;
      input.current = {
        direction,
        gentleWheel,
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
        !options.current.pages.covered &&
        next &&
        gesture &&
        gesture.until >= performance.now() &&
        (!gesture.direction || gesture.direction === next);
      const bottom = Math.max(0, viewport.scrollHeight - viewport.clientHeight - top);
      const prevBottom = Math.max(0, height - clientHeight - last);
      const clampedLast = Math.min(
        last,
        Math.max(0, viewport.scrollHeight - viewport.clientHeight),
      );
      const movedUp = top < clampedLast;
      // An upward clamp is not travel into history. Compare against the previous offset clamped
      // to the new scrollable range so virtual row shrinkage during an upward fling still counts.
      if (userScroll && next === 'older' && movedUp) {
        const nudge = wheelNudge.current;
        const priorTravel =
          nudge?.scrollTop === last ? nudge.scrollHeight - nudge.clientHeight - last : 0;
        if (
          !gesture.gentleWheel ||
          !following.current ||
          priorTravel + (last - top) > SCROLL_THRESHOLD_PX
        ) {
          pauseFollow();
        } else if (
          bottom <= SCROLL_THRESHOLD_PX &&
          prevBottom <= priorTravel + TAIL_PIN_EPSILON_PX &&
          height === viewport.scrollHeight &&
          clientHeight === viewport.clientHeight
        ) {
          // Hold a nudge only if layout has not opened a gap that needs a pin.
          wheelNudge.current = { scrollTop: top, scrollHeight: height, clientHeight };
        }
      }
      // Compare with geometry sampled at input time, including any silent growth before the gesture.
      if (
        userScroll &&
        next === 'newer' &&
        !options.current.pages.after &&
        !options.current.seek.isPlacing() &&
        approachesTail(bottom, prevBottom)
      )
        following.current = true;
      // Ignore layout jumps, but allow small estimate corrections during virtual scrolling
      // and genuine user travel reaching an edge even when virtualized rows remeasure mid-fling.
      const layoutSafe = Math.abs(height - viewport.scrollHeight) <= SCROLL_THRESHOLD_PX;
      const genuineEdgeTravel =
        (next === 'older' && nearTop() && movedUp) ||
        (next === 'newer' && nearBottom() && bottom < prevBottom);
      if (userScroll && (layoutSafe || genuineEdgeTravel)) {
        arm(gesture.direction, gesture.until === Infinity, gesture.gentleWheel);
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
      if (
        options.current.pages.covered ||
        event.defaultPrevented ||
        event.ctrlKey ||
        innerCanScroll(event.target, viewport, next)
      ) {
        input.current = undefined;
        return;
      }
      // Pixel wheel ticks can be smaller than the bottom tolerance; line/page gestures are deliberate.
      const gentleWheel =
        next === 'older' &&
        event.deltaMode === WheelEvent.DOM_DELTA_PIXEL &&
        -event.deltaY <= SCROLL_THRESHOLD_PX &&
        !(nearTop() && options.current.pages.before);
      arm(next, false, gentleWheel);
      if (!gentleWheel) noteDirectInput(next);
      if (next === 'older' ? nearTop() : nearBottom()) continueAt(next, true);
    };
    const touchStart = (event: TouchEvent) => {
      const touch = event.touches.length === 1 ? event.touches[0] : undefined;
      touchOrigin = touch ? { x: touch.clientX ?? 0, y: touch.clientY } : undefined;
      touchY = touch?.clientY;
      touchAxis = undefined;
      input.current = undefined;
    };
    const touchMove = (event: TouchEvent) => {
      const touch = event.touches.length === 1 ? event.touches[0] : undefined;
      const previousY = touchY;
      touchY = touch?.clientY;
      if (!touch || event.defaultPrevented || options.current.pages.covered) {
        touchOrigin = undefined;
        touchAxis = undefined;
        input.current = undefined;
        return;
      }
      const x = touch.clientX ?? 0;
      const y = touch.clientY;
      if (!touchOrigin) touchOrigin = { x, y };
      const totalDx = Math.abs(x - touchOrigin.x);
      const totalDy = Math.abs(y - touchOrigin.y);
      if (touchAxis === undefined) {
        if (totalDx > totalDy && totalDx >= TOUCH_AXIS_LOCK_PX) touchAxis = 'horizontal';
        else if (totalDy > totalDx && totalDy >= TOUCH_AXIS_LOCK_PX) touchAxis = 'vertical';
      }
      // Horizontal panning (e.g. wide code blocks or tables) must not arm or trigger edge paging.
      if (touchAxis === 'horizontal' || totalDx >= totalDy) {
        input.current = undefined;
        return;
      }
      if (previousY !== undefined && y !== previousY) {
        const next = y > previousY ? 'older' : 'newer';
        if (innerCanScroll(event.target, viewport, next)) {
          input.current = undefined;
        } else {
          arm(next);
          if ((next === 'older' ? nearTop() : nearBottom()) && totalDy >= TOUCH_AXIS_LOCK_PX) {
            if (next === 'older' && options.current.pages.before) pauseFollow();
            continueAt(next, true);
          }
        }
      }
    };
    const touchCancel = () => {
      input.current = undefined;
      touchOrigin = undefined;
      touchY = undefined;
      touchAxis = undefined;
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
      const { pages, seek } = options.current;
      if (next === 'older' && (viewport.scrollTop > 0 || pages.before)) {
        pauseFollow();
      } else if (
        next === 'newer' &&
        !pages.after &&
        !seek.isPlacing() &&
        !following.current &&
        viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop <= TAIL_PIN_EPSILON_PX
      ) {
        // A reader can already be at the exact bottom after a clamp, with no possible downward scroll event.
        following.current = true;
        measure();
      }
    };
    scrollByKey.current = (next, page) => {
      const { pages, seek } = options.current;
      if (pages.covered || !viewport.clientHeight) return;
      noteDirectInput(next);
      if (seek.isPlacing()) return;
      const top = viewport.scrollTop;
      const max = Math.max(0, viewport.scrollHeight - viewport.clientHeight);
      const distance = page ? viewport.clientHeight : ARROW_SCROLL_PX;
      const older = next === 'older';
      const destination = Math.max(0, Math.min(max, top + (older ? -distance : distance)));
      // The focused rail has no native scroll action; use the same physical paging checks.
      if (older ? destination < top : destination > top) {
        arm(next);
        viewport.scrollTop = destination;
        if (viewport.scrollTop !== top) {
          scroll();
          return;
        }
      }
      if (older ? nearTop() : nearBottom()) continueAt(next, true);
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
      if (pages.covered || !next || innerCanScroll(target, viewport, next)) return;
      // End targets the live tail, which can move as the virtualizer measures the last rows.
      if (event.key === 'End' && !pages.after && (!following.current || requiresLatest())) {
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
      const { pages, seek } = options.current;
      if (!pages.covered && !seek.isPlacing()) pages.onResize?.(viewport, following.current);
      listChanged();
    });
    resize.observe(viewport);
    // The virtualizer can reveal its initial rows without emitting a new range.
    const list = options.current.history && historyList(viewport);
    const reveal = list && new MutationObserver(listChanged);
    if (reveal && list) reveal.observe(list, { attributes: true, attributeFilter: ['style'] });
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
      wheelNudge.current = undefined;
      scrollByKey.current = undefined;
      resize.disconnect();
      reveal?.disconnect();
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
  }, [viewport, measure, listChanged, continueAt, jump, requiresLatest, pauseFollow]);

  const { before, after, busy, covered } = pages;
  const position = history?.position;
  const spans = history?.spans;
  useLayoutEffect(() => {
    // Re-measure after any stream update so floating controls track growth even without adjacent pages.
    void items;
    void before;
    void after;
    void busy;
    void error;
    void covered;
    void position;
    void spans;
    listChanged();
  }, [items, before, after, busy, covered, error, position, spans, listChanged]);
  const jumpTop = () => jump('top');
  const jumpLatest = () => jump('latest');
  const total = position ? position.before + position.within + position.after : 0;
  const max = Math.max(0, geometry.scrollHeight - geometry.clientHeight);
  // Without unloaded rows, pixel navigation covers a tall entry or uncommitted content.
  const local = !before && !after && (total <= 1 || !history?.spans.some(Boolean));
  const scale = local ? max : total;
  const start = local ? geometry.scrollTop : (visibleRanks?.start ?? position?.before ?? 0);
  const end = visibleRanks?.end ?? (position ? position.before + position.within : 0);
  // Display size estimates physical coverage, but rail progress and seeks use ordinal geometry.
  const estimatedHeight = local
    ? geometry.scrollHeight
    : total * (historyScale?.pixelsPerRank ?? STREAM_DEFAULT_ITEM_HEIGHT);
  const share = unit(geometry.clientHeight / Math.max(1, estimatedHeight));
  const range = local ? max : Math.max(0, total - (end - start));
  const progress =
    !after && max > 0 && geometry.scrollTop >= max - 1 ? 1 : unit(start / Math.max(1e-6, range));
  const scrollbar =
    !covered && position && history && (before || after || max > 1)
      ? {
          progress,
          share,
          scale,
          range,
          scrollBy: (next: Direction, page: boolean) => scrollByKey.current?.(next, page),
          move: (destination: number) => {
            if (destination <= 0) return jumpTop();
            if (destination >= scale) return jumpLatest();
            if (local && viewport) {
              input.current = undefined;
              pauseFollow();
              viewport.scrollTop = destination;
              measure();
            } else if (history.seek) {
              const action = () => options.current.seek.seek?.(destination);
              void run(action, destination < start ? 'newer' : 'older', true, 'seek');
            }
          },
          jumpTop,
          jumpLatest,
        }
      : undefined;
  const edges = streamEdges(geometry, before, after);
  return {
    ...edges,
    showLatest: edges.showLatest || geometry.detached || Boolean(pages.latest && requiresLatest()),
    scrollbar,
    // Adjacent reads keep the same mount; accepted replacements get a distinct virtual list.
    virtualKey: `${placement.version}:${seek.landing?.version ?? ''}`,
    seekIndex: seek.landing && (seek.landing.row?.index ?? 0),
    feedbackAtTop: feedbackAtTop.current,
    scrollerRef,
    measure,
    listChanged,
    restoreOffset,
    placement,
    isFollowing,
    jumpTop,
    jumpLatest,
    retry: () => retryAction.current?.(),
  };
}
