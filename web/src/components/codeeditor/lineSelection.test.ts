import { EditorView } from '@codemirror/view';
import { expect, it } from 'vitest';
import { editorLines, lineSelectionGutter } from './lineSelection';

// Reversed and collapsed ranges interpret the same line boundary differently.
it('excludes the trailing line boundary even for reversed selections but keeps a caret there', () => {
  // Arrange
  const view = new EditorView({ doc: 'a\nb\nc', selection: { anchor: 4, head: 1 } });
  // Act and assert
  expect(editorLines(view)).toEqual({ start: 1, end: 2 });
  view.dispatch({ selection: { anchor: 4 } });
  expect(editorLines(view)).toEqual({ start: 3, end: 3 });
  view.destroy();
});

// A backward gutter gesture includes both the anchor and clicked lines.
it('extends a whole-line selection back from the active line with Shift', () => {
  // Arrange
  const view = new EditorView({
    parent: document.body,
    doc: 'a\nb\nc',
    selection: { anchor: 4 },
    extensions: [lineSelectionGutter],
  });
  const first = view.dom.querySelector('.cm-lineNumbers .cm-gutterElement:not([style*="hidden"])');
  // Act
  first?.dispatchEvent(new MouseEvent('click', { bubbles: true, shiftKey: true }));
  // Assert
  expect(view.state.sliceDoc(view.state.selection.main.from, view.state.selection.main.to)).toBe(
    'a\nb\nc',
  );
  view.destroy();
});
