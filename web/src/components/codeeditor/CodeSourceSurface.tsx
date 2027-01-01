import { history } from '@codemirror/commands';
import { Compartment, EditorState, type Extension, type Text } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import { type RefObject, useEffect, useImperativeHandle, useLayoutEffect, useRef } from 'react';
import type { FileEntryPosition } from '../../state/navigationPositions';
import { selectSymbol, touchReferenceExtension } from '../codenav/navigationExtension';
import type { CodeNavigation, CodePosition } from '../codenav/types';
import { useCodeNavigation } from '../codenav/useCodeNavigation';
import {
  createBaseEditorExtensions,
  editableExtensions,
  replaceViewDoc,
  revealCodeRange,
} from './cmShared';
import {
  type EditorMenuOptions,
  preserveMenuSelection,
  useEditorContextMenu,
} from './EditorContextMenu';
import { loadLanguageSupport } from './languages';
import { type EditorTarget, editorTarget } from './lineSelection';
import { countSourceLines, type LineRange } from './textFormat';
import './codeEditor.css';

/** Live imperative handle exposed by CodeSourceSurface for find, navigation, and focus control. */
export interface CodeSourceHandle {
  /** Read the mounted viewport before navigation or pagehide. */
  snapshot: () => SourcePosition | undefined;
  /** Moves keyboard focus into the CodeMirror editor surface. */
  focus: () => void;
  /** Scrolls a find match into view without changing editor selection. */
  revealMatch: (from: number, to: number) => void;
  /** Returns the underlying CodeMirror EditorView while mounted. */
  getView: () => EditorView | null;
}

/** Coordinates captured from the active editor. */
type SourcePosition = Pick<FileEntryPosition, 'selection' | 'scrollTop' | 'scrollLeft'>;

/** Snapshot offsets rather than retaining CodeMirror objects. */
function sourcePosition(view: EditorView): SourcePosition {
  const { anchor, head } = view.state.selection.main;
  const { scrollTop, scrollLeft } = view.scrollDOM;
  return { selection: { anchor, head }, scrollTop, scrollLeft };
}

/** Props for the unified virtualized CodeMirror 6 single-document surface. */
export interface CodeSourceSurfaceProps {
  /** Current router visit. */
  visitId?: string;
  /** Arrival snapshot takes precedence over a locator. */
  savedPosition?: FileEntryPosition;
  /** Mark the arrival locator as consumed. */
  onRevealApplied?: (visitId: string) => void;
  /** Capture the departing visit before hiding or destroying its DOM. */
  onDeparture?: (position: SourcePosition) => void;
  /** Verified current source, absent on historical panes. */
  navigation?: CodeNavigation;
  /** New identity requests a one-time range reveal. */
  navigationReveal?: CodePosition;
  /** Logical LF CodeMirror Text document to display and edit. */
  doc: Text;
  /** Monotonic version bumped when external sync or Discard must replace mounted editor text. */
  externalSyncVersion: number;
  /** Optional Subfleet language hint for dynamic grammar loading. */
  language?: string;
  /** Filename used as fallback for dialect detection (e.g., TSX vs TS). */
  filename?: string;
  /** Whether the user can directly edit the document in place. */
  editable: boolean;
  /** Optional soft line wrapping toggle. */
  lineWrap?: boolean;
  /** First 1-based line of an incoming locator. */
  lineStart?: number;
  /** Inclusive last 1-based line of an incoming locator. */
  lineEnd?: number;
  /** Host path capabilities for source actions. */
  reference?: EditorMenuOptions;
  /** Composable CodeMirror 6 extensions (e.g., Git blame gutter, find, navigation, completions). */
  extensions?: readonly Extension[];
  /** Additional container CSS class (e.g., blame layout modifier). */
  className?: string;
  /** Called with the new immutable CM6 Text document on every user edit. */
  onDocChange?: (doc: Text) => void;
  /** Called when the user triggers Cmd/Ctrl+S. */
  onSave?: () => void;
  /** Publishes selection and caret changes to the header. */
  onTargetChange?: (target?: EditorTarget) => void;
  /** Called whenever the active cursor line changes (1-based). */
  onActiveLineChange?: (line: number) => void;
  /** Optional imperative handle for host and plugin integration. */
  handleRef?: RefObject<CodeSourceHandle | null>;
}

/** Selects an incoming range once, centering the first line without following later edits. */
function selectLocator(view: EditorView, range: LineRange) {
  const { doc } = view.state;
  const count = countSourceLines(doc);
  if (range.start > count) return;
  const anchor = doc.line(range.start).from;
  const last = doc.line(Math.max(range.start, Math.min(range.end, count)));
  // A blank line is selected only by including its terminator; column zero alone excludes it.
  const head = last.length ? last.to : Math.min(last.to + 1, doc.length);
  view.dispatch({
    selection: { anchor, head },
    effects: EditorView.scrollIntoView(anchor, { y: 'center' }),
  });
}

/** Ignore stale origins rather than selecting unrelated text in a changed file. */
function symbolSelection(doc: Text, range: CodePosition) {
  const offset = (line: number, column: number) => {
    if (line < 0 || line >= doc.lines) return;
    const row = doc.line(line + 1);
    if (column >= 0 && column <= row.length) return row.from + column;
  };
  const anchor = offset(range.line, range.character);
  const head = offset(range.end_line, range.end_character);
  return anchor !== undefined && head !== undefined && anchor < head ? { anchor, head } : undefined;
}

/** Correct initial geometry drift once, then allow one more measurement of newly visible lines. */
function restoreViewport(
  view: EditorView,
  { scrollTop, scrollLeft }: SourcePosition,
  isCurrent: () => boolean,
) {
  const scroll = view.scrollDOM;
  const apply = () => {
    scroll.scrollTop = scrollTop;
    scroll.scrollLeft = scrollLeft;
  };
  apply();
  const controller = new AbortController();
  const stop = () => controller.abort();
  for (const event of ['wheel', 'pointerdown', 'keydown', 'touchstart']) {
    scroll.addEventListener(event, stop, {
      capture: true,
      passive: true,
      signal: controller.signal,
    });
  }
  const measure = (retry: boolean) => {
    view.requestMeasure({
      read: () => undefined,
      // CodeMirror adjusts its own scroll anchor after measure writes.
      write: () =>
        requestAnimationFrame(() => {
          if (
            controller.signal.aborted ||
            !isCurrent() ||
            (scroll.scrollTop === scrollTop && scroll.scrollLeft === scrollLeft)
          ) {
            stop();
            return;
          }
          apply();
          if (retry) measure(false);
          else stop();
        }),
    });
  };
  measure(true);
}

/** Virtualized CodeMirror 6 source viewer/editor with line selection, context menu, and extensions. */
export function CodeSourceSurface({
  navigation,
  visitId,
  savedPosition,
  onRevealApplied,
  onDeparture,
  navigationReveal,
  doc,
  externalSyncVersion,
  language,
  filename,
  editable,
  lineWrap = false,
  lineStart,
  lineEnd,
  reference,
  extensions,
  className,
  onDocChange,
  onSave,
  onTargetChange,
  onActiveLineChange,
  handleRef,
}: CodeSourceSurfaceProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const viewRef = useRef<EditorView | null>(null);
  const lastSyncVersionRef = useRef(externalSyncVersion);

  const docRef = useRef(doc);
  docRef.current = doc;
  const onDocChangeRef = useRef(onDocChange);
  onDocChangeRef.current = onDocChange;
  const onSaveRef = useRef(onSave);
  onSaveRef.current = onSave;
  const targetRef = useRef(onTargetChange);
  targetRef.current = onTargetChange;
  const onActiveLineChangeRef = useRef(onActiveLineChange);
  onActiveLineChangeRef.current = onActiveLineChange;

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
    touch: new Compartment(),
  });

  const { extension, findReferences, popover } = useCodeNavigation(
    navigation,
    navigationReveal,
    visitId,
  );
  const { openMenu, menu } = useEditorContextMenu(reference, findReferences);

  useImperativeHandle(
    handleRef,
    () => ({
      snapshot: () => (viewRef.current ? sourcePosition(viewRef.current) : undefined),
      focus: () => viewRef.current?.focus(),
      revealMatch: (from: number, to: number) => {
        const view = viewRef.current;
        if (!view) return;
        revealCodeRange(view, from, to);
      },
      getView: () => viewRef.current,
    }),
    [],
  );

  // This cleanup precedes destruction and the ancestor's hidden attribute update.
  useLayoutEffect(() => {
    if (!onDeparture) return;
    return () => {
      if (viewRef.current) onDeparture(sourcePosition(viewRef.current));
    };
  }, [onDeparture]);

  // Mount one virtualized CM6 EditorView and keep runtime settings reactive via Compartments.
  useLayoutEffect(() => {
    const parent = containerRef.current;
    if (!parent) return;

    const state = EditorState.create({
      doc: docRef.current,
      extensions: [
        history(),
        extension,
        compartmentsRef.current.touch.of([]),
        ...createBaseEditorExtensions({
          handleSaveShortcut: true,
          onSaveRef,
          // Composable extensions (such as Git blame gutter) precede lineNumbers so attribution sits left of line numbers.
          beforeLineNumbers: [compartmentsRef.current.extra.of(extensionsRef.current ?? [])],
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
            targetRef.current?.(editorTarget(update.view));
          }
        }),
      ],
    });

    const view = new EditorView({ state, parent });
    viewRef.current = view;
    lastSyncVersionRef.current = syncVersionRef.current;
    targetRef.current?.(editorTarget(view));

    return () => {
      view.destroy();
      viewRef.current = null;
      targetRef.current?.();
    };
  }, [extension]);

  const search = useRef(findReferences);
  search.current = findReferences;
  const publish = findReferences && navigation?.onTouchReferences;
  useLayoutEffect(() => {
    const view = viewRef.current;
    if (!view || !publish) return;
    const media = window.matchMedia('(any-pointer: coarse)');
    const slot = compartmentsRef.current.touch;
    const sync = () => {
      view.dispatch({
        effects: slot.reconfigure(
          media.matches
            ? touchReferenceExtension(publish, (editor, hit) => search.current?.(editor, hit))
            : [],
        ),
      });
      publish(media.matches ? {} : undefined);
    };
    sync();
    media.addEventListener('change', sync);
    return () => {
      media.removeEventListener('change', sync);
      publish();
      if (viewRef.current === view) view.dispatch({ effects: slot.reconfigure([]) });
    };
  }, [publish]);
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
    const scrollTop = view.scrollDOM.scrollTop;
    const scrollLeft = view.scrollDOM.scrollLeft;
    if (replaceViewDoc(view, doc)) {
      view.scrollDOM.scrollTop = scrollTop;
      view.scrollDOM.scrollLeft = scrollLeft;
    }
  }, [doc, externalSyncVersion]);

  // Defer a visit's one-shot operation until external hydration is complete.
  const applied = useRef<{ visitId?: string; target?: CodePosition | string } | null>(null);
  useLayoutEffect(() => {
    const view = viewRef.current;
    const target = navigationReveal ?? (lineStart ? `${lineStart}:${lineEnd}` : undefined);
    if (!view?.state.doc.length || !doc.length) return;
    if (
      applied.current &&
      applied.current.visitId === visitId &&
      (visitId || applied.current.target === target)
    )
      return;
    if (savedPosition) {
      const { selection, originRange } = savedPosition;
      const symbol = originRange && symbolSelection(view.state.doc, originRange);
      const clamp = (n: number) => Math.max(0, Math.min(view.state.doc.length, n));
      if (symbol) view.dispatch({ selection: symbol });
      else if (selection)
        view.dispatch({
          selection: { anchor: clamp(selection.anchor), head: clamp(selection.head) },
        });
      restoreViewport(
        view,
        savedPosition,
        () => viewRef.current === view && applied.current?.visitId === visitId,
      );
    } else if (navigationReveal) {
      selectSymbol(view, navigationReveal, (from, to) => revealCodeRange(view, from, to));
    } else if (lineStart && lineStart > 0) {
      selectLocator(view, { start: lineStart, end: lineEnd ?? lineStart });
    } else {
      applied.current = null;
      return;
    }
    applied.current = { visitId, target };
    if (visitId && !savedPosition) onRevealApplied?.(visitId);
  }, [visitId, savedPosition, navigationReveal, lineStart, lineEnd, doc.length, onRevealApplied]);

  return (
    <div className={className ? `sf-code-surface ${className}` : 'sf-code-surface'}>
      {/* biome-ignore lint/a11y/noStaticElementInteractions: Delegates native events from the mounted CodeMirror editor. */}
      <div
        ref={containerRef}
        className="sf-code-surface-host"
        onPointerDownCapture={(event) => preserveMenuSelection(event.nativeEvent)}
        onContextMenu={(event) => {
          if (viewRef.current) openMenu(event.nativeEvent, viewRef.current);
        }}
        onKeyDown={(event) => {
          if (viewRef.current) openMenu(event.nativeEvent, viewRef.current);
        }}
      />
      {menu}
      {popover}
    </div>
  );
}
