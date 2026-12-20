import { useInfiniteQuery } from '@tanstack/react-query';
import { Button, Input, Spin } from 'antd';
import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router';
import { fetchTasks } from '../api/client';
import type { TaskCard, TaskFilters } from '../api/types';
import { useStoredValue } from '../state/usePreference';
import { taskPath } from '../state/useReview';
import {
  abbreviateHomePath,
  activityStatus,
  formatShortTime,
  formatTimestamp,
} from '../utils/format';
import { Chevron } from './Disclosure';
import { EntityIcon } from './EntityIcon';
import { SearchSelect } from './SearchSelect';

const projectLimit = 6;

function cardTitle(task: TaskCard) {
  return task.kind === 'managed' && task.title === task.configuration ? '' : task.title;
}

function Card({
  task,
  branch,
  grouped,
  stopped,
  outcome,
}: {
  task: TaskCard;
  branch?: string;
  stopped: boolean;
  grouped: boolean;
  outcome?: string;
}) {
  const workflow = task.workflow?.status === 'active' ? task.workflow : undefined;
  const title = cardTitle(task);
  const managed = task.kind === 'managed';
  const config = task.configuration || (task.initiator !== 'orchestrator' && task.initiator);
  const status = managed && stopped ? 'Stopped' : activityStatus(task);
  const showStatus =
    !stopped && status !== 'external' && status !== 'finished' && status !== 'created';
  const context = [config, grouped ? undefined : task.project.name]
    .filter((value, i, values) => value && values.indexOf(value) === i)
    .join(' · ');
  return (
    <>
      <div className="sf-row">
        {managed ? (
          <EntityIcon kind="chat" data-state={status} title={status} />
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
        <time title={formatTimestamp(task.latest_activity_at)}>
          {formatShortTime(task.latest_activity_at)}
        </time>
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
              <EntityIcon kind="workflow" size={12} /> {workflow.workflow_id} · {workflow.stage_id}
            </span>
          )}
        </div>
      )}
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

function toggle(keys: string[], key: string) {
  return keys.includes(key) ? keys.filter((item) => item !== key) : [...keys, key];
}

export function useChatList() {
  const [filters, setFilters] = useState<TaskFilters>({ grouping: 'project' });
  const list = useInfiniteQuery({
    queryKey: ['tasks', filters],
    initialPageParam: 0,
    queryFn: ({ signal, pageParam }) =>
      fetchTasks({ ...filters, limit: 30, offset: pageParam }, signal),
    getNextPageParam: (last, _pages, offset) =>
      last.has_more ? offset + last.tasks.length : undefined,
  });
  return { list, filters, setFilters, homePath: list.data?.pages[0]?.home_path };
}

export function Chats({
  chatList: { list, filters, setFilters, homePath },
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
  const [search, setSearch] = useState('');
  const [expanded, setExpanded] = useState(false);

  const [collapsed, setCollapsed] = useStoredValue<string[]>(
    'subfleet:collapsed-projects',
    [],
    (raw) => {
      const value = JSON.parse(raw);
      return Array.isArray(value) ? value : [];
    },
    JSON.stringify,
  );
  const [full, setFull] = useState<string[]>([]);
  useEffect(() => {
    const timer = setTimeout(
      () => setFilters((prev) => ({ ...prev, q: search.trim() || undefined })),
      200,
    );
    return () => clearTimeout(timer);
  }, [search, setFilters]);

  const pages = list.data?.pages;
  const first = pages?.[0];
  const cards = new Map(
    pages?.flatMap((page) => page.tasks.map((card) => [card.task.id, card] as const)),
  );
  const totals = new Map(
    pages?.flatMap((page) => page.groups.map((group) => [group.key, group.count] as const)),
  );
  const groups = new Map<string, TaskCard[]>();
  for (const { group_key: key, task } of cards.values()) {
    const group = groups.get(key) ?? [];
    group.push(task);
    groups.set(key, group);
  }
  const grouped = filters.grouping === 'project';
  const sections = [...groups].map(([key, items]) => {
    const project = grouped ? items[0]?.project : undefined;
    const closed = grouped && collapsed.includes(key);
    const extra = grouped && !filters.q ? Math.max(0, items.length - projectLimit) : 0;
    const more = full.includes(key);
    let visible = items;
    if (closed) visible = [];
    else if (extra && !more) {
      visible = items.slice(0, projectLimit);
      const current = items.find((task) => task.id === selected);
      if (current && !visible.includes(current)) visible[projectLimit - 1] = current;
    }
    const hidden = closed
      ? items
      : visible.length < items.length
        ? items.filter((task) => !visible.includes(task))
        : [];
    const hiddenActivity =
      grouped && hidden.length > 0 ? summarizeHiddenActivity(hidden, unseen) : undefined;
    return { key, project, closed, extra, more, visible, hiddenActivity };
  });
  const active = [filters.project, filters.active_workflow, filters.hide_external].filter(
    Boolean,
  ).length;
  function reset() {
    setSearch('');
    setFilters({ grouping: filters.grouping });
  }
  return (
    <>
      <div className="sf-chat-tools">
        <div className="sf-row">
          {launch}
          <Input
            size="small"
            placeholder="Search chats"
            aria-label="Search chats"
            allowClear
            value={search}
            onChange={(event) => setSearch(event.target.value)}
          />
        </div>
        <div className="sf-row">
          <SearchSelect
            size="small"
            searchable={false}
            popupMatchSelectWidth={false}
            aria-label="Grouping"
            value={filters.grouping}
            onChange={(grouping) =>
              setFilters({ ...filters, grouping: grouping as TaskFilters['grouping'] })
            }
            options={[
              { value: 'feed', label: 'Recent first' },
              { value: 'activity', label: 'Activity' },
              { value: 'project', label: 'Project' },
            ]}
          />
          <Button
            size="small"
            aria-expanded={expanded}
            className={active ? 'sf-toggle-active' : undefined}
            onClick={() => setExpanded(!expanded)}
          >
            Filters{active ? ` · ${active}` : ''}
          </Button>
        </div>
        {expanded && (
          <>
            <SearchSelect
              size="small"
              aria-label="Project"
              placeholder="All projects"
              searchPlaceholder="Filter projects"
              allowClear
              listHeight={240}
              value={filters.project || undefined}
              onChange={(value) => setFilters({ ...filters, project: value ?? '' })}
              options={(first?.projects ?? []).map((project) => ({
                value: project.key,
                label: project.path
                  ? `${project.name} · ${abbreviateHomePath(project.path, homePath)}`
                  : project.name,
              }))}
              renderOption={(option) => {
                const project = first?.projects.find((item) => item.key === option.value);
                return project ? (
                  <div className="sf-project-option" title={project.path || project.name}>
                    <span className="sf-project-name">{project.name}</span>
                    {project.path && (
                      <span className="sf-project-path">
                        {abbreviateHomePath(project.path, homePath)}
                      </span>
                    )}
                  </div>
                ) : (
                  option.label
                );
              }}
            />
            <label>
              <input
                type="checkbox"
                checked={!!filters.hide_external}
                onChange={(event) =>
                  setFilters({ ...filters, hide_external: event.target.checked })
                }
              />{' '}
              Hide external
            </label>
            <label>
              <input
                type="checkbox"
                checked={!!filters.active_workflow}
                onChange={(event) =>
                  setFilters({ ...filters, active_workflow: event.target.checked })
                }
              />{' '}
              Active workflow only
            </label>
            <Button size="small" disabled={!active && !search.trim()} onClick={reset}>
              Clear filters
            </Button>
          </>
        )}
      </div>
      {error && <div role="alert">Cannot refresh outcomes: {error.message}</div>}
      {list.error && (
        <div role="alert">
          {list.error.message}{' '}
          <Button size="small" onClick={() => list.refetch()}>
            Retry
          </Button>
        </div>
      )}
      <div className="sf-scroll" key={JSON.stringify(filters)}>
        {list.isLoading && <Spin />}
        {first && !first.total && <div className="sf-empty-pad">No chats yet</div>}
        {first && first.total > 0 && !first.matching && (
          <div className="sf-empty-pad">
            <p>No matching chats</p>
            <Button size="small" disabled={!active && !search.trim()} onClick={reset}>
              Clear filters
            </Button>
          </div>
        )}
        {sections.map(({ key, project, closed, extra, more, visible, hiddenActivity }) => (
          <section key={key} data-grouping={filters.grouping}>
            {project ? (
              <div className="sf-group">
                <button
                  type="button"
                  className="sf-group-toggle"
                  aria-expanded={!closed}
                  title={project.path}
                  onClick={() => setCollapsed(toggle(collapsed, key))}
                >
                  <Chevron />
                  <EntityIcon kind="project" />
                  <span className="sf-group-name">{project.name}</span>{' '}
                  {(totals.get(key) ?? 0) > 1 && (
                    <span className="sf-count">{totals.get(key)}</span>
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
                {project.path && (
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
              <button
                type="button"
                key={task.id}
                data-kind={task.kind}
                className="sf-card"
                aria-current={selected === task.id ? 'page' : undefined}
                onClick={() => {
                  void navigate(taskPath(task.id));
                  onSelect?.();
                }}
              >
                <Card
                  stopped={task.id === selected && selectedStopped}
                  outcome={unseen.get(task.id)}
                  task={task}
                  branch={branch(task.physical_cwd)}
                  grouped={grouped}
                />
              </button>
            ))}
            {!closed && extra > 0 && (
              <Button size="small" type="text" onClick={() => setFull(toggle(full, key))}>
                {more ? 'Show less' : `Show more (${extra})`}
              </Button>
            )}
          </section>
        ))}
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
      </div>
    </>
  );
}
