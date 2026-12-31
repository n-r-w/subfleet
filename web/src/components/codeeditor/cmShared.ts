import { defaultKeymap, historyKeymap, indentWithTab } from '@codemirror/commands';
import { bracketMatching, indentOnInput } from '@codemirror/language';
import {
  EditorSelection,
  EditorState,
  type Extension,
  Prec,
  type Text,
  Transaction,
} from '@codemirror/state';
import {
  drawSelection,
  dropCursor,
  EditorView,
  highlightActiveLine,
  highlightActiveLineGutter,
  highlightSpecialChars,
  keymap,
} from '@codemirror/view';
import type { RefObject } from 'react';
import { hasVisibleOverlayPopup } from '../ui/overlayPopup';
import { lineSelectionGutter } from './lineSelection';
import { subfleetCodeThemeExtensions } from './theme';

/** Default CM6 commands without Escape: simplifySelection so popups and FindBar own Escape cleanly. */
const editorDefaultKeymap = defaultKeymap.filter((binding) => binding.key !== 'Escape');

/** Keep non-contenteditable panes reachable by keyboard for selection and context actions. */
const keyboardPane = EditorView.contentAttributes.of({ tabindex: '0' });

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
    keyboardPane,
    EditorState.tabSize.of(4),
    drawSelection(),
    highlightSpecialChars(),
    bracketMatching(),
    ...(readOnlyAffordances
      ? []
      : [dropCursor(), highlightActiveLine(), highlightActiveLineGutter(), indentOnInput()]),
    ...(beforeLineNumbers ?? []),
    lineSelectionGutter,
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
            // Let an open in-view find bar handle Escape on the first keypress instead of only blurring the editor.
            if (view.dom.closest('.sf-find-viewport.sf-has-find')) return false;
            view.contentDOM.blur();
            return true;
          },
        },
      ]),
    ),
    keymap.of([indentWithTab, ...editorDefaultKeymap, ...historyKeymap]),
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

/** Pixel clearance keeping revealed code matches clear of sticky gutters and scrollport edges. */
const CODE_REVEAL_GUTTER_PAD = 12;
const CODE_REVEAL_EDGE_PAD = 16;

/** Options controlling external scrollport alignment when revealing a match inside CodeMirror. */
export interface CodeRevealOptions {
  /** Optional enclosing vertical scroll container (for example, .sf-diff-sections). */
  outerVerticalScroller?: HTMLElement | null;
  /** Optional callback invoked after layout measurement settles. */
  onAfterReveal?: () => void;
}

/**
 * Scrolls a CodeMirror document range into view on both axes without changing editor selection,
 * ensuring clearance past sticky line-number/blame gutters and inside any outer vertical scrollport.
 */
export function revealCodeRange(
  view: EditorView,
  from: number,
  to: number,
  options: CodeRevealOptions = {},
): void {
  const max = view.state.doc.length;
  const start = Math.max(0, Math.min(from, max));
  const end = Math.max(start, Math.min(to, max));
  view.dispatch({
    effects: EditorView.scrollIntoView(EditorSelection.range(start, end), {
      y: 'center',
      yMargin: 36,
      x: 'nearest',
      xMargin: 32,
    }),
  });

  view.requestMeasure({
    read: () => {
      const coords = view.coordsAtPos(start);
      if (!coords) return null;
      const endCoords = end > start ? view.coordsAtPos(end, -1) : coords;
      const splitPane = view.dom.closest<HTMLElement>('.cm-mergeViewEditor');
      const hScroller =
        splitPane && splitPane.scrollWidth > splitPane.clientWidth ? splitPane : view.scrollDOM;
      const hRect = hScroller.getBoundingClientRect();
      const gutterRect = view.dom
        .querySelector<HTMLElement>('.cm-gutters')
        ?.getBoundingClientRect();
      const minLeft =
        Math.max(hRect.left, gutterRect ? gutterRect.right : hRect.left) + CODE_REVEAL_GUTTER_PAD;
      const maxRight = hRect.right - CODE_REVEAL_EDGE_PAD;
      let deltaX = 0;
      if (hScroller.scrollWidth > hScroller.clientWidth) {
        if (coords.left < minLeft) {
          deltaX = coords.left - minLeft;
        } else {
          const rightEdge = endCoords?.right ?? coords.right;
          if (rightEdge > maxRight) {
            deltaX = rightEdge - maxRight;
          }
        }
      }

      let deltaY = 0;
      const outer = options.outerVerticalScroller ?? null;
      if (outer && outer.scrollHeight > outer.clientHeight) {
        const outerRect = outer.getBoundingClientRect();
        const minTop = outerRect.top + CODE_REVEAL_EDGE_PAD;
        const maxBottom = outerRect.bottom - CODE_REVEAL_EDGE_PAD;
        if (coords.top < minTop || coords.bottom > maxBottom) {
          const targetTop = outerRect.top + outerRect.height / 2 - (coords.bottom - coords.top) / 2;
          deltaY = coords.top - targetTop;
        }
      }

      return { hScroller, deltaX, outer, deltaY };
    },
    write: (measurement) => {
      if (measurement) {
        if (measurement.deltaX) measurement.hScroller.scrollLeft += measurement.deltaX;
        if (measurement.outer && measurement.deltaY) {
          measurement.outer.scrollTop += measurement.deltaY;
        }
      }
      options.onAfterReveal?.();
    },
  });
}
