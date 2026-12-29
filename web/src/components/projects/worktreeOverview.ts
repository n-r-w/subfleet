import { queryOptions, useQueries, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { fetchCheckoutStatus } from '../../api/client';
import { type ProjectWorktrees, type Worktree, workspaceTargetKey } from '../../api/types';
import { getProjectWorktrees } from '../../api/workspace';
import { useMonitorRows } from '../../state/useLiveWorkspace';
import { useWorkspaceVisible, workspaceVisible } from '../../state/workspaceVisibility';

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

/** Reads the live checkout roster and chat counts without scanning Git. */
export function worktreeCountsQuery(key: string | undefined) {
  return queryOptions({
    queryKey: ['worktreeCounts', key],
    queryFn: ({ signal }) => getProjectWorktrees(key ?? '', false, signal),
    retry: false,
  });
}

/** Scans Git on mount and on explicit refresh, independently of live count updates. */
export function worktreeStatusQuery(key: string) {
  return queryOptions({
    queryKey: ['worktrees', key, 'status'],
    queryFn: ({ signal }) => observe(() => getProjectWorktrees(key, true, signal)),
    staleTime: Infinity,
    refetchOnMount: 'always',
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: false,
  });
}

/** Combines bounded Git status with the authoritative lightweight membership and counts. */
export function worktreeOverview(
  status?: ProjectWorktrees,
  live?: ProjectWorktrees,
  rows: Observation<Worktree>[] = [],
  fullStarted = 0,
): ProjectWorktrees | undefined {
  const roster = live ?? status;
  if (!roster) return undefined;
  const scans = new Map(status?.worktrees.map((tree) => [tree.id, tree]));
  const observations = new Map(rows.map((row) => [row.data.id, row]));
  function merge(tree: Worktree, scan?: Worktree) {
    const row = observations.get(tree.id);
    if (
      row &&
      row.started > fullStarted &&
      row.data.project_key === tree.project_key &&
      row.data.path === tree.path
    ) {
      const { branch, missing_on_disk, status } = row.data;
      return { ...tree, branch, missing_on_disk, status };
    }
    // An older full scan may describe another branch or a path the roster no longer admits.
    return !tree.missing_on_disk && scan?.path === tree.path && scan.branch === tree.branch
      ? { ...tree, status: scan.status }
      : tree;
  }
  return {
    main_checkout: merge(roster.main_checkout, status?.main_checkout),
    worktrees: roster.worktrees.map((tree) => merge(tree, scans.get(tree.id))),
  };
}

/** Watches only roster rows represented in an exposed project view or settings panel. */
export function useWorktreeOverview(
  projectKey: string,
  exposed: boolean,
  full?: Observation<ProjectWorktrees>,
  live?: ProjectWorktrees,
  selectedId?: string,
) {
  const roster = live ?? full?.data;
  const rows = roster
    ? [roster.main_checkout, ...roster.worktrees.filter(isSelectableWorktree)]
    : [];
  const client = useQueryClient();
  const visible = useWorkspaceVisible();
  const ticks = useMonitorRows(
    exposed ? rows.map((row) => ({ project_key: projectKey, worktree_id: row.id })) : [],
    selectedId,
  );
  const requests = rows.map(({ id, path }) =>
    queryOptions({
      queryKey: [
        'checkoutStatus',
        workspaceTargetKey({ kind: 'project', projectKey, worktreeId: id }),
        path,
      ],
      queryFn: ({ signal }) => observe(() => fetchCheckoutStatus(projectKey, id, true, signal)),
      retry: false,
    }),
  );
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
  const observed = results.flatMap((result) => (result.isSuccess ? [result.data] : []));
  return worktreeOverview(full?.data, live, observed, full?.started);
}

/** Selectable Project View checkouts exclude lingering provisioning diagnostics. */
export function isSelectableWorktree(
  tree: Worktree,
): tree is Worktree & { /** Registered linked checkout ID. */ id: string } {
  return !!tree.id && tree.cleanup_diagnostic === undefined;
}
