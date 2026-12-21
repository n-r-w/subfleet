import { Tag } from 'antd';
import { useId, useState } from 'react';
import { CopyButton } from './CopyButton';
import { DisclosureSummary } from './Disclosure';

// A role can be opened when the Monitor resolved it to a session.
export type WaitTarget = {
  /** Target identity within the wait. */
  key: string;
  /** Role shown to the operator. */
  role: string;
  /** Opens the target session when available. */
  onSelect?: () => void;
};

// A settled target can have an empty response or no response at all.
export type WaitResult = WaitTarget & {
  /** Outcome returned by this wait. */
  outcome: string;
  /** Actor credited with stopping the turn. */
  stoppedBy?: string;
  /** Original response, including empty text. */
  response?: string;
  /** Original diagnostic text, if the verified target supplied one. */
  diagnostic?: string;
};

// Wait result labels and the line threshold for adding a height control.
const resultsLabel = 'Wait results';
const emptyResponse = '(empty response)';
const showLess = 'Show less';
const technicalDetails = 'Technical details';
const previewLineLimit = 10;

// Labels the target without exposing its local or internal ID.
export function WaitRole({ target, tone }: { target: WaitTarget; tone?: 'result' | 'inactive' }) {
  return (
    <Tag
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
  const { outcome, stoppedBy, response } = result;
  const [expanded, setExpanded] = useState(false);
  const scrollId = useId();
  const lines = response?.split('\n').length ?? 0;
  const tall = lines > previewLineLimit;
  const color = outcome === 'completed' ? 'success' : outcome === 'stopped' ? 'warning' : 'error';
  return (
    <div className="sf-block sf-wait-result" data-tall={tall} data-expanded={expanded}>
      <div className="sf-block-head">
        <div className="sf-wait-roles">
          <WaitRole target={result} tone="result" />
          <Tag color={color}>{stoppedBy ? `${outcome} by ${stoppedBy}` : outcome}</Tag>
          {result.diagnostic && (
            <details className="sf-wait-target-diagnostic">
              <DisclosureSummary>{technicalDetails}</DisclosureSummary>
              <div>{result.diagnostic}</div>
            </details>
          )}
        </div>
        {response !== undefined && <CopyButton text={response} showLabel />}
      </div>
      {response !== undefined && (
        <div className="sf-block-scroll" id={scrollId}>
          <pre>{response || emptyResponse}</pre>
          {tall && !expanded && <div className="sf-block-fade" />}
        </div>
      )}
      {tall && (
        <button
          type="button"
          className="sf-block-toggle"
          aria-expanded={expanded}
          aria-controls={scrollId}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded ? showLess : `Show all (${lines} lines)`}
        </button>
      )}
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
