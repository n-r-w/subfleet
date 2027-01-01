import { hashKey, useQuery } from '@tanstack/react-query';
import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, type ChangesOptions, type DiffOptions, fetchChanges } from '../../api/client';
import { type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import type { DiffSelection } from '../../state/diffRoute';
import { retryRead } from '../../state/readFeedback';

import {
  monitorOwner,
  useMonitorConnected,
  useMonitorInterest,
} from '../../state/useLiveWorkspace';
import { useRetainedQueryError } from '../../state/useRetainedQueryError';
import type { Review } from '../../state/useReview';
import { useWorkspaceVisible, workspaceVisible } from '../../state/workspaceVisibility';
import { useCheckoutRemoval } from './useCheckoutRemoval';

/** A committed removal must be handled like a denied review read. */
const removedCheckout = new ApiError(404, 'Checkout is no longer available.');

/** Reads the selected review and coalesces monitor, outcome and focus reconciliation. */
export function useCheckout(
  target: WorkspaceTarget | undefined,
  enabled: boolean,
  outcomeCursor: number | undefined,
  scope?: ChangesOptions,
  workspaceRevision = 0,
) {
  const targetKey = target && workspaceTargetKey(target);
  const queryKey = ['changes', targetKey, scope?.base, scope?.commit];
  const key = hashKey(queryKey);
  const visible = useWorkspaceVisible();
  const removed = useCheckoutRemoval(target, enabled && visible);
  const active = enabled && !!target && visible && !removed;

  // No request marker means an initial read or reconciliation after another action.
  type Trigger = { key: string; automatic: boolean };
  const flags = useRef<Trigger>(undefined);
  const completed = useRef<Trigger>(undefined);
  const selector = target && { ...monitorOwner(target, true), kind: 'git' as const };
  const { tick, reason } = useMonitorInterest(
    enabled && !removed && !scope?.commit ? selector : undefined,
  );
  const awaitsAdmission = useMonitorConnected() && !scope?.commit && reason !== 'interest_limit';
  const [focus, setFocus] = useState(0);
  const query = useQuery({
    queryKey,
    enabled: active,
    staleTime: Infinity,
    queryFn: async ({ signal }) => {
      if (!target) throw Error('Checkout is unavailable.');
      const flagsForRead = flags.current?.key === key ? flags.current : undefined;
      return fetchChanges(target, { ...scope, automatic: flagsForRead?.automatic }, signal).finally(
        () => {
          if (!signal.aborted) completed.current = flagsForRead;
        },
      );
    },
    placeholderData: (previous, query) => (query?.queryKey[1] === targetKey ? previous : undefined),
    gcTime: 0,
    retry: (count, error: Error) =>
      flags.current?.key === key && flags.current.automatic && retryRead(count, error),
    refetchOnWindowFocus: false,
  });
  const { refetch, fetchStatus } = query;
  const refresh = useCallback(
    (automatic = false) => {
      // Keep the scheduling mode across retries until this specific read settles.
      const request = { key, automatic };
      flags.current = request;
      return refetch({ cancelRefetch: false }).finally(() => {
        if (flags.current === request) flags.current = undefined;
      });
    },
    [key, refetch],
  );
  useEffect(() => {
    if (!enabled || !targetKey) return;
    const refresh = () => {
      if (workspaceVisible()) setFocus((count) => count + 1);
    };
    window.addEventListener('focus', refresh);
    return () => window.removeEventListener('focus', refresh);
  }, [enabled, targetKey]);
  const last = useRef({
    key,
    tick,
    focus,
    active,
    cursor: outcomeCursor,
    workspaceRevision,
    pending: false,
    waiting: false,
  });
  useEffect(() => {
    const prior = last.current;
    const same = prior.key === key;
    const dirty = tick !== 0 && tick !== prior.tick;
    const revealed = active && !prior.active && query.isFetched;
    const waiting = same && !dirty && awaitsAdmission && (revealed || prior.waiting);
    const pending =
      same &&
      (prior.pending ||
        revealed ||
        dirty ||
        focus !== prior.focus ||
        outcomeCursor !== prior.cursor ||
        workspaceRevision !== prior.workspaceRevision);
    const ready = pending && !waiting && active && fetchStatus === 'idle' && workspaceVisible();
    last.current = {
      key,
      tick,
      focus,
      active,
      cursor: outcomeCursor,
      workspaceRevision,
      waiting,
      pending: pending && !ready,
    };
    if (ready) void refresh(true);
  }, [
    key,
    active,
    tick,
    focus,
    outcomeCursor,
    fetchStatus,
    query.isFetched,
    workspaceRevision,
    refresh,
    awaitsAdmission,
  ]);
  const retainedError = useRetainedQueryError(key, query);
  return {
    ...query,
    refetch: useCallback(
      (options?: Parameters<typeof refetch>[0]) => {
        flags.current = undefined;
        return refetch(options);
      },
      [refetch],
    ),
    error: removed ? removedCheckout : retainedError,
    isError: removed || !!retainedError,
    ...(removed ? { data: undefined, isSuccess: false } : {}),
    removed,
    watchingGit: active && !scope?.commit,
    recoverable:
      !removed &&
      !!retainedError &&
      !!query.data &&
      !query.isPlaceholderData &&
      retryRead(0, retainedError),
    refresh: () => refresh(),
    manual: completed.current?.key === key && !completed.current.automatic,
    automatic: completed.current?.key === key && completed.current.automatic,
  };
}

/** Matches the exact comparison, allowing only an omitted base to use the resolved default. */
export function matchesDiffSelection(
  selection: DiffSelection,
  root: string,
  path: string,
  scope: DiffOptions,
  includeCombined = false,
) {
  return (
    selection.root === root &&
    selection.path === path &&
    (selection.layer === scope.layer ||
      (includeCombined &&
        selection.layer === 'local' &&
        (scope.layer === 'staged' || scope.layer === 'unstaged'))) &&
    (scope.layer !== 'committed' || (selection.base ?? scope.base) === scope.base) &&
    selection.commit === scope.commit
  );
}

/** Checkout and navigation context shared by the Changes list and diff. */
export interface CheckoutProps {
  /** Status query for the selected checkout. */
  checkout: ReturnType<typeof useCheckout>;
  /** Current review route and navigation actions. */
  review: Review;
  /** Checkout selected by the operator. */
  target: WorkspaceTarget;
  /** Whether the chat itself runs in a linked worktree. */
  linkedRoot?: boolean;
  /** Registered chat directory preferred for relative references it contains. */
  registeredBase?: string;
}
