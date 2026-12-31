import { CopyOutlined } from '@ant-design/icons';
import { history } from '@codemirror/commands';
import {
  Compartment,
  EditorState,
  type Extension,
  StateEffect,
  StateField,
  type Text,
} from '@codemirror/state';
import { Decoration, type DecorationSet, EditorView } from '@codemirror/view';
import {
  type RefObject,
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { type ReferenceActionsProps, useReferenceActions } from '../files/ReferenceActions';
import { PointDropdown, type PointMenuAnchor, useDismissPointMenuOnScroll } from '../ui/ActionRow';
import { createBaseEditorExtensions, editableExtensions, replaceViewDoc } from './cmShared';
import { loadLanguageSupport } from './languages';
import { countSourceLines, type LineRange, sourceExcerpt } from './textFormat';
import './codeEditor.css';

/** Copy menu labels for selected source lines. */
const lineCopyLabels = {
  action: 'Copy contents',
  single: 'Copied selected line',
  multiple: 'Copied selected lines',
};

/** Accessible label for the highlighted-line context menu. */
const lineActionsLabel = 'Highlighted line actions';

/** Live imperative handle exposed by CodeSourceSurface for find, navigation, and focus control. */
export interface CodeSourceHandle {
  /** Moves keyboard focus into the CodeMirror editor surface. */
  focus: () => void;
  /** Scrolls a document character range into view and optionally selects it. */
  revealRange: (from: number, to?: number) => void;
  /** Returns the underlying CodeMirror EditorView while mounted. */
  getView: () => EditorView | null;
}

/** Props for the unified virtualized CodeMirror 6 single-document surface. */
export interface CodeSourceSurfaceProps {
  /** Logical LF CodeMirror Text document to display and edit. */
  doc: Text;
  /** Monotonic version bumped when external sync or Discard must replace mounted editor text. */
  externalSyncVersion: number;
  /** Original disk separator used when copying line excerpts. */
  eol?: '\n' | '\r\n';
  /** Optional Subfleet language hint for dynamic grammar loading. */
  language?: string;
  /** Filename used as fallback for dialect detection (e.g., TSX vs TS). */
  filename?: string;
  /** Whether the user can directly edit the document in place. */
  editable: boolean;
  /** Optional soft line wrapping toggle. */
  lineWrap?: boolean;
  /** Controlled 1-based inclusive line selection. */
  selectedRange?: LineRange;
  /** Whether an incoming locator highlights rows before manual selection or dismissal. */
  highlightLocator?: boolean;
  /** First 1-based line of an incoming locator. */
  lineStart?: number;
  /** Inclusive last 1-based line of an incoming locator. */
  lineEnd?: number;
  /** Incremented whenever the user explicitly jumps to the locator. */
  scrollNonce: number;
  /** Host path and checkout base for line-reference context menu actions. */
  reference?: Pick<ReferenceActionsProps, 'absPath' | 'baseDir'>;
  /** Shared toast key for copy confirmation messages. */
  copyNotice?: string;
  /** Composable CodeMirror 6 extensions (e.g., Git blame gutter, find, navigation, completions). */
  extensions?: readonly Extension[];
  /** Additional container CSS class (e.g., blame layout modifier). */
  className?: string;
  /** Called with the new immutable CM6 Text document on every user edit. */
  onDocChange?: (doc: Text) => void;
  /** Called when the user triggers Cmd/Ctrl+S. */
  onSave?: () => void;
  /** Called when the user selects or clears a source line range. */
  onSelectRange?: (range?: LineRange) => void;
  /** Called whenever the active cursor line changes (1-based). */
  onActiveLineChange?: (line: number) => void;
  /** Optional imperative handle for host and plugin integration. */
  handleRef?: RefObject<CodeSourceHandle | null>;
}

/** State effect updating the highlighted line range inside the CodeMirror state. */
const setHighlightedRangeEffect = StateEffect.define<LineRange | null>();

/** Builds line decorations for the active selected or located range. */
function buildLineDecorations(doc: Text, range: LineRange | null): DecorationSet {
  if (!range) return Decoration.none;
  const maxLines = countSourceLines(doc);
  if (maxLines === 0) return Decoration.none;
  const start = Math.max(1, Math.min(range.start, maxLines));
  const end = Math.max(start, Math.min(range.end, maxLines));
  const lineDeco = Decoration.line({ class: 'sf-line-target sf-line-target-edge' });
  const specs = [];
  for (let number = start; number <= end; number += 1) {
    specs.push(lineDeco.range(doc.line(number).from));
  }
  return Decoration.set(specs);
}

/** StateField storing the currently highlighted line range and its line decorations. */
const highlightedLinesField = StateField.define<{
  range: LineRange | null;
  decorations: DecorationSet;
}>({
  create: () => ({ range: null, decorations: Decoration.none }),
  update(value, tr) {
    let nextRange = value.range;
    let changed = false;
    for (const effect of tr.effects) {
      if (effect.is(setHighlightedRangeEffect)) {
        nextRange = effect.value;
        changed = true;
      }
    }
    if (!changed && !tr.docChanged) return value;
    return {
      range: nextRange,
      decorations: buildLineDecorations(tr.state.doc, nextRange),
    };
  },
  provide: (field) => EditorView.decorations.from(field, (value) => value.decorations),
});

/** Context menu anchor bound to a specific selected line range. */
interface SourceMenuAnchor extends PointMenuAnchor {
  /** Line range active when the menu opened. */
  range: LineRange;
}

/** Checks whether pointer coordinates fall inside an active native browser text selection. */
function hitsNativeSelection(x: number, y: number): boolean {
  const selection = window.getSelection();
  if (!selection || selection.isCollapsed || selection.rangeCount === 0) return false;
  return Array.from(selection.getRangeAt(0).getClientRects()).some(
    ({ left, right, top, bottom }) => x >= left && x <= right && y >= top && y <= bottom,
  );
}

/** Virtualized CodeMirror 6 source viewer/editor with line selection, context menu, and extensions. */
export function CodeSourceSurface({
  doc,
  externalSyncVersion,
  eol = '\n',
  language,
  filename,
  editable,
  lineWrap = false,
  selectedRange,
  highlightLocator = true,
  lineStart,
  lineEnd,
  scrollNonce,
  reference,
  copyNotice,
  extensions,
  className,
  onDocChange,
  onSave,
  onSelectRange,
  onActiveLineChange,
  handleRef,
}: CodeSourceSurfaceProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const viewRef = useRef<EditorView | null>(null);
  const anchorLineRef = useRef<number | undefined>(undefined);
  const lastSyncVersionRef = useRef(externalSyncVersion);
  const pendingRevealLineRef = useRef<number | null>(null);
  const docRef = useRef(doc);
  docRef.current = doc;
  const eolRef = useRef(eol);
  eolRef.current = eol;
  const onDocChangeRef = useRef(onDocChange);
  onDocChangeRef.current = onDocChange;
  const onSaveRef = useRef(onSave);
  onSaveRef.current = onSave;
  const onSelectRangeRef = useRef(onSelectRange);
  onSelectRangeRef.current = onSelectRange;
  const onActiveLineChangeRef = useRef(onActiveLineChange);
  onActiveLineChangeRef.current = onActiveLineChange;
  const selectedRangeRef = useRef(selectedRange);
  selectedRangeRef.current = selectedRange;

  const editableRef = useRef(editable);
  editableRef.current = editable;
  const lineWrapRef = useRef(lineWrap);
  lineWrapRef.current = lineWrap;
  const extensionsRef = useRef(extensions);
  extensionsRef.current = extensions;
  const syncVersionRef = useRef(externalSyncVersion);
  syncVersionRef.current = externalSyncVersion;

  const compartmentsRef = useRef({
    editable: new Compartment(),
    wrap: new Compartment(),
    language: new Compartment(),
    extra: new Compartment(),
  });

  const [menuAnchor, setMenuAnchor] = useState<SourceMenuAnchor>();
  const dismissMenu = () => setMenuAnchor(undefined);

  const {
    items: lineActions,
    copyValue,
    manualDialog,
  } = useReferenceActions(
    {
      ...reference,
      absPath: selectedRange ? reference?.absPath : undefined,
      lineRange: selectedRange,
      onAction: () => {
        dismissMenu();
      },
    },
    copyNotice,
  );

  if (selectedRange && countSourceLines(doc) > 0) {
    if (lineActions.length) lineActions.push({ type: 'divider' });
    lineActions.push({
      key: 'copy-contents',
      icon: <CopyOutlined aria-hidden />,
      label: lineCopyLabels.action,
      onClick: ({ domEvent }) => {
        domEvent.stopPropagation();
        const notice =
          selectedRange.start === selectedRange.end
            ? lineCopyLabels.single
            : lineCopyLabels.multiple;
        void copyValue(sourceExcerpt(docRef.current, selectedRange, eolRef.current), notice);
      },
    });
  }

  const openMenu =
    lineActions.length && menuAnchor?.range === selectedRange ? menuAnchor : undefined;
  if (menuAnchor && !openMenu) setMenuAnchor(undefined);
  useDismissPointMenuOnScroll(openMenu?.origin, dismissMenu);

  const effectiveHighlight: LineRange | null = selectedRange
    ? selectedRange
    : highlightLocator && lineStart !== undefined
      ? { start: lineStart, end: lineEnd ?? lineStart }
      : null;

  useImperativeHandle(
    handleRef,
    () => ({
      focus: () => viewRef.current?.focus(),
      revealRange: (from: number, to?: number) => {
        const view = viewRef.current;
        if (!view) return;
        const max = view.state.doc.length;
        const start = Math.max(0, Math.min(from, max));
        const end = Math.max(start, Math.min(to ?? start, max));
        view.dispatch({
          selection: { anchor: start, head: end },
          effects: EditorView.scrollIntoView(start, { y: 'center' }),
        });
      },
      getView: () => viewRef.current,
    }),
    [],
  );

  // Mount one virtualized CM6 EditorView and keep runtime settings reactive via Compartments.
  useLayoutEffect(() => {
    const parent = containerRef.current;
    if (!parent) return;

    const state = EditorState.create({
      doc: docRef.current,
      extensions: [
        history(),
        ...createBaseEditorExtensions({
          handleSaveShortcut: true,
          onSaveRef,
          // Composable extensions (such as Git blame gutter) precede lineNumbers so attribution sits left of line numbers.
          beforeLineNumbers: [
            highlightedLinesField,
            compartmentsRef.current.extra.of(extensionsRef.current ?? []),
          ],
        }),
        compartmentsRef.current.editable.of(editableExtensions(editableRef.current)),
        compartmentsRef.current.wrap.of(lineWrapRef.current ? EditorView.lineWrapping : []),
        compartmentsRef.current.language.of([]),
        EditorView.updateListener.of((update) => {
          if (update.docChanged) {
            onDocChangeRef.current?.(update.state.doc);
          }
          if (update.selectionSet || update.docChanged) {
            const maxLines = Math.max(1, countSourceLines(update.state.doc));
            const activeLine = Math.min(
              update.state.doc.lineAt(update.state.selection.main.head).number,
              maxLines,
            );
            onActiveLineChangeRef.current?.(activeLine);
          }
        }),
      ],
    });

    const view = new EditorView({ state, parent });
    viewRef.current = view;
    lastSyncVersionRef.current = syncVersionRef.current;

    return () => {
      view.destroy();
      viewRef.current = null;
    };
  }, []);

  // Reconfigure editability in place without remounting.
  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    view.dispatch({
      effects: compartmentsRef.current.editable.reconfigure(editableExtensions(editable)),
    });
  }, [editable]);

  // Reconfigure soft word wrap in place without remounting.
  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    view.dispatch({
      effects: compartmentsRef.current.wrap.reconfigure(lineWrap ? EditorView.lineWrapping : []),
    });
  }, [lineWrap]);

  // Reconfigure composable extensions (e.g., Git blame gutter) in place without remounting.
  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    view.dispatch({
      effects: compartmentsRef.current.extra.reconfigure(extensions ?? []),
    });
  }, [extensions]);

  // Load syntax grammar dynamically per opened file language.
  useEffect(() => {
    let active = true;
    void loadLanguageSupport(language, filename).then((support) => {
      if (!active || !viewRef.current) return;
      viewRef.current.dispatch({
        effects: compartmentsRef.current.language.reconfigure(support ?? []),
      });
    });
    return () => {
      active = false;
    };
  }, [language, filename]);

  // Apply non-undoable external document replacement on clean live refresh or Discard.
  useLayoutEffect(() => {
    const view = viewRef.current;
    if (!view || externalSyncVersion === lastSyncVersionRef.current) return;
    lastSyncVersionRef.current = externalSyncVersion;
    const pendingLine = pendingRevealLineRef.current;
    const scrollTop = view.scrollDOM.scrollTop;
    const scrollLeft = view.scrollDOM.scrollLeft;
    if (replaceViewDoc(view, doc)) {
      if (pendingLine !== null && doc.length > 0) {
        // Reveal a deferred initial deep link once the first non-empty snapshot loads.
        pendingRevealLineRef.current = null;
        const targetLine = Math.min(pendingLine, view.state.doc.lines);
        const pos = view.state.doc.line(targetLine).from;
        view.dispatch({
          effects: EditorView.scrollIntoView(pos, { y: 'center' }),
        });
      } else {
        view.scrollDOM.scrollTop = scrollTop;
        view.scrollDOM.scrollLeft = scrollLeft;
      }
      return;
    }
    if (pendingLine !== null && view.state.doc.length > 0) {
      pendingRevealLineRef.current = null;
      const targetLine = Math.min(pendingLine, view.state.doc.lines);
      const pos = view.state.doc.line(targetLine).from;
      view.dispatch({
        effects: EditorView.scrollIntoView(pos, { y: 'center' }),
      });
    }
  }, [doc, externalSyncVersion]);

  // Sync line-range decorations whenever controlled selection or locator changes.
  const highlightStart = effectiveHighlight?.start;
  const highlightEnd = effectiveHighlight?.end;
  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    view.dispatch({
      effects: setHighlightedRangeEffect.of(
        highlightStart !== undefined && highlightEnd !== undefined
          ? { start: highlightStart, end: highlightEnd }
          : null,
      ),
    });
  }, [highlightStart, highlightEnd]);

  // Center the target line whenever a locator or explicit jump nonce changes, deferring empty initial mounts.
  useLayoutEffect(() => {
    void scrollNonce;
    const view = viewRef.current;
    if (!view || !lineStart || lineStart < 1) {
      pendingRevealLineRef.current = null;
      return;
    }
    if (view.state.doc.length === 0) {
      pendingRevealLineRef.current = lineStart;
      return;
    }
    pendingRevealLineRef.current = null;
    const targetLine = Math.min(lineStart, view.state.doc.lines);
    const pos = view.state.doc.line(targetLine).from;
    view.dispatch({
      effects: EditorView.scrollIntoView(pos, { y: 'center' }),
    });
  }, [lineStart, scrollNonce]);

  const captureTextSelectionRange = () => {
    const view = viewRef.current;
    const select = onSelectRangeRef.current;
    if (!view || !select) return;
    const { from, to, empty } = view.state.selection.main;
    if (empty) return;
    const maxLines = countSourceLines(view.state.doc);
    if (maxLines === 0) return;
    const startLine = Math.min(view.state.doc.lineAt(from).number, maxLines);
    const endPos = to > from ? to - 1 : to;
    const endLine = Math.min(view.state.doc.lineAt(endPos).number, maxLines);
    anchorLineRef.current = startLine;
    select({ start: Math.min(startLine, endLine), end: Math.max(startLine, endLine) });
  };

  const handleGutterLineSelect = (lineNumber: number, extend: boolean) => {
    const select = onSelectRangeRef.current;
    if (!select) return;
    const view = viewRef.current;
    const maxLines = view ? countSourceLines(view.state.doc) : countSourceLines(docRef.current);
    if (!Number.isInteger(lineNumber) || lineNumber < 1 || lineNumber > maxLines) return;
    const current = selectedRangeRef.current;
    if (extend && current) {
      const first = anchorLineRef.current ?? current.start;
      select({ start: Math.min(first, lineNumber), end: Math.max(first, lineNumber) });
    } else {
      anchorLineRef.current = lineNumber;
      select(
        current?.start === lineNumber && current.end === lineNumber
          ? undefined
          : { start: lineNumber, end: lineNumber },
      );
    }
  };

  return (
    /* biome-ignore lint/a11y/noStaticElementInteractions: Container delegates pointer and context-menu events for CodeMirror gutters and lines. */
    <div
      className={className ? `sf-code-surface ${className}` : 'sf-code-surface'}
      onMouseDown={(event) => {
        if (event.button !== 0 || !(event.target instanceof Element)) return;
        const gutterEl = event.target.closest<HTMLElement>('.cm-lineNumbers .cm-gutterElement');
        if (!gutterEl || gutterEl.style.visibility === 'hidden') return;
        const number = Number(gutterEl.textContent?.trim());
        const view = viewRef.current;
        const maxLines = view ? countSourceLines(view.state.doc) : countSourceLines(docRef.current);
        if (!Number.isInteger(number) || number < 1 || number > maxLines) return;
        event.preventDefault();
      }}
      onClick={(event) => {
        if (event.button !== 0 || !(event.target instanceof Element)) return;
        const gutterEl = event.target.closest<HTMLElement>('.cm-lineNumbers .cm-gutterElement');
        if (!gutterEl || gutterEl.style.visibility === 'hidden') return;
        const number = Number(gutterEl.textContent?.trim());
        const view = viewRef.current;
        const maxLines = view ? countSourceLines(view.state.doc) : countSourceLines(docRef.current);
        if (!Number.isInteger(number) || number < 1 || number > maxLines) return;
        handleGutterLineSelect(number, event.shiftKey);
      }}
      onMouseUp={(event) => {
        if (
          event.button === 0 &&
          !(event.target instanceof Element && event.target.closest('.cm-gutters'))
        ) {
          captureTextSelectionRange();
        }
      }}
      onKeyUp={(event) => {
        if (
          event.shiftKey &&
          event.key !== 'Escape' &&
          !(event.target instanceof Element && event.target.closest('.cm-gutters'))
        ) {
          captureTextSelectionRange();
        }
      }}
      onContextMenu={(event) => {
        dismissMenu();
        if (
          !selectedRange ||
          !lineActions.length ||
          event.defaultPrevented ||
          !(event.target instanceof Element)
        ) {
          return;
        }
        if (event.target.closest('a[href]')) return;
        const onLineNumber = Boolean(event.target.closest('.cm-lineNumbers'));
        const onContent = Boolean(event.target.closest('.cm-content'));
        if (!onLineNumber && !onContent) return;
        // Preserve native browser Copy/Cut/Paste when right-clicking directly on selected text.
        if (onContent && hitsNativeSelection(event.clientX, event.clientY)) return;
        const view = viewRef.current;
        if (view && onContent) {
          const cmSelection = view.state.selection.main;
          if (!cmSelection.empty) {
            const pos = view.posAtCoords({ x: event.clientX, y: event.clientY });
            if (pos !== null && pos >= cmSelection.from && pos <= cmSelection.to) return;
          }
        }
        if (onLineNumber) {
          const el = event.target.closest('.cm-gutterElement');
          const num = Number(el?.textContent?.trim());
          if (Number.isInteger(num) && (num < selectedRange.start || num > selectedRange.end)) {
            return;
          }
        }
        event.preventDefault();
        const origin =
          event.target instanceof HTMLElement
            ? event.target
            : (containerRef.current ?? document.body);
        setMenuAnchor({
          origin,
          left: event.clientX,
          top: event.clientY,
          range: selectedRange,
        });
      }}
    >
      <div ref={containerRef} className="sf-code-surface-host" />
      {openMenu && (
        <PointDropdown
          anchor={openMenu}
          menu={{ items: lineActions, 'aria-label': lineActionsLabel }}
          onOpenChange={(open) => {
            if (!open) dismissMenu();
          }}
        />
      )}
      {manualDialog}
    </div>
  );
}
