import type { Extension } from '@codemirror/state';
import { type EditorView, lineNumbers } from '@codemirror/view';
import type { LineRange } from './textFormat';

/** A caret provides a launch line; only a nonempty selection adds header copy actions. */
export interface EditorTarget extends LineRange {
  /** Whether the user selected text rather than positioning the caret. */
  selected: boolean;
}

/** Derives the header actions from the same selection as the editor menu. */
export function editorTarget(view: EditorView): EditorTarget {
  return { ...editorLines(view), selected: !view.state.selection.main.empty };
}

/** Inclusive main selection, ignoring an exclusive end at the next line's start. */
export function editorLines(view: EditorView): LineRange {
  const { doc, selection } = view.state;
  const { from, to } = selection.main;
  return { start: doc.lineAt(from).number, end: doc.lineAt(Math.max(from, to - 1)).number };
}

/** Treat line numbers as whole-line selection handles in source and diff editors. */
export const lineSelectionGutter: Extension = lineNumbers({
  domEventHandlers: {
    click(view, block, event) {
      if (!(event instanceof MouseEvent) || event.button !== 0) return false;
      const { doc, selection } = view.state;
      const line = doc.lineAt(block.from);
      const range = editorLines(view);
      // A backward range anchors just after the last selected line.
      const fixed = event.shiftKey
        ? doc.line(selection.main.anchor > selection.main.head ? range.end : range.start)
        : line;
      const after = (to: number) => Math.min(to + 1, doc.length);
      const backward = line.from < fixed.from;
      view.dispatch({
        selection: backward
          ? { anchor: after(fixed.to), head: line.from }
          : { anchor: fixed.from, head: after(line.to) },
        userEvent: 'select.pointer',
      });
      view.focus();
      return true;
    },
  },
});
