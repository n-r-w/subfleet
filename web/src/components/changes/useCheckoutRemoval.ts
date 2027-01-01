import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { fetchCheckoutObservation } from '../../api/client';
import { type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import {
  isMonitorOwnerRemoved,
  monitorOwner,
  useMonitorConnected,
  useMonitorRemoval,
} from '../../state/useLiveWorkspace';

/** A locator and removals that may refer to it while its binding is being discovered. */
interface RemovalState {
  /** Logical checkout selection. */
  key?: string;
  /** Whether a removal positively identified this checkout or its owner. */
  confirmed: boolean;
  /** Linked checkout IDs reported during the selected binding read. */
  pending: readonly string[];
}

/** Matches both direct owners and task locators backed by a registered linked checkout. */
export function useCheckoutRemoval(target: WorkspaceTarget | undefined, active: boolean) {
  const key = target && workspaceTargetKey(target);
  const [state, setState] = useState<RemovalState>({ key, confirmed: false, pending: [] });
  const current = state.key === key ? state : { key, confirmed: false, pending: [] };
  if (state !== current) setState(current);
  const connected = useMonitorConnected();
  // Changes includes the root but not the linked registration ID of a task/member.
  const binding = useQuery({
    queryKey: ['checkoutObservation', key, 'binding'],
    enabled:
      active && connected && !current.confirmed && target?.kind === 'task' && !target.worktreePath,
    staleTime: Infinity,
    gcTime: 0,
    queryFn: ({ signal }) => {
      if (target?.kind !== 'task')
        throw Error('A project locator already identifies its checkout.');
      return fetchCheckoutObservation(target.taskId, target.sessionId, true, signal);
    },
  });
  const id = binding.data?.id;
  const confirmed = current.confirmed || (!!id && current.pending.includes(id));
  if (current.pending.length && (binding.isSuccess || binding.isError) && state === current) {
    setState({ key, confirmed, pending: [] });
  }
  useMonitorRemoval((items) => {
    if (!target || confirmed) return;
    if (
      items.some(
        (item) =>
          isMonitorOwnerRemoved(monitorOwner(target, true), item) ||
          (id && item.kind === 'checkout' && item.worktree_id === id),
      )
    ) {
      setState({ key, confirmed: true, pending: [] });
    } else if (target.kind === 'task' && binding.isFetching) {
      const ids = items.flatMap((item) =>
        item.kind === 'checkout' && item.worktree_id ? [item.worktree_id] : [],
      );
      if (ids.length)
        setState((previous) => ({ ...previous, pending: [...previous.pending, ...ids] }));
    }
  });
  return confirmed;
}
