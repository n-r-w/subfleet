import { Button } from 'antd';
import { useState } from 'react';
import type { TaskSnapshot, WebSessionStatus } from '../api/types';
import { formatTimestamp } from '../utils/format';
import { SessionsPane } from './SessionsPane';
import { WorkflowEventBody } from './WorkflowEventBody';

interface ActivityProps {
  snapshot: TaskSnapshot;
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
      [s.id, s.agent, s.description, s.initiator, s.cwd, s.physical_cwd].some((value) =>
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
  onSelect,
  pages,
  loadOlder,
  busy,
}: ActivityProps & { pages: TaskSnapshot[]; loadOlder: () => void; busy: boolean }) {
  const { task, sessions, workflows } = snapshot;
  const events = new Map(
    pages
      .slice()
      .reverse()
      .flatMap((page) => page.timeline.map((row) => [row.cursor, row] as const)),
  );
  const byId = new Map(sessions.map((s) => [s.id, s]));
  return (
    <>
      <header className="sf-task-head">
        <div className="sf-row">
          <strong>{task.title}</strong>
          <span data-state={task.status}>{task.status}</span>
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
      <div className="sf-scroll sf-timeline">
        {pages.at(-1)?.has_more && (
          <Button size="small" disabled={busy} onClick={loadOlder}>
            Earlier activity
          </Button>
        )}
        {[...events.values()].map((item) => {
          const id = item.session_id;
          const session = id ? byId.get(id) : undefined;
          return (
            <article key={item.cursor}>
              <div className="sf-row">
                <time>{formatTimestamp(item.created_at)}</time>
                <strong>{item.kind.replaceAll('_', ' ')}</strong>
                {id && (
                  <Button size="small" onClick={() => onSelect(id)}>
                    {session?.agent} · {id}
                  </Button>
                )}
                {item.prompt_number && <span>#{item.prompt_number}</span>}
                <b data-state={item.outcome}>{item.outcome}</b>
              </div>
              {session && <div>{session.description}</div>}
              {item.workflow && <WorkflowEventBody event={item.workflow} />}
            </article>
          );
        })}
        {!events.size && <div className="sf-empty-pad">No recorded events</div>}
        {workflows
          .filter((run) => !task.workflow || run.run_id !== task.workflow.run_id || run.reason)
          .map((run) => (
            <div key={run.run_id}>
              {run.workflow_id} · {run.stage_id} · {run.status} {run.reason}
            </div>
          ))}
        {!!sessions.length && (
          <details open={!events.size}>
            <summary>Delegated sessions · {sessions.length}</summary>
            {sessions.map((s) => (
              <div key={s.id}>
                <Button type="link" onClick={() => onSelect(s.id)}>
                  {s.agent} · {s.id}
                </Button>
                {s.description} · {s.status} {s.outcome}
              </div>
            ))}
          </details>
        )}
      </div>
    </>
  );
}
