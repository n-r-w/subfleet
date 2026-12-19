import type { Action, WebSessionSummary } from '../api/types';
import { attributed, formatShortTime, formatTimestamp } from '../utils/format';
import { EntityIcon } from './EntityIcon';

export function sessionLabel(session: WebSessionSummary | undefined, id: string) {
  return session ? [session.agent, session.description].filter(Boolean).join(': ') : id;
}

export function Delegation({
  action,
  onSelect,
  session,
  sessions,
}: {
  action: Action;
  onSelect: (id: string) => void;
  session?: WebSessionSummary;
  sessions?: WebSessionSummary[];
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
  const rawTargets = action.targets.map((t) => t.session_id ?? t.local_id).join(', ');
  const waitLabel = (t: Action['targets'][number]) => {
    const id = t.session_id ?? t.local_id;
    const found = sessions?.find((s) => s.id === t.session_id || s.local_id === t.local_id);
    if (!found) return id;
    return action.targets.length === 1 ? sessionLabel(found, id) : found.agent || id;
  };
  const targets = action.targets.map(waitLabel).join(', ');
  const summary = wait
    ? `${action.returned === undefined ? 'Waiting' : 'Waited'} for ${targets}`
    : target
      ? `${start ? 'Started' : 'Sent message to'} ${sessionLabel(session, target)}`
      : start
        ? 'Start subagent'
        : 'Sent message';
  return (
    <details className="sf-step">
      <summary className="sf-row">
        <EntityIcon kind={wait ? 'wait' : 'subagent'} title={wait ? 'Wait' : 'Agent'} />
        {target && !wait ? (
          <button
            className="sf-action-link"
            type="button"
            title={target}
            onClick={(event) => {
              event.stopPropagation();
              event.preventDefault();
              onSelect(target);
            }}
          >
            {summary}
          </button>
        ) : (
          <span title={wait ? rawTargets : undefined}>{summary}</span>
        )}
        {result && (
          <b data-state={action.diagnostic ? 'failed' : action.timed_out ? 'Waiting' : undefined}>
            {result}
          </b>
        )}
        <time title={formatTimestamp(action.invoked_at)}>{formatShortTime(action.invoked_at)}</time>
      </summary>
      <div>
        {!wait && target && <span>{target} · </span>}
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
  );
}
