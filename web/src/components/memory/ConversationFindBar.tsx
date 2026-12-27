import { SearchOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { type RefObject, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { findInConversation } from '../../api/client';
import type { WebConversationFindMatch } from '../../api/types';
import { type MemoryJump, memoryJump } from '../../state/memoryJump';
import { memoryKey } from '../../state/memoryQueries';
import { nextReadSequence } from '../../state/readSequence';
import { useDelayedValue } from '../../state/useDelayedValue';
import { historyPlacementAttribute } from '../stream/useHistorySeek';
import { IconButton } from '../ui/ViewHeader';
import './conversation-find.css';

/** The find endpoint caps each page to this many matching entries. */
const pageSize = 200;
/** Minimum characters, typing debounce, and transient loading indicator timings for find. */
const minFindChars = 3;
const findDebounceMs = 180;
const findIndicatorDelayMs = 200;
const findIndicatorHoldMs = 300;

/** Reveals the range in one scrollport, allowing for pixel rounding or a range taller than the viewport. */
function revealRange(range: Range, scroller: HTMLElement, clearance = 0) {
  const { top, bottom, height } = range.getBoundingClientRect();
  if (!height || !scroller.clientHeight) return false;
  const inset = scroller.getBoundingClientRect().top + scroller.clientTop;
  const start = Math.max(inset, clearance);
  const end = inset + scroller.clientHeight;
  const before = scroller.scrollTop;
  const delta = top < start || height > end - start ? top - start : Math.max(0, bottom - end);
  if (delta) scroller.scrollTop += delta;
  return Math.abs(scroller.scrollTop - before - delta) <= 1;
}

/** Reveals a bounded payload match inside both its preview and the enclosing transcript. */
function revealPayloadRange(
  range: Range,
  stream: HTMLElement,
  token: number,
  bar?: Element | null,
) {
  const parent = range.startContainer.parentElement;
  const payload = parent?.closest<HTMLElement>(
    '.sf-payload-viewport[data-bounded="true"] > .sf-payload-scroll',
  );
  if (!payload) return true;
  const virtual = parent?.closest<HTMLElement>('[data-virtuoso-scroller]');
  // Disclosure can mount before Virtuoso places the row, which can still remount the preview.
  if (virtual?.clientHeight && virtual.getAttribute(historyPlacementAttribute) !== String(token))
    return false;
  if (!payload.clientHeight) return false;
  if (payload.scrollHeight > payload.clientHeight && !revealRange(range, payload)) return false;
  // Remeasure the range after moving the preview.
  const transcript = virtual ?? stream;
  return (
    transcript.scrollHeight <= transcript.clientHeight ||
    revealRange(range, transcript, bar?.getBoundingClientRect().bottom)
  );
}

/** Highlights only the accepted Find landing without rewriting Markdown or tool DOM. */
function useVisibleFindText(field: RefObject<HTMLInputElement | null>, landing?: MemoryJump) {
  useLayoutEffect(() => {
    const stream = field.current?.closest<HTMLElement>('.sf-stream-body');
    const bar = field.current?.closest('.sf-findbar');
    const query = landing?.findQuery;
    if (!query || !stream) return;
    const token = landing.token;
    const highlights = globalThis.CSS?.highlights;
    let revealed = false;
    const pattern = new RegExp(query.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'giu');
    const name = 'sf-conversation-match';
    function update() {
      const root = stream?.querySelector('.sf-memory-landed');
      if (!root) {
        highlights?.delete(name);
        return;
      }
      const ranges: Range[] = [];
      const text = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      while (text.nextNode()) {
        const node = text.currentNode;
        if (node.parentElement?.closest('time, summary, [aria-hidden=true]')) continue;
        for (const match of (node.textContent ?? '').matchAll(pattern)) {
          const range = new Range();
          range.setStart(node, match.index);
          range.setEnd(node, match.index + match[0].length);
          ranges.push(range);
        }
      }
      if (highlights && globalThis.Highlight) highlights.set(name, new Highlight(...ranges));
      // Disclosure and virtualization can mount the match after the initial update.
      if (!revealed && ranges[0] && stream)
        revealed = revealPayloadRange(ranges[0], stream, token, bar);
    }
    update();
    const observer = new MutationObserver(update);
    observer.observe(stream, {
      subtree: true,
      childList: true,
      characterData: true,
      attributes: true,
      attributeFilter: ['class', 'open', historyPlacementAttribute],
    });
    return () => {
      observer.disconnect();
      highlights?.delete(name);
    };
  }, [field, landing]);
}

/** Non-modal controls for finding durable entries beyond the loaded viewport. */
export default function ConversationFindBar({
  field,
  landing,
  taskId,
  sessionId,
  onMatch,
  onClose,
}: {
  /** The header can refocus this input without remounting Find. */
  field: RefObject<HTMLInputElement | null>;
  /** Accepted stream landing, including its unique navigation token. */
  landing?: MemoryJump;
  /** Open main chat, when finding outside Subagent Detail. */
  taskId?: string;
  /** Open delegated session, when finding inside Subagent Detail. */
  sessionId?: string;
  /** Loads and highlights the selected entry. */
  onMatch: (jump?: MemoryJump) => void;
  /** Closes the floating bar. */
  onClose: () => void;
}) {
  const [query, setQuery] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [selected, setSelected] = useState<number>();
  const trimmedLength = Array.from(query.trim()).length;
  const hasMinQuery = trimmedLength >= minFindChars;
  const tooShort = trimmedLength > 0 && !hasMinQuery;
  useEffect(() => {
    if (!hasMinQuery) {
      setDebouncedQuery('');
      return;
    }
    const timer = setTimeout(() => setDebouncedQuery(query), findDebounceMs);
    return () => clearTimeout(timer);
  }, [hasMinQuery, query]);
  const activeQuery = hasMinQuery && query === debouncedQuery ? debouncedQuery : '';
  const target = sessionId ? { session_id: sessionId } : { task_id: taskId };
  const baseKey = [...memoryKey, 'find', target, activeQuery];
  const initial = useQuery({
    queryKey: baseKey,
    queryFn: ({ signal }) => findInConversation({ ...target, q: activeQuery }, signal),
    enabled: !!activeQuery,
    retry: false,
  });
  const total = activeQuery ? (initial.data?.total_entries ?? 0) : 0;
  const index = Math.min(selected ?? total - 1, total - 1);
  const firstMatch = activeQuery ? initial.data?.matches[index] : undefined;
  const offset = Math.floor(index / pageSize) * pageSize;
  const page = useQuery({
    queryKey: [...baseKey, offset],
    queryFn: ({ signal }) => findInConversation({ ...target, q: activeQuery, offset }, signal),
    enabled: !!activeQuery && index >= 0 && !firstMatch,
    retry: false,
  });
  const match = firstMatch ?? (activeQuery ? page.data?.matches[index - offset] : undefined);
  const error = activeQuery ? (initial.error ?? page.error) : null;
  const fetching = !!activeQuery && (initial.isFetching || page.isFetching);
  const showSearching =
    useDelayedValue(fetching ? true : undefined, {
      showDelayMs: findIndicatorDelayMs,
      minVisibleMs: findIndicatorHoldMs,
      immediateHide: !!error || !hasMinQuery,
    }) ?? false;
  useVisibleFindText(field, landing);
  const sent = useRef<WebConversationFindMatch | undefined>(undefined);
  useLayoutEffect(() => {
    field.current?.focus();
  }, [field]);
  useLayoutEffect(() => {
    if (!match || sent.current === match) return;
    sent.current = match;
    onMatch(memoryJump(match, nextReadSequence(), activeQuery));
  }, [match, onMatch, activeQuery]);
  function step(delta: number) {
    if (total <= 1) return;
    onMatch();
    setSelected((index + delta + total) % total);
  }
  return (
    // biome-ignore lint/a11y/useSemanticElements: keep the landmark available in browsers without the search element.
    <div
      className="sf-findbar"
      role="search"
      aria-label="Find in conversation"
      aria-busy={fetching}
    >
      <span className="sf-find-icon" aria-hidden="true">
        {showSearching ? (
          <span className="sf-spin-ring sf-find-spinner" data-testid="find-spinner" />
        ) : (
          <SearchOutlined />
        )}
      </span>
      <input
        ref={field}
        aria-label="Find in full history"
        placeholder="Find (min 3 chars)…"
        value={query}
        onChange={(event) => {
          onMatch();
          sent.current = undefined;
          setSelected(undefined);
          setQuery(event.target.value);
        }}
        onKeyDown={(event) => {
          if (event.key === 'Escape') {
            event.preventDefault();
            onClose();
          }
          if (event.key === 'Enter' && !event.nativeEvent.isComposing) {
            event.preventDefault();
            if (hasMinQuery && query !== debouncedQuery) {
              setDebouncedQuery(query);
              return;
            }
            step(event.shiftKey ? -1 : 1);
          }
        }}
      />
      <span
        role="status"
        className="sf-find-count"
        title={tooShort ? `Enter at least ${minFindChars} characters to search` : undefined}
        aria-label={
          tooShort
            ? `Enter at least ${minFindChars} characters to search`
            : showSearching
              ? 'Searching'
              : undefined
        }
      >
        {tooShort ? `min ${minFindChars}` : `${total ? index + 1 : 0} / ${total}`}
      </span>
      <IconButton label="Previous match" icon="‹" disabled={!total} onClick={() => step(-1)} />
      <IconButton label="Next match" icon="›" disabled={!total} onClick={() => step(1)} />
      <IconButton label="Close find" icon="×" onClick={onClose} />
      {error && (
        <span className="sf-find-error" role="alert">
          {error.message}
        </span>
      )}
    </div>
  );
}
