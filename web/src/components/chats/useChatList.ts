import { useInfiniteQuery } from '@tanstack/react-query';
import { useEffect, useLayoutEffect, useState } from 'react';
import { fetchTasks } from '../../api/client';
import type { ProjectSort, TaskCard, TaskFilters } from '../../api/types';
import { usePreference, useStoredValue } from '../../state/usePreference';

// Maximum initially visible rows per project when not searching.
const projectLimit = 6;

// Shared preference and supported sort values for Chats and Archive.
const projectSortPreference = 'subfleet:project-sort';
export const latestChatSort = 'latest_chat';
export const projectNameSort = 'name';

// Toggle membership in a sidebar disclosure set.
function toggle(keys: string[], key: string) {
  return keys.includes(key) ? keys.filter((item) => item !== key) : [...keys, key];
}

// Owns list filters, disclosure, and the exact row order shared with lifecycle navigation.
export function useChatList(selected?: string) {
  const [projectSort, setProjectSort] = usePreference<ProjectSort>(
    projectSortPreference,
    latestChatSort,
    projectNameSort,
  );
  const [filters, setFilters] = useState<Omit<TaskFilters, 'project_sort'>>({});
  const archived = filters.archived === true;
  const [search, setSearch] = useState('');
  const [collapsed, setCollapsed] = useStoredValue<string[]>(
    'subfleet:collapsed-projects',
    [],
    (raw) => {
      const value = JSON.parse(raw);
      return Array.isArray(value) ? value : [];
    },
    JSON.stringify,
  );
  const [archiveCollapsed, setArchiveCollapsed] = useState<string[]>([]);
  const [full, setFull] = useState<string[]>([]);
  useEffect(() => {
    const q = search.trim() || undefined;
    const timer = setTimeout(
      () => setFilters((prev) => (prev.q === q ? prev : { ...prev, q })),
      200,
    );
    return () => clearTimeout(timer);
  }, [search]);

  const list = useInfiniteQuery({
    queryKey: ['tasks', filters, projectSort],
    initialPageParam: 0,
    queryFn: ({ signal, pageParam }) =>
      fetchTasks({ ...filters, project_sort: projectSort, limit: 30, offset: pageParam }, signal),
    getNextPageParam: (last, _pages, offset) =>
      last.has_more ? offset + last.tasks.length : undefined,
  });
  const pages = list.data?.pages;
  const first = pages?.[0];
  // Archive totals are independent of filters, so keep the last count while switching queries.
  const [lastArchivedCount, setLastArchivedCount] = useState(0);
  const archivedCount = first?.archived_count ?? lastArchivedCount;
  useLayoutEffect(() => {
    if (archivedCount !== lastArchivedCount) setLastArchivedCount(archivedCount);
  }, [archivedCount, lastArchivedCount]);
  const activeFilterCount = [
    filters.project,
    filters.checkout,
    filters.active_workflow,
    filters.hide_external,
  ].filter(Boolean).length;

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
  const projects = new Map(first?.projects.map((project) => [project.key, project]));
  // Only zero-count project sections may appear before any of their cards are paged in.
  const keys = [...new Set([...totals.keys(), ...groups.keys()])].filter(
    (key) => groups.has(key) || (totals.get(key) === 0 && projects.get(key)?.registered),
  );
  const sections = keys.flatMap((key) => {
    const items = groups.get(key) ?? [];
    const project = projects.get(key) ?? items[0]?.project;
    if (!project) return [];
    const closed = (archived ? archiveCollapsed : collapsed).includes(key);
    const extra = !filters.q ? Math.max(0, items.length - projectLimit) : 0;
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
    return [{ key, project, closed, extra, more, visible, hidden, empty: !items.length }];
  });

  function openArchive(preserveSearch = false) {
    if (!preserveSearch) setSearch('');
    setFilters({
      archived: true,
      q: preserveSearch ? search.trim() || undefined : undefined,
    });
  }

  function activeWorkspace(project?: string) {
    setSearch('');
    setFilters({});
    if (project) setCollapsed(collapsed.filter((key) => key !== project));
  }

  // Explicit Add project reveals a new zero-chat section even from a filtered view.
  function revealProject(project: string) {
    setFilters({});
    setSearch('');
    setCollapsed(collapsed.filter((key) => key !== project));
  }

  function clearSearch() {
    setSearch('');
    setFilters((prev) => ({ ...prev, q: undefined }));
  }

  function clearFilters() {
    setSearch('');
    setFilters({ archived: filters.archived });
  }

  return {
    list,
    filters,
    setFilters,
    archived,
    search,
    setSearch,
    sections,
    totals,
    projectSort,
    setProjectSort,
    first,
    archivedCount,
    activeFilterCount,
    homePath: first?.home_path,
    openArchive,
    activeWorkspace,
    revealProject,
    clearSearch,
    clearFilters,
    toggleCollapsed: (key: string) => {
      if (archived) setArchiveCollapsed((keys) => toggle(keys, key));
      else setCollapsed(toggle(collapsed, key));
    },
    toggleFull: (key: string) => setFull((keys) => toggle(keys, key)),
  };
}
