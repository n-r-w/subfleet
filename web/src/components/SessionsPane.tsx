import { WarningOutlined } from '@ant-design/icons';
import { Button, Input, Tag } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import type { TaskSnapshot, WebSessionSummary } from '../api/types';
import { isActiveStatus, type SessionSort, sessionRows } from '../state/sessionTree';
import {
  abbreviateHomePath,
  formatElapsed,
  formatShortTime,
  formatTimestamp,
} from '../utils/format';
import { EntityIcon } from './EntityIcon';
import { SearchSelect } from './SearchSelect';
import { SessionStatus } from './SessionStatus';

interface SessionsPaneProps {
  homePath?: string;
  workspace?: string;
  sessions: WebSessionSummary[];
  workflows?: ReadonlyMap<string, TaskSnapshot['workflows'][number]>;
  selectedSessionId?: string;
  onSelectSession: (id: string) => void;
}

export function SessionsPane({
  homePath,
  workspace,
  sessions,
  workflows,
  selectedSessionId,
  onSelectSession,
}: SessionsPaneProps) {
  const [sort, setSort] = useState<SessionSort>('active');
  const [search, setSearch] = useState('');
  const [status, setStatus] = useState('all');
  const rows = useMemo(() => {
    const query = search.trim().toLowerCase();
    const matchingSessions = sessions.filter((session) => {
      const outcome = isActiveStatus(session.status)
        ? 'active'
        : (session.outcome ?? (session.status === 'error' ? 'failed' : undefined));
      if (status !== 'all' && status !== outcome) return false;
      const run = workflows?.get(session.id);
      return (
        !query ||
        [session.id, session.agent, session.description, run?.workflow_id, run?.stage_id].some(
          (value) => value?.toLowerCase().includes(query),
        )
      );
    });
    return sessionRows(matchingSessions, sort);
  }, [sessions, sort, search, status, workflows]);
  const active = sessions.some((s) => isActiveStatus(s.status));
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!active) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [active]);

  if (!sessions.length) return null;
  return (
    <>
      <div className="sf-chat-tools">
        <Input
          size="small"
          allowClear
          placeholder="Search subagents"
          aria-label="Search subagents"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
        />
        <div className="sf-row">
          <SearchSelect
            size="small"
            searchable={false}
            popupMatchSelectWidth={false}
            aria-label="Filter by status"
            value={status}
            onChange={setStatus}
            options={[
              { value: 'all', label: 'All' },
              { value: 'active', label: 'Running' },
              { value: 'completed', label: 'Completed' },
              { value: 'failed', label: 'Failed' },
              { value: 'stopped', label: 'Stopped' },
            ]}
          />
          <SearchSelect
            size="small"
            searchable={false}
            popupMatchSelectWidth={false}
            aria-label="Sort subagents"
            value={sort}
            onChange={(next) => setSort(next as SessionSort)}
            options={[
              { value: 'active', label: 'Running first' },
              { value: 'newest', label: 'Newest' },
              { value: 'oldest', label: 'Oldest' },
            ]}
          />
        </div>
      </div>
      {!rows.length && (
        <div className="sf-empty-pad">
          No matching subagents{' '}
          <Button
            size="small"
            onClick={() => {
              setSearch('');
              setStatus('all');
            }}
          >
            Reset
          </Button>
        </div>
      )}
      <ul className="sf-scroll sf-session-list" aria-label="Subagents">
        {rows.map(({ session, depth }) => {
          const last = session.latest_activity_at;
          const running = isActiveStatus(session.status);
          const run = running ? workflows?.get(session.id) : undefined;
          const headline = session.description || session.agent;
          const end = running ? now : Date.parse(last);
          const elapsed = formatElapsed(end - Date.parse(session.created_at));
          const path = session.physical_cwd || session.cwd;
          return (
            <li
              key={session.id}
              className={depth ? 'sf-nested' : undefined}
              style={{ marginInlineStart: Math.min(depth, 4) * 14 }}
            >
              <button
                type="button"
                className="sf-session-card"
                data-active={running}
                aria-current={session.id === selectedSessionId ? 'true' : undefined}
                onClick={() => onSelectSession(session.id)}
              >
                <span className="sf-row">
                  <EntityIcon kind="subagent" />
                  <strong className="sf-sess-desc" title={headline}>
                    {headline}
                  </strong>
                </span>
                <span className="sf-row">
                  <SessionStatus session={session} />
                  <Tag color="purple">{session.agent}</Tag>
                  {session.has_write_fault && (
                    <Tag color="warning" icon={<WarningOutlined />}>
                      storage fault
                    </Tag>
                  )}
                </span>
                {run && (
                  <span
                    className="sf-session-stage"
                    data-state={run.status}
                    title={[
                      `${run.workflow_id} · ${run.stage_id} · ${run.status}`,
                      run.description,
                      run.stage_summary,
                      run.reason,
                    ]
                      .filter(Boolean)
                      .join('\n')}
                  >
                    <EntityIcon kind="workflow" size={12} /> {run.workflow_id} · {run.stage_id}
                  </span>
                )}
                {path !== workspace && (
                  <span className="sf-item-path" title={path}>
                    {path ? abbreviateHomePath(path, homePath) : 'Unknown directory'}
                  </span>
                )}
                <span className="sf-session-time">
                  <time dateTime={last} title={formatTimestamp(last)}>
                    {formatShortTime(last)}
                  </time>
                  <span title="Elapsed time">{elapsed}</span>
                </span>
              </button>
            </li>
          );
        })}
      </ul>
    </>
  );
}
