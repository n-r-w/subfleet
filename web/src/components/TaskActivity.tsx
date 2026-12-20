import { LoadingOutlined } from '@ant-design/icons';
import { useRef, useState } from 'react';
import type { VirtuosoHandle } from 'react-virtuoso';
import type { TaskState } from '../state/taskHistory';
import { useDelayedValue } from '../state/useDelayedValue';
import type { Workbench } from '../state/useWorkbench';
import { Composer } from './Composer';
import type { FileRequest } from './fileviewer/linkText';
import { History, type HistoryPositions, LiveActivityFooter, type PendingMessage } from './History';
import { SessionsPane } from './SessionsPane';
import { useStop } from './Stop';
import { ChatNotice, TaskHeader } from './TaskHeader';

interface ActivityProps {
  homePath?: string;
  snapshot: TaskState;
  onSelect: (id: string) => void;
}

export function Inspector({
  homePath,
  snapshot,
  onSelect,
  selected,
}: { selected?: string } & ActivityProps) {
  const workspace = snapshot.task.physical_cwd || snapshot.task.cwd;
  // Task workflows arrive active first, then newest first for each owner.
  const workflows = new Map<string, TaskState['workflows'][number]>();
  for (const run of snapshot.workflows) {
    if (run.session_id && run.status === 'active' && !workflows.has(run.session_id))
      workflows.set(run.session_id, run);
  }
  return snapshot.sessions.length ? (
    <SessionsPane
      homePath={homePath}
      workspace={workspace}
      sessions={snapshot.sessions}
      workflows={workflows}
      selectedSessionId={selected}
      onSelectSession={onSelect}
    />
  ) : (
    <div className="sf-center-pad">No subagents yet</div>
  );
}

function pendingSend(work: Workbench, snapshot: TaskState): PendingMessage | undefined {
  const chat = snapshot.chat;
  if (
    !chat ||
    (chat.status !== 'starting' && chat.status !== 'working') ||
    (chat.delivery !== 'preparing' && chat.delivery !== 'dispatching')
  ) {
    return undefined;
  }
  const op = Object.values(work.local.pending).find(
    (item) =>
      item.intent.kind === 'send' &&
      item.intent.task === snapshot.task.id &&
      item.receipt?.disposition === 'admitted' &&
      item.source &&
      (item.receipt.attempt_id === undefined ||
        chat.attempt_id === undefined ||
        item.receipt.attempt_id === chat.attempt_id),
  );
  if (!op?.source) return undefined;
  const attemptId = op.receipt?.attempt_id ?? chat.attempt_id;
  const rows = snapshot.history.rows;
  const start = Math.max(0, rows.size - 20);
  for (let i = rows.size - 1; i >= start; i--) {
    const row = rows.get(i);
    if (
      row?.kind === 'input_sent' &&
      (attemptId === undefined || row.chat?.attempt_id === attemptId)
    ) {
      return undefined;
    }
  }
  return op.source;
}

function chatProgress(snapshot: TaskState): string | undefined {
  const chat = snapshot.chat;
  if (!chat || (chat.status !== 'starting' && chat.status !== 'working')) {
    return undefined;
  }
  const target = snapshot.task.configuration?.trim();
  if (chat.status === 'starting') {
    return target ? `Preparing ${target}…` : 'Preparing chat…';
  }
  if (chat.delivery === 'preparing' || chat.delivery === 'dispatching') {
    return target ? `Sending to ${target}…` : 'Sending…';
  }
  return 'Working…';
}

export function Timeline({
  homePath,
  snapshot,
  onFile,
  onSelect,
  work,
  positions,
  current,
  loadOlder,
  busy,
}: ActivityProps & {
  work: Workbench;
  positions: HistoryPositions;
  onFile: (request: FileRequest, item: string) => void;
  current: boolean;
  loadOlder: () => void;
  busy: boolean;
}) {
  const { task } = snapshot;
  const chat = task.kind === 'managed' ? snapshot.chat : undefined;
  const stop = useStop(work, task.id, onSelect, chat);
  const writable = current && !stop.stopping;
  const hasEvents = snapshot.history.rows.size > 0;
  const pendingMessage = chat ? pendingSend(work, snapshot) : undefined;
  const rawProgress = chat ? chatProgress(snapshot) : undefined;
  const liveProgress = useDelayedValue(rawProgress, {
    resetKey: task.id,
    immediateHide: chat?.status === 'failed' || Boolean(chat?.error),
  });
  const hasLive = !!(pendingMessage || liveProgress);
  const list = useRef<VirtuosoHandle>(null);
  const [following, setFollowing] = useState(() => !positions.has(task.id));
  const jumpToLatest = () => {
    positions.delete(task.id);
    setFollowing(true);
    // Align after removing Latest has settled the viewport height.
    requestAnimationFrame(() => list.current?.scrollToIndex({ index: 'LAST', align: 'end' }));
  };
  return (
    <>
      <TaskHeader
        homePath={homePath}
        snapshot={snapshot}
        work={work}
        current={writable}
        stop={stop.button}
        jumpToLatest={hasEvents && !following ? jumpToLatest : undefined}
      />
      {chat && stop.status}
      {hasEvents ? (
        <History
          hasMore={snapshot.has_more}
          loadOlder={loadOlder}
          loadingOlder={busy || !work.live}
          list={list}
          following={following}
          setFollowing={setFollowing}
          snapshot={snapshot}
          onSelect={onSelect}
          positions={positions}
          onFile={onFile}
          pendingMessage={pendingMessage}
        />
      ) : (
        hasLive && (
          <div className="sf-history sf-timeline sf-timeline-empty-live">
            <LiveActivityFooter taskId={task.id} pendingMessage={pendingMessage} />
          </div>
        )
      )}
      <ChatNotice chat={chat} empty={!hasEvents && !hasLive} />
      {liveProgress && (
        <div className="sf-chat-progress" role="status">
          <LoadingOutlined spin />
          <span>{liveProgress}</span>
        </div>
      )}
      {chat && (
        <Composer snapshot={snapshot} work={work} chat={chat} current={writable} stop={stop} />
      )}
    </>
  );
}
