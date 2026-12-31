import './workflow-option-row.css';

/** Status badge label marking the workflow currently running in a chat. */
const activeBadgeLabel = 'Active';

/** Properties for one two-column workflow option row. */
export interface WorkflowOptionRowProps {
  /** Monospace workflow identifier. */
  id: string;
  /** Configured human-readable workflow summary. */
  description: string;
  /** Marks the workflow currently active in the open chat. */
  active?: boolean;
}

/** Renders a workflow identifier on the left and its muted single-line description on the right. */
export function WorkflowOptionRow({ id, description, active = false }: WorkflowOptionRowProps) {
  return (
    <span className="sf-workflow-option-row">
      <span className="sf-workflow-option-id" title={id}>
        {id}
      </span>
      {description && (
        <span className="sf-workflow-option-desc" title={description}>
          {description}
        </span>
      )}
      {active && <span className="sf-workflow-option-active">{activeBadgeLabel}</span>}
    </span>
  );
}
