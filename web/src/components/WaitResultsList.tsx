import { Tag } from 'antd';
import { useId, useLayoutEffect, useRef, useState } from 'react';
import { attributed } from '../utils/format';
import { CopyButton } from './CopyButton';
import { DisclosureSummary } from './Disclosure';
import { EntityIcon } from './EntityIcon';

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

// Labels for response previews and optional diagnostics.
const resultsLabel = 'Wait results';
const emptyResponse = '(empty response)';
const showAll = 'Show all';
const showAllLines = (lines: number) => `Show all (${lines} lines)`;
const showLess = 'Show less';
const technicalDetails = 'Technical details';

// Source line threshold used only when layout metrics are unavailable.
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
  const [overflowing, setOverflowing] = useState(false);
  const scrollId = useId();
  const previewRef = useRef<HTMLDivElement>(null);
  const textRef = useRef<HTMLPreElement>(null);
  const lines = response?.split('\n').length ?? 0;
  const color = outcome === 'completed' ? 'success' : outcome === 'stopped' ? 'warning' : 'error';

  useLayoutEffect(() => {
    const preview = previewRef.current;
    const text = textRef.current;
    if (!response || !preview || !text || expanded) return;
    const measure = () => {
      const { scrollHeight, clientHeight } = preview;
      setOverflowing(
        scrollHeight === 0 && clientHeight === 0
          ? lines > previewLineLimit
          : scrollHeight > clientHeight + 1,
      );
    };
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    // The text can reflow even when the preview stays pinned to its height cap.
    const observer = new ResizeObserver(measure);
    observer.observe(preview);
    observer.observe(text);
    return () => observer.disconnect();
  }, [response, expanded, lines]);

  return (
    <div className="sf-block sf-wait-result" data-expanded={expanded}>
      <div className="sf-block-head">
        <div className="sf-wait-roles">
          <EntityIcon
            kind="subagent"
            size={14}
            callState={outcome === 'failed' ? 'failed' : 'succeeded'}
            title={result.role}
          />
          <WaitRole target={result} tone="result" />
          {outcome !== 'completed' && outcome !== 'failed' && (
            <Tag color={color}>{attributed(outcome, stoppedBy)}</Tag>
          )}
          {result.diagnostic && (
            <details className="sf-wait-target-diagnostic">
              <DisclosureSummary>{technicalDetails}</DisclosureSummary>
              <div>{result.diagnostic}</div>
            </details>
          )}
        </div>
        {response && <CopyButton text={response} showLabel />}
      </div>
      {response === '' ? (
        <em className="sf-wait-empty-response">{emptyResponse}</em>
      ) : response !== undefined ? (
        <div className="sf-block-scroll" id={scrollId} ref={previewRef}>
          <pre ref={textRef}>{response}</pre>
          {overflowing && !expanded && <div className="sf-block-fade" />}
        </div>
      ) : null}
      {response && (overflowing || expanded) && (
        <button
          type="button"
          className="sf-block-toggle"
          aria-expanded={expanded}
          aria-controls={scrollId}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded ? showLess : lines > 1 ? showAllLines(lines) : showAll}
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
