import type { WorkflowCall } from '../../api/types';
import { workflowCallPreview, workflowRawFallback } from '../../utils/format';
import { BoundedPayloadBlock } from '../ui/BoundedPayloadBlock';
import { EntityIcon } from '../ui/EntityIcon';

// The same title, preview, and icon status travel with each workflow call row.
export function WorkflowCallHeading({
  call,
  pending = call.state === 'pending',
}: {
  call: WorkflowCall;
  pending?: boolean;
}) {
  const { title, detail } = workflowCallPreview(call);
  return (
    <>
      <EntityIcon
        kind="workflow"
        subtle
        callState={call.state === 'pending' && !pending ? undefined : call.state}
        title="Workflow"
      />
      <span className="sf-workflow-call-title sf-priority-primary" title={title}>
        {title}
      </span>
      {detail && (
        <span
          className="sf-workflow-call-preview sf-step-preview sf-priority-preview"
          title={detail}
        >
          · {detail}
        </span>
      )}
    </>
  );
}

// Labels for the actionable workflow details shared by both activity surfaces.
const labels = { status: 'Status:', directory: 'Directory:' };

// A read call's expansion shows typed details or a successful unparsed result.
export function WorkflowCallBody({ call }: { call: WorkflowCall }) {
  if (call.state === 'pending') return null;
  if (call.state === 'failed') {
    return call.error_text ? (
      <BoundedPayloadBlock label="Error" text={call.error_text} error />
    ) : null;
  }
  const raw = workflowRawFallback(call);
  return (
    <div className="sf-structured-body">
      {(call.stage_id || call.stage_summary) && (
        <div>
          {call.stage_id && <strong>{call.stage_id}</strong>}
          {call.stage_id && call.stage_summary && ' — '}
          {call.stage_summary}
        </div>
      )}
      {call.run_status && (
        <div>
          {labels.status} <strong>{call.run_status}</strong>
        </div>
      )}
      {call.reason && <div>{call.reason}</div>}
      {call.cwd && (
        <div>
          {labels.directory} <code>{call.cwd}</code>
        </div>
      )}
      {!!call.runs?.length && (
        <ul className="sf-workflow-call-list">
          {call.runs.map((run) => (
            <li key={run.run_id} className="sf-sub-card">
              <div className="sf-sub-card-head">
                <strong>{run.workflow_id}</strong>
                {run.stage_id && <span className="sf-pill">{run.stage_id}</span>}
                {run.description && <span>{run.description}</span>}
              </div>
              {run.cwd && run.cwd !== call.cwd && <code>{run.cwd}</code>}
            </li>
          ))}
        </ul>
      )}
      {!!call.workflows?.length && (
        <ul className="sf-workflow-call-list">
          {call.workflows.map((workflow) => (
            <li key={workflow.id} className="sf-sub-card">
              <strong>{workflow.id}</strong>
              {workflow.description && ` — ${workflow.description}`}
            </li>
          ))}
        </ul>
      )}
      {raw && <BoundedPayloadBlock label="Result" text={raw} />}
    </div>
  );
}
