import { CloseOutlined } from '@ant-design/icons';
import { history, historyField } from '@codemirror/commands';
import {
  type Chunk,
  getChunks,
  getOriginalDoc,
  MergeView,
  originalDocChangeEffect,
  uncollapseUnchanged,
  unifiedMergeView,
  updateOriginalDoc,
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
import { type BlockInfo, BlockType, EditorView } from '@codemirror/view';
import {
  type Ref,
  useCallback,
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import type { DiffEntryPosition } from '../../state/navigationPositions';
import { selectSymbol } from '../codenav/navigationExtension';
import type { CodeNavigation, CodePosition } from '../codenav/types';
import { useCodeNavigation } from '../codenav/useCodeNavigation';
import { IconButton } from '../ui/ViewHeader';
import {
  createBaseEditorExtensions,
  editableExtensions,
  replaceViewDoc,
  revealCodeRange,
} from './cmShared';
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
  setJumpHighlight,
} from './diffHighlights';
import {
  type EditorMenuOptions,
  preserveMenuSelection,
  useEditorContextMenu,
} from './EditorContextMenu';
import { loadLanguageSupport } from './languages';
import { type EditorTarget, editorTarget } from './lineSelection';
import './codeEditor.css';

import { DIFF_CONFIG } from './lineDiff';

/** Default unchanged-region folding thresholds matching Git diff context. */
const COLLAPSE_UNCHANGED = { margin: 3, minSize: 4 } as const;

/** Line threshold above which @codemirror/merge unifiedMergeView elides deleted widget lines. */
const UNIFIED_DELETED_ELISION_LINES = 2000;

/** Label copy for the virtualized original-side reveal pane shown for large elided deletions. */
const originalRevealLabels = {
  region: 'Original deleted lines',
  heading: 'Original (deleted lines)',
  close: 'Close',
};

/** Maps a document offset across unchanged regions between Split MergeView siblings A and B. */
function mapPosAcrossChunks(pos: number, chunks: readonly Chunk[], isA: boolean): number {
  let startOur = 0;
  let startOther = 0;
  for (let i = 0; ; i += 1) {
    const next = i < chunks.length ? chunks[i] : null;
    if (!next || (isA ? next.fromA : next.fromB) >= pos) {
      return startOther + (pos - startOur);
    }
    [startOur, startOther] = isA ? [next.toA, next.toB] : [next.toB, next.toA];
  }
}

/** Finds an enclosing collapsed unchanged replacement block (ignoring composite WidgetBefore+Text lines). */
function findCoveringFold(view: EditorView, pos: number): BlockInfo | null {
  const block = view.lineBlockAt(pos);
  if (block.type === BlockType.WidgetRange) return block;
  if (Array.isArray(block.type)) {
    return (
      block.type.find(
        (part) => part.type === BlockType.WidgetRange && part.from <= pos && pos <= part.to,
      ) ?? null
    );
  }
  return null;
}

/** Open matching context in both editors using the merge chunk coordinate map. */
function reopen(view: EditorView, pos: number, sibling?: EditorView, isA = false) {
  view.dispatch({ effects: uncollapseUnchanged.of(pos) });
  if (sibling) {
    const mapped = mapPosAcrossChunks(pos, getChunks(view.state)?.chunks ?? [], isA);
    sibling.dispatch({ effects: uncollapseUnchanged.of(mapped) });
  }
}

/** Shared vertical scrollport for all sections of the comparison. */
const diffScrollportSelector = '.sf-diff-sections';

/** Scrolls the enclosing viewport so the virtualized original-side reveal header stays visible. */
function scrollOriginalRevealIntoView(view: EditorView): void {
  const outer = view.dom.closest<HTMLElement>(diffScrollportSelector);
  const section = view.dom.closest<HTMLElement>('.sf-diff-original-reveal');
  if (!outer || !section || outer.scrollHeight <= outer.clientHeight) return;
  const outerRect = outer.getBoundingClientRect();
  const sectionRect = section.getBoundingClientRect();
  if (sectionRect.top < outerRect.top) {
    outer.scrollTop += sectionRect.top - outerRect.top;
  } else if (sectionRect.bottom > outerRect.bottom) {
    outer.scrollTop += sectionRect.bottom - outerRect.bottom;
  }
}

/** Aligns a Unified deleted match DOMRect on both vertical (sections) and horizontal (scrollDOM) axes. */
function scrollDeletedRectIntoView(view: EditorView, targetRect: DOMRect): void {
  const outer = view.dom.closest<HTMLElement>(diffScrollportSelector);
  if (outer && outer.scrollHeight > outer.clientHeight && targetRect.height > 0) {
    const outerRect = outer.getBoundingClientRect();
    if (targetRect.top < outerRect.top + 16 || targetRect.bottom > outerRect.bottom - 16) {
      const targetTop = outerRect.top + outerRect.height / 2 - targetRect.height / 2;
      outer.scrollTop += targetRect.top - targetTop;
    }
  }
  const hScroller = view.scrollDOM;
  if (hScroller.scrollWidth > hScroller.clientWidth && targetRect.width > 0) {
    const hRect = hScroller.getBoundingClientRect();
    const gutterRect = view.dom.querySelector<HTMLElement>('.cm-gutters')?.getBoundingClientRect();
    const minLeft = Math.max(hRect.left, gutterRect ? gutterRect.right : hRect.left) + 12;
    const maxRight = hRect.right - 16;
    if (targetRect.left < minLeft || targetRect.width > maxRight - minLeft) {
      hScroller.scrollLeft += targetRect.left - minLeft;
    } else if (targetRect.right > maxRight) {
      hScroller.scrollLeft += targetRect.right - maxRight;
    }
  }
}

/** Internal editor history, selection, and active-chunk anchor preserved across layout switches. */
interface DiffTransferState {
  /** Immutable CodeMirror history field value from the active working-tree editor. */
  history?: unknown;
  /** Active selection in the working-tree editor. */
  selection?: EditorSelection;
  /** Last navigated diff chunk anchor carried across Split <-> Unified remounts. */
  activeChunkAnchor?: ActiveChunkAnchor | null;
}

/** Request describing a diff match range to uncollapse and scroll into view. */
export interface CodeDiffRevealRequest {
  /** Owning diff side or unified deleted widget. */
  side: 'a' | 'b' | 'unified' | 'deleted';
  /** Inclusive start offset in the owning document (oldDoc for 'a'/'deleted', newDoc for 'b'/'unified'). */
  from: number;
  /** Exclusive end offset in the owning document. */
  to: number;
  /** Anchor offset in newDoc for Unified deleted-chunk widgets. */
  chunkFromB?: number;
  /** Chunk start offset in oldDoc for Unified deleted-chunk widgets. */
  chunkFromA?: number;
  /** Chunk end offset in oldDoc for Unified deleted-chunk widgets. */
  chunkEndA?: number;
  /** Optional resolver returning the active DOM Range once the Unified deleted widget mounts. */
  resolveTargetRange?: () => Range | null;
  /** Optional callback invoked after reveal/expansion completes so highlights repaint. */
  onAfterReveal?: () => void;
}

/** Live imperative handle exposed by CodeDiffSurface for find, navigation, and focus control. */
export interface CodeDiffHandle {
  /** Snapshot live working-side viewport and reopened offsets before teardown. */
  capturePosition: () =>
    | (Pick<DiffEntryPosition, 'selection' | 'editorScrollLeft'> & {
        /** Reopened blocks in this section. */ uncollapsedBlocks: number[];
      })
    | undefined;
  /** Restore unchanged context and optionally the working editor's position. */
  restorePosition: (blocks: number[], position?: DiffEntryPosition) => void;
  /** Focuses the working-tree editor (or unified/left view when read-only). */
  focus: () => void;
  /** Returns live underlying CodeMirror EditorView instances for the active layout. */
  getViews: () => {
    a?: EditorView;
    b?: EditorView;
    unified?: EditorView;
    originalReveal?: EditorView;
  };
  /** Uncollapses if needed and scrolls a find match into view without mutating editor selection. */
  revealMatch: (request: CodeDiffRevealRequest) => void;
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
  /** Verified current source, absent on historical panes. */
  navigation?: CodeNavigation;
  /** New identity requests a one-time range reveal. */
  navigationReveal?: CodePosition;
  /** Navigation lifetime independent of editor identity. */ visitId?: string;
  /** Acknowledge a successful symbol reveal. */ onRevealApplied?: (visitId: string) => void;
  /** File actions available for this comparison. */
  menuOptions?: EditorMenuOptions;
  /** Clears current-file targeting when a historical pane becomes active. */
  onLineTarget?: (target: EditorTarget | undefined, passive?: boolean) => void;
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
  /** Optional callback fired when a diff surface mounts or recreates its CM6 EditorView(s). */
  onSurfaceReady?: () => void;
  /** Optional fallback callback to expand all unchanged lines if targeted uncollapse is unavailable. */
  onExpandUnchanged?: () => void;
  /** Optional imperative handle. */
  handleRef?: Ref<CodeDiffHandle | null>;
}

/**
 * Unified CodeMirror 6 diff surface backed by @codemirror/merge MergeView (Split) and
 * unifiedMergeView (Unified), preserving undo/redo and selection across layout switches.
 */
export function CodeDiffSurface({
  navigation,
  navigationReveal,
  visitId,
  onRevealApplied,
  menuOptions,
  onLineTarget,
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
  onSurfaceReady,
  onExpandUnchanged,
  handleRef,
}: CodeDiffSurfaceProps) {
  const { extension, findReferences, popover } = useCodeNavigation(
    deletedFile ? undefined : navigation,
    navigationReveal,
    visitId,
  );
  const { openMenu, menu } = useEditorContextMenu(menuOptions, findReferences);
  const containerRef = useRef<HTMLDivElement>(null);
  const originalRevealContainerRef = useRef<HTMLDivElement>(null);
  const mergeViewRef = useRef<MergeView | null>(null);
  const unifiedViewRef = useRef<EditorView | null>(null);
  const originalRevealViewRef = useRef<EditorView | null>(null);
  const transferRef = useRef<DiffTransferState | undefined>(undefined);
  const jumpTimerRef = useRef<number | null>(null);
  const jumpFrameRef = useRef<number | null>(null);
  const pulsedWidgetRef = useRef<Element | null>(null);
  const revealFrameRef = useRef<number | undefined>(undefined);
  const firstChangeFrameRef = useRef<number | undefined>(undefined);
  const suppressNextFirstChangeRef = useRef(false);
  const loadedLanguageRef = useRef<Extension>([]);
  const pendingOriginalRevealRef = useRef<{
    from: number;
    to: number;
    onAfterReveal?: () => void;
  } | null>(null);
  const [originalRevealOpen, setOriginalRevealOpen] = useState(false);
  const originalRevealOpenRef = useRef(originalRevealOpen);
  originalRevealOpenRef.current = originalRevealOpen;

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
  const onSurfaceReadyRef = useRef(onSurfaceReady);
  onSurfaceReadyRef.current = onSurfaceReady;
  const onExpandUnchangedRef = useRef(onExpandUnchanged);
  onExpandUnchangedRef.current = onExpandUnchanged;
  const lineWrapRef = useRef(lineWrap);
  lineWrapRef.current = lineWrap;
  const reopened = useRef(new Set<number>());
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
    if (originalRevealViewRef.current) {
      originalRevealViewRef.current.dispatch({ effects: effect });
    }
  }, []);

  const reconfigureUnifiedMerge = useCallback((view: EditorView) => {
    const collapseOption = expandUnchangedRef.current ? undefined : COLLAPSE_UNCHANGED;
    const currentOriginal = getOriginalDoc(view.state);
    view.dispatch({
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
  }, []);

  const configureContext = useCallback(() => {
    reopened.current.clear();
    if (mergeViewRef.current) {
      mergeViewRef.current.reconfigure({
        collapseUnchanged: expandUnchangedRef.current ? undefined : COLLAPSE_UNCHANGED,
      });
    } else if (unifiedViewRef.current && !deletedFile) {
      reconfigureUnifiedMerge(unifiedViewRef.current);
    }
    onLayoutChangeRef.current?.();
  }, [deletedFile, reconfigureUnifiedMerge]);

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

  const handle = useMemo<CodeDiffHandle>(
    () => ({
      capturePosition: () => {
        const view = mergeViewRef.current?.b ?? unifiedViewRef.current;
        if (!view) return;
        const { anchor, head } = view.state.selection.main;
        return {
          editorScrollLeft: view.scrollDOM.scrollLeft,
          selection: { anchor, head },
          uncollapsedBlocks: [...reopened.current],
        };
      },
      restorePosition: (blocks, position) => {
        const view = mergeViewRef.current?.b ?? unifiedViewRef.current;
        if (!view) return;
        const doc = view.state.doc;
        // Rebuild folds against the settled buffer, not the outgoing visit's open regions.
        if (!expandUnchangedRef.current) configureContext();
        const open = (pos: number) => reopen(view, pos, mergeViewRef.current?.a);
        for (const pos of blocks) if (pos <= doc.length) open(pos);
        if (!position) return;
        const offset = (line: number, column: number) => {
          const row = doc.line(Math.min(doc.lines, line + 1));
          return Math.min(row.to, row.from + column);
        };
        const range = position.originRange;
        const selection = range
          ? {
              anchor: offset(range.line, range.character),
              head: offset(range.end_line, range.end_character),
            }
          : position.selection;
        if (selection) {
          const anchor = Math.min(selection.anchor, doc.length);
          const head = Math.min(selection.head, doc.length);
          if (range) {
            for (const pos of [anchor, head]) {
              const fold = findCoveringFold(view, pos);
              if (fold) open(fold.from);
            }
          }
          view.dispatch({ selection: { anchor, head } });
        }
        view.scrollDOM.scrollLeft = position.editorScrollLeft;
      },
      focus: () => {
        const target = mergeViewRef.current?.b ?? unifiedViewRef.current;
        target?.focus();
      },
      getViews: () =>
        mergeViewRef.current
          ? { a: mergeViewRef.current.a, b: mergeViewRef.current.b }
          : {
              unified: unifiedViewRef.current ?? undefined,
              originalReveal: originalRevealViewRef.current ?? undefined,
            },
      revealMatch: (request) => {
        if (revealFrameRef.current !== undefined) {
          cancelAnimationFrame(revealFrameRef.current);
          revealFrameRef.current = undefined;
        }
        if (firstChangeFrameRef.current !== undefined) {
          cancelAnimationFrame(firstChangeFrameRef.current);
          firstChangeFrameRef.current = undefined;
        }

        if (request.side === 'deleted') {
          const unifiedView = unifiedViewRef.current;
          if (!unifiedView) return;
          const origDoc = getOriginalDoc(unifiedView.state);
          const clampedFrom = Math.max(0, Math.min(request.from, origDoc.length));
          const clampedTo = Math.max(clampedFrom, Math.min(request.to, origDoc.length));
          const chunkFromA = request.chunkFromA ?? clampedFrom;
          const chunkEndA = request.chunkEndA ?? clampedFrom;
          const startLine = origDoc.lineAt(chunkFromA).number;
          const endLine = origDoc.lineAt(chunkEndA).number;
          const spanLines = endLine - startLine;

          // Reveal elided large deleted chunks (>2,000 lines) in a virtualized read-only original view
          // so working-tree edits, selection, and undo history stay intact without private widget hacks.
          if (spanLines > UNIFIED_DELETED_ELISION_LINES) {
            const existing = originalRevealViewRef.current;
            if (existing) {
              revealCodeRange(existing, clampedFrom, clampedTo, {
                onAfterReveal: () => {
                  scrollOriginalRevealIntoView(existing);
                  request.onAfterReveal?.();
                },
              });
            } else {
              pendingOriginalRevealRef.current = {
                from: clampedFrom,
                to: clampedTo,
                onAfterReveal: request.onAfterReveal,
              };
              setOriginalRevealOpen(true);
            }
            return;
          }

          if (originalRevealOpenRef.current) setOriginalRevealOpen(false);
          const anchorB = Math.max(
            0,
            Math.min(request.chunkFromB ?? 0, unifiedView.state.doc.length),
          );
          // Bring the owning chunk's vertical area into view so CM6 mounts the deletion widget DOM.
          const outer = unifiedView.dom.closest<HTMLElement>(diffScrollportSelector);
          if (outer && outer.scrollHeight > outer.clientHeight) {
            const anchorBlock = unifiedView.lineBlockAt(anchorB);
            const contentRect = unifiedView.contentDOM.getBoundingClientRect();
            const outerRect = outer.getBoundingClientRect();
            const estimatedTop = contentRect.top + anchorBlock.top;
            if (estimatedTop < outerRect.top + 16 || estimatedTop > outerRect.bottom - 16) {
              outer.scrollTop += estimatedTop - (outerRect.top + outerRect.height / 2);
            }
          }
          unifiedView.dispatch({
            effects: EditorView.scrollIntoView(anchorB, { y: 'center' }),
          });
          revealFrameRef.current = requestAnimationFrame(() => {
            revealFrameRef.current = undefined;
            const currentView = unifiedViewRef.current;
            if (!currentView) return;
            const activeRange = request.resolveTargetRange?.() ?? null;
            const rangeRect = activeRange?.getBoundingClientRect();
            if (rangeRect && (rangeRect.height > 0 || rangeRect.width > 0)) {
              scrollDeletedRectIntoView(currentView, rangeRect);
              request.onAfterReveal?.();
              return;
            }
            const widgetEls = Array.from(
              currentView.contentDOM.querySelectorAll<HTMLElement>('.cm-deletedChunk'),
            );
            const matchedWidget = widgetEls.find((el) => {
              try {
                return currentView.posAtDOM(el) === anchorB;
              } catch {
                return false;
              }
            });
            if (matchedWidget) {
              scrollDeletedRectIntoView(currentView, matchedWidget.getBoundingClientRect());
            }
            request.onAfterReveal?.();
          });
          return;
        }

        if (originalRevealOpenRef.current) setOriginalRevealOpen(false);
        const view =
          request.side === 'a'
            ? mergeViewRef.current?.a
            : request.side === 'b'
              ? mergeViewRef.current?.b
              : unifiedViewRef.current;
        if (!view) return;

        const max = view.state.doc.length;
        const start = Math.max(0, Math.min(request.from, max));
        const end = Math.max(start, Math.min(request.to, max));

        // Expand only a genuine collapsed unchanged replacement block, never composite WidgetBefore+Text lines.
        const fold = findCoveringFold(view, start);
        if (fold) {
          const sibling = request.side === 'a' ? mergeViewRef.current?.b : mergeViewRef.current?.a;
          reopen(view, fold.from, sibling, request.side === 'a');
          if (findCoveringFold(view, start)) {
            suppressNextFirstChangeRef.current = true;
            onExpandUnchangedRef.current?.();
          }
        }

        revealCodeRange(view, start, end, {
          outerVerticalScroller: view.dom.closest<HTMLElement>(diffScrollportSelector),
          onAfterReveal: request.onAfterReveal,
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
    [clearJumpHighlight, configureContext],
  );

  useImperativeHandle(handleRef, () => handle, [handle]);

  function reportTarget(view: EditorView, baseline: boolean, passive = false) {
    onLineTarget?.(baseline ? undefined : editorTarget(view), passive);
  }
  const reportTargetRef = useRef(reportTarget);
  reportTargetRef.current = reportTarget;

  // Capture outside CodeMirror: deletion widgets ignore editor DOM handlers.
  function handlePaneEvent(event: MouseEvent | KeyboardEvent | FocusEvent) {
    if (!(event.target instanceof Element)) return;
    const pane = event.target.closest<HTMLElement>('.cm-editor');
    if (!pane) return;
    const view = EditorView.findFromDOM(pane);
    if (!view) return;
    const baseline =
      (!editable && !navigation) ||
      deletedFile ||
      view === mergeViewRef.current?.a ||
      view === originalRevealViewRef.current ||
      !!event.target.closest('.cm-deletedChunk');
    if (
      event instanceof KeyboardEvent ||
      (event instanceof MouseEvent && event.type === 'contextmenu')
    ) {
      if (!openMenu(event, view, baseline)) return;
    }
    reportTarget(view, baseline);
  }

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
      // Virtualized row measurements change while scrolling, not the underlying diff.
      const comparisonChanged = update.transactions.some((tr) =>
        tr.effects.some((effect) => effect.is(uncollapseUnchanged) || effect.is(updateOriginalDoc)),
      );
      if (update.docChanged || comparisonChanged) {
        onLayoutChangeRef.current?.();
      }
    });

    const workingUpdateListener = EditorView.updateListener.of((update) => {
      if (!expandUnchangedRef.current) {
        for (const tr of update.transactions) {
          if (tr.docChanged)
            reopened.current = new Set([...reopened.current].map((pos) => tr.changes.mapPos(pos)));
          for (const effect of tr.effects)
            if (effect.is(uncollapseUnchanged)) reopened.current.add(effect.value);
        }
      }
      if (editableRef.current && (update.selectionSet || update.docChanged)) {
        reportTargetRef.current(update.view, false, !update.view.hasFocus);
      }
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
      extension,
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
      onSurfaceReadyRef.current?.();

      return () => {
        if (revealFrameRef.current !== undefined) {
          cancelAnimationFrame(revealFrameRef.current);
          revealFrameRef.current = undefined;
        }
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
      onSurfaceReadyRef.current?.();

      return () => {
        if (revealFrameRef.current !== undefined) {
          cancelAnimationFrame(revealFrameRef.current);
          revealFrameRef.current = undefined;
        }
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
    onSurfaceReadyRef.current?.();

    return () => {
      if (revealFrameRef.current !== undefined) {
        cancelAnimationFrame(revealFrameRef.current);
        revealFrameRef.current = undefined;
      }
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
  }, [layout, deletedFile, clearJumpHighlight, extension]);

  // Dismiss the virtualized original-side reveal pane when leaving Unified layout or closing find extensions.
  useEffect(() => {
    if (layout !== 'unified' || deletedFile || !extensions || extensions.length === 0) {
      setOriginalRevealOpen(false);
    }
  }, [layout, deletedFile, extensions]);

  // Mount a read-only virtualized original EditorView strictly when revealing an elided Unified deletion.
  useLayoutEffect(() => {
    if (!originalRevealOpen || layout !== 'unified' || deletedFile) return;
    const host = originalRevealContainerRef.current;
    if (!host) return;
    const compartments = compartmentsRef.current;
    const view = new EditorView({
      parent: host,
      state: EditorState.create({
        doc: oldDocRef.current,
        extensions: [
          ...createBaseEditorExtensions({
            readOnlyAffordances: true,
            handleSaveShortcut: false,
            onSaveRef,
          }),
          ...editableExtensions(false),
          compartments.wrap.of(lineWrapRef.current ? EditorView.lineWrapping : []),
          compartments.language.of(loadedLanguageRef.current),
          compartments.extra.of(extensionsRef.current ?? []),
        ],
      }),
    });
    originalRevealViewRef.current = view;
    // The extra row moves diff markers without resizing the main editor.
    onLayoutChangeRef.current?.();
    const pending = pendingOriginalRevealRef.current;
    pendingOriginalRevealRef.current = null;
    if (pending) {
      pending.onAfterReveal?.();
      revealCodeRange(view, pending.from, pending.to, {
        onAfterReveal: () => {
          scrollOriginalRevealIntoView(view);
          pending.onAfterReveal?.();
        },
      });
    }
    return () => {
      view.destroy();
      originalRevealViewRef.current = null;
      onLayoutChangeRef.current?.();
    };
  }, [originalRevealOpen, layout, deletedFile]);

  // Wait for the editable buffer to receive its initial disk snapshot before reading chunks.
  useEffect(() => {
    if (!revealFirstChange || !expandUnchanged) return;
    if (suppressNextFirstChangeRef.current) {
      suppressNextFirstChangeRef.current = false;
      return;
    }
    const frame = requestAnimationFrame(() => {
      firstChangeFrameRef.current = undefined;
      const view = layout === 'split' ? mergeViewRef.current?.b : unifiedViewRef.current;
      if (!view) return;
      const first = getChunks(view.state)?.chunks[0];
      if (first && first.fromB > 0) {
        view.dispatch({ effects: EditorView.scrollIntoView(first.fromB, { y: 'center' }) });
      }
    });
    firstChangeFrameRef.current = frame;
    return () => {
      cancelAnimationFrame(frame);
      if (firstChangeFrameRef.current === frame) firstChangeFrameRef.current = undefined;
    };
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
    onLayoutChangeRef.current?.();
  }, [lineWrap, layout, deletedFile, dispatchToAllViews]);

  // Reconfigure expand/collapse unchanged context in place without remounting or losing undo history.
  useEffect(() => {
    void expandUnchanged;
    configureContext();
  }, [expandUnchanged, configureContext]);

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
      loadedLanguageRef.current = support ?? [];
      dispatchToAllViews(compartmentsRef.current.language.reconfigure(loadedLanguageRef.current));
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
    if (originalRevealViewRef.current) {
      replaceViewDoc(originalRevealViewRef.current, oldDoc);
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

  // Reveal after merge configuration and the initial buffer have settled.
  const revealed = useRef<CodePosition | undefined>(undefined);
  useEffect(() => {
    if (!navigationReveal) {
      revealed.current = undefined;
      return;
    }
    if (deletedFile || revealed.current === navigationReveal) return;
    const { b, unified } = handle.getViews();
    const view = b ?? unified;
    if (!view?.state.doc.length || !newDoc.length) return;
    revealed.current = navigationReveal;
    selectSymbol(view, navigationReveal, (from, to) => {
      handle.revealMatch({ side: b ? 'b' : 'unified', from, to });
      if (visitId) onRevealApplied?.(visitId);
    });
  }, [navigationReveal, deletedFile, handle, newDoc.length, visitId, onRevealApplied]);

  const surfaceClass =
    layout === 'unified' && deletedFile ? 'sf-diff-surface sf-cm-deleted-file' : 'sf-diff-surface';
  const showOriginalReveal = originalRevealOpen && layout === 'unified' && !deletedFile;

  return (
    <div
      className={surfaceClass}
      onFocusCapture={(event) => handlePaneEvent(event.nativeEvent)}
      onPointerDownCapture={(event) => {
        preserveMenuSelection(event.nativeEvent);
        handlePaneEvent(event.nativeEvent);
      }}
      onContextMenuCapture={(event) => handlePaneEvent(event.nativeEvent)}
      onKeyDownCapture={(event) => handlePaneEvent(event.nativeEvent)}
      data-layout={layout}
      data-editable={editable && !deletedFile ? 'true' : 'false'}
    >
      {menu}
      {popover}
      {showOriginalReveal && (
        <section className="sf-diff-original-reveal" aria-label={originalRevealLabels.region}>
          <div className="sf-diff-original-reveal-head">
            <span>{originalRevealLabels.heading}</span>
            <IconButton
              icon={<CloseOutlined />}
              label={originalRevealLabels.close}
              onClick={() => setOriginalRevealOpen(false)}
            />
          </div>
          <div ref={originalRevealContainerRef} className="sf-diff-original-reveal-body" />
        </section>
      )}
      <div className="sf-diff-surface-host" ref={containerRef} />
    </div>
  );
}
