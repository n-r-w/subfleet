import { useState } from 'react';
import { singleLine } from '../../utils/format';
import { BoundedPayloadBlock } from '../ui/BoundedPayloadBlock';
import { DisclosureSummary } from '../ui/Disclosure';
import { EntityIcon } from '../ui/EntityIcon';
import { OperationTiming } from '../ui/Timing';

// Diagnostics in each stream preserve the full message behind a compact system row.
export function DiagnosticRow({
  text,
  error,
  fallback,
  timestamp,
  failed,
}: {
  text?: string;
  error?: string;
  fallback?: string;
  timestamp?: string;
  failed?: boolean;
}) {
  const [expanded, setExpanded] = useState(false);
  const summary = singleLine(text || error || fallback);
  const heading = (
    <>
      <EntityIcon kind="system" title="Diagnostic" callState={failed ? 'failed' : undefined} />
      <span className="sf-priority-primary sf-event-verb">Diagnostic</span>
      {summary && (
        <span className="sf-priority-preview sf-step-preview" title={summary}>
          {' '}
          · {summary}
        </span>
      )}
      <OperationTiming timestamp={timestamp} />
    </>
  );
  if (!error && !text) return <div className="sf-step sf-row sf-diagnostic">{heading}</div>;
  return (
    <details
      className="sf-step sf-diagnostic"
      open={expanded}
      onToggle={(event) => setExpanded(event.currentTarget.open)}
    >
      <DisclosureSummary className="sf-row sf-stream-summary">{heading}</DisclosureSummary>
      {expanded && text && (
        <BoundedPayloadBlock label="Details" text={text} error={failed && !error} />
      )}
      {expanded && error && error !== text && (
        <BoundedPayloadBlock label="Error" text={error} error />
      )}
    </details>
  );
}
