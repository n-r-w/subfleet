import type { Step } from '../../state/stepGroups';
import { singleLine } from '../../utils/format';
import { formatDuration, formatFullDateTime, formatTime } from '../../utils/time';
import { Chevron } from '../Disclosure';
import './StepGroupRow.css';

// A virtual step-group header has the same timing and inline disclosure axis as an event.
export function StepGroupRow({
  steps,
  expanded,
  onToggle,
}: {
  steps: readonly Step[];
  expanded: boolean;
  onToggle: () => void;
}) {
  const counts = new Map<string, number>();
  const thoughts: string[] = [];
  for (const step of steps) {
    if (step.name) counts.set(step.name, (counts.get(step.name) ?? 0) + 1);
    if (step.thought) thoughts.push(step.thought);
  }
  const tools = [...counts]
    .sort((a, b) => b[1] - a[1])
    .map(([name, count]) => `${name} (${count})`);
  const thoughtCount = thoughts.length
    ? `${thoughts.length} ${thoughts.length === 1 ? 'thought' : 'thoughts'}`
    : '';
  const labels = [
    ...tools.slice(0, 4),
    tools.length > 4 ? `+${tools.length - 4} more` : '',
    thoughtCount,
  ]
    .filter(Boolean)
    .join(', ');
  const title = [...tools, thoughtCount].filter(Boolean).join(', ');
  const peek = singleLine(thoughts.at(-1));
  const first = steps[0]?.startedAt;
  const last = steps.at(-1)?.endedAt ?? steps.at(-1)?.startedAt;
  const duration = Date.parse(last ?? '') - Date.parse(first ?? '');
  return (
    <button
      type="button"
      className="sf-row sf-step-group"
      aria-expanded={expanded}
      onClick={onToggle}
    >
      <svg
        width="16"
        height="16"
        viewBox="0 0 24 24"
        stroke="currentColor"
        strokeWidth="1.7"
        fill="none"
        aria-hidden="true"
      >
        <rect x="3" y="4" width="13" height="5" rx="1" />
        <path d="M6 12h13v4H6m3 3h12" />
      </svg>
      <span className="sf-priority-primary" title={title}>
        {labels}
      </span>
      {!expanded && peek && (
        <span className="sf-step-preview sf-priority-preview" title={peek}>
          {' '}
          · {peek}
        </span>
      )}
      <Chevron />
      <span
        className="sf-op-timing"
        title={`${formatFullDateTime(first)} – ${formatFullDateTime(last)}`}
      >
        {duration >= 1000 && <span className="sf-op-duration">{formatDuration(duration)}</span>}
        <time className="sf-op-time" dateTime={last}>
          {formatTime(last)}
        </time>
      </span>
    </button>
  );
}
