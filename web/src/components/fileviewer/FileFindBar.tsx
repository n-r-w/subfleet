import type { Extension, Text } from '@codemirror/state';
import {
  type RefObject,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import type { CodeSourceHandle } from '../codeeditor/CodeSourceSurface';
import {
  applyCodeFindPaint,
  type CodeFindPaintSpec,
  createCodeFindPlugin,
  scanSourceMatches,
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
import viewerStyles from './FileViewer.module.css';

/** Accessible copy for FileViewer's floating find bar. */
const fileFindLabels = {
  landmark: 'Find in file',
  input: 'Find in file',
  placeholder: 'Find in file…',
};

/** Padding in pixels kept around revealed matches inside Markdown preview scrollports. */
const MARKDOWN_REVEAL_PADDING_PX = 16;

/** Props bridging FileViewer state to codeFind (source mode) and domFind (Markdown Preview). */
export interface FileFindBarProps {
  /** Ref attached to the floating find input for programmatic refocus and selection. */
  fieldRef: RefObject<HTMLInputElement | null>;
  /** Surface owner identifier scoping CSS.highlights cleanup. */
  ownerId: string;
  /** True while FileViewer is the uncovered foreground surface. */
  isForegroundOwner: boolean;
  /** Active searchable file mode: virtualized CM6 source or rendered Markdown preview. */
  surfaceMode: 'source' | 'markdown';
  /** Controlled search query preserved across Markdown Preview <-> Raw transitions. */
  query: string;
  /** Live logical LF CodeMirror Text document when in source mode. */
  sourceDoc: Text;
  /** Live text version for Markdown Preview draft or disk updates. */
  markdownText?: string;
  /** Imperative CodeSourceSurface handle for CM6 decoration painting and reveal. */
  sourceHandleRef: RefObject<CodeSourceHandle | null>;
  /** Scrollable viewer body hosting the rendered document in Markdown preview mode. */
  bodyRef: RefObject<HTMLDivElement | null>;
  /** Attaches or clears the deferred CM6 ViewPlugin extension on CodeSourceSurface. */
  onCodeFindExtensions: (extensions: readonly Extension[] | undefined) => void;
  /** Updates the controlled search query. */
  onQueryChange: (next: string) => void;
  /** Closes the floating find bar. */
  onClose: () => void;
}

/** Deferred FileViewer find adapter powering virtualized CM6 source and rendered Markdown preview. */
export default function FileFindBar({
  fieldRef,
  ownerId,
  isForegroundOwner,
  surfaceMode,
  query,
  sourceDoc,
  markdownText,
  sourceHandleRef,
  bodyRef,
  onCodeFindExtensions,
  onQueryChange,
  onClose,
}: FileFindBarProps) {
  const [domRevision, setDomRevision] = useState(0);

  const pattern = useMemo(() => compileLiteralPattern(query), [query]);

  // Source mode scans the complete CM6 document reactively across virtualized lines and live edits.
  const sourceIndex = useMemo(
    () => (surfaceMode === 'source' && pattern ? scanSourceMatches(sourceDoc, pattern) : null),
    [surfaceMode, pattern, sourceDoc],
  );

  // Query-independent Markdown DOM projection recomputed only on mode, content, or observed DOM changes.
  const [markdownProjection, setMarkdownProjection] = useState<{
    mode: 'source' | 'markdown';
    revision: number;
    text: string | undefined;
    blocks: ProjectedBlock[];
  }>({ mode: 'source', revision: -1, text: undefined, blocks: [] });

  useLayoutEffect(() => {
    if (surfaceMode !== 'markdown') {
      setMarkdownProjection({
        mode: 'source',
        revision: domRevision,
        text: markdownText,
        blocks: [],
      });
      return;
    }
    const markdownRoot = bodyRef.current?.querySelector(`.${viewerStyles.markdown}`) ?? null;
    const blocks = markdownRoot ? collectReadableBlocks(markdownRoot, 'markdown') : [];
    setMarkdownProjection({ mode: 'markdown', revision: domRevision, text: markdownText, blocks });
  }, [surfaceMode, domRevision, markdownText, bodyRef]);

  const markdownMatches = useMemo<BlockMatch[]>(
    () =>
      surfaceMode === 'markdown' && pattern
        ? findBlockMatches(markdownProjection.blocks, pattern)
        : [],
    [surfaceMode, pattern, markdownProjection.blocks],
  );

  // Refresh Markdown projection when foreground ownership resumes after potential unobserved DOM changes.
  const prevForegroundRef = useRef(isForegroundOwner);
  useLayoutEffect(() => {
    const resumed = !prevForegroundRef.current && isForegroundOwner;
    prevForegroundRef.current = isForegroundOwner;
    if (resumed && surfaceMode === 'markdown') {
      setDomRevision((value) => value + 1);
    }
  }, [isForegroundOwner, surfaceMode]);

  // Observe async Markdown embeds (KaTeX, diagram fallbacks) and <details open> changes while foreground.
  useEffect(() => {
    if (surfaceMode !== 'markdown' || !isForegroundOwner) return;
    const markdownRoot = bodyRef.current?.querySelector(`.${viewerStyles.markdown}`) ?? null;
    if (!markdownRoot) return;
    let frame: number | undefined;
    const observer = new MutationObserver(() => {
      if (frame !== undefined) return;
      frame = requestAnimationFrame(() => {
        frame = undefined;
        setDomRevision((value) => value + 1);
      });
    });
    observer.observe(markdownRoot, {
      subtree: true,
      childList: true,
      characterData: true,
      attributes: true,
      attributeFilter: ['open', 'hidden'],
    });
    return () => {
      observer.disconnect();
      if (frame !== undefined) cancelAnimationFrame(frame);
    };
  }, [surfaceMode, isForegroundOwner, bodyRef]);

  const scanReady =
    surfaceMode === 'source' ||
    (markdownProjection.mode === 'markdown' &&
      markdownProjection.revision === domRevision &&
      markdownProjection.text === markdownText);
  const total = surfaceMode === 'source' ? (sourceIndex?.count ?? 0) : markdownMatches.length;

  const {
    activeIndex: clampedIndex,
    revealNonce,
    step: handleStep,
  } = useLocalFindCursor({
    revealKey: query ? `${surfaceMode}\0${query}` : '',
    ready: scanReady,
    total,
  });

  // Build the latest CM6 paint spec with sorted offsets so long lines stay strictly viewport-bounded.
  const currentSourcePaintSpec = useMemo<CodeFindPaintSpec>(() => {
    if (surfaceMode !== 'source' || !isForegroundOwner || !pattern || !sourceIndex) {
      return { pattern: null, activeRange: null };
    }
    const from = clampedIndex >= 0 ? sourceIndex.offsets[clampedIndex * 2] : undefined;
    const to = clampedIndex >= 0 ? sourceIndex.offsets[clampedIndex * 2 + 1] : undefined;
    const activeRange = from !== undefined && to !== undefined ? { from, to } : null;
    return { pattern, activeRange, offsets: sourceIndex.offsets };
  }, [surfaceMode, isForegroundOwner, pattern, sourceIndex, clampedIndex]);

  const paintSpecRef = useRef<CodeFindPaintSpec>(currentSourcePaintSpec);
  paintSpecRef.current = currentSourcePaintSpec;

  const codeFindExtensions = useMemo<readonly Extension[]>(
    () => [createCodeFindPlugin({ getInitialSpec: () => paintSpecRef.current })],
    [],
  );

  // Attach CM6 find ViewPlugin strictly while in source mode; remove on close or mode switch.
  useLayoutEffect(() => {
    if (surfaceMode === 'source') {
      onCodeFindExtensions(codeFindExtensions);
    } else {
      onCodeFindExtensions(undefined);
    }
    return () => {
      onCodeFindExtensions(undefined);
    };
  }, [surfaceMode, codeFindExtensions, onCodeFindExtensions]);

  // Push updated two-tier CM6 mark paint specs after extensions reconfigure and on every state change.
  useEffect(() => {
    if (surfaceMode !== 'source') return;
    applyCodeFindPaint(sourceHandleRef.current?.getView(), currentSourcePaintSpec);
  }, [surfaceMode, currentSourcePaintSpec, sourceHandleRef]);

  // Paint viewport-bounded CSS.highlights in Markdown Preview and repaint smoothly on scroll.
  const paintMarkdownHighlights = useCallback(() => {
    if (
      surfaceMode !== 'markdown' ||
      !isForegroundOwner ||
      !pattern ||
      markdownMatches.length === 0
    ) {
      clearOwnedHighlights(ownerId);
      return;
    }
    const viewportRect = bodyRef.current?.getBoundingClientRect() ?? null;
    const bounded = buildBoundedHighlightRanges(
      markdownProjection.blocks,
      markdownMatches,
      clampedIndex,
      viewportRect,
    );
    setFindHighlights(ownerId, bounded);
  }, [
    surfaceMode,
    isForegroundOwner,
    pattern,
    markdownProjection.blocks,
    markdownMatches,
    clampedIndex,
    ownerId,
    bodyRef,
  ]);

  useLayoutEffect(() => {
    paintMarkdownHighlights();
    return () => {
      clearOwnedHighlights(ownerId);
    };
  }, [paintMarkdownHighlights, ownerId]);

  useEffect(() => {
    if (surfaceMode !== 'markdown' || !isForegroundOwner || markdownMatches.length === 0) return;
    const scroller = bodyRef.current;
    if (!scroller) return;
    let frame: number | undefined;
    const onScroll = () => {
      if (frame !== undefined) return;
      frame = requestAnimationFrame(() => {
        frame = undefined;
        paintMarkdownHighlights();
      });
    };
    scroller.addEventListener('scroll', onScroll, { passive: true });
    return () => {
      scroller.removeEventListener('scroll', onScroll);
      if (frame !== undefined) cancelAnimationFrame(frame);
    };
  }, [surfaceMode, isForegroundOwner, markdownMatches.length, bodyRef, paintMarkdownHighlights]);

  // Reveal the active match on query change, mode switch, or explicit step (never while editing text).
  const lastRevealedNonceRef = useRef(0);
  useEffect(() => {
    if (revealNonce === 0 || revealNonce === lastRevealedNonceRef.current) return;
    if (!isForegroundOwner || clampedIndex < 0) return;
    lastRevealedNonceRef.current = revealNonce;

    if (surfaceMode === 'source' && sourceIndex && clampedIndex < sourceIndex.count) {
      const from = sourceIndex.offsets[clampedIndex * 2];
      const to = sourceIndex.offsets[clampedIndex * 2 + 1];
      if (from !== undefined && to !== undefined) {
        sourceHandleRef.current?.revealMatch(from, to);
      }
      return;
    }

    if (surfaceMode === 'markdown' && clampedIndex < markdownMatches.length) {
      const hit = markdownMatches[clampedIndex];
      if (!hit) return;
      const block = markdownProjection.blocks[hit.blockIndex];
      if (!block) return;
      const ranges = materializeBlockMatch(block, hit.start, hit.end);
      const first = ranges[0];
      if (first) {
        // Account for sticky fenced code block headers so upward stepping never lands beneath .sf-md-code-head.
        const startEl =
          first.startContainer instanceof HTMLElement
            ? first.startContainer
            : first.startContainer.parentElement;
        const stickyCodeHead = startEl
          ?.closest('.sf-md-code')
          ?.querySelector<HTMLElement>('.sf-md-code-head');
        const bodyRect = bodyRef.current?.getBoundingClientRect();
        const stickyTopClearance =
          stickyCodeHead && bodyRect
            ? bodyRect.top +
              stickyCodeHead.getBoundingClientRect().height +
              MARKDOWN_REVEAL_PADDING_PX
            : undefined;
        revealRangeInScrollports(first, bodyRef.current, {
          padding: MARKDOWN_REVEAL_PADDING_PX,
          topClearance: stickyTopClearance,
        });
        paintMarkdownHighlights();
      }
    }
  }, [
    revealNonce,
    isForegroundOwner,
    clampedIndex,
    surfaceMode,
    sourceIndex,
    sourceHandleRef,
    markdownProjection.blocks,
    markdownMatches,
    bodyRef,
    paintMarkdownHighlights,
  ]);

  return (
    <FindBar
      fieldRef={fieldRef}
      ariaLabel={fileFindLabels.landmark}
      inputLabel={fileFindLabels.input}
      placeholder={fileFindLabels.placeholder}
      query={query}
      activeIndex={clampedIndex}
      total={total}
      onQueryChange={onQueryChange}
      onStep={handleStep}
      onClose={onClose}
    />
  );
}
