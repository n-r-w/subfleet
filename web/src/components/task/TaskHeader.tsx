import { DeleteOutlined, EditOutlined, PlusOutlined, RollbackOutlined } from '@ant-design/icons';
import { Button, type MenuProps, Modal, Popover } from 'antd';
import {
  lazy,
  type ReactNode,
  type RefObject,
  Suspense,
  useCallback,
  useRef,
  useState,
} from 'react';
import type { Chat } from '../../api/types';
import type { TaskState } from '../../state/taskHistory';
import type { Workbench } from '../../state/useWorkbench';
import {
  abbreviateHomePath,
  detachedCheckoutLabel,
  stoppedChat,
  stoppedLabel,
} from '../../utils/format';
import { checkoutLaunchLabel, taskCheckoutLaunchPreset } from '../chats/checkoutLaunchPreset';
import { ConfirmItemDelete, deletePermanently } from '../chats/TaskLifecycleMenu';
import {
  canOfferWorktreeRemoval,
  itemHasActiveWork,
  type TaskLifecycle,
} from '../chats/useTaskLifecycle';
import { RenameChat, renameChatLabel } from '../composer/ManagedControls';
import { OpenInEditorButton } from '../editor/OpenInEditorButton';
import { useHeaderEditorMenu } from '../editor/OpenInEditorMenuItem';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import { DisclosureSummary } from '../ui/Disclosure';
import { ActiveSubagentCount, chatCallState, EntityIcon, WorktreeLabel } from '../ui/EntityIcon';
import {
  COMPACT_EDITOR_WIDTH,
  EDITOR_WIDE_MIN_WIDTH,
  ICON_ACTION_WIDTH,
  type PriorityAction,
  selectOverflowActions,
  useElementWidth,
  WIDE_EDITOR_WIDTH,
} from '../ui/useElementWidth';
import {
  ActionOverflowMenu,
  HEADER_NAVIGATION_WIDTH,
  IconButton,
  ViewHeader,
} from '../ui/ViewHeader';
import { WorkflowLabel } from '../ui/WorkflowBadge';
import { WorkStageBadge } from '../workstages/WorkStageBadge';

/** Workflow picker modal stays out of the startup bundle until opened from the header. */
const WorkflowPicker = lazy(() =>
  import('./WorkflowPicker').then((module) => ({ default: module.WorkflowPicker })),
);
/** Recovery title shown when the deferred WorkflowPicker chunk fails to load. */
const workflowPickerLoadError = 'Workflow picker could not be loaded.';

/** Fixed layout metrics used to budget inline chat header actions around the title slot. */
const TASK_HEADER_BASE_WIDTH = 28;
const TASK_HEADER_ICON_WIDTH = 22;
const TASK_HEADER_TITLE_MIN_WIDTH = 160;
const TASK_HEADER_RECOVER_WIDTH = 104;
const TASK_HEADER_PINNED_ICON_WIDTH = 32;
const TASK_HEADER_RESTORE_WIDTH = 86;
const TASK_HEADER_LIFECYCLE_DIVIDER_WIDTH = 13;

// Labels for terminal metadata and chat icon states.
const archivedLabel = 'Archived';
/** Explanation shown when a chat's worktree no longer exists. */
const removedWorktreeTitle = 'Worktree was removed';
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

/** Shared archive tray glyph used in both inline headers and compact overflow menus. */
const archiveIcon = (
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
);

// Resolves the terminal display once for metadata and the chat icon.
function terminalState({ chat, task }: TaskState) {
  if (task.archived) return { label: archivedLabel, tone: 'muted' };
  if (!chat) return undefined;
  if (chat.status === 'failed')
    return {
      label: chat.launch_failed || !chat.attempt_id ? launchFailedLabel : failedLabel,
      tone: 'red',
    };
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

// Uses a workflow's description when it names the external task more precisely.
function title({ task, sessions }: TaskState) {
  if (task.kind === 'managed') return task.title;
  if (task.workflow?.description) return task.workflow.description;
  if (sessions.length > 1 && sessions.some((s) => s.description === task.title))
    return task.workflow?.workflow_id || 'External session';
  return task.title;
}

// Displays task identity and actions available for an inspected snapshot.
export function TaskHeader({
  historyButtons,
  homePath,
  snapshot,
  work,
  current,
  confirmed,
  stop,
  lifecycle,
  recovery,
  findControl,
  checkout,
}: {
  homePath?: string;
  snapshot: TaskState;
  work: Workbench;
  current: boolean;
  confirmed: boolean;
  stop: ReactNode;
  lifecycle: TaskLifecycle;
  recovery: RefObject<HTMLButtonElement | null>;
  /** Checkout availability and Git facts shared with the timeline. */
  checkout: TaskState['task']['worktree'];
  /** History when this view owns the central header. */
  historyButtons?: ReactNode;
  /** Optional full-history find trigger in the context group. */
  findControl?: ReactNode;
}) {
  const { task, chat } = snapshot;
  const observedTask = checkout === task.worktree ? task : { ...task, worktree: checkout };
  const [workflowOpen, setWorkflowOpen] = useState(false);
  const [workflowOwner, setWorkflowOwner] = useState(task.id);
  const [renameRequested, setRenameRequested] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const closeOverflow = useRef<(() => void) | null>(null);
  const [headerRef, headerWidth] = useElementWidth<HTMLElement>();
  if (workflowOwner !== task.id) {
    setWorkflowOwner(task.id);
    setWorkflowOpen(false);
    setRenameRequested(false);
    setDeleting(false);
  }
  const clearLocalRename = useCallback(() => setRenameRequested(false), []);
  const terminal = terminalState(snapshot);
  const state = iconState(snapshot, terminal);
  const canRecover =
    confirmed &&
    !task.archived &&
    !checkout?.removed &&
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
  const linked = checkout?.is_linked ? checkout : undefined;
  const branchLabel = linked?.branch || detachedCheckoutLabel;
  const preset = taskCheckoutLaunchPreset(observedTask);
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
  const editorMenu = useHeaderEditorMenu({
    absPath: workspace,
    isDir: true,
    disabled: Boolean(checkout?.removed),
    disabledReason: removedWorktreeTitle,
    onAction: () => closeOverflow.current?.(),
  });
  const restoreButton = confirmed && task.archived && (
    <Button
      size="small"
      type="primary"
      icon={<RollbackOutlined />}
      aria-label={task.kind === 'managed' ? restoreChatLabel : restoreSessionLabel}
      onClick={() => void lifecycle.restore(observedTask)}
    >
      {restoreLabel}
    </Button>
  );
  // Partition secondary chat tools and lifecycle actions by priority against the live header width.
  const editorWidth =
    headerWidth >= EDITOR_WIDE_MIN_WIDTH || headerWidth === 0
      ? WIDE_EDITOR_WIDTH
      : COMPACT_EDITOR_WIDTH;
  const priorityActions: PriorityAction[] = [];
  if (editorMenu.item) priorityActions.push({ key: 'editor', width: editorWidth });
  if (confirmed && preset) priorityActions.push({ key: 'launch', width: ICON_ACTION_WIDTH });
  if (workflowAvailable) priorityActions.push({ key: 'workflow', width: ICON_ACTION_WIDTH });
  if (confirmed && !task.archived) {
    priorityActions.push({ key: 'archive', width: ICON_ACTION_WIDTH });
  }
  if (confirmed) priorityActions.push({ key: 'delete', width: ICON_ACTION_WIDTH });
  const reservedHeaderWidth =
    TASK_HEADER_BASE_WIDTH +
    (historyButtons ? HEADER_NAVIGATION_WIDTH : 0) +
    TASK_HEADER_ICON_WIDTH +
    TASK_HEADER_TITLE_MIN_WIDTH +
    (canRecover ? TASK_HEADER_RECOVER_WIDTH : 0) +
    (stopAction ? TASK_HEADER_PINNED_ICON_WIDTH : 0) +
    (findControl ? TASK_HEADER_PINNED_ICON_WIDTH : 0) +
    (restoreButton ? TASK_HEADER_RESTORE_WIDTH : 0) +
    (confirmed ? TASK_HEADER_LIFECYCLE_DIVIDER_WIDTH : 0);
  const overflowKeys = selectOverflowActions(headerWidth, reservedHeaderWidth, priorityActions);
  const hasOverflow = overflowKeys.size > 0;
  const deleteInOverflow = overflowKeys.has('delete');
  const needsDeleteModal = itemHasActiveWork(observedTask) || canOfferWorktreeRemoval(observedTask);
  if (deleting && (!deleteInOverflow || needsDeleteModal)) setDeleting(false);
  const confirmDeleteOpen = deleteInOverflow && deleting && !needsDeleteModal;
  const overflowItems: NonNullable<MenuProps['items']> = [];
  if (hasOverflow && confirmed && chat && !task.archived) {
    overflowItems.push({
      key: 'rename',
      icon: <EditOutlined aria-hidden />,
      label: renameChatLabel,
      disabled: !current || !work.enabled,
      onClick: () => setRenameRequested(true),
    });
  }
  if (overflowKeys.has('editor') && editorMenu.item) overflowItems.push(editorMenu.item);
  if (overflowKeys.has('launch') && confirmed && preset) {
    overflowItems.push({
      key: 'launch',
      icon: <PlusOutlined aria-hidden />,
      label: checkoutLaunchLabel(preset),
      disabled: !work.live,
      'data-testid': 'chat-header-launch',
      onClick: () => work.setLaunchPreset(preset),
    });
  }
  if (overflowKeys.has('workflow') && workflowAvailable) {
    overflowItems.push({
      key: 'workflow',
      icon: <EntityIcon kind="workflow" size={14} />,
      label: chooseWorkflowLabel,
      disabled: workflowDisabled,
      onClick: () => setWorkflowOpen(true),
    });
  }
  if (overflowKeys.has('archive') && confirmed && !task.archived) {
    overflowItems.push({
      key: 'archive',
      icon: archiveIcon,
      label: archiveLabel,
      onClick: () => void lifecycle.item('archiveTask', observedTask),
    });
  }
  if (deleteInOverflow && confirmed) {
    if (overflowItems.length > 0) overflowItems.push({ type: 'divider' });
    overflowItems.push({
      key: 'delete',
      icon: <DeleteOutlined aria-hidden />,
      label: deletePermanently,
      danger: true,
      onClick: () => {
        if (needsDeleteModal) void lifecycle.item('deleteTask', observedTask);
        else setDeleting(true);
      },
    });
  }
  const deleteButton = (
    <IconButton
      tone="quiet-danger"
      icon={<DeleteOutlined />}
      label={deletePermanently}
      onClick={needsDeleteModal ? () => void lifecycle.item('deleteTask', observedTask) : undefined}
    />
  );
  const showInlineEditor = Boolean(editorMenu.item) && !overflowKeys.has('editor');
  const showInlineLaunch = confirmed && Boolean(preset) && !overflowKeys.has('launch');
  const showInlineWorkflow = confirmed && Boolean(workflowButton) && !overflowKeys.has('workflow');
  const showInlineArchive = confirmed && !task.archived && !overflowKeys.has('archive');
  const showInlineDelete = confirmed && !deleteInOverflow;
  const contextTools =
    canRecover ||
    stopAction ||
    showInlineEditor ||
    findControl ||
    showInlineLaunch ||
    showInlineWorkflow ? (
      <>
        {canRecover && (
          <Button
            ref={recovery}
            size="small"
            type="primary"
            disabled={!current || !work.enabled || work.blocksOpen(task.id)}
            onClick={() => void work.run({ kind: 'open', task: task.id })}
          >
            {chat.launch_failed || !chat.attempt_id ? retryLaunchLabel : resumeLabel}
          </Button>
        )}
        {stopAction}
        {showInlineEditor && (
          <OpenInEditorButton
            absPath={workspace}
            isDir
            disabled={Boolean(checkout?.removed)}
            disabledTitle={removedWorktreeTitle}
          />
        )}
        {findControl}
        {showInlineLaunch && preset && (
          <IconButton
            icon={<PlusOutlined />}
            label={checkoutLaunchLabel(preset)}
            data-testid="chat-header-launch"
            disabled={!work.live}
            onClick={() => work.setLaunchPreset(preset)}
          />
        )}
        {showInlineWorkflow && workflowButton}
      </>
    ) : undefined;
  const lifecycleTools =
    restoreButton || showInlineArchive || showInlineDelete || overflowItems.length > 0 ? (
      <>
        {restoreButton}
        {showInlineArchive && (
          <IconButton
            icon={archiveIcon}
            label={archiveLabel}
            onClick={() => void lifecycle.item('archiveTask', observedTask)}
          />
        )}
        {showInlineDelete &&
          (needsDeleteModal ? (
            deleteButton
          ) : (
            <ConfirmItemDelete task={observedTask} lifecycle={lifecycle} placement="bottomRight">
              {deleteButton}
            </ConfirmItemDelete>
          ))}
        {overflowItems.length > 0 && (
          <ActionOverflowMenu
            closeRef={closeOverflow}
            suppressOpen={confirmDeleteOpen}
            items={overflowItems}
            wrapTrigger={
              deleteInOverflow && confirmed && !needsDeleteModal
                ? (trigger) => (
                    <ConfirmItemDelete
                      task={observedTask}
                      lifecycle={lifecycle}
                      placement="bottomRight"
                      open={confirmDeleteOpen}
                      onOpenChange={(next) => {
                        if (!next) setDeleting(false);
                      }}
                    >
                      {trigger}
                    </ConfirmItemDelete>
                  )
                : undefined
            }
          />
        )}
      </>
    ) : undefined;
  return (
    <>
      <ViewHeader
        historyButtons={historyButtons}
        headerRef={headerRef}
        className="sf-task-head sf-editor-header"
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
              requestRename={renameRequested ? clearLocalRename : lifecycle.rename}
              work={work}
              current={current}
              hideTrigger={hasOverflow}
            />
          ) : (
            <strong title={name}>{untitled ? 'New chat' : name}</strong>
          )
        }
        tools={contextTools}
        lifecycle={lifecycleTools}
        metadata={
          <>
            <div className="sf-task-meta" title={workspace}>
              {task.work_stage && <WorkStageBadge stage={task.work_stage} />}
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
                    <WorktreeLabel>
                      {linked.removed ? <del>{branchLabel}</del> : branchLabel}
                    </WorktreeLabel>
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
              <ChunkErrorBoundary
                errorTitle={workflowPickerLoadError}
                wrapFallback={(content) => (
                  <Modal
                    open
                    title={chooseWorkflowLabel}
                    footer={null}
                    width={440}
                    onCancel={() => setWorkflowOpen(false)}
                  >
                    {content}
                  </Modal>
                )}
              >
                <Suspense fallback={null}>
                  <WorkflowPicker
                    id={task.id}
                    work={work}
                    disabled={workflowDisabled}
                    active={root}
                    close={() => setWorkflowOpen(false)}
                  />
                </Suspense>
              </ChunkErrorBoundary>
            )}
          </>
        }
      />
      {editorMenu.modal}
    </>
  );
}

function failureSummary(chat: Chat) {
  if (chat.status === 'failed' && (chat.launch_failed || !chat.attempt_id))
    return 'Could not start the chat.';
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
  removed,
  messageOwned,
}: {
  chat?: Chat;
  empty: boolean;
  /** Whether the delivery exception is shown on its outgoing message. */
  messageOwned?: boolean;
  archived: boolean;
  /** Whether the chat's checkout is currently missing or removed, making history read-only. */
  removed?: boolean;
}) {
  // A reopened handle can retain the previous turn's outcome without its diagnostic.
  const failed = !messageOwned && (chat?.status === 'failed' || !!chat?.error);
  const live = chat?.status === 'starting' || chat?.status === 'working';
  if (!empty && !failed) return null;
  return (
    <div className={empty ? 'sf-history sf-notice' : 'sf-notice'}>
      {chat && failed ? (
        <div role="alert" className="sf-failure">
          <strong>{failureSummary(chat)}</strong>
          {!archived &&
            !removed &&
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
      ) : archived || removed ? (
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
