import { useId, useLayoutEffect, useState } from 'react';
import type { Action, Activity, WebSessionSummary } from '../../api/types';
import { formatWaitTargets, stoppedLabel, waitLabels, waitStatus } from '../../utils/format';
import { BoundedPayloadBlock } from '../ui/BoundedPayloadBlock';
import { Chevron, DisclosureSummary } from '../ui/Disclosure';
import { type CallIconState, EntityIcon, settledCallState } from '../ui/EntityIcon';
import { OperationTiming } from '../ui/Timing';
import { WaitDetails, WaitHeading } from './WaitDetails';

// Adapts the verified journal payload to the same presentation used for typed native waits.
export function verifiedWait(
  action: Action,
  sessions?: WebSessionSummary[],
  onSelect?: (id: string) => void,
) {
  const pending = action.returned === undefined;
  const { badge, callState, note } = waitStatus({
    pending,
    total: action.targets.length,
    settled: action.targets.filter((t) => t.outcome).length,
    inactive: action.targets.filter((t) => t.inactive).length,
    error: !!action.diagnostic,
    canceled: action.canceled,
    timedOut: action.timed_out,
  });
  const roles = action.targets.map((t) => {
    const found = sessions?.find((s) =>
      t.session_id
        ? s.id === t.session_id
        : s.orchestrator_id === (action.caller_session_id ?? action.owner) &&
          s.local_id === t.local_id,
    );
    const id = t.session_id ?? found?.id;
    return {
      t,
      key: t.local_id,
      role: found?.agent ?? waitLabels.subagent,
      title: found?.description,
      onSelect: id && onSelect ? () => onSelect(id) : undefined,
    };
  });
  return {
    detail: formatWaitTargets(roles.map(({ role }) => role)),
    title: roles.map(({ role, title }) => [role, title].filter(Boolean).join(' · ')).join(', '),
    callState,
    note,
    body: (
      <WaitDetails
        timeoutSeconds={action.timeout_seconds}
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
                  ...(t.response !== undefined && { response: t.response }),
                  diagnostic: t.diagnostic,
                },
              ]
            : [],
        )}
        inactive={roles.filter(({ t }) => t.inactive)}
        diagnostics={roles
          .filter(({ t }) => !t.outcome && t.diagnostic)
          .map(({ t, ...role }) => ({ ...role, text: t.diagnostic ?? '' }))}
      />
    ),
  };
}

// Displays the action independently of any later child settlement.
export function Delegation({
  action,
  onSelect,
  sessions,
  live,
}: {
  action: Action;
  onSelect?: (id: string) => void;
  sessions?: WebSessionSummary[];
  /** Whether the containing panel is visible. */
  live?: boolean;
}) {
  const [expanded, setExpanded] = useState(false);
  const pending = action.returned === undefined;
  const timing = (
    <OperationTiming
      timestamp={action.invoked_at}
      completedAt={action.returned_at}
      pending={pending}
      live={live}
    />
  );
  let verb: string;
  switch (action.tool) {
    case 'subagent_wait': {
      const wait = verifiedWait(action, sessions, onSelect);
      return (
        <details
          className="sf-step sf-wait-step"
          open={expanded}
          onToggle={(event) => setExpanded(event.currentTarget.open)}
        >
          <DisclosureSummary className="sf-row sf-stream-summary">
            <WaitHeading {...wait} />
            {timing}
          </DisclosureSummary>
          {expanded && wait.body}
        </details>
      );
    }
    case 'subagent_start':
      verb = 'Start';
      break;
    case 'subagent_send':
      verb = 'Send';
      break;
    case 'subagent_stop':
      verb = 'Stop';
      break;
  }
  const session = sessions?.find(({ id }) => id === action.target_id);
  const id = action.target_id;
  const errors = [
    ...new Set(
      [action.diagnostic, ...action.targets.map((target) => target.diagnostic)].filter(
        (value): value is string => !!value,
      ),
    ),
  ];
  return (
    <TargetEvent
      verb={verb}
      role={session?.agent ?? waitLabels.subagent}
      description={session?.description}
      onSelect={id && onSelect ? () => onSelect(id) : undefined}
      state={pending ? 'pending' : errors.length ? 'failed' : 'succeeded'}
      note={action.canceled ? { label: waitLabels.canceled, state: 'canceled' } : undefined}
      timing={timing}
      body={
        errors.length
          ? errors.map((text) => <BoundedPayloadBlock key={text} label="Error" text={text} error />)
          : undefined
      }
    />
  );
}

// Renders the direct child's recorded outcome with its own chronology and original details.
export function ChildSettlement({
  settlement,
  timestamp,
  onSelect,
  openOnLanding,
}: {
  /** Original direct-child outcome. */
  settlement: NonNullable<Activity['child_settlement']>;
  /** Settlement time on the parent timeline. */
  timestamp: string;
  /** Opens the child session. */
  onSelect?: (id: string) => void;
  /** Opens the body for this navigation token. */
  openOnLanding?: number;
}) {
  const { session_id, agent, description, outcome, response, error } = settlement;
  return (
    <TargetEvent
      verb="Finished"
      role={agent}
      description={description}
      onSelect={onSelect ? () => onSelect(session_id) : undefined}
      state={settledCallState(outcome)}
      note={outcome === 'stopped' ? { label: stoppedLabel, state: outcome } : undefined}
      timing={<OperationTiming timestamp={timestamp} />}
      openOnLanding={openOnLanding}
      body={
        response || error ? (
          <>
            {response && <BoundedPayloadBlock label="Response" text={response} />}
            {error && <BoundedPayloadBlock label="Error" text={error} error />}
          </>
        ) : undefined
      }
    />
  );
}

// The target button is a sibling of the disclosure button, never nested in it.
function TargetEvent({
  verb,
  role,
  description,
  onSelect,
  state,
  note,
  timing,
  body,
  openOnLanding,
}: {
  verb: string;
  role: string;
  description?: string;
  onSelect?: () => void;
  state: CallIconState;
  note?: { label: string; state: string };
  timing: React.ReactNode;
  body?: React.ReactNode;
  /** A new landing expands the row without disabling manual disclosure. */
  openOnLanding?: number;
}) {
  const label = [role, description].filter(Boolean).join(' · ');
  const targetContent = (
    <>
      <span className="sf-target-role">{role}</span>
      {description && (
        <>
          {' '}
          <span className="sf-target-description">· {description}</span>
        </>
      )}
    </>
  );
  const [expanded, setExpanded] = useState(openOnLanding !== undefined);
  useLayoutEffect(() => {
    if (openOnLanding !== undefined) setExpanded(true);
  }, [openOnLanding]);
  const bodyId = useId();
  return (
    <div className="sf-step sf-target-event">
      <div className="sf-row sf-target-heading">
        <EntityIcon kind="subagent" callState={state} title="Agent" />
        <span className="sf-event-verb">{verb} ·</span>
        {onSelect ? (
          <button
            className="sf-action-link sf-target-link sf-priority-primary"
            title={label}
            type="button"
            onClick={onSelect}
          >
            {targetContent}
          </button>
        ) : (
          <span className="sf-priority-primary" title={label}>
            {targetContent}
          </span>
        )}
        {body && (
          <button
            className="sf-inline-disclosure"
            type="button"
            aria-label={`${verb} details`}
            aria-expanded={expanded}
            aria-controls={bodyId}
            onClick={() => setExpanded(!expanded)}
          >
            <Chevron />
          </button>
        )}
        {note && (
          <b className="sf-event-note" data-state={note.state}>
            {note.label}
          </b>
        )}
        {timing}
      </div>
      {body && (
        <div id={bodyId} className="sf-target-body" hidden={!expanded}>
          {expanded && body}
        </div>
      )}
    </div>
  );
}
