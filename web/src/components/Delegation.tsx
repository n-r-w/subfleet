import type { Action, WebSessionSummary } from '../api/types';
import { attributed, formatElapsed, formatShortTime, formatTimestamp } from '../utils/format';
import { DisclosureSummary } from './Disclosure';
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
  const header = (
    <>
      {!wait && !result && (
        <strong className="sf-pill" data-state="active">
          {start ? 'Started' : 'Sent'}
        </strong>
      )}
      <EntityIcon kind={wait ? 'wait' : 'subagent'} title={wait ? 'Wait' : 'Agent'} />
      {target && !wait ? (
        <button
          className="sf-action-link"
          type="button"
          onClick={(event) => {
            event.stopPropagation();
            event.preventDefault();
            onSelect(target);
          }}
        >
          {summary}
        </button>
      ) : (
        <span>{summary}</span>
      )}
      {result && (
        <b data-state={action.diagnostic ? 'failed' : action.timed_out ? 'Waiting' : undefined}>
          {result}
        </b>
      )}
      <time title={formatTimestamp(action.invoked_at)}>{formatShortTime(action.invoked_at)}</time>
    </>
  );
  if (!wait && !action.diagnostic && !action.targets.some((t) => t.diagnostic))
    return <div className="sf-step sf-row">{header}</div>;
  return (
    <details className="sf-step">
      <DisclosureSummary className="sf-row">{header}</DisclosureSummary>
      <div>
        {wait && (
          <span>
            {action.any ? 'Any' : 'All'} · {formatElapsed((action.timeout_seconds ?? 0) * 1000)}
            {(action.timed_out || action.diagnostic) && ` · ${results}`}
          </span>
        )}

        {targets.map(({ t, id, label }) => {
          if (id === target && target && !t.outcome && !t.diagnostic) return null;
          return (
            <div key={t.local_id}>
              {id ? (
                <button className="sf-action-link" type="button" onClick={() => onSelect(id)}>
                  {label}
                </button>
              ) : (
                <span>{label}</span>
              )}{' '}
              <b data-state={t.outcome}>{attributed(t.outcome, t.stopped_by)}</b>
              {t.diagnostic && (
                <details>
                  <DisclosureSummary>Technical details</DisclosureSummary>
                  {t.diagnostic}
                </details>
              )}
            </div>
          );
        })}
        {action.diagnostic && (
          <details>
            <DisclosureSummary>Technical details</DisclosureSummary>
            {action.diagnostic}
          </details>
        )}
      </div>
    </details>
  );
}
