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
// Virtuoso marks unmeasured placeholder rows with zero known size.
const UNMEASURED_ITEM = '[data-known-size="0"]';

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
  /** Return true only when the older page was applied. */
  older?: () => Promise<boolean | undefined>;
  /** Return true only when the newer page was applied. */
  newer?: () => Promise<boolean | undefined>;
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

// The snapshot contains the entire scrollbar geometry as measured in one pass.
interface ScrollbarModel {
  /** Fraction of estimated history covered by the viewport. */
  share: number;
  /** Thumb progress from oldest to latest. */
  progress: number;
  /** Absolute seek scale, in ranks or local pixels. */
  scale: number;
  /** Maximum thumb start after accounting for its visible span. */
  range: number;
  /** First visible rank, or the physical offset for a local rail. */
  start: number;
  /** A tall entry or uncommitted content uses pixels instead of ranks. */
  local: boolean;
  /** Committed ranks actually visible in the viewport. */
  ranks?: HistorySpan;
}

// The isolated rail subscribes to snapshots and resolves input against current geometry.
export interface ScrollbarController {
  /** Observe changes to the scrollbar model. */
  subscribeModel: (listener: () => void) => () => void;
  /** Published immutable snapshot; undefined while the rail is hidden. */
  getModelSnapshot: () => ScrollbarModel | undefined;
  /** Sample any pending geometry at input time. */
  readModel: () => ScrollbarModel | undefined;
  /** Jump to a destination on the current scale. */
  move: (destination: number) => void;
  /** Scroll physically for an arrow or page key. */
  scrollBy: (next: Direction, page: boolean) => void;
  /** Go to the start of the stream. */
  jumpTop: () => void;
  /** Resume at the live tail. */
  jumpLatest: () => void;
}

// Coordinate physical scroll measurements with bounded automatic and intentional paging.
export function useStreamScroll(
  pages: StreamOptions,
  items: readonly unknown[],
  error?: Error,
  history?: HistoryScrollOptions,
  placementResetGen = 0,
) {
  const following = useRef(pages.initialFollowing ?? !pages.after);
  const isFollowing = useCallback(() => following.current, []);
  // Initial placement is fixed for this virtualizer mount, even if follow intent later changes.
  const [localPlacement, setPlacement] = useState(() => ({
    resetGen: placementResetGen,
    version: 0,
    atTail: following.current && !pages.after,
  }));
  const placement =
    localPlacement.resetGen === placementResetGen
      ? localPlacement
      : { resetGen: placementResetGen, version: 0, atTail: true };
  const edgeKey = `${placementResetGen}:${placement.version}`;
  const reset = useRef(placementResetGen);
  const viewportRef = useRef<HTMLElement | null>(null);
  const disconnectRef = useRef<() => void>(undefined);
  const pendingOffset = useRef<number>(undefined);
  const modelRef = useRef<ScrollbarModel>(undefined);
  const modelListeners = useRef(new Set<() => void>());
  const historyScale = useRef<HistoryScale>(undefined);
  const initialEdges = {
    showTop: false,
    showLatest: pages.after,
    hasScrollbar: false,
  };
  const edgesRef = useRef(initialEdges);
  const [edges, setEdges] = useState(initialEdges);
  const pending = useRef<object | undefined>(undefined);
  const retryAction = useRef<(() => void) | undefined>(undefined);
  const budget = useRef(UNDERFILL_CAP);
  const retryDiscard = useRef(true);
  const direction = useRef<Direction>(pages.after ? 'newer' : 'older');
  const feedbackAtTop = useRef(!pages.after);
  const input = useRef<ScrollInput | undefined>(undefined);
  // Preserve actual small wheel travel across frames, but not across changes in layout.
  const wheelNudge = useRef<StreamGeometry>(undefined);
  if (reset.current !== placementResetGen) {
    // Invalidate the old mount's physical offset and in-flight input before replacement.
    reset.current = placementResetGen;
    pendingOffset.current = undefined;
    pending.current = undefined;
    retryAction.current = undefined;
    input.current = undefined;
    wheelNudge.current = undefined;
    following.current = true;
    budget.current = UNDERFILL_CAP;
    retryDiscard.current = true;
    direction.current = 'older';
    historyScale.current = undefined;
  }
  const seek = useHistorySeek(
    history?.target,
    history?.seek,
    history?.spans ?? NO_SPANS,
    edgeKey,
    () => {
      following.current = false;
    },
    () => {
      input.current = undefined;
    },
  );
  const options = useRef({ pages, error, itemCount: items.length, history, seek });
  options.current = { pages, error, itemCount: items.length, history, seek };
  const scrollByKey = useRef<(next: Direction, page: boolean) => void>(undefined);
  const geometryFrame = useRef(0);
  const maintainLayout = useRef(false);
  const readingDirty = useRef(false);

  const getModelSnapshot = useCallback(() => modelRef.current, []);
  const subscribeModel = useCallback((listener: () => void) => {
    modelListeners.current.add(listener);
    return () => {
      modelListeners.current.delete(listener);
    };
  }, []);
  const requiresLatest = useCallback(() => {
    const { pages, error } = options.current;
    // Even an attached cut needs an owner request to supersede a move or clear its failure.
    return pages.after || Boolean(pending.current || error);
  }, []);
  const syncEdges = useCallback((geometry: StreamGeometry) => {
    const { pages } = options.current;
    const { showTop, showLatest } = streamEdges(geometry, pages.before, pages.after);
    const old = edgesRef.current;
    const next = {
      showTop,
      showLatest,
      hasScrollbar: modelRef.current !== undefined,
    };
    if (
      old.showTop !== next.showTop ||
      old.showLatest !== next.showLatest ||
      old.hasScrollbar !== next.hasScrollbar
    ) {
      edgesRef.current = next;
      setEdges(next);
    }
  }, []);
  const sampleModel = useCallback(
    (viewport: HTMLElement) => {
      const { history, pages } = options.current;
      const { before, after, covered } = pages;
      const { scrollTop, scrollHeight, clientHeight } = viewport;
      const max = Math.max(0, scrollHeight - clientHeight);
      const position = history?.position;
      let next: ScrollbarModel | undefined;
      if (!covered && position) {
        const { spans } = history;
        const ranks = visibleHistory(viewport, spans);
        const scaleSample = historyScale.current;
        const sameWindow =
          scaleSample !== undefined &&
          scaleSample.before === position.before &&
          scaleSample.within === position.within;
        const rows = spans.length;
        if (ranks && position.within > 0 && (!sameWindow || rows !== scaleSample?.rows)) {
          // Re-sample layout changes at unchanged ranks, not density changes across adjacent pages.
          const resample = !scaleSample || sameWindow;
          const list = resample ? historyList(viewport) : null;
          const height = list && list.style.visibility !== 'hidden' ? list.offsetHeight : 0;
          const pixelsPerRank = resample ? height / position.within : scaleSample?.pixelsPerRank;
          if (pixelsPerRank)
            historyScale.current = {
              before: position.before,
              within: position.within,
              rows,
              pixelsPerRank,
            };
        }
        const total = position.before + position.within + position.after;
        const local = !before && !after && (total <= 1 || !spans.some(Boolean));
        const start = local ? scrollTop : (ranks?.start ?? position.before);
        const end = ranks?.end ?? position.before + position.within;
        const range = local ? max : Math.max(0, total - (end - start));
        const estimatedHeight = local
          ? scrollHeight
          : total * (historyScale.current?.pixelsPerRank ?? STREAM_DEFAULT_ITEM_HEIGHT);
        if (before || after || max > 1) {
          next = {
            share: unit(clientHeight / Math.max(1, estimatedHeight)),
            progress:
              !after && max > 0 && scrollTop >= max - 1 ? 1 : unit(start / Math.max(1e-6, range)),
            scale: local ? max : total,
            range,
            start,
            local,
            ranks,
          };
        }
      }
      const old = modelRef.current;
      if (
        old?.share !== next?.share ||
        old?.progress !== next?.progress ||
        old?.scale !== next?.scale ||
        old?.range !== next?.range ||
        old?.start !== next?.start ||
        old?.local !== next?.local ||
        old?.ranks?.start !== next?.ranks?.start ||
        old?.ranks?.end !== next?.ranks?.end
      ) {
        modelRef.current = next;
        for (const listener of modelListeners.current) listener();
      }
      syncEdges({ scrollTop, scrollHeight, clientHeight });
    },
    [syncEdges],
  );
  const readModel = useCallback(() => {
    const viewport = viewportRef.current;
    if (viewport) sampleModel(viewport);
    return modelRef.current;
  }, [sampleModel]);
  const flushReading = useCallback(() => {
    const viewport = viewportRef.current;
    const { pages, seek } = options.current;
    if (!viewport || !readingDirty.current || pages.covered || seek.isPlacing()) return;
    readingDirty.current = false;
    pages.onViewportChange?.(viewport, following.current);
  }, []);
  const measure = useCallback(() => {
    const viewport = viewportRef.current;
    if (!viewport) return;
    const { pages, error, itemCount, seek } = options.current;
    seek.place(viewport);
    const list = historyList(viewport);
    const settled =
      viewport.clientHeight > 0 &&
      (!list ||
        (list.style.visibility !== 'hidden' && (itemCount === 0 || list.children.length > 0))) &&
      !viewport.querySelector(UNMEASURED_ITEM);
    // Once a settled single-page stream fits without overflow, nothing remains to scroll away from.
    if (
      !following.current &&
      !pages.covered &&
      !pages.before &&
      !pages.after &&
      !pending.current &&
      !error &&
      !seek.isPlacing() &&
      settled &&
      viewport.scrollHeight - viewport.clientHeight <= SCROLL_THRESHOLD_PX
    ) {
      following.current = true;
      readingDirty.current = true;
    }
    sampleModel(viewport);
    flushReading();
  }, [sampleModel, flushReading]);
  const schedule = useCallback(
    (layout = false) => {
      // Native scroll and virtualizer notifications share one measurement per frame.
      readingDirty.current = true;
      maintainLayout.current ||= layout;
      if (!viewportRef.current || geometryFrame.current) return;
      geometryFrame.current = requestAnimationFrame(() => {
        geometryFrame.current = 0;
        const layout = maintainLayout.current;
        maintainLayout.current = false;
        const viewport = viewportRef.current;
        if (!viewport) return;
        const { pages, error, itemCount, seek } = options.current;
        if (
          layout &&
          !pages.covered &&
          following.current &&
          !pages.after &&
          !seek.isPlacing() &&
          viewport.clientHeight > 0
        ) {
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
          !layout ||
          pages.covered ||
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
        continueAtRef.current(direction.current, false);
      });
    },
    [measure],
  );
  const listChanged = useCallback(() => schedule(true), [schedule]);
  const viewportChanged = useCallback(() => schedule(), [schedule]);
  const followChanged = useCallback(() => {
    const viewport = viewportRef.current;
    if (viewport) syncEdges(viewport);
    schedule();
    // Reconciliation can run before the next frame and must see the new follow intent.
    flushReading();
  }, [schedule, syncEdges, flushReading]);
  const pauseFollow = useCallback(() => {
    wheelNudge.current = undefined;
    options.current.seek.interrupt();
    if (following.current) {
      following.current = false;
      followChanged();
    }
  }, [followChanged]);
  const restoreOffset = useCallback(
    (offset: number | undefined) => {
      const viewport = viewportRef.current;
      if (!viewport) {
        pendingOffset.current = offset;
        return;
      }
      if (offset === undefined) return;
      viewport.scrollTop = offset;
      schedule();
    },
    [schedule],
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
      if (user) {
        budget.current = UNDERFILL_CAP;
        retryDiscard.current = true;
      }
      direction.current = next;
      feedbackAtTop.current = jump ? next === 'newer' : next === 'older';
      retryAction.current = () => void run(action, next, true, jump);
      const ticket = {};
      pending.current = ticket;
      let replaced = false;
      try {
        const moved = await action();
        if (!user && pending.current === ticket) {
          // A refresh may fence an adjacent read without changing layout. Retry once
          // per accepted page, but never spin on a continuously superseded window.
          if (moved === true) budget.current -= 1;
          else if (!retryDiscard.current) budget.current = 0;
          retryDiscard.current = moved === true;
        }
        if (jump && moved === true && pending.current === ticket) {
          replaced = true;
          // Seeks are placed from the accepted ordinal target, not as edge jumps.
          if (jump === 'top' || jump === 'latest') {
            following.current = jump === 'latest';
            setPlacement((old) => ({
              resetGen: reset.current,
              version: old.version + 1,
              atTail: jump === 'latest',
            }));
          }
        }
      } finally {
        if (pending.current === ticket) {
          pending.current = undefined;
          // A successful window jump reports from the replacement viewport, not the old rows.
          if (!replaced) schedule(true);
        }
      }
    },
    [schedule, pauseFollow],
  );
  const continueAt = useCallback(
    (next: Direction, user: boolean) => {
      const { pages } = options.current;
      if (next === 'older' && pages.before) void run(pages.older, next, user);
      if (next === 'newer' && pages.after) void run(pages.newer, next, user);
    },
    [run],
  );

  const continueAtRef = useRef(continueAt);
  continueAtRef.current = continueAt;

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
        const changed = following.current !== (target === 'latest');
        following.current = target === 'latest';
        const viewport = viewportRef.current;
        if (viewport && target === 'top') viewport.scrollTop = 0;
        if (changed) followChanged();
        listChanged();
      }
    },
    [run, followChanged, listChanged, requiresLatest],
  );

  const attach = useCallback(
    (viewport: HTMLElement) => {
      let last = viewport.scrollTop;
      let height = viewport.scrollHeight;
      let clientHeight = viewport.clientHeight;
      let touchOrigin: { x: number; y: number } | undefined;
      let touchY: number | undefined;
      let touchAxis: 'horizontal' | 'vertical' | undefined;
      const nearTop = () => viewport.scrollTop <= SCROLL_THRESHOLD_PX;
      const nearBottom = () =>
        viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight <= SCROLL_THRESHOLD_PX;
      // Only an older page or real overflow above the tolerance lets upward input leave the tail.
      const canLeaveTail = () =>
        options.current.pages.before ||
        viewport.scrollHeight - viewport.clientHeight > SCROLL_THRESHOLD_PX;
      // Resume tail follow on intentional downward arrival and pin any residual sub-threshold gap.
      const resumeTail = () => {
        const { pages, seek } = options.current;
        if (pages.after || seek.isPlacing() || following.current) return;
        following.current = true;
        followChanged();
        if (
          viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop >
          TAIL_PIN_EPSILON_PX
        )
          listChanged();
      };
      const arm = (direction?: Direction, dragging = false, gentleWheel = false) => {
        height = viewport.scrollHeight;
        clientHeight = viewport.clientHeight;
        // Passive wheel and touch callbacks can see the new offset before scroll reports it.
        // Preserve the pre-movement offset in either direction, clamped to the current range.
        const top = viewport.scrollTop;
        const clampedLast = Math.min(last, Math.max(0, height - clientHeight));
        last =
          direction === 'older'
            ? Math.max(top, clampedLast)
            : direction === 'newer'
              ? Math.min(top, clampedLast)
              : top;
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
        const { scrollTop: top, scrollHeight, clientHeight: viewportHeight } = viewport;
        const next = top < last ? 'older' : top > last ? 'newer' : undefined;
        const gesture = input.current;
        const userScroll =
          !options.current.pages.covered &&
          next &&
          gesture &&
          gesture.until >= performance.now() &&
          (!gesture.direction || gesture.direction === next);
        const max = scrollHeight - viewportHeight;
        const bottom = Math.max(0, max - top);
        const prevBottom = Math.max(0, height - clientHeight - last);
        const clampedLast = Math.min(last, Math.max(0, max));
        const movedUp = top < clampedLast;
        // An upward clamp is not travel into history. Compare against the previous offset clamped
        // to the new scrollable range so virtual row shrinkage during an upward fling still counts.
        if (userScroll && next === 'older' && movedUp && canLeaveTail()) {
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
            height === scrollHeight &&
            clientHeight === viewportHeight
          ) {
            // Hold a nudge only if layout has not opened a gap that needs a pin.
            wheelNudge.current = { scrollTop: top, scrollHeight: height, clientHeight };
          }
        }
        // Explicit downward travel landing inside the bottom tolerance resumes follow even through concurrent
        // growth; undirected drags still require approaching the bottom so scroll-anchoring cannot resume follow.
        const reachedTail =
          gesture?.direction === 'newer'
            ? bottom <= SCROLL_THRESHOLD_PX
            : approachesTail(bottom, prevBottom);
        if (userScroll && next === 'newer' && reachedTail) resumeTail();
        // Ignore pure layout clamps and scroll-anchoring shifts, but renew user gestures through
        // virtual row remeasurements whenever directional travel continues.
        const layoutSafe = Math.abs(height - scrollHeight) <= SCROLL_THRESHOLD_PX;
        const nearEdge =
          next === 'older' ? top <= SCROLL_THRESHOLD_PX : bottom <= SCROLL_THRESHOLD_PX;
        const genuineTravel = next === 'older' ? movedUp : bottom < prevBottom;
        if (userScroll && (layoutSafe || genuineTravel)) {
          arm(gesture.direction, gesture.until === Infinity, gesture.gentleWheel);
          if (nearEdge) continueAt(next, true);
        }
        last = top;
        height = scrollHeight;
        clientHeight = viewportHeight;
        syncEdges({ scrollTop: top, scrollHeight: height, clientHeight });
        // A late virtualizer scroll can invalidate the last correction with no size notification.
        schedule(following.current && !options.current.pages.after && bottom > TAIL_PIN_EPSILON_PX);
      };
      const wheel = (event: WheelEvent) => {
        if (!event.deltaY) return;
        const next = event.deltaY < 0 ? 'older' : 'newer';
        if (
          options.current.pages.covered ||
          event.defaultPrevented ||
          event.ctrlKey ||
          innerCanScroll(event.target, viewport, next) ||
          (next === 'older' && !canLeaveTail())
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
              else if (next === 'newer') resumeTail();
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
        if (event.button !== 0 || event.target !== viewport) return;
        const rect = viewport.getBoundingClientRect();
        const innerLeft = rect.left + viewport.clientLeft;
        const innerRight = innerLeft + viewport.clientWidth;
        // Clicking empty space inside the content box is not a native scrollbar drag.
        if (rect.width > 0 && event.clientX >= innerLeft && event.clientX < innerRight) return;
        arm(undefined, true);
      };
      const mouseUp = () => {
        // The final drag scroll can be delivered after mouseup.
        if (input.current?.until === Infinity)
          input.current = { direction: undefined, until: performance.now() + SCROLL_INPUT_MS };
      };
      const noteDirectInput = (next: Direction) => {
        if (
          next === 'older' &&
          (viewport.scrollTop > 0 || last > 0 || options.current.pages.before) &&
          canLeaveTail()
        ) {
          pauseFollow();
        } else if (next === 'newer' && nearBottom()) {
          resumeTail();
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
        } else if (next === 'newer' || canLeaveTail()) arm(next);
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
      readingDirty.current = true;
      measure();
      return () => {
        flushReading();
        cancelAnimationFrame(geometryFrame.current);
        geometryFrame.current = 0;
        maintainLayout.current = false;
        readingDirty.current = false;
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
    },
    [
      measure,
      flushReading,
      followChanged,
      schedule,
      syncEdges,
      listChanged,
      continueAt,
      jump,
      requiresLatest,
      pauseFollow,
    ],
  );
  const scrollerRef = useCallback(
    (node: HTMLElement | Window | null) => {
      const viewport = node instanceof HTMLElement ? node : null;
      if (viewportRef.current === viewport) return;
      disconnectRef.current?.();
      viewportRef.current = viewport;
      if (viewport) {
        if (pendingOffset.current !== undefined) viewport.scrollTop = pendingOffset.current;
        pendingOffset.current = undefined;
        disconnectRef.current = attach(viewport);
        listChanged();
      } else {
        disconnectRef.current = undefined;
      }
    },
    [attach, listChanged],
  );

  // Flush while the viewport is still mounted; Virtuoso clears its scroller in a passive cleanup.
  useLayoutEffect(() => () => scrollerRef(null), [scrollerRef]);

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
  const jumpTop = useCallback(() => jump('top'), [jump]);
  const jumpLatest = useCallback(() => jump('latest'), [jump]);
  const move = useCallback(
    (destination: number) => {
      const model = modelRef.current;
      if (!model) return;
      if (destination <= 0) return jumpTop();
      if (
        destination >= model.scale ||
        (model.local &&
          !options.current.pages.after &&
          model.scale - destination <= SCROLL_THRESHOLD_PX)
      )
        return jumpLatest();
      const viewport = viewportRef.current;
      if (model.local && viewport) {
        input.current = undefined;
        pauseFollow();
        viewport.scrollTop = destination;
        schedule();
      } else if (options.current.history?.seek) {
        const action = () => options.current.seek.seek?.(destination);
        void run(action, destination < model.start ? 'newer' : 'older', true, 'seek');
      }
    },
    [jumpTop, jumpLatest, pauseFollow, run, schedule],
  );
  const scrollBy = useCallback(
    (next: Direction, page: boolean) => scrollByKey.current?.(next, page),
    [],
  );
  return {
    ...edges,
    subscribeModel,
    getModelSnapshot,
    readModel,
    move,
    scrollBy,
    // Adjacent reads keep the same mount; accepted replacements get a distinct virtual list.
    virtualKey: `${edgeKey}:${seek.landing?.version ?? ''}`,
    seekIndex: seek.landing && (seek.landing.row?.index ?? 0),
    feedbackAtTop: feedbackAtTop.current,
    scrollerRef,
    flushReading,
    listChanged,
    viewportChanged,
    restoreOffset,
    placement,
    isFollowing,
    jumpTop,
    jumpLatest,
    retry: () => retryAction.current?.(),
  };
}
