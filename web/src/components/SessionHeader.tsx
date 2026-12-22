import { Alert, Tag } from 'antd';
import type { ReactNode } from 'react';
import type { TaskSnapshot, WebSessionDetail } from '../api/types';
import { isActiveStatus } from '../state/sessionTree';
import { useLiveNow } from '../state/useLiveNow';
import { abbreviateHomePath } from '../utils/format';
import { DisclosureSummary } from './Disclosure';
import { EntityIcon, sessionCallState } from './EntityIcon';
import { SessionStatus } from './SessionStatus';
import { EntityTiming } from './Timing';
import { WorkflowLabel } from './WorkflowBadge';

// Resolved session identity and optional contextual links.
interface SessionInfoProps {
  /** Home directory used to abbreviate the working path. */
  homePath?: string;
  /** Resolved session for the current route. */
  session: WebSessionDetail;
  /** Display name for the parent link. */
  parentLabel?: string;
  /** Active workflow owned by this session, if any. */
  activeWorkflow?: TaskSnapshot['workflows'][number];
  /** Opens a related session in the same detail pane. */
  onSelectSession?: (sessionId: string) => void;
}

// Keeps navigation mounted even when the session information cannot be displayed.
export function SessionHeader({
  session,
  actions,
  ...info
}: Omit<SessionInfoProps, 'session'> & { session?: WebSessionDetail; actions?: ReactNode }) {
  return (
    <header className="sf-detail-head">
      <div className="sf-detail-title-left">
        {session && (
          <>
            <EntityIcon
              kind="subagent"
              callState={sessionCallState(session.status, session.outcome)}
              title="Subagent"
            />
            <strong title={session.description || session.agent}>
              {session.description || session.agent}
            </strong>
          </>
        )}
      </div>
      {actions}
      {session && <SessionInfo {...info} session={session} />}
    </header>
  );
}

// Shows metadata and alerts in the scrollable row below title and navigation.
function SessionInfo({
  homePath,
  session,
  activeWorkflow,
  onSelectSession,
  parentLabel,
}: SessionInfoProps) {
  const path = session.physical_cwd || session.cwd;
  const active = isActiveStatus(session.status);
  const now = useLiveNow(active);
  const initiator =
    session.initiator !== 'orchestrator' && session.initiator !== session.backend
      ? session.initiator
      : undefined;
  const parentId = session.parent_session_id;
  const parentName = parentLabel || 'Parent session';
  const parentTitle = `Parent session: ${parentName}`;
  const parentContent = (
    <>
      <EntityIcon kind="parent" size={12} />
      {parentName}
    </>
  );
  const modelDisplay = [session.model, session.thinking].filter(Boolean).join(' · ');
  const workflowTitle = activeWorkflow
    ? activeWorkflow.stage_summary
      ? `Workflow ${activeWorkflow.workflow_id} · stage ${activeWorkflow.stage_id}: ${activeWorkflow.stage_summary}`
      : `Workflow ${activeWorkflow.workflow_id} · stage ${activeWorkflow.stage_id}`
    : undefined;

  return (
    <div className="sf-detail-content">
      <div className="sf-detail-meta-strip">
        <SessionStatus session={session} />
        <Tag color="purple">{session.agent}</Tag>
        {activeWorkflow && active ? (
          <Tag
            variant="filled"
            icon={<EntityIcon kind="workflow" size={12} />}
            className="sf-detail-workflow-tag"
            title={workflowTitle}
          >
            <WorkflowLabel workflow={activeWorkflow.workflow_id} detail={activeWorkflow.stage_id} />
          </Tag>
        ) : null}
        {parentId &&
          (onSelectSession ? (
            <button
              type="button"
              className="sf-parent-chip"
              title={parentTitle}
              onClick={() => onSelectSession(parentId)}
            >
              {parentContent}
            </button>
          ) : (
            <span className="sf-parent-chip" title={parentTitle}>
              {parentContent}
            </span>
          ))}
        <span className="sf-detail-facts">
          {initiator && (
            <>
              <span title="Initiator">{initiator}</span>
              {' · '}
            </>
          )}
          <span>{session.backend}</span>
          {' · '}
          {modelDisplay && (
            <>
              <span>{modelDisplay}</span>
              {' · '}
            </>
          )}
          <span title={path}>
            {path ? abbreviateHomePath(path, homePath) : 'Unknown directory'}
          </span>
          {' · '}
          <EntityTiming
            createdAt={session.created_at}
            latestActivityAt={session.latest_activity_at}
            active={active}
            now={now}
          />
        </span>
      </div>

      {session.has_write_fault || session.write_fault ? (
        <Alert
          type="warning"
          showIcon
          title="Could not save session changes"
          description={
            <>
              {session.write_fault?.uncertain &&
                'Delivery is uncertain. Check history before retrying.'}
              {session.write_fault && (
                <details>
                  <DisclosureSummary>Technical details</DisclosureSummary>
                  {session.write_fault.code}: <span>{session.write_fault.message}</span>
                </details>
              )}
            </>
          }
        />
      ) : null}

      {session.failure ? (
        <Alert
          type="error"
          showIcon
          title="Session failed"
          description={
            <>
              {session.failure.uncertain && 'The result is uncertain. '}
              {session.failure.may_have_effects && 'Check for changes before retrying.'}
              <details>
                <DisclosureSummary>Technical details</DisclosureSummary>
                {session.failure.code}: {session.failure.message}
              </details>
            </>
          }
        />
      ) : null}
    </div>
  );
}
