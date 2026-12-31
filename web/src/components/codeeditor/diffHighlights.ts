import { getChunks } from '@codemirror/merge';
import { Decoration, EditorView, ViewPlugin } from '@codemirror/view';

/** Rows where the inline tint conveys more information than the row tint. */
const PARTIAL_CHANGE = 'sf-partial-change';

/** Line decoration shared by both sides of the comparison. */
const partialLine = Decoration.line({ class: PARTIAL_CHANGE });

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
