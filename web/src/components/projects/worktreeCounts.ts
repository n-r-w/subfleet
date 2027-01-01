import { queryOptions, useQuery } from '@tanstack/react-query';
import type { ProjectWorktrees, Worktree } from '../../api/types';
import { getProjectWorktrees } from '../../api/workspace';
import { useMonitorInterest } from '../../state/useLiveWorkspace';
import { useMonitorRead } from '../../state/useMonitorRead';

/** Live linked checkout without a registration ID. */
export type Unregistered = NonNullable<ProjectWorktrees['unregistered_worktrees']>[number];

/** A discovery failure cannot revoke paths, but registration takes precedence. */
export function retainPaths(data: ProjectWorktrees, previous?: ProjectWorktrees): ProjectWorktrees {
  if (!data.unregistered_error) return data;
  const registered = new Set(data.worktrees.map((tree) => tree.path));
  return {
    ...data,
    unregistered_worktrees: previous?.unregistered_worktrees?.filter(
      (tree) => !registered.has(tree.path),
    ),
  };
}

/** Reads the live checkout roster and chat counts without full Git status; 'all' includes Git worktree discovery. */
export function worktreeCountsQuery(
  key: string | undefined,
  scope: 'all' | 'registered' = 'registered',
) {
  return queryOptions({
    queryKey: ['worktreeCounts', key, scope],
    queryFn: async ({ signal, client, queryKey }) => {
      const data = await getProjectWorktrees(key ?? '', false, signal, scope === 'all');
      return retainPaths(data, client.getQueryData<ProjectWorktrees>(queryKey));
    },
  });
}

/** Selectable Project View checkouts exclude lingering provisioning diagnostics. */
export function isSelectableWorktree(
  tree: Worktree,
): tree is Worktree & { /** Registered linked checkout ID. */ id: string } {
  return !!tree.id && tree.cleanup_diagnostic === undefined;
}

/** Refreshes project membership and counts on worktree notifications. */
export function useProjectCounts(key: string, enabled: boolean, isGit: boolean) {
  const counts = useQuery({ ...worktreeCountsQuery(key, 'all'), enabled });
  const { tick } = useMonitorInterest(
    enabled && isGit ? { kind: 'worktrees', project_key: key } : undefined,
  );
  useMonitorRead(key, tick, counts.fetchStatus, counts.refetch, enabled && isGit);
  return counts;
}
