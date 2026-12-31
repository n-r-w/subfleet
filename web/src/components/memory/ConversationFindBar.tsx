import { useQuery } from '@tanstack/react-query';
import { type RefObject, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { findInConversation } from '../../api/client';
import type { WebConversationFindMatch } from '../../api/types';
import { type MemoryJump, memoryJump } from '../../state/memoryJump';
import { memoryKey } from '../../state/memoryQueries';
import { nextReadSequence } from '../../state/readSequence';
import {
  clearOwnedHighlights,
  collectReadableBlocks,
  compileLiteralPattern,
  findBlockMatches,
  materializeBlockMatch,
  revealRangeInScroller,
  setFindHighlights,
} from '../find/domFind';
import { FindBar } from '../find/FindBar';
import { historyPlacementAttribute } from '../stream/useHistorySeek';
import { ReadIssue } from '../ui/ReadIssue';

/** The find endpoint caps each page to this many matching entries. */
const PAGE_SIZE = 200;
/** Minimum characters and typing debounce for server-backed conversation search. */
const MIN_FIND_CHARS = 3;
const FIND_DEBOUNCE_MS = 180;
/** Vertical overscan in pixels when highlighting non-landed mounted transcript rows. */
const ROW_HIGHLIGHT_OVERSCAN_PX = 300;

/** Accessible copy for the conversation find bar. */
const conversationFindLabels = {
  landmark: 'Find in conversation',
  input: 'Find in full history',
  placeholder: 'Find (min 3 chars)…',
};

/** Reveals a match inside its bounded preview (if any) and the enclosing transcript. */
function revealPayloadRange(
  range: Range,
  stream: HTMLElement,
  token: number,
  bar?: Element | null,
): boolean {
  const parent = range.startContainer.parentElement;
  const payload = parent?.closest<HTMLElement>(
    '.sf-payload-viewport[data-bounded="true"] > .sf-payload-scroll',
  );
  const virtual = parent?.closest<HTMLElement>('[data-virtuoso-scroller]');
  // Disclosure can mount before Virtuoso places the row, which can still remount the preview.
  if (virtual?.clientHeight && virtual.getAttribute(historyPlacementAttribute) !== String(token)) {
    return false;
  }
  if (
    payload &&
    (!payload.clientHeight ||
      (payload.scrollHeight > payload.clientHeight && !revealRangeInScroller(range, payload)))
  ) {
    return false;
  }
  // Remeasure the range after moving the bounded preview scrollport.
  const transcript = virtual ?? stream;
  return (
    transcript.scrollHeight <= transcript.clientHeight ||
    revealRangeInScroller(range, transcript, {
      topClearance: bar?.getBoundingClientRect().bottom,
    })
  );
}

/** Collects conversation DOM Range hits inside a single transcript entry element. */
function collectRowRanges(row: Element, pattern: RegExp): Range[] {
  const blocks = collectReadableBlocks(row, 'conversation');
  const matches = findBlockMatches(blocks, pattern);
  const ranges: Range[] = [];
  for (const hit of matches) {
    const block = blocks[hit.blockIndex];
    if (!block) continue;
    for (const range of materializeBlockMatch(block, hit.start, hit.end)) {
      ranges.push(range);
    }
  }
  return ranges;
}

/** Highlights mounted conversation rows (subtle tint) and the active landed entry without mutating DOM. */
function useVisibleConversationHighlights({
  field,
  ownerId,
  isForegroundOwner,
  mountedRowQuery,
  landing,
}: {
  /** Find input inside the enclosing .sf-stream-body. */
  field: RefObject<HTMLInputElement | null>;
  /** Surface owner ID preventing stale cleanup races across surface handoffs. */
  ownerId: string;
  /** True while this conversation owns foreground highlight painting. */
  isForegroundOwner: boolean;
  /** Active query painted across visible mounted non-landed rows, or empty when inactive. */
  mountedRowQuery: string;
  /** Accepted server landing carrying the active entry's query and reveal token. */
  landing?: MemoryJump;
}) {
  const landedQuery = landing?.findQuery ?? '';
  const landingToken = landing?.token;
  const revealedTokenRef = useRef<number | undefined>(undefined);

  useLayoutEffect(() => {
    if (!isForegroundOwner) {
      clearOwnedHighlights(ownerId);
      return;
    }
    const stream = field.current?.closest<HTMLElement>('.sf-stream-body');
    const bar = field.current?.closest('.sf-findbar');
    if (!stream || (!mountedRowQuery && !landedQuery)) {
      clearOwnedHighlights(ownerId);
      return;
    }
    const mountedPattern = compileLiteralPattern(mountedRowQuery);
    const activePattern = compileLiteralPattern(landedQuery);
    let landedRoot: Element | null = null;
    let revealed = landingToken !== undefined && revealedTokenRef.current === landingToken;
    let frame: number | undefined;

    function update() {
      if (frame !== undefined) {
        cancelAnimationFrame(frame);
        frame = undefined;
      }
      if (!stream) return;

      const nextLanded = stream.querySelector('.sf-memory-landed');
      if (nextLanded !== landedRoot && landingToken !== revealedTokenRef.current) {
        revealed = false;
      }
      landedRoot = nextLanded;

      const activeRanges =
        landedRoot && activePattern ? collectRowRanges(landedRoot, activePattern) : [];

      const matchRanges: Range[] = [];
      if (mountedPattern) {
        const scroller = stream.querySelector<HTMLElement>('[data-virtuoso-scroller]') ?? stream;
        const viewportRect = scroller.getBoundingClientRect();
        const hasViewport = viewportRect.height > 0;
        const rows = stream.querySelectorAll('[data-find-row]:not(.sf-memory-landed)');
        for (const row of rows) {
          if (hasViewport) {
            const rect = row.getBoundingClientRect();
            if (
              (rect.height > 0 || rect.top !== 0) &&
              (rect.bottom < viewportRect.top - ROW_HIGHLIGHT_OVERSCAN_PX ||
                rect.top > viewportRect.bottom + ROW_HIGHLIGHT_OVERSCAN_PX)
            ) {
              continue;
            }
          }
          for (const range of collectRowRanges(row, mountedPattern)) {
            matchRanges.push(range);
          }
        }
      }

      setFindHighlights(ownerId, { matches: matchRanges, active: activeRanges });

      const firstActive = activeRanges[0];
      if (revealed || !firstActive || landingToken === undefined) return;
      revealed = revealPayloadRange(firstActive, stream, landingToken, bar);
      if (revealed) {
        revealedTokenRef.current = landingToken;
        return;
      }
      // A freshly mounted disclosure body may not have measured its scrollports yet.
      frame = requestAnimationFrame(() => {
        frame = undefined;
        if (!stream || landingToken === undefined) return;
        const done = revealPayloadRange(firstActive, stream, landingToken, bar);
        if (done) {
          revealed = true;
          revealedTokenRef.current = landingToken;
        }
      });
    }

    update();
    const observer = new MutationObserver((records) => {
      const nextLanded = stream.querySelector('.sf-memory-landed');
      if (
        nextLanded !== landedRoot ||
        records.some(
          ({ target, attributeName }) =>
            attributeName === historyPlacementAttribute ||
            landedRoot?.contains(target) ||
            (target instanceof Element &&
              Boolean(target.closest('[data-find-row], [data-virtuoso-scroller]'))),
        )
      ) {
        update();
      }
    });
    observer.observe(stream, {
      subtree: true,
      childList: true,
      characterData: true,
      attributes: true,
      attributeFilter: ['class', 'open', 'data-tool-detail-state', historyPlacementAttribute],
    });
    const scroller = stream.querySelector<HTMLElement>('[data-virtuoso-scroller]') ?? stream;
    let scrollFrame: number | undefined;
    const onScroll = () => {
      if (scrollFrame !== undefined) return;
      scrollFrame = requestAnimationFrame(() => {
        scrollFrame = undefined;
        update();
      });
    };
    scroller.addEventListener('scroll', onScroll, { passive: true });
    return () => {
      observer.disconnect();
      scroller.removeEventListener('scroll', onScroll);
      if (frame !== undefined) cancelAnimationFrame(frame);
      if (scrollFrame !== undefined) cancelAnimationFrame(scrollFrame);
      clearOwnedHighlights(ownerId);
    };
  }, [field, ownerId, isForegroundOwner, mountedRowQuery, landedQuery, landingToken]);
}

/** Props for the server-backed conversation and subagent find adapter. */
export interface ConversationFindBarProps {
  /** Ref attached to the floating input so headers and shortcuts can refocus without remounting. */
  field: RefObject<HTMLInputElement | null>;
  /** Accepted stream landing, including its unique navigation token. */
  landing?: MemoryJump;
  /** Open main chat when finding outside Subagent Detail. */
  taskId?: string;
  /** Open delegated session when finding inside Subagent Detail. */
  sessionId?: string;
  /** Controlled query persisted per conversation identity across center-stage inspections. */
  query: string;
  /** Controlled match index persisted per conversation identity. */
  selected?: number;
  /** Controlled query setter. */
  onQueryChange: (next: string) => void;
  /** Controlled selection setter. */
  onSelectedChange: (next: number | undefined) => void;
  /** Surface owner ID scoping CSS.highlights cleanup. */
  ownerId: string;
  /** True while this conversation owns foreground highlight painting. */
  isForegroundOwner: boolean;
  /** Loads and highlights the selected server entry. */
  onMatch: (jump?: MemoryJump) => void;
  /** Closes the floating find bar. */
  onClose: () => void;
}

/** Non-modal controls for finding durable entries across complete conversation history. */
export default function ConversationFindBar({
  field,
  landing,
  taskId,
  sessionId,
  query,
  selected,
  onQueryChange: setQuery,
  onSelectedChange: setSelected,
  ownerId,
  isForegroundOwner,
  onMatch,
  onClose,
}: ConversationFindBarProps) {
  const [debouncedQuery, setDebouncedQuery] = useState(query);
  const trimmedLength = Array.from(query.trim()).length;
  const hasMinQuery = trimmedLength >= MIN_FIND_CHARS;

  useEffect(() => {
    if (!hasMinQuery) {
      setDebouncedQuery('');
      return;
    }
    if (query === debouncedQuery) return;
    const timer = setTimeout(() => setDebouncedQuery(query), FIND_DEBOUNCE_MS);
    return () => clearTimeout(timer);
  }, [hasMinQuery, query, debouncedQuery]);

  const activeQuery = hasMinQuery && query === debouncedQuery ? debouncedQuery : '';
  const target = sessionId ? { session_id: sessionId } : { task_id: taskId };
  const baseKey = [...memoryKey, 'find', target, activeQuery];
  const initial = useQuery({
    queryKey: baseKey,
    queryFn: ({ signal }) => findInConversation({ ...target, q: activeQuery }, signal),
    enabled: !!activeQuery,
  });
  const total = activeQuery ? (initial.data?.total_entries ?? 0) : 0;
  const index = Math.min(selected ?? total - 1, total - 1);
  const firstMatch = activeQuery ? initial.data?.matches[index] : undefined;
  const offset = Math.floor(Math.max(0, index) / PAGE_SIZE) * PAGE_SIZE;
  const page = useQuery({
    queryKey: [...baseKey, offset],
    queryFn: ({ signal }) => findInConversation({ ...target, q: activeQuery, offset }, signal),
    enabled: !!activeQuery && index >= 0 && !firstMatch,
  });
  const match = firstMatch ?? (activeQuery ? page.data?.matches[index - offset] : undefined);
  const error = activeQuery ? (initial.error ?? page.error) : null;
  const fetching = !!activeQuery && (initial.isFetching || page.isFetching);

  // Paint non-landed mounted rows strictly when an active query has matching results.
  const mountedRowQuery = activeQuery && total > 0 ? activeQuery : '';

  useVisibleConversationHighlights({
    field,
    ownerId,
    isForegroundOwner,
    mountedRowQuery,
    landing,
  });

  const sent = useRef<WebConversationFindMatch | undefined>(undefined);
  useLayoutEffect(() => {
    if (!match || sent.current === match) return;
    sent.current = match;
    onMatch(memoryJump(match, nextReadSequence(), activeQuery));
  }, [match, onMatch, activeQuery]);

  function step(delta: -1 | 1) {
    if (total <= 1) return;
    onMatch();
    setSelected((index + delta + total) % total);
  }

  const errorNode = error ? (
    initial.isRefetchError || page.isRefetchError ? (
      <ReadIssue query={initial.error ? initial : page} />
    ) : (
      <span className="sf-find-error" role="alert">
        {error.message}
      </span>
    )
  ) : undefined;

  return (
    <FindBar
      fieldRef={field}
      ariaLabel={conversationFindLabels.landmark}
      inputLabel={conversationFindLabels.input}
      placeholder={conversationFindLabels.placeholder}
      query={query}
      minChars={MIN_FIND_CHARS}
      activeIndex={total > 0 ? index : -1}
      total={total}
      fetching={fetching}
      error={errorNode}
      onQueryChange={(next) => {
        onMatch();
        sent.current = undefined;
        setSelected(undefined);
        setQuery(next);
      }}
      onStep={step}
      onSubmit={(shiftKey) => {
        if (hasMinQuery && query !== debouncedQuery) {
          setDebouncedQuery(query);
          return;
        }
        step(shiftKey ? -1 : 1);
      }}
      onClose={onClose}
    />
  );
}
