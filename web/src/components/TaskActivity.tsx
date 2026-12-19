import { Button } from 'antd';
import { useState } from 'react';
import type { WebSessionStatus } from '../api/types';
import type { TaskState } from '../state/taskHistory';
import type { Workbench } from '../state/useWorkbench';
import { activityStatus, attributed } from '../utils/format';
import { Composer } from './Composer';
import type { FileRequest } from './fileviewer/linkText';
import { History, type HistoryPositions } from './History';
import { ManageChat } from './ManagedControls';
import { SessionsPane } from './SessionsPane';
import { useStop } from './Stop';

interface ActivityProps {
  snapshot: TaskState;
  onSelect: (id: string) => void;
}

export function Inspector({ snapshot, onSelect, selected }: { selected?: string } & ActivityProps) {
  const [search, setSearch] = useState('');
  const [status, setStatus] = useState<WebSessionStatus>();
  const [role, setRole] = useState<string>();
  const all = snapshot.sessions;
  const matches = all.filter(
    (s) =>
      (!role || s.agent === role) &&
      (!status || s.status === status) &&
      [s.id, s.local_id, s.agent, s.description, s.initiator, s.cwd, s.physical_cwd].some((value) =>
        value.toLowerCase().includes(search.trim().toLowerCase()),
      ),
  );
  const visible = new Map(matches.map((s) => [s.id, s]));
  const byId = new Map(all.map((s) => [s.id, s]));
  for (const session of matches) {
    let parent = session.parent_session_id;
    while (parent && !visible.has(parent)) {
      const row = byId.get(parent);
      if (!row) break;
      visible.set(parent, { ...row, context_only: true });
      parent = row.parent_session_id;
    }
  }
  return (
    <>
      {snapshot.workflows.length > 0 && (
        <div className="sf-workflows">
          {snapshot.workflows.map((run) => (
            <details key={run.run_id}>
              <summary data-state={run.status}>
                {run.workflow_id} · {run.stage_id} · {run.status}
              </summary>
              {run.session_id && (
                <Button size="small" onClick={() => onSelect(run.session_id as string)}>
                  {run.session_id}
                </Button>
              )}
              <div>{run.description}</div>
              <div>{run.stage_summary}</div>
              <div>{run.reason}</div>
              <code>{run.physical_cwd || run.cwd}</code>
            </details>
          ))}
        </div>
      )}
      {all.length ? (
        <SessionsPane
          taskId={snapshot.task.id}
          availableRoles={[...new Set(all.map((s) => s.agent))]}
          sessions={all.flatMap((s) => visible.get(s.id) ?? [])}
          selectedSessionId={selected}
          searchInput={search}
          roleFilter={role}
          statusFilter={status}
          onSearchChange={setSearch}
          onStatusChange={setStatus}
          onRoleChange={setRole}
          onResetFilters={() => {
            setSearch('');
            setRole(undefined);
            setStatus(undefined);
          }}
          onSelectSession={onSelect}
        />
      ) : (
        <div className="sf-empty-pad">No delegated sessions</div>
      )}
    </>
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
  const { task, sessions, workflows } = snapshot;
  const chat = task.kind === 'managed' ? snapshot.chat : undefined;
  const stop = useStop(work, task.id, onSelect, chat);
  const writable = current && !stop.stopping;
  const hasEvents = snapshot.timeline.size > 0;
  return (
    <>
      <header className="sf-task-head">
        <div className="sf-row">
          <strong>{task.title}</strong>
          <span data-state={task.status}>{activityStatus(task)}</span>
          {chat && (
            <ManageChat
              id={task.id}
              title={task.title}
              chat={chat}
              work={work}
              current={writable}
            />
          )}
          {chat && stop.button}
          {task.kind === 'external' && <b>View only</b>}
        </div>
        <div>
          {[
            task.project.name,
            task.physical_cwd || task.cwd,
            task.configuration,
            task.initiator,
            `${task.origin} origin`,
            `${task.active_count} active`,
          ]
            .filter(Boolean)
            .join(' · ')}
        </div>
        {task.workflow && (
          <div data-state={task.workflow.status}>
            {task.workflow.workflow_id} · {task.workflow.stage_id} · {task.workflow.status}{' '}
            {task.workflow.stage_summary}
          </div>
        )}
      </header>
      {chat && stop.status}
      {snapshot.has_more && (
        <Button size="small" disabled={busy || !work.live} onClick={loadOlder}>
          Earlier activity
        </Button>
      )}
      {hasEvents ? (
        <History snapshot={snapshot} onSelect={onSelect} positions={positions} onFile={onFile} />
      ) : (
        <div className="sf-empty-pad sf-history">
          {chat ? 'No messages yet' : 'No recorded events'}
        </div>
      )}
      {chat ? (
        <Composer snapshot={snapshot} work={work} chat={chat} current={writable} stop={stop} />
      ) : (
        <div className="sf-external">
          {workflows
            .filter((run) => !task.workflow || run.run_id !== task.workflow.run_id || run.reason)
            .map((run) => (
              <div key={run.run_id}>
                {run.workflow_id} · {run.stage_id} · {run.status} {run.reason}
              </div>
            ))}
          {!!sessions.length && (
            <details open={!hasEvents}>
              <summary>Delegated sessions · {sessions.length}</summary>
              {sessions.map((s) => (
                <div key={s.id}>
                  <Button type="link" onClick={() => onSelect(s.id)}>
                    {s.agent} · {s.id}
                  </Button>
                  {s.description} · {activityStatus(s)} {attributed(s.outcome, s.stopped_by)}
                </div>
              ))}
            </details>
          )}
        </div>
      )}
    </>
  );
}
