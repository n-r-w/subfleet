import { queryOptions, useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { ApiError, fetchCheckoutStatus } from '../../api/client';
import type { ProjectWorktrees, Worktree } from '../../api/types';
import { getProjectWorktrees } from '../../api/workspace';
import { useMonitorRows, type WorktreeRowKey } from '../../state/useLiveWorkspace';
import { useWorkspaceVisible, workspaceVisible } from '../../state/workspaceVisibility';
import {
  isSelectableWorktree,
  retainPaths,
  type Unregistered,
  useProjectCounts,
  worktreeCountsQuery,
} from './worktreeCounts';

/** A result is ordered by when the observation began, not how long it took. */
interface Observation<T> {
  /** Monotonic time at request start. */
  started: number;
  /** Data observed for the requested scope. */
  data: T;
}

/** Records the generation of an authoritative read before awaiting it. */
async function observe<T>(read: () => Promise<T>): Promise<Observation<T>> {
  const started = performance.now();
  return { started, data: await read() };
}

/** Registered and physical status may advance independently on partial discovery. */
interface StatusScan extends Observation<ProjectWorktrees> {
  /** Start time of the last successful unregistered scan. */ pathsStarted: number;
}

/** Scans Git on mount and on explicit refresh, independently of live count updates. */
export function worktreeStatusQuery(key: string) {
  return queryOptions({
    queryKey: ['worktreeInitialStatus', key],
    queryFn: async ({ signal, client, queryKey }) => {
      const scan = await observe(() => getProjectWorktrees(key, true, signal, true));
      const previous = client.getQueryData<StatusScan>(queryKey);
      return {
        ...scan,
        pathsStarted: scan.data.unregistered_error ? (previous?.pathsStarted ?? 0) : scan.started,
        data: retainPaths(scan.data, previous?.data),
      };
    },
    staleTime: Infinity,
    refetchOnMount: 'always',
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
}

/** Combines bounded Git status with the authoritative lightweight membership and counts. */
export function worktreeOverview(
  status?: ProjectWorktrees,
  live?: ProjectWorktrees,
  rows: (Observation<Worktree> & {
    /** Identity requested, independent of response ID. */ key: WorktreeRowKey;
  })[] = [],
  fullStarted = 0,
  pathsStarted = fullStarted,
): ProjectWorktrees | undefined {
  const roster = live ?? status;
  if (!roster) return undefined;
  const scans = new Map<WorktreeRowKey, Worktree | Unregistered>();
  if (status) {
    scans.set('main', status.main_checkout);
    for (const tree of status.worktrees) scans.set(rowKey(tree), tree);
    for (const tree of status.unregistered_worktrees ?? []) scans.set(rowKey(tree), tree);
  }
  const observations = new Map(rows.map((row) => [row.key, row]));
  function merge<T extends Worktree | Unregistered>(tree: T): T {
    const key = rowKey(tree);
    const row = observations.get(key);
    const scan = scans.get(key);
    if (
      row &&
      row.started > ('importable' in tree ? pathsStarted : fullStarted) &&
      row.data.project_key === tree.project_key &&
      row.data.path === tree.path
    ) {
      const { branch, missing_on_disk, status } = row.data;
      if ('importable' in tree)
        return {
          ...tree,
          branch,
          status,
          detached: !branch && !missing_on_disk,
          importable: !!branch && !missing_on_disk,
        };
      return { ...tree, branch, missing_on_disk, status };
    }
    return !('missing_on_disk' in tree && tree.missing_on_disk) &&
      scan?.path === tree.path &&
      scan.branch === tree.branch
      ? { ...tree, status: scan.status }
      : tree;
  }
  const paths = roster.unregistered_worktrees?.map(merge);
  // Membership and retained Git status can fail independently, but share one retry.
  const errors = new Set<string>();
  if (roster.unregistered_error) errors.add(roster.unregistered_error);
  if (status?.unregistered_error && paths?.some((tree) => tree.status))
    errors.add(status.unregistered_error);
  return {
    ...roster,
    unregistered_error: [...errors].join(' · ') || undefined,
    main_checkout: merge(roster.main_checkout),
    worktrees: roster.worktrees.map(merge),
    unregistered_worktrees: paths,
  };
}

/** Stable request identity even for rows whose responses omit the ID. */
function rowKey(tree: Worktree | Unregistered): WorktreeRowKey {
  return 'importable' in tree ? `path:${tree.path}` : tree.id ? `id:${tree.id}` : 'main';
}

/** Watches only roster rows represented in an exposed project view or settings panel. */
export function useWorktreeOverview(
  projectKey: string,
  exposed: boolean,
  full?: StatusScan,
  live?: ProjectWorktrees,
  selected?: WorktreeRowKey,
) {
  const roster = live ?? full?.data;
  const rows = roster
    ? [
        roster.main_checkout,
        ...roster.worktrees.filter(isSelectableWorktree),
        ...(roster.unregistered_worktrees ?? []),
      ]
    : [];
  const client = useQueryClient();
  const visible = useWorkspaceVisible();
  const owners = rows.map((tree) => ({
    project_key: projectKey,
    ...('importable' in tree ? { worktree_path: tree.path } : { worktree_id: tree.id }),
  }));
  // A retained path can now be represented by its registered ID after import.
  const alias = selected?.startsWith('path:')
    ? roster?.worktrees.find(
        (tree) => `path:${tree.path}` === selected && isSelectableWorktree(tree),
      )
    : undefined;
  const ticks = useMonitorRows(exposed ? owners : [], alias ? rowKey(alias) : (selected ?? 'main'));
  const requests = rows.map((tree) => {
    const key = rowKey(tree);
    const path = 'importable' in tree ? tree.path : undefined;
    return queryOptions({
      queryKey: ['checkoutStatus', projectKey, key, tree.path],
      queryFn: async ({ signal }) => {
        try {
          const observation = await observe(() =>
            fetchCheckoutStatus(
              projectKey,
              'importable' in tree ? undefined : tree.id,
              true,
              signal,
              path,
            ),
          );
          return { ...observation, key };
        } catch (error) {
          if (path && error instanceof ApiError && [403, 409, 422].includes(error.status))
            void client.invalidateQueries({
              queryKey: worktreeCountsQuery(projectKey, 'all').queryKey,
            });
          throw error;
        }
      },
    });
  });
  const results = useQueries({
    queries: requests.map((options) => ({ ...options, enabled: false })),
  });
  const seen = useRef(new Map<string, number>());
  useEffect(() => {
    if (!exposed || !visible || !workspaceVisible()) return;
    const keys = new Set(requests.map(({ queryKey }) => JSON.stringify(queryKey)));
    for (const key of seen.current.keys()) if (!keys.has(key)) seen.current.delete(key);
    requests.forEach((request, index) => {
      const tick = ticks[index];
      const key = JSON.stringify(request.queryKey);
      if (!tick || seen.current.get(key) === tick) return;
      if (results[index]?.fetchStatus !== 'idle') return;
      seen.current.set(key, tick);
      void client.fetchQuery(request).catch(() => undefined);
    });
  }, [requests, results, ticks, exposed, visible, client]);
  const observed = results.flatMap((result) => (result.data ? [result.data] : []));
  return worktreeOverview(full?.data, live, observed, full?.started, full?.pathsStarted);
}

/** Combines project membership with the scans visible in project settings. */
export function useProjectRoster(key: string, enabled: boolean, isGit: boolean, exposed: boolean) {
  const counts = useProjectCounts(key, enabled, isGit);
  return useProjectStatus(key, counts, isGit, exposed, enabled && exposed);
}

/** Observes exposed checkout rows and requests a full scan only for visible worktree settings. */
export function useProjectStatus(
  key: string,
  counts: ReturnType<typeof useProjectCounts>,
  isGit: boolean,
  exposed: boolean,
  worktreesTabExposed: boolean,
  selected?: WorktreeRowKey,
) {
  const status = useQuery({
    ...worktreeStatusQuery(key),
    enabled: isGit && worktreesTabExposed,
  });
  const inventory = useWorktreeOverview(
    key,
    exposed && isGit,
    isGit ? status.data : undefined,
    counts.data,
    selected,
  );
  return { counts, status, inventory };
}
