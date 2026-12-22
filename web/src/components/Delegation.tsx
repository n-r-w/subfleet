import type { Action, WebSessionSummary } from '../api/types';
import type { SubagentSettlement } from '../state/taskHistory';
import {
  attributed,
  formatWaitTargets,
  waitLabels,
  waitPreviewSeparator,
  waitStatus,
} from '../utils/format';
import { DisclosureSummary } from './Disclosure';
import { type CallIconState, EntityIcon } from './EntityIcon';
import { OperationTiming } from './Timing';
import { WaitDetails, waitTimeoutText } from './WaitDetails';

// Combines a resolved role and task description for Workbench target links.
export function sessionLabel(session: WebSessionSummary | undefined, fallback: string) {
  return [session?.agent, session?.description].filter(Boolean).join(': ') || fallback;
}

// Labels for non-wait delegation and expandable diagnostics.
const messageLabel = 'Message';
const stoppedLabel = 'Stopped';
const detailsLabel = 'Technical details';
const resultDetailsLabel = 'Details';
const waitIconLabel = 'Wait';
const agentIconLabel = 'Agent';
const waitingGroupLabel = 'Waiting for';
const resultsGroupLabel = 'Results';
const inactiveGroupLabel = 'Inactive';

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
  const { pending, badge, callState, note } = actionStatus(action);
  const roles = delegationTargets(action, sessions).map(({ t, id, short }) => ({
    t,
    key: t.local_id,
    role: short,
    onSelect: id && onSelect ? () => onSelect(id) : undefined,
  }));
  // After an incremental return the remaining targets are no longer being waited on.
  return {
    detail: formatWaitTargets(roles.map(({ role }) => role)),
    callState,
    note,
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
  result,
  activeTurn,
  now,
  pending: timingPending,
}: {
  action: Action;
  onSelect?: (id: string) => void;
  sessions?: WebSessionSummary[];
  result?: SubagentSettlement;
  activeTurn?: boolean;
  now?: number;
  pending?: boolean;
}) {
  const wait = action.tool === 'subagent_wait';
  const start = action.tool === 'subagent_start';
  const target = action.target_id;
  const {
    pending,
    settled,
    inactive,
    outcome,
    results,
    callState: waitCallState,
    note: waitNote,
  } = actionStatus(action);
  const session = sessions?.find((s) => s.id === target);
  const targets = delegationTargets(action, sessions);
  const summary = target
    ? sessionLabel(session, waitLabels.subagent)
    : start
      ? waitLabels.subagent
      : messageLabel;
  const preview = formatWaitTargets(
    targets.map((item) => (targets.length === 1 ? item.label : item.short)),
  );
  const callFailed = !!action.diagnostic || action.targets.some((t) => !!t.diagnostic);
  const subagentRunning =
    !result && !!activeTurn && (session?.status === 'running' || session?.status === 'starting');
  const subagentCallState: CallIconState =
    callFailed || result?.outcome === 'failed'
      ? 'failed'
      : pending || subagentRunning
        ? 'pending'
        : 'succeeded';
  const subagentNote =
    !callFailed && !pending
      ? result?.outcome === 'stopped'
        ? {
            label: stoppedLabel,
            state: 'stopped',
            title: result.stopped_by ? attributed(result.outcome, result.stopped_by) : undefined,
          }
        : action.canceled
          ? { label: waitLabels.canceled, state: 'canceled' }
          : undefined
      : undefined;
  const iconCallState = wait ? waitCallState : subagentCallState;
  const trailingNote = wait ? waitNote : subagentNote;
  const header = (
    <>
      <EntityIcon
        kind={wait ? 'wait' : 'subagent'}
        callState={iconCallState}
        title={wait ? waitIconLabel : agentIconLabel}
      />
      {wait ? (
        <span className="sf-wait-heading" title={preview || waitIconLabel}>
          <span>{preview || waitIconLabel}</span>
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
      {trailingNote && (
        <b
          data-state={trailingNote.state}
          title={'title' in trailingNote ? trailingNote.title : undefined}
        >
          {trailingNote.label}
        </b>
      )}
      <OperationTiming
        timestamp={action.invoked_at}
        completedAt={wait ? action.returned_at : undefined}
        pending={timingPending ?? pending}
        now={now}
      />
    </>
  );
  const hasNonWaitBody = Boolean(
    action.diagnostic || action.targets.some((t) => t.diagnostic) || result?.text || result?.error,
  );
  if (!wait && !hasNonWaitBody) return <div className="sf-step sf-row">{header}</div>;

  const waitResultsSummary =
    outcome?.label === waitLabels.timedOut && inactive > 0
      ? `${waitPreviewSeparator}${inactive} inactive`
      : !pending && (settled > 0 || (outcome && outcome.label !== waitLabels.timedOut))
        ? `${waitPreviewSeparator}${results}`
        : '';

  const roleTotals = new Map<string, number>();
  for (const item of targets) roleTotals.set(item.short, (roleTotals.get(item.short) ?? 0) + 1);
  const roleSeen = new Map<string, number>();
  const chipTargets = targets.map((item) => {
    const n = (roleSeen.get(item.short) ?? 0) + 1;
    roleSeen.set(item.short, n);
    const chipLabel = (roleTotals.get(item.short) ?? 0) > 1 ? `${item.short} #${n}` : item.short;
    return { ...item, chipLabel };
  });
  const waitingTargets = chipTargets.filter(({ t }) => !t.outcome && !t.inactive);
  const settledTargets = chipTargets.filter(({ t }) => Boolean(t.outcome));
  const inactiveTargets = chipTargets.filter(({ t }) => Boolean(t.inactive));
  const renderWaitChip = ({ t, id, label, chipLabel }: (typeof chipTargets)[number]) => {
    const tip = label !== chipLabel ? label : undefined;
    const chipState: CallIconState =
      t.outcome === 'failed' ? 'failed' : !t.outcome && !t.inactive ? 'pending' : 'succeeded';
    const outcomeText =
      t.outcome && t.outcome !== 'completed' && t.outcome !== 'failed'
        ? attributed(t.outcome, t.stopped_by)
        : undefined;
    return (
      <div key={t.local_id} className="sf-wait-chip-entry">
        <span className="sf-wait-chip" data-state={t.inactive ? 'inactive' : t.outcome}>
          <EntityIcon
            kind="subagent"
            size={14}
            callState={t.inactive ? undefined : chipState}
            title={chipLabel}
          />
          {id && onSelect ? (
            <button
              className="sf-wait-chip-btn"
              type="button"
              title={tip}
              onClick={() => onSelect(id)}
            >
              {chipLabel}
            </button>
          ) : (
            <span title={tip}>{chipLabel}</span>
          )}
          {outcomeText && (
            <>
              <span aria-hidden="true">·</span>
              <b data-state={t.outcome}>{outcomeText}</b>
            </>
          )}
        </span>
        {t.diagnostic && (
          <details>
            <DisclosureSummary>{detailsLabel}</DisclosureSummary>
            {t.diagnostic}
          </details>
        )}
      </div>
    );
  };

  return (
    <details className={wait ? 'sf-step sf-wait-step' : 'sf-step'}>
      <DisclosureSummary className="sf-row">{header}</DisclosureSummary>
      <div>
        {wait && (
          <span className="sf-wait-caption">
            {waitLabels.timeout} {waitTimeoutText(action.timeout_seconds ?? 0)}
            {waitResultsSummary}
          </span>
        )}
        {wait ? (
          <div className="sf-wait-groups">
            {waitingTargets.length > 0 && (
              <div className="sf-wait-group">
                <div className="sf-wait-group-label">{waitingGroupLabel}</div>
                <div className="sf-wait-chips">{waitingTargets.map(renderWaitChip)}</div>
              </div>
            )}
            {settledTargets.length > 0 && (
              <div className="sf-wait-group">
                <div className="sf-wait-group-label">{resultsGroupLabel}</div>
                <div className="sf-wait-chips">{settledTargets.map(renderWaitChip)}</div>
              </div>
            )}
            {inactiveTargets.length > 0 && (
              <div className="sf-wait-group">
                <div className="sf-wait-group-label">{inactiveGroupLabel}</div>
                <div className="sf-wait-chips">{inactiveTargets.map(renderWaitChip)}</div>
              </div>
            )}
          </div>
        ) : (
          targets.map(({ t, id, label }) => {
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
          })
        )}
        {action.diagnostic && (
          <details>
            <DisclosureSummary>{detailsLabel}</DisclosureSummary>
            {action.diagnostic}
          </details>
        )}
        {result?.text && (
          <details>
            <DisclosureSummary>{resultDetailsLabel}</DisclosureSummary>
            <pre className="sf-plain-text">{result.text}</pre>
          </details>
        )}
        {result?.error && (
          <details className="sf-failure">
            <DisclosureSummary>{detailsLabel}</DisclosureSummary>
            <pre className="sf-plain-text">{result.error}</pre>
          </details>
        )}
      </div>
    </details>
  );
}
