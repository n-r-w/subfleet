import type { Action, WebSessionSummary } from '../api/types';
import { attributed, formatShortTime, formatTimestamp } from '../utils/format';
import { EntityIcon } from './EntityIcon';

export function sessionLabel(session: WebSessionSummary | undefined, fallback: string) {
  return [session?.agent, session?.description].filter(Boolean).join(': ') || fallback;
}

export function Delegation({
  action,
  onSelect,
  sessions,
}: {
  action: Action;
  onSelect: (id: string) => void;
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
  const session = sessions?.find((s) => s.id === target);
  const targets = action.targets.map((t) => {
    const found = sessions?.find((s) =>
      t.session_id
        ? s.id === t.session_id
        : s.orchestrator_id === action.owner && s.local_id === t.local_id,
    );
    const label = sessionLabel(found, 'Subagent');
    return { t, id: t.session_id || found?.id, label, short: found?.agent || label };
  });
  const summary = wait
    ? `${action.returned === undefined ? 'Waiting' : 'Waited'} for ${targets.map((item) => (targets.length === 1 ? item.label : item.short)).join(', ')}`
    : target
      ? sessionLabel(session, 'Subagent')
      : start
        ? 'Subagent'
        : 'Message';
  return (
    <details className="sf-step">
      <summary className="sf-row">
        {!wait && (
          <strong className="sf-pill" data-state="running">
            {start ? 'Started' : 'Sent'}
          </strong>
        )}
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
        {targets.map(({ t, id, label }) => {
          if (id === target && target && !t.outcome && !t.diagnostic) return null;
          return (
            <div key={t.local_id}>
              {id ? (
                <button
                  className="sf-action-link"
                  type="button"
                  title={id || t.local_id}
                  onClick={() => onSelect(id)}
                >
                  {label}
                </button>
              ) : (
                <span title={t.local_id}>{label}</span>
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
