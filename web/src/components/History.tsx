import { Button } from 'antd';
import { useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Virtuoso, type VirtuosoHandle } from 'react-virtuoso';
import type { Activity, TaskSnapshot } from '../api/types';
import { renderSafeMarkdown } from '../markdown/render';
import { attributed, formatShortTime, formatTimestamp } from '../utils/format';
import { Attachments } from './Attachments';
import { CopyButton } from './CopyButton';
import { WorkflowEventBody } from './WorkflowEventBody';

function itemKey(row: Activity) {
  return row.chat?.item_id ? `${row.chat.attempt_id}:${row.chat.item_id}` : String(row.cursor);
}

// The first update reserves the item's place. Admission updates carry no
// message body; the full settlement is authoritative, not another delta.
function project(rows: Activity[]) {
  const items = new Map<string, Activity>();
  for (const row of rows) {
    const key = itemKey(row);
    const previous = items.get(key);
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
      created_at: previous.created_at,
      chat: { ...previous.chat, ...chat, text },
    });
  }
  return [...items.values()];
}

function Reply({ text }: { text: string }) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (ref.current) ref.current.innerHTML = renderSafeMarkdown(text, { allowAppRoutes: false });
  }, [text]);
  return <div ref={ref} className="sf-markdown" />;
}

interface Props {
  snapshot: TaskSnapshot;
  onSelect: (id: string) => void;
}

export function ActivityItem({ row, snapshot, onSelect }: Props & { row: Activity }) {
  const { chat, kind } = row;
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
      {text &&
        (answer ? (
          <Reply text={text} />
        ) : prompt ? (
          <pre className="sf-plain-text">{text}</pre>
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

export type HistoryPositions = Map<string, { key: string; offset: number }>;

export function History({
  snapshot,
  onSelect,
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
  useLayoutEffect(() => {
    return () => {
      const el = viewport.current;
      if (!el) return;
      const top = el.getBoundingClientRect().top;
      if (el.scrollHeight - el.scrollTop - el.clientHeight < 8) {
        positions.delete(id);
        return;
      }
      const first = Array.from(el.querySelectorAll<HTMLElement>('[data-anchor]')).find(
        (row) => row.getBoundingClientRect().bottom > top,
      );
      if (first?.dataset.anchor)
        positions.set(id, {
          key: first.dataset.anchor,
          offset: top - first.getBoundingClientRect().top,
        });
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
        itemContent={(_, row) => <ActivityItem row={row} snapshot={snapshot} onSelect={onSelect} />}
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
