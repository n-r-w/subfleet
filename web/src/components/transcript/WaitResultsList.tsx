import { Tag } from 'antd';
import { stoppedLabel } from '../../utils/format';
import { BoundedPayloadBlock } from '../ui/BoundedPayloadBlock';
import { EntityIcon, settledCallState } from '../ui/EntityIcon';

// A role can be opened when the Monitor resolved it to a session.
export type WaitTarget = {
  /** Target identity within the wait. */
  key: string;
  /** Role shown to the operator. */
  role: string;
  /** Full target description for the tooltip. */
  title?: string;
  /** Opens the target session when available. */
  onSelect?: () => void;
};

// A settled target can have an empty response or no response at all.
export type WaitResult = WaitTarget & {
  /** Outcome returned by this wait. */
  outcome: string;
  /** Original response, including empty text. */
  response?: string;
  /** Original diagnostic text, if the verified target supplied one. */
  diagnostic?: string;
};

// Labels for response previews and optional diagnostics.
const resultsLabel = 'Wait results';
const emptyResponse = '(empty response)';
// Labels the target without exposing its local or internal ID.
export function WaitRole({ target, tone }: { target: WaitTarget; tone?: 'result' | 'inactive' }) {
  return (
    <Tag
      title={target.title}
      color={tone === 'result' ? 'purple' : undefined}
      data-state={tone === 'inactive' ? tone : undefined}
    >
      {target.onSelect ? (
        <button
          type="button"
          className="sf-action-link sf-wait-role-link"
          onClick={target.onSelect}
        >
          {target.role}
        </button>
      ) : (
        target.role
      )}
    </Tag>
  );
}

// Keeps controls beside the historical response they act on.
function WaitResultCard({ result }: { result: WaitResult }) {
  const { outcome, response } = result;
  return (
    <div className="sf-wait-result">
      <div className="sf-block-head">
        <div className="sf-wait-roles">
          <EntityIcon
            kind="subagent"
            size={14}
            callState={settledCallState(outcome)}
            title={result.role}
          />
          <WaitRole target={result} tone="result" />
          {outcome === 'stopped' ? (
            <span data-state={outcome}>{stoppedLabel}</span>
          ) : outcome !== 'completed' && outcome !== 'failed' ? (
            <Tag color="warning">{outcome}</Tag>
          ) : null}
        </div>
      </div>
      {result.diagnostic && <BoundedPayloadBlock label="Error" text={result.diagnostic} error />}
      {response === '' ? (
        <em className="sf-wait-empty-response">{emptyResponse}</em>
      ) : response !== undefined ? (
        <BoundedPayloadBlock label="Response" text={response} />
      ) : null}
    </div>
  );
}

// Renders the shared framed result section in Monitor and native wait details.
export function WaitResultsList({ results }: { results: WaitResult[] }) {
  if (!results.length) return null;
  return (
    <div className="sf-section">
      <div className="sf-section-label">{resultsLabel}</div>
      {results.map((result) => (
        <WaitResultCard key={result.key} result={result} />
      ))}
    </div>
  );
}
