import { Button, Popover } from 'antd';
import type { ReactNode, RefObject } from 'react';
import type { Chat } from '../api/types';
import type { TaskState } from '../state/taskHistory';
import type { Workbench } from '../state/useWorkbench';
import { abbreviateHomePath, attributed, stoppedChat } from '../utils/format';
import { DisclosureSummary } from './Disclosure';
import { EntityIcon } from './EntityIcon';
import { RenameChat } from './ManagedControls';
import { TaskLifecycleMenu } from './TaskLifecycleMenu';
import type { TaskLifecycle } from './useTaskLifecycle';

function status({ chat, task }: TaskState) {
  if (!chat) return undefined;
  if (chat.status === 'starting') return 'Starting…';
  if (task.waiting) return 'Waiting';
  if (chat.status === 'working') return 'Working';
  if (chat.status === 'failed') return chat.attempt_id ? 'Failed' : 'Launch failed';
  if (chat.error) return 'Failed';
  if (chat.status === 'released' || chat.status === 'ready') {
    if (stoppedChat(chat)) return 'Stopped';
    if (chat.outcome === 'failed') return 'Failed';
  }
  return undefined;
}

function iconState({ chat, task }: TaskState) {
  if (!chat) return undefined;
  if (chat.status === 'failed' || chat.error || chat.outcome === 'failed') return 'Failed';
  if (chat.status === 'working' || chat.status === 'starting') return 'Working';
  if (task.waiting) return 'Waiting';
  if (stoppedChat(chat)) return 'Stopped';
  return 'Ready';
}

function title({ task, sessions }: TaskState) {
  if (task.kind === 'managed') return task.title;
  if (task.workflow?.description) return task.workflow.description;
  if (sessions.length > 1 && sessions.some((s) => s.description === task.title))
    return task.workflow?.workflow_id || 'External session';
  return task.title;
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
  jumpToLatest,
}: {
  homePath?: string;
  snapshot: TaskState;
  work: Workbench;
  current: boolean;
  confirmed: boolean;
  stop: ReactNode;
  lifecycle: TaskLifecycle;
  recovery: RefObject<HTMLButtonElement | null>;
  jumpToLatest?: () => void;
}) {
  const { task, chat } = snapshot;
  const label = task.archived ? 'Archived' : status(snapshot);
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
        {confirmed && chat && !task.archived ? (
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
        )}
        <span className="sf-task-head-actions">
          {label && (
            <span className="sf-pill" data-state={label}>
              {label}
            </span>
          )}
          {confirmed &&
            !task.archived &&
            chat?.status === 'failed' &&
            chat.can_open &&
            !chat.can_send && (
              <Button
                ref={recovery}
                size="small"
                type="primary"
                disabled={!current || !work.enabled || work.blocksOpen(task.id)}
                onClick={() => void work.run({ kind: 'open', task: task.id })}
              >
                {chat.attempt_id ? 'Resume chat' : 'Retry launch'}
              </Button>
            )}
          {!task.archived && chat && stop}
          {confirmed && !task.archived && <TaskLifecycleMenu task={task} lifecycle={lifecycle} />}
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
      <div className="sf-task-meta" title={workspace}>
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
            <button type="button" className="sf-root-workflow">
              <EntityIcon kind="workflow" size={12} /> {root.workflow_id} · {root.stage_id}
            </button>
          </Popover>
        )}
        {[
          task.configuration,
          task.initiator !== 'orchestrator' && task.initiator,
          workspace ? abbreviateHomePath(workspace, homePath) : task.project.name,
        ]
          .filter(
            (value, i, values) =>
              value && value !== (untitled ? 'New chat' : name) && values.indexOf(value) === i,
          )
          .join(' · ')}
        {!task.archived && task.active_count > 0 && (
          <span className="sf-running" data-state="active">
            {task.active_count} active
          </span>
        )}
      </div>
    </header>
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
      ) : chat?.status === 'starting' ? (
        <div className="sf-preparing">Preparing chat…</div>
      ) : (chat?.status === 'released' || chat?.status === 'ready') &&
        chat.outcome === 'stopped' ? (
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
