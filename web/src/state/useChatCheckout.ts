import { hashKey, useQuery } from '@tanstack/react-query';
import { fetchCheckoutObservation } from '../api/client';
import { type TaskCard, workspaceTargetKey } from '../api/types';
import { useMonitorInterest } from './useLiveWorkspace';
import { useMonitorRead } from './useMonitorRead';

/** Shares a scoped observation between visible labels for the same checkout binding. */
export function useChatCheckout(task: TaskCard, exposed: boolean) {
  const tree = task.worktree;
  const enabled = exposed && !!tree?.is_linked && !tree.removed;
  // Row interests are project selectors; a chat shares the task's Git interest.
  const { tick } = useMonitorInterest(enabled ? { task_id: task.id, kind: 'git' } : undefined);
  const queryKey = [
    'checkoutObservation',
    workspaceTargetKey({ kind: 'task', taskId: task.id }),
    tree?.id,
    tree?.path,
  ];
  const { data, fetchStatus, refetch } = useQuery({
    queryKey,
    queryFn: ({ signal }) => fetchCheckoutObservation(task.id, undefined, true, signal),
    enabled: false,
    retry: false,
  });
  useMonitorRead(
    hashKey(queryKey),
    tick,
    fetchStatus,
    () => void refetch({ cancelRefetch: false }),
    enabled,
  );
  return tree && !tree.removed && data?.path === tree.path && data.id === tree.id
    ? { ...tree, branch: data.branch, removed: data.removed }
    : tree;
}
