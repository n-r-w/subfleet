import { PlusOutlined } from '@ant-design/icons';
import { Button, Spin } from 'antd';
import { useNavigate } from 'react-router';
import type { TaskCard } from '../../api/types';
import { useFrozenWhilePressed } from '../../state/useFrozenWhilePressed';
import { useLiveNow } from '../../state/useLiveNow';
import { taskPath } from '../../state/useReview';
import { stoppedLabel } from '../../utils/format';
import type { ProjectSettingsTab } from '../projects/ProjectSettingsModal';
import { Chevron } from '../ui/Disclosure';
import { ActiveSubagentCount, chatCallState, EntityIcon } from '../ui/EntityIcon';
import { EntityTiming } from '../ui/Timing';
import { IconButton } from '../ui/ViewHeader';
import { WorkflowBadge } from '../ui/WorkflowBadge';
import { ChatListControls } from './ChatListControls';
import { ProjectLifecycleMenu, TaskLifecycleMenu } from './TaskLifecycleMenu';
import type { useChatList } from './useChatList';
import { itemHasActiveWork, type TaskLifecycle } from './useTaskLifecycle';

// Omits the profile name when an untitled chat still uses it as its stored title.
function cardTitle(task: TaskCard) {
  return task.kind === 'managed' && task.title === task.configuration ? '' : task.title;
}

// Renders the chat title, supporting metadata and always-visible entity timing.
function Card({
  task,
  mainBranch,
  grouped,
  active,
  now,
  outcome,
}: {
  task: TaskCard;
  /** Optional branch context from the current Changes panel for main checkout titles. */
  mainBranch?: string;
  active: boolean;
  now: number;
  grouped: boolean;
  outcome?: string;
}) {
  const workflow = task.workflow?.status === 'active' ? task.workflow : undefined;
  const title = cardTitle(task);
  const managed = task.kind === 'managed';
  const iconStatus = active ? 'working' : task.status;
  const callState = chatCallState(iconStatus, task.outcome);
  const label = callState === 'stopped' ? stoppedLabel : iconStatus;
  const context = grouped ? undefined : task.project.name;
  const checkout = task.worktree?.is_linked ? task.worktree : undefined;
  const checkoutLabel = checkout?.branch ?? (checkout ? 'Detached HEAD' : undefined);
  return (
    <>
      <div className="sf-row">
        {managed ? (
          <EntityIcon kind="chat" callState={callState} data-state={label} title={label} />
        ) : (
          <EntityIcon kind="external" title="External session" />
        )}
        <strong
          title={[title || 'New chat', checkout ? undefined : mainBranch]
            .filter(Boolean)
            .join(' · ')}
        >
          {title || <em>New chat</em>}
        </strong>
        {outcome && (
          <span
            className="sf-chat-dot"
            role="img"
            data-state={outcome === 'Failed' ? 'failed' : 'Updated'}
            title={outcome}
            aria-label={outcome}
          />
        )}
      </div>
      {checkout && (
        <div className="sf-card-branch" title={`${checkoutLabel} · ${checkout.path}`}>
          {checkout.removed ? <del>{checkoutLabel}</del> : checkoutLabel}
        </div>
      )}
      {(context || workflow) && (
        <div
          className="sf-card-meta"
          title={[context, task.physical_cwd ?? task.project.path].filter(Boolean).join(' · ')}
        >
          {context && (
            <span className="sf-chat-context" title={context}>
              {context}
            </span>
          )}
          {workflow && (
            <WorkflowBadge
              workflow={workflow.workflow_id}
              stage={workflow.stage_id}
              title={`${workflow.workflow_id} · ${workflow.stage_id} · ${workflow.status}`}
            />
          )}
        </div>
      )}
      <div className="sf-card-time">
        <span className="sf-card-time-text">
          <EntityTiming
            createdAt={task.created_at}
            latestActivityAt={task.latest_activity_at}
            active={active}
            now={now}
          />
        </span>
        {task.active_count > 0 && <ActiveSubagentCount count={task.active_count} />}
      </div>
    </>
  );
}

// Summarize active, failed, and unread update state across hidden tasks in a project group.
function summarizeHiddenActivity(items: TaskCard[], unseen: Map<string, string>) {
  let activeCount = 0;
  let failedCount = 0;
  let unreadUpdated = false;
  for (const task of items) {
    if (task.active_count > 0) {
      activeCount += task.active_count;
    } else if (task.status === 'working' || task.waiting) {
      activeCount += 1;
    }
    const outcome = unseen.get(task.id);
    if (task.status === 'failed' || outcome === 'Failed') {
      failedCount += 1;
    } else if (outcome === 'Updated') {
      unreadUpdated = true;
    }
  }
  return { activeCount, failedCount, unreadUpdated };
}

// Sidebar for the active workspace and Archive.
export function Chats({
  chatList,
  lifecycle,
  branch,
  selected,
  launch,
  unseen,
  onSelect,
  onNewInProject,
  onNewInCheckout,
  onOpenAddProject,
  onOpenProjectSettings,
  error,
  visible = true,
}: {
  visible?: boolean;
  chatList: ReturnType<typeof useChatList>;
  lifecycle: TaskLifecycle;
  /** Legacy Changes context used only in main-checkout title tooltips. */
  branch: (cwd?: string) => string | undefined;
  selected?: string;
  launch: React.ReactNode;
  unseen: Map<string, string>;
  onSelect: () => void;
  onNewInProject?: (path: string) => void;
  /** Opens the launcher with a specific existing checkout path. */
  onNewInCheckout?: (path: string) => void;
  /** Opens the explicit project-registration dialog. */
  onOpenAddProject?: () => void;
  /** Opens settings for the chosen Git project. */
  onOpenProjectSettings?: (key: string, initialTab?: ProjectSettingsTab) => void;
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
  const now = useLiveNow(
    visible && renderedSections.some(({ visible }) => visible.some(itemHasActiveWork)),
  );
  return (
    <>
      <ChatListControls chatList={chatList} launch={launch} onOpenAddProject={onOpenAddProject} />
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
        {first && !first.total && !renderedSections.length && (
          <div className="sf-empty-pad">{archived ? 'Archive is empty' : 'No chats yet'}</div>
        )}
        {first && first.total > 0 && !renderedSections.length && (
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
        {renderedSections.map(({ key, project, closed, extra, more, visible, hidden, empty }) => {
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
                        hiddenActivity.unreadUpdated) && (
                        <span className="sf-group-indicators">
                          {hiddenActivity.activeCount > 0 && (
                            <span
                              className="sf-pill sf-running-group"
                              data-state="active"
                              role="img"
                              title={`${hiddenActivity.activeCount} active`}
                              aria-label={`${hiddenActivity.activeCount} active`}
                            >
                              <span className="sf-spin-ring" aria-hidden="true" />
                              {hiddenActivity.activeCount}
                            </span>
                          )}
                          {hiddenActivity.failedCount > 0 && (
                            <span
                              className="sf-pill"
                              data-state="failed"
                              role="img"
                              title={`${hiddenActivity.failedCount} failed`}
                              aria-label={`${hiddenActivity.failedCount} failed`}
                            >
                              {hiddenActivity.failedCount}
                            </span>
                          )}
                          {hiddenActivity.unreadUpdated && (
                            <span
                              className="sf-chat-dot"
                              role="img"
                              data-state="Updated"
                              title="Updated"
                              aria-label="Updated"
                            />
                          )}
                        </span>
                      )}
                  </button>
                  <div className="sf-group-actions">
                    {!archived && project.path && (
                      <IconButton
                        icon={<PlusOutlined />}
                        disabled={!onNewInProject}
                        label={`New chat in ${project.name}`}
                        onClick={() => project.path && onNewInProject?.(project.path)}
                      />
                    )}
                    <ProjectLifecycleMenu
                      project={project}
                      archived={archived}
                      lifecycle={lifecycle}
                      onOpenSettings={onOpenProjectSettings}
                    />
                  </div>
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
              {!closed && empty && <div className="sf-empty-project">No chats yet</div>}
              {visible.map((task) => {
                const outcome = unseen.get(task.id);
                return (
                  <div className="sf-card-wrap" key={task.id}>
                    <button
                      type="button"
                      className="sf-card"
                      data-unread={outcome ? 'true' : undefined}
                      aria-current={selected === task.id ? 'page' : undefined}
                      onClick={() => {
                        void navigate(taskPath(task.id));
                        onSelect?.();
                      }}
                    >
                      <Card
                        active={itemHasActiveWork(task)}
                        now={now}
                        outcome={outcome}
                        task={task}
                        mainBranch={branch(task.physical_cwd)}
                        grouped={grouped}
                      />
                    </button>
                    <TaskLifecycleMenu
                      task={task}
                      lifecycle={lifecycle}
                      onNewInCheckout={onNewInCheckout}
                    />
                  </div>
                );
              })}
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
