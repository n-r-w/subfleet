import { EntityIcon } from './EntityIcon';

// Renders a composite workflow label so the distinguishing stage or target stays visible longest.
export function WorkflowLabel({
  workflow,
  detail,
  separator = ' · ',
  title,
  className,
}: {
  workflow: string;
  detail: string;
  separator?: string;
  title?: string;
  className?: string;
}) {
  const trimmedSeparator = separator.trim();
  return (
    <span className={className ? `sf-wf-label ${className}` : 'sf-wf-label'} title={title}>
      <span className="sf-wf-label-prefix">{workflow}</span>{' '}
      <span className="sf-wf-label-sep">{trimmedSeparator}</span>{' '}
      <span className="sf-wf-label-detail">{detail}</span>
    </span>
  );
}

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
      <WorkflowLabel workflow={workflow} detail={stage} />
    </span>
  );
}
