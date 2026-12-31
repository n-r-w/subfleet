import type { Chat, WebContextUsage, WebSessionUsage } from '../../api/types';
import { MetricPopover, type MetricSurface } from './MetricPopover';
import { formatContextUsage, formatSessionUsage, sessionUsageTitle } from './metricsFormat';
import { SessionUsageBreakdown, SessionUsageSummary } from './SessionUsageSummary';
import './subagent-metrics.css';

/** Props for the compact read-only context window indicator. */
export interface SubagentContextUsageProps {
  /** Latest reported context window usage for the session, if available. */
  usage?: WebContextUsage;
  /** Optional cumulative usage folded into the context popover or rendered as a fallback when context is absent. */
  sessionUsage?: WebSessionUsage;
  /** Surface where the indicator is rendered. */
  surface: Exclude<MetricSurface, 'composer'>;
}

/** Renders a compact read-only context window ring and percentage with a unified detail popover. */
export function SubagentContextUsage({ usage, sessionUsage, surface }: SubagentContextUsageProps) {
  const display = formatContextUsage(usage);
  if (!display) {
    // Fall back to a compact cumulative summary on surfaces without active context telemetry.
    return <SessionUsageSummary usage={sessionUsage} surface={surface} />;
  }
  const cumulative = formatSessionUsage(sessionUsage);

  return (
    <MetricPopover
      surface={surface}
      meter={display}
      label={cumulative?.ariaLabel}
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

/** Renders right-aligned read-only context and cumulative metrics inside archived chat footers. */
export function ArchivedBarMetrics({
  chat,
}: {
  /** Managed chat snapshot, if available. */
  chat?: Chat;
}) {
  return (
    <SubagentContextUsage usage={chat?.context_usage} sessionUsage={chat?.usage} surface="bar" />
  );
}
