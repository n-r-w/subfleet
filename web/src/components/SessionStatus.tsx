import { Tag } from 'antd';
import type { WebSessionSummary } from '../api/types';
import { isActiveStatus } from '../state/sessionTree';
import {
  activityStatus,
  attributed,
  sessionOutcomeColor,
  sessionStatusColor,
} from '../utils/format';

export function SessionStatus({ session }: { session: WebSessionSummary }) {
  // A resumed session can still carry its previous turn's outcome.
  const outcome = !isActiveStatus(session.status) && session.outcome;
  const status = activityStatus(session);
  return (
    <>
      {(!outcome || (status !== 'idle' && status !== 'suspended')) && (
        <Tag
          className={status === 'running' ? 'sf-running' : undefined}
          color={sessionStatusColor(session.status)}
        >
          {status}
        </Tag>
      )}
      {outcome && (
        <Tag color={sessionOutcomeColor(outcome)}>{attributed(outcome, session.stopped_by)}</Tag>
      )}
    </>
  );
}
