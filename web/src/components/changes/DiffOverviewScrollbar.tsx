import {
  type KeyboardEvent,
  memo,
  type PointerEvent,
  type RefCallback,
  type RefObject,
  useCallback,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import type { CodeDiffHandle } from '../codeeditor/CodeDiffSurface';
import {
  computeRevealScrollTop,
  computeRulerMarks,
  computeRulerThumb,
  type DiffOverviewMarker,
  formatDiffChunkLabel,
  selectNextChunkIndex,
} from './diffOverview';

/** Accessible name of the interactive diff overview scrollbar. */
const OVERVIEW_SCROLLBAR_LABEL = 'Diff overview scrollbar';

/** Pixel hit tolerance around thin change markers when clicking or hovering the overview rail. */
const MARKER_HIT_SLOP_PX = 3;

/** Pointer travel threshold distinguishing a thumb drag from a tap on a marker behind the thumb. */
const THUMB_DRAG_THRESHOLD_PX = 3;

/** Keyboard line-scroll step in pixels when pressing ArrowUp/ArrowDown on the scrollbar. */
const KEYBOARD_LINE_STEP_PX = 60;

/** Keyboard page-scroll fraction of the visible viewport height. */
const KEYBOARD_PAGE_RATIO = 0.85;

/** Minimum vertical clearance from viewport edges for the marker hover tooltip. */
const TOOLTIP_EDGE_PADDING_PX = 16;

/** Live measurement snapshot consumed by the diff overview scrollbar without re-rendering DiffView. */
export interface DiffOverviewSnapshot {
  /** Ordered change markers across all rendered text diff sections. */
  markers: readonly DiffOverviewMarker[];
  /** Vertical offsets in CSS pixels where subsequent diff sections start. */
  sectionBreaks: readonly number[];
  /** Content height at marker measurement, unaffected by virtualized scrolling. */
  markerScrollHeight: number;
  /** Live content height used for the viewport thumb. */
  scrollHeight: number;
  /** Visible scrollport height in CSS pixels. */
  clientHeight: number;
  /** Current scrollTop in CSS pixels. */
  scrollTop: number;
}

/** External store interface subscribing DiffOverviewScrollbar to live scroll and chunk measurements. */
export interface DiffOverviewStore {
  /** Registers a listener invoked whenever markers or scroll metrics change. */
  subscribe: (listener: () => void) => () => void;
  /** Returns the latest immutable overview snapshot. */
  getSnapshot: () => DiffOverviewSnapshot;
}

/** Descriptor for one rendered section participating in cross-section diff navigation. */
export interface DiffSectionEntry {
  /** Stable React key of the displayed section. */
  key: string;
  /** Optional display heading prefixed onto tooltips when multiple sections render together. */
  title?: string;
}

/** Pointer gesture state held while pressing or scrubbing the viewport thumb. */
interface ThumbDragState {
  /** Captured pointer identifier. */
  pointerId: number;
  /** Pointer Y coordinate at initial press used for tap-vs-drag detection. */
  initialY: number;
  /** Pointer offset inside the thumb top edge at drag start. */
  grabOffsetY: number;
  /** Available vertical travel distance of the thumb in CSS pixels. */
  travelPx: number;
  /** Whether pointer movement crossed the drag threshold. */
  moved: boolean;
  /** Underlying marker hit at initial press, activated on release if the gesture stayed a tap. */
  hitMarker: DiffOverviewMarker | null;
}

/** Hovered marker preview tooltip metadata and vertical anchor. */
interface HoveredMarkerTip {
  /** Identifier of the hovered marker so it stays visually emphasized even under the thumb. */
  markerId: string;
  /** Formatted change description shown beside the rail. */
  label: string;
  /** Vertical center position inside the diff viewport in CSS pixels. */
  topPx: number;
}

/** Empty initial overview snapshot used before the first measurement runs. */
const EMPTY_SNAPSHOT: DiffOverviewSnapshot = {
  markers: [],
  sectionBreaks: [],
  markerScrollHeight: 0,
  scrollHeight: 0,
  clientHeight: 0,
  scrollTop: 0,
};

/** Computes the scroll-invariant offset of a descendant element inside a scroll container. */
function getOffsetTopWithinScroller(el: HTMLElement, scroller: HTMLElement): number {
  const scrollerRect = scroller.getBoundingClientRect();
  const elRect = el.getBoundingClientRect();
  if (scrollerRect.height === 0 && elRect.height === 0) return el.offsetTop;
  return elRect.top - scrollerRect.top + scroller.scrollTop;
}

/** Measures the sticky header height of a diff section when multiple sections render with titles. */
function getStickySectionHeaderHeight(sectionEl?: HTMLElement): number {
  const heading = sectionEl?.querySelector<HTMLElement>('.sf-diff-section-title');
  return heading ? heading.offsetHeight : 0;
}

/** Coordinates chunk measurement, viewport-relative stepping, and overview scrollbar state for DiffView. */
export function useDiffOverview({
  sections,
  sectionHandlesRef,
  sectionElementsRef,
  enabled,
}: {
  /** Ordered text sections currently rendered inside the diff scroll container. */
  sections: readonly DiffSectionEntry[];
  /** Live imperative handles registered by mounted CodeDiffSurface sections. */
  sectionHandlesRef: RefObject<Map<string, CodeDiffHandle>>;
  /** Live DOM elements registered by rendered diff section wrappers. */
  sectionElementsRef: RefObject<Map<string, HTMLElement>>;
  /** Whether text diff sections are mounted and active. */
  enabled: boolean;
}) {
  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const [scrollerEl, setScrollerEl] = useState<HTMLDivElement | null>(null);
  const setScrollerRef: RefCallback<HTMLDivElement> = useCallback((node) => {
    scrollerRef.current = node;
    setScrollerEl(node);
  }, []);

  const sectionsRef = useRef(sections);
  sectionsRef.current = sections;
  const enabledRef = useRef(enabled);
  enabledRef.current = enabled;
  const activeSectionKeyRef = useRef<string | null>(null);
  const seededInitialRef = useRef(false);
  const frameRef = useRef<number | null>(null);
  const revealFrameRef = useRef<number | null>(null);
  const revealSecondFrameRef = useRef<number | null>(null);
  const programmaticScrollRef = useRef(false);

  const snapshotRef = useRef<DiffOverviewSnapshot>(EMPTY_SNAPSHOT);
  const listenersRef = useRef(new Set<() => void>());
  const [hasChanges, setHasChanges] = useState(false);
  const [hasRuler, setHasRuler] = useState(false);

  const cancelPendingRevealCorrection = useCallback(() => {
    if (revealFrameRef.current !== null) {
      cancelAnimationFrame(revealFrameRef.current);
      revealFrameRef.current = null;
    }
    if (revealSecondFrameRef.current !== null) {
      cancelAnimationFrame(revealSecondFrameRef.current);
      revealSecondFrameRef.current = null;
    }
  }, []);

  const emitSnapshot = useCallback((next: DiffOverviewSnapshot) => {
    snapshotRef.current = next;
    for (const listener of listenersRef.current) listener();
  }, []);

  const measureNow = useCallback((): DiffOverviewSnapshot => {
    const scroller = scrollerRef.current;
    if (!enabledRef.current || !scroller) {
      setHasChanges(false);
      setHasRuler(false);
      return EMPTY_SNAPSHOT;
    }

    const scrollHeight = scroller.scrollHeight;
    const clientHeight = scroller.clientHeight;
    const scrollTop = scroller.scrollTop;
    const scrollerRect = scroller.getBoundingClientRect();
    const contentOriginTop = scrollerRect.top - scrollTop;
    const markers: DiffOverviewMarker[] = [];
    const sectionBreaks: number[] = [];

    sectionsRef.current.forEach((entry, sectionIdx) => {
      const sectionEl = sectionElementsRef.current.get(entry.key);
      if (sectionIdx > 0 && sectionEl) {
        sectionBreaks.push(getOffsetTopWithinScroller(sectionEl, scroller));
      }
      const handle = sectionHandlesRef.current.get(entry.key);
      const metrics = handle?.getChunkMetrics(contentOriginTop) ?? [];
      if (metrics.length === 0) return;

      metrics.forEach((metric, chunkIndex) => {
        markers.push({
          id: `${entry.key}:${chunkIndex}`,
          sectionKey: entry.key,
          chunkIndex,
          kind: metric.kind,
          splitRanges: metric.splitRanges,
          top: metric.top,
          height: metric.height,
          label: formatDiffChunkLabel(metric.kind, metric.startLine, metric.endLine, entry.title),
        });
      });
    });

    // Seed initial active focus once on first load so Next steps past the initially revealed first chunk.
    const firstMarker = markers[0];
    if (!seededInitialRef.current && firstMarker) {
      seededInitialRef.current = true;
      activeSectionKeyRef.current = firstMarker.sectionKey;
      sectionHandlesRef.current
        .get(firstMarker.sectionKey)
        ?.activateChunk(firstMarker.chunkIndex, false);
    }

    const next: DiffOverviewSnapshot = {
      markers,
      sectionBreaks,
      markerScrollHeight: scrollHeight,
      scrollHeight,
      clientHeight,
      scrollTop,
    };
    const nextOverflows = computeRulerThumb(
      scrollTop,
      scrollHeight,
      clientHeight,
      clientHeight,
    ).overflows;

    setHasChanges(markers.length > 0);
    setHasRuler(nextOverflows);
    return next;
  }, [sectionElementsRef, sectionHandlesRef]);

  const scheduleMeasure = useCallback(() => {
    if (frameRef.current !== null) return;
    frameRef.current = requestAnimationFrame(() => {
      frameRef.current = null;
      // Only a layout change publishes a new ruler. Navigation reads live geometry separately.
      emitSnapshot(measureNow());
    });
  }, [emitSnapshot, measureNow]);

  const resolveActiveMarkerIndex = useCallback(
    (markers: readonly DiffOverviewMarker[]): number => {
      const sectionKey = activeSectionKeyRef.current;
      if (!sectionKey) return -1;
      const handle = sectionHandlesRef.current.get(sectionKey);
      if (!handle) return -1;
      const activeChunkIdx = handle.getActiveChunkIndex();
      if (activeChunkIdx < 0) return -1;
      return markers.findIndex(
        (entry) => entry.sectionKey === sectionKey && entry.chunkIndex === activeChunkIdx,
      );
    },
    [sectionHandlesRef],
  );

  const selectMarker = useCallback(
    (marker: DiffOverviewMarker, initialSnapshot = measureNow()) => {
      const handle = sectionHandlesRef.current.get(marker.sectionKey);
      const target = initialSnapshot.markers.find((entry) => entry.id === marker.id);
      if (!handle || !target) return;
      cancelPendingRevealCorrection();
      activeSectionKeyRef.current = marker.sectionKey;
      seededInitialRef.current = true;

      const scroller = scrollerRef.current;
      const sectionEl = sectionElementsRef.current.get(marker.sectionKey);
      const stickyHeight = getStickySectionHeaderHeight(sectionEl);

      const applyScroll = (target: DiffOverviewMarker, scrollH: number, clientH: number) => {
        if (!scroller || clientH <= 0) return;
        const desired = computeRevealScrollTop(
          target.top,
          target.height,
          scrollH,
          clientH,
          stickyHeight,
        );
        if (Math.abs(desired - scroller.scrollTop) > 1) {
          programmaticScrollRef.current = true;
          scroller.scrollTop = desired;
        }
      };

      for (const [key, sectionHandle] of sectionHandlesRef.current) {
        if (key !== marker.sectionKey) sectionHandle.clearHighlight();
      }
      applyScroll(target, initialSnapshot.scrollHeight, initialSnapshot.clientHeight);
      handle.activateChunk(marker.chunkIndex, true);

      // Re-align once after CodeMirror lays out any newly visible deletion widgets or wrapped lines.
      revealFrameRef.current = requestAnimationFrame(() => {
        revealFrameRef.current = null;
        revealSecondFrameRef.current = requestAnimationFrame(() => {
          revealSecondFrameRef.current = null;
          const fresh = measureNow();
          const resolvedIdx = resolveActiveMarkerIndex(fresh.markers);
          const freshTarget = resolvedIdx >= 0 ? fresh.markers[resolvedIdx] : undefined;
          if (freshTarget) {
            applyScroll(freshTarget, fresh.scrollHeight, fresh.clientHeight);
          }
        });
      });
    },
    [
      cancelPendingRevealCorrection,
      measureNow,
      resolveActiveMarkerIndex,
      sectionElementsRef,
      sectionHandlesRef,
    ],
  );

  const stepChange = useCallback(
    (direction: 1 | -1) => {
      const snapshot = measureNow();
      const activeIdx = resolveActiveMarkerIndex(snapshot.markers);
      const targetIdx = selectNextChunkIndex(
        snapshot.markers,
        activeIdx,
        { scrollTop: snapshot.scrollTop, clientHeight: snapshot.clientHeight },
        direction,
      );
      if (targetIdx < 0) return;
      const target = snapshot.markers[targetIdx];
      if (target) selectMarker(target, snapshot);
    },
    [measureNow, resolveActiveMarkerIndex, selectMarker],
  );

  useEffect(() => {
    if (!enabled || !scrollerEl) {
      cancelPendingRevealCorrection();
      setHasChanges(false);
      setHasRuler(false);
      emitSnapshot(EMPTY_SNAPSHOT);
      return;
    }

    const onScroll = () => {
      if (programmaticScrollRef.current) {
        programmaticScrollRef.current = false;
      } else {
        // User manual scroll supersedes any pending post-jump realignment pass.
        cancelPendingRevealCorrection();
      }
      const prev = snapshotRef.current;
      const nextScrollTop = scrollerEl.scrollTop;
      const nextScrollHeight = scrollerEl.scrollHeight;
      const nextClientHeight = scrollerEl.clientHeight;
      if (
        nextScrollTop === prev.scrollTop &&
        nextScrollHeight === prev.scrollHeight &&
        nextClientHeight === prev.clientHeight
      ) {
        return;
      }
      emitSnapshot({
        ...prev,
        scrollTop: nextScrollTop,
        scrollHeight: nextScrollHeight,
        clientHeight: nextClientHeight,
      });
    };

    scrollerEl.addEventListener('scroll', onScroll, { passive: true });
    let observer: ResizeObserver | undefined;
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(() => scheduleMeasure());
      observer.observe(scrollerEl);
    }
    scheduleMeasure();

    return () => {
      scrollerEl.removeEventListener('scroll', onScroll);
      observer?.disconnect();
      cancelPendingRevealCorrection();
      if (frameRef.current !== null) {
        cancelAnimationFrame(frameRef.current);
        frameRef.current = null;
      }
    };
  }, [enabled, scrollerEl, cancelPendingRevealCorrection, emitSnapshot, scheduleMeasure]);

  // Re-measure whenever the memoized text section list changes.
  useEffect(() => {
    void sections;
    if (enabled && scrollerEl) scheduleMeasure();
  }, [enabled, scrollerEl, sections, scheduleMeasure]);

  const storeRef = useRef<DiffOverviewStore>({
    subscribe: (listener) => {
      listenersRef.current.add(listener);
      return () => listenersRef.current.delete(listener);
    },
    getSnapshot: () => snapshotRef.current,
  });

  return {
    scrollerRef,
    setScrollerRef,
    hasChanges,
    hasRuler,
    scheduleMeasure,
    stepChange,
    selectMarker,
    store: storeRef.current,
  };
}

/** Interactive right-edge scrollbar combining a draggable viewport thumb with proportional diff markers. */
export const DiffOverviewScrollbar = memo(function DiffOverviewScrollbar({
  store,
  scrollerRef,
  controlsId,
  onSelectMarker,
}: {
  /** External store supplying live marker and scroll geometry. */
  store: DiffOverviewStore;
  /** Scroll container controlled by thumb dragging, track clicks, and keyboard navigation. */
  scrollerRef: RefObject<HTMLDivElement | null>;
  /** DOM id of the controlled diff scrollport for aria-controls. */
  controlsId: string;
  /** Invoked when the user clicks or taps a diff change marker directly. */
  onSelectMarker: (marker: DiffOverviewMarker) => void;
}) {
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const railRef = useRef<HTMLDivElement>(null);
  const thumbRef = useRef<HTMLDivElement>(null);
  const dragRef = useRef<ThumbDragState | null>(null);
  const [dragging, setDragging] = useState(false);
  const [hoveredTip, setHoveredTip] = useState<HoveredMarkerTip | null>(null);

  const escapeListenerRef = useRef<((event: globalThis.KeyboardEvent) => void) | null>(null);

  const endDrag = useCallback(() => {
    const active = dragRef.current;
    dragRef.current = null;
    setDragging(false);
    if (escapeListenerRef.current) {
      window.removeEventListener('keydown', escapeListenerRef.current, true);
      escapeListenerRef.current = null;
    }
    if (active) {
      try {
        railRef.current?.releasePointerCapture?.(active.pointerId);
      } catch {
        // Ignore when capture already ended or pointer is no longer active.
      }
    }
  }, []);

  useEffect(() => endDrag, [endDrag]);

  const trackHeight = railRef.current?.clientHeight || snapshot.clientHeight;
  const thumb = computeRulerThumb(
    snapshot.scrollTop,
    snapshot.scrollHeight,
    snapshot.clientHeight,
    trackHeight,
  );

  if (!thumb.overflows) return null;

  const marks = computeRulerMarks(snapshot.markers, snapshot.markerScrollHeight, trackHeight);

  /** Locates a marker directly targeted or within vertical hit tolerance using projected rail coordinates. */
  const findMarkerAtPointer = (
    target: EventTarget | null,
    clientY: number,
  ): { marker: DiffOverviewMarker; topPx: number } | null => {
    const rail = railRef.current;
    if (!rail) return null;
    const railRect = rail.getBoundingClientRect();
    const localY = clientY - railRect.top;

    if (target instanceof HTMLElement) {
      const directId = target.dataset.markerId;
      if (directId) {
        const matched = marks.find((entry) => entry.marker.id === directId);
        if (matched) return { marker: matched.marker, topPx: matched.top + matched.height / 2 };
      }
    }

    let directHit: { marker: DiffOverviewMarker; topPx: number; dist: number } | null = null;
    let slopHit: { marker: DiffOverviewMarker; topPx: number; dist: number } | null = null;
    for (const entry of marks) {
      const bottom = entry.top + entry.height;
      const centerY = entry.top + entry.height / 2;
      if (localY >= entry.top && localY <= bottom) {
        const dist = Math.abs(localY - centerY);
        if (!directHit || dist < directHit.dist) {
          directHit = { marker: entry.marker, topPx: centerY, dist };
        }
        continue;
      }
      const edgeDist = localY < entry.top ? entry.top - localY : localY - bottom;
      if (edgeDist <= MARKER_HIT_SLOP_PX && (!slopHit || edgeDist < slopHit.dist)) {
        slopHit = { marker: entry.marker, topPx: centerY, dist: edgeDist };
      }
    }
    const chosen = directHit ?? slopHit;
    return chosen ? { marker: chosen.marker, topPx: chosen.topPx } : null;
  };

  const handlePointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0 || dragRef.current) return;
    const rail = railRef.current;
    const scroller = scrollerRef.current;
    if (!rail || !scroller) return;
    const bounds = rail.getBoundingClientRect();
    if (bounds.height <= 0) return;

    event.preventDefault();
    const thumbEl = thumbRef.current;
    if (thumbEl && event.target === thumbEl) {
      const thumbBox = thumbEl.getBoundingClientRect();
      const travelPx = bounds.height - thumbBox.height;
      const hit = findMarkerAtPointer(null, event.clientY);
      if (travelPx <= 0) {
        if (hit) onSelectMarker(hit.marker);
        return;
      }
      // Record any underlying marker so a tap jumps to it while a drag scrubs smoothly.
      dragRef.current = {
        pointerId: event.pointerId,
        initialY: event.clientY,
        grabOffsetY: event.clientY - thumbBox.top,
        travelPx,
        moved: false,
        hitMarker: hit?.marker ?? null,
      };
      // Register Escape capture synchronously so Escape cancels immediately from any focused element.
      const onEscape = (keyEvent: globalThis.KeyboardEvent) => {
        if (keyEvent.key !== 'Escape' || keyEvent.altKey || keyEvent.ctrlKey || keyEvent.metaKey) {
          return;
        }
        keyEvent.preventDefault();
        keyEvent.stopPropagation();
        endDrag();
      };
      escapeListenerRef.current = onEscape;
      window.addEventListener('keydown', onEscape, true);
      rail.setPointerCapture?.(event.pointerId);
      return;
    }

    const hit = findMarkerAtPointer(event.target, event.clientY);
    if (hit) {
      onSelectMarker(hit.marker);
      return;
    }

    // Blank track click centers the corresponding document position in the viewport.
    const ratio = Math.max(0, Math.min(1, (event.clientY - bounds.top) / bounds.height));
    const maxScroll = Math.max(0, scroller.scrollHeight - scroller.clientHeight);
    scroller.scrollTop = Math.max(
      0,
      Math.min(maxScroll, ratio * scroller.scrollHeight - scroller.clientHeight / 2),
    );
  };

  const handlePointerMove = (event: PointerEvent<HTMLDivElement>) => {
    const rail = railRef.current;
    const scroller = scrollerRef.current;
    if (!rail || !scroller) return;
    const activeDrag = dragRef.current;
    if (activeDrag && activeDrag.pointerId === event.pointerId) {
      if (!activeDrag.moved) {
        if (Math.abs(event.clientY - activeDrag.initialY) < THUMB_DRAG_THRESHOLD_PX) return;
        activeDrag.moved = true;
        setDragging(true);
        setHoveredTip(null);
      }
      const bounds = rail.getBoundingClientRect();
      const progress = Math.max(
        0,
        Math.min(1, (event.clientY - bounds.top - activeDrag.grabOffsetY) / activeDrag.travelPx),
      );
      const maxScroll = Math.max(0, scroller.scrollHeight - scroller.clientHeight);
      scroller.scrollTop = progress * maxScroll;
      return;
    }

    const hit = findMarkerAtPointer(event.target, event.clientY);
    if (!hit) {
      if (hoveredTip) setHoveredTip(null);
      return;
    }
    const maxTop = Math.max(TOOLTIP_EDGE_PADDING_PX, trackHeight - TOOLTIP_EDGE_PADDING_PX);
    const clampedTop = Math.max(TOOLTIP_EDGE_PADDING_PX, Math.min(maxTop, hit.topPx));
    setHoveredTip({ markerId: hit.marker.id, label: hit.marker.label, topPx: clampedTop });
  };

  const handlePointerUp = (event: PointerEvent<HTMLDivElement>) => {
    const activeDrag = dragRef.current;
    if (!activeDrag || activeDrag.pointerId !== event.pointerId) return;
    endDrag();
    if (!activeDrag.moved && activeDrag.hitMarker) {
      onSelectMarker(activeDrag.hitMarker);
    }
  };

  const handlePointerCancel = (event: PointerEvent<HTMLDivElement>) => {
    if (dragRef.current?.pointerId === event.pointerId) endDrag();
  };

  const handleKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.altKey || event.ctrlKey || event.metaKey || dragRef.current) return;
    const scroller = scrollerRef.current;
    if (!scroller) return;
    const maxScroll = Math.max(0, scroller.scrollHeight - scroller.clientHeight);
    const pageStep = scroller.clientHeight * KEYBOARD_PAGE_RATIO;
    switch (event.key) {
      case 'ArrowDown':
        scroller.scrollTop = Math.min(maxScroll, scroller.scrollTop + KEYBOARD_LINE_STEP_PX);
        break;
      case 'ArrowUp':
        scroller.scrollTop = Math.max(0, scroller.scrollTop - KEYBOARD_LINE_STEP_PX);
        break;
      case 'PageDown':
        scroller.scrollTop = Math.min(maxScroll, scroller.scrollTop + pageStep);
        break;
      case 'PageUp':
        scroller.scrollTop = Math.max(0, scroller.scrollTop - pageStep);
        break;
      case 'Home':
        scroller.scrollTop = 0;
        break;
      case 'End':
        scroller.scrollTop = maxScroll;
        break;
      default:
        return;
    }
    event.preventDefault();
  };

  return (
    <>
      {hoveredTip && !dragging && (
        <div
          className="sf-diff-ruler-tip"
          role="presentation"
          style={{ top: `${hoveredTip.topPx}px` }}
        >
          {hoveredTip.label}
        </div>
      )}
      <div
        ref={railRef}
        className="sf-diff-ruler"
        role="scrollbar"
        aria-label={OVERVIEW_SCROLLBAR_LABEL}
        aria-controls={controlsId}
        aria-orientation="vertical"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(thumb.progress * 100)}
        tabIndex={0}
        data-dragging={dragging ? 'true' : undefined}
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerUp={handlePointerUp}
        onPointerCancel={handlePointerCancel}
        onLostPointerCapture={handlePointerCancel}
        onPointerLeave={() => {
          if (!dragRef.current) setHoveredTip(null);
        }}
        onBlur={() => {
          endDrag();
          setHoveredTip(null);
        }}
        onKeyDown={handleKeyDown}
      >
        {snapshot.sectionBreaks.map((offsetTop) => (
          <div
            key={offsetTop}
            className="sf-diff-ruler-section-sep"
            style={{ top: `${(offsetTop / Math.max(1, snapshot.markerScrollHeight)) * 100}%` }}
          />
        ))}
        {marks.map(({ marker, kind, top, height }) => (
          <div
            key={`${marker.id}:${kind}`}
            className="sf-diff-ruler-mark"
            data-testid="diff-ruler-mark"
            data-kind={kind}
            data-split={marker.splitRanges ? 'true' : undefined}
            data-marker-id={marker.id}
            data-hovered={hoveredTip?.markerId === marker.id ? 'true' : undefined}
            title={marker.label}
            style={{ top: `${top}px`, height: `${height}px` }}
          />
        ))}
        <div
          ref={thumbRef}
          className="sf-diff-ruler-thumb"
          data-testid="diff-ruler-thumb"
          style={{ top: `${thumb.top}px`, height: `${thumb.height}px` }}
        />
      </div>
    </>
  );
});
