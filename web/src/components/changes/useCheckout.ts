import { hashKey, useQuery, useQueryClient } from '@tanstack/react-query';
import { createElement, Fragment, useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, type ChangesOptions, type DiffOptions, fetchChanges } from '../../api/client';
import { type Changes, type Diff, type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import type { DiffSelection } from '../../state/diffRoute';
import { retryRead } from '../../state/readFeedback';
import type { TaskState } from '../../state/taskHistory';
import {
  monitorOwner,
  useMonitorConnected,
  useMonitorInterest,
} from '../../state/useLiveWorkspace';
import { useRetainedQueryError } from '../../state/useRetainedQueryError';
import type { Review } from '../../state/useReview';
import { useWorkspaceVisible, workspaceVisible } from '../../state/workspaceVisibility';
import { isInsideDirectory, normalizePosixPath } from '../../utils/fileReferences';
import { DisclosureSummary } from '../ui/Disclosure';
import { useCheckoutRemoval } from './useCheckoutRemoval';

/** A committed removal must be handled like a denied review read. */
const removedCheckout = new ApiError(404, 'Checkout is no longer available.');

/** Merges a selected-only observation into the previously loaded workspace roster. */
function mergeSelectedWorkspaces(
  previous: Changes['workspaces'] | undefined,
  fresh: Changes['workspaces'] | undefined,
) {
  return (previous ?? []).map((row) => {
    const selected = fresh?.find((current) => current.session_id === row.session_id);
    return selected ? { ...selected, session_count: row.session_count, shared: row.shared } : row;
  });
}

/** Reads the selected review and coalesces monitor, outcome and focus reconciliation. */
export function useCheckout(
  target: WorkspaceTarget | undefined,
  snapshot: TaskState | undefined,
  enabled: boolean,
  outcomeCursor: number | undefined,
  scope?: ChangesOptions,
  workspaceRevision = 0,
) {
  const targetKey = target && workspaceTargetKey(target);
  const queryKey = [
    'changes',
    targetKey,
    snapshot?.sessions.map((member) => member.id),
    scope?.base,
    scope?.commit,
  ];
  const key = hashKey(queryKey);
  const visible = useWorkspaceVisible();
  const removed = useCheckoutRemoval(target, enabled && visible);
  const active = enabled && !!target && visible && !removed;
  const client = useQueryClient();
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
      const previous = client.getQueryData<Awaited<ReturnType<typeof fetchChanges>>>(queryKey);
      const selectedOnly = target.kind === 'task' && (!!flagsForRead?.automatic || !!previous);
      let fresh: Changes;
      try {
        fresh = await fetchChanges(
          target,
          { ...scope, selectedOnly, automatic: flagsForRead?.automatic },
          signal,
        ).finally(() => {
          if (!signal.aborted) completed.current = flagsForRead;
        });
      } catch (reason) {
        if (selectedOnly && previous && reason instanceof ApiError && reason.review) {
          // A failed selected-only refresh still carries only the selected origin, not a new roster.
          throw new ApiError(
            reason.status,
            reason.detail,
            reason.field,
            reason.scope,
            {
              ...reason.review,
              root_branch: target.sessionId
                ? (previous.root_branch ?? reason.review.root_branch)
                : (reason.review.root_branch ?? previous.root_branch),
              root_path: target.sessionId
                ? (previous.root_path ?? reason.review.root_path)
                : (reason.review.root_path ?? previous.root_path),
              workspaces: mergeSelectedWorkspaces(previous.workspaces, reason.review.workspaces),
            },
            reason.activeWork,
          );
        }
        throw reason;
      }
      signal.throwIfAborted();
      if (!selectedOnly || !previous) return fresh;
      // A selected projection never replaces the independently read navigation roster.
      return {
        ...fresh,
        host_user: fresh.host_user ?? previous.host_user,
        root_branch: target.sessionId ? previous.root_branch : fresh.root_branch,
        root_path: target.sessionId ? previous.root_path : fresh.root_path,
        workspaces: mergeSelectedWorkspaces(previous.workspaces, fresh.workspaces),
      };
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

/** Local status displayed in Changes and returned with a patch. */
type FileChange = Diff['file'];

/** Human-readable Git status labels. */
const statuses: Record<string, string> = {
  M: 'Modified',
  A: 'Added',
  D: 'Deleted',
  R: 'Renamed',
  C: 'Copied',
  U: 'Unmerged',
  T: 'Type changed',
};

/** Human-readable preview classifications. */
export const previews = {
  text: 'Text',
  binary: 'Binary',
  oversized: 'Too large',
  conflict: 'Conflict',
  submodule: 'Submodule',
  inaccessible: 'Cannot read',
};

/** Combined layer badges for legacy local diffs and file rows. */
export function Layers({
  file,
  layer,
  committed,
}: {
  /** Local diff layers. */ file: FileChange;
  /** Requested layer selector. */ layer?: DiffOptions['layer'];
  /** Status and counts for a historical diff. */ committed?: Diff['committed_layer'];
}) {
  const local = !layer || layer === 'local';
  return createElement(
    Fragment,
    null,
    (
      [
        ['Staged', local || layer === 'staged' ? file.index : undefined],
        ['Unstaged', local || layer === 'unstaged' ? file.worktree : undefined],
        ['Committed', committed],
      ] as const
    ).map(([name, item]) => {
      if (!item?.status) return null;
      const { status, lines } = item;
      const staged = name === 'Staged';
      return createElement(
        'span',
        { className: 'sf-layer', key: name },
        createElement(
          'span',
          {
            className: staged ? 'sf-git-st staged' : 'sf-git-st',
            'data-status': status,
            title: status === '?' ? 'Untracked' : `${name} · ${statuses[status] ?? status}`,
          },
          status === '?' ? 'U' : status,
        ),
        lines?.added ? createElement('b', { 'data-state': 'completed' }, `+${lines.added}`) : null,
        lines?.removed ? createElement('b', { 'data-state': 'failed' }, `−${lines.removed}`) : null,
      );
    }),
  );
}

/** Neutral status shown when the selected working directory is not inside a Git repository. */
export const notRepositoryLabel = 'Not a Git repository';

/** Distinguishes a plain non-Git directory from an unexpected Git or I/O failure. */
export function isNotRepository(error: unknown): boolean {
  return error instanceof ApiError && error.review?.code === 'not_repository';
}

/** Maps daemon review codes to actionable summary labels. */
function reviewMessage(code: string) {
  const labels: Record<string, string> = {
    missing_directory: 'Directory not found',
    unknown_directory: 'Unknown directory',
    not_repository: notRepositoryLabel,
    git_unavailable: 'Git unavailable',
    protected: 'Checkout unavailable',
    stale: 'Checkout changed. Refresh changes.',
  };
  return labels[code] ?? 'Could not read changes';
}

/** Shows a review read failure and exposes its original diagnostic. */
export function Problem({ error }: { error: Error }) {
  const problem = error instanceof ApiError ? error.review : undefined;
  return createElement(
    'div',
    { role: 'alert' },
    problem
      ? [
          reviewMessage(problem.code),
          createElement(
            'details',
            { key: 'details' },
            createElement(DisclosureSummary, null, 'Technical details'),
            error.message,
          ),
        ]
      : error.message,
  );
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

/** Group shown for files directly under the checkout root. */
const rootGroup = './';

/** Resolves checkout references identically for the Changes rows and the diff header. */
export function checkoutReference(root: string, path: string, registeredBase?: string) {
  const absPath = normalizePosixPath(path === rootGroup ? root : `${root}/${path}`);
  const baseDir =
    registeredBase && isInsideDirectory(absPath, registeredBase) ? registeredBase : root;
  return { absPath, baseDir };
}
