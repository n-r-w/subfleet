import { useInfiniteQuery } from '@tanstack/react-query';
import { Button, Input, Spin } from 'antd';
import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { fetchTasks } from '../api/client';
import type { TaskCard, TaskFilters } from '../api/types';
import { taskPath } from '../state/useReview';
import { activityStatus, formatShortTime, formatTimestamp } from '../utils/format';

function Card({ task, branch, grouped }: { task: TaskCard; branch?: string; grouped: boolean }) {
  const workflow = task.workflow;
  return (
    <>
      <strong>{task.title}</strong>
      <div className="sf-row">
        <span className="sf-pill" data-state={task.status}>
          {activityStatus(task)}
        </span>
        {task.active_count > 0 && (
          <span className="sf-pill" data-state="active">
            {task.active_count} active
          </span>
        )}
        <time title={formatTimestamp(task.latest_activity_at)}>
          {formatShortTime(task.latest_activity_at)}
        </time>
      </div>
      <div className="sf-muted" title={task.physical_cwd ?? task.project.path}>
        {[grouped ? undefined : task.project.name, branch, task.configuration, task.initiator]
          .filter(
            (value, i, values) => value && value !== task.title && values.indexOf(value) === i,
          )
          .join(' · ')}
      </div>
      {workflow && (
        <div data-state={workflow.status}>
          {workflow.workflow_id} · {workflow.stage_id} · {workflow.status}
        </div>
      )}
    </>
  );
}

export function Chats({
  branch,
  selected,
  launch,
  unseen,
  onSelect,
  error,
}: {
  branch: (cwd?: string) => string | undefined;
  selected?: string;
  launch: React.ReactNode;
  unseen: Map<string, string>;
  onSelect: () => void;
  error: Error | null;
}) {
  const [search, setSearch] = useState('');
  const [expanded, setExpanded] = useState(false);
  const [filters, setFilters] = useState<TaskFilters>({ grouping: 'project' });
  const [titles] = useState(() => new Map<string, string>());
  useEffect(() => {
    const timer = setTimeout(
      () => setFilters((prev) => ({ ...prev, q: search.trim() || undefined })),
      200,
    );
    return () => clearTimeout(timer);
  }, [search]);
  const list = useInfiniteQuery({
    queryKey: ['tasks', filters],
    initialPageParam: 0,
    queryFn: ({ signal, pageParam }) =>
      fetchTasks({ ...filters, limit: 30, offset: pageParam }, signal),
    getNextPageParam: (last, _pages, offset) =>
      last.has_more ? offset + last.tasks.length : undefined,
  });
  const pages = list.data?.pages;
  const first = pages?.[0];
  const cards = new Map(
    pages?.flatMap((page) => page.tasks.map((card) => [card.task.id, card] as const)),
  );
  const totals = new Map(
    pages?.flatMap((page) => page.groups.map((group) => [group.key, group.count] as const)),
  );
  useEffect(() => {
    for (const page of pages ?? [])
      for (const { task } of page.tasks) titles.set(task.id, task.title);
  }, [pages, titles]);
  const groups = new Map<string, TaskCard[]>();
  for (const { group_key: key, task } of cards.values()) {
    const group = groups.get(key) ?? [];
    group.push(task);
    groups.set(key, group);
  }
  const hidden = [...unseen].filter(([id]) => !cards.has(id));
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
          <select
            aria-label="Grouping"
            value={filters.grouping}
            onChange={(event) =>
              setFilters({ ...filters, grouping: event.target.value as TaskFilters['grouping'] })
            }
          >
            <option value="feed">Recent first</option>
            <option value="activity">Activity</option>
            <option value="project">Project</option>
          </select>
          <Button
            size="small"
            aria-expanded={expanded}
            type={active ? 'primary' : 'default'}
            onClick={() => setExpanded(!expanded)}
          >
            Filters{active ? ` · ${active}` : ''}
          </Button>
          {first && (
            <small>
              {first.matching} / {first.total}
            </small>
          )}
        </div>
        {expanded && (
          <>
            <select
              aria-label="Project"
              value={filters.project ?? ''}
              onChange={(event) => setFilters({ ...filters, project: event.target.value })}
            >
              <option value="">All projects</option>
              {first?.projects.map((project) => (
                <option key={project.key} value={project.key}>
                  {project.name}
                  {project.path ? ` · ${project.path}` : ''}
                </option>
              ))}
            </select>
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
            <Button size="small" onClick={reset}>
              Clear search and filters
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
      {hidden.length > 0 && (
        <section className="sf-missed" aria-label="Updates outside this list">
          {hidden.map(([id, label]) => (
            <Link className="sf-card" key={id} to={taskPath(id)} onClick={onSelect}>
              <b data-state={label}>{label}</b> · {titles.get(id) ?? id}
            </Link>
          ))}
        </section>
      )}
      <div className="sf-scroll" key={JSON.stringify(filters)}>
        {list.isLoading && <Spin />}
        {first && !first.total && <div className="sf-empty-pad">No chats yet</div>}
        {first && first.total > 0 && !first.matching && (
          <div className="sf-empty-pad">
            <p>No matching chats</p>
            <Button size="small" onClick={reset}>
              Reset filters
            </Button>
          </div>
        )}
        {[...groups].map(([key, items]) => (
          <section key={key}>
            {filters.grouping !== 'feed' && (
              <div className="sf-group">
                {filters.grouping === 'project' ? items[0]?.project.name : key} · {totals.get(key)}
              </div>
            )}
            {items.map((task) => (
              <Link
                key={task.id}
                className="sf-card"
                to={taskPath(task.id)}
                aria-current={selected === task.id ? 'page' : undefined}
                onClick={onSelect}
              >
                {unseen.has(task.id) && (
                  <b data-state={unseen.get(task.id)}>{unseen.get(task.id)} · </b>
                )}
                <Card
                  task={task}
                  branch={branch(task.physical_cwd)}
                  grouped={filters.grouping === 'project'}
                />
              </Link>
            ))}
          </section>
        ))}
        {list.hasNextPage && (
          <Button block disabled={list.isFetching} onClick={() => list.fetchNextPage()}>
            Load more
          </Button>
        )}
      </div>
    </>
  );
}
