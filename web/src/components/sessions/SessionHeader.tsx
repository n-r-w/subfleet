import { LinkOutlined } from '@ant-design/icons';
import { Alert, Tag } from 'antd';
import type { ReactNode } from 'react';
import type { TaskSnapshot, WebSessionDetail } from '../../api/types';
import { isActiveStatus } from '../../state/sessionTree';
import { abbreviateHomePath } from '../../utils/format';
import { COPY_REFERENCE, REFERENCE_COPIED } from '../memory/referenceLabels';
import { formatContextUsage } from '../metrics/metricsFormat';
import { SubagentContextUsage } from '../metrics/SubagentContextUsage';
import { CopyButton } from '../ui/CopyButton';
import { DisclosureSummary } from '../ui/Disclosure';
import { EntityIcon, sessionCallState } from '../ui/EntityIcon';
import { EntityTiming } from '../ui/Timing';
import { ViewHeader } from '../ui/ViewHeader';
import { WorkflowLabel } from '../ui/WorkflowBadge';

// Labels used when session metadata has not resolved.
const parentFallback = 'Parent session';
const directoryFallback = 'Unknown directory';

// Resolved session identity and optional contextual links.
interface SessionInfoProps {
  /** Home directory used to abbreviate the working path. */
  homePath?: string;
  /** Resolved session for the current route. */
  session: WebSessionDetail;
  /** Agent role shown on the parent chip. */
  parentAgent?: string;
  /** Full parent description, shown only in the tooltip. */
  parentDescription?: string;
  /** Active workflow owned by this session, if any. */
  activeWorkflow?: TaskSnapshot['workflows'][number];
  /** Opens a related session in the same detail pane. */
  onSelectSession?: (sessionId: string) => void;
}

// Keeps navigation mounted even when the session information cannot be displayed.
export function SessionHeader({
  session,
  actions,
  findControl,
  onBack,
  ...info
}: Omit<SessionInfoProps, 'session'> & {
  /** Currently resolved session, absent during initial loading. */
  session?: WebSessionDetail;
  /** Stop control supplied by the session's stop owner. */
  actions?: ReactNode;
  /** Optional full-history find trigger for managed subagents. */
  findControl?: ReactNode;
  /** Returns to the previously reviewed pane. */
  onBack?: () => void;
}) {
  const title = session?.description || session?.agent;
  const reference = session?.memory_ref;
  return (
    <ViewHeader
      className="sf-detail-head"
      onBack={onBack}
      icon={
        session && (
          <EntityIcon
            kind="subagent"
            callState={sessionCallState(session.status, session.outcome)}
            title="Subagent"
          />
        )
      }
      heading={title && <strong title={title}>{title}</strong>}
      tools={actions}
      lifecycle={
        reference ? (
          <>
            {findControl}
            <CopyButton
              key={reference}
              text={reference}
              actionLabel={COPY_REFERENCE}
              icon={<LinkOutlined />}
              successMessage={REFERENCE_COPIED}
              payload
            />
          </>
        ) : (
          findControl
        )
      }
      metadata={session && <SessionInfo {...info} session={session} />}
    />
  );
}

// Shows metadata and alerts in the scrollable row below title and navigation.
function SessionInfo({
  homePath,
  session,
  activeWorkflow,
  onSelectSession,
  parentAgent,
  parentDescription,
}: SessionInfoProps) {
  const path = session.physical_cwd || session.cwd;
  const active = isActiveStatus(session.status);
  const parentId = session.parent_session_id;
  const initiator =
    !parentId && session.initiator !== 'orchestrator' && session.initiator !== session.backend
      ? session.initiator
      : undefined;
  const parentName = parentAgent || parentFallback;
  const parentTitle = parentDescription || parentName;
  const directory = path ? abbreviateHomePath(path, homePath) : directoryFallback;
  const parentContent = (
    <>
      <EntityIcon kind="parent" size={12} />
      <span className="sf-parent-role">{parentName}</span>
    </>
  );
  const runtime = [initiator, session.backend, session.model, session.thinking]
    .filter(Boolean)
    .join(' · ');
  const workflowTitle = activeWorkflow
    ? activeWorkflow.stage_summary
      ? `Workflow ${activeWorkflow.workflow_id} · stage ${activeWorkflow.stage_id}: ${activeWorkflow.stage_summary}`
      : `Workflow ${activeWorkflow.workflow_id} · stage ${activeWorkflow.stage_id}`
    : undefined;
  const hasContextUsage = formatContextUsage(session.context_usage) !== undefined;

  return (
    <div className="sf-detail-content">
      <div className="sf-detail-meta-strip">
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
          <span className="sf-detail-location">
            <span className="sf-detail-runtime" title={runtime}>
              {runtime}
            </span>
            <span className="sf-detail-directory" title={path}>
              {' · '}
              {directory}
            </span>
          </span>
          <span className="sf-detail-timing">
            {' · '}
            <EntityTiming
              createdAt={session.created_at}
              latestActivityAt={session.latest_activity_at}
              active={active}
            />
            {hasContextUsage && (
              <>
                <span className="sf-metrics-sep" aria-hidden="true">
                  {' · '}
                </span>
                <SubagentContextUsage usage={session.context_usage} surface="header" />
              </>
            )}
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
