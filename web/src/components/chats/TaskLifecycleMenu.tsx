import {
  CopyOutlined,
  DeleteOutlined,
  EditOutlined,
  FlagOutlined,
  InboxOutlined,
  LinkOutlined,
  MoreOutlined,
  PlusOutlined,
  ReloadOutlined,
  RightOutlined,
  SearchOutlined,
  SettingOutlined,
  UndoOutlined,
} from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { type MenuProps, Modal, Popconfirm, Popover } from 'antd';
import { lazy, type ReactElement, Suspense, useRef, useState } from 'react';
import type { TaskCard } from '../../api/types';
import { useManualRead } from '../../state/readFeedback';
import type { LaunchPreset } from '../../state/useWorkbench';
import { isEditorMenuKey, useOpenInEditorMenuItem } from '../editor/OpenInEditorMenuItem';
import { COPY_REFERENCE } from '../memory/referenceLabels';
import { RowDropdown, useRowMenu } from '../ui/ActionRow';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import { IconButton } from '../ui/ViewHeader';
import { SET_STAGE_LABEL } from '../workstages/workStageMeta';
import { checkoutLaunchLabel, taskCheckoutLaunchPreset } from './checkoutLaunchPreset';
import menuStyles from './TaskLifecycleMenu.module.css';
import {
  canOfferWorktreeRemoval,
  itemHasActiveWork,
  type LifecycleProject,
  managedWorktreesBlock,
  projectSummaryQuery,
  requiresEmptyProject,
  requiresStop,
  type TaskLifecycle,
  taskRemovableWorktree,
} from './useTaskLifecycle';

/** Empty-archive confirmation copy and formatters. */
const EMPTY_ARCHIVE_TITLE = 'Empty archive?';
const EMPTY_ARCHIVE_BUTTON = 'Empty archive';

/** Formats the destructive confirmation message for a group-scoped Empty archive action. */
function formatScopedEmptyArchive(count: number, scopeLabel: string) {
  return `Delete ${count} archived ${count === 1 ? 'chat' : 'chats'} in ${scopeLabel} permanently? Active items and archived chats outside ${scopeLabel} are unaffected.`;
}

/** Formats the destructive confirmation message for an unscoped Empty archive action. */
function formatGlobalEmptyArchive(count: number) {
  return `Permanently delete all ${count} archived items. Active items are unaffected.`;
}

/** Worktree delete modal stays out of the startup bundle until a worktree deletion opens it. */
const DeleteTaskWorktreeModal = lazy(() =>
  import('./DeleteTaskWorktreeModal').then((module) => ({
    default: module.DeleteTaskWorktreeModal,
  })),
);
/** Stage assignment controls stay out of the startup bundle until Set stage is opened. */
const TaskStageSubmenu = lazy(() =>
  import('../workstages/StagePickerPopover').then((module) => ({
    default: module.TaskStageSubmenu,
  })),
);
const TaskStagePopoverPanel = lazy(() =>
  import('../workstages/StagePickerPopover').then((module) => ({
    default: module.TaskStagePopoverPanel,
  })),
);
/** Identifies the submenu portal that owns the nested stage picker's visibility. */
const STAGE_SUBMENU_CLASS = 'sf-stage-submenu-popup';
/** Fallback status shown briefly while the deferred stage picker chunk loads. */
const LOADING_STAGES = 'Loading stages…';
/** Recovery title shown when the deferred stage picker chunk fails to load. */
const STAGE_PICKER_LOAD_ERROR = 'Stage picker could not be loaded.';
/** Recovery title shown when the deferred DeleteTaskWorktreeModal chunk fails to load. */
const worktreeDeleteLoadError = 'Worktree delete dialog could not be loaded.';

// Shared destructive action label for all lifecycle surfaces.
export const deletePermanently = 'Delete permanently';

// Clarifies that lifecycle deletion only affects Subfleet's own data.
const repositoryAssurance = 'Repository files and local changes on disk will not be affected.';

// Local count and sentence formatters for lifecycle confirmation copy.
const formatActiveSubagents = (count: number) =>
  `${count} active ${count === 1 ? 'subagent' : 'subagents'}`;
const formatRunningChats = (count: number) => `${count} running ${count === 1 ? 'chat' : 'chats'}`;
const formatStopFirstMessage = (detail: string) =>
  `Active managed chats and Subfleet subagents will be stopped first${detail}.`;

// Inline deletion confirmation anchored to a sidebar row or header button.
export function ConfirmItemDelete({
  task,
  open,
  onOpenChange,
  lifecycle,
  placement,
  children,
}: {
  task: TaskCard;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  lifecycle: TaskLifecycle;
  placement?: 'bottomRight';
  children: ReactElement;
}) {
  const [uncontrolled, setUncontrolled] = useState(false);
  const visible = open ?? uncontrolled;
  const anchor = useRef<HTMLSpanElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  const cancelProps = { autoFocus: true, ref: cancel };
  const change = onOpenChange ?? setUncontrolled;
  usePopconfirmEscape(visible, () => {
    change(false);
    anchor.current?.querySelector('button')?.focus();
  });
  return (
    <span ref={anchor} className="sf-confirm-anchor" data-open={visible || undefined}>
      <Popconfirm
        trigger="click"
        placement={placement}
        open={visible}
        afterOpenChange={(next) => {
          // AntD retains the portal on reopen, so focus after it becomes visible.
          if (next) cancel.current?.focus();
        }}
        onOpenChange={change}
        title={`Delete “${task.title}” permanently?`}
        description={`Subfleet history will be removed permanently. ${repositoryAssurance}`}
        okText={deletePermanently}
        okButtonProps={{ danger: true }}
        cancelButtonProps={cancelProps}
        onConfirm={() => lifecycle.item('deleteTask', task)}
      >
        {children}
      </Popconfirm>
    </span>
  );
}

/** Project registry menu actions. */
const SEARCH_HISTORY = 'Search history';
const PROJECT_SETTINGS = 'Project settings';
const REMOVE_PROJECT = 'Remove project';
const DELETE_PROJECT = 'Delete project permanently';

// The same action targets the absolute directory of the originating row.
const COPY_PATH = { key: 'copy-path', label: 'Copy path', icon: <CopyOutlined aria-hidden /> };

/** Copies the locator of the originating conversation. */
const COPY_MEMORY_REF = {
  key: 'copy-reference',
  label: COPY_REFERENCE,
  icon: <LinkOutlined aria-hidden />,
};

/** Identifies stage assignment for either trigger and the nested menu state. */
const STAGE_KEY = 'set-stage';

// Overflow item actions for the sidebar.
export function TaskLifecycleMenu({
  task,
  lifecycle,
  onNewInCheckout,
  onCopyPath,
  onCopyReference,
}: {
  /** Copies an absolute host path. */
  onCopyPath: (path: string) => void;
  /** Copies the conversation's memory reference. */
  onCopyReference: (reference: string) => void;
  /** Task represented by the originating sidebar card. */
  task: TaskCard;
  /** Existing chat actions. */
  lifecycle: TaskLifecycle;
  /** Opens the launcher at the current checkout. */
  onNewInCheckout?: (preset: LaunchPreset) => void;
}) {
  const { open, setOpen, point } = useRowMenu();
  const [deleting, setDeleting] = useState(false);
  const [pickingStage, setPickingStage] = useState(false);
  const actions = useRef<HTMLDivElement>(null);
  const stageAnchor = useRef<HTMLSpanElement>(null);
  const [stageMenuOpen, setStageMenuOpen] = useState(false);
  const stagePopoverOpen = !task.archived && pickingStage;

  function dismissStagePopover() {
    setPickingStage(false);
    stageAnchor.current?.querySelector('button')?.focus();
  }

  usePopconfirmEscape(stagePopoverOpen, dismissStagePopover);

  function dismissStageMenu() {
    setOpen(false);
    actions.current?.querySelector('button')?.focus({ preventScroll: true });
  }

  const items: MenuProps['items'] = [];
  const linked = task.worktree?.is_linked;
  const checkout =
    task.project.is_git && (!linked || task.worktree?.id)
      ? taskCheckoutLaunchPreset(task)
      : undefined;
  if (checkout && onNewInCheckout)
    items.push({
      key: 'launch',
      icon: <PlusOutlined aria-hidden />,
      label: checkoutLaunchLabel(checkout),
      'data-testid': 'chat-menu-launch',
    });
  const path = task.physical_cwd || task.cwd;
  if (path) items.push(COPY_PATH);
  const openInEditor = useOpenInEditorMenuItem({
    absPath: task.worktree?.removed ? undefined : path,
    isDir: true,
    onAction: () => setOpen(false),
  });
  if (openInEditor) items.push(openInEditor);
  const memoryRef = task.memory_ref;
  if (memoryRef) items.push(COPY_MEMORY_REF);
  if (!task.archived && task.kind === 'managed')
    items.push({ key: 'rename', icon: <EditOutlined aria-hidden />, label: 'Rename' });
  if (!task.archived) {
    const stage = { key: STAGE_KEY, icon: <FlagOutlined aria-hidden />, label: SET_STAGE_LABEL };
    // Use the submenu's own anchor and overflow handling, not another floating popover.
    const picker = point && stageMenuOpen && (
      <ChunkErrorBoundary errorTitle={STAGE_PICKER_LOAD_ERROR}>
        <Suspense
          fallback={
            <div className="sf-stage-feedback" role="status">
              {LOADING_STAGES}
            </div>
          }
        >
          <TaskStageSubmenu
            taskId={task.id}
            currentId={task.work_stage?.id}
            onDismiss={dismissStageMenu}
          />
        </Suspense>
      </ChunkErrorBoundary>
    );
    items.push(
      point
        ? {
            ...stage,
            popupClassName: STAGE_SUBMENU_CLASS,
            popupOffset: [5, 0],
            children: [{ type: 'group', label: picker }],
          }
        : stage,
    );
  }
  items.push({
    key: 'lifecycle',
    icon: task.archived ? <UndoOutlined aria-hidden /> : <InboxOutlined aria-hidden />,
    label: task.archived ? 'Restore' : 'Archive',
  });
  items.push({ type: 'divider' });
  items.push({
    key: 'delete',
    icon: <DeleteOutlined aria-hidden />,
    label: deletePermanently,
    danger: true,
  });
  return (
    <div
      ref={actions}
      className="sf-card-actions sf-nested-actions"
      data-open={open || deleting || pickingStage || undefined}
    >
      <Popover
        open={stagePopoverOpen}
        trigger="click"
        placement="bottomLeft"
        align={{ overflow: { shiftX: true, adjustY: true } }}
        classNames={{ root: 'sf-stage-popover', container: 'sf-stage-picker' }}
        destroyOnHidden
        onOpenChange={(next) => {
          if (!next && stagePopoverOpen) dismissStagePopover();
        }}
        content={
          stagePopoverOpen && (
            <ChunkErrorBoundary errorTitle={STAGE_PICKER_LOAD_ERROR}>
              <Suspense
                fallback={
                  <div className="sf-stage-feedback" role="status">
                    {LOADING_STAGES}
                  </div>
                }
              >
                <TaskStagePopoverPanel
                  taskId={task.id}
                  currentId={task.work_stage?.id}
                  onDismiss={dismissStagePopover}
                />
              </Suspense>
            </ChunkErrorBoundary>
          )
        }
      >
        <span className="sf-stage-anchor" ref={stageAnchor}>
          <ConfirmItemDelete
            task={task}
            lifecycle={lifecycle}
            open={deleting}
            onOpenChange={(next) => {
              if (!next) setDeleting(false);
            }}
          >
            <RowDropdown
              autoFocus
              disabled={deleting}
              onOpenChange={(next) => {
                if (!pickingStage) setOpen(next);
              }}
              menu={{
                items,
                triggerSubMenuAction: 'click',
                expandIcon: (
                  <span aria-hidden>
                    <RightOutlined />
                  </span>
                ),
                // AntD retains closed submenus. Unmount the picker to reset filtering and focus.
                onOpenChange: (keys) => setStageMenuOpen(keys.includes(STAGE_KEY)),
                onClick: ({ key }) => {
                  if (isEditorMenuKey(key)) return;
                  setOpen(false);
                  if (key === STAGE_KEY) setPickingStage(true);
                  else if (key === COPY_PATH.key) {
                    if (path) onCopyPath(path);
                  } else if (key === COPY_MEMORY_REF.key && memoryRef) onCopyReference(memoryRef);
                  else if (key === 'launch' && checkout) onNewInCheckout?.(checkout);
                  else if (key === 'rename') lifecycle.requestRename(task.id);
                  else if (key === 'lifecycle') {
                    if (task.archived) void lifecycle.restore(task);
                    else void lifecycle.item('archiveTask', task);
                  } else if (key === 'delete') {
                    if (itemHasActiveWork(task) || canOfferWorktreeRemoval(task))
                      void lifecycle.item('deleteTask', task);
                    else setDeleting(true);
                  }
                },
              }}
            >
              <IconButton
                icon={<MoreOutlined />}
                label={`Actions for ${task.title}`}
                onContextMenu={() => {
                  // A secondary click on the trigger itself is not an outside click for its popovers.
                  setPickingStage(false);
                  setDeleting(false);
                }}
                aria-haspopup={pickingStage ? 'dialog' : 'menu'}
                aria-expanded={open || pickingStage}
              />
            </RowDropdown>
          </ConfirmItemDelete>
        </span>
      </Popover>
    </div>
  );
}

// Project-wide commands operate on the canonical key, regardless of rendered rows.
export function ProjectLifecycleMenu({
  project,
  archived,
  lifecycle,
  onOpenSettings,
  onSearchHistory,
  onCopyPath,
}: {
  /** Copies an absolute host path. */
  onCopyPath: (path: string) => void;
  /** Authoritative canonical project identity and visible name. */
  project: LifecycleProject;
  /** Whether these actions are scoped to Archive. */
  archived: boolean;
  /** Existing project lifecycle actions. */
  lifecycle: TaskLifecycle;
  /** Opens settings for the project. */
  onOpenSettings?: (project: LifecycleProject) => void;
  /** Opens global history search scoped directly to this project. */
  onSearchHistory?: (project: LifecycleProject, trigger: HTMLElement | null) => void;
}) {
  const { open, setOpen } = useRowMenu();
  const trigger = useRef<HTMLButtonElement>(null);
  const summary = useQuery({
    ...projectSummaryQuery(project.key),
    staleTime: 0,
    enabled: open && !archived,
  });
  const manual = useManualRead(summary.refetch);
  const active = summary.data?.active_count ?? 0;
  const archivedCount = summary.data?.archived_count ?? 0;
  const managed = summary.data?.managed_worktrees_count ?? 0;
  const items: MenuProps['items'] = [];
  if (onSearchHistory && !project.memory_excluded)
    items.push({ key: 'search', icon: <SearchOutlined aria-hidden />, label: SEARCH_HISTORY });
  if (project.path) items.push(COPY_PATH);
  const openInEditor = useOpenInEditorMenuItem({
    absPath: project.path,
    isDir: true,
    onAction: () => setOpen(false),
  });
  if (openInEditor) items.push(openInEditor);
  if (onOpenSettings && !archived && project.registered)
    items.push({ key: 'settings', icon: <SettingOutlined aria-hidden />, label: PROJECT_SETTINGS });
  if (archived) {
    items.push(
      { key: 'restore', icon: <UndoOutlined aria-hidden />, label: 'Restore project' },
      { type: 'divider' },
      {
        key: 'delete',
        icon: <DeleteOutlined aria-hidden />,
        label: 'Delete archived',
        danger: true,
      },
    );
  } else if (summary.isError) {
    items.push({
      key: 'retry',
      icon: <ReloadOutlined aria-hidden />,
      label: (
        <span className={menuStyles.menuDetail}>
          Retry project actions{summary.error === manual.failure && `: ${summary.error.message}`}
        </span>
      ),
    });
  } else if (!summary.data) {
    items.push({ key: 'loading', label: 'Loading project actions…', disabled: true });
  } else {
    if (active > 0)
      items.push({ key: 'archive', icon: <InboxOutlined aria-hidden />, label: 'Archive project' });
    if (items.length) items.push({ type: 'divider' });
    items.push({
      key: 'delete',
      icon: <DeleteOutlined aria-hidden />,
      label: (
        <span className={menuStyles.menuDetail}>
          {active || archivedCount ? DELETE_PROJECT : REMOVE_PROJECT}
          {managed > 0 && <small>{managedWorktreesBlock(managed)}</small>}
        </span>
      ),
      disabled: managed > 0,
      danger: true,
    });
  }
  return (
    <RowDropdown
      autoFocus
      onOpenChange={setOpen}
      menu={{
        items,
        onClick: ({ key }) => {
          if (key === 'retry') {
            void manual.refresh();
            return;
          }
          setOpen(false);
          switch (key) {
            case 'search':
              onSearchHistory?.(project, trigger.current);
              break;
            case COPY_PATH.key:
              if (project.path) onCopyPath(project.path);
              break;
            case 'settings':
              onOpenSettings?.(project);
              break;
            case 'restore':
              void lifecycle.restore(project);
              break;
            case 'archive':
              void lifecycle.projectAction('archiveProject', project);
              break;
            case 'delete':
              void lifecycle.projectAction('deleteProject', project, archived ? 'archived' : 'all');
              break;
          }
        },
      }}
    >
      <IconButton
        ref={trigger}
        icon={<MoreOutlined />}
        label={`Actions for ${project.name}`}
        aria-haspopup="menu"
        aria-expanded={open}
        data-open={open || undefined}
      />
    </RowDropdown>
  );
}

// Shell-owned modal: removing or collapsing its originating row doesn't lose confirmation state.
export function LifecycleModal({
  lifecycle,
  homePath,
}: {
  lifecycle: TaskLifecycle;
  /** Home directory for abbreviating worktree paths in delete confirmations. */
  homePath?: string;
}) {
  const { confirmation: action, busy, cancel, confirm } = lifecycle;
  if (!action) return null;
  const archived = action.kind === 'archiveTask' || action.kind === 'archiveProject';
  const counts =
    action.kind === 'empty' ||
    action.kind === 'worktreeRemovalFailed' ||
    action.kind === 'worktreeBranchWarning'
      ? undefined
      : action.counts;
  const stopping = requiresStop(action);
  const activeSubagents =
    counts?.active_subagents ?? ('task' in action ? action.task.active_count : 0);
  const agentCount = formatActiveSubagents(activeSubagents);
  const stopCounts = counts
    ? `: ${formatRunningChats(counts.running_chats)} and ${agentCount}`
    : activeSubagents > 0
      ? `: ${agentCount}`
      : '';
  const external =
    counts?.external_active_sessions ??
    (stopping && 'task' in action && action.task.kind === 'external' ? 1 : 0);
  const removableWorktree =
    action.kind === 'deleteTask' ? taskRemovableWorktree(action.task) : undefined;
  if (
    action.kind === 'worktreeRemovalFailed' ||
    action.kind === 'worktreeBranchWarning' ||
    removableWorktree
  ) {
    return (
      <ChunkErrorBoundary
        errorTitle={worktreeDeleteLoadError}
        wrapFallback={(content) => (
          <Modal open title={deletePermanently} footer={null} width={440} onCancel={cancel}>
            {content}
          </Modal>
        )}
      >
        <Suspense fallback={null}>
          <DeleteTaskWorktreeModal
            lifecycle={lifecycle}
            worktree={removableWorktree}
            stopping={stopping}
            stopMessage={formatStopFirstMessage(stopCounts)}
            externalCount={external}
            homePath={homePath}
          />
        </Suspense>
      </ChunkErrorBoundary>
    );
  }
  const name =
    'task' in action ? action.task.title : 'summary' in action ? action.summary.project.name : '';
  let button = stopping ? (archived ? 'Stop & Archive' : 'Stop & Delete') : deletePermanently;
  let title = `${archived ? 'Archive' : 'Delete'} “${name}”${archived ? '' : ' permanently'}?`;
  let scope: string | undefined;
  if (action.kind === 'empty') {
    title = EMPTY_ARCHIVE_TITLE;
    button = EMPTY_ARCHIVE_BUTTON;
    scope =
      action.groups.length > 0
        ? formatScopedEmptyArchive(action.count, action.fullScopeLabel)
        : formatGlobalEmptyArchive(action.count);
  } else if (action.kind === 'archiveProject') {
    scope = `${action.summary.active_count} active items will move to Archive.`;
  } else if (action.kind === 'deleteProject') {
    const { active_count: active, archived_count: archive } = action.summary;
    if (action.scope === 'archived') {
      title = `Delete archived items in “${name}”?`;
      button = 'Delete archived';
      scope = `Permanently delete ${archive} archived items. Active items in this project are unaffected.`;
    } else {
      if (requiresEmptyProject(action)) {
        title = `Remove “${name}”?`;
        button = REMOVE_PROJECT;
      } else {
        if (!stopping) button = DELETE_PROJECT;
        scope = `${active + archive} total items (${active} active, ${archive} archived).`;
      }
    }
  }
  const blocked =
    action.kind === 'deleteProject' && action.scope === 'all'
      ? action.summary.managed_worktrees_count
      : 0;
  return (
    <Modal
      open
      title={title}
      classNames={{ body: 'sf-lifecycle-confirmation' }}
      okText={button}
      okButtonProps={{ danger: !archived, disabled: blocked > 0 }}
      confirmLoading={busy}
      cancelButtonProps={{ disabled: busy }}
      keyboard={!busy}
      mask={{ closable: !busy }}
      onCancel={cancel}
      onOk={() => confirm()}
    >
      {scope && <p>{scope}</p>}
      {blocked > 0 && <p>{managedWorktreesBlock(blocked)}</p>}
      {stopping && <p>{formatStopFirstMessage(stopCounts)}</p>}
      {external > 0 && <p>External CLI processes will not be closed by Subfleet.</p>}
      {!archived && button !== REMOVE_PROJECT && (
        <p>Subfleet history will be removed permanently.</p>
      )}
      <p>{repositoryAssurance}</p>
    </Modal>
  );
}
