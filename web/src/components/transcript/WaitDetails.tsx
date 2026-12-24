import { waitLabels } from '../../utils/format';
import { formatDuration } from '../../utils/time';
import { BoundedPayloadBlock } from '../ui/BoundedPayloadBlock';
import { type CallIconState, EntityIcon } from '../ui/EntityIcon';
import { type WaitResult, WaitResultsList, WaitRole, type WaitTarget } from './WaitResultsList';

// Section labels and the operator-facing explanation of inactivity.
const waitingLabel = 'Waiting targets';
const inactiveLabel = 'Inactive sessions';
const inactiveCaption = 'No running task or unread result.';
const unspecifiedTimeout = '—';

// Native tool arguments can omit the configured timeout; do not imply that it was zero.
function waitTimeoutText(timeoutSeconds?: number) {
  return timeoutSeconds === undefined ? unspecifiedTimeout : formatDuration(timeoutSeconds * 1000);
}

// Renders the same compact role summary and discrete outcome across both timelines.
export function WaitHeading({
  detail,
  title,
  callState,
  note,
}: {
  detail: string;
  title?: string;
  callState: CallIconState;
  note?: { label: string; state: string };
}) {
  const label = detail ? `Wait · ${detail}` : 'Wait';
  return (
    <>
      <EntityIcon kind="wait" callState={callState} title="Wait" />
      <span className="sf-wait-heading sf-priority-primary" title={title || label}>
        <span>{label}</span>
      </span>
      {note && (
        <b className="sf-event-note" data-state={note.state}>
          {note.label}
        </b>
      )}
    </>
  );
}

// Renders the scalar and grouped details shared by verified and native Monitor waits.
export function WaitDetails({
  timeoutSeconds,
  diagnostics = [],
  diagnostic,
  rawResult,
  waiting,
  results,
  inactive,
}: {
  timeoutSeconds?: number;
  /** Diagnostics from targets without a settled result. */
  diagnostics?: (WaitTarget & { text: string })[];
  diagnostic?: { label: string; text?: string };
  /** Original display output when no structured wait result could be decoded. */
  rawResult?: string;
  waiting: WaitTarget[];
  results: WaitResult[];
  inactive: WaitTarget[];
}) {
  return (
    <div className="sf-structured-body">
      <dl className="sf-wait-scalars">
        <dt>{waitLabels.timeout}</dt>
        <dd>{waitTimeoutText(timeoutSeconds)}</dd>
      </dl>
      {diagnostic?.text && (
        <BoundedPayloadBlock label={diagnostic.label} text={diagnostic.text} error />
      )}
      {diagnostics.map((target) => (
        <div key={target.key}>
          <WaitRole target={target} />
          <BoundedPayloadBlock label="Error" text={target.text} error />
        </div>
      ))}
      {waiting.length > 0 && (
        <div className="sf-section">
          <div className="sf-section-label">{waitingLabel}</div>
          <div className="sf-wait-roles">
            {waiting.map((target) => (
              <WaitRole key={target.key} target={target} />
            ))}
          </div>
        </div>
      )}
      <WaitResultsList results={results} />
      {rawResult && <BoundedPayloadBlock label="Result" text={rawResult} />}
      {inactive.length > 0 && (
        <div className="sf-section">
          <div className="sf-section-label">{inactiveLabel}</div>
          <div className="sf-wait-roles">
            {inactive.map((target) => (
              <WaitRole key={target.key} target={target} tone="inactive" />
            ))}
          </div>
          <div className="sf-wait-caption">{inactiveCaption}</div>
        </div>
      )}
    </div>
  );
}
