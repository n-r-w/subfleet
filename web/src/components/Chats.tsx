import { Button, Spin } from 'antd';
import { useNavigate } from 'react-router';
import type { TaskCard } from '../api/types';
import { useFrozenWhilePressed } from '../state/useFrozenWhilePressed';
import { useLiveNow } from '../state/useLiveNow';
import { taskPath } from '../state/useReview';
import { activityStatus } from '../utils/format';
import { ChatListControls } from './ChatListControls';
import { Chevron } from './Disclosure';
import { chatCallState, EntityIcon } from './EntityIcon';
import { ProjectLifecycleMenu, TaskLifecycleMenu } from './TaskLifecycleMenu';
import { EntityTiming } from './Timing';
import type { useChatList } from './useChatList';
import { itemHasActiveWork, type TaskLifecycle } from './useTaskLifecycle';

function cardTitle(task: TaskCard) {
  return task.kind === 'managed' && task.title === task.configuration ? '' : task.title;
}

// Renders the chat title, supporting metadata and always-visible entity timing.
function Card({
  task,
  branch,
  grouped,
  stopped,
  active,
  now,
  outcome,
}: {
  task: TaskCard;
  branch?: string;
  stopped: boolean;
  active: boolean;
  now: number;
  grouped: boolean;
  outcome?: string;
}) {
  const workflow = task.workflow?.status === 'active' ? task.workflow : undefined;
  const title = cardTitle(task);
  const managed = task.kind === 'managed';
  const config = task.configuration || (task.initiator !== 'orchestrator' && task.initiator);
  const status = managed && stopped ? 'Stopped' : activityStatus(task);
  // Baseline working/failed/finished states live on the chat icon; keep only Waiting as a pill.
  const showStatus = status === 'Waiting';
  const context = [config, grouped ? undefined : task.project.name]
    .filter((value, i, values) => value && values.indexOf(value) === i)
    .join(' · ');
  return (
    <>
      <div className="sf-row">
        {managed ? (
          <EntityIcon
            kind="chat"
            callState={chatCallState(status)}
            data-state={status}
            title={status}
          />
        ) : (
          <EntityIcon kind="external" title="External session" />
        )}
        <strong title={[title || 'New chat', branch].filter(Boolean).join(' · ')}>
          {title || <em>New chat</em>}
        </strong>
        {outcome && (
          <span
            className="sf-chat-dot"
            role="img"
            data-state={outcome === 'Failed' ? 'failed' : 'active'}
            title={outcome}
            aria-label={outcome}
          />
        )}
      </div>
      {(context || showStatus || task.active_count > 0 || workflow) && (
        <div
          className="sf-card-meta"
          title={[context, task.physical_cwd ?? task.project.path].filter(Boolean).join(' · ')}
        >
          {context && <span className="sf-chat-context">{context}</span>}
          {showStatus && (
            <span className="sf-pill" data-state={status}>
              {status}
            </span>
          )}
          {task.active_count > 0 && (
            <span className="sf-pill sf-running" data-state="active">
              {task.active_count} active
            </span>
          )}
          {workflow && (
            <span
              title={`${workflow.workflow_id} · ${workflow.stage_id} · ${workflow.status}`}
              className="sf-session-stage"
            >
              <EntityIcon kind="workflow" size={12} />
              <span className="sf-session-stage-label">
                {workflow.workflow_id} · {workflow.stage_id}
              </span>
            </span>
          )}
        </div>
      )}
      <div className="sf-card-time">
        <EntityTiming
          createdAt={task.created_at}
          latestActivityAt={task.latest_activity_at}
          active={active}
          now={now}
        />
      </div>
    </>
  );
}

// Summarize active, failed, and unread completion state across hidden tasks in a project group.
function summarizeHiddenActivity(items: TaskCard[], unseen: Map<string, string>) {
  let activeCount = 0;
  let failedCount = 0;
  let unreadCompleted = false;
  for (const task of items) {
    if (task.active_count > 0) {
      activeCount += task.active_count;
    } else if (task.status === 'working' || task.waiting) {
      activeCount += 1;
    }
    const outcome = unseen.get(task.id);
    if (task.status === 'failed' || outcome === 'Failed') {
      failedCount += 1;
    } else if (outcome === 'Completed') {
      unreadCompleted = true;
    }
  }
  return { activeCount, failedCount, unreadCompleted };
}

// Sidebar for the active workspace and Archive.
export function Chats({
  chatList,
  lifecycle,
  selectedStopped,
  branch,
  selected,
  launch,
  unseen,
  onSelect,
  onNewInProject,
  error,
}: {
  chatList: ReturnType<typeof useChatList>;
  lifecycle: TaskLifecycle;
  selectedStopped: boolean;
  branch: (cwd?: string) => string | undefined;
  selected?: string;
  launch: React.ReactNode;
  unseen: Map<string, string>;
  onSelect: () => void;
  onNewInProject?: (path: string) => void;
  error: Error | null;
}) {
  const navigate = useNavigate();
  const {
    list,
    filters,
    first,
    sections,
    totals,
    grouped,
    search,
    archived,
    archivedCount,
    activeFilterCount,
  } = chatList;
  const { value: renderedSections, onPointerDown: handleListPointerDown } =
    useFrozenWhilePressed(sections);
  const isStopped = (task: TaskCard) => task.id === selected && selectedStopped;
  const isActiveChat = (task: TaskCard) =>
    itemHasActiveWork(task) && !(task.kind === 'managed' && isStopped(task));
  const now = useLiveNow(renderedSections.some(({ visible }) => visible.some(isActiveChat)));
  return (
    <>
      <ChatListControls chatList={chatList} launch={launch} />
      {error && <div role="alert">Cannot refresh outcomes: {error.message}</div>}
      {list.error && (
        <div role="alert">
          {list.error.message}{' '}
          <Button size="small" onClick={() => list.refetch()}>
            Retry
          </Button>
        </div>
      )}
      <div
        className="sf-scroll"
        key={JSON.stringify(filters)}
        onPointerDown={handleListPointerDown}
      >
        {list.isLoading && <Spin />}
        {first && !first.total && (
          <div className="sf-empty-pad">{archived ? 'Archive is empty' : 'No chats yet'}</div>
        )}
        {first && first.total > 0 && !first.matching && (
          <div className="sf-empty-pad">
            <p>{archived ? 'No matching archived items' : 'No matching chats'}</p>
            <Button
              size="small"
              disabled={!archived && !activeFilterCount && !search.trim()}
              onClick={archived ? chatList.clearSearch : chatList.clearFilters}
            >
              {archived ? 'Clear search' : 'Clear filters'}
            </Button>
          </div>
        )}
        {renderedSections.map(({ key, project, closed, extra, more, visible, hidden }) => {
          const hiddenActivity =
            grouped && hidden.length ? summarizeHiddenActivity(hidden, unseen) : undefined;
          return (
            <section key={key} data-grouping={filters.grouping}>
              {project ? (
                <div className="sf-group">
                  <button
                    type="button"
                    className="sf-group-toggle"
                    aria-expanded={!closed}
                    title={project.path}
                    onClick={() => chatList.toggleCollapsed(key)}
                  >
                    <Chevron />
                    <EntityIcon kind="project" />
                    <span className="sf-group-name">{project.name}</span>{' '}
                    {((archived && closed) || (totals.get(key) ?? 0) > 1) && (
                      <span className="sf-count">{totals.get(key) ?? hidden.length}</span>
                    )}
                    {hiddenActivity &&
                      (hiddenActivity.activeCount > 0 ||
                        hiddenActivity.failedCount > 0 ||
                        hiddenActivity.unreadCompleted) && (
                        <span className="sf-group-indicators">
                          {hiddenActivity.activeCount > 0 && (
                            <span
                              className="sf-pill sf-running"
                              data-state="active"
                              title={`${hiddenActivity.activeCount} active`}
                            >
                              {hiddenActivity.activeCount}
                            </span>
                          )}
                          {hiddenActivity.failedCount > 0 && (
                            <span
                              className="sf-pill"
                              data-state="failed"
                              title={`${hiddenActivity.failedCount} failed`}
                            >
                              {hiddenActivity.failedCount}
                            </span>
                          )}
                          {hiddenActivity.unreadCompleted && hiddenActivity.activeCount === 0 && (
                            <span
                              className="sf-chat-dot"
                              role="img"
                              data-state="active"
                              title="Completed"
                              aria-label="Completed"
                            />
                          )}
                        </span>
                      )}
                  </button>
                  {!archived && project.path && (
                    <Button
                      size="small"
                      type="text"
                      disabled={!onNewInProject}
                      aria-label={`New chat in ${project.name}`}
                      title={`New chat in ${project.name}`}
                      onClick={() => project.path && onNewInProject?.(project.path)}
                    >
                      +
                    </Button>
                  )}
                  <ProjectLifecycleMenu
                    project={project}
                    archived={archived}
                    lifecycle={lifecycle}
                  />
                </div>
              ) : (
                filters.grouping !== 'feed' && (
                  <div className="sf-group">
                    <span>{key}</span>{' '}
                    {(totals.get(key) ?? 0) > 1 && (
                      <span className="sf-count">{totals.get(key)}</span>
                    )}
                  </div>
                )
              )}
              {visible.map((task) => (
                <div className="sf-card-wrap" key={task.id}>
                  <button
                    type="button"
                    className="sf-card"
                    aria-current={selected === task.id ? 'page' : undefined}
                    onClick={() => {
                      void navigate(taskPath(task.id));
                      onSelect?.();
                    }}
                  >
                    <Card
                      stopped={isStopped(task)}
                      active={isActiveChat(task)}
                      now={now}
                      outcome={unseen.get(task.id)}
                      task={task}
                      branch={branch(task.physical_cwd)}
                      grouped={grouped}
                    />
                  </button>
                  <TaskLifecycleMenu task={task} lifecycle={lifecycle} />
                </div>
              ))}
              {!closed && extra > 0 && (
                <Button size="small" type="text" onClick={() => chatList.toggleFull(key)}>
                  {more ? 'Show less' : `Show more (${extra})`}
                </Button>
              )}
            </section>
          );
        })}
        {list.hasNextPage && (
          <Button
            size="small"
            block
            disabled={list.isFetching}
            onClick={() => list.fetchNextPage()}
          >
            Load more
          </Button>
        )}
        {!archived && search.trim() && filters.q === search.trim() && !!first?.archive_matches && (
          <Button
            className="sf-archive-match"
            type="link"
            size="small"
            onClick={() => chatList.openArchive(true)}
          >
            {first.archive_matches} {first.archive_matches === 1 ? 'match' : 'matches'} in Archive →
          </Button>
        )}
      </div>
      {archivedCount > 0 && (
        <footer className="sf-archive-footer">
          <Button
            block={!archived}
            size="small"
            type="text"
            danger={archived}
            onClick={() => (archived ? lifecycle.empty(archivedCount) : chatList.openArchive())}
          >
            {archived ? 'Empty archive' : 'Archive'}{' '}
            <span className="sf-count">{archivedCount}</span>
          </Button>
        </footer>
      )}
    </>
  );
}
