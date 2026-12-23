import { EllipsisOutlined } from '@ant-design/icons';
import { Dropdown, type MenuProps, Modal, Popconfirm } from 'antd';
import { type ReactElement, useRef, useState } from 'react';
import type { TaskCard } from '../api/types';
import { IconButton } from './ui/ViewHeader';
import { usePopconfirmEscape } from './usePopconfirmEscape';
import {
  itemHasActiveWork,
  type LifecycleProject,
  requiresStop,
  type TaskLifecycle,
} from './useTaskLifecycle';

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

// Overflow item actions for the sidebar.
export function TaskLifecycleMenu({
  task,
  lifecycle,
}: {
  task: TaskCard;
  lifecycle: TaskLifecycle;
}) {
  const [open, setOpen] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const items: MenuProps['items'] = [];
  if (!task.archived && task.kind === 'managed') items.push({ key: 'rename', label: 'Rename' });
  items.push({ key: 'lifecycle', label: task.archived ? 'Restore' : 'Archive' });
  items.push({ type: 'divider' });
  items.push({ key: 'delete', label: deletePermanently, danger: true });
  return (
    <div className="sf-card-actions" data-open={open || deleting || undefined}>
      <ConfirmItemDelete
        task={task}
        lifecycle={lifecycle}
        open={deleting}
        onOpenChange={(next) => {
          if (!next) setDeleting(false);
        }}
      >
        <Dropdown
          trigger={['click']}
          autoFocus
          disabled={deleting}
          open={open}
          onOpenChange={setOpen}
          menu={{
            items,
            onClick: ({ key }) => {
              setOpen(false);
              if (key === 'rename') lifecycle.requestRename(task.id);
              else if (key === 'lifecycle') {
                if (task.archived) void lifecycle.restore(task);
                else void lifecycle.item('archiveTask', task);
              } else if (itemHasActiveWork(task)) void lifecycle.item('deleteTask', task);
              else setDeleting(true);
            },
          }}
        >
          <IconButton
            icon={<EllipsisOutlined />}
            label={`Actions for ${task.title}`}
            aria-haspopup="menu"
            aria-expanded={open}
          />
        </Dropdown>
      </ConfirmItemDelete>
    </div>
  );
}

// Project-wide commands operate on the canonical key, regardless of rendered rows.
export function ProjectLifecycleMenu({
  project,
  archived,
  lifecycle,
}: {
  project: LifecycleProject;
  archived: boolean;
  lifecycle: TaskLifecycle;
}) {
  const [open, setOpen] = useState(false);
  const items: MenuProps['items'] = archived
    ? [
        { key: 'restore', label: 'Restore project' },
        { key: 'delete', label: 'Delete archived', danger: true },
      ]
    : [
        { key: 'archive', label: 'Archive project' },
        { key: 'delete', label: 'Delete project permanently', danger: true },
      ];
  return (
    <Dropdown
      autoFocus
      trigger={['click']}
      open={open}
      onOpenChange={setOpen}
      menu={{
        items,
        onClick: ({ key }) => {
          setOpen(false);
          if (key === 'restore') void lifecycle.restore(project);
          else if (key === 'archive') void lifecycle.projectAction('archiveProject', project);
          else
            void lifecycle.projectAction('deleteProject', project, archived ? 'archived' : 'all');
        },
      }}
    >
      <IconButton
        icon={<EllipsisOutlined />}
        label={`Actions for ${project.name}`}
        aria-haspopup="menu"
        aria-expanded={open}
        data-open={open || undefined}
      />
    </Dropdown>
  );
}

// Shell-owned modal: removing or collapsing its originating row doesn't lose confirmation state.
export function LifecycleModal({ lifecycle }: { lifecycle: TaskLifecycle }) {
  const { confirmation: action, busy, cancel, confirm } = lifecycle;
  if (!action) return null;
  const archived = action.kind === 'archiveTask' || action.kind === 'archiveProject';
  const counts = action.kind === 'empty' ? undefined : action.counts;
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
  const name =
    'task' in action ? action.task.title : 'summary' in action ? action.summary.project.name : '';
  let button = stopping ? (archived ? 'Stop & Archive' : 'Stop & Delete') : deletePermanently;
  let title = `${archived ? 'Archive' : 'Delete'} “${name}”${archived ? '' : ' permanently'}?`;
  let scope: string | undefined;
  if (action.kind === 'empty') {
    title = 'Empty archive?';
    button = 'Empty archive';
    scope = `Permanently delete all ${action.count} archived items. Active items are unaffected.`;
  } else if (action.kind === 'archiveProject') {
    scope = `${action.summary.active_count} active items will move to Archive.`;
  } else if (action.kind === 'deleteProject') {
    const { active_count: active, archived_count: archive } = action.summary;
    if (action.scope === 'archived') {
      title = `Delete archived items in “${name}”?`;
      button = 'Delete archived';
      scope = `Permanently delete ${archive} archived items. Active items in this project are unaffected.`;
    } else {
      if (!stopping) button = 'Delete project permanently';
      scope = `${active + archive} total items (${active} active, ${archive} archived).`;
    }
  }
  return (
    <Modal
      open
      title={title}
      classNames={{ body: 'sf-lifecycle-confirmation' }}
      okText={button}
      okButtonProps={{ danger: !archived }}
      confirmLoading={busy}
      cancelButtonProps={{ disabled: busy }}
      keyboard={!busy}
      mask={{ closable: !busy }}
      onCancel={cancel}
      onOk={confirm}
    >
      {scope && <p>{scope}</p>}
      {stopping && <p>{formatStopFirstMessage(stopCounts)}</p>}
      {external > 0 && <p>External CLI processes will not be closed by Subfleet.</p>}
      {!archived && <p>Subfleet history will be removed permanently.</p>}
      <p>{repositoryAssurance}</p>
    </Modal>
  );
}
