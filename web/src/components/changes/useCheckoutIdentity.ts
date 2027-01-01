import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef, useState } from 'react';
import { ApiError } from '../../api/client';
import { type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import { isWorkspaceFileQuery } from '../../state/useFileBrowser';
import { monitorOwner, useMonitorInterest } from '../../state/useLiveWorkspace';
import type { TaskSelection } from '../../state/useReview';
import type { useCheckout } from './useCheckout';
import { selectedWorkspace, type useTaskCheckouts } from './useTaskCheckouts';

/** Pin either implicit result so membership changes cannot rebind a mounted editor. */
export function useDetailCheckout(
  taskId: string | undefined,
  detail: string | undefined,
  explicit: TaskSelection | undefined,
  roster: ReturnType<typeof useTaskCheckouts>,
) {
  const [pinned, setPinned] = useState<{
    /** Chat owner. */ taskId: string;
    /** Transcript owner. */ detail: string;
    /** First resolved target. */ selection: TaskSelection;
  }>();
  if (!taskId || !detail || explicit) {
    if (pinned) setPinned(undefined);
    return explicit ?? ({ kind: 'root' } as const);
  }
  if (pinned?.taskId === taskId && pinned.detail === detail) return pinned.selection;
  if (!roster.settled) {
    if (pinned) setPinned(undefined);
    return undefined;
  }
  const member = selectedWorkspace(roster, detail);
  const selection: TaskSelection = member
    ? { kind: 'session', sessionId: detail }
    : { kind: 'root' };
  setPinned({ taskId, detail, selection });
  return selection;
}

/** Synchronize branch and availability without enumerating siblings on every file edit. */
export function useCheckoutIdentity(
  target: WorkspaceTarget | undefined,
  checkout: ReturnType<typeof useCheckout>,
  branch: string | undefined,
  watch: boolean,
) {
  const client = useQueryClient();
  const key = target && workspaceTargetKey(target);
  const git = watch && checkout.watchingGit;
  const coverage = useMonitorInterest(
    target && watch && !git ? { kind: 'checkout', ...monitorOwner(target, true) } : undefined,
  );
  const current =
    git && checkout.isSuccess && !checkout.isPlaceholderData ? checkout.data : undefined;
  const code = git && checkout.error instanceof ApiError ? checkout.error.review?.code : undefined;
  const disappeared = code === 'missing_directory' || code === 'stale' || code === 'protected';
  const previous = useRef<string>(undefined);
  const priorCoverage = useRef<
    | {
        /** Selector. */ key: string;
        /** Availability. */ lost: boolean;
        /** Last dirty sequence. */ tick: number;
      }
    | undefined
  >(undefined);
  const task = target?.kind === 'task' ? target.taskId : undefined;
  const project = target?.kind === 'project' ? target.projectKey : undefined;
  const observed = current?.branch;
  const fresh = !!current;
  useEffect(() => {
    if (!watch || !key) {
      previous.current = undefined;
      priorCoverage.current = undefined;
      return;
    }
    let invalidate = false,
      all = false;
    if (git) {
      priorCoverage.current = undefined;
      if (!fresh && !disappeared) return;
      // Changes omits branch for detached HEAD. Repeated mismatches must not trigger a scan loop.
      const signature = JSON.stringify([key, observed, code]);
      if (signature === previous.current) return;
      previous.current = signature;
      invalidate = disappeared || branch !== observed;
      all = disappeared;
    } else {
      previous.current = undefined;
      const prior = priorCoverage.current?.key === key ? priorCoverage.current : undefined;
      const lost = coverage.state === 'unavailable' && coverage.reason === 'target_unavailable';
      if (!lost && coverage.state !== 'ready') return;
      all = lost !== (prior?.lost ?? false);
      invalidate = all || (!lost && coverage.tick !== (prior?.tick ?? 0));
      priorCoverage.current = { key, lost, tick: coverage.tick };
    }
    if (invalidate)
      void client.invalidateQueries({
        queryKey: task ? ['taskCheckouts', task] : ['worktreeCounts', project, 'all'],
      });
    if (all)
      void client.invalidateQueries({
        predicate: (q) => isWorkspaceFileQuery(q.queryKey, (value) => value === key),
      });
  }, [
    client,
    key,
    task,
    project,
    watch,
    git,
    branch,
    observed,
    code,
    fresh,
    disappeared,
    coverage.tick,
    coverage.reason,
    coverage.state,
  ]);
  return current;
}
