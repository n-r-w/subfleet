import { Popover } from 'antd';
import type { Chat } from '../../api/types';

// Shared labels and grouping keep counts stable across browser locales.
const title = 'Context window';
const counts = new Intl.NumberFormat('en-US');

// Shows the last reported footprint without taking focus away from the editor on hover.
export function ContextUsageRing({ usage }: { usage: NonNullable<Chat['context_usage']> }) {
  const actual = Math.round((100 * usage.used_tokens) / usage.limit_tokens);
  const percent = Math.min(100, actual);
  const tone =
    percent >= 90
      ? 'var(--sf-err-border)'
      : percent >= 70
        ? 'var(--sf-hl-warning)'
        : 'var(--sf-accent)';
  const label = `${percent}%`;
  const detail = `${counts.format(usage.used_tokens)}/${counts.format(usage.limit_tokens)} (${actual}%)`;
  return (
    <Popover
      trigger={['hover', 'click']}
      title={title}
      content={
        <>
          {detail}
          <div className="sf-context-track" aria-hidden="true">
            <div style={{ background: tone, width: label }} />
          </div>
        </>
      }
    >
      <span className="sf-context-ring">
        <meter aria-label={title} value={percent} min={0} max={100} aria-valuetext={detail} />
        <svg viewBox="0 0 26 26" aria-hidden="true" fill="none" strokeWidth="2">
          <circle cx="13" cy="13" r="12" stroke="var(--sf-border)" />
          <circle
            cx="13"
            cy="13"
            r="12"
            stroke={tone}
            pathLength="100"
            strokeDasharray={`${percent} 100`}
            transform="rotate(-90 13 13)"
          />
        </svg>
        <span aria-hidden="true" className={percent === 100 ? 'sf-context-full' : undefined}>
          {label}
        </span>
      </span>
    </Popover>
  );
}
