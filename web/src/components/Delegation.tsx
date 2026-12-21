import type { Action, WebSessionSummary } from '../api/types';
import {
  attributed,
  formatElapsed,
  formatShortTime,
  formatTimestamp,
  waitLabels,
  waitPreviewSeparator,
  waitStatus,
  waitTitle,
} from '../utils/format';
import { DisclosureSummary } from './Disclosure';
import { EntityIcon } from './EntityIcon';
import { WaitDetails } from './WaitDetails';

// Combines a resolved role and task description for Workbench target links.
export function sessionLabel(session: WebSessionSummary | undefined, fallback: string) {
  return [session?.agent, session?.description].filter(Boolean).join(': ') || fallback;
}

// Labels for non-wait delegation and expandable diagnostics.
const messageLabel = 'Message';
const startedLabel = 'Started';
const sentLabel = 'Sent';
const detailsLabel = 'Technical details';
const waitIconLabel = 'Wait';
const agentIconLabel = 'Agent';

// Summarizes the lifecycle and target counts shared by both delegation views.
function actionStatus(action: Action) {
  const pending = action.returned === undefined;
  const settled = action.targets.filter((t) => t.outcome).length;
  const inactive = action.targets.filter((t) => t.inactive).length;
  return {
    pending,
    settled,
    inactive,
    ...waitStatus({
      total: action.targets.length,
      settled,
      inactive,
      pending,
      error: !!action.diagnostic,
      canceled: action.canceled,
      timedOut: action.timed_out,
    }),
  };
}

// Resolves caller-local targets for display and navigation on both surfaces.
function delegationTargets(action: Action, sessions?: WebSessionSummary[]) {
  return action.targets.map((t) => {
    const found = sessions?.find((s) =>
      t.session_id
        ? s.id === t.session_id
        : s.orchestrator_id === action.owner && s.local_id === t.local_id,
    );
    const label = sessionLabel(found, waitLabels.subagent);
    return { t, id: t.session_id || found?.id, label, short: found?.agent || label };
  });
}

// Supplies the verified wait content to the Monitor's shared transcript panel.
export function verifiedWait(
  action: Action,
  sessions?: WebSessionSummary[],
  onSelect?: (id: string) => void,
) {
  const { pending, badge } = actionStatus(action);
  const roles = delegationTargets(action, sessions).map(({ t, id, short }) => ({
    t,
    key: t.local_id,
    role: short,
    onSelect: id && onSelect ? () => onSelect(id) : undefined,
  }));
  // After an incremental return the remaining targets are no longer being waited on.
  return {
    title: waitTitle(pending),
    detail: roles.map(({ role }) => role).join(', '),
    badge,
    body: (
      <WaitDetails
        timeoutSeconds={action.timeout_seconds}
        timedOut={action.timed_out}
        diagnostic={
          action.diagnostic || action.canceled
            ? { label: badge.label, text: action.diagnostic }
            : undefined
        }
        waiting={
          pending || action.timed_out ? roles.filter(({ t }) => !t.outcome && !t.inactive) : []
        }
        results={roles.flatMap(({ t, ...role }) =>
          t.outcome
            ? [
                {
                  ...role,
                  outcome: t.outcome,
                  stoppedBy: t.stopped_by,
                  response: t.response,
                  diagnostic: t.diagnostic,
                },
              ]
            : [],
        )}
        inactive={roles.filter(({ t }) => t.inactive)}
      />
    ),
  };
}

// Displays compact delegation history without embedding response bodies.
export function Delegation({
  action,
  onSelect,
  sessions,
}: {
  action: Action;
  onSelect?: (id: string) => void;
  sessions?: WebSessionSummary[];
}) {
  const wait = action.tool === 'subagent_wait';
  const start = action.tool === 'subagent_start';
  const target = action.target_id;
  const { pending, settled, inactive, badge, outcome, results } = actionStatus(action);
  const status = wait ? badge : (outcome ?? (pending && !action.effect ? badge : undefined));
  const session = sessions?.find((s) => s.id === target);
  const targets = delegationTargets(action, sessions);
  const summary = target
    ? sessionLabel(session, waitLabels.subagent)
    : start
      ? waitLabels.subagent
      : messageLabel;
  const preview = targets
    .map((item) => (targets.length === 1 ? item.label : item.short))
    .join(', ');
  const header = (
    <>
      {!wait && !status && (
        <strong className="sf-pill" data-state="active">
          {start ? startedLabel : sentLabel}
        </strong>
      )}
      <EntityIcon kind={wait ? 'wait' : 'subagent'} title={wait ? waitIconLabel : agentIconLabel} />
      {wait ? (
        <span className="sf-wait-heading">
          <span>{waitTitle(pending)}</span>
          {preview && (
            <span className="sf-step-preview" title={preview}>
              {waitPreviewSeparator}
              {preview}
            </span>
          )}
        </span>
      ) : target && onSelect ? (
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
      {status && <b data-state={status.state}>{status.label}</b>}
      <time title={formatTimestamp(action.invoked_at)}>{formatShortTime(action.invoked_at)}</time>
    </>
  );
  if (!wait && !action.diagnostic && !action.targets.some((t) => t.diagnostic))
    return <div className="sf-step sf-row">{header}</div>;

  return (
    <details className={wait ? 'sf-step sf-wait-step' : 'sf-step'}>
      <DisclosureSummary className="sf-row">{header}</DisclosureSummary>
      <div>
        {wait && (
          <span className="sf-wait-caption">
            {waitLabels.timeout} {formatElapsed((action.timeout_seconds ?? 0) * 1000)}
            {outcome?.label === waitLabels.timedOut && inactive > 0
              ? `${waitPreviewSeparator}${inactive} inactive`
              : outcome &&
                (settled > 0 || outcome.label !== waitLabels.timedOut) &&
                `${waitPreviewSeparator}${results}`}
          </span>
        )}
        {targets.map(({ t, id, label }) => {
          if (id === target && target && !t.outcome && !t.diagnostic) return null;
          return (
            <div key={t.local_id}>
              {id && onSelect ? (
                <button className="sf-action-link" type="button" onClick={() => onSelect(id)}>
                  {label}
                </button>
              ) : (
                <span>{label}</span>
              )}{' '}
              {t.inactive ? (
                <b data-state="inactive">{waitLabels.inactive}</b>
              ) : (
                t.outcome && <b data-state={t.outcome}>{attributed(t.outcome, t.stopped_by)}</b>
              )}
              {t.diagnostic && (
                <details>
                  <DisclosureSummary>{detailsLabel}</DisclosureSummary>
                  {t.diagnostic}
                </details>
              )}
            </div>
          );
        })}
        {action.diagnostic && (
          <details>
            <DisclosureSummary>{detailsLabel}</DisclosureSummary>
            {action.diagnostic}
          </details>
        )}
      </div>
    </details>
  );
}
