import { Button } from 'antd';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { type StateSnapshot, Virtuoso, type VirtuosoHandle } from 'react-virtuoso';
import type { Activity, TaskSnapshot } from '../api/types';
import { useAvailableFiles } from '../state/useAvailableFiles';
import { attributed, formatShortTime, formatTimestamp } from '../utils/format';
import { Attachments } from './Attachments';
import { CopyButton } from './CopyButton';
import { Delegation } from './Delegation';
import { type FileRequest, renderTextWithFileLinks } from './fileviewer/linkText';
import { Answer } from './TranscriptEntryBody';
import { WorkflowEventBody } from './WorkflowEventBody';

function itemKey(row: Activity) {
  if (row.action) return `action:${row.action.id}`;
  return row.chat?.item_id ? `${row.chat.attempt_id}:${row.chat.item_id}` : String(row.cursor);
}

// The first update reserves the item's place. Admission updates carry no
// message body; the full settlement is authoritative, not another delta.
function project(rows: Activity[]) {
  const items = new Map<string, Activity>();
  for (const row of rows.toSorted(
    (a, b) => (a.action?.invoked ?? a.cursor) - (b.action?.invoked ?? b.cursor),
  )) {
    const key = itemKey(row);
    const previous = items.get(key);
    if (row.action) {
      if (!row.action.caller_session_id && (!previous || previous.cursor <= row.cursor))
        items.set(key, row);
      continue;
    }
    const chat = row.chat;
    if (!previous?.chat || !chat) {
      items.set(key, row);
      continue;
    }
    const text =
      row.kind === 'turn_accepted'
        ? previous.chat.text
        : chat.delta
          ? (previous.chat.text ?? '') + (chat.text ?? '')
          : chat.text;
    items.set(key, {
      ...row,
      cursor: row.kind === 'turn_accepted' ? previous.cursor : row.cursor,
      created_at: previous.created_at,
      chat: { ...previous.chat, ...chat, text },
    });
  }
  return [...items.values()];
}

interface Props {
  snapshot: TaskSnapshot;
  onSelect: (id: string) => void;
  onFile: (request: FileRequest, item: string) => void;
}

function ActivityItem({ row, snapshot, onSelect, onFile }: Props & { row: Activity }) {
  const { chat, kind } = row;
  const available = useAvailableFiles(chat?.file_links);
  const links = useMemo(
    () => chat?.file_links?.filter((l) => available.has(l.token)),
    [available, chat?.file_links],
  );
  const open = (request: FileRequest) => onFile(request, itemKey(row));
  if (row.action)
    return (
      <article data-anchor={itemKey(row)}>
        <Delegation action={row.action} onSelect={onSelect} />
      </article>
    );
  const id = chat?.target_id || row.session_id;
  const session = id ? snapshot.sessions.find((s) => s.id === id) : undefined;
  const steer = kind === 'turn_steered';
  const prompt = chat && (kind === 'input_sent' || kind === 'turn_accepted' || steer);
  const answer = chat && (kind === 'text' || (kind === 'turn_finished' && chat.text));
  const text = chat?.text;
  return (
    <article className={prompt || answer ? 'sf-message' : ''} data-anchor={itemKey(row)}>
      <div className="sf-row">
        <strong>{prompt ? 'You' : answer ? 'Assistant' : kind.replaceAll('_', ' ')}</strong>
        {prompt && (
          <span>
            {steer
              ? 'Steered'
              : chat.delivery === 'acknowledged'
                ? 'Accepted'
                : (chat.delivery ?? 'Pending')}
          </span>
        )}
        {answer && kind !== 'turn_finished' && <span>Partial</span>}
        {chat?.tool && <span>{chat.tool}</span>}
        {chat?.tool_subject && <span>{chat.tool_subject}</span>}
        {chat?.tool_failed && <b data-state="failed">Failed</b>}
        {id && (
          <Button size="small" onClick={() => onSelect(id)}>
            {session?.agent} · {id}
          </Button>
        )}
        {row.prompt_number && <span>#{row.prompt_number}</span>}
        <b data-state={row.outcome}>{attributed(row.outcome, row.stopped_by)}</b>
        <span className="sf-message-time">
          <time title={formatTimestamp(row.created_at)}>{formatShortTime(row.created_at)}</time>
          {(prompt || answer) && text && <CopyButton message text={text} />}
        </span>
      </div>
      {session && <div>{session.description}</div>}
      {row.workflow && <WorkflowEventBody event={row.workflow} />}
      {chat?.images && <Attachments task={snapshot.task.id} images={chat.images} />}
      {(chat?.tool_args || chat?.tool_id || chat?.call_id) && (
        <details>
          <summary>Tool details</summary>
          {chat.tool_id && (
            <div>
              Tool ID: <code>{chat.tool_id}</code>
            </div>
          )}
          {chat.call_id && (
            <div>
              Call ID: <code>{chat.call_id}</code>
            </div>
          )}
          {chat.tool_args && (
            <pre className="sf-plain-text">{JSON.stringify(chat.tool_args, null, 2)}</pre>
          )}
        </details>
      )}
      {text &&
        (answer ? (
          <Answer text={text} links={links} index={row.cursor} onOpenFile={open} />
        ) : prompt ? (
          <pre className="sf-plain-text">
            {renderTextWithFileLinks(text, links, row.cursor, open)}
          </pre>
        ) : (
          <details>
            <summary>Details</summary>
            <pre className="sf-plain-text">{text}</pre>
          </details>
        ))}
      {chat?.error && <div role="alert">{chat.error}</div>}
    </article>
  );
}

export type HistoryPositions = Map<
  string,
  { key: string; offset: number; state?: StateSnapshot; index?: number }
>;

export function History({
  snapshot,
  onSelect,
  onFile,
  positions,
}: Props & { positions: HistoryPositions }) {
  const id = snapshot.task.id;
  const rows = useMemo(() => project(snapshot.timeline), [snapshot.timeline]);
  const [saved] = useState(() => positions.get(id));
  const [origin] = useState(() => rows[0] && itemKey(rows[0]));
  const start = rows.findIndex((row) => itemKey(row) === origin);
  const anchor = rows.findIndex((row) => itemKey(row) === saved?.key);
  const viewport = useRef<HTMLElement | null>(null);
  const list = useRef<VirtuosoHandle>(null);
  const [following, setFollowing] = useState(!saved);
  const latest = useRef(rows);
  latest.current = rows;
  useLayoutEffect(
    () => () => {
      const reading = positions.get(id);
      if (reading)
        list.current?.getState((state) => {
          reading.state = state;
          reading.index = latest.current.findIndex((row) => itemKey(row) === reading.key);
        });
    },
    [positions, id],
  );
  useEffect(() => {
    const el = viewport.current;
    if (!el) return;
    const items = () => Array.from(el.querySelectorAll<HTMLElement>('[data-anchor]'));
    const remember = () => {
      if (el.scrollHeight - el.scrollTop - el.clientHeight < 8) {
        positions.delete(id);
        return;
      }
      const top = el.getBoundingClientRect().top;
      const first = items().find((row) => row.getBoundingClientRect().bottom > top);
      if (first?.dataset.anchor)
        positions.set(id, {
          key: first.dataset.anchor,
          offset: top - first.getBoundingClientRect().top,
        });
    };
    // A docked column changes wrapping above the reader. Keep the same
    // passage even when the previous offset no longer fits in that row.
    const resize = new ResizeObserver(() => {
      const reading = positions.get(id);
      if (!reading) return;
      const row = items().find((item) => item.dataset.anchor === reading.key);
      if (row && reading.offset >= row.offsetHeight) {
        el.scrollTop -= reading.offset - Math.max(0, row.offsetHeight - 18);
      }
    });
    resize.observe(el);
    el.addEventListener('scroll', remember);
    return () => {
      resize.disconnect();
      el.removeEventListener('scroll', remember);
    };
  }, [positions, id]);

  return (
    <div className="sf-history">
      <Virtuoso
        ref={list}
        scrollerRef={(el) => {
          viewport.current = el instanceof HTMLElement ? el : null;
        }}
        className="sf-timeline"
        restoreStateFrom={saved?.index === anchor ? saved.state : undefined}
        data={rows}
        computeItemKey={(_, item) => itemKey(item)}
        firstItemIndex={1000000 - Math.max(0, start)}
        initialTopMostItemIndex={
          anchor >= 0
            ? { index: anchor, align: 'start', offset: saved?.offset }
            : { index: 'LAST', align: 'end' }
        }
        followOutput
        atBottomStateChange={setFollowing}
        itemContent={(_, row) => (
          <ActivityItem row={row} snapshot={snapshot} onSelect={onSelect} onFile={onFile} />
        )}
      />
      {!following && (
        <Button
          size="small"
          onClick={() => list.current?.scrollToIndex({ index: 'LAST', align: 'end' })}
        >
          Jump to live tail
        </Button>
      )}
    </div>
  );
}
