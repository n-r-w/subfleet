import { Button, Popover } from 'antd';
import type { ReactNode } from 'react';
import type { Chat } from '../api/types';
import type { TaskState } from '../state/taskHistory';
import type { Workbench } from '../state/useWorkbench';
import { attributed } from '../utils/format';
import { EntityIcon } from './EntityIcon';
import { RenameChat } from './ManagedControls';

function status({ chat, task }: TaskState) {
  if (!chat) return undefined;
  if (chat.status === 'starting') return 'Starting…';
  if (task.waiting) return 'Waiting';
  if (chat.status === 'working') return 'Working';
  if (chat.status === 'failed') return chat.attempt_id ? 'Failed' : 'Launch failed';
  if (chat.error) return 'Failed';
  if (chat.status === 'released') {
    if (chat.outcome === 'stopped' || chat.stopped_by) return 'Stopped';
    if (chat.outcome === 'failed') return 'Failed';
  }
  return undefined;
}

function iconState({ chat, task }: TaskState) {
  if (!chat) return undefined;
  if (chat.status === 'failed' || chat.error || chat.outcome === 'failed') return 'Failed';
  if (chat.status === 'working' || chat.status === 'starting') return 'Working';
  if (task.waiting) return 'Waiting';
  return 'Ready';
}

function title({ task, sessions }: TaskState) {
  if (task.kind === 'managed') return task.title;
  if (task.workflow?.description) return task.workflow.description;
  if (sessions.length > 1 && sessions.some((s) => s.description === task.title))
    return task.workflow?.workflow_id || 'External session';
  return task.title;
}

export function TaskHeader({
  snapshot,
  work,
  current,
  stop,
  jumpToLatest,
}: {
  snapshot: TaskState;
  work: Workbench;
  current: boolean;
  stop: ReactNode;
  jumpToLatest?: () => void;
}) {
  const { task, chat } = snapshot;
  const label = status(snapshot);
  const state = iconState(snapshot);
  const name = title(snapshot);
  const untitled = task.kind === 'managed' && task.title === task.configuration;
  const workspace = task.physical_cwd || task.cwd;
  const root = snapshot.workflows.find((run) => !run.session_id && run.status === 'active');
  const directory = root?.physical_cwd || root?.cwd;
  return (
    <header className="sf-task-head">
      <div className="sf-row">
        {chat ? (
          <EntityIcon kind="chat" data-state={state} />
        ) : (
          <EntityIcon kind="external" title="External session" />
        )}
        {chat ? (
          <RenameChat
            id={task.id}
            title={task.title}
            untitled={untitled}
            work={work}
            current={current}
          />
        ) : (
          <strong title={name}>{name}</strong>
        )}
        <span className="sf-task-head-actions">
          {label && (
            <span className="sf-pill" data-state={label}>
              {label}
            </span>
          )}
          {chat?.can_open && !chat.can_send && (
            <Button
              size="small"
              type="primary"
              disabled={!current || !work.enabled || work.blocksOpen(task.id)}
              onClick={() => void work.run({ kind: 'open', task: task.id })}
            >
              {chat.status === 'released' || chat.attempt_id ? 'Resume chat' : 'Retry launch'}
            </Button>
          )}
          {chat && stop}
          {jumpToLatest && (
            <Button
              className="sf-latest"
              size="small"
              aria-label="Jump to latest"
              onClick={jumpToLatest}
            >
              ↓ Latest
            </Button>
          )}
        </span>
      </div>
      <div className="sf-task-meta">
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
                {directory && directory !== workspace && <code>{directory}</code>}
              </div>
            }
          >
            <button type="button" className="sf-root-workflow" data-state={root.status}>
              <EntityIcon kind="workflow" size={12} /> {root.workflow_id} · {root.stage_id}
            </button>
          </Popover>
        )}
        {[
          task.configuration,
          task.initiator !== 'orchestrator' && task.initiator,
          workspace || task.project.name,
          task.active_count ? `${task.active_count} active` : undefined,
        ]
          .filter((value, i, values) => value && value !== name && values.indexOf(value) === i)
          .join(' · ')}
      </div>
    </header>
  );
}

function failureSummary(chat: Chat) {
  if (chat.status === 'failed' && !chat.attempt_id) return 'Could not start the orchestrator.';
  if (chat.delivery === 'uncertain')
    return 'Delivery uncertain. Check history before sending again.';
  if (chat.delivery === 'refused') return 'The instruction was not delivered.';
  if (chat.delivery === 'acknowledged' && chat.outcome === 'failed')
    return 'Accepted, but the turn failed.';
  return 'The orchestrator could not continue.';
}

export function ChatNotice({ chat, empty }: { chat?: Chat; empty: boolean }) {
  // A reopened handle can retain the previous turn's outcome without its diagnostic.
  const failed = chat?.status === 'failed' || !!chat?.error;
  if (!empty && !failed) return null;
  return (
    <div className={empty ? 'sf-history sf-notice' : 'sf-notice'}>
      {chat && failed ? (
        <div role="alert" className="sf-failure">
          <strong>{failureSummary(chat)}</strong>
          {!chat.can_send && !chat.can_open && !chat.stopping && ' Start a new chat to continue.'}
          {chat.error && (
            <details>
              <summary>Technical details</summary>
              <pre className="sf-plain-text">{chat.error}</pre>
            </details>
          )}
        </div>
      ) : chat?.status === 'starting' ? (
        <div className="sf-preparing">Preparing the orchestrator…</div>
      ) : chat?.status === 'released' && chat.outcome === 'stopped' ? (
        attributed(chat.outcome, chat.stopped_by)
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
