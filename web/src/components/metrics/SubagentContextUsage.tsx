import type { Chat, WebContextUsage, WebSessionUsage } from '../../api/types';
import { MetricPopover, type MetricSurface, metricsSeparator } from './MetricPopover';
import { formatContextUsage, formatSessionUsage, sessionUsageTitle } from './metricsFormat';
import { SessionUsageBreakdown, SessionUsageSummary } from './SessionUsageSummary';

/** Props for the compact read-only context window indicator. */
export interface SubagentContextUsageProps {
  /** Latest reported context window usage for the session, if available. */
  usage?: WebContextUsage;
  /** Optional cumulative usage displayed in the card popover or as a standalone card fallback. */
  sessionUsage?: WebSessionUsage;
  /** Surface where the indicator is rendered. */
  surface: Exclude<MetricSurface, 'composer'>;
}

/** Renders a compact read-only context window ring and percentage with a detail popover. */
export function SubagentContextUsage({ usage, sessionUsage, surface }: SubagentContextUsageProps) {
  const display = formatContextUsage(usage);
  if (!display) {
    // Cards without context telemetry fall back to a compact cumulative summary when available.
    return surface === 'card' ? (
      <SessionUsageSummary usage={sessionUsage} surface="card" compact />
    ) : null;
  }
  const cumulative = formatSessionUsage(sessionUsage);

  return (
    <MetricPopover
      surface={surface}
      meter={display}
      content={
        <>
          <div>{display.detail}</div>
          <div className="sf-context-track" aria-hidden="true">
            <div style={{ background: display.toneColor, width: `${display.clampedPct}%` }} />
          </div>
          {cumulative && (
            <section>
              <strong>{sessionUsageTitle}</strong>
              <SessionUsageBreakdown rows={cumulative.rows} />
            </section>
          )}
        </>
      }
    >
      <svg viewBox="0 0 14 14" aria-hidden="true" fill="none" strokeWidth="1.8">
        <circle cx="7" cy="7" r="5.5" stroke="var(--sf-border)" />
        <circle
          cx="7"
          cy="7"
          r="5.5"
          stroke={display.toneColor}
          pathLength={100}
          strokeDasharray={`${display.clampedPct} 100`}
          transform="rotate(-90 7 7)"
        />
      </svg>
      {display.clampedPct}%
    </MetricPopover>
  );
}

/** Renders right-aligned read-only cumulative and context metrics inside archived chat footers. */
export function ArchivedBarMetrics({
  chat,
}: {
  /** Managed chat snapshot, if available. */
  chat?: Chat;
}) {
  const hasUsage = Boolean(formatSessionUsage(chat?.usage));
  const hasContext = Boolean(formatContextUsage(chat?.context_usage));
  if (!hasUsage && !hasContext) return null;

  return (
    <span className="sf-archived-metrics">
      <SessionUsageSummary usage={chat?.usage} surface="bar" />
      {hasUsage && hasContext && metricsSeparator}
      <SubagentContextUsage usage={chat?.context_usage} surface="bar" />
    </span>
  );
}
