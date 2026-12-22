import { Alert, Tag } from 'antd';
import { type ReactNode, useEffect, useState } from 'react';
import type { TaskSnapshot, WebSessionDetail } from '../api/types';
import { isActiveStatus } from '../state/sessionTree';
import { abbreviateHomePath, formatElapsed, formatTimestamp } from '../utils/format';
import { DisclosureSummary } from './Disclosure';
import { EntityIcon, sessionCallState } from './EntityIcon';
import { SessionStatus } from './SessionStatus';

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

// Keeps elapsed time live only while the session is active.
function Duration({ session }: { session: WebSessionDetail }) {
  const active = isActiveStatus(session.status);
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [active]);
  return formatElapsed(
    (active ? now : Date.parse(session.latest_activity_at)) - Date.parse(session.created_at),
  );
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
        {activeWorkflow && isActiveStatus(session.status) ? (
          <Tag
            variant="filled"
            icon={<EntityIcon kind="workflow" />}
            className="sf-detail-workflow-tag"
            title={workflowTitle}
          >
            {activeWorkflow.workflow_id} · {activeWorkflow.stage_id}
          </Tag>
        ) : null}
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
                onClick={() => {
                  if (session.parent_session_id) {
                    onSelectSession(session.parent_session_id);
                  }
                }}
              >
                {parentLabel || 'Parent session'}
              </button>
            ) : (
              <span>{parentLabel || 'Parent session'}</span>
            )}
          </span>
        ) : null}
        <span className="sf-meta-chip">
          <span className="sf-meta-key">Backend</span>
          <code>{session.backend}</code>
        </span>
        {modelDisplay ? (
          <span className="sf-meta-chip">
            <span className="sf-meta-key">Model</span>
            <code>{modelDisplay}</code>
          </span>
        ) : null}
        <span className="sf-meta-chip sf-meta-chip-cwd">
          <span className="sf-meta-key">Dir</span>
          <code title={path} className="sf-wrap-code">
            {path ? abbreviateHomePath(path, homePath) : 'Unknown directory'}
          </code>
        </span>
        <span className="sf-detail-dates">
          <span>
            <span className="sf-meta-key">Created</span> {formatTimestamp(session.created_at)}
          </span>
          <span className="sf-meta-sep" aria-hidden="true">
            ·
          </span>
          <span>
            <span className="sf-meta-key">Duration</span> <Duration session={session} />
          </span>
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
