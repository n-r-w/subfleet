import { redo, undo } from '@codemirror/commands';
import { Chunk } from '@codemirror/merge';
import { Text } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { type CodeDiffHandle, CodeDiffSurface } from './CodeDiffSurface';
import { describeDiffChunk, JUMP_TARGET_LINE } from './diffHighlights';

describe('CodeDiffSurface', () => {
  // Navigation selects the working range inside folded context, independently of Find.
  it.each(['split', 'unified'] as const)('reveals folded symbol in %s', async (layout) => {
    // Arrange
    const handleRef = createRef<CodeDiffHandle>();
    const lines = Array.from({ length: 30 }, (_, i) => `line ${i}`);
    const props = {
      layout,
      handleRef,
      editable: true,
      lineWrap: false,
      expandUnchanged: false,
      oldDoc: Text.of(['before', ...lines]),
      newDoc: Text.of(['after', ...lines]),
    };
    const { container, rerender } = render(<CodeDiffSurface {...props} />);
    expect(container.querySelector('.cm-collapsedLines')).not.toBeNull();
    // Act
    rerender(
      <CodeDiffSurface
        {...props}
        navigationReveal={{ line: 13, character: 5, end_line: 13, end_character: 7 }}
      />,
    );
    // Assert
    const views = handleRef.current?.getViews();
    const state = (views?.b ?? views?.unified)?.state;
    expect(state?.sliceDoc(state.selection.main.from, state.selection.main.to)).toBe('12');
    expect(container.querySelector('.cm-collapsedLines')).toBeNull();
  });
  // Full lines use only the row tint, even alongside a word replacement.
  it.each(['split', 'unified'] as const)(
    'emphasizes only partial changes in %s',
    async (layout) => {
      // Arrange
      const oldDoc = Text.of(['removed entirely', 'context', 'return oldValue;', 'end']);
      const newDoc = Text.of(['context', 'return newValue;', 'end', 'added entirely']);

      // Act
      const { container } = render(
        <CodeDiffSurface
          oldDoc={oldDoc}
          newDoc={newDoc}
          layout={layout}
          editable={false}
          lineWrap
          expandUnchanged
        />,
      );

      // Assert
      await vi.waitFor(() => {
        const partial = container.querySelectorAll('.sf-partial-change');
        expect(Array.from(partial, (line) => line.textContent)).toEqual([
          'return oldValue;',
          'return newValue;',
        ]);
      });
    },
  );
  // Repeated signature fragments in inserted or deleted statements are not inline matches.
  it.each([
    ['split', false],
    ['unified', false],
    ['split', true],
    ['unified', true],
  ] as const)('pairs only corresponding lines in %s (reverse: %s)', async (layout, reverse) => {
    // Arrange
    const before = '\tappendTurn := func(ctx context.Context, delta string) (string, error) {';
    const after = '\tgenerate := func(ctx context.Context, input string) (string, error) {';
    const block = [
      after,
      '\t\tturnArgs := args',
      '\t\tif cacheable {',
      "\t\t\t// Keep Pi's cache key but isolate session discovery from every previous reply.",
      '\t\t\tstore, storeErr := os.MkdirTemp(dir, "turn-")',
      '\t\t\tif storeErr != nil {',
      '\t\t\t\treturn "", fmt.Errorf("prepare Pi draft storage: %w", storeErr)',
      '\t\t\t}',
      '\t\t\tdefer func() {',
      '\t\t\t\tif rmErr := os.RemoveAll(store); rmErr != nil {',
      '\t\t\t\t\tslog.Warn("remove Pi draft storage", "error", rmErr)',
      '\t\t\t\t}',
      '\t\t\t}()',
      '\t\t\tturnArgs = append(slices.Clone(args), shadowSessionDir, store)',
      '\t\t}',
    ];
    const context = ['return answer', '}', 'next function'];

    // Act
    const { container } = render(
      <CodeDiffSurface
        oldDoc={Text.of([...(reverse ? block : [before]), ...context])}
        newDoc={Text.of([...(reverse ? [before] : block), ...context])}
        layout={layout}
        editable={false}
        lineWrap
        expandUnchanged
      />,
    );

    // Assert
    await vi.waitFor(() => {
      const rows = Array.from(container.querySelectorAll('.sf-partial-change'));
      expect(rows.map((row) => row.textContent).sort()).toEqual([before, after].sort());
      for (const row of rows) {
        const words = Array.from(
          row.querySelectorAll('.cm-changedText, .cm-deletedText'),
          (span) => span.textContent,
        ).join('');
        expect(words).toBe(row.textContent === before ? 'appendTurndelta' : 'generateinput');
      }
    });
  });
  // Split keeps baseline A strictly read-only while working-tree B is editable and saves on Ctrl+S.
  it('enforces read-only baseline in Split and preserves undo/redo across Split <-> Unified', () => {
    // Arrange an editable Split diff with an imperative handle.
    const handleRef = createRef<CodeDiffHandle>();
    const onDocChange = vi.fn();
    const onSave = vi.fn();
    const oldDoc = Text.of(['line 1', 'old line', 'line 3']);
    const initialNewDoc = Text.of(['line 1', 'new line', 'line 3']);

    const { rerender } = render(
      <CodeDiffSurface
        oldDoc={oldDoc}
        newDoc={initialNewDoc}
        newName="file.ts"
        editable
        layout="split"
        lineWrap={false}
        expandUnchanged={false}
        onDocChange={onDocChange}
        onSave={onSave}
        handleRef={handleRef}
      />,
    );

    const splitViews = handleRef.current?.getViews();
    const viewA = splitViews?.a;
    const viewB = splitViews?.b;
    if (!viewA || !viewB) throw new Error('Expected Split MergeView A and B views');
    expect(viewA.state.readOnly).toBe(true);
    expect(viewB.state.readOnly).toBe(false);

    // Act: edit the working-tree side B, press Ctrl+S, then switch layout to Unified.
    act(() => {
      viewB.dispatch({
        changes: { from: 7, to: 15, insert: 'edited line' },
      });
    });
    const editedDoc = viewB.state.doc;
    expect(editedDoc.toString()).toBe('line 1\nedited line\nline 3');
    fireEvent.keyDown(viewB.contentDOM, { key: 's', ctrlKey: true });
    expect(onSave).toHaveBeenCalledOnce();

    rerender(
      <CodeDiffSurface
        oldDoc={oldDoc}
        newDoc={editedDoc}
        newName="file.ts"
        editable
        layout="unified"
        lineWrap={false}
        expandUnchanged={false}
        onDocChange={onDocChange}
        onSave={onSave}
        handleRef={handleRef}
      />,
    );

    // Assert: Unified view kept the edited doc AND can undo back to initialNewDoc and redo.
    const unifiedView = handleRef.current?.getViews().unified;
    if (!unifiedView) throw new Error('Expected Unified EditorView');
    expect(unifiedView.state.doc.toString()).toBe('line 1\nedited line\nline 3');

    act(() => {
      expect(undo(unifiedView)).toBe(true);
    });
    expect(unifiedView.state.doc.toString()).toBe('line 1\nnew line\nline 3');

    act(() => {
      expect(redo(unifiedView)).toBe(true);
    });
    expect(unifiedView.state.doc.toString()).toBe('line 1\nedited line\nline 3');
  });

  // Read-only diffs and wholly deleted files in Unified stay strictly non-editable.
  it('keeps non-working-tree diffs and deleted files strictly read-only', () => {
    // Arrange a read-only deleted file in Unified mode.
    const handleRef = createRef<CodeDiffHandle>();
    const oldDoc = Text.of(['deleted 1', 'deleted 2']);
    const { container } = render(
      <CodeDiffSurface
        oldDoc={oldDoc}
        newDoc={Text.of([''])}
        oldName="gone.go"
        editable={false}
        layout="unified"
        deletedFile
        lineWrap
        expandUnchanged
        handleRef={handleRef}
      />,
    );

    // Assert single virtualized read-only EditorView renders oldDoc with deleted styling.
    const view = handleRef.current?.getViews().unified;
    expect(view?.state.readOnly).toBe(true);
    expect(view?.state.doc.toString()).toBe('deleted 1\ndeleted 2');
    expect(container.querySelector('.sf-cm-deleted-file')).not.toBeNull();
  });

  // Toggling Word wrap and Expand/Collapse updates observable wrap and context visibility in place.
  it('updates Word wrap and Expand/Collapse in place without losing the mounted EditorView', () => {
    // Arrange a Unified diff with enough unchanged lines to collapse.
    const handleRef = createRef<CodeDiffHandle>();
    const lines = Array.from({ length: 20 }, (_, i) => `row ${i + 1}`);
    const oldDoc = Text.of(lines);
    const newLines = [...lines];
    newLines[0] = 'row 1 changed';
    const newDoc = Text.of(newLines);

    const { container, rerender } = render(
      <CodeDiffSurface
        oldDoc={oldDoc}
        newDoc={newDoc}
        editable
        layout="unified"
        lineWrap={false}
        expandUnchanged={false}
        handleRef={handleRef}
      />,
    );
    const initialView = handleRef.current?.getViews().unified;
    expect(container.querySelector('.cm-content')).not.toHaveClass('cm-lineWrapping');
    expect(container.querySelector('.cm-collapsedLines')).not.toBeNull();
    expect(container.textContent).not.toContain('row 10');

    // Act by toggling both wrap and expandUnchanged.
    rerender(
      <CodeDiffSurface
        oldDoc={oldDoc}
        newDoc={newDoc}
        editable
        layout="unified"
        lineWrap
        expandUnchanged
        handleRef={handleRef}
      />,
    );

    // Assert the exact same EditorView remained mounted and both wrap and unchanged context updated.
    expect(handleRef.current?.getViews().unified).toBe(initialView);
    expect(container.querySelector('.cm-content')).toHaveClass('cm-lineWrapping');
    expect(container.querySelector('.cm-collapsedLines')).toBeNull();
    expect(container.textContent).toContain('row 10');
  });

  // Read-only diff panes sync updated newDoc in both Split and Unified without externalSyncVersion bumps.
  it('syncs updated newDoc on read-only diff panes in Split and Unified layouts', () => {
    // Arrange a read-only Split diff without externalSyncVersion.
    const handleRef = createRef<CodeDiffHandle>();
    const oldDoc = Text.of(['base']);
    const firstNew = Text.of(['first']);
    const secondNew = Text.of(['second']);

    const { rerender } = render(
      <CodeDiffSurface
        oldDoc={oldDoc}
        newDoc={firstNew}
        editable={false}
        layout="split"
        lineWrap={false}
        expandUnchanged={false}
        handleRef={handleRef}
      />,
    );
    expect(handleRef.current?.getViews().b?.state.doc.toString()).toBe('first');

    // Act: update newDoc in Split without changing externalSyncVersion.
    rerender(
      <CodeDiffSurface
        oldDoc={oldDoc}
        newDoc={secondNew}
        editable={false}
        layout="split"
        lineWrap={false}
        expandUnchanged={false}
        handleRef={handleRef}
      />,
    );

    // Assert Split pane B synced to the updated document.
    expect(handleRef.current?.getViews().b?.state.doc.toString()).toBe('second');

    // Act: switch to Unified and update newDoc again without changing externalSyncVersion.
    rerender(
      <CodeDiffSurface
        oldDoc={oldDoc}
        newDoc={Text.of(['third'])}
        editable={false}
        layout="unified"
        lineWrap={false}
        expandUnchanged={false}
        handleRef={handleRef}
      />,
    );

    // Assert Unified view synced to the third document.
    expect(handleRef.current?.getViews().unified?.state.doc.toString()).toBe('third');
  });

  // Only a changed comparison, not scrolling to a match, invalidates the ruler.
  it('updates the unified ruler when only the baseline changes', () => {
    // Arrange
    const handleRef = createRef<CodeDiffHandle>();
    const onLayoutChange = vi.fn();
    const props = {
      handleRef,
      onLayoutChange,
      newDoc: Text.of(['working']),
      editable: false,
      layout: 'unified' as const,
      lineWrap: false,
      expandUnchanged: true,
    };
    const { rerender } = render(<CodeDiffSurface {...props} oldDoc={Text.of(['base'])} />);
    onLayoutChange.mockClear();

    // Act and assert: revealing a visible match leaves the ruler stable.
    act(() => handleRef.current?.revealMatch({ side: 'unified', from: 0, to: 4 }));
    expect(onLayoutChange).not.toHaveBeenCalled();

    // Act and assert: a new baseline can remove the last change without editing the working file.
    rerender(<CodeDiffSurface {...props} oldDoc={props.newDoc} />);
    expect(onLayoutChange).toHaveBeenCalled();
  });

  // Exposes classified add, mod, and del chunk metrics and highlights targeted chunks without moving caret.
  it.each(['split', 'unified'] as const)(
    'reports chunk metrics and highlights targeted chunks in %s layout without moving caret',
    (layout) => {
      // Arrange a multi-chunk diff containing pure addition, modification, and pure deletion.
      const handleRef = createRef<CodeDiffHandle>();
      const oldDoc = Text.of([
        'line 1',
        'line 2',
        'line 3',
        'old mod',
        'line 5',
        'line 6',
        'deleted line',
        'line 8',
      ]);
      const newDoc = Text.of([
        'line 1',
        'added line',
        'line 2',
        'line 3',
        'new mod',
        'line 5',
        'line 6',
        'line 8',
      ]);

      const { container } = render(
        <CodeDiffSurface
          oldDoc={oldDoc}
          newDoc={newDoc}
          editable={false}
          layout={layout}
          lineWrap={false}
          expandUnchanged
          handleRef={handleRef}
        />,
      );

      // Act & Assert: chunk metrics classify all three hunks in order with accurate line spans.
      const metrics = handleRef.current?.getChunkMetrics() ?? [];
      expect(metrics.map(({ kind, startLine, endLine }) => ({ kind, startLine, endLine }))).toEqual(
        [
          { kind: 'add', startLine: 2, endLine: 2 },
          { kind: 'mod', startLine: 5, endLine: 5 },
          { kind: 'del', startLine: 7, endLine: 7 },
        ],
      );
      const [addMetric, modMetric, delMetric] = metrics;
      if (!addMetric || !modMetric || !delMetric) throw new Error('Expected three chunk metrics');
      expect(modMetric.top).toBeGreaterThan(addMetric.top);
      expect(delMetric.top).toBeGreaterThan(modMetric.top);

      // Act: activate the modification chunk with pulse and confirm caret stays at 0 while target lines highlight.
      const workingView = handleRef.current?.getViews().b ?? handleRef.current?.getViews().unified;
      expect(workingView?.state.selection.main.head).toBe(0);
      act(() => {
        handleRef.current?.activateChunk(1, true);
      });
      const highlighted = Array.from(
        container.querySelectorAll(`.${JUMP_TARGET_LINE}`),
        (el) => el.textContent,
      );
      expect(highlighted).toContain('new mod');
      expect(handleRef.current?.getActiveChunkIndex()).toBe(1);
      expect(workingView?.state.selection.main.head).toBe(0);
    },
  );

  // Classifies empty sides, final newlines, trailing deletions, and inline edits directly via describeDiffChunk.
  it('classifies empty-side, final-newline, trailing-line, and inline diff chunks accurately', () => {
    // Arrange representative edge-case pairs exercised through CodeMirror's Chunk.build.
    const describePair = (oldLines: string[], newLines: string[]) => {
      const docA = Text.of(oldLines);
      const docB = Text.of(newLines);
      return Chunk.build(docA, docB).map((chunk) => {
        const { kind, startLine, endLine } = describeDiffChunk(chunk, docA, docB);
        return { kind, startLine, endLine };
      });
    };

    // Act & Assert
    expect(describePair(['a', 'b'], [''])).toEqual([{ kind: 'del', startLine: 1, endLine: 2 }]);
    expect(describePair(['a', 'b', ''], [''])).toEqual([{ kind: 'del', startLine: 1, endLine: 2 }]);
    expect(describePair([''], ['a', 'b'])).toEqual([{ kind: 'add', startLine: 1, endLine: 2 }]);
    expect(describePair(['a', 'b'], ['a'])).toEqual([{ kind: 'del', startLine: 2, endLine: 2 }]);
    expect(describePair(['a'], ['a', 'b'])).toEqual([{ kind: 'add', startLine: 2, endLine: 2 }]);
    expect(describePair(['return oldValue;'], ['return ;'])).toEqual([
      { kind: 'mod', startLine: 1, endLine: 1 },
    ]);
    expect(describePair(['a'], ['a', ''])).toMatchObject([{ startLine: 1, endLine: 1 }]);
    expect(describePair(['a', ''], ['a'])).toMatchObject([{ startLine: 1, endLine: 1 }]);
  });

  // Reports wholly deleted files identically across Split MergeView and the Unified non-merge path.
  it.each(['split', 'unified'] as const)(
    'measures wholly deleted files without phantom trailing rows in %s layout',
    (layout) => {
      // Arrange a deleted file with trailing LF in the target layout.
      const handleRef = createRef<CodeDiffHandle>();
      render(
        <CodeDiffSurface
          oldDoc={Text.of(['a', 'b', ''])}
          newDoc={Text.of([''])}
          editable={false}
          layout={layout}
          deletedFile
          lineWrap={false}
          expandUnchanged
          handleRef={handleRef}
        />,
      );

      // Assert both layouts classify the whole file as a pure deletion over real lines 1–2.
      expect(handleRef.current?.getChunkMetrics()).toMatchObject([
        { kind: 'del', startLine: 1, endLine: 2 },
      ]);
    },
  );

  // Maps the active chunk anchor through live edits inserted above it and preserves it across layout switches.
  it('preserves active chunk identity across live edits above it and Split <-> Unified switches', () => {
    // Arrange an editable Unified diff with modifications at lines 4, 8, and 12.
    const handleRef = createRef<CodeDiffHandle>();
    const onLayoutChange = vi.fn();
    const baseLines = Array.from({ length: 13 }, (_, idx) => `line ${idx + 1}`);
    const editedLines = [...baseLines];
    editedLines[3] = 'line 4 changed';
    editedLines[7] = 'line 8 changed';
    editedLines[11] = 'line 12 changed';

    const { rerender } = render(
      <CodeDiffSurface
        oldDoc={Text.of(baseLines)}
        newDoc={Text.of(editedLines)}
        editable
        layout="unified"
        lineWrap={false}
        expandUnchanged
        onLayoutChange={onLayoutChange}
        handleRef={handleRef}
      />,
    );

    // Act: select the middle change (line 8 -> index 1), then edit line 1 above it to insert a new chunk.
    act(() => {
      handleRef.current?.activateChunk(1, true);
    });
    expect(handleRef.current?.getActiveChunkIndex()).toBe(1);

    onLayoutChange.mockClear();
    const view = handleRef.current?.getViews().unified;
    if (!view) throw new Error('Expected Unified view');
    act(() => {
      view.dispatch({ changes: { from: 0, to: 6, insert: 'line 1 edited' } });
    });
    const updatedDoc = view.state.doc;

    // Assert: layout callback fired and active chunk shifted cleanly from ordinal 1 to ordinal 2 (still line 8).
    expect(onLayoutChange).toHaveBeenCalled();
    expect(handleRef.current?.getChunkMetrics()).toHaveLength(4);
    expect(handleRef.current?.getActiveChunkIndex()).toBe(2);

    // Act: switch layout to Split and verify active chunk identity stays anchored on chunk 2 (line 8).
    rerender(
      <CodeDiffSurface
        oldDoc={Text.of(baseLines)}
        newDoc={updatedDoc}
        editable
        layout="split"
        lineWrap={false}
        expandUnchanged
        onLayoutChange={onLayoutChange}
        handleRef={handleRef}
      />,
    );
    expect(handleRef.current?.getActiveChunkIndex()).toBe(2);
  });

  // Stepping onto a match inside a collapsed unchanged block automatically uncollapses both Split panes or Unified view.
  it.each(['split', 'unified'] as const)(
    'auto-uncollapses collapsed unchanged lines on revealMatch in %s layout without altering selection',
    (layout) => {
      // Arrange a diff with 20 lines where row 1 changed and rows 5..20 are collapsed.
      const handleRef = createRef<CodeDiffHandle>();
      const lines = Array.from({ length: 20 }, (_, i) => `row ${i + 1} common`);
      const oldDoc = Text.of(lines);
      const newLines = [...lines];
      newLines[0] = 'row 1 edited';
      const newDoc = Text.of(newLines);

      const { container } = render(
        <CodeDiffSurface
          oldDoc={oldDoc}
          newDoc={newDoc}
          editable
          layout={layout}
          lineWrap={false}
          expandUnchanged={false}
          handleRef={handleRef}
        />,
      );
      expect(container.querySelector('.cm-collapsedLines')).not.toBeNull();
      expect(container.textContent).not.toContain('row 12 common');

      // Act by revealing the match on collapsed row 12.
      const row12 = newDoc.line(12);
      const targetSide = layout === 'split' ? 'b' : 'unified';
      const onAfterReveal = vi.fn();
      act(() => {
        handleRef.current?.revealMatch({
          side: targetSide,
          from: row12.from,
          to: row12.to,
          onAfterReveal,
        });
      });

      // Assert the collapsed block expanded cleanly across all panes while keeping cursor at 0.
      expect(container.querySelector('.cm-collapsedLines')).toBeNull();
      expect(container.textContent).toContain('row 12 common');
      const activeView =
        layout === 'split'
          ? handleRef.current?.getViews().b
          : handleRef.current?.getViews().unified;
      expect(activeView?.state.selection.main.from).toBe(0);
    },
  );

  // Unified replacement lines have a composite [WidgetBefore, Text] lineBlock and must NOT trigger fold expansion.
  it('does not treat a Unified replacement line with a deletion widget as a collapsed fold', () => {
    // Arrange a Unified diff with two replacement hunks separated by 30 collapsed unchanged lines.
    const handleRef = createRef<CodeDiffHandle>();
    const onExpandUnchanged = vi.fn();
    const oldLines = Array.from({ length: 34 }, (_, i) => `context ${i + 1}`);
    oldLines[0] = 'old hunk one target';
    oldLines[33] = 'old hunk two target';
    const newLines = [...oldLines];
    newLines[0] = 'new hunk one target';
    newLines[33] = 'new hunk two target';
    const oldDoc = Text.of(oldLines);
    const newDoc = Text.of(newLines);

    const { container } = render(
      <CodeDiffSurface
        oldDoc={oldDoc}
        newDoc={newDoc}
        editable
        layout="unified"
        lineWrap={false}
        expandUnchanged={false}
        onExpandUnchanged={onExpandUnchanged}
        handleRef={handleRef}
      />,
    );
    expect(container.querySelector('.cm-collapsedLines')).not.toBeNull();

    // Act by revealing the visible replacement line on hunk 2 (which has a deletion widget before it).
    const lastLine = newDoc.line(34);
    act(() => {
      handleRef.current?.revealMatch({
        side: 'unified',
        from: lastLine.from,
        to: lastLine.to,
      });
    });

    // Assert unrelated folds stayed collapsed and fallback expansion was never triggered.
    expect(onExpandUnchanged).not.toHaveBeenCalled();
    expect(container.querySelector('.cm-collapsedLines')).not.toBeNull();
  });

  // The sections viewport, not its fixed parent, must reveal a distant deletion.
  it('scrolls the sections viewport to mount a deleted match', () => {
    // Arrange a deletion below the visible scrollport.
    const handleRef = createRef<CodeDiffHandle>();
    const { container } = render(
      <div className="sf-diff-sections">
        <CodeDiffSurface
          oldDoc={Text.of(['removed', 'kept'])}
          newDoc={Text.of(['kept'])}
          editable={false}
          layout="unified"
          lineWrap={false}
          expandUnchanged
          handleRef={handleRef}
        />
      </div>,
    );
    const port = container.firstElementChild;
    const view = handleRef.current?.getViews().unified;
    if (!port || !view) throw Error('Missing unified comparison');
    Object.defineProperties(port, { clientHeight: { value: 300 }, scrollHeight: { value: 1500 } });
    vi.spyOn(port, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 500, 300));
    vi.spyOn(view.contentDOM, 'getBoundingClientRect').mockReturnValue(
      new DOMRect(0, 900, 500, 600),
    );

    // Act
    act(() => handleRef.current?.revealMatch({ side: 'deleted', from: 0, to: 7 }));

    // Assert
    expect(port.scrollTop).toBeGreaterThan(600);
  });

  // Large elided Unified partial deleted blocks (>2,000 lines) open a virtualized original-side view preserving working edits.
  it('reveals elided >2,000-line Unified deleted blocks in a virtualized original view without losing working edits', () => {
    // Arrange a partial deletion of 2,200 lines starting after a nonzero prefix plus a working-tree edit.
    const handleRef = createRef<CodeDiffHandle>();
    const prefix = Array.from({ length: 10 }, (_, i) => `prefix ${i + 1}`);
    const deleted = Array.from({ length: 2200 }, (_, i) =>
      i === 1100 ? 'elidedMiddleNeedle' : `deleted line ${i + 1}`,
    );
    const suffix = ['kept tail line'];
    const oldDoc = Text.of([...prefix, ...deleted, ...suffix]);
    const newDoc = Text.of([...prefix, ...suffix]);
    const onDocChange = vi.fn();
    const dummyExt = [EditorView.contentAttributes.of({ 'data-find-active': 'true' })];
    const onLayoutChange = vi.fn();

    render(
      <CodeDiffSurface
        onLayoutChange={onLayoutChange}
        oldDoc={oldDoc}
        newDoc={newDoc}
        editable
        layout="unified"
        lineWrap={false}
        expandUnchanged={false}
        extensions={dummyExt}
        onDocChange={onDocChange}
        handleRef={handleRef}
      />,
    );
    const unified = handleRef.current?.getViews().unified;
    if (!unified) throw new Error('Expected unified view');
    act(() => {
      unified.dispatch({
        changes: { from: 0, to: 0, insert: '// dirty edit\n' },
        selection: { anchor: 5 },
      });
    });

    // Act by revealing the middle match inside the 2,200-line elided deleted chunk.
    const chunkFromA = oldDoc.line(11).from;
    const chunkEndA = oldDoc.line(2210).to;
    onLayoutChange.mockClear();
    const needleLine = oldDoc.line(1111);
    const onAfterReveal = vi.fn();
    const revealDeleted = () =>
      act(() => {
        handleRef.current?.revealMatch({
          side: 'deleted',
          from: needleLine.from,
          to: needleLine.to,
          chunkFromA,
          chunkEndA,
          chunkFromB: unified.state.doc.line(12).from,
          onAfterReveal,
        });
      });

    revealDeleted();
    // Assert virtualized original reveal pane mounted with oldDoc while working-tree edit and cursor stayed intact.
    const revealRegion = screen.getByRole('region', { name: 'Original deleted lines' });
    expect(revealRegion).toBeVisible();
    expect(handleRef.current?.getViews().originalReveal?.state.doc.toString()).toContain(
      'elidedMiddleNeedle',
    );
    expect(unified.state.doc.toString()).toMatch(/^\/\/ dirty edit\n/);
    expect(unified.state.selection.main.anchor).toBe(5);
    expect(onAfterReveal).toHaveBeenCalled();

    expect(onLayoutChange).toHaveBeenCalled();

    // Act by closing the original pane without triggering another editor scroll.
    onLayoutChange.mockClear();
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    // Assert the overview is notified when the section shrinks again.
    expect(revealRegion).not.toBeInTheDocument();
    expect(onLayoutChange).toHaveBeenCalled();

    // Act by revealing a working-side match while find remains open.
    revealDeleted();
    act(() => {
      handleRef.current?.revealMatch({ side: 'unified', from: 0, to: 5 });
    });
    // Assert returning to the working side also dismisses the original pane.
    expect(screen.queryByRole('region', { name: 'Original deleted lines' })).toBeNull();
  });
});
