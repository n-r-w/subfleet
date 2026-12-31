import { useInfiniteQuery } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { fetchBoard } from '../../api/client';
import type { BoardResponse, ProjectSort } from '../../api/types';
import type { ProjectGroupsScope } from '../../state/useProjectGroups';
import { abbreviateHomePath } from '../../utils/format';

/** Board request bounds and timing shared with the delayed loading indicator. */
export const BOARD_DELAY = 150;
const OVERVIEW_CELL_LIMIT = 20;
const FOCUS_CELL_LIMIT = 100;
export const ALL_PROJECTS = '';

/** Formats the board project-scope option covering all projects in the active group scope. */
function formatAllInScope(scopeLabel: string, count: number) {
  return `All in ${scopeLabel} (${count})`;
}

/** Formats the unscoped board project-scope option covering all projects. */
function formatAllProjects(count: number) {
  return `All projects (${count})`;
}

/** Projects returned by the board also form the scope selector's choices. */
type Project = BoardResponse['projects'][number];

/** Scope choices carry path details only when needed to disambiguate duplicate names. */
function projectOptions(projects: readonly Project[], homePath?: string, groupScopeLabel?: string) {
  const counts = new Map<string, number>();
  for (const { name } of projects) counts.set(name, (counts.get(name) ?? 0) + 1);
  const allLabel = groupScopeLabel
    ? formatAllInScope(groupScopeLabel, projects.length)
    : formatAllProjects(projects.length);
  return [
    { value: ALL_PROJECTS, label: allLabel },
    ...projects.map(({ key, name, path }) => {
      if (!path || (counts.get(name) ?? 0) < 2) return { value: key, label: name };
      const displayPath = abbreviateHomePath(path, homePath);
      // The name is already on its own line; leave more room for the distinguishing directory.
      const suffix = `/${name}`;
      const context = displayPath.endsWith(suffix)
        ? displayPath.slice(0, -suffix.length) || '/'
        : displayPath;
      return { value: key, label: `${name} · ${displayPath}`, name, path, context };
    }),
  ];
}

/** Owns the lazy overview query and operator controls for project, search, and hidden Unstaged. */
export function useBoardOverview(projectSort: ProjectSort, projectGroups: ProjectGroupsScope) {
  const [search, setSearch] = useState('');
  const [q, setQ] = useState('');
  const [focus, setFocus] = useState<Project>();
  const [unstagedChoice, setUnstagedChoice] = useState<boolean>();
  const project = focus?.key;
  const includeUnstaged = unstagedChoice ?? true;
  const cellLimit = project ? FOCUS_CELL_LIMIT : OVERVIEW_CELL_LIMIT;
  const groupsKey = projectGroups.scopeKey;
  const selectedGroups = projectGroups.selected;
  const queryScope = { q, project, projectSort, includeUnstaged, cellLimit, groupsKey };
  const scopeKey = JSON.stringify(queryScope);
  const overview = useInfiniteQuery({
    queryKey: ['board', 'overview', queryScope] as const,
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) =>
      fetchBoard(
        {
          q: q || undefined,
          project,
          group: selectedGroups.length > 0 ? selectedGroups : undefined,
          project_sort: projectSort,
          include_unstaged: includeUnstaged,
          cell_limit: cellLimit,
          lane_offset: pageParam,
        },
        signal,
      ),
    getNextPageParam: (last, _all, offset) =>
      last.has_more_lanes && last.lanes.length > 0 ? offset + last.lanes.length : undefined,
    placeholderData: (previous, previousQuery) => {
      // Retain prior data only for column-only toggles within the exact same group and search scope.
      const previousKey = previousQuery?.queryKey[2];
      if (
        previousKey?.q === q &&
        previousKey.project === project &&
        previousKey.projectSort === projectSort &&
        previousKey.groupsKey === groupsKey
      )
        return previous;
      return undefined;
    },
  });
  const first = overview.data?.pages[0];
  const projects = first?.projects ?? [];
  const resolvedProject = projects.find(({ key }) => key === project);
  const focusedProject = resolvedProject ?? focus;
  const options = projectOptions(
    projects,
    first?.home_path,
    projectGroups.active ? projectGroups.scopeLabel : undefined,
  );
  const lanes = new Map(
    overview.data?.pages.flatMap((page) =>
      page.lanes.map((lane) => [lane.project.key, lane] as const),
    ),
  );
  const unstagedCount = first?.counts.unstaged ?? 0;
  const showUnstaged = unstagedChoice ?? unstagedCount > 0;

  useEffect(() => {
    const timer = window.setTimeout(() => setQ(search.trim()), BOARD_DELAY);
    return () => window.clearTimeout(timer);
  }, [search]);

  useEffect(() => {
    if (
      !focus ||
      !overview.isSuccess ||
      overview.isPlaceholderData ||
      overview.fetchStatus !== 'idle'
    )
      return;
    // Clear focus only after an authoritative settled response for the active group scope excludes the focused project.
    if (!projects.some((item) => item.key === focus.key)) {
      setFocus(undefined);
    }
  }, [focus, overview.fetchStatus, overview.isPlaceholderData, overview.isSuccess, projects]);

  useEffect(() => {
    if (!resolvedProject) return;
    // Keep the focused project label synchronized with authoritative board project metadata.
    setFocus((previous) => (previous?.key === resolvedProject.key ? resolvedProject : previous));
  }, [resolvedProject]);

  return {
    overview,
    scopeKey,
    first,
    projects,
    lanes,
    project,
    focusedProject,
    options,
    q,
    search,
    setSearch,
    setFocus,
    selectProject: (key: string) => {
      if (key !== project) setFocus(projects.find((item) => item.key === key));
    },
    showUnstaged,
    unstagedCount,
    toggleUnstaged: () => setUnstagedChoice(!showUnstaged),
  };
}
