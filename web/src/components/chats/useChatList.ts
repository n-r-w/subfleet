import { replaceEqualDeep, useInfiniteQuery } from '@tanstack/react-query';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { fetchTasks } from '../../api/client';
import type { FleetActivity, ProjectSort, TaskCard, TaskFilters, TaskSort } from '../../api/types';
import { useFrozenWhilePressed } from '../../state/useFrozenWhilePressed';
import { usePreference, useStoredValue } from '../../state/usePreference';
import { useWorkStages } from '../../state/useWorkStages';
import { isParkedStage, UNSTAGED_STAGE_TOKEN } from '../workstages/workStageMeta';

// Maximum initially visible rows per project when not searching.
const projectLimit = 6;

/** Stable selection when no stage filter is configured. */
const noStages: string[] = [];

// Shared preference and supported sort values for Chats and Archive.
const projectSortPreference = 'subfleet:project-sort';
export const latestChatSort = 'latest_chat';
export const projectNameSort = 'name';

/** Active in-project order and parked disclosure preferences. */
const taskSortPreference = 'subfleet:task-sort';
const foldParkedPreference = 'subfleet:fold-parked';
const expandedParkedPreference = 'subfleet:expanded-parked-projects';

/** Defaults to stage ordering and retains newest order as the alternate. */
export const stageTaskSort = 'stage';
/** Uses creation time inside each project, without live activity reshuffling. */
export const createdTaskSort = 'created';

/** Parses persisted project disclosure keys. */
function parseProjectKeys(raw: string): string[] {
  const value: unknown = JSON.parse(raw);
  return Array.isArray(value) ? value.filter((key) => typeof key === 'string') : [];
}

// Toggle membership in a sidebar disclosure set.
function toggle(keys: string[], key: string) {
  return keys.includes(key) ? keys.filter((item) => item !== key) : [...keys, key];
}

// Owns list filters, disclosure, and the exact row order shared with lifecycle navigation.
export function useChatList(selected?: string, routeTarget?: string) {
  const routeTargetRef = useRef(routeTarget);
  // Tracks explicit user sidebar toggles so late task confirmations for the same route cannot override them.
  const manualTargetRef = useRef<string | undefined>(undefined);
  useLayoutEffect(() => {
    if (routeTargetRef.current === routeTarget) return;
    routeTargetRef.current = routeTarget;
    manualTargetRef.current = undefined;
  }, [routeTarget]);
  const [projectSort, setProjectSort] = usePreference<ProjectSort>(
    projectSortPreference,
    latestChatSort,
    projectNameSort,
  );
  const [taskSort, setTaskSort] = usePreference<TaskSort>(
    taskSortPreference,
    stageTaskSort,
    createdTaskSort,
  );
  const [foldParked, setFoldParked] = useStoredValue(
    foldParkedPreference,
    true,
    (raw) => raw !== 'false',
  );
  const [expandedParked, setExpandedParked] = useStoredValue<string[]>(
    expandedParkedPreference,
    [],
    parseProjectKeys,
    JSON.stringify,
  );
  const [filters, setFilters] = useState<
    Omit<TaskFilters, 'project_sort' | 'task_sort' | 'parked_last'>
  >({});
  const [filtersOpen, setFiltersOpen] = useState(false);
  const archived = filters.archived === true;
  const [search, setSearch] = useState('');
  const [collapsed, setCollapsed] = useStoredValue<string[]>(
    'subfleet:collapsed-projects',
    [],
    parseProjectKeys,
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

  const selectedStages = filters.stage ?? noStages;
  const hasStageFilter = selectedStages.some((id) => id !== UNSTAGED_STAGE_TOKEN);
  const catalog = useWorkStages((!archived && filtersOpen) || hasStageFilter);
  useEffect(() => {
    // A cached result or failed background refresh is not evidence that a selection was deleted.
    if (!hasStageFilter || !catalog.isSuccess || !catalog.isFetchedAfterMount || catalog.isFetching)
      return;
    const valid = new Set(catalog.data.stages.map((stage) => stage.id));
    setFilters((prev) => {
      const stage = prev.stage?.filter((id) => id === UNSTAGED_STAGE_TOKEN || valid.has(id));
      return stage?.length === prev.stage?.length
        ? prev
        : { ...prev, stage: stage?.length ? stage : undefined };
    });
  }, [
    catalog.data,
    catalog.isSuccess,
    catalog.isFetchedAfterMount,
    catalog.isFetching,
    hasStageFilter,
  ]);

  const folding = !archived && foldParked && !filters.q && selectedStages.length === 0;
  const parkedLast = folding && taskSort === createdTaskSort;
  const request = {
    ...filters,
    project_sort: projectSort,
    task_sort: archived ? createdTaskSort : taskSort,
    parked_last: parkedLast,
  };
  const activityReqRef = useRef(0);
  const activityCutoffRef = useRef(0);
  const [activity, setActivity] = useState<FleetActivity | undefined>(undefined);
  const list = useInfiniteQuery({
    queryKey: ['tasks', request],
    initialPageParam: 0,
    queryFn: async ({ signal, pageParam }) => {
      activityReqRef.current += 1;
      const reqId = activityReqRef.current;
      const res = await fetchTasks({ ...request, limit: 30, offset: pageParam }, signal);
      // Accept daemon-wide activity only from opening-page responses issued after the latest cutoff.
      if (pageParam === 0 && res.activity && reqId > activityCutoffRef.current) {
        activityCutoffRef.current = reqId;
        setActivity(res.activity);
      }
      return res;
    },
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
    selectedStages.length > 0,
  ].filter(Boolean).length;

  const { cards, totals, projectedSections } = useMemo(() => {
    const cards = new Map(
      pages?.flatMap((page) => page.tasks.map((card) => [card.task.id, card] as const)),
    );
    const groupSummaries = new Map(
      pages?.flatMap((page) => page.groups.map((group) => [group.key, group] as const)),
    );
    // Only the opening page supplies a group's tail; continuation summaries still update totals.
    const remainingByGroup = new Map<string, string[]>();
    for (const page of pages ?? []) {
      for (const group of page.groups) {
        if (group.remaining_task_ids) remainingByGroup.set(group.key, group.remaining_task_ids);
      }
    }
    const totals = new Map(Array.from(groupSummaries, ([key, group]) => [key, group.count]));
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
    const projectedSections = keys.flatMap((key) => {
      const items = groups.get(key) ?? [];
      const project = projects.get(key) ?? items[0]?.project;
      if (!project) return [];
      const closed = (archived ? archiveCollapsed : collapsed).includes(key);
      const parkedCards = folding
        ? items.filter((task) => isParkedStage(task.work_stage?.category))
        : [];
      const primary = parkedCards.length
        ? items.filter((task) => !isParkedStage(task.work_stage?.category))
        : items;
      const extra =
        !filters.q && !selectedStages.length ? Math.max(0, primary.length - projectLimit) : 0;
      const more = full.includes(key);
      let visiblePrimary = primary;
      if (closed) visiblePrimary = [];
      else if (extra && !more) {
        visiblePrimary = primary.slice(0, projectLimit);
        const current = primary.find((task) => task.id === selected);
        if (current && !visiblePrimary.includes(current))
          visiblePrimary[projectLimit - 1] = current;
      }
      const { waiting_count: waiting = 0, on_hold_count: onHold = 0 } =
        groupSummaries.get(key) ?? {};
      const parkedOpen = !closed && expandedParked.includes(key);
      const parked =
        folding && (parkedCards.length > 0 || waiting + onHold > 0)
          ? {
              open: parkedOpen,
              cards: parkedCards,
              waiting,
              onHold,
              remaining: Math.max(0, waiting + onHold - parkedCards.length),
            }
          : undefined;
      const visible = parked?.open ? [...visiblePrimary, ...parked.cards] : visiblePrimary;
      const hidden = closed ? items : primary.filter((task) => !visiblePrimary.includes(task));
      return [
        {
          key,
          project,
          closed,
          extra,
          more,
          visible,
          hidden,
          // Loaded cards already contribute their status and unread state through the hidden items.
          unloadedIds:
            closed && !archived
              ? remainingByGroup.get(key)?.filter((id) => !cards.has(id))
              : undefined,
          parked,
          primaryCount: visiblePrimary.length,
          empty: !items.length,
        },
      ];
    });
    return { cards, totals, projectedSections };
  }, [
    pages,
    first,
    archived,
    archiveCollapsed,
    collapsed,
    folding,
    filters.q,
    selectedStages.length,
    full,
    selected,
    expandedParked,
  ]);
  // Render and choose lifecycle neighbors from the same press-stable row order.
  const { value: sections, onPointerDown } = useFrozenWhilePressed(projectedSections, true);

  // Expands a collapsed active project section without altering unrelated disclosure entries.
  function expandActiveProject(project?: string) {
    if (project && collapsed.includes(project)) {
      setCollapsed(collapsed.filter((key) => key !== project));
    }
  }

  function openArchive(preserveSearch = false) {
    manualTargetRef.current = routeTargetRef.current;
    if (!preserveSearch) setSearch('');
    setFilters({
      archived: true,
      q: preserveSearch ? search.trim() || undefined : undefined,
    });
  }

  function activeWorkspace(project?: string) {
    manualTargetRef.current = routeTargetRef.current;
    setSearch('');
    setFilters({});
    expandActiveProject(project);
  }

  // Synchronizes Active/Archive sidebar mode with navigated task state unless overridden manually for this route.
  function syncView(targetArchived: boolean, project?: string, forceReveal = false) {
    if (
      manualTargetRef.current !== undefined &&
      manualTargetRef.current === routeTargetRef.current
    ) {
      return;
    }
    manualTargetRef.current = undefined;
    const modeMismatch = targetArchived !== archived;
    if (!modeMismatch && !forceReveal) return;
    setSearch('');
    setFilters(targetArchived ? { archived: true } : {});
    if (!project) return;
    if (targetArchived) {
      setArchiveCollapsed((keys) =>
        keys.includes(project) ? keys.filter((key) => key !== project) : keys,
      );
    } else {
      expandActiveProject(project);
    }
  }

  // Explicit Add project reveals a new zero-chat section even from a filtered view.
  function revealProject(project: string) {
    setFilters({});
    setSearch('');
    expandActiveProject(project);
  }

  function clearSearch() {
    setSearch('');
    setFilters((prev) => ({ ...prev, q: undefined }));
  }

  function clearFilters() {
    setSearch('');
    setFilters({ archived: filters.archived });
  }

  // Keep view actions stable while they read the last committed preferences and filters.
  const handlers = {
    setProjectSort,
    setTaskSort,
    setFoldParked,
    openArchive,
    activeWorkspace,
    syncView,
    revealProject,
    clearSearch,
    clearFilters,
    toggleCollapsed: (key: string) => {
      if (archived) setArchiveCollapsed((keys) => toggle(keys, key));
      else setCollapsed(toggle(collapsed, key));
    },
    toggleParked: (key: string) => setExpandedParked(toggle(expandedParked, key)),
  };
  const latest = useRef(handlers);
  useLayoutEffect(() => {
    latest.current = handlers;
  });
  const actions = useMemo(
    () => ({
      setProjectSort: (sort: ProjectSort) => latest.current.setProjectSort(sort),
      setTaskSort: (sort: TaskSort) => latest.current.setTaskSort(sort),
      setFoldParked: (fold: boolean) => latest.current.setFoldParked(fold),
      openArchive: (preserveSearch?: boolean) => latest.current.openArchive(preserveSearch),
      activeWorkspace: (project?: string) => latest.current.activeWorkspace(project),
      syncView: (archived: boolean, project?: string, forceReveal?: boolean) =>
        latest.current.syncView(archived, project, forceReveal),
      revealProject: (project: string) => latest.current.revealProject(project),
      clearSearch: () => latest.current.clearSearch(),
      clearFilters: () => latest.current.clearFilters(),
      // Invalidates cached global activity on disconnect so reconnect waits for a fresh server snapshot.
      markActivityStale: () => {
        activityCutoffRef.current = activityReqRef.current;
        setActivity(undefined);
      },
      toggleCollapsed: (key: string) => latest.current.toggleCollapsed(key),
      toggleParked: (key: string) => latest.current.toggleParked(key),
      toggleFull: (key: string) => setFull((keys) => toggle(keys, key)),
      setSelectedStages: (stage: string[]) =>
        setFilters((prev) => ({
          ...prev,
          stage: stage.length ? [...new Set(stage)].sort() : undefined,
        })),
    }),
    [],
  );
  const next = {
    ...actions,
    list,
    fleetCut: first?.fleet_cut,
    awaitingFleetCut: list.isPending && list.isFetching,
    // The selected card identifies a draft target before its history arrives.
    selectedCard: selected ? cards.get(selected)?.task : undefined,
    filters,
    setFilters,
    archived,
    search,
    setSearch,
    sections,
    onPointerDown,
    listScope: JSON.stringify(request),
    totals,
    projectSort,
    taskSort,
    catalog,
    selectedStages,
    filtersOpen,
    setFiltersOpen,
    foldParked,
    first,
    activity,
    archivedCount,
    activeFilterCount,
    homePath: first?.home_path,
    hostUser: first?.host_user,
  };
  // Query observers return fresh wrappers even when all of their fields are unchanged.
  const previous = useRef(next);
  const view = replaceEqualDeep(previous.current, next);
  useLayoutEffect(() => {
    previous.current = view;
  }, [view]);
  return view;
}
