import { WarningOutlined } from '@ant-design/icons';
import { Alert, Descriptions, Tag } from 'antd';
import type { WebSessionDetail } from '../api/types';
import { formatTimestamp, sessionOutcomeColor, sessionStatusColor } from '../utils/format';

export interface SessionHeaderProps {
  session: WebSessionDetail;
}

export function SessionHeader({ session }: SessionHeaderProps) {
  const items: { key: string; label: string; children: React.ReactNode }[] = [
    { key: 'id', label: 'Session ID', children: <code>{session.id}</code> },
    { key: 'role', label: 'Subagent role', children: <Tag color="purple">{session.agent}</Tag> },
    { key: 'initiator', label: 'Initiator', children: <code>{session.initiator}</code> },
    {
      key: 'orchestrator',
      label: 'Orchestrator',
      children: <code>{session.orchestrator_id}</code>,
    },
    { key: 'backend', label: 'Backend', children: <code>{session.backend}</code> },
    { key: 'driver', label: 'Driver', children: <code>{session.driver}</code> },
  ];

  if (session.local_id && session.local_id !== session.id) {
    items.push({ key: 'local_id', label: 'Local ID', children: <code>{session.local_id}</code> });
  }
  if (session.model) {
    items.push({ key: 'model', label: 'Model', children: <code>{session.model}</code> });
  }
  if (session.thinking) {
    items.push({ key: 'thinking', label: 'Thinking', children: <code>{session.thinking}</code> });
  }
  items.push(
    {
      key: 'cwd',
      label: 'Working dir',
      children: <code className="sf-wrap-code">{session.cwd}</code>,
    },
    { key: 'created', label: 'Created', children: formatTimestamp(session.created_at) },
    { key: 'updated', label: 'Updated', children: formatTimestamp(session.updated_at) },
    {
      key: 'activity',
      label: 'Latest activity',
      children: formatTimestamp(session.latest_activity_at),
    },
  );
  if (session.last_turn_at) {
    items.push({
      key: 'last_turn',
      label: 'Last turn',
      children: formatTimestamp(session.last_turn_at),
    });
  }

  return (
    <div className="sf-detail-head">
      <div className="sf-detail-title-row">
        <div className="sf-detail-title-left">
          <code className="sf-detail-id">{session.id}</code>
          <Tag color={sessionStatusColor(session.status)}>{session.status}</Tag>
          {session.outcome ? (
            <Tag color={sessionOutcomeColor(session.outcome)}>{session.outcome}</Tag>
          ) : null}
          <Tag color="purple">{session.agent}</Tag>
          {session.has_write_fault ? (
            <Tag color="warning" icon={<WarningOutlined />}>
              storage fault
            </Tag>
          ) : null}
        </div>
      </div>

      {session.description ? <div className="sf-detail-desc">{session.description}</div> : null}

      <Descriptions
        size="small"
        column={{ xs: 1, sm: 2, lg: 3 }}
        items={items}
        className="sf-meta-descriptions"
      />

      {session.has_write_fault || session.write_fault ? (
        <Alert
          type="warning"
          showIcon
          title={
            session.write_fault
              ? `Storage fault (${session.write_fault.code})`
              : 'Live storage fault detected'
          }
          description={
            session.write_fault
              ? `${session.write_fault.message}${session.write_fault.uncertain ? ' (delivery uncertain)' : ''}`
              : 'One or more session state writes failed while the daemon was running.'
          }
        />
      ) : null}

      {session.failure ? (
        <Alert
          type="error"
          showIcon
          title={`Failure (${session.failure.code})`}
          description={`${session.failure.message}${session.failure.uncertain ? ' (uncertain)' : ''}${session.failure.may_have_effects ? ' (may have side effects)' : ''}`}
        />
      ) : null}
    </div>
  );
}
