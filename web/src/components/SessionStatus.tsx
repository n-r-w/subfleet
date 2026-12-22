import { Tag } from 'antd';
import type { WebSessionSummary } from '../api/types';
import { isActiveStatus } from '../state/sessionTree';
import { activityStatus, attributed, sessionOutcomeColor } from '../utils/format';

// Renders only non-baseline session qualifiers; running, completed, failed, and idle live on the entity icon.
export function SessionStatus({ session }: { session: WebSessionSummary }) {
  // A resumed session can still carry its previous turn's outcome.
  const outcome = !isActiveStatus(session.status) && session.outcome;
  const status = activityStatus(session);
  const showWaiting = status === 'Waiting';
  const showOutcome = Boolean(outcome && outcome !== 'completed' && outcome !== 'failed');
  if (!showWaiting && !showOutcome) return null;
  return (
    <>
      {showWaiting && <Tag color="warning">{status}</Tag>}
      {showOutcome && outcome && (
        <Tag color={sessionOutcomeColor(outcome)}>{attributed(outcome, session.stopped_by)}</Tag>
      )}
    </>
  );
}
