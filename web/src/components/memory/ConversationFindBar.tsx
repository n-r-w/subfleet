import { useQuery } from '@tanstack/react-query';
import { type RefObject, useLayoutEffect, useRef, useState } from 'react';
import { findInConversation } from '../../api/client';
import type { WebConversationFindMatch } from '../../api/types';
import { type MemoryJump, memoryJump } from '../../state/memoryJump';
import { memoryKey } from '../../state/memoryQueries';
import { nextReadSequence } from '../../state/readSequence';
import { IconButton } from '../ui/ViewHeader';
import './conversation-find.css';

/** The find endpoint caps each page to this many matching entries. */
const pageSize = 200;

/** Highlights the active find text in the rendered row without rewriting Markdown or tool DOM. */
function useVisibleFindText(field: RefObject<HTMLInputElement | null>, query?: string) {
  useLayoutEffect(() => {
    const stream = field.current?.closest('.sf-stream-body');
    if (!query || !stream || !globalThis.CSS?.highlights || !globalThis.Highlight) return;
    const pattern = new RegExp(query.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'giu');
    const name = 'sf-conversation-match';
    function update() {
      const root = stream?.querySelector('.sf-memory-landed');
      if (!root) {
        CSS.highlights.delete(name);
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
      CSS.highlights.set(name, new Highlight(...ranges));
    }
    update();
    const observer = new MutationObserver(update);
    observer.observe(stream, {
      subtree: true,
      childList: true,
      characterData: true,
      attributes: true,
      attributeFilter: ['class', 'open'],
    });
    return () => {
      observer.disconnect();
      CSS.highlights.delete(name);
    };
  }, [field, query]);
}

/** Non-modal controls for finding durable entries beyond the loaded viewport. */
export default function ConversationFindBar({
  taskId,
  sessionId,
  onMatch,
  onClose,
}: {
  /** Open main chat, when finding outside Subagent Detail. */
  taskId?: string;
  /** Open delegated session, when finding inside Subagent Detail. */
  sessionId?: string;
  /** Loads and highlights the selected entry. */
  onMatch: (jump?: MemoryJump) => void;
  /** Closes the floating bar. */
  onClose: () => void;
}) {
  const field = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState('');
  const [selected, setSelected] = useState<number>();
  const target = sessionId ? { session_id: sessionId } : { task_id: taskId };
  const baseKey = [...memoryKey, 'find', target, query];
  const initial = useQuery({
    queryKey: baseKey,
    queryFn: ({ signal }) => findInConversation({ ...target, q: query }, signal),
    enabled: !!query.trim(),
    retry: false,
  });
  const total = initial.data?.total_entries ?? 0;
  const index = Math.min(selected ?? total - 1, total - 1);
  const firstMatch = initial.data?.matches[index];
  const offset = Math.floor(index / pageSize) * pageSize;
  const page = useQuery({
    queryKey: [...baseKey, offset],
    queryFn: ({ signal }) => findInConversation({ ...target, q: query, offset }, signal),
    enabled: index >= 0 && !firstMatch,
    retry: false,
  });
  const match = firstMatch ?? page.data?.matches[index - offset];
  useVisibleFindText(field, match ? query : undefined);
  const sent = useRef<WebConversationFindMatch | undefined>(undefined);
  useLayoutEffect(() => {
    field.current?.focus();
  }, []);
  useLayoutEffect(() => {
    if (!match || sent.current === match) return;
    sent.current = match;
    onMatch(memoryJump(match, nextReadSequence(), query));
  }, [match, onMatch, query]);
  function step(delta: number) {
    if (total <= 1) return;
    onMatch();
    setSelected((index + delta + total) % total);
  }
  return (
    // biome-ignore lint/a11y/useSemanticElements: keep the landmark available in browsers without the search element.
    <div className="sf-findbar" role="search" aria-label="Find in conversation">
      <input
        ref={field}
        aria-label="Find in full history"
        placeholder="Find in full history…"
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
            step(event.shiftKey ? -1 : 1);
          }
        }}
      />
      <span role="status" className="sf-find-count">
        {total ? index + 1 : 0} / {total}
      </span>
      <IconButton label="Previous match" icon="‹" disabled={!total} onClick={() => step(-1)} />
      <IconButton label="Next match" icon="›" disabled={!total} onClick={() => step(1)} />
      <IconButton label="Close find" icon="×" onClick={onClose} />
      {(initial.error ?? page.error) && (
        <span className="sf-find-error" role="alert">
          {(initial.error ?? page.error)?.message}
        </span>
      )}
    </div>
  );
}
