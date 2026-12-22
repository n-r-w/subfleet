import { EntityIcon } from './EntityIcon';

// Keeps the active stage readable when the workflow name must truncate.
export function WorkflowBadge({
  workflow,
  stage,
  title,
  state,
}: {
  workflow: string;
  stage: string;
  title: string;
  state?: string;
}) {
  return (
    <span className="sf-session-stage" title={title} data-state={state}>
      <EntityIcon kind="workflow" size={12} />
      <span className="sf-session-stage-wf">{workflow}</span>
      <span className="sf-session-stage-sep" aria-hidden="true">
        {' · '}
      </span>
      <span className="sf-session-stage-step">{stage}</span>
    </span>
  );
}
