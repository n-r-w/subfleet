import type { Extension } from '@codemirror/state';
import {
  type RefObject,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import type { CodeDiffHandle } from '../codeeditor/CodeDiffSurface';
import {
  applyCodeFindPaint,
  type CodeFindPaintSpec,
  collectUnifiedDeletedHighlightRanges,
  createCodeFindPlugin,
  type DiffCodeMatch,
  scanDiffViewMatches,
} from '../find/codeFind';
import {
  type BlockMatch,
  buildBoundedHighlightRanges,
  clearOwnedHighlights,
  collectReadableBlocks,
  compileLiteralPattern,
  findBlockMatches,
  materializeBlockMatch,
  type ProjectedBlock,
  revealRangeInScrollports,
  setFindHighlights,
} from '../find/domFind';
import { FindBar, useLocalFindCursor } from '../find/FindBar';

/** Accessible copy for DiffView's floating find bar. */
const diffFindLabels = {
  landmark: 'Find in diff',
  input: 'Find in diff',
  placeholder: 'Find in diff…',
};

/** Padding in pixels kept around revealed plain-patch matches inside .sf-diff-body. */
const PLAIN_PATCH_REVEAL_PADDING_PX = 16;

/** Vertical overscan in pixels when materializing plain-patch DOM ranges. */
const PLAIN_PATCH_OVERSCAN_PX = 300;

/** Minimal descriptor for one searchable section rendered inside DiffView. */
export interface DiffFindSectionDescriptor {
  /** Stable section key matching displayedSections in DiffView. */
  key: string;
  /** Text sections use CM6 CodeDiffSurface; metadata sections render plain <pre> patches. */
  kind: 'text' | 'metadata';
}

/** Compact per-section scan result retaining native code offsets or plain blocks without per-hit wrappers. */
type DiffSectionScan =
  | {
      /** Text diff section backed by CodeMirror Split or Unified views. */
      kind: 'code';
      /** Owning section key. */
      sectionKey: string;
      /** Starting match ordinal across all displayed sections. */
      startOrdinal: number;
      /** Visual-order code matches in this section. */
      matches: DiffCodeMatch[];
      /** Pre-bucketed sorted [from, to] offsets per CM6 view side for O(log N) visible decoration slicing. */
      offsets: { a: number[]; b: number[]; unified: number[]; deleted: number[] };
    }
  | {
      /** Plain metadata patch section backed by domFind blocks. */
      kind: 'plain';
      /** Owning section key. */
      sectionKey: string;
      /** Starting match ordinal across all displayed sections. */
      startOrdinal: number;
      /** Projected <pre> blocks for this section. */
      blocks: ProjectedBlock[];
      /** Visual-order block matches inside this section. */
      matches: BlockMatch[];
    };

/** Resolved active match for the currently selected combined ordinal across diff sections. */
type ActiveDiffMatch =
  | {
      /** Active match inside a CodeMirror diff section. */
      kind: 'code';
      /** Owning section key. */
      sectionKey: string;
      /** Active code match metadata. */
      match: DiffCodeMatch;
    }
  | {
      /** Active match inside a plain metadata patch <pre>. */
      kind: 'plain';
      /** Owning section key. */
      sectionKey: string;
      /** Projected block owning the active match. */
      block: ProjectedBlock;
      /** Inclusive start offset in block.text. */
      start: number;
      /** Exclusive end offset in block.text. */
      end: number;
    };

/** Resolves one global match ordinal to its owning section and local match without flattening arrays. */
function resolveActiveDiffMatch(
  sectionScans: readonly DiffSectionScan[],
  ordinal: number,
): ActiveDiffMatch | null {
  if (ordinal < 0) return null;
  for (const scan of sectionScans) {
    const localIndex = ordinal - scan.startOrdinal;
    if (localIndex < 0 || localIndex >= scan.matches.length) continue;
    if (scan.kind === 'code') {
      const match = scan.matches[localIndex];
      return match ? { kind: 'code', sectionKey: scan.sectionKey, match } : null;
    }
    const hit = scan.matches[localIndex];
    const block = hit ? scan.blocks[hit.blockIndex] : undefined;
    return hit && block
      ? { kind: 'plain', sectionKey: scan.sectionKey, block, start: hit.start, end: hit.end }
      : null;
  }
  return null;
}

/** Props bridging DiffView sections to codeFind (CM6 sections) and domFind (plain metadata patches). */
export interface DiffFindBarProps {
  /** Ref attached to the floating find input for programmatic refocus and selection. */
  fieldRef: RefObject<HTMLInputElement | null>;
  /** Surface owner identifier scoping CSS.highlights cleanup. */
  ownerId: string;
  /** True while DiffView is the uncovered foreground surface. */
  isForegroundOwner: boolean;
  /** Controlled search query preserved across Split <-> Unified and Word wrap switches. */
  query: string;
  /** Ordered searchable diff sections displayed in visual top-to-bottom order. */
  sections: readonly DiffFindSectionDescriptor[];
  /** Active diff layout ('split' or 'unified'). */
  layout: 'split' | 'unified';
  /** Word wrap flag; changing wrap repaints visible highlights without rescanning or resetting index. */
  lineWrap: boolean;
  /** Monotonic counter bumped when CodeDiffSurface mounts/remounts or refreshes documents. */
  surfaceVersion: number;
  /** Registry of mounted CodeDiffHandle instances keyed by section key. */
  sectionHandlesRef: RefObject<Map<string, CodeDiffHandle>>;
  /** Container holding all rendered diff sections (including plain <pre> metadata patches). */
  sectionsContainerRef: RefObject<HTMLDivElement | null>;
  /** Scrollable .sf-diff-body viewport for bounding DOM ranges and revealing matches. */
  diffBodyRef: RefObject<HTMLDivElement | null>;
  /** Attaches or clears the deferred CM6 ViewPlugin extension on all CodeDiffSurface instances. */
  onCodeFindExtensions: (extensions: readonly Extension[] | undefined) => void;
  /** Updates the controlled search query. */
  onQueryChange: (next: string) => void;
  /** Closes the floating find bar. */
  onClose: () => void;
}

/** Locates the rendered plain-patch <pre> element for a metadata section key. */
function findPlainPatchElement(container: HTMLElement | null, sectionKey: string): Element | null {
  if (!container) return null;
  for (const el of container.querySelectorAll<HTMLElement>('[data-diff-plain-key]')) {
    if (el.dataset.diffPlainKey === sectionKey) return el;
  }
  return null;
}

/** Deferred DiffView find adapter unifying Split, Unified, multi-section, and plain metadata patch search. */
export default function DiffFindBar({
  fieldRef,
  ownerId,
  isForegroundOwner,
  query,
  sections,
  layout,
  lineWrap,
  surfaceVersion,
  sectionHandlesRef,
  sectionsContainerRef,
  diffBodyRef,
  onCodeFindExtensions,
  onQueryChange,
  onClose,
}: DiffFindBarProps) {
  const [contentRevision, setContentRevision] = useState(0);
  const [scanState, setScanState] = useState<{
    query: string;
    ready: boolean;
    total: number;
    sections: DiffSectionScan[];
  }>({ query: '', ready: true, total: 0, sections: [] });

  const pattern = useMemo(() => compileLiteralPattern(query), [query]);
  const patternRef = useRef<RegExp | null>(pattern);
  patternRef.current = pattern;
  const foregroundRef = useRef(isForegroundOwner);
  foregroundRef.current = isForegroundOwner;

  const paintCodeRef = useRef<() => void>(() => {});
  const paintDomRef = useRef<() => Range | null>(() => null);
  const domFrameRef = useRef<number | undefined>(undefined);
  const scheduleDomPaint = useCallback(() => {
    if (domFrameRef.current !== undefined) return;
    domFrameRef.current = requestAnimationFrame(() => {
      domFrameRef.current = undefined;
      paintDomRef.current();
    });
  }, []);

  useEffect(
    () => () => {
      if (domFrameRef.current !== undefined) {
        cancelAnimationFrame(domFrameRef.current);
        domFrameRef.current = undefined;
      }
    },
    [],
  );

  // One shared CM6 ViewPlugin instance notifies on content/chunk changes (never on Word wrap) and deleted-widget paints.
  const codeFindExtensions = useMemo<readonly Extension[]>(
    () => [
      createCodeFindPlugin({
        getInitialSpec: (): CodeFindPaintSpec => ({
          pattern: foregroundRef.current ? patternRef.current : null,
          activeRange: null,
        }),
        onContentChange: () => {
          setContentRevision((value) => value + 1);
        },
        onDeletedDomUpdate: scheduleDomPaint,
      }),
    ],
    [scheduleDomPaint],
  );

  useLayoutEffect(() => {
    onCodeFindExtensions(codeFindExtensions);
    return () => {
      onCodeFindExtensions(undefined);
    };
  }, [codeFindExtensions, onCodeFindExtensions]);

  // Scan all sections in visual top-to-bottom order on query, section, layout, refresh, or live-edit changes (never on lineWrap).
  useLayoutEffect(() => {
    void layout;
    void surfaceVersion;
    void contentRevision;
    if (!pattern) {
      setScanState({ query, ready: true, total: 0, sections: [] });
      return;
    }
    let allReady = true;
    let totalCount = 0;
    const scannedSections: DiffSectionScan[] = [];
    for (const section of sections) {
      if (section.kind === 'text') {
        const handle = sectionHandlesRef.current.get(section.key);
        if (!handle) {
          allReady = false;
          continue;
        }
        const hits = scanDiffViewMatches(handle.getViews(), pattern);
        const offsets = {
          a: [] as number[],
          b: [] as number[],
          unified: [] as number[],
          deleted: [] as number[],
        };
        for (const hit of hits) {
          offsets[hit.side].push(hit.from, hit.to);
        }
        scannedSections.push({
          kind: 'code',
          sectionKey: section.key,
          startOrdinal: totalCount,
          matches: hits,
          offsets,
        });
        totalCount += hits.length;
        continue;
      }
      const preEl = findPlainPatchElement(sectionsContainerRef.current, section.key);
      if (!preEl) continue;
      const blocks = collectReadableBlocks(preEl, 'plain');
      const blockHits = findBlockMatches(blocks, pattern);
      if (blockHits.length > 0) {
        scannedSections.push({
          kind: 'plain',
          sectionKey: section.key,
          startOrdinal: totalCount,
          blocks,
          matches: blockHits,
        });
        totalCount += blockHits.length;
      }
    }
    setScanState({ query, ready: allReady, total: totalCount, sections: scannedSections });
  }, [
    query,
    pattern,
    sections,
    layout,
    surfaceVersion,
    contentRevision,
    sectionHandlesRef,
    sectionsContainerRef,
  ]);

  const total = scanState.total;
  const {
    activeIndex: clampedIndex,
    revealNonce,
    step: handleStep,
  } = useLocalFindCursor({
    revealKey: query,
    ready: scanState.query === query && scanState.ready,
    total,
  });

  const activeItem = useMemo(
    () => resolveActiveDiffMatch(scanState.sections, clampedIndex),
    [scanState.sections, clampedIndex],
  );

  // Index scanned code section offsets by section key for O(1) lookup during CM6 paint.
  const codeOffsetsBySection = useMemo(() => {
    const map = new Map<
      string,
      { a: number[]; b: number[]; unified: number[]; deleted: number[] }
    >();
    for (const scan of scanState.sections) {
      if (scan.kind === 'code') map.set(scan.sectionKey, scan.offsets);
    }
    return map;
  }, [scanState.sections]);

  // Paint CM6 ViewPlugin marks across every mounted text section (Split a/b, Unified, and originalReveal).
  const paintCodeViews = useCallback(() => {
    const effectivePattern = isForegroundOwner ? pattern : null;
    for (const section of sections) {
      if (section.kind !== 'text') continue;
      const handle = sectionHandlesRef.current.get(section.key);
      if (!handle) continue;
      const views = handle.getViews();
      const offsets = codeOffsetsBySection.get(section.key);
      const isSectionActive =
        isForegroundOwner && activeItem?.kind === 'code' && activeItem.sectionKey === section.key;

      if (views.a) {
        const activeRange =
          isSectionActive && activeItem.match.side === 'a'
            ? { from: activeItem.match.from, to: activeItem.match.to }
            : null;
        applyCodeFindPaint(views.a, {
          pattern: effectivePattern,
          activeRange,
          offsets: effectivePattern ? offsets?.a : undefined,
        });
      }
      if (views.b) {
        const activeRange =
          isSectionActive && activeItem.match.side === 'b'
            ? { from: activeItem.match.from, to: activeItem.match.to }
            : null;
        applyCodeFindPaint(views.b, {
          pattern: effectivePattern,
          activeRange,
          offsets: effectivePattern ? offsets?.b : undefined,
        });
      }
      if (views.unified) {
        const activeRange =
          isSectionActive && activeItem.match.side === 'unified'
            ? { from: activeItem.match.from, to: activeItem.match.to }
            : null;
        applyCodeFindPaint(views.unified, {
          pattern: effectivePattern,
          activeRange,
          offsets: effectivePattern ? offsets?.unified : undefined,
        });
      }
      if (views.originalReveal) {
        const activeRange =
          isSectionActive && activeItem.match.side === 'deleted'
            ? { from: activeItem.match.from, to: activeItem.match.to }
            : null;
        applyCodeFindPaint(views.originalReveal, {
          pattern: effectivePattern,
          activeRange,
          offsets: effectivePattern ? offsets?.deleted : undefined,
        });
      }
    }
  }, [isForegroundOwner, pattern, sections, activeItem, codeOffsetsBySection, sectionHandlesRef]);

  paintCodeRef.current = paintCodeViews;

  useEffect(() => {
    void layout;
    void surfaceVersion;
    paintCodeViews();
  }, [layout, surfaceVersion, paintCodeViews]);

  // Aggregate Unified .cm-deletedChunk widget highlights and plain <pre> patch highlights into one CSS.highlights update.
  const paintDomHighlights = useCallback((): Range | null => {
    if (!isForegroundOwner || !pattern || total === 0) {
      clearOwnedHighlights(ownerId);
      return null;
    }
    const viewportRect = diffBodyRef.current?.getBoundingClientRect() ?? null;
    const allMatchRanges: Range[] = [];
    const allActiveRanges: Range[] = [];

    for (const scan of scanState.sections) {
      if (scan.kind === 'code') {
        const views = sectionHandlesRef.current.get(scan.sectionKey)?.getViews();
        if (!views?.unified) continue;
        const activeDeleted =
          activeItem?.kind === 'code' &&
          activeItem.sectionKey === scan.sectionKey &&
          activeItem.match.side === 'deleted'
            ? activeItem.match
            : null;
        const deleted = collectUnifiedDeletedHighlightRanges(
          views.unified,
          pattern,
          activeDeleted,
          viewportRect,
          { skipElidedChunks: Boolean(views.originalReveal) },
        );
        for (const range of deleted.matches) allMatchRanges.push(range);
        for (const range of deleted.active) allActiveRanges.push(range);
        continue;
      }

      // Plain metadata patch section: reuse scan-time blocks and matches directly with zero per-scroll rebuild.
      const localActive =
        clampedIndex >= scan.startOrdinal && clampedIndex < scan.startOrdinal + scan.matches.length
          ? clampedIndex - scan.startOrdinal
          : -1;
      const boundedPlain = buildBoundedHighlightRanges(
        scan.blocks,
        scan.matches,
        localActive,
        viewportRect,
        PLAIN_PATCH_OVERSCAN_PX,
      );
      for (const range of boundedPlain.matches) allMatchRanges.push(range);
      for (const range of boundedPlain.active) allActiveRanges.push(range);
    }

    setFindHighlights(ownerId, { matches: allMatchRanges, active: allActiveRanges });
    return allActiveRanges[0] ?? null;
  }, [
    isForegroundOwner,
    pattern,
    total,
    scanState.sections,
    clampedIndex,
    activeItem,
    ownerId,
    diffBodyRef,
    sectionHandlesRef,
  ]);

  paintDomRef.current = paintDomHighlights;

  // Repaint DOM highlights on match/layout/wrap changes without rescanning matches on Word wrap.
  useLayoutEffect(() => {
    void lineWrap;
    paintDomHighlights();
    return () => {
      clearOwnedHighlights(ownerId);
    };
  }, [paintDomHighlights, lineWrap, ownerId]);

  useEffect(() => {
    if (!isForegroundOwner || total === 0) return;
    const scroller = diffBodyRef.current;
    if (!scroller) return;
    const onScroll = () => scheduleDomPaint();
    scroller.addEventListener('scroll', onScroll, { passive: true });
    return () => {
      scroller.removeEventListener('scroll', onScroll);
    };
  }, [isForegroundOwner, total, diffBodyRef, scheduleDomPaint]);

  // Reveal active match on query change or explicit step (never while editing working-tree text).
  const lastRevealedNonceRef = useRef(0);
  useEffect(() => {
    if (revealNonce === 0 || revealNonce === lastRevealedNonceRef.current) return;
    if (!isForegroundOwner || !activeItem) return;
    lastRevealedNonceRef.current = revealNonce;

    if (activeItem.kind === 'code') {
      const handle = sectionHandlesRef.current.get(activeItem.sectionKey);
      const isDeleted = activeItem.match.side === 'deleted';
      handle?.revealMatch({
        ...activeItem.match,
        resolveTargetRange: isDeleted ? () => paintDomRef.current() : undefined,
        onAfterReveal: isDeleted
          ? () => {
              requestAnimationFrame(() => {
                paintCodeRef.current();
                paintDomRef.current();
              });
            }
          : scheduleDomPaint,
      });
      return;
    }

    const ranges = materializeBlockMatch(activeItem.block, activeItem.start, activeItem.end);
    const first = ranges[0];
    if (first) {
      revealRangeInScrollports(first, diffBodyRef.current, {
        padding: PLAIN_PATCH_REVEAL_PADDING_PX,
      });
      paintDomHighlights();
    }
  }, [
    revealNonce,
    isForegroundOwner,
    activeItem,
    sectionHandlesRef,
    diffBodyRef,
    scheduleDomPaint,
    paintDomHighlights,
  ]);

  return (
    <FindBar
      fieldRef={fieldRef}
      ariaLabel={diffFindLabels.landmark}
      inputLabel={diffFindLabels.input}
      placeholder={diffFindLabels.placeholder}
      query={query}
      activeIndex={clampedIndex}
      total={total}
      onQueryChange={onQueryChange}
      onStep={handleStep}
      onClose={onClose}
    />
  );
}
