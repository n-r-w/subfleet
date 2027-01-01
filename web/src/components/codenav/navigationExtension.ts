import { syntaxTree } from '@codemirror/language';
import { StateEffect, StateField } from '@codemirror/state';
import { Decoration, EditorView, ViewPlugin } from '@codemirror/view';
import type { CodePosition, TouchReferences } from './types';

/** File suffixes admitted by the navigation engine. */
export const supportedPath = /\.(?:go|py|rs|[mc]?[jt]s|[jt]sx)$/;

/** A symbol under the pointer or keyboard caret. */
export interface SymbolHit {
  /** Logical range in the originating document. */
  range: CodePosition;
  /** Client coordinate for the picker. */
  left: number;
  /** Vertical client coordinate for the picker. */
  top: number;
}

/** Keep hover and context actions on the actual glyph, not nearby whitespace or widgets. */
export function symbolAt(
  view: EditorView,
  event: MouseEvent | KeyboardEvent,
  offset?: number,
): SymbolHit | undefined {
  const { state } = view;
  const keyboard = event instanceof KeyboardEvent;
  let pos = offset ?? state.selection.main.head;
  if (!keyboard) {
    if (
      !(event.target instanceof Element) ||
      event.target.closest('a[href],.cm-deletedChunk,.cm-collapsedLines') ||
      !view.contentDOM.contains(event.target)
    )
      return;
    if (offset === undefined) {
      const point = view.posAndSideAtCoords({ x: event.clientX, y: event.clientY });
      if (!point) return;
      pos = point.pos - (point.assoc < 0 ? 1 : 0);
    }
    if (pos < 0 || pos >= state.doc.length) return;
    const rect = view.coordsForChar(pos);
    if (
      rect &&
      (event.clientX < rect.left ||
        event.clientX >= rect.right ||
        event.clientY < rect.top ||
        event.clientY >= rect.bottom)
    )
      return;
  }
  const line = state.doc.lineAt(pos);
  const column = pos - line.from;
  // Identifier boundaries are local; semantic resolution always belongs to the daemon.
  for (const match of line.text.matchAll(/[$_\p{ID_Start}][$\p{ID_Continue}]*/gu)) {
    const character = match.index;
    if (character > column) break;
    const end = character + match[0].length;
    if (column > end || (!keyboard && column === end)) continue;
    const node = syntaxTree(state).resolveInner(line.from + character, 1);
    if (/Comment|String|RegExp/.test(node.name)) return;
    const caret = keyboard ? view.coordsAtPos(pos) : null;
    return {
      range: { line: line.number - 1, character, end_line: line.number - 1, end_character: end },
      left: keyboard ? (caret?.left ?? 0) : event.clientX,
      top: keyboard ? (caret?.bottom ?? 0) : event.clientY,
    };
  }
}

/** Update only the transient underline, outside document history. */
const underline = StateEffect.define<CodePosition | undefined>();
/** A tapped identifier belongs to one source revision, independently of native text selection. */
export function touchReferenceExtension(
  publish: (action: TouchReferences) => void,
  search: (view: EditorView, hit: SymbolHit) => void,
) {
  const tap = StateEffect.define<SymbolHit | undefined>();
  const target = StateField.define<SymbolHit | undefined>({
    create: () => undefined,
    update(previous, tr) {
      for (const effect of tr.effects) if (effect.is(tap)) return effect.value;
      return tr.docChanged || tr.selection ? undefined : previous;
    },
  });
  let touch = false;
  return [
    target,
    EditorView.decorations.compute([target], (state) => {
      const range = state.field(target)?.range;
      if (!range) return Decoration.none;
      const start = state.doc.line(range.line + 1).from;
      return Decoration.set(
        Decoration.mark({ class: 'sf-symbol-touch' }).range(
          start + range.character,
          start + range.end_character,
        ),
      );
    }),
    EditorView.domEventObservers({
      pointerdown(event) {
        touch = event.pointerType === 'touch';
      },
      click(event, view) {
        if (!touch) return;
        touch = false;
        // Keep native range selection intact. A read-only view may not move its own caret.
        if (!view.state.selection.main.empty) return;
        const point = view.posAndSideAtCoords({ x: event.clientX, y: event.clientY });
        const hit = point
          ? symbolAt(view, event, point.pos - (point.assoc < 0 ? 1 : 0))
          : undefined;
        view.dispatch({
          selection: hit && point ? { anchor: point.pos } : undefined,
          effects: tap.of(hit),
        });
      },
    }),
    EditorView.updateListener.of((update) => {
      const { view } = update;
      const hit = update.state.field(target);
      if (hit !== update.startState.field(target, false))
        publish(hit ? { open: () => search(view, hit) } : {});
    }),
    EditorView.theme({
      '.sf-symbol-touch': {
        color: 'var(--sf-link)',
        outline: '1px solid var(--sf-link)',
        borderRadius: '2px',
      },
    }),
  ];
}

/** Pointer feedback uses a CM mark so it follows wrapped text. */
const hover = StateField.define({
  create: () => Decoration.none,
  update(value, tr) {
    if (tr.docChanged) return Decoration.none;
    for (const effect of tr.effects) {
      if (!effect.is(underline)) continue;
      const range = effect.value;
      if (!range) return Decoration.none;
      const start = tr.state.doc.line(range.line + 1).from;
      return Decoration.set(
        Decoration.mark({ class: 'sf-symbol-link' }).range(
          start + range.character,
          start + range.end_character,
        ),
      );
    }
    return value;
  },
  provide: (field) => EditorView.decorations.from(field),
});

/** Install only on the current document, separately from Find and historical views. */
export function navigationExtension(
  enabled: () => boolean,
  open: (view: EditorView, hit: SymbolHit) => void,
  cancel: () => void,
) {
  let pointer: MouseEvent | undefined;
  function clear(view: EditorView) {
    pointer = undefined;
    if (view.state.field(hover).size) view.dispatch({ effects: underline.of(undefined) });
  }
  function hit(event: MouseEvent, view: EditorView) {
    if (enabled() && (event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey)
      return symbolAt(view, event);
  }
  return [
    hover,
    ViewPlugin.define((view) => {
      const reset = () => clear(view);
      function modifier(event: KeyboardEvent) {
        if (!pointer || !(event.key === 'Control' || event.key === 'Meta')) return;
        const symbol =
          enabled() && (event.ctrlKey || event.metaKey) ? symbolAt(view, pointer) : undefined;
        view.dispatch({ effects: underline.of(symbol?.range) });
      }
      window.addEventListener('keydown', modifier);
      window.addEventListener('keyup', modifier);
      window.addEventListener('blur', reset);
      return {
        destroy() {
          window.removeEventListener('keydown', modifier);
          window.removeEventListener('keyup', modifier);
          window.removeEventListener('blur', reset);
          pointer = undefined;
          cancel();
        },
      };
    }),
    EditorView.domEventHandlers({
      mousemove(event, view) {
        pointer = event;
        const symbol = hit(event, view);
        if (symbol || view.state.field(hover).size)
          view.dispatch({ effects: underline.of(symbol?.range) });
      },
      mouseleave(_event, view) {
        clear(view);
      },
      mousedown(event, view) {
        // Do not let CM add a second caret before the modified click.
        return event.button === 0 && !!hit(event, view);
      },
      click(event, view) {
        if (event.button !== 0) return false;
        const symbol = hit(event, view);
        if (!symbol) return false;
        open(view, symbol);
        return true;
      },
    }),
    EditorView.updateListener.of((update) => {
      if (update.docChanged) cancel();
    }),
    EditorView.domEventObservers({
      scroll(_event, view) {
        clear(view);
      },
    }),
    EditorView.theme({
      '.sf-symbol-link': {
        cursor: 'pointer',
        textDecoration: 'underline',
        color: 'var(--sf-link)',
      },
    }),
  ];
}

/** Select and reveal one logical destination without replacing the mounted document. */
export function selectSymbol(
  view: EditorView,
  range: CodePosition,
  reveal: (from: number, to: number) => void,
) {
  const doc = view.state.doc;
  if (range.end_line >= doc.lines) return;
  const first = doc.line(range.line + 1),
    last = doc.line(range.end_line + 1);
  const anchor = Math.min(first.to, first.from + range.character),
    head = Math.min(last.to, last.from + range.end_character);
  view.dispatch({ selection: { anchor, head } });
  reveal(anchor, head);
  view.focus();
}
