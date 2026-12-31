import { defaultKeymap, historyKeymap, indentWithTab } from '@codemirror/commands';
import { bracketMatching, indentOnInput } from '@codemirror/language';
import { EditorState, type Extension, Prec, type Text, Transaction } from '@codemirror/state';
import {
  drawSelection,
  dropCursor,
  EditorView,
  highlightActiveLine,
  highlightActiveLineGutter,
  highlightSpecialChars,
  keymap,
  lineNumbers,
} from '@codemirror/view';
import type { RefObject } from 'react';
import { hasVisibleOverlayPopup } from '../ui/overlayPopup';
import { subfleetCodeThemeExtensions } from './theme';

/** Configuration for shared CodeMirror 6 core extensions across source and diff surfaces. */
export interface BaseEditorExtensionsOptions {
  /** When true, omits editing-only affordances (drop cursor, active line highlight, indentOnInput). */
  readOnlyAffordances?: boolean;
  /** When true, Mod-s invokes onSaveRef and consumes the key event; otherwise returns false. */
  handleSaveShortcut: boolean;
  /** Latest save handler triggered by Mod-s when handleSaveShortcut is enabled. */
  onSaveRef: RefObject<(() => void) | undefined>;
  /** Optional extensions placed immediately before lineNumbers() (for example, Git blame gutter). */
  beforeLineNumbers?: readonly Extension[];
}

/** Builds paired readOnly and editable CodeMirror 6 extensions for an initial state or compartment. */
export function editableExtensions(editable: boolean): Extension[] {
  return [EditorState.readOnly.of(!editable), EditorView.editable.of(editable)];
}

/** Builds shared theme, gutter, editing affordances, and keymap precedence for CM6 surfaces. */
export function createBaseEditorExtensions({
  readOnlyAffordances = false,
  handleSaveShortcut,
  onSaveRef,
  beforeLineNumbers,
}: BaseEditorExtensionsOptions): Extension[] {
  return [
    subfleetCodeThemeExtensions,
    EditorState.tabSize.of(4),
    drawSelection(),
    highlightSpecialChars(),
    bracketMatching(),
    ...(readOnlyAffordances
      ? []
      : [dropCursor(), highlightActiveLine(), highlightActiveLineGutter(), indentOnInput()]),
    ...(beforeLineNumbers ?? []),
    lineNumbers(),
    Prec.high(
      keymap.of([
        {
          key: 'Mod-s',
          preventDefault: true,
          run: () => {
            if (!handleSaveShortcut) return false;
            onSaveRef.current?.();
            return true;
          },
        },
        {
          key: 'Escape',
          run: (view) => {
            if (hasVisibleOverlayPopup()) return false;
            view.contentDOM.blur();
            return true;
          },
        },
      ]),
    ),
    keymap.of([indentWithTab, ...defaultKeymap, ...historyKeymap]),
  ];
}

/**
 * Replaces a mounted EditorView's document without recording undo history, clamping the main
 * selection to the new document length. Returns true when a replacement transaction was dispatched.
 */
export function replaceViewDoc(view: EditorView, nextDoc: Text): boolean {
  if (view.state.doc.eq(nextDoc)) return false;
  const max = nextDoc.length;
  const anchor = Math.min(view.state.selection.main.anchor, max);
  const head = Math.min(view.state.selection.main.head, max);
  view.dispatch({
    changes: { from: 0, to: view.state.doc.length, insert: nextDoc },
    selection: { anchor, head },
    annotations: Transaction.addToHistory.of(false),
  });
  return true;
}
