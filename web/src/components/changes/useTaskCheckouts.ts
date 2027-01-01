import { skipToken, useQuery } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { fetchTaskCheckouts } from '../../api/client';
import type { TaskCheckouts } from '../../api/types';
import { useMonitorInterest } from '../../state/useLiveWorkspace';
import { useMonitorRead } from '../../state/useMonitorRead';
/** Find the exact selected member or path, including a removed delegated checkout. */
export function selectedWorkspace(
  roster: {
    /** Chat root. */ root?: TaskCheckouts['workspaces'][number];
    /** Live alternates. */ activeWorkspaces: readonly TaskCheckouts['workspaces'][number][];
    /** Removed delegated checkouts. */ removedWorkspaces: readonly TaskCheckouts['workspaces'][number][];
  },
  member?: string,
  path?: string,
) {
  if (member)
    return [...roster.activeWorkspaces, ...roster.removedWorkspaces].find((row) =>
      row.session_ids?.includes(member),
    );
  if (path)
    return roster.activeWorkspaces.find((row) => row.worktree_path === path || row.root === path);
  return roster.root;
}

/** Retain the last successful roster and the membership it actually observed together. */
export function useTaskCheckouts(
  taskId: string | undefined,
  members: string[],
  enabled: boolean,
  watchEnabled: boolean,
) {
  const signature = JSON.stringify(members);
  const { tick } = useMonitorInterest(
    watchEnabled && taskId ? { kind: 'worktrees', task_id: taskId } : undefined,
  );
  const attempted = useRef<string>(undefined);
  const query = useQuery({
    queryKey: ['taskCheckouts', taskId],
    enabled: enabled && !!taskId,
    retry: false,
    queryFn: taskId
      ? async ({ signal }) => {
          attempted.current = signature;
          return { signature, roster: await fetchTaskCheckouts(taskId, signal) };
        }
      : skipToken,
  });
  const { refetch, isFetching, data } = query;
  const settled = data?.signature === signature;
  // A member may arrive during the initial read. Retry only for a new signature, not a failed one.
  useEffect(() => {
    if (enabled && !settled && !isFetching && attempted.current !== signature) void refetch();
  }, [enabled, settled, isFetching, signature, refetch]);
  useMonitorRead(taskId ?? '', tick, query.fetchStatus, refetch, enabled && !!taskId);
  const [root, ...alternates] = data?.roster.workspaces ?? [];
  const activeWorkspaces = alternates.filter((row) => row.problem?.code !== 'missing_directory');
  const removedWorkspaces = alternates.filter((row) => row.problem?.code === 'missing_directory');
  return {
    root,
    activeWorkspaces,
    removedWorkspaces,
    data: data?.roster,
    settled,
    stale: !!data && query.isError,
    isFetching,
    error: query.error,
    refetch,
  };
}
