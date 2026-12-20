import { EllipsisOutlined } from '@ant-design/icons';
import { Button, Dropdown, type MenuProps, Modal, Popconfirm } from 'antd';
import { type ReactElement, useEffect, useEffectEvent, useRef, useState } from 'react';
import type { TaskCard } from '../api/types';
import {
  itemHasActiveWork,
  type LifecycleProject,
  requiresStop,
  type TaskLifecycle,
} from './useTaskLifecycle';

// Keep the destructive labels and repository assurance consistent across surfaces.
const deletePermanently = 'Delete permanently';
const repositoryAssurance = 'Repository files and local changes on disk will not be affected.';

// Inline confirmation anchored to the row, header menu trigger, or archived bar button.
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
  const change = onOpenChange ?? setUncontrolled;
  const dismissWithEscape = useEffectEvent((event: KeyboardEvent) => {
    if (event.key !== 'Escape' || event.defaultPrevented) return;
    event.preventDefault();
    change(false);
    anchor.current?.querySelector('button')?.focus();
  });
  useEffect(() => {
    if (!visible) return;
    document.addEventListener('keydown', dismissWithEscape);
    return () => document.removeEventListener('keydown', dismissWithEscape);
  }, [visible]);
  return (
    <span ref={anchor} className="sf-confirm-anchor">
      <Popconfirm
        trigger="click"
        placement={placement}
        open={visible}
        onOpenChange={change}
        title={`Delete “${task.title}” permanently?`}
        description={`Subfleet history will be removed permanently. ${repositoryAssurance}`}
        okText={deletePermanently}
        okButtonProps={{ danger: true }}
        cancelButtonProps={{ autoFocus: true }}
        onConfirm={() => lifecycle.item('deleteTask', task)}
      >
        {children}
      </Popconfirm>
    </span>
  );
}

// Item actions shared between the sidebar and the active task header.
export function TaskLifecycleMenu({
  task,
  lifecycle,
  row = false,
}: {
  task: TaskCard;
  lifecycle: TaskLifecycle;
  row?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const items: MenuProps['items'] = [];
  if (row && !task.archived && task.kind === 'managed')
    items.push({ key: 'rename', label: 'Rename' });
  items.push({ key: 'lifecycle', label: task.archived ? 'Restore' : 'Archive' });
  items.push({ type: 'divider' });
  items.push({ key: 'delete', label: deletePermanently, danger: true });
  return (
    <div
      className={row ? 'sf-card-actions' : 'sf-task-lifecycle'}
      data-open={open || deleting || undefined}
    >
      <ConfirmItemDelete
        task={task}
        lifecycle={lifecycle}
        placement={row ? undefined : 'bottomRight'}
        open={deleting}
        onOpenChange={(next) => {
          if (!next) setDeleting(false);
        }}
      >
        <Dropdown
          trigger={['click']}
          placement={row ? undefined : 'bottomRight'}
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
          <Button
            size="small"
            type="text"
            icon={<EllipsisOutlined />}
            aria-label={row ? `Actions for ${task.title}` : 'Task actions'}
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
      menu={{
        items,
        onClick: ({ key }) => {
          if (key === 'restore') void lifecycle.restore(project);
          else if (key === 'archive') void lifecycle.projectAction('archiveProject', project);
          else
            void lifecycle.projectAction('deleteProject', project, archived ? 'archived' : 'all');
        },
      }}
    >
      <Button
        className="sf-project-actions"
        type="text"
        size="small"
        icon={<EllipsisOutlined />}
        aria-label={`Actions for ${project.name}`}
        aria-haspopup="menu"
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
      {stopping && (
        <p>
          Active managed chats and Subfleet subagents will be stopped first
          {counts
            ? `: ${counts.running_chats} running ${counts.running_chats === 1 ? 'chat' : 'chats'} and ${counts.active_subagents} active ${counts.active_subagents === 1 ? 'subagent' : 'subagents'}.`
            : '.'}
        </p>
      )}
      {external > 0 && <p>External CLI processes will not be closed by Subfleet.</p>}
      {!archived && <p>Subfleet history will be removed permanently.</p>}
      <p>{repositoryAssurance}</p>
    </Modal>
  );
}
