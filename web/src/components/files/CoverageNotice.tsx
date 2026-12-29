import { Button } from 'antd';
import type { MonitorInterest } from '../../api/types';
import { useMonitorCoverage } from '../../state/useLiveWorkspace';
import { DisclosureSummary } from '../ui/Disclosure';
import { browserLabels } from './FileRows';

/** Scoped recovery copy; search truncation is rendered independently. */
const labels = {
  unavailable: 'Live updates unavailable',
  partial: 'Some live updates may be missed',
  details: 'Details',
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
  return (
    <div className="sf-files-coverage">
      <div className="sf-files-coverage-summary">
        <span role="status">
          {issues.every(([, item]) => item.state === 'unavailable')
            ? labels.unavailable
            : labels.partial}
        </span>
        <Button
          type="text"
          size="small"
          onClick={() => {
            retryCoverage?.();
            refresh();
          }}
        >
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
