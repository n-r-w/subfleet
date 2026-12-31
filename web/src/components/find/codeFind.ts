import { type Chunk, getChunks, getOriginalDoc } from '@codemirror/merge';
import {
  type Range as CmRange,
  type Text as CmText,
  type Extension,
  StateEffect,
  StateField,
} from '@codemirror/state';
import {
  Decoration,
  type DecorationSet,
  type EditorView,
  ViewPlugin,
  type ViewUpdate,
} from '@codemirror/view';
import { collectReadableBlocks, findBlockMatches, materializeBlockMatch } from './domFind';

/** Compact packed offset index for all literal matches in one CodeMirror document. */
export interface SourceMatchIndex {
  /** Flat [from0, to0, from1, to1, ...] pairs in ascending document offset order. */
  offsets: number[];
  /** Number of matches (offsets.length / 2). */
  count: number;
}

/** One visual-order match inside a CodeMirror diff section. */
export interface DiffCodeMatch {
  /** Which side or widget owns this occurrence. */
  side: 'a' | 'b' | 'unified' | 'deleted';
  /** Inclusive start offset in the owning document (oldDoc for 'a'/'deleted', newDoc for 'b'/'unified'). */
  from: number;
  /** Exclusive end offset in the owning document. */
  to: number;
  /** Anchor position in newDoc for Unified deleted-chunk widgets. */
  chunkFromB?: number;
  /** Chunk start offset in oldDoc for Unified deleted-chunk widgets. */
  chunkFromA?: number;
  /** Chunk end offset in oldDoc for Unified deleted-chunk widgets. */
  chunkEndA?: number;
}

/** Paint specification dispatched into mounted CodeMirror views via StateEffect. */
export interface CodeFindPaintSpec {
  /** Case-insensitive literal pattern for visible non-active marks, or null when inactive. */
  pattern: RegExp | null;
  /** Single active match range to emphasize on this EditorView, or null if active elsewhere. */
  activeRange: { from: number; to: number } | null;
  /** Optional sorted flat [from0, to0, ...] offsets enabling O(log N) visible-range slicing on long lines. */
  offsets?: readonly number[];
}

/** Callbacks observing document, chunk, and widget DOM changes from a mounted CodeMirror view. */
export interface CodeFindPluginCallbacks {
  /** Optional getter supplying the current paint spec when the plugin first attaches to a view. */
  getInitialSpec?: () => CodeFindPaintSpec;
  /** Invoked only when document text or merge chunks change (never on pure Word wrap or scroll). */
  onContentChange?: () => void;
  /** Invoked when Unified deleted-chunk DOM widgets paint or recycle so CSS.highlights stay synced. */
  onDeletedDomUpdate?: () => void;
}

/** Empty paint specification clearing all inline marks. */
const EMPTY_PAINT_SPEC: CodeFindPaintSpec = { pattern: null, activeRange: null };

/** Two-tier CodeMirror mark decorations styled via FindBar.css tokens. */
const matchMark = Decoration.mark({ class: 'sf-cm-find-match' });
const activeMark = Decoration.mark({ class: 'sf-cm-find-active' });

/** Vertical overscan in pixels when collecting DOM Ranges inside Unified deleted chunks. */
const DELETED_WIDGET_OVERSCAN_PX = 300;

/** Maximum logical line length widened in full during fallback visible-range decoration scanning. */
const MAX_FULL_LINE_DECORATION_SCAN = 4096;

/** Character margin around visible slices when scanning fallback matches on very long lines. */
const LONG_LINE_SLICE_MARGIN = 256;

/** Minimum deleted lines in one Unified widget before binary-searching visible line rects. */
const DELETED_LINE_CULL_THRESHOLD = 64;

/** State effect updating visible find decorations inside a CodeMirror EditorView. */
export const setCodeFindEffect = StateEffect.define<CodeFindPaintSpec>();

/** StateField storing the active find paint spec and mapping activeRange safely across edits. */
const codeFindSpecField = StateField.define<CodeFindPaintSpec>({
  create: () => EMPTY_PAINT_SPEC,
  update(value, tr) {
    let next = value;
    for (const effect of tr.effects) {
      if (effect.is(setCodeFindEffect)) {
        next = effect.value;
      }
    }
    if (next !== value) return next;
    if (tr.docChanged) {
      if (!value.activeRange && !value.offsets) return value;
      const activeRange = value.activeRange
        ? (() => {
            const from = tr.changes.mapPos(value.activeRange.from, 1);
            const to = tr.changes.mapPos(value.activeRange.to, -1);
            return to > from ? { from, to } : null;
          })()
        : null;
      return {
        pattern: value.pattern,
        activeRange,
      };
    }
    return value;
  },
});

/** Scans a slice [rangeFrom, rangeTo) of a CodeMirror Text document and invokes onMatch for each hit. */
function scanTextRange(
  doc: CmText,
  rangeFrom: number,
  rangeTo: number,
  pattern: RegExp,
  onMatch: (from: number, to: number) => void,
): void {
  const start = Math.max(0, Math.min(rangeFrom, doc.length));
  const end = Math.max(start, Math.min(rangeTo, doc.length));
  if (start >= end) return;

  const firstLine = doc.lineAt(start).number;
  const lastLine = doc.lineAt(Math.max(start, end - 1)).number;
  const iter = doc.iterLines(firstLine, lastLine + 1);
  let lineOffset = doc.line(firstLine).from;

  while (!iter.next().done) {
    const lineText = iter.value;
    const lineStart = lineOffset;
    const lineEnd = lineStart + lineText.length;
    const sliceStart = Math.max(0, start - lineStart);
    const sliceEnd = Math.min(lineText.length, end - lineStart);

    if (sliceEnd > sliceStart) {
      const segment =
        sliceStart === 0 && sliceEnd === lineText.length
          ? lineText
          : lineText.slice(sliceStart, sliceEnd);
      pattern.lastIndex = 0;
      let match = pattern.exec(segment);
      while (match !== null) {
        const len = match[0].length;
        if (len === 0) break;
        const absFrom = lineStart + sliceStart + match.index;
        onMatch(absFrom, absFrom + len);
        match = pattern.exec(segment);
      }
    }
    lineOffset = lineEnd + 1;
  }
}

/** Binary-searches flat [from, to] offset pairs for the first match whose end exceeds target. */
function findFirstOffsetPair(offsets: readonly number[], target: number): number {
  let lo = 0;
  let hi = offsets.length >>> 1;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    const to = offsets[mid * 2 + 1];
    if (to !== undefined && to <= target) {
      lo = mid + 1;
    } else {
      hi = mid;
    }
  }
  return lo;
}

/** Builds visible-range two-tier Decoration.mark ranges strictly bounded to CM6 visibleRanges. */
function buildVisibleDecorations(view: EditorView, spec: CodeFindPaintSpec): DecorationSet {
  const { pattern, activeRange, offsets } = spec;
  if (!pattern) return Decoration.none;

  const doc = view.state.doc;
  const decorations: CmRange<Decoration>[] = [];
  let paintedActive = false;

  const emitRange = (from: number, to: number) => {
    if (activeRange && from === activeRange.from && to === activeRange.to) {
      decorations.push(activeMark.range(from, to));
      paintedActive = true;
    } else {
      decorations.push(matchMark.range(from, to));
    }
  };

  // Fast exact path: intersect pre-indexed sorted offsets with CM6 visibleRanges in O(log N + visible).
  if (offsets && offsets.length > 0) {
    const pairCount = offsets.length >>> 1;
    let lastEmittedTo = -1;
    for (const visible of view.visibleRanges) {
      let pairIndex = findFirstOffsetPair(offsets, visible.from);
      while (pairIndex < pairCount) {
        const from = offsets[pairIndex * 2];
        const to = offsets[pairIndex * 2 + 1];
        if (from === undefined || to === undefined || from >= visible.to) break;
        if (from >= lastEmittedTo && to <= doc.length) {
          emitRange(from, to);
          lastEmittedTo = to;
        }
        pairIndex += 1;
      }
    }
  } else {
    // Bounded fallback for standalone plugin calls or the single frame during a live edit before re-indexing.
    const seenSegments: Array<{
      scanFrom: number;
      scanTo: number;
      clipFrom: number;
      clipTo: number;
    }> = [];
    for (const visible of view.visibleRanges) {
      const lineFrom = doc.lineAt(visible.from).from;
      const lineTo = doc.lineAt(visible.to).to;
      const wideLine = lineTo - lineFrom > MAX_FULL_LINE_DECORATION_SCAN;
      const scanFrom = wideLine
        ? Math.max(lineFrom, visible.from - LONG_LINE_SLICE_MARGIN)
        : lineFrom;
      const scanTo = wideLine ? Math.min(lineTo, visible.to + LONG_LINE_SLICE_MARGIN) : lineTo;
      const clipFrom = wideLine ? visible.from : lineFrom;
      const clipTo = wideLine ? visible.to : lineTo;
      const prev = seenSegments.at(-1);
      if (prev && scanFrom <= prev.scanTo) {
        prev.scanTo = Math.max(prev.scanTo, scanTo);
        prev.clipTo = Math.max(prev.clipTo, clipTo);
      } else {
        seenSegments.push({ scanFrom, scanTo, clipFrom, clipTo });
      }
    }
    for (const segment of seenSegments) {
      scanTextRange(doc, segment.scanFrom, segment.scanTo, pattern, (from, to) => {
        if (to > segment.clipFrom && from < segment.clipTo) {
          emitRange(from, to);
        }
      });
    }
  }

  if (
    activeRange &&
    !paintedActive &&
    activeRange.from >= 0 &&
    activeRange.to > activeRange.from &&
    activeRange.to <= doc.length
  ) {
    decorations.push(activeMark.range(activeRange.from, activeRange.to));
  }

  return decorations.length > 0 ? Decoration.set(decorations, true) : Decoration.none;
}

/** Reports whether a ViewUpdate changed document content or merge chunk structure (excluding wrap/scroll). */
function didMergeContentChange(update: ViewUpdate): boolean {
  if (update.docChanged) return true;
  const prevChunks = getChunks(update.startState)?.chunks;
  const nextChunks = getChunks(update.state)?.chunks;
  return prevChunks !== nextChunks;
}

/** Creates the shared CodeMirror 6 ViewPlugin extension painting viewport-bounded two-tier find marks. */
export function createCodeFindPlugin(callbacks?: CodeFindPluginCallbacks): Extension {
  const plugin = ViewPlugin.fromClass(
    class {
      /** Active visible-range mark decorations provided to CodeMirror. */
      decorations: DecorationSet;

      constructor(view: EditorView) {
        const spec = view.state.field(codeFindSpecField);
        this.decorations = buildVisibleDecorations(view, spec);
      }

      update(update: ViewUpdate) {
        const specChanged = update.transactions.some((tr) =>
          tr.effects.some((effect) => effect.is(setCodeFindEffect)),
        );
        if (specChanged || update.docChanged || update.viewportChanged || update.geometryChanged) {
          this.decorations = buildVisibleDecorations(
            update.view,
            update.state.field(codeFindSpecField),
          );
        }
        if (didMergeContentChange(update)) {
          callbacks?.onContentChange?.();
        }
      }

      docViewUpdate() {
        callbacks?.onDeletedDomUpdate?.();
      }
    },
    { decorations: (instance) => instance.decorations },
  );

  const initialField = callbacks?.getInitialSpec
    ? codeFindSpecField.init(() => callbacks.getInitialSpec?.() ?? EMPTY_PAINT_SPEC)
    : codeFindSpecField;

  return [initialField, plugin];
}

/** Dispatches a CodeFindPaintSpec into a mounted EditorView if the find extension is attached. */
export function applyCodeFindPaint(
  view: EditorView | null | undefined,
  spec: CodeFindPaintSpec,
): void {
  if (!view || view.state.field(codeFindSpecField, false) === undefined) return;
  view.dispatch({ effects: setCodeFindEffect.of(spec) });
}

/** Scans a complete CodeMirror Text document into a compact flat offset array. */
export function scanSourceMatches(doc: CmText, pattern: RegExp): SourceMatchIndex {
  const offsets: number[] = [];
  scanTextRange(doc, 0, doc.length, pattern, (from, to) => {
    offsets.push(from, to);
  });
  return { offsets, count: offsets.length / 2 };
}

/** Scans paired old/new documents and merge chunks in deduplicated top-to-bottom visual order. */
function scanMergedDocuments(
  docA: CmText,
  docB: CmText,
  chunks: readonly Chunk[],
  pattern: RegExp,
  mode: 'split' | 'unified',
): DiffCodeMatch[] {
  const matches: DiffCodeMatch[] = [];
  const mainSide = mode === 'split' ? 'b' : 'unified';
  const deletedSide = mode === 'split' ? 'a' : 'deleted';
  let cursorB = 0;

  for (const chunk of chunks) {
    // Scan unchanged context before the chunk once on the working/right document.
    if (chunk.fromB > cursorB) {
      scanTextRange(docB, cursorB, chunk.fromB, pattern, (from, to) => {
        matches.push({ side: mainSide, from, to });
      });
    }

    // Scan deleted/baseline lines inside the chunk before its replacement lines.
    if (chunk.fromA < chunk.endA) {
      scanTextRange(docA, chunk.fromA, chunk.endA, pattern, (from, to) => {
        if (deletedSide === 'deleted') {
          matches.push({
            side: 'deleted',
            from,
            to,
            chunkFromB: chunk.fromB,
            chunkFromA: chunk.fromA,
            chunkEndA: chunk.endA,
          });
        } else {
          matches.push({ side: 'a', from, to });
        }
      });
    }

    // Scan inserted/modified lines inside the chunk.
    if (chunk.fromB < chunk.endB) {
      scanTextRange(docB, chunk.fromB, chunk.endB, pattern, (from, to) => {
        matches.push({ side: mainSide, from, to });
      });
    }

    cursorB = Math.min(docB.length, chunk.toB);
  }

  // Scan trailing unchanged lines after the final chunk once.
  if (cursorB < docB.length) {
    scanTextRange(docB, cursorB, docB.length, pattern, (from, to) => {
      matches.push({ side: mainSide, from, to });
    });
  }

  return matches;
}

/** Scans a Split MergeView or Unified EditorView diff section in deduplicated top-to-bottom visual order. */
export function scanDiffViewMatches(
  views: { a?: EditorView; b?: EditorView; unified?: EditorView },
  pattern: RegExp,
): DiffCodeMatch[] {
  if (views.a && views.b) {
    const chunks = getChunks(views.b.state)?.chunks ?? [];
    return scanMergedDocuments(views.a.state.doc, views.b.state.doc, chunks, pattern, 'split');
  }
  if (views.unified) {
    const merge = getChunks(views.unified.state);
    if (!merge) {
      // Wholly deleted files in Unified layout render as a single virtualized EditorView on oldDoc.
      const index = scanSourceMatches(views.unified.state.doc, pattern);
      const matches: DiffCodeMatch[] = [];
      for (let i = 0; i + 1 < index.offsets.length; i += 2) {
        const from = index.offsets[i];
        const to = index.offsets[i + 1];
        if (from !== undefined && to !== undefined) {
          matches.push({ side: 'unified', from, to });
        }
      }
      return matches;
    }
    const origDoc = getOriginalDoc(views.unified.state);
    return scanMergedDocuments(origDoc, views.unified.state.doc, merge.chunks, pattern, 'unified');
  }
  return [];
}

/** Maps a mounted .cm-deletedChunk widget element back to its owning merge Chunk. */
function resolveDeletedChunk(
  view: EditorView,
  chunkEl: Element,
  deletedChunks: readonly Chunk[],
  fallbackIndex: number,
): Chunk | undefined {
  try {
    const pos = view.posAtDOM(chunkEl);
    const byPos = deletedChunks.find((chunk) => chunk.fromB === pos);
    if (byPos) return byPos;
  } catch {
    // Detached or unmeasured widget fallback.
  }
  return deletedChunks[fallbackIndex];
}

/** Collects Range instances for literal matches inside one .cm-deletedLine DOM element via domFind. */
function matchDeletedLineElement(
  lineEl: Element,
  origLineFrom: number,
  pattern: RegExp,
  activeMatch:
    | Pick<DiffCodeMatch, 'side' | 'from' | 'to' | 'chunkFromA' | 'chunkEndA' | 'chunkFromB'>
    | null
    | undefined,
  matchesOut: Range[],
  activeOut: Range[],
): void {
  const blocks = collectReadableBlocks(lineEl, 'plain');
  const block = blocks[0];
  if (!block) return;
  for (const hit of findBlockMatches(blocks, pattern)) {
    const absFrom = origLineFrom + hit.start;
    const absTo = origLineFrom + hit.end;
    const target =
      activeMatch?.side === 'deleted' && activeMatch.from === absFrom && activeMatch.to === absTo
        ? activeOut
        : matchesOut;
    for (const range of materializeBlockMatch(block, hit.start, hit.end)) {
      target.push(range);
    }
  }
}

/** Binary-searches mounted .cm-deletedLine elements to skip offscreen lines before walking text nodes. */
function findVisibleDeletedLineWindow(
  lineEls: readonly Element[],
  minY: number,
  maxY: number,
): [number, number] | null {
  const midEl = lineEls[lineEls.length >>> 1];
  if (!midEl) return null;
  const midRect = midEl.getBoundingClientRect();
  if (midRect.height === 0 && midRect.top === 0 && midRect.bottom === 0) return null;

  let lo = 0;
  let hi = lineEls.length;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    const rect = lineEls[mid]?.getBoundingClientRect();
    if (rect && rect.bottom < minY) {
      lo = mid + 1;
    } else {
      hi = mid;
    }
  }
  const firstVisible = lo;
  if (firstVisible >= lineEls.length) return [lineEls.length, lineEls.length];

  lo = firstVisible;
  hi = lineEls.length;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    const rect = lineEls[mid]?.getBoundingClientRect();
    if (rect && rect.top <= maxY) {
      lo = mid + 1;
    } else {
      hi = mid;
    }
  }
  return [firstVisible, lo];
}

/** Options controlling Unified deleted-chunk DOM Range collection. */
export interface CollectDeletedHighlightOptions {
  /** Skip widgets that @codemirror/merge elided when an original-side view renders them instead. */
  skipElidedChunks?: boolean;
}

/** Collects viewport-bounded DOM Ranges inside mounted Unified .cm-deletedChunk widgets. */
export function collectUnifiedDeletedHighlightRanges(
  view: EditorView,
  pattern: RegExp,
  activeMatch?: Pick<
    DiffCodeMatch,
    'side' | 'from' | 'to' | 'chunkFromA' | 'chunkEndA' | 'chunkFromB'
  > | null,
  viewportRect?: DOMRect | null,
  options?: CollectDeletedHighlightOptions,
): { matches: Range[]; active: Range[] } {
  const matches: Range[] = [];
  const active: Range[] = [];
  const merge = getChunks(view.state);
  if (!merge) return { matches, active };

  const origDoc = getOriginalDoc(view.state);
  const deletedChunks = merge.chunks.filter((chunk) => chunk.fromA < chunk.endA);
  if (deletedChunks.length === 0) return { matches, active };

  const hasViewport = Boolean(viewportRect && viewportRect.height > 0);
  const minY = viewportRect ? viewportRect.top - DELETED_WIDGET_OVERSCAN_PX : 0;
  const maxY = viewportRect ? viewportRect.bottom + DELETED_WIDGET_OVERSCAN_PX : 0;

  const scanLineGroup = (
    lineEls: readonly Element[],
    groupStartLine: number,
    endLine: number,
    isTargetChunk: boolean,
  ) => {
    let windowStart = 0;
    let windowEnd = lineEls.length;
    if (hasViewport && lineEls.length > DELETED_LINE_CULL_THRESHOLD) {
      const bounded = findVisibleDeletedLineWindow(lineEls, minY, maxY);
      if (bounded) [windowStart, windowEnd] = bounded;
    }
    const activeLineIndex =
      isTargetChunk && activeMatch
        ? origDoc.lineAt(Math.max(0, Math.min(activeMatch.from, origDoc.length))).number -
          groupStartLine
        : -1;
    let scannedActive = false;

    for (let i = windowStart; i < windowEnd; i += 1) {
      const lineEl = lineEls[i];
      const lineNumber = groupStartLine + i;
      if (!lineEl || lineNumber > endLine) break;
      if (i === activeLineIndex) scannedActive = true;
      matchDeletedLineElement(
        lineEl,
        origDoc.line(lineNumber).from,
        pattern,
        isTargetChunk ? activeMatch : null,
        matches,
        active,
      );
    }

    if (
      isTargetChunk &&
      !scannedActive &&
      activeLineIndex >= 0 &&
      activeLineIndex < lineEls.length
    ) {
      const lineEl = lineEls[activeLineIndex];
      const lineNumber = groupStartLine + activeLineIndex;
      if (lineEl && lineNumber <= endLine) {
        matchDeletedLineElement(
          lineEl,
          origDoc.line(lineNumber).from,
          pattern,
          activeMatch,
          matches,
          active,
        );
      }
    }
  };

  const widgetEls = Array.from(view.contentDOM.querySelectorAll('.cm-deletedChunk'));
  for (let widgetIndex = 0; widgetIndex < widgetEls.length; widgetIndex += 1) {
    const chunkEl = widgetEls[widgetIndex];
    if (!chunkEl) continue;
    const chunk = resolveDeletedChunk(view, chunkEl, deletedChunks, widgetIndex);
    if (!chunk) continue;

    const isTargetChunk =
      activeMatch?.side === 'deleted' &&
      activeMatch.from >= chunk.fromA &&
      activeMatch.to <= chunk.endA;

    if (!isTargetChunk && hasViewport) {
      const rect = chunkEl.getBoundingClientRect();
      if ((rect.height > 0 || rect.top !== 0) && (rect.bottom < minY || rect.top > maxY)) {
        continue;
      }
    }

    const startLine = origDoc.lineAt(chunk.fromA).number;
    const endLine = origDoc.lineAt(chunk.endA).number;
    const children = Array.from(chunkEl.children);
    const collapseIndex = children.findIndex((child) =>
      child.classList.contains('cm-collapsedLines'),
    );

    if (collapseIndex === -1) {
      const lineEls = Array.from(chunkEl.querySelectorAll('.cm-deletedLine'));
      scanLineGroup(lineEls, startLine, endLine, isTargetChunk);
      continue;
    }

    if (options?.skipElidedChunks) continue;

    // Elided deleted chunk: mount-verify head lines against origDoc; skip misaligned tail slices cleanly.
    const headLines = children
      .slice(0, collapseIndex)
      .filter((el) => el.classList.contains('cm-deletedLine'));
    scanLineGroup(headLines, startLine, endLine, isTargetChunk);

    const tailLines = children
      .slice(collapseIndex + 1)
      .filter((el) => el.classList.contains('cm-deletedLine'));
    const tailStartLine = Math.max(startLine, endLine - tailLines.length + 1);
    if (tailLines.length > 0 && tailLines[0]?.textContent === origDoc.line(tailStartLine).text) {
      scanLineGroup(tailLines, tailStartLine, endLine, isTargetChunk);
    }
  }

  return { matches, active };
}
