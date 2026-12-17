import { Descriptions, Tag } from 'antd';
import type { WorkflowEvent } from '../api/types';

export interface WorkflowEventBodyProps {
  event: WorkflowEvent;
}

export function WorkflowEventBody({ event }: WorkflowEventBodyProps) {
  const items: { key: string; label: string; children: React.ReactNode }[] = [
    { key: 'kind', label: 'Action', children: <Tag color="geekblue">{event.kind}</Tag> },
    { key: 'workflow', label: 'Workflow', children: <code>{event.workflow_id}</code> },
    { key: 'run', label: 'Run ID', children: <code>{event.run_id}</code> },
    { key: 'rev', label: 'Revision', children: String(event.revision) },
  ];

  if (event.from) {
    items.push({
      key: 'from',
      label: 'From stage',
      children: (
        <span>
          <code>{event.from.id}</code>
          {event.from.summary ? ` — ${event.from.summary}` : ''}
        </span>
      ),
    });
  }
  if (event.to) {
    items.push({
      key: 'to',
      label: 'To stage',
      children: (
        <span>
          <code>{event.to.id}</code>
          {event.to.summary ? ` — ${event.to.summary}` : ''}
        </span>
      ),
    });
  }
  if (event.ground) {
    items.push({ key: 'ground', label: 'Ground', children: <code>{event.ground}</code> });
  }
  if (event.successor_id) {
    items.push({
      key: 'successor',
      label: 'Successor run',
      children: (
        <span>
          <code>{event.successor_id}</code>
          {event.successor_workflow_id ? ` (${event.successor_workflow_id})` : ''}
          {event.successor_stage ? ` @ ${event.successor_stage.id}` : ''}
        </span>
      ),
    });
  }

  return (
    <div className="sf-structured-body">
      <Descriptions size="small" column={{ xs: 1, sm: 2 }} items={items} />
      {event.basis ? (
        <div className="sf-section">
          <div className="sf-section-label">Basis</div>
          <pre className="sf-code-block">{event.basis}</pre>
        </div>
      ) : null}
      {event.reason ? (
        <div className="sf-section">
          <div className="sf-section-label">Reason</div>
          <pre className="sf-code-block">{event.reason}</pre>
        </div>
      ) : null}
    </div>
  );
}
