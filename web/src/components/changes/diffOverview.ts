import type { DiffChunkKind, DiffChunkMetric } from '../codeeditor/diffChunks';

/** One positioned change entry across all rendered text sections in DiffView. */
export interface DiffOverviewMarker extends Pick<DiffChunkMetric, 'splitRanges'> {
  /** Snapshot-local identifier combining section key and chunk index. */
  id: string;
  /** Key of the displayed section owning this chunk. */
  sectionKey: string;
  /** Zero-based chunk index inside the owning section. */
  chunkIndex: number;
  /** Visual kind controlling marker color (green, red, or split red/green). */
  kind: DiffChunkKind;
  /** Vertical offset in CSS pixels from the top of the diff scrollport content. */
  top: number;
  /** Visual height in CSS pixels inside the diff scrollport content. */
  height: number;
  /** Human-readable tooltip summary describing section, kind, and line range. */
  label: string;
}

/** Visible vertical window of the diff scrollport used for viewport-relative stepping. */
export interface DiffViewportWindow {
  /** Current scrollTop of the diff scroll container in CSS pixels. */
  scrollTop: number;
  /** Visible clientHeight of the diff scroll container in CSS pixels. */
  clientHeight: number;
}

/** Computed geometry of the draggable viewport thumb inside the overview scrollbar rail. */
export interface RulerThumbMetrics {
  /** Whether the diff content overflows vertically and requires a scrollbar rail. */
  overflows: boolean;
  /** Top offset of the thumb inside the rail in CSS pixels. */
  top: number;
  /** Height of the thumb in CSS pixels. */
  height: number;
  /** Scroll progress in [0, 1]. */
  progress: number;
}

/** Positioned marker rectangle ready for rendering inside the overview rail. */
export interface PositionedRulerMark {
  /** Color of this range, independent of the navigation target's kind. */
  kind: DiffChunkKind;
  /** Underlying diff marker metadata. */
  marker: DiffOverviewMarker;
  /** Top offset in CSS pixels within the rail track. */
  top: number;
  /** Visible height in CSS pixels within the rail track (clamped to minimum legibility). */
  height: number;
}

/** Display labels for chunk change kinds in overview tooltips. */
const chunkKindLabels: Record<DiffChunkKind, string> = {
  add: 'Added',
  del: 'Deleted',
  mod: 'Modified',
};

/** Small margin so a sliver at the viewport edge does not count as actively visible. */
const visibilityEdgeMarginPx = 4;

/** Anchor ratio inside the viewport used as the reference line when stepping after manual scroll. */
const viewportAnchorRatio = 0.4;

/** Hysteresis around the anchor line preventing stepping onto a chunk already sitting at the anchor. */
const viewportAnchorGapPx = 8;

/** Minimum vertical overflow in pixels before showing the custom overview scrollbar rail. */
const overflowThresholdPx = 2;

/** Leading clearance below sticky section headers when positioning oversized chunks from their top. */
const oversizedLeadingMarginPx = 16;

/** Minimum legible viewport thumb height in CSS pixels inside the overview rail. */
const minThumbHeightPx = 24;

/** Minimum legible change marker height in CSS pixels inside the overview rail. */
const minMarkHeightPx = 3;

/** Formats a concise tooltip describing a diff chunk's optional section, kind, and line span. */
export function formatDiffChunkLabel(
  kind: DiffChunkKind,
  startLine: number,
  endLine: number,
  sectionTitle?: string,
): string {
  const safeStart = Math.max(1, startLine);
  const safeEnd = Math.max(safeStart, endLine);
  const span = safeStart === safeEnd ? `line ${safeStart}` : `lines ${safeStart}\u2013${safeEnd}`;
  const kindLabel = chunkKindLabels[kind];
  return sectionTitle
    ? `${sectionTitle} \u00b7 ${kindLabel} \u00b7 ${span}`
    : `${kindLabel} \u00b7 ${span}`;
}

/**
 * Computes target scrollTop revealing a chunk inside the outer diff scrollport:
 * centers chunks that fit in the usable viewport, or aligns oversized chunks cleanly below sticky headers.
 */
export function computeRevealScrollTop(
  chunkTop: number,
  chunkHeight: number,
  scrollHeight: number,
  clientHeight: number,
  stickyHeaderHeight = 0,
): number {
  const maxScroll = Math.max(0, scrollHeight - clientHeight);
  if (clientHeight <= 0 || maxScroll === 0) return 0;
  const usableHeight = Math.max(1, clientHeight - stickyHeaderHeight);
  const safeHeight = Math.max(1, chunkHeight);
  const desired =
    safeHeight <= usableHeight
      ? chunkTop - stickyHeaderHeight - (usableHeight - safeHeight) / 2
      : chunkTop - stickyHeaderHeight - oversizedLeadingMarginPx;
  return Math.max(0, Math.min(maxScroll, desired));
}

/** Selects the next or previous chunk index with wrap-around, stepping relative to the viewport when scrolled away. */
export function selectNextChunkIndex(
  markers: readonly DiffOverviewMarker[],
  activeIdx: number,
  viewport: DiffViewportWindow,
  direction: 1 | -1,
): number {
  const count = markers.length;
  if (count === 0 || viewport.clientHeight <= 0) return -1;
  if (count === 1) return 0;

  // Keep stepping sequentially while the previously focused chunk remains visible in the viewport.
  const validActiveIdx = activeIdx >= 0 && activeIdx < count ? activeIdx : -1;
  const active = validActiveIdx >= 0 ? markers[validActiveIdx] : undefined;
  if (active) {
    const activeTop = active.top;
    const activeBottom = active.top + Math.max(1, active.height);
    const visible =
      activeBottom > viewport.scrollTop + visibilityEdgeMarginPx &&
      activeTop < viewport.scrollTop + viewport.clientHeight - visibilityEdgeMarginPx;
    if (visible) {
      return (validActiveIdx + direction + count) % count;
    }
  }

  // Otherwise step forward or backward relative to the user's current scroll position.
  const anchorY = viewport.scrollTop + viewport.clientHeight * viewportAnchorRatio;
  if (direction > 0) {
    const nextIdx = markers.findIndex((entry) => entry.top > anchorY + viewportAnchorGapPx);
    return Math.max(nextIdx, 0);
  }
  for (let index = count - 1; index >= 0; index -= 1) {
    const entry = markers[index];
    if (entry && entry.top + Math.max(1, entry.height) < anchorY - viewportAnchorGapPx) {
      return index;
    }
  }
  return count - 1;
}

/** Computes viewport thumb geometry and overflow state for the overview scrollbar rail. */
export function computeRulerThumb(
  scrollTop: number,
  scrollHeight: number,
  clientHeight: number,
  trackHeight: number,
): RulerThumbMetrics {
  const overflows = scrollHeight > clientHeight + overflowThresholdPx && clientHeight > 0;
  if (!overflows || trackHeight <= 0) {
    return { overflows: false, top: 0, height: 0, progress: 0 };
  }
  const maxScroll = Math.max(1, scrollHeight - clientHeight);
  const progress = Math.max(0, Math.min(1, scrollTop / maxScroll));
  const rawHeight = (clientHeight / scrollHeight) * trackHeight;
  const height = Math.max(
    Math.min(minThumbHeightPx, trackHeight),
    Math.min(trackHeight, rawHeight),
  );
  const travel = Math.max(0, trackHeight - height);
  return {
    overflows: true,
    top: progress * travel,
    height,
    progress,
  };
}

/** Maps diff markers from scroll content coordinates onto pixel rectangles within the overview rail. */
export function computeRulerMarks(
  markers: readonly DiffOverviewMarker[],
  scrollHeight: number,
  trackHeight: number,
): PositionedRulerMark[] {
  if (scrollHeight <= 0 || trackHeight <= 0 || markers.length === 0) return [];
  const scale = trackHeight / scrollHeight;
  return markers.flatMap((marker) => {
    const ranges = marker.splitRanges ?? [
      { kind: marker.kind, top: marker.top, bottom: marker.top + marker.height },
    ];
    return ranges.map(({ kind, top: start, bottom }) => {
      const height = Math.min(
        trackHeight,
        Math.max(minMarkHeightPx, Math.max(1, bottom - start) * scale),
      );
      const maxTop = Math.max(0, trackHeight - height);
      const top = Math.max(0, Math.min(maxTop, start * scale));
      return { marker, kind, top, height };
    });
  });
}
