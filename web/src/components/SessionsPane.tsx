import { WarningOutlined } from '@ant-design/icons';
import { Tag } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import type { TaskSnapshot, WebSessionSummary } from '../api/types';
import { isActiveStatus, sessionRows } from '../state/sessionTree';
import { formatElapsed, formatShortTime, formatTimestamp } from '../utils/format';
import { SessionStatus } from './SessionStatus';

interface SessionsPaneProps {
  workspace?: string;
  sessions: WebSessionSummary[];
  workflows?: ReadonlyMap<string, TaskSnapshot['workflows'][number]>;
  selectedSessionId?: string;
  onSelectSession: (id: string) => void;
}

export function SessionsPane({
  workspace,
  sessions,
  workflows,
  selectedSessionId,
  onSelectSession,
}: SessionsPaneProps) {
  const rows = useMemo(() => sessionRows(sessions), [sessions]);
  const active = sessions.some((s) => isActiveStatus(s.status));
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!active) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [active]);

  return (
    <ul className="sf-scroll sf-session-list" aria-label="Subagents">
      {rows.map(({ session, depth }) => {
        const run = workflows?.get(session.id);
        const last = session.latest_activity_at;
        const end = isActiveStatus(session.status) ? now : Date.parse(last);
        const elapsed = formatElapsed(end - Date.parse(session.created_at));
        const path = session.physical_cwd || session.cwd;
        return (
          <li key={session.id} style={{ marginInlineStart: Math.min(depth, 4) * 10 }}>
            <button
              type="button"
              className="sf-session-card"
              aria-current={session.id === selectedSessionId ? 'true' : undefined}
              onClick={() => onSelectSession(session.id)}
            >
              <span className="sf-row">
                <code>{session.id}</code>
                <SessionStatus session={session} />
                <Tag color="purple">{session.agent}</Tag>
                {session.has_write_fault && (
                  <Tag color="warning" icon={<WarningOutlined />}>
                    storage fault
                  </Tag>
                )}
              </span>
              {session.description && (
                <span className="sf-sess-desc" title={session.description}>
                  {session.description}
                </span>
              )}
              {run && (
                <span
                  className="sf-session-stage"
                  data-state={run.status}
                  title={[run.description, run.stage_summary, run.reason]
                    .filter(Boolean)
                    .join('\n')}
                >
                  {run.workflow_id} · {run.stage_id} · {run.status}
                </span>
              )}
              {path !== workspace && (
                <span className="sf-item-path" title={path}>
                  {path || 'Unknown directory'}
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
  );
}
