import { redo, undo } from '@codemirror/commands';
import { Text } from '@codemirror/state';
import { act, fireEvent, render } from '@testing-library/react';
import { createRef } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { type CodeDiffHandle, CodeDiffSurface } from './CodeDiffSurface';

describe('CodeDiffSurface', () => {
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
});
