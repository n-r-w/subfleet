import { hashKey, useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { fetchCheckoutObservation } from '../api/client';
import { type TaskCard, workspaceTargetKey } from '../api/types';
import { isSelectableWorktree, worktreeCountsQuery } from '../components/projects/worktreeOverview';
import {
  isMonitorOwnerRemoved,
  useMonitorConnected,
  useMonitorInterest,
  useMonitorRemoval,
} from './useLiveWorkspace';
import { useMonitorRead } from './useMonitorRead';
import { useWorkspaceVisible } from './workspaceVisibility';

/** Shares a scoped observation between visible labels for the same checkout binding. */
export function useChatCheckout(task: TaskCard, exposed: boolean) {
  const tree = task.worktree;
  const project = task.project.key;
  const id = tree?.id;
  const queryKey = [
    'checkoutObservation',
    workspaceTargetKey({ kind: 'task', taskId: task.id }),
    tree?.id,
    tree?.path,
  ];
  const key = hashKey(queryKey);
  const [retiredKey, setRetiredKey] = useState<string>();
  const retired = retiredKey === key;
  const visible = useWorkspaceVisible();
  const connected = useMonitorConnected();
  const needsRegistration = !!(tree?.is_linked && tree.removed && id && tree.path);
  // The card's removed bit conflates durable retirement and a missing directory. The roster owns readiness.
  const roster = useQuery({
    ...worktreeCountsQuery(project),
    enabled: exposed && visible && connected && !retired && needsRegistration,
  });
  const registered =
    needsRegistration &&
    roster.isSuccess &&
    roster.isFetchedAfterMount &&
    roster.data.worktrees.some(
      (row) => row.id === id && row.path === tree?.path && isSelectableWorktree(row),
    );
  const enabled = exposed && !retired && !!(tree?.is_linked && (!tree.removed || registered));
  // A chat shares the task's Git interest and uses the binding identity for committed removal.
  const { tick } = useMonitorInterest(enabled ? { task_id: task.id, kind: 'git' } : undefined);
  useMonitorRemoval((items) => {
    if (
      items.some((item) =>
        isMonitorOwnerRemoved({ task_id: task.id, project_key: project, worktree_id: id }, item),
      )
    ) {
      setRetiredKey(key);
    }
  });
  const { data, fetchStatus, refetch } = useQuery({
    queryKey,
    queryFn: ({ signal }) => fetchCheckoutObservation(task.id, undefined, true, signal),
    enabled: false,
    retry: false,
  });
  useMonitorRead(key, tick, fetchStatus, () => void refetch({ cancelRefetch: false }), enabled);
  if (!tree) return undefined;
  if (retired) return { ...tree, removed: true };
  if ((tree.removed && !registered) || !data || data.path !== tree.path || data.id !== id)
    return tree;
  // Scoped observations do not inspect branch recovery when the directory is absent.
  if (data.removed && tree.removed) return tree;
  return {
    ...tree,
    branch: data.branch,
    removed: data.removed,
    branch_exists: data.branch_exists,
    branch_occupied: data.branch_occupied,
  };
}
