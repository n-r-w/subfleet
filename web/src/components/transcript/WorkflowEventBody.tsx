import type { WorkflowEvent } from '../../api/types';

import { workflowGround, workflowStages } from '../../utils/format';
import { EntityIcon } from '../ui/EntityIcon';
import { WorkflowLabel } from '../ui/WorkflowBadge';

// A workflow transition uses the same identity and truncation tiers in either stream.
export function WorkflowEventHeading({ event }: { event: WorkflowEvent }) {
  const detail =
    event.successor_workflow_id ||
    (event.kind === 'exit' ? 'exited' : workflowStages(event) || event.kind);
  const separator = event.successor_workflow_id ? ' → ' : ' · ';
  const ground = event.ground && ` · ${workflowGround(event.ground)}`;
  const preview = (event.basis || event.reason) && ` · ${event.basis || event.reason}`;
  return (
    <>
      <EntityIcon kind="workflow" title="Workflow" />
      <WorkflowLabel
        workflow={event.workflow_id}
        detail={detail}
        separator={separator}
        title={`${event.workflow_id}${separator}${detail}`}
      />
      {ground && (
        <span
          className="sf-priority-context"
          title={event.ground ? workflowGround(event.ground) : undefined}
        >
          {ground}
        </span>
      )}
      {preview && (
        <span className="sf-priority-preview" title={event.basis || event.reason}>
          {preview}
        </span>
      )}
    </>
  );
}

// Preserves the stage descriptions and full reason for a workflow transition.
export function WorkflowEventBody({ event }: { event: WorkflowEvent }) {
  const successor = [event.successor_workflow_id, event.successor_stage?.id]
    .filter(Boolean)
    .join(' · ');
  return (
    <div className="sf-workflow-event">
      {event.from?.summary && (
        <div>
          <strong>{event.from.id}</strong> — {event.from.summary}
        </div>
      )}
      {event.to?.summary && (
        <div>
          <strong>{event.to.id}</strong> — {event.to.summary}
        </div>
      )}
      {successor && (
        <div>
          <strong>{successor}</strong>
          {event.successor_stage?.summary && ` — ${event.successor_stage.summary}`}
        </div>
      )}
      {event.ground && <div>{workflowGround(event.ground)}</div>}
      {event.basis && <div>{event.basis}</div>}
      {event.reason && <div>{event.reason}</div>}
    </div>
  );
}
