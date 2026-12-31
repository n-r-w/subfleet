import { type Chunk, getChunks, getOriginalDoc } from '@codemirror/merge';
import { RangeSetBuilder, StateEffect, StateField, type Text } from '@codemirror/state';
import {
  BlockType,
  Decoration,
  type DecorationSet,
  EditorView,
  ViewPlugin,
} from '@codemirror/view';
import { classifyDiffChunk, type DiffChunkKind, type DiffChunkMetric } from './diffChunks';
import { countSourceLines } from './textFormat';

/** Rows where the inline tint conveys more information than the row tint. */
const PARTIAL_CHANGE = 'sf-partial-change';

/** CSS class applied transiently to lines targeted by a change-navigation jump. */
export const JUMP_TARGET_LINE = 'sf-diff-jump-line';

/** Duration in milliseconds before the transient jump arrival highlight clears. */
export const JUMP_HIGHLIGHT_DURATION_MS = 1050;

/** State effect updating or clearing the transient jump arrival highlight range. */
export const setJumpHighlight = StateEffect.define<{ from: number; to: number } | null>();

/** Position anchor tracking the last navigated diff chunk across live working-tree edits. */
export interface ActiveChunkAnchor {
  /** Which comparison document holds the anchored offset. */
  side: 'a' | 'b';
  /** Character offset inside that document (mapped through B edits when side === 'b'). */
  pos: number;
}

/** State effect storing or clearing the active navigated chunk anchor. */
export const setActiveChunkAnchor = StateEffect.define<ActiveChunkAnchor | null>();

/** Normalized interpretation of a merge chunk shared by measurement, tooltips, and activation. */
export interface DescribedDiffChunk {
  /** Semantic change kind (pure addition, pure deletion, or mixed modification). */
  kind: DiffChunkKind;
  /** Whether baseline document A contains real changed lines for this chunk. */
  hasA: boolean;
  /** Whether target document B contains real changed lines for this chunk. */
  hasB: boolean;
  /** Start offset in document A (clamped to valid document bounds). */
  fromA: number;
  /** Inclusive end offset in document A (excluding phantom trailing empty lines). */
  endA: number;
  /** Start offset in document B (clamped to valid document bounds). */
  fromB: number;
  /** Inclusive end offset in document B (excluding phantom trailing empty lines). */
  endB: number;
  /** 1-based representative start line (B for add/mod, A for del). */
  startLine: number;
  /** 1-based inclusive representative end line. */
  endLine: number;
}

/** Line decoration shared by both sides of the comparison. */
const partialLine = Decoration.line({ class: PARTIAL_CHANGE });

/** Line decoration applied briefly to lines reached via change navigation. */
const jumpTargetLine = Decoration.line({ class: JUMP_TARGET_LINE });

/** Maintains transient line decorations highlighting a chunk reached via jump navigation. */
export const jumpHighlightField = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(value, tr) {
    let next = tr.docChanged ? Decoration.none : value;
    for (const effect of tr.effects) {
      if (!effect.is(setJumpHighlight)) continue;
      if (!effect.value) {
        next = Decoration.none;
        continue;
      }
      const { doc } = tr.state;
      const from = Math.max(0, Math.min(effect.value.from, doc.length));
      const to = Math.max(from, Math.min(effect.value.to, doc.length));
      const firstLine = doc.lineAt(from).number;
      const lastLine = doc.lineAt(to).number;
      const builder = new RangeSetBuilder<Decoration>();
      for (let lineNo = firstLine; lineNo <= lastLine; lineNo += 1) {
        const line = doc.line(lineNo);
        builder.add(line.from, line.from, jumpTargetLine);
      }
      next = builder.finish();
    }
    return next;
  },
  provide: (field) => EditorView.decorations.from(field),
});

/** Tracks the last navigated chunk anchor inside an editor view and maps it through live B-side edits. */
export const activeChunkAnchorField = StateField.define<ActiveChunkAnchor | null>({
  create: () => null,
  update(value, tr) {
    let next = value;
    if (next && tr.docChanged && next.side === 'b') {
      next = { side: 'b', pos: tr.changes.mapPos(next.pos, 1) };
    }
    for (const effect of tr.effects) {
      if (effect.is(setActiveChunkAnchor)) next = effect.value;
    }
    return next;
  },
});

/** Clamps a chunk start and end offset so a trailing newline's phantom empty row is excluded. */
function clampSourceRange(doc: Text, from: number, end: number): { from: number; end: number } {
  const realLines = countSourceLines(doc);
  if (realLines <= 0) return { from: 0, end: 0 };
  const maxPos = doc.line(realLines).to;
  const safeFrom = Math.max(0, Math.min(from, maxPos));
  const safeEnd = Math.max(safeFrom, Math.min(end, maxPos));
  return { from: safeFrom, end: safeEnd };
}

/** Detects a single-sided complete trailing line change at EOF when no final newline existed. */
function trailingLineSpan(
  doc: Text,
  absFrom: number,
  absTo: number,
): { from: number; end: number } | null {
  if (
    absTo === doc.length &&
    absFrom + 1 < doc.length &&
    doc.sliceString(absFrom, absFrom + 1) === '\n'
  ) {
    return clampSourceRange(doc, absFrom + 1, doc.length);
  }
  return null;
}

/**
 * Interprets a CodeMirror merge chunk consistently across empty documents, trailing-line
 * additions/deletions without a final newline, and regular inline or multi-line edits.
 */
export function describeDiffChunk(chunk: Chunk, docA: Text, docB: Text): DescribedDiffChunk {
  const clampedA = Math.max(0, Math.min(chunk.fromA, docA.length));
  const clampedB = Math.max(0, Math.min(chunk.fromB, docB.length));
  let hasA = chunk.toA > chunk.fromA;
  let hasB = chunk.toB > chunk.fromB;
  let rangeA = hasA
    ? clampSourceRange(docA, chunk.fromA, chunk.endA)
    : { from: clampedA, end: clampedA };
  let rangeB = hasB
    ? clampSourceRange(docB, chunk.fromB, chunk.endB)
    : { from: clampedB, end: clampedB };

  if (docB.length === 0 && docA.length > 0) {
    hasA = true;
    hasB = false;
    rangeA = clampSourceRange(docA, 0, docA.length);
    rangeB = { from: 0, end: 0 };
  } else if (docA.length === 0 && docB.length > 0) {
    hasA = false;
    hasB = true;
    rangeA = { from: 0, end: 0 };
    rangeB = clampSourceRange(docB, 0, docB.length);
  } else if (chunk.changes.length === 1) {
    const [single] = chunk.changes;
    if (single && single.fromB === single.toB && single.toA > single.fromA) {
      const span = trailingLineSpan(docA, chunk.fromA + single.fromA, chunk.fromA + single.toA);
      if (span) {
        hasA = true;
        hasB = false;
        rangeA = span;
        rangeB = { from: clampedB, end: clampedB };
      }
    } else if (single && single.fromA === single.toA && single.toB > single.fromB) {
      const span = trailingLineSpan(docB, chunk.fromB + single.fromB, chunk.fromB + single.toB);
      if (span) {
        hasA = false;
        hasB = true;
        rangeA = { from: clampedA, end: clampedA };
        rangeB = span;
      }
    }
  }

  const repDoc = hasB ? docB : docA;
  const repRange = hasB ? rangeB : rangeA;
  return {
    kind: classifyDiffChunk(hasA, hasB),
    hasA,
    hasB,
    fromA: rangeA.from,
    endA: rangeA.end,
    fromB: rangeB.from,
    endB: rangeB.end,
    startLine: repDoc.lineAt(repRange.from).number,
    endLine: repDoc.lineAt(repRange.end).number,
  };
}

/** Resolves the current chunk index containing the tracked active anchor, or -1 if no longer present. */
export function resolveActiveChunkIndex(view: EditorView, docA: Text, deletedFile = false): number {
  const anchor = view.state.field(activeChunkAnchorField, false);
  if (!anchor) return -1;
  if (deletedFile) {
    return countSourceLines(view.state.doc) > 0 ? 0 : -1;
  }
  const chunks = getChunks(view.state)?.chunks;
  if (!chunks || chunks.length === 0) return -1;
  const docB = view.state.doc;

  for (let index = 0; index < chunks.length; index += 1) {
    const chunk = chunks[index];
    if (!chunk) continue;
    const desc = describeDiffChunk(chunk, docA, docB);
    if (anchor.side === 'b' && desc.hasB) {
      if (anchor.pos >= desc.fromB && anchor.pos <= desc.endB) return index;
    } else if (anchor.side === 'a' && desc.hasA) {
      if (anchor.pos >= desc.fromA && anchor.pos <= desc.endA) return index;
    }
  }
  return -1;
}

/** Computes a view's document vertical offset relative to an optional outer scroll-content origin. */
function getDocOffset(view: EditorView, originTop?: number): number {
  if (originTop === undefined || (originTop === 0 && view.documentTop === 0)) return 0;
  return view.documentTop - originTop;
}

/** Measures the inclusive vertical bounds of a document range inside an EditorView. */
function measureDocRange(
  view: EditorView,
  from: number,
  end: number,
  docOffset: number,
): { top: number; bottom: number } {
  const max = view.state.doc.length;
  const safeFrom = Math.max(0, Math.min(from, max));
  const safeEnd = Math.max(safeFrom, Math.min(end, max));
  const first = view.lineBlockAt(safeFrom);
  const last = view.lineBlockAt(safeEnd);
  return {
    top: docOffset + first.top,
    bottom: docOffset + last.top + Math.max(1, last.height),
  };
}

/** Measures all changed chunks in a side-by-side MergeView relative to originTop. */
export function measureSplitChunkMetrics(
  viewA: EditorView,
  viewB: EditorView,
  originTop?: number,
): DiffChunkMetric[] {
  const merge = getChunks(viewB.state);
  if (!merge || merge.chunks.length === 0) return [];

  const offsetA = getDocOffset(viewA, originTop);
  const offsetB = getDocOffset(viewB, originTop);
  const docA = viewA.state.doc;
  const docB = viewB.state.doc;
  const metrics: DiffChunkMetric[] = [];

  for (const chunk of merge.chunks) {
    const desc = describeDiffChunk(chunk, docA, docB);

    // Combine A and B bounds for modifications so unequal deleted/added spans measure accurately.
    let top: number;
    let bottom: number;
    if (desc.hasA && desc.hasB) {
      const boundsA = measureDocRange(viewA, desc.fromA, desc.endA, offsetA);
      const boundsB = measureDocRange(viewB, desc.fromB, desc.endB, offsetB);
      top = Math.min(boundsA.top, boundsB.top);
      bottom = Math.max(boundsA.bottom, boundsB.bottom);
    } else if (desc.hasB) {
      ({ top, bottom } = measureDocRange(viewB, desc.fromB, desc.endB, offsetB));
    } else {
      ({ top, bottom } = measureDocRange(viewA, desc.fromA, desc.endA, offsetA));
    }

    metrics.push({
      kind: desc.kind,
      startLine: desc.startLine,
      endLine: desc.endLine,
      top,
      height: Math.max(1, bottom - top),
    });
  }
  return metrics;
}

/** Measures all changed chunks in a Unified merge EditorView in CodeMirror's current layout space. */
export function measureUnifiedChunkMetrics(
  view: EditorView,
  originTop?: number,
): DiffChunkMetric[] {
  const merge = getChunks(view.state);
  if (!merge || merge.chunks.length === 0) return [];

  const docA = getOriginalDoc(view.state);
  const docB = view.state.doc;
  const docOffset = getDocOffset(view, originTop);
  const metrics: DiffChunkMetric[] = [];

  for (const chunk of merge.chunks) {
    const desc = describeDiffChunk(chunk, docA, docB);

    let top: number;
    let height: number;
    if (desc.hasB) {
      const bounds = measureDocRange(view, desc.fromB, desc.endB, docOffset);
      top = bounds.top;
      height = Math.max(1, bounds.bottom - bounds.top);
    } else {
      // Pure deletions mount as block widgets attached ahead of chunk.fromB; stay in CM6's current heightMap space.
      const anchorPos = Math.max(0, Math.min(chunk.fromB, docB.length));
      const block = view.lineBlockAt(anchorPos);
      const widgetBlock = Array.isArray(block.type)
        ? block.type.find(
            (part) => part.type === BlockType.WidgetBefore || part.type === BlockType.WidgetAfter,
          )
        : undefined;
      if (widgetBlock) {
        top = docOffset + widgetBlock.top;
        height = Math.max(1, widgetBlock.height);
      } else {
        top = docOffset + block.top;
        height = Math.max(1, block.height);
      }
    }

    metrics.push({
      kind: desc.kind,
      startLine: desc.startLine,
      endLine: desc.endLine,
      top,
      height,
    });
  }
  return metrics;
}

/** Measures a wholly deleted Unified file as one single deletion chunk excluding any phantom final empty row. */
export function measureDeletedFileMetrics(view: EditorView, originTop?: number): DiffChunkMetric[] {
  const { doc } = view.state;
  const lineCount = countSourceLines(doc);
  if (lineCount === 0) return [];
  const docOffset = getDocOffset(view, originTop);
  const endPos = doc.line(lineCount).to;
  const bounds = measureDocRange(view, 0, endPos, docOffset);
  return [
    {
      kind: 'del',
      startLine: 1,
      endLine: lineCount,
      top: bounds.top,
      height: Math.max(view.defaultLineHeight, bounds.bottom - bounds.top),
    },
  ];
}

/** Records the active chunk anchor (and optional arrival pulse) in a side-by-side MergeView without moving caret. */
export function activateSplitChunk(
  viewA: EditorView,
  viewB: EditorView,
  chunkIndex: number,
  pulse: boolean,
): boolean {
  const chunk = getChunks(viewB.state)?.chunks[chunkIndex];
  if (!chunk) return false;
  const desc = describeDiffChunk(chunk, viewA.state.doc, viewB.state.doc);
  const anchor: ActiveChunkAnchor = desc.hasB
    ? { side: 'b', pos: desc.fromB }
    : { side: 'a', pos: desc.fromA };

  const effectsB: StateEffect<unknown>[] = [setActiveChunkAnchor.of(anchor)];
  if (pulse && desc.hasB) effectsB.push(setJumpHighlight.of({ from: desc.fromB, to: desc.endB }));
  viewB.dispatch({ effects: effectsB });

  if (pulse && desc.hasA) {
    viewA.dispatch({ effects: setJumpHighlight.of({ from: desc.fromA, to: desc.endA }) });
  }
  return true;
}

/** Records the active chunk anchor (and optional arrival pulse) in a Unified EditorView without moving caret. */
export function activateUnifiedChunk(
  view: EditorView,
  chunkIndex: number,
  deletedFile: boolean,
  pulse: boolean,
): { activated: boolean; deletedWidgetAnchor?: number } {
  if (deletedFile) {
    const lineCount = countSourceLines(view.state.doc);
    if (chunkIndex !== 0 || lineCount === 0) return { activated: false };
    const effects: StateEffect<unknown>[] = [setActiveChunkAnchor.of({ side: 'a', pos: 0 })];
    if (pulse) {
      effects.push(setJumpHighlight.of({ from: 0, to: view.state.doc.line(lineCount).to }));
    }
    view.dispatch({ effects });
    return { activated: true };
  }

  const chunk = getChunks(view.state)?.chunks[chunkIndex];
  if (!chunk) return { activated: false };
  const docA = getOriginalDoc(view.state);
  const docB = view.state.doc;
  const desc = describeDiffChunk(chunk, docA, docB);
  const anchor: ActiveChunkAnchor = desc.hasB
    ? { side: 'b', pos: desc.fromB }
    : { side: 'a', pos: desc.fromA };
  const effects: StateEffect<unknown>[] = [setActiveChunkAnchor.of(anchor)];
  if (pulse && desc.hasB) effects.push(setJumpHighlight.of({ from: desc.fromB, to: desc.endB }));
  view.dispatch({ effects });

  const widgetAnchor =
    pulse && desc.hasA ? Math.max(0, Math.min(chunk.fromB, docB.length)) : undefined;
  return { activated: true, deletedWidgetAnchor: widgetAnchor };
}

/** Only the first and last lines of a change can contain unchanged text. */
export const partialChanges = EditorView.decorations.of((view) => {
  const merge = getChunks(view.state);
  if (!merge) return Decoration.none;

  const left = merge.side === 'a';
  const { doc } = view.state;
  const lines = new Set<number>();
  for (const chunk of merge.chunks) {
    const start = left ? chunk.fromA : chunk.fromB;
    if (start > view.viewport.to) break;
    if ((left ? chunk.toA : chunk.toB) <= view.viewport.from) continue;

    for (const change of chunk.changes) {
      const from = start + (left ? change.fromA : change.fromB);
      const to = start + (left ? change.toA : change.toB);
      if (from >= to) continue;
      const first = doc.lineAt(from);
      const last = doc.lineAt(to - 1);
      if (from > first.from && from < first.to) lines.add(first.from);
      if (to < last.to) lines.add(last.from);
    }
  }
  return Decoration.set(Array.from(lines, (pos) => partialLine.range(pos)));
});

/** Unified deletions are read-only widgets outside the document decoration ranges. */
function markDeletedLines(view: EditorView) {
  for (const line of view.contentDOM.querySelectorAll('.cm-deletedChunk .cm-deletedLine')) {
    // Syntax highlighting may split one deletion into multiple spans.
    let deleted = 0;
    for (const span of line.querySelectorAll('.cm-deletedText')) {
      deleted += span.textContent.length;
    }
    line.classList.toggle(PARTIAL_CHANGE, deleted > 0 && deleted < line.textContent.length);
  }
}

/** Include the initial widget render as well as refreshed or newly visible chunks. */
export const partialDeletions = ViewPlugin.define((view) => {
  view.requestMeasure({ read: () => undefined, write: () => markDeletedLines(view) });
  return { docViewUpdate: markDeletedLines };
});
