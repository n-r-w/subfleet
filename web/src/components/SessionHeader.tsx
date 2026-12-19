import { WarningOutlined } from '@ant-design/icons';
import { Alert, Tag } from 'antd';
import type { ReactNode } from 'react';
import type { TaskSnapshot, WebSessionDetail } from '../api/types';
import { isActiveStatus } from '../state/sessionTree';
import { formatTimestamp } from '../utils/format';
import { EntityIcon } from './EntityIcon';
import { SessionStatus } from './SessionStatus';

export interface SessionHeaderProps {
  session: WebSessionDetail;
  parentLabel?: string;
  activeWorkflow?: TaskSnapshot['workflows'][number];
  onSelectSession?: (sessionId: string) => void;
  actions?: ReactNode;
}

export function SessionHeader({
  session,
  activeWorkflow,
  onSelectSession,
  parentLabel,
  actions,
}: SessionHeaderProps) {
  const modelDisplay = [session.model, session.thinking].filter(Boolean).join(' · ');
  const workflowTitle = activeWorkflow
    ? activeWorkflow.stage_summary
      ? `Workflow ${activeWorkflow.workflow_id} · stage ${activeWorkflow.stage_id}: ${activeWorkflow.stage_summary}`
      : `Workflow ${activeWorkflow.workflow_id} · stage ${activeWorkflow.stage_id}`
    : undefined;

  return (
    <div className="sf-detail-head">
      <div className="sf-detail-title-row">
        <div className="sf-detail-title-left">
          <EntityIcon kind="subagent" />
          <strong>{session.description || session.agent}</strong>
          <SessionStatus session={session} />
          <Tag color="purple">{session.agent}</Tag>
          {activeWorkflow && isActiveStatus(session.status) ? (
            <Tag
              color="geekblue"
              icon={<EntityIcon kind="workflow" />}
              className="sf-detail-workflow-tag"
              title={workflowTitle}
            >
              {activeWorkflow.workflow_id} · {activeWorkflow.stage_id}
            </Tag>
          ) : null}
          {session.has_write_fault ? (
            <Tag color="warning" icon={<WarningOutlined />}>
              storage fault
            </Tag>
          ) : null}
        </div>
        {actions}
      </div>

      <div className="sf-detail-meta-strip">
        {session.initiator && session.initiator !== 'orchestrator' && (
          <span className="sf-meta-chip">
            <span className="sf-meta-key">Initiator</span>
            <code>{session.initiator}</code>
          </span>
        )}
        {session.parent_session_id ? (
          <span className="sf-meta-chip">
            <span className="sf-meta-key">Parent</span>
            {onSelectSession ? (
              <button
                type="button"
                className="sf-inline-link"
                title={session.parent_session_id}
                onClick={() => {
                  if (session.parent_session_id) {
                    onSelectSession(session.parent_session_id);
                  }
                }}
              >
                {parentLabel || 'Parent session'}
              </button>
            ) : (
              <span title={session.parent_session_id}>{parentLabel || 'Parent session'}</span>
            )}
          </span>
        ) : null}
        <span className="sf-meta-chip">
          <span className="sf-meta-key">Backend</span>
          <code>
            {session.backend} ({session.driver})
          </code>
        </span>
        {modelDisplay ? (
          <span className="sf-meta-chip">
            <span className="sf-meta-key">Model</span>
            <code>{modelDisplay}</code>
          </span>
        ) : null}
        <span className="sf-meta-chip sf-meta-chip-cwd">
          <span className="sf-meta-key">Dir</span>
          <code className="sf-wrap-code">{session.physical_cwd || 'Unknown directory'}</code>
        </span>
        <span className="sf-detail-dates">
          <span>
            <span className="sf-meta-key">Created:</span> {formatTimestamp(session.created_at)}
          </span>
          <span className="sf-meta-sep" aria-hidden="true">
            ·
          </span>
          <span>
            <span className="sf-meta-key">Last change:</span>{' '}
            {formatTimestamp(session.latest_activity_at)}
          </span>
        </span>
      </div>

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
