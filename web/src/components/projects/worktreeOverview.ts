import { queryOptions } from '@tanstack/react-query';
import type { ProjectWorktrees, Worktree } from '../../api/types';
import { getProjectWorktrees } from '../../api/workspace';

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
    queryFn: ({ signal }) => getProjectWorktrees(key, true, signal),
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
): ProjectWorktrees | undefined {
  if (!live || !status) return live ?? status;
  const scans = new Map(status.worktrees.map((tree) => [tree.id, tree]));
  function merge(tree: Worktree, scan?: Worktree) {
    // Status can arrive late or describe an earlier branch, but must never override the live roster.
    return !tree.missing_on_disk && scan?.path === tree.path && scan.branch === tree.branch
      ? { ...tree, status: scan.status }
      : tree;
  }
  return {
    main_checkout: merge(live.main_checkout, status.main_checkout),
    worktrees: live.worktrees.map((tree) => merge(tree, scans.get(tree.id))),
  };
}

/** Selectable Project View checkouts exclude lingering provisioning diagnostics. */
export function isSelectableWorktree(
  tree: Worktree,
): tree is Worktree & { /** Registered linked checkout ID. */ id: string } {
  return !!tree.id && tree.cleanup_diagnostic === undefined;
}
