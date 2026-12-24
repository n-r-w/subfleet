import type { Step } from '../../state/stepGroups';
import { singleLine } from '../../utils/format';
import { formatDuration, formatFullDateTime, formatTime } from '../../utils/time';
import { Chevron } from '../ui/Disclosure';
import { EntityIcon } from '../ui/EntityIcon';
import './StepGroupRow.css';

// Accessible name of the group icon when it carries a running badge.
const STEPS_LABEL = 'Steps';

// A virtual step-group header has the same timing and inline disclosure axis as an event.
export function StepGroupRow({
  steps,
  expanded,
  onToggle,
  now,
}: {
  /** Intermediate steps summarized by this row. */
  steps: readonly Step[];
  /** Whether the group members are visible. */
  expanded: boolean;
  /** Toggle disclosure for the group. */
  onToggle: () => void;
  /** Latest shared clock sample for running calls. */
  now?: number;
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
  const activeStep = steps.findLast((step) => step.pending);
  const pending = activeStep !== undefined;
  const peek = expanded
    ? undefined
    : singleLine(activeStep ? (activeStep.activePreview ?? activeStep.name) : thoughts.at(-1));
  const first = steps[0]?.startedAt;
  // Parallel calls can finish out of order; take the latest completion across the whole group.
  let last = steps.at(-1)?.endedAt ?? steps.at(-1)?.startedAt;
  let lastMs = Date.parse(last ?? '');
  for (const step of steps) {
    const candidate = step.endedAt ?? step.startedAt;
    const ms = Date.parse(candidate ?? '');
    if (Number.isFinite(ms) && (!Number.isFinite(lastMs) || ms > lastMs)) {
      last = candidate;
      lastMs = ms;
    }
  }
  const endMs = pending ? (now ?? Date.now()) : lastMs;
  const duration = endMs - Date.parse(first ?? '');
  const timingTitle =
    first === last
      ? formatFullDateTime(first)
      : `${formatFullDateTime(first)} – ${formatFullDateTime(last)}`;
  return (
    <button
      type="button"
      className="sf-row sf-step-group"
      aria-expanded={expanded}
      onClick={onToggle}
    >
      <EntityIcon
        kind="steps"
        callState={pending ? 'pending' : undefined}
        title={pending ? STEPS_LABEL : undefined}
      />
      <span className="sf-priority-primary" title={title}>
        {labels}
      </span>
      {peek && (
        <span className="sf-step-preview sf-priority-preview" title={peek}>
          {' '}
          · {peek}
        </span>
      )}
      <Chevron />
      <span className="sf-op-timing" title={timingTitle}>
        {duration >= 1000 && <span className="sf-op-duration">{formatDuration(duration)}</span>}
        <time className="sf-op-time" dateTime={last}>
          {formatTime(last)}
        </time>
      </span>
    </button>
  );
}
