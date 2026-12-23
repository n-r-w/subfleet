import { Tag } from 'antd';
import type { WebSessionSummary } from '../api/types';
import { isActiveStatus } from '../state/sessionTree';
import { activityStatus } from '../utils/format';

// Renders only qualifiers not conveyed by the session lifecycle icon.
export function SessionStatus({ session }: { session: WebSessionSummary }) {
  // A resumed session can still carry its previous turn's outcome.
  const outcome = !isActiveStatus(session.status) && session.outcome;
  const status = activityStatus(session);
  const showWaiting = status === 'Waiting';
  const showOutcome =
    outcome && outcome !== 'completed' && outcome !== 'failed' && outcome !== 'stopped';
  if (!showWaiting && !showOutcome) return null;
  return (
    <>
      {showWaiting && <Tag color="warning">{status}</Tag>}
      {showOutcome && <Tag>{outcome}</Tag>}
    </>
  );
}
