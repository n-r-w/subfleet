import { useInfiniteQuery } from '@tanstack/react-query';
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { fetchTasks } from '../../api/client';
import type { TaskCard, TaskFilters } from '../../api/types';
import { useStoredValue } from '../../state/usePreference';

// Maximum initially visible rows per project when not searching.
const projectLimit = 6;

// Toggle membership in a sidebar disclosure set.
function toggle(keys: string[], key: string) {
  return keys.includes(key) ? keys.filter((item) => item !== key) : [...keys, key];
}

// Owns list filters, disclosure, and the exact row order shared with lifecycle navigation.
export function useChatList(selected?: string) {
  const [filters, setFilters] = useState<TaskFilters>({ grouping: 'project' });
  const activeGrouping = useRef(filters.grouping);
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
    queryKey: ['tasks', filters],
    initialPageParam: 0,
    queryFn: ({ signal, pageParam }) =>
      fetchTasks({ ...filters, limit: 30, offset: pageParam }, signal),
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
  const grouped = filters.grouping === 'project';
  const projects = new Map(first?.projects.map((project) => [project.key, project]));
  // Only zero-count project sections may appear before any of their cards are paged in.
  const keys = [...new Set([...totals.keys(), ...groups.keys()])].filter(
    (key) => groups.has(key) || (grouped && totals.get(key) === 0 && projects.get(key)?.registered),
  );
  const sections = keys.map((key) => {
    const items = groups.get(key) ?? [];
    const project = grouped ? (projects.get(key) ?? items[0]?.project) : undefined;
    const closed = grouped && (archived ? archiveCollapsed : collapsed).includes(key);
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
    return { key, project, closed, extra, more, visible, hidden, empty: !items.length };
  });

  function openArchive(preserveSearch = false) {
    activeGrouping.current = filters.grouping;
    if (!preserveSearch) setSearch('');
    setFilters({
      archived: true,
      grouping: 'project',
      q: preserveSearch ? search.trim() || undefined : undefined,
    });
  }

  function activeWorkspace(project?: string) {
    setSearch('');
    setFilters((prev) => ({ grouping: prev.archived ? activeGrouping.current : prev.grouping }));
    if (project) setCollapsed(collapsed.filter((key) => key !== project));
  }

  // Explicit Add project reveals a new zero-chat section even from filtered or flat views.
  function revealProject(project: string) {
    setFilters({ grouping: 'project' });
    setSearch('');
    setCollapsed(collapsed.filter((key) => key !== project));
  }

  function clearSearch() {
    setSearch('');
    setFilters((prev) => ({ ...prev, q: undefined }));
  }

  function clearFilters() {
    setSearch('');
    setFilters({ grouping: filters.grouping, archived: filters.archived });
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
    grouped,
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
