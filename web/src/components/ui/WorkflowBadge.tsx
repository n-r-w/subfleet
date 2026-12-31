import type { ReactNode } from 'react';
import { EntityIcon } from './EntityIcon';

// Renders a composite workflow label so the distinguishing stage or target stays visible longest.
export function WorkflowLabel({
  workflow,
  detail,
  separator = ' · ',
  title,
  className,
}: {
  /** Workflow identifier text or highlighted inline content. */
  workflow: ReactNode;
  /** Distinguishing stage, transition, or target text or highlighted inline content. */
  detail: ReactNode;
  /** Separator inserted between workflow and detail. */
  separator?: string;
  /** Plain-text tooltip preserving the full untruncated label. */
  title?: string;
  /** Optional extra CSS class name. */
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
  /** Workflow identifier text or highlighted inline content. */
  workflow: ReactNode;
  /** Active stage identifier text or highlighted inline content. */
  stage: ReactNode;
  /** Plain-text tooltip preserving full workflow metadata. */
  title: string;
  /** Optional workflow runtime state attribute. */
  state?: string;
}) {
  return (
    <span className="sf-session-stage" title={title} data-state={state}>
      <EntityIcon kind="workflow" size={12} />
      <WorkflowLabel workflow={workflow} detail={stage} />
    </span>
  );
}
