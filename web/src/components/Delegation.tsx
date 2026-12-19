import type { Action, WebSessionSummary } from '../api/types';
import { attributed, formatShortTime, formatTimestamp } from '../utils/format';

export function Delegation({
  action,
  onSelect,
  session,
}: {
  action: Action;
  onSelect: (id: string) => void;
  session?: WebSessionSummary;
}) {
  const wait = action.tool === 'subagent_wait';
  const start = action.tool === 'subagent_start';
  const target = action.target_id;
  const count = action.targets.filter((t) => t.outcome).length;
  const results =
    count === action.targets.length
      ? `${count} result${count === 1 ? '' : 's'}`
      : `${count} of ${action.targets.length} results`;
  const result = action.diagnostic
    ? 'Error'
    : action.timed_out
      ? 'Timed out'
      : wait && action.returned !== undefined
        ? results
        : action.returned === undefined && !action.effect
          ? 'Pending'
          : undefined;
  const summary = wait
    ? `${action.returned === undefined ? 'Waiting' : 'Waited'} for ${action.targets.map((t) => t.session_id ?? t.local_id).join(', ')}`
    : start
      ? target
        ? `Started ${target}${session ? ` (${session.agent}): ${session.description}` : ''}`
        : 'Start subagent'
      : target
        ? `Sent message to ${target}${session ? ` (${session.agent})` : ''}`
        : 'Sent message';
  return (
    <div className="sf-row sf-action">
      <span className="sf-pill" data-state={wait ? 'Waiting' : 'active'}>
        {wait ? 'Wait' : 'Agent'}
      </span>
      {target && !wait ? (
        <button className="sf-action-link" type="button" onClick={() => onSelect(target)}>
          {summary}
        </button>
      ) : null}
      <details>
        <summary aria-label={target && !wait ? `Details for ${target}` : undefined}>
          {(!target || wait) && <span>{summary}</span>}
          {result && (
            <b data-state={action.diagnostic ? 'failed' : action.timed_out ? 'Waiting' : undefined}>
              {result}
            </b>
          )}
        </summary>
        <div>
          {action.caller_prompt && <span>Instruction #{action.caller_prompt} · </span>}
          {action.target_prompt && <span>Target instruction #{action.target_prompt} · </span>}
          {wait && (
            <span>
              {action.any ? 'Any' : 'All'} · {action.timeout_seconds}s
              {(action.timed_out || action.diagnostic) && ` · ${results}`}
            </span>
          )}
          {!wait && (
            <span>
              {action.returned !== undefined
                ? 'Returned'
                : action.effect
                  ? 'Confirmed'
                  : 'Awaiting result'}
            </span>
          )}
          {action.targets.map((t) => {
            const id = t.session_id;
            if (id === target && target && !t.outcome && !t.diagnostic) return null;
            return (
              <div key={t.local_id}>
                {id ? (
                  <button className="sf-action-link" type="button" onClick={() => onSelect(id)}>
                    {id}
                  </button>
                ) : (
                  t.local_id
                )}{' '}
                <b data-state={t.outcome}>{attributed(t.outcome, t.stopped_by)}</b>
                {t.diagnostic && <span role="alert">{t.diagnostic}</span>}
              </div>
            );
          })}
          {action.diagnostic && <span role="alert">{action.diagnostic}</span>}
        </div>
      </details>
      <time title={formatTimestamp(action.invoked_at)}>{formatShortTime(action.invoked_at)}</time>
    </div>
  );
}
