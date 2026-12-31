import { history, historyField } from '@codemirror/commands';
import {
  type DiffConfig,
  getChunks,
  getOriginalDoc,
  MergeView,
  originalDocChangeEffect,
  unifiedMergeView,
} from '@codemirror/merge';
import {
  ChangeSet,
  Compartment,
  type EditorSelection,
  EditorState,
  type Extension,
  type StateEffect,
  type Text,
} from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import {
  type Ref,
  useCallback,
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
} from 'react';
import { createBaseEditorExtensions, editableExtensions, replaceViewDoc } from './cmShared';
import type { DiffChunkMetric } from './diffChunks';
import {
  type ActiveChunkAnchor,
  activateSplitChunk,
  activateUnifiedChunk,
  activeChunkAnchorField,
  JUMP_HIGHLIGHT_DURATION_MS,
  JUMP_TARGET_LINE,
  jumpHighlightField,
  measureDeletedFileMetrics,
  measureSplitChunkMetrics,
  measureUnifiedChunkMetrics,
  partialChanges,
  partialDeletions,
  resolveActiveChunkIndex,
  setActiveChunkAnchor,
  setJumpHighlight,
} from './diffHighlights';
import { loadLanguageSupport } from './languages';
import './codeEditor.css';

/** Bounded client-side diff limits preventing UI stalls on large heavily-rewritten files. */
const DIFF_CONFIG: DiffConfig = { scanLimit: 1000, timeout: 1000 };

/** Default unchanged-region folding thresholds matching Git diff context. */
const COLLAPSE_UNCHANGED = { margin: 3, minSize: 4 } as const;

/** Internal editor history, selection, and active-chunk anchor preserved across layout switches. */
interface DiffTransferState {
  /** Immutable CodeMirror history field value from the active working-tree editor. */
  history?: unknown;
  /** Active selection in the working-tree editor. */
  selection?: EditorSelection;
  /** Last navigated diff chunk anchor carried across Split <-> Unified remounts. */
  activeChunkAnchor?: ActiveChunkAnchor | null;
}

/** Live imperative handle exposed by CodeDiffSurface for find, navigation, and focus control. */
export interface CodeDiffHandle {
  /** Focuses the working-tree editor (or unified/left view when read-only). */
  focus: () => void;
  /** Returns live underlying CodeMirror EditorView instances for the active layout. */
  getViews: () => { a?: EditorView; b?: EditorView; unified?: EditorView };
  /** Scrolls a match range into view on the specified side. */
  revealMatch: (side: 'a' | 'b' | 'unified', from: number, to?: number) => void;
  /** Returns measured chunk geometry and line ranges relative to originTop (defaulting to document top). */
  getChunkMetrics: (originTop?: number) => DiffChunkMetric[];
  /** Returns the current chunk index matching the live-mapped active anchor, or -1 if none. */
  getActiveChunkIndex: () => number;
  /** Activates chunkIndex as the navigation anchor, optionally flashing a transient arrival highlight. */
  activateChunk: (chunkIndex: number, pulse?: boolean) => void;
  /** Clears any active transient jump arrival highlight inside this surface. */
  clearHighlight: () => void;
}

/** Props for the unified CodeMirror 6 diff surface supporting Split and Unified layouts. */
export interface CodeDiffSurfaceProps {
  /** Comparison baseline logical LF Text (strictly read-only). */
  oldDoc: Text;
  /** Working-tree or after-side logical LF Text (editable iff editable is true). */
  newDoc: Text;
  /** Monotonic version bumped when Discard or clean reload must replace working-tree editor text. */
  externalSyncVersion?: number;
  /** Optional baseline filename for syntax grammar detection. */
  oldName?: string;
  /** Optional after-side filename for syntax grammar detection. */
  newName?: string;
  /** Optional language hint. */
  language?: string;
  /** Whether the working-tree side accepts direct editing. */
  editable: boolean;
  /** Active layout mode (side-by-side Split or single-column Unified). */
  layout: 'split' | 'unified';
  /** True when the file was wholly deleted (new side absent); keeps Unified virtualized on oldDoc. */
  deletedFile?: boolean;
  /** Soft line wrapping toggle. */
  lineWrap: boolean;
  /** When true, shows all unchanged context lines; when false, collapses unchanged regions. */
  expandUnchanged: boolean;
  /** Center the first change when showing full context in the leading section. */
  revealFirstChange?: boolean;
  /** Composable CodeMirror 6 extensions attached to the editor view(s). */
  extensions?: readonly Extension[];
  /** Called with the new immutable CM6 Text document when the working-tree side is edited. */
  onDocChange?: (doc: Text) => void;
  /** Called when the user presses Cmd/Ctrl+S in an editable diff. */
  onSave?: () => void;
  /** Called when diff chunks or layout geometry change so overview markers can resync. */
  onLayoutChange?: () => void;
  /** Optional imperative handle. */
  handleRef?: Ref<CodeDiffHandle>;
}

/**
 * Unified CodeMirror 6 diff surface backed by @codemirror/merge MergeView (Split) and
 * unifiedMergeView (Unified), preserving undo/redo and selection across layout switches.
 */
export function CodeDiffSurface({
  oldDoc,
  newDoc,
  externalSyncVersion = 0,
  oldName,
  newName,
  language,
  editable,
  layout,
  deletedFile = false,
  lineWrap,
  expandUnchanged,
  revealFirstChange = false,
  extensions,
  onDocChange,
  onSave,
  onLayoutChange,
  handleRef,
}: CodeDiffSurfaceProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const mergeViewRef = useRef<MergeView | null>(null);
  const unifiedViewRef = useRef<EditorView | null>(null);
  const transferRef = useRef<DiffTransferState | undefined>(undefined);
  const jumpTimerRef = useRef<number | null>(null);
  const jumpFrameRef = useRef<number | null>(null);
  const pulsedWidgetRef = useRef<Element | null>(null);

  const oldDocRef = useRef(oldDoc);
  oldDocRef.current = oldDoc;
  const newDocRef = useRef(newDoc);
  newDocRef.current = newDoc;
  const lastSyncVersionRef = useRef(externalSyncVersion);
  const onDocChangeRef = useRef(onDocChange);
  onDocChangeRef.current = onDocChange;
  const onSaveRef = useRef(onSave);
  onSaveRef.current = onSave;
  const onLayoutChangeRef = useRef(onLayoutChange);
  onLayoutChangeRef.current = onLayoutChange;
  const deletedFileRef = useRef(deletedFile);
  deletedFileRef.current = deletedFile;
  const lineWrapRef = useRef(lineWrap);
  lineWrapRef.current = lineWrap;
  const expandUnchangedRef = useRef(expandUnchanged);
  expandUnchangedRef.current = expandUnchanged;
  const editableRef = useRef(editable);
  editableRef.current = editable;
  const extensionsRef = useRef(extensions);
  extensionsRef.current = extensions;

  const syncVersionRef = useRef(externalSyncVersion);
  syncVersionRef.current = externalSyncVersion;

  const compartmentsRef = useRef({
    editable: new Compartment(),
    wrap: new Compartment(),
    language: new Compartment(),
    extra: new Compartment(),
    unifiedMerge: new Compartment(),
  });

  const dispatchToAllViews = useCallback((effect: StateEffect<unknown>) => {
    if (mergeViewRef.current) {
      mergeViewRef.current.a.dispatch({ effects: effect });
      mergeViewRef.current.b.dispatch({ effects: effect });
    } else if (unifiedViewRef.current) {
      unifiedViewRef.current.dispatch({ effects: effect });
    }
  }, []);

  const clearJumpHighlight = useCallback(() => {
    if (jumpTimerRef.current !== null) {
      window.clearTimeout(jumpTimerRef.current);
      jumpTimerRef.current = null;
    }
    if (jumpFrameRef.current !== null) {
      cancelAnimationFrame(jumpFrameRef.current);
      jumpFrameRef.current = null;
    }
    if (pulsedWidgetRef.current) {
      pulsedWidgetRef.current.classList.remove(JUMP_TARGET_LINE);
      pulsedWidgetRef.current = null;
    }
    dispatchToAllViews(setJumpHighlight.of(null));
  }, [dispatchToAllViews]);

  useImperativeHandle(
    handleRef,
    () => ({
      focus: () => {
        const target = mergeViewRef.current?.b ?? unifiedViewRef.current;
        target?.focus();
      },
      getViews: () =>
        mergeViewRef.current
          ? { a: mergeViewRef.current.a, b: mergeViewRef.current.b }
          : { unified: unifiedViewRef.current ?? undefined },
      revealMatch: (side, from, to) => {
        const view =
          side === 'a'
            ? mergeViewRef.current?.a
            : side === 'b'
              ? mergeViewRef.current?.b
              : unifiedViewRef.current;
        if (!view) return;
        const max = view.state.doc.length;
        const start = Math.max(0, Math.min(from, max));
        const end = Math.max(start, Math.min(to ?? start, max));
        view.dispatch({
          selection: { anchor: start, head: end },
          effects: EditorView.scrollIntoView(start, { y: 'center' }),
        });
      },
      getChunkMetrics: (originTop) => {
        if (mergeViewRef.current) {
          return measureSplitChunkMetrics(
            mergeViewRef.current.a,
            mergeViewRef.current.b,
            originTop,
          );
        }
        if (unifiedViewRef.current) {
          return deletedFileRef.current
            ? measureDeletedFileMetrics(unifiedViewRef.current, originTop)
            : measureUnifiedChunkMetrics(unifiedViewRef.current, originTop);
        }
        return [];
      },
      getActiveChunkIndex: () => {
        if (mergeViewRef.current) {
          return resolveActiveChunkIndex(
            mergeViewRef.current.b,
            mergeViewRef.current.a.state.doc,
            false,
          );
        }
        if (unifiedViewRef.current) {
          const docA = deletedFileRef.current
            ? unifiedViewRef.current.state.doc
            : getOriginalDoc(unifiedViewRef.current.state);
          return resolveActiveChunkIndex(unifiedViewRef.current, docA, deletedFileRef.current);
        }
        return -1;
      },
      activateChunk: (chunkIndex, pulse = true) => {
        if (chunkIndex < 0) return;
        if (pulse) clearJumpHighlight();
        const scheduleClear = () => {
          jumpTimerRef.current = window.setTimeout(() => {
            jumpTimerRef.current = null;
            clearJumpHighlight();
          }, JUMP_HIGHLIGHT_DURATION_MS);
        };

        if (mergeViewRef.current) {
          if (
            activateSplitChunk(mergeViewRef.current.a, mergeViewRef.current.b, chunkIndex, pulse) &&
            pulse
          ) {
            scheduleClear();
          }
          return;
        }

        const view = unifiedViewRef.current;
        if (!view) return;
        const { activated, deletedWidgetAnchor } = activateUnifiedChunk(
          view,
          chunkIndex,
          deletedFileRef.current,
          pulse,
        );
        if (!activated || !pulse) return;

        // Highlight Unified read-only deletion widgets alongside or instead of document lines.
        if (deletedWidgetAnchor !== undefined) {
          const applyWidgetClass = () => {
            for (const widget of view.contentDOM.querySelectorAll('.cm-deletedChunk')) {
              try {
                if (view.posAtDOM(widget) === deletedWidgetAnchor) {
                  widget.classList.add(JUMP_TARGET_LINE);
                  pulsedWidgetRef.current = widget;
                  return true;
                }
              } catch {
                // Ignore detached or unmapped DOM nodes during concurrent updates.
              }
            }
            return false;
          };
          jumpFrameRef.current = requestAnimationFrame(() => {
            jumpFrameRef.current = null;
            if (!applyWidgetClass()) {
              jumpFrameRef.current = requestAnimationFrame(() => {
                jumpFrameRef.current = null;
                applyWidgetClass();
              });
            }
          });
        }
        scheduleClear();
      },
      clearHighlight: clearJumpHighlight,
    }),
    [clearJumpHighlight],
  );

  // Mount Split MergeView or Unified EditorView, transferring working-tree historyField across switches.
  useLayoutEffect(() => {
    const parent = containerRef.current;
    if (!parent) return;

    const currentEditable = editableRef.current && !deletedFile;
    const currentWrap = lineWrapRef.current ? EditorView.lineWrapping : [];
    const currentExtra = extensionsRef.current ?? [];
    const collapseOption = expandUnchangedRef.current ? undefined : COLLAPSE_UNCHANGED;
    const priorTransfer = transferRef.current;
    const historyExtensions: Extension[] = [
      history(),
      ...(priorTransfer?.history !== undefined
        ? [historyField.init(() => priorTransfer.history)]
        : []),
    ];

    const layoutUpdateListener = EditorView.updateListener.of((update) => {
      const hasLayoutEffect = update.transactions.some((tr) =>
        tr.effects.some(
          (effect) => !effect.is(setJumpHighlight) && !effect.is(setActiveChunkAnchor),
        ),
      );
      if (update.docChanged || update.geometryChanged || hasLayoutEffect) {
        onLayoutChangeRef.current?.();
      }
    });

    const workingUpdateListener = EditorView.updateListener.of((update) => {
      if (update.docChanged) {
        onDocChangeRef.current?.(update.state.doc);
      }
    });

    const anchorExtension: Extension =
      priorTransfer?.activeChunkAnchor !== undefined
        ? activeChunkAnchorField.init(() => priorTransfer.activeChunkAnchor ?? null)
        : activeChunkAnchorField;

    const compartments = compartmentsRef.current;
    const baselineExtensions: Extension[] = [
      ...createBaseEditorExtensions({
        readOnlyAffordances: true,
        handleSaveShortcut: false,
        onSaveRef,
      }),
      ...editableExtensions(false),
      partialChanges,
      jumpHighlightField,
      anchorExtension,
      layoutUpdateListener,
      compartments.wrap.of(currentWrap),
      compartments.language.of([]),
      compartments.extra.of(currentExtra),
    ];
    const buildWorkingExtensions = (mergeExtension?: Extension): Extension[] => [
      ...createBaseEditorExtensions({
        readOnlyAffordances: !currentEditable,
        handleSaveShortcut: currentEditable,
        onSaveRef,
      }),
      ...historyExtensions,
      compartments.editable.of(editableExtensions(currentEditable)),
      compartments.wrap.of(currentWrap),
      compartments.language.of([]),
      compartments.extra.of(currentExtra),
      partialChanges,
      jumpHighlightField,
      anchorExtension,
      ...(mergeExtension ? [mergeExtension, partialDeletions] : []),
      layoutUpdateListener,
      workingUpdateListener,
    ];

    if (layout === 'split') {
      const mergeView = new MergeView({
        parent,
        gutter: true,
        highlightChanges: true,
        collapseUnchanged: collapseOption,
        diffConfig: DIFF_CONFIG,
        a: {
          doc: oldDocRef.current,
          extensions: baselineExtensions,
        },
        b: {
          doc: newDocRef.current,
          selection: priorTransfer?.selection,
          extensions: buildWorkingExtensions(),
        },
      });
      mergeViewRef.current = mergeView;
      unifiedViewRef.current = null;
      lastSyncVersionRef.current = syncVersionRef.current;
      onLayoutChangeRef.current?.();

      return () => {
        clearJumpHighlight();
        transferRef.current = {
          history: mergeView.b.state.field(historyField, false),
          selection: mergeView.b.state.selection,
          activeChunkAnchor: mergeView.b.state.field(activeChunkAnchorField, false) ?? null,
        };
        mergeView.destroy();
        mergeViewRef.current = null;
        onLayoutChangeRef.current?.();
      };
    }

    // Unified layout: wholly deleted files render as one virtualized read-only EditorView on oldDoc.
    if (deletedFile) {
      const deletedView = new EditorView({
        parent,
        state: EditorState.create({
          doc: oldDocRef.current,
          extensions: baselineExtensions,
        }),
      });
      unifiedViewRef.current = deletedView;
      mergeViewRef.current = null;
      lastSyncVersionRef.current = syncVersionRef.current;
      onLayoutChangeRef.current?.();

      return () => {
        clearJumpHighlight();
        transferRef.current = {
          activeChunkAnchor: deletedView.state.field(activeChunkAnchorField, false) ?? null,
        };
        deletedView.destroy();
        unifiedViewRef.current = null;
        onLayoutChangeRef.current?.();
      };
    }

    const unifiedView = new EditorView({
      parent,
      state: EditorState.create({
        doc: newDocRef.current,
        selection: priorTransfer?.selection,
        extensions: buildWorkingExtensions(
          compartments.unifiedMerge.of(
            unifiedMergeView({
              original: oldDocRef.current,
              mergeControls: false,
              gutter: true,
              highlightChanges: true,
              collapseUnchanged: collapseOption,
              diffConfig: DIFF_CONFIG,
            }),
          ),
        ),
      }),
    });
    unifiedViewRef.current = unifiedView;
    mergeViewRef.current = null;
    lastSyncVersionRef.current = syncVersionRef.current;
    onLayoutChangeRef.current?.();

    return () => {
      clearJumpHighlight();
      transferRef.current = {
        history: unifiedView.state.field(historyField, false),
        selection: unifiedView.state.selection,
        activeChunkAnchor: unifiedView.state.field(activeChunkAnchorField, false) ?? null,
      };
      unifiedView.destroy();
      unifiedViewRef.current = null;
      onLayoutChangeRef.current?.();
    };
  }, [layout, deletedFile, clearJumpHighlight]);

  // Wait for the editable buffer to receive its initial disk snapshot before reading chunks.
  useEffect(() => {
    if (!revealFirstChange || !expandUnchanged) return;
    const frame = requestAnimationFrame(() => {
      const view = layout === 'split' ? mergeViewRef.current?.b : unifiedViewRef.current;
      if (!view) return;
      const first = getChunks(view.state)?.chunks[0];
      if (first && first.fromB > 0) {
        view.dispatch({ effects: EditorView.scrollIntoView(first.fromB, { y: 'center' }) });
      }
    });
    return () => cancelAnimationFrame(frame);
  }, [revealFirstChange, expandUnchanged, layout]);

  // Reconfigure editability in place without remounting.
  useEffect(() => {
    const canEdit = editable && !deletedFile;
    const effect = compartmentsRef.current.editable.reconfigure(editableExtensions(canEdit));
    if (mergeViewRef.current) {
      mergeViewRef.current.b.dispatch({ effects: effect });
    } else if (unifiedViewRef.current && !deletedFile) {
      unifiedViewRef.current.dispatch({ effects: effect });
    }
  }, [editable, deletedFile]);

  // Reconfigure soft word wrap in place across all active panes without remounting.
  useEffect(() => {
    void layout;
    void deletedFile;
    dispatchToAllViews(
      compartmentsRef.current.wrap.reconfigure(lineWrap ? EditorView.lineWrapping : []),
    );
  }, [lineWrap, layout, deletedFile, dispatchToAllViews]);

  // Reconfigure expand/collapse unchanged context in place without remounting or losing undo history.
  useEffect(() => {
    const collapseOption = expandUnchanged ? undefined : COLLAPSE_UNCHANGED;
    if (mergeViewRef.current) {
      mergeViewRef.current.reconfigure({ collapseUnchanged: collapseOption });
      onLayoutChangeRef.current?.();
    } else if (unifiedViewRef.current && !deletedFile) {
      const currentOriginal = getOriginalDoc(unifiedViewRef.current.state);
      unifiedViewRef.current.dispatch({
        effects: compartmentsRef.current.unifiedMerge.reconfigure(
          unifiedMergeView({
            original: currentOriginal,
            mergeControls: false,
            gutter: true,
            highlightChanges: true,
            collapseUnchanged: collapseOption,
            diffConfig: DIFF_CONFIG,
          }),
        ),
      });
    }
  }, [expandUnchanged, deletedFile]);

  // Reconfigure composable extensions in place.
  useEffect(() => {
    void layout;
    void deletedFile;
    dispatchToAllViews(compartmentsRef.current.extra.reconfigure(extensions ?? []));
  }, [extensions, layout, deletedFile, dispatchToAllViews]);

  // Load dynamic syntax grammar once per language/filename and attach to active panes.
  useEffect(() => {
    void layout;
    void deletedFile;
    let active = true;
    const fileHint = newName || oldName;
    void loadLanguageSupport(language, fileHint).then((support) => {
      if (!active) return;
      dispatchToAllViews(compartmentsRef.current.language.reconfigure(support ?? []));
    });
    return () => {
      active = false;
    };
  }, [language, newName, oldName, layout, deletedFile, dispatchToAllViews]);

  // Sync updated baseline (oldDoc) in place when index/comparison baseline changes.
  useEffect(() => {
    void layout;
    if (mergeViewRef.current) {
      replaceViewDoc(mergeViewRef.current.a, oldDoc);
    } else if (unifiedViewRef.current) {
      const view = unifiedViewRef.current;
      if (deletedFile) {
        replaceViewDoc(view, oldDoc);
      } else {
        const currentOriginal = getOriginalDoc(view.state);
        if (!currentOriginal.eq(oldDoc)) {
          const changes = ChangeSet.of(
            { from: 0, to: currentOriginal.length, insert: oldDoc },
            currentOriginal.length,
          );
          view.dispatch({
            effects: originalDocChangeEffect(view.state, changes),
          });
        }
      }
    }
  }, [oldDoc, deletedFile, layout]);

  // Sync working-tree replacement (Discard/reload when editable) or live read-only newDoc updates.
  useLayoutEffect(() => {
    void layout;
    if (editable) {
      if (externalSyncVersion === lastSyncVersionRef.current) return;
      lastSyncVersionRef.current = externalSyncVersion;
    } else {
      lastSyncVersionRef.current = externalSyncVersion;
    }
    const working = mergeViewRef.current?.b ?? (deletedFile ? null : unifiedViewRef.current);
    if (!working) return;
    replaceViewDoc(working, newDoc);
  }, [newDoc, externalSyncVersion, deletedFile, editable, layout]);

  const surfaceClass =
    layout === 'unified' && deletedFile ? 'sf-diff-surface sf-cm-deleted-file' : 'sf-diff-surface';

  return (
    <div
      className={surfaceClass}
      data-layout={layout}
      data-editable={editable && !deletedFile ? 'true' : 'false'}
      ref={containerRef}
    />
  );
}
