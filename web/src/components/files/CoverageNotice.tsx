import { Button } from 'antd';
import type { MonitorInterest } from '../../api/types';
import { useMonitorCoverage } from '../../state/useLiveWorkspace';
import { DisclosureSummary } from '../ui/Disclosure';
import { browserLabels } from './FileRows';
import './fileDecorations.css';

/** Scoped recovery copy; search truncation is rendered independently. */
const labels = {
  unavailable: 'Live updates unavailable',
  partial: 'Some live updates may be missed',
  details: 'Details',
  decorations: 'Git file status may be out of date',
};

/** Shows one compact warning for the current browser and deduplicates daemon causes. */
export function CoverageNotice({
  matches,
  refresh,
}: {
  /** Limits the disclosure to selectors owned by this view. */
  matches: (interest: Omit<MonitorInterest, 'key'>) => boolean;
  /** Reconciles the view regardless of monitor support. */
  refresh: () => void;
}) {
  const { coverage, retryCoverage } = useMonitorCoverage();
  const issues = [...coverage].filter(
    ([key, { state }]) =>
      (state === 'partial' || state === 'unavailable') && matches(JSON.parse(key)),
  );
  if (!issues.length) return null;
  const messages = [...new Set(issues.flatMap(([, item]) => (item.message ? [item.message] : [])))];
  const label = issues.every(([, item]) => item.state === 'unavailable')
    ? labels.unavailable
    : labels.partial;
  return (
    <ScopedNotice
      label={label}
      messages={messages}
      refresh={() => {
        retryCoverage?.();
        refresh();
      }}
    />
  );
}

/** Explains a failed Git decoration read without suggesting that membership was lost. */
export function DecorationNotice({
  messages,
  refresh,
}: {
  /** Deduplicated errors for the visible tree or search. */
  messages: string[];
  /** Retries the affected decoration reads. */
  refresh: () => void;
}) {
  return messages.length ? (
    <ScopedNotice label={labels.decorations} messages={messages} refresh={refresh} />
  ) : null;
}

/** Presents one scope-level notice with optional diagnostic details and one Retry action. */
function ScopedNotice({
  label,
  messages,
  refresh,
}: {
  /** User-visible summary of the affected capability. */
  label: string;
  /** Diagnostic causes for disclosure. */
  messages: string[];
  /** Retries the affected capability. */
  refresh: () => void;
}) {
  return (
    <div className="sf-files-coverage">
      <div className="sf-files-coverage-summary">
        <span role="status">{label}</span>
        <Button type="text" size="small" onClick={refresh}>
          {browserLabels.retry}
        </Button>
      </div>
      {!!messages.length && (
        <details>
          <DisclosureSummary>{labels.details}</DisclosureSummary>
          {messages.map((message) => (
            <div key={message}>{message}</div>
          ))}
        </details>
      )}
    </div>
  );
}
