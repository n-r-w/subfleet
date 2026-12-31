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
import { ReadIssue } from '../ui/ReadIssue';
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

/** Chrome and transient detail bodies are not part of the durable conversation. */
const findExcluded =
  'time, summary, button, [role="button"], [aria-hidden="true"], .sf-tool-qualifier, .sf-payload-head, [data-tool-detail-state="loading"], [data-tool-detail-state="error"]';

/** Independent prose blocks do not contribute text to one another's matches. */
const findBlock =
  'article, section, div, p, li, blockquote, pre, h1, h2, h3, h4, h5, h6, td, th, br';
/** A short argument row or bounded block contains both canonical pair parts. */
const findArgument = '.sf-arg-row, .sf-payload';

/** Maps the UTF-16 interval of a literal through its text fragments without changing the DOM. */
function matchTextParts(parts: Text[][], separator: string, pattern: RegExp): Range[] {
  const ranges: Range[] = [];
  let offset = 0;
  const indexed = parts.map((nodes) => {
    const start = offset;
    const text = nodes.map((node) => node.data).join('');
    offset += text.length + separator.length;
    return { nodes, start, text };
  });
  const subject = indexed.map(({ text }) => text).join(separator);
  for (const match of subject.matchAll(pattern)) {
    const end = match.index + match[0].length;
    for (const { nodes, start, text } of indexed) {
      if (end <= start) break;
      const from = Math.max(start, match.index);
      const to = Math.min(start + text.length, end);
      if (from >= to) continue;
      const range = new Range();
      let position = start;
      for (const node of nodes) {
        const boundary = position + node.length;
        if (position <= from && from < boundary) range.setStart(node, from - position);
        if (position < to && to <= boundary) {
          range.setEnd(node, to - position);
          ranges.push(range);
          break;
        }
        position = boundary;
      }
    }
  }
  return ranges;
}

/** Collects inline text in an annotated pair part; the nodes retain original UTF-16 positions. */
function argumentText(root: Element) {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  const nodes: Text[] = [];
  while (walker.nextNode()) {
    const node = walker.currentNode as Text;
    nodes.push(node);
  }
  return nodes;
}

/** Re-matches ready rendered text, joining canonical argument parts but not unrelated DOM blocks. */
function findRanges(root: Element, pattern: RegExp) {
  const ranges: Range[] = [];
  function scan(block: Element) {
    if (block.matches(findExcluded)) return;
    if (block.matches(findArgument)) {
      const key = block.querySelector('[data-arg-key]');
      const value = block.querySelector('[data-arg-value]');
      if (key && value) {
        ranges.push(...matchTextParts([argumentText(key), argumentText(value)], ': ', pattern));
        return;
      }
    }
    let text: Text[] = [];
    function flush() {
      if (text.length) ranges.push(...matchTextParts([text], '', pattern));
      text = [];
    }
    function visit(node: Node) {
      if (node instanceof Text) {
        if (node.length) text.push(node);
      } else if (node instanceof Element) {
        if (node.matches(findExcluded)) {
          // A DOM Range must not bridge excluded text, even when the element is inline.
          if (node.textContent) flush();
        } else if (node.matches(findBlock)) {
          flush();
          scan(node);
        } else {
          node.childNodes.forEach(visit);
        }
      }
    }
    block.childNodes.forEach(visit);
    flush();
  }
  scan(root);
  return ranges;
}

/** Reveals a match inside its bounded preview (if any) and the enclosing transcript. */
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
  const virtual = parent?.closest<HTMLElement>('[data-virtuoso-scroller]');
  // Disclosure can mount before Virtuoso places the row, which can still remount the preview.
  if (virtual?.clientHeight && virtual.getAttribute(historyPlacementAttribute) !== String(token))
    return false;
  if (
    payload &&
    (!payload.clientHeight ||
      (payload.scrollHeight > payload.clientHeight && !revealRange(range, payload)))
  )
    return false;
  // Remeasure the range after moving the preview.
  const transcript = virtual ?? stream;
  return (
    transcript.scrollHeight <= transcript.clientHeight ||
    revealRange(range, transcript, bar?.getBoundingClientRect().bottom)
  );
}

/** Highlights only the accepted Find landing without rewriting Markdown or tool DOM. */
function useVisibleFindText(field: RefObject<HTMLInputElement | null>, landing?: MemoryJump) {
  const query = landing?.findQuery;
  const token = landing?.token;
  useLayoutEffect(() => {
    const stream = field.current?.closest<HTMLElement>('.sf-stream-body');
    const bar = field.current?.closest('.sf-findbar');
    if (!query || token === undefined || !stream) return;
    const landingToken = token;
    const highlights = globalThis.CSS?.highlights;
    const pattern = new RegExp(query.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'giu');
    const name = 'sf-conversation-match';
    let root: Element | null = null;
    let revealed = false;
    let frame: number | undefined;
    function update() {
      if (frame !== undefined) cancelAnimationFrame(frame);
      frame = undefined;
      const next = stream?.querySelector('.sf-memory-landed') ?? null;
      if (next !== root) revealed = false;
      root = next;
      const ranges = root ? findRanges(root, pattern) : [];
      if (ranges.length && highlights && globalThis.Highlight)
        highlights.set(name, new Highlight(...ranges));
      else highlights?.delete(name);
      const first = ranges[0];
      if (revealed || !first || !stream) return;
      revealed = revealPayloadRange(first, stream, landingToken, bar);
      // A freshly mounted body may not have measured its scrollports yet.
      if (!revealed) {
        const target = stream;
        frame = requestAnimationFrame(() => {
          frame = undefined;
          revealed = revealPayloadRange(first, target, landingToken, bar);
        });
      }
    }
    update();
    const observer = new MutationObserver((records) => {
      const next = stream.querySelector('.sf-memory-landed');
      if (
        next !== root ||
        records.some(
          ({ target, attributeName }) =>
            attributeName === historyPlacementAttribute || root?.contains(target),
        )
      )
        update();
    });
    observer.observe(stream, {
      subtree: true,
      childList: true,
      characterData: true,
      attributes: true,
      attributeFilter: ['class', 'open', 'data-tool-detail-state', historyPlacementAttribute],
    });
    return () => {
      observer.disconnect();
      if (frame !== undefined) cancelAnimationFrame(frame);
      highlights?.delete(name);
    };
  }, [field, query, token]);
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
  });
  const total = activeQuery ? (initial.data?.total_entries ?? 0) : 0;
  const index = Math.min(selected ?? total - 1, total - 1);
  const firstMatch = activeQuery ? initial.data?.matches[index] : undefined;
  const offset = Math.floor(index / pageSize) * pageSize;
  const page = useQuery({
    queryKey: [...baseKey, offset],
    queryFn: ({ signal }) => findInConversation({ ...target, q: activeQuery, offset }, signal),
    enabled: !!activeQuery && index >= 0 && !firstMatch,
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
      {error &&
        (initial.isRefetchError || page.isRefetchError ? (
          <ReadIssue query={initial.error ? initial : page} />
        ) : (
          <span className="sf-find-error" role="alert">
            {error.message}
          </span>
        ))}
    </div>
  );
}
