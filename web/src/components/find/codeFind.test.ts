import { MergeView, unifiedMergeView } from '@codemirror/merge';
import { Compartment, EditorState, Text } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import { describe, expect, it, vi } from 'vitest';
import {
  applyCodeFindPaint,
  collectUnifiedDeletedHighlightRanges,
  createCodeFindPlugin,
  scanDiffViewMatches,
  scanSourceMatches,
} from './codeFind';
import { compileLiteralPattern } from './domFind';

describe('codeFind', () => {
  // Scans a complete multi-thousand-line document without pagination and updates marks via ViewPlugin without rescanning on Word wrap.
  it('scans full virtualized documents, paints two-tier marks, and separates wrap repaints from doc rescans', () => {
    // Arrange a 3,000-line document with matches near top and bottom plus a wrap compartment.
    const lines = Array.from({ length: 3000 }, (_, i) =>
      i === 2 || i === 2500 ? `line ${i + 1} needle token` : `line ${i + 1} filler`,
    );
    const doc = Text.of(lines);
    const pattern = compileLiteralPattern('needle');
    if (!pattern) throw new Error('Expected pattern');

    const onContentChange = vi.fn();
    const wrapCompartment = new Compartment();
    const host = document.createElement('div');
    document.body.appendChild(host);
    const view = new EditorView({
      parent: host,
      state: EditorState.create({
        doc,
        extensions: [wrapCompartment.of([]), createCodeFindPlugin({ onContentChange })],
      }),
    });

    try {
      // Act: scan full doc and apply paint spec highlighting the first match as active.
      const index = scanSourceMatches(view.state.doc, pattern);
      expect(index.count).toBe(2);
      const firstFrom = index.offsets[0];
      const firstTo = index.offsets[1];
      if (firstFrom === undefined || firstTo === undefined) throw new Error('Expected offsets');
      applyCodeFindPaint(view, { pattern, activeRange: { from: firstFrom, to: firstTo } });

      // Assert the visible active match received .sf-cm-find-active.
      expect(host.querySelectorAll('.sf-cm-find-active')).toHaveLength(1);
      expect(host.querySelector('.sf-cm-find-active')).toHaveTextContent('needle');

      // Act: toggle Word wrap (layout reconfigure only).
      view.dispatch({ effects: wrapCompartment.reconfigure(EditorView.lineWrapping) });
      // Assert Word wrap did NOT trigger a content rescan callback while preserving visible marks.
      expect(onContentChange).not.toHaveBeenCalled();
      expect(host.querySelectorAll('.sf-cm-find-active')).toHaveLength(1);

      // Act: edit the document live to insert a new occurrence.
      view.dispatch({ changes: { from: 0, to: 0, insert: 'needle ' } });
      expect(onContentChange).toHaveBeenCalledOnce();
      expect(scanSourceMatches(view.state.doc, pattern).count).toBe(3);
    } finally {
      view.destroy();
      host.remove();
    }
  });

  // Deduplicates unchanged context in Split mode, interleaves deletions/insertions in visual order, and matches Unified counts.
  it('scans Split and Unified diffs identically without double-counting unchanged context and paints Unified deleted widgets', () => {
    // Arrange old and new docs with unchanged, deleted, and inserted occurrences of "alpha".
    const oldDoc = Text.of(['unchanged alpha', 'removed alpha', 'tail context', 'end alpha']);
    const newDoc = Text.of(['unchanged alpha', 'added alpha', 'tail context', 'end alpha']);
    const pattern = compileLiteralPattern('alpha');
    if (!pattern) throw new Error('Expected pattern');

    const splitHost = document.createElement('div');
    const unifiedHost = document.createElement('div');
    document.body.append(splitHost, unifiedHost);

    const merge = new MergeView({
      parent: splitHost,
      a: { doc: oldDoc, extensions: [createCodeFindPlugin()] },
      b: { doc: newDoc, extensions: [createCodeFindPlugin()] },
    });
    const unified = new EditorView({
      parent: unifiedHost,
      state: EditorState.create({
        doc: newDoc,
        extensions: [
          unifiedMergeView({ original: oldDoc, mergeControls: false }),
          createCodeFindPlugin(),
        ],
      }),
    });

    try {
      // Act by scanning both layouts.
      const splitMatches = scanDiffViewMatches({ a: merge.a, b: merge.b }, pattern);
      const unifiedMatches = scanDiffViewMatches({ unified }, pattern);

      // Assert identical deduplicated count (4: unchanged + removed + added + end, never 6) in visual order.
      expect(splitMatches.map((m) => m.side)).toEqual(['b', 'a', 'b', 'b']);
      expect(unifiedMatches.map((m) => m.side)).toEqual([
        'unified',
        'deleted',
        'unified',
        'unified',
      ]);

      // Assert Unified deleted-chunk DOM widget ranges separate active vs non-active matches cleanly.
      const deletedHit = unifiedMatches[1];
      const deletedRanges = collectUnifiedDeletedHighlightRanges(unified, pattern, deletedHit);
      expect(deletedRanges.active).toHaveLength(1);
      expect(deletedRanges.active[0]?.toString()).toBe('alpha');
      expect(deletedRanges.matches).toHaveLength(0);
    } finally {
      merge.destroy();
      unified.destroy();
      splitHost.remove();
      unifiedHost.remove();
    }
  });

  // Bounds ViewPlugin decorations strictly to CM6 visibleRanges on a huge single minified line and matches literal \n cleanly.
  it('bounds decorations on a long single line to visibleRanges and scans literal backslash-n accurately', () => {
    // Arrange a 40,000-character single line with dense hits and a mocked narrow visibleRanges slice.
    const longLine = `${'ab '.repeat(13000)}literal\\nend`;
    const doc = Text.of([longLine]);
    const densePattern = compileLiteralPattern('ab');
    const literalEscPattern = compileLiteralPattern('\\n');
    if (!densePattern || !literalEscPattern) throw new Error('Expected patterns');

    const host = document.createElement('div');
    document.body.appendChild(host);
    const view = new EditorView({
      parent: host,
      state: EditorState.create({
        doc,
        extensions: [createCodeFindPlugin()],
      }),
    });

    try {
      // Act by indexing all 13,000 occurrences while restricting CM6 visibleRanges to [0, 90).
      const index = scanSourceMatches(view.state.doc, densePattern);
      expect(index.count).toBe(13000);
      expect(scanSourceMatches(view.state.doc, literalEscPattern).count).toBe(1);

      vi.spyOn(view, 'visibleRanges', 'get').mockReturnValue([{ from: 0, to: 90 }]);
      const activeFrom = index.offsets[10000 * 2];
      const activeTo = index.offsets[10000 * 2 + 1];
      if (activeFrom === undefined || activeTo === undefined) throw new Error('Expected offsets');
      applyCodeFindPaint(view, {
        pattern: densePattern,
        activeRange: { from: activeFrom, to: activeTo },
        offsets: index.offsets,
      });

      // Assert only the 30 visible hits in [0, 90) were decorated instead of all 13,000.
      const decoratedMatches = host.querySelectorAll('.sf-cm-find-match');
      expect(decoratedMatches.length).toBeLessThanOrEqual(31);
      expect(decoratedMatches.length).toBeGreaterThanOrEqual(29);
    } finally {
      vi.restoreAllMocks();
      view.destroy();
      host.remove();
    }
  });
});
