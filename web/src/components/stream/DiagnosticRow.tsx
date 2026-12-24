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
    <details className="sf-step sf-diagnostic">
      <DisclosureSummary className="sf-row sf-stream-summary">{heading}</DisclosureSummary>
      {text && <BoundedPayloadBlock label="Details" text={text} error={failed && !error} />}
      {error && error !== text && <BoundedPayloadBlock label="Error" text={error} error />}
    </details>
  );
}
