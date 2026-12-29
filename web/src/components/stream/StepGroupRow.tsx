import { memo } from 'react';
import type { Step } from '../../state/stepGroups';
import { singleLine } from '../../utils/format';
import { Chevron } from '../ui/Disclosure';
import { EntityIcon } from '../ui/EntityIcon';
import { OperationTiming } from '../ui/Timing';
import './StepGroupRow.css';

// Accessible name of the group icon when it carries a running badge.
const STEPS_LABEL = 'Steps';
// A group duration is only useful once a full second has elapsed.
const MIN_GROUP_DURATION_MS = 1000;

// A virtual step-group header has the same timing and inline disclosure axis as an event.
export const StepGroupRow = memo(function StepGroupRow({
  steps,
  expanded,
  onToggle,
  live,
}: {
  /** Intermediate steps summarized by this row. */
  steps: readonly Step[];
  /** Whether the group members are visible. */
  expanded: boolean;
  /** Toggle disclosure for the group. */
  onToggle: () => void;
  /** Whether the containing panel is visible. */
  live?: boolean;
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
  // Parallel calls can finish out of order; take the latest completion to measure full span duration.
  let lastMs = Date.parse(steps.at(-1)?.endedAt ?? steps.at(-1)?.startedAt ?? '');
  for (const step of steps) {
    const ms = Date.parse(step.endedAt ?? step.startedAt ?? '');
    if (Number.isFinite(ms) && (!Number.isFinite(lastMs) || ms > lastMs)) {
      lastMs = ms;
    }
  }
  const duration = pending ? undefined : lastMs - Date.parse(first ?? '');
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
      <OperationTiming
        timestamp={first}
        durationMs={duration}
        minDurationMs={MIN_GROUP_DURATION_MS}
        live={live}
        pending={pending}
      />
    </button>
  );
});
