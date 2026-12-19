import { Button } from 'antd';
import { useRef, useState } from 'react';
import type { VirtuosoHandle } from 'react-virtuoso';
import type { TaskState } from '../state/taskHistory';
import type { Workbench } from '../state/useWorkbench';
import { Composer } from './Composer';
import type { FileRequest } from './fileviewer/linkText';
import { History, type HistoryPositions } from './History';
import { SessionsPane } from './SessionsPane';
import { useStop } from './Stop';
import { ChatNotice, TaskHeader } from './TaskHeader';

interface ActivityProps {
  snapshot: TaskState;
  onSelect: (id: string) => void;
}

export function Inspector({ snapshot, onSelect, selected }: { selected?: string } & ActivityProps) {
  const workspace = snapshot.task.physical_cwd || snapshot.task.cwd;
  // Task workflows arrive active first, then newest first for each owner.
  const workflows = new Map<string, TaskState['workflows'][number]>();
  for (const run of snapshot.workflows) {
    if (run.session_id && !workflows.has(run.session_id)) workflows.set(run.session_id, run);
  }
  return snapshot.sessions.length ? (
    <SessionsPane
      workspace={workspace}
      sessions={snapshot.sessions}
      workflows={workflows}
      selectedSessionId={selected}
      onSelectSession={onSelect}
    />
  ) : (
    <div className="sf-empty-pad">No delegated sessions</div>
  );
}

export function Timeline({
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
  const list = useRef<VirtuosoHandle>(null);
  const [following, setFollowing] = useState(() => !positions.has(task.id));
  const jumpToLatest = () => list.current?.scrollToIndex({ index: 'LAST', align: 'end' });
  return (
    <>
      <TaskHeader
        snapshot={snapshot}
        work={work}
        current={writable}
        stop={stop.button}
        jumpToLatest={hasEvents && !following ? jumpToLatest : undefined}
      />
      {chat && stop.status}
      {snapshot.has_more && (
        <div className="sf-earlier-bar">
          <Button size="small" shape="round" disabled={busy || !work.live} onClick={loadOlder}>
            Earlier activity
          </Button>
        </div>
      )}
      {hasEvents && (
        <History
          list={list}
          setFollowing={setFollowing}
          snapshot={snapshot}
          onSelect={onSelect}
          positions={positions}
          onFile={onFile}
        />
      )}
      <ChatNotice chat={chat} empty={!hasEvents} />
      {chat && (
        <Composer snapshot={snapshot} work={work} chat={chat} current={writable} stop={stop} />
      )}
    </>
  );
}
