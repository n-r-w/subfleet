import { Button } from 'antd';
import type { Action } from '../api/types';
import { attributed, formatShortTime, formatTimestamp } from '../utils/format';

export function Delegation({
  action,
  onSelect,
}: {
  action: Action;
  onSelect: (id: string) => void;
}) {
  const wait = action.tool === 'subagent_wait';
  const returned = action.returned !== undefined;
  const count = action.targets.filter((target) => target.outcome).length;
  const status = action.diagnostic
    ? 'Error'
    : action.timed_out
      ? 'Timed out'
      : returned
        ? 'Returned'
        : action.effect
          ? 'Confirmed'
          : 'Awaiting result';
  const label = wait ? 'Wait' : action.tool === 'subagent_start' ? 'Start' : 'Follow-up';
  const target = action.target_id;
  return (
    <div className="sf-row sf-action">
      <strong>
        {label}
        {action.caller_prompt ? ` · #${action.caller_prompt}` : ''}
      </strong>
      <b data-state={action.diagnostic ? 'failed' : undefined}>{status}</b>
      {wait && (
        <span>
          {action.any ? 'Any' : 'All'} · {count} of {action.targets.length} results ·{' '}
          {action.timeout_seconds}s
        </span>
      )}
      {target && (
        <Button size="small" onClick={() => onSelect(target)}>
          {target}
          {action.target_prompt ? ` · #${action.target_prompt}` : ''}
        </Button>
      )}
      {action.targets.map((t) => {
        if (target && t.session_id === target && !t.diagnostic && !t.outcome) return null;
        const id = t.session_id;
        return (
          <span key={t.local_id}>
            {id ? (
              <Button size="small" onClick={() => onSelect(id)}>
                {id}
              </Button>
            ) : (
              t.local_id
            )}{' '}
            <b data-state={t.outcome}>{attributed(t.outcome, t.stopped_by)}</b>
            {t.diagnostic && <span role="alert">{t.diagnostic}</span>}
          </span>
        );
      })}
      {action.diagnostic && <span role="alert">{action.diagnostic}</span>}
      <time title={formatTimestamp(action.invoked_at)}>{formatShortTime(action.invoked_at)}</time>
    </div>
  );
}
