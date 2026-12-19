import { BranchesOutlined, WarningOutlined } from '@ant-design/icons';
import { Alert, Tag } from 'antd';
import type { WebSessionDetail } from '../api/types';
import type { ActiveWorkflowState } from '../state/sessionCache';
import {
  activityStatus,
  attributed,
  formatTimestamp,
  sessionOutcomeColor,
  sessionStatusColor,
} from '../utils/format';

export interface SessionHeaderProps {
  session: WebSessionDetail;
  activeWorkflow?: ActiveWorkflowState;
  onSelectSession?: (sessionId: string) => void;
}

export function SessionHeader({ session, activeWorkflow, onSelectSession }: SessionHeaderProps) {
  const modelDisplay = [session.model, session.thinking].filter(Boolean).join(' · ');
  const workflowTitle = activeWorkflow
    ? activeWorkflow.stageSummary
      ? `Workflow ${activeWorkflow.workflowId} · stage ${activeWorkflow.stageId}: ${activeWorkflow.stageSummary}`
      : `Workflow ${activeWorkflow.workflowId} · stage ${activeWorkflow.stageId}`
    : undefined;

  return (
    <div className="sf-detail-head">
      <div className="sf-detail-title-row">
        <div className="sf-detail-title-left">
          <code className="sf-detail-id">{session.id}</code>
          <Tag color={sessionStatusColor(session.status)}>{activityStatus(session)}</Tag>
          {session.outcome ? (
            <Tag color={sessionOutcomeColor(session.outcome)}>
              {attributed(session.outcome, session.stopped_by)}
            </Tag>
          ) : null}
          <Tag color="purple">{session.agent}</Tag>
          {activeWorkflow ? (
            <Tag
              color="geekblue"
              icon={<BranchesOutlined />}
              className="sf-detail-workflow-tag"
              title={workflowTitle}
            >
              {activeWorkflow.workflowId} · {activeWorkflow.stageId}
            </Tag>
          ) : null}
          {session.has_write_fault ? (
            <Tag color="warning" icon={<WarningOutlined />}>
              storage fault
            </Tag>
          ) : null}
        </div>
        <div className="sf-detail-dates">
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
        </div>
      </div>

      {session.description ? <div className="sf-detail-desc">{session.description}</div> : null}

      <div className="sf-detail-meta-strip">
        <span className="sf-meta-chip">
          <span className="sf-meta-key">Initiator</span>
          <code>{session.initiator}</code>
        </span>
        <span className="sf-meta-chip">
          <span className="sf-meta-key">Orchestrator</span>
          <code>{session.orchestrator_id}</code>
        </span>
        {session.parent_session_id ? (
          <span className="sf-meta-chip">
            <span className="sf-meta-key">Parent</span>
            {onSelectSession ? (
              <button
                type="button"
                className="sf-inline-link"
                onClick={() => {
                  if (session.parent_session_id) {
                    onSelectSession(session.parent_session_id);
                  }
                }}
              >
                <code className="sf-inline-link-code">{session.parent_session_id}</code>
              </button>
            ) : (
              <code>{session.parent_session_id}</code>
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
