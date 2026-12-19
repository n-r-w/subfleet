import type { WorkflowEvent } from '../api/types';

import { workflowGround } from '../utils/format';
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
