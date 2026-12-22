import { Tag } from 'antd';
import { waitLabels } from '../utils/format';
import { formatDuration } from '../utils/time';
import { type WaitResult, WaitResultsList, WaitRole, type WaitTarget } from './WaitResultsList';

// Section labels and the operator-facing explanation of inactivity.
const waitingLabel = 'Waiting targets';
const inactiveLabel = 'Inactive sessions';
const inactiveCaption = 'No running task or unread result.';
const unspecifiedTimeout = '—';

// Native tool arguments can omit the configured timeout; do not imply that it was zero.
export function waitTimeoutText(timeoutSeconds?: number) {
  return timeoutSeconds === undefined ? unspecifiedTimeout : formatDuration(timeoutSeconds * 1000);
}

// Renders the scalar and grouped details shared by verified and native Monitor waits.
export function WaitDetails({
  timeoutSeconds,
  timedOut,
  diagnostic,
  waiting,
  results,
  inactive,
}: {
  timeoutSeconds?: number;
  timedOut?: boolean;
  diagnostic?: { label: string; text?: string };
  waiting: WaitTarget[];
  results: WaitResult[];
  inactive: WaitTarget[];
}) {
  return (
    <div className="sf-structured-body">
      <dl className="sf-wait-scalars">
        <dt>{waitLabels.timeout}</dt>
        <dd>
          {waitTimeoutText(timeoutSeconds)}
          {timedOut && <Tag color="warning">{waitLabels.timedOut}</Tag>}
        </dd>
      </dl>
      {diagnostic && (
        <div className="sf-section">
          <div className="sf-section-label">{diagnostic.label}</div>
          {diagnostic.text && <pre className="sf-code-block sf-code-error">{diagnostic.text}</pre>}
        </div>
      )}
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
