import { DeleteOutlined, PlusOutlined, RollbackOutlined } from '@ant-design/icons';
import { Button, Popover } from 'antd';
import { type ReactNode, type RefObject, useState } from 'react';
import type { Chat } from '../../api/types';
import type { TaskState } from '../../state/taskHistory';
import type { Workbench } from '../../state/useWorkbench';
import {
  abbreviateHomePath,
  detachedCheckoutLabel,
  stoppedChat,
  stoppedLabel,
} from '../../utils/format';
import { checkoutLaunchLabel, checkoutLaunchPreset } from '../chats/checkoutLaunchPreset';
import { ConfirmItemDelete, deletePermanently } from '../chats/TaskLifecycleMenu';
import { itemHasActiveWork, type TaskLifecycle } from '../chats/useTaskLifecycle';
import { RenameChat } from '../composer/ManagedControls';
import { DisclosureSummary } from '../ui/Disclosure';
import { ActiveSubagentCount, chatCallState, EntityIcon } from '../ui/EntityIcon';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import { WorkflowLabel } from '../ui/WorkflowBadge';
import { StagePickerPopover } from '../workstages/StagePickerPopover';
import { WorkStageBadge } from '../workstages/WorkStageBadge';
import { WorkStageIcon } from '../workstages/WorkStageIcon';
import { SET_STAGE_LABEL } from '../workstages/workStageMeta';
import { WorkflowPicker } from './WorkflowPicker';

// Labels for terminal metadata and chat icon states.
const archivedLabel = 'Archived';
const failedLabel = 'Failed';
const launchFailedLabel = 'Launch failed';
const workingLabel = 'Working';
const readyLabel = 'Ready';

// Labels for the direct lifecycle, recovery, and navigation actions.
const chooseWorkflowLabel = 'Choose workflow';
const archiveLabel = 'Archive';
const restoreLabel = 'Restore';
const restoreChatLabel = 'Restore chat';
const restoreSessionLabel = 'Restore session';
const resumeLabel = 'Resume chat';
const retryLaunchLabel = 'Retry launch';

// Resolves the terminal display once for metadata and the chat icon.
function terminalState({ chat, task }: TaskState) {
  if (task.archived) return { label: archivedLabel, tone: 'muted' };
  if (!chat) return undefined;
  if (chat.status === 'failed')
    return { label: chat.attempt_id ? failedLabel : launchFailedLabel, tone: 'red' };
  // Diagnostics from the prior reply do not describe the active compaction.
  if (chat.controls?.compacting) return undefined;
  if (chat.error) return { label: failedLabel, tone: 'red' };
  if (stoppedChat(chat)) return { label: stoppedLabel, tone: 'muted' };
  if ((chat.status === 'released' || chat.status === 'ready') && chat.outcome === 'failed')
    return { label: failedLabel, tone: 'red' };
  return undefined;
}

// Projects terminal and live task states onto the chat glyph.
function iconState({ chat, task }: TaskState, terminal: ReturnType<typeof terminalState>) {
  if (terminal?.tone === 'red') return failedLabel;
  if (terminal?.label === stoppedLabel) return stoppedLabel;
  if (
    !terminal &&
    (task.waiting ||
      chat?.status === 'working' ||
      chat?.status === 'starting' ||
      chat?.controls?.compacting)
  )
    return workingLabel;
  return readyLabel;
}

// Uses the same Delete anchor in every task header, deferring active-work checks to lifecycle.
function HeaderLifecycle({
  task,
  lifecycle,
  workflowButton,
}: {
  task: TaskState['task'];
  lifecycle: TaskLifecycle;
  /** Optional workflow picker trigger rendered alongside lifecycle actions for managed chats. */
  workflowButton?: ReactNode;
}) {
  const active = itemHasActiveWork(task);
  const deleting = (
    <IconButton
      tone="quiet-danger"
      icon={<DeleteOutlined />}
      label={deletePermanently}
      onClick={active ? () => void lifecycle.item('deleteTask', task) : undefined}
    />
  );
  return (
    <>
      {workflowButton}
      {task.archived ? (
        <Button
          size="small"
          type="primary"
          icon={<RollbackOutlined />}
          aria-label={task.kind === 'managed' ? restoreChatLabel : restoreSessionLabel}
          onClick={() => void lifecycle.restore(task)}
        >
          {restoreLabel}
        </Button>
      ) : (
        <IconButton
          icon={
            <svg
              aria-hidden="true"
              width="1em"
              height="1em"
              viewBox="0 0 16 16"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.4"
            >
              <rect x="2" y="2.5" width="12" height="3" rx="0.8" />
              <path d="M3.2 5.5v7.2a1 1 0 0 0 1 1h7.6a1 1 0 0 0 1-1V5.5M6.5 8.5h3" />
            </svg>
          }
          label={archiveLabel}
          onClick={() => void lifecycle.item('archiveTask', task)}
        />
      )}
      {active ? (
        deleting
      ) : (
        <ConfirmItemDelete task={task} lifecycle={lifecycle} placement="bottomRight">
          {deleting}
        </ConfirmItemDelete>
      )}
    </>
  );
}

// Uses a workflow's description when it names the external task more precisely.
function title({ task, sessions }: TaskState) {
  if (task.kind === 'managed') return task.title;
  if (task.workflow?.description) return task.workflow.description;
  if (sessions.length > 1 && sessions.some((s) => s.description === task.title))
    return task.workflow?.workflow_id || 'External session';
  return task.title;
}

/** Inline editable stage chip, keyed by task to keep an open picker on its owner. */
function HeaderStage({
  task,
  disabled,
}: {
  /** Task whose current work stage is shown and edited. */
  task: TaskState['task'];
  /** Prevents editing while a lifecycle operation locks the task. */
  disabled: boolean;
}) {
  const [open, setOpen] = useState(false);
  const stage = task.work_stage;
  const label = stage?.name ?? SET_STAGE_LABEL;
  return (
    <StagePickerPopover
      taskId={task.id}
      currentId={stage?.id}
      open={open && !disabled}
      onDismiss={() => setOpen(false)}
    >
      <button
        type="button"
        className="sf-stage-trigger"
        title={label}
        aria-haspopup="dialog"
        aria-expanded={open && !disabled}
        disabled={disabled}
        onClick={() => setOpen(true)}
      >
        <WorkStageIcon category={stage?.category} size={12} />
        <span className="sf-stage-name">{label}</span>
        <span aria-hidden="true">▾</span>
      </button>
    </StagePickerPopover>
  );
}

// Displays task identity and actions available for an inspected snapshot.
export function TaskHeader({
  homePath,
  snapshot,
  work,
  current,
  confirmed,
  stop,
  lifecycle,
  recovery,
}: {
  homePath?: string;
  snapshot: TaskState;
  work: Workbench;
  current: boolean;
  confirmed: boolean;
  stop: ReactNode;
  lifecycle: TaskLifecycle;
  recovery: RefObject<HTMLButtonElement | null>;
}) {
  const { task, chat } = snapshot;
  const [workflowOpen, setWorkflowOpen] = useState(false);
  const [workflowOwner, setWorkflowOwner] = useState(task.id);
  if (workflowOwner !== task.id) {
    setWorkflowOwner(task.id);
    setWorkflowOpen(false);
  }
  const terminal = terminalState(snapshot);
  const state = iconState(snapshot, terminal);
  const canRecover =
    confirmed &&
    !task.archived &&
    !task.worktree?.removed &&
    chat?.status === 'failed' &&
    chat.can_open &&
    !chat.can_send;
  const stopAction = !task.archived && chat && stop;
  const workflowAvailable = confirmed && !task.archived && !!chat?.controls;
  const workflowDisabled =
    !current || !work.enabled || !!work.pending(task.id) || !chat?.controls?.can_select_workflow;
  const workflowButton = workflowAvailable ? (
    <IconButton
      icon={<EntityIcon kind="workflow" size={14} />}
      label={chooseWorkflowLabel}
      disabled={workflowDisabled}
      onClick={() => setWorkflowOpen(true)}
    />
  ) : undefined;
  const name = title(snapshot);
  const untitled = task.kind === 'managed' && task.title === task.configuration;
  const workspace = task.physical_cwd || task.cwd;
  const linked = task.worktree?.is_linked ? task.worktree : undefined;
  const branchLabel = linked?.branch || detachedCheckoutLabel;
  const preset = checkoutLaunchPreset(task);
  const root = snapshot.workflows.find((run) => !run.session_id && run.status === 'active');
  const directory = root?.physical_cwd || root?.cwd;
  const facts = [
    task.configuration,
    task.initiator !== 'orchestrator' && task.initiator,
    workspace ? abbreviateHomePath(workspace, homePath) : task.project.name,
  ]
    .filter(
      (value, i, values) =>
        value && value !== (untitled ? 'New chat' : name) && values.indexOf(value) === i,
    )
    .join(' · ');
  const locationFacts = linked && facts ? ` · ${facts}` : facts;
  return (
    <ViewHeader
      className="sf-task-head"
      icon={
        chat ? (
          <EntityIcon
            kind="chat"
            callState={chatCallState(state)}
            data-state={state}
            title={state === stoppedLabel ? state : undefined}
          />
        ) : (
          <EntityIcon kind="external" title="External session" />
        )
      }
      heading={
        confirmed && chat && !task.archived ? (
          <RenameChat
            id={task.id}
            title={task.title}
            untitled={untitled}
            requestRename={lifecycle.rename}
            work={work}
            current={current}
          />
        ) : (
          <strong title={name}>{untitled ? 'New chat' : name}</strong>
        )
      }
      tools={
        canRecover || stopAction ? (
          <>
            {canRecover && (
              <Button
                ref={recovery}
                size="small"
                type="primary"
                disabled={!current || !work.enabled || work.blocksOpen(task.id)}
                onClick={() => void work.run({ kind: 'open', task: task.id })}
              >
                {chat.attempt_id ? resumeLabel : retryLaunchLabel}
              </Button>
            )}
            {stopAction}
          </>
        ) : undefined
      }
      lifecycle={
        confirmed ? (
          <>
            {preset && (
              <IconButton
                icon={<PlusOutlined />}
                label={checkoutLaunchLabel(preset)}
                data-testid="chat-header-launch"
                disabled={!work.live}
                onClick={() => work.setLaunchPreset(preset)}
              />
            )}
            <HeaderLifecycle task={task} lifecycle={lifecycle} workflowButton={workflowButton} />
          </>
        ) : undefined
      }
      metadata={
        <>
          <div className="sf-task-meta" title={workspace}>
            {task.archived ? (
              task.work_stage && <WorkStageBadge stage={task.work_stage} />
            ) : (
              <HeaderStage key={task.id} task={task} disabled={!current || !confirmed} />
            )}
            {terminal && terminal.label !== stoppedLabel && (
              <span className="sf-meta-state" data-tone={terminal.tone}>
                {terminal.label}
              </span>
            )}
            {root && (
              <Popover
                trigger="click"
                content={
                  <div className="sf-workflow-info">
                    <strong>
                      {root.workflow_id} · {root.stage_id}
                    </strong>{' '}
                    <span data-state={root.status}>{root.status}</span>
                    {root.description && <div>{root.description}</div>}
                    {root.stage_summary && <div>{root.stage_summary}</div>}
                    {root.reason && <div>{root.reason}</div>}
                    {directory && directory !== workspace && (
                      <code title={directory}>{abbreviateHomePath(directory, homePath)}</code>
                    )}
                  </div>
                }
              >
                <button
                  type="button"
                  className="sf-root-workflow"
                  title={`${root.workflow_id} · ${root.stage_id}`}
                >
                  <EntityIcon kind="workflow" size={12} />
                  <WorkflowLabel workflow={root.workflow_id} detail={root.stage_id} />
                </button>
              </Popover>
            )}
            {root && linked && <span aria-hidden="true">·</span>}
            <div className="sf-task-location">
              {linked && (
                <span className="sf-priority-primary" title={`${branchLabel} · ${linked.path}`}>
                  {linked.removed ? <del>{branchLabel}</del> : branchLabel}
                </span>
              )}
              {facts && (
                <span className="sf-priority-preview sf-task-facts" title={facts}>
                  {locationFacts}
                </span>
              )}
            </div>
            {!task.archived && task.active_count > 0 && (
              <ActiveSubagentCount count={task.active_count} />
            )}
          </div>
          {workflowOpen && workflowAvailable && (
            <WorkflowPicker
              id={task.id}
              work={work}
              disabled={workflowDisabled}
              active={root}
              close={() => setWorkflowOpen(false)}
            />
          )}
        </>
      }
    />
  );
}

function failureSummary(chat: Chat) {
  if (chat.status === 'failed' && !chat.attempt_id) return 'Could not start the chat.';
  if (chat.delivery === 'uncertain')
    return 'Delivery uncertain. Check history before sending again.';
  if (chat.delivery === 'refused') return 'The message was not delivered.';
  if (chat.delivery === 'acknowledged' && chat.outcome === 'failed')
    return 'Accepted, but the reply failed.';
  return 'The chat could not continue.';
}

// Display history and failures without inviting input in a read-only chat.
export function ChatNotice({
  chat,
  empty,
  archived,
}: {
  chat?: Chat;
  empty: boolean;
  archived: boolean;
}) {
  // A reopened handle can retain the previous turn's outcome without its diagnostic.
  const failed = chat?.status === 'failed' || !!chat?.error;
  const live = chat?.status === 'starting' || chat?.status === 'working';
  if (!empty && !failed) return null;
  return (
    <div className={empty ? 'sf-history sf-notice' : 'sf-notice'}>
      {chat && failed ? (
        <div role="alert" className="sf-failure">
          <strong>{failureSummary(chat)}</strong>
          {!archived &&
            !chat.can_send &&
            !chat.can_open &&
            !chat.stopping &&
            !chat.controls?.compacting &&
            ' Start a new chat to continue.'}
          {chat.error && (
            <details>
              <DisclosureSummary>Technical details</DisclosureSummary>
              <pre className="sf-plain-text">{chat.error}</pre>
            </details>
          )}
        </div>
      ) : archived ? (
        'No recorded events'
      ) : live ? null : (chat?.status === 'released' || chat?.status === 'ready') &&
        chat.outcome === 'stopped' ? (
        stoppedLabel
      ) : chat ? (
        <div className="sf-empty-chat">
          <span className="sf-empty-chat-icon">
            <EntityIcon kind="chat" size={18} />
          </span>
          <p>What would you like to work on?</p>
        </div>
      ) : (
        'No recorded events'
      )}
    </div>
  );
}
