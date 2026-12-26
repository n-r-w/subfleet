import { EditOutlined } from '@ant-design/icons';
import { type DragEventHandler, useLayoutEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import type { TaskCard } from '../../api/types';
import { taskPath } from '../../state/useReview';
import { taskCardTitle } from '../../utils/format';
import { formatDateTime, formatFullDateTime } from '../../utils/time';
import { ActiveSubagentCount, chatCallState, EntityIcon } from '../ui/EntityIcon';
import { IconButton } from '../ui/ViewHeader';
import { WorkflowBadge } from '../ui/WorkflowBadge';
import { StagePickerPopover } from './StagePickerPopover';
import { WorkStageIcon } from './WorkStageIcon';
import { SET_STAGE_LABEL } from './workStageMeta';

/** Card labels shared across visual variants of its stage action. */
const CHANGE_STAGE = 'Change stage';

/** Stage edits and task navigation are independent actions within a draggable card. */
interface BoardCardProps {
  /** Task summary already projected by the board or a continuation. */
  task: TaskCard;
  /** Status from the workspace's unread markers. */
  outcome?: string;
  /** Whether the stage name is already expressed by the column header. */
  redundantStage: boolean;
  /** Dims the source without changing the card layout. */
  dragging: boolean;
  /** Starts a drag in the surrounding project. */
  onDragStart: DragEventHandler<HTMLElement>;
  /** Clears drag state regardless of where the pointer was released. */
  onDragEnd: DragEventHandler<HTMLElement>;
  /** Drops temporary workspace surfaces once the link is activated. */
  onSelect: () => void;
}

/** Keeps board navigation accessible without nesting the stage button inside its link. */
export function BoardCard({
  task,
  outcome,
  redundantStage,
  dragging,
  onDragStart,
  onDragEnd,
  onSelect,
}: BoardCardProps) {
  const [pickerOpen, setPickerOpen] = useState(false);
  const cardRef = useRef<HTMLElement>(null);
  const stage = task.work_stage;
  const workflow = task.workflow?.status === 'active' ? task.workflow : undefined;
  const { label: title } = taskCardTitle(task);
  const callState = chatCallState(task.status, task.outcome);

  useLayoutEffect(() => {
    const card = cardRef.current;
    return () => {
      // A stage change can unmount this trigger while the board stays open.
      if (card?.contains(document.activeElement))
        card.closest<HTMLElement>('.sf-board-frame')?.focus({ preventScroll: true });
    };
  }, []);

  return (
    <article
      ref={cardRef}
      className="sf-board-card"
      data-dragging={dragging || undefined}
      draggable
      onDragStart={onDragStart}
      onDragEnd={onDragEnd}
    >
      <div className="sf-board-card-meta">
        <Link
          className="sf-board-card-link"
          to={taskPath(task.id)}
          draggable={false}
          aria-label={outcome ? `${title} ${outcome}` : title}
          onClick={(event) => {
            if (
              !event.defaultPrevented &&
              event.button === 0 &&
              !event.metaKey &&
              !event.ctrlKey &&
              !event.altKey &&
              !event.shiftKey
            )
              onSelect();
          }}
        >
          <div className="sf-board-card-heading">
            <EntityIcon
              kind={task.kind === 'managed' ? 'chat' : 'external'}
              callState={callState}
            />
            <span className="sf-board-card-title" data-unread={!!outcome} title={title}>
              {title}
            </span>
            {outcome && (
              <span
                className="sf-chat-dot"
                role="img"
                aria-label={outcome}
                title={outcome}
                data-state={outcome === 'Failed' ? 'failed' : 'Updated'}
              />
            )}
          </div>
          {workflow && (
            <WorkflowBadge
              workflow={workflow.workflow_id}
              stage={workflow.stage_id}
              title={`${workflow.workflow_id} · ${workflow.stage_id} · ${workflow.status}`}
            />
          )}
          <div className="sf-board-card-time">
            <time dateTime={task.created_at} title={formatFullDateTime(task.created_at)}>
              {formatDateTime(task.created_at)}
            </time>
            {task.active_count > 0 && <ActiveSubagentCount count={task.active_count} />}
          </div>
        </Link>
        <StagePickerPopover
          taskId={task.id}
          currentId={stage?.id}
          open={pickerOpen}
          onDismiss={() => setPickerOpen(false)}
        >
          {redundantStage ? (
            <IconButton
              className="sf-board-quiet-stage"
              data-open={pickerOpen || undefined}
              aria-expanded={pickerOpen}
              icon={<EditOutlined />}
              label={CHANGE_STAGE}
              onClick={() => setPickerOpen(!pickerOpen)}
            />
          ) : (
            <button
              type="button"
              className="sf-board-card-stage"
              aria-expanded={pickerOpen}
              title={stage?.name ?? SET_STAGE_LABEL}
              onClick={() => setPickerOpen(!pickerOpen)}
            >
              <WorkStageIcon category={stage?.category} size={12} />
              <span>{stage?.name ?? SET_STAGE_LABEL}</span>
            </button>
          )}
        </StagePickerPopover>
      </div>
    </article>
  );
}
