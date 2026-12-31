import type { WebSessionUsage } from '../../api/types';
import { MetricPopover, type MetricSurface } from './MetricPopover';
import { formatSessionUsage, type SessionUsageRow } from './metricsFormat';

/** Props for the tabular cumulative session usage breakdown list. */
export interface SessionUsageBreakdownProps {
  /** Ordered label/value pairs for reported cumulative metrics. */
  rows: readonly SessionUsageRow[];
}

/** Renders reported cumulative session metrics as a two-column tabular breakdown. */
export function SessionUsageBreakdown({ rows }: SessionUsageBreakdownProps) {
  return (
    <dl>
      {rows.map((row) => (
        <div key={row.label}>
          <dt>{row.label}</dt>
          <dd>{row.value}</dd>
        </div>
      ))}
    </dl>
  );
}

/** Props for the inline read-only cumulative session usage summary indicator. */
export interface SessionUsageSummaryProps {
  /** Latest reported cumulative token usage and cost for the session, if available. */
  usage?: WebSessionUsage;
  /** Surface where the inline indicator is rendered. */
  surface: MetricSurface;
  /** Uses the tighter inline label when horizontal space is constrained. */
  compact?: boolean;
}

/** Renders a compact read-only cumulative usage summary with a breakdown popover. */
export function SessionUsageSummary({ usage, surface, compact }: SessionUsageSummaryProps) {
  const display = formatSessionUsage(usage);
  if (!display) return null;

  // Drop the redundant " tok" unit on compact toolbars and let narrow headers hide it via CSS container queries.
  const { tokenText, tokenUnit, costSuffix, ariaLabel, rows } = display;
  const unit =
    tokenUnit && costSuffix ? (
      compact ? null : surface === 'header' ? (
        <span className="sf-metrics-unit">{tokenUnit}</span>
      ) : (
        tokenUnit
      )
    ) : (
      tokenUnit
    );

  return (
    <MetricPopover
      surface={surface}
      label={ariaLabel}
      content={<SessionUsageBreakdown rows={rows} />}
    >
      {tokenText}
      {unit}
      {costSuffix}
    </MetricPopover>
  );
}
