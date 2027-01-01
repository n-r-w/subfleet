import { useQuery } from '@tanstack/react-query';
import { useEffect } from 'react';
import { fetchReviewStatus, type GitSchemas, type ReviewPair } from '../../api/git';
import { type Changes, type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import { retryRead, useManualRead } from '../../state/readFeedback';
import { useWorkspaceVisible, workspaceVisible } from '../../state/workspaceVisibility';
import type { TreeScope } from './ChangesToolbar';
import { formatRefLabel } from './changeFiles';

/** Selector for the status lookup; the host resolves an omitted target. */
export type ReviewSelection = Omit<ReviewPair, 'target_branch'> & {
  /** Explicit hosted target, if selected. */ target_branch?: string;
};

/** Checkout identity and initial selection for hosted review. */
export interface ReviewContext {
  /** Workspace authorizing the checkout. */ target: WorkspaceTarget;
  /** Initial lookup, with a target only if explicitly selected. */ pair: ReviewSelection;
  /** Checkout observation used to isolate cached lookups. */ state: GitSchemas['WebGitCheckoutState'];
  /** Provider and hosted repository when known on open. */ status?: GitSchemas['WebGitReviewStatus'];
}

/** Converts a deliberate comparison choice into a short hosted branch name. */
function hostedTarget(ref: string, remotes: string[]) {
  const name = formatRefLabel(ref);
  if (!ref.startsWith('refs/remotes/')) return name;
  const remote = remotes.reduce(
    (match, candidate) =>
      candidate.length > match.length && name.startsWith(`${candidate}/`) ? candidate : match,
    '',
  );
  return remote ? name.slice(remote.length + 1) : name;
}

/** Resolves the selected checkout and optional explicit branch locator. */
export function buildReviewContext(
  target: WorkspaceTarget,
  data: Changes | undefined,
  scope: Pick<TreeScope, 'base' | 'baseBranch'>,
  overrides: Partial<ReviewSelection> = {},
): ReviewContext | undefined {
  const state = data?.git_state;
  if (!state?.branch || !state.remotes.length || state.unborn || state.detached || !data) return;
  const remote =
    state.upstream_remote && state.upstream_remote !== '.' ? state.upstream_remote : state.remote;
  const base =
    scope.base && scope.baseBranch === state.branch && state.compare_refs.includes(scope.base)
      ? hostedTarget(scope.base, state.remotes)
      : undefined;
  return {
    target,
    state,
    pair: {
      root: overrides.root ?? data.root,
      remote: overrides.remote ?? remote,
      source_branch: overrides.source_branch ?? state.branch,
      target_branch: overrides.target_branch ?? base,
    },
  };
}

/** Draft persisted for a specific checkout, hosted repository and branch pair. */
export interface ReviewDraft {
  /** User-editable title. */ title: string;
  /** User-editable description. */ description: string;
  /** Whether creation should mark the review as a draft. */ draft: boolean;
  /** Creation is in flight, even if the form is closed. */ submitting?: boolean;
  /** Original error from creation, if any. */ submitError?: string;
  /** An uncertain result requires a fresh lookup before retry. */ needsRecheck?: boolean;
}

/** Empty form for a pair with no stored edits. */
export const emptyReviewDraft: ReviewDraft = { title: '', description: '', draft: false };

/** Takes write arguments from the verified host selection, not the requested spelling. */
export function canonicalReviewPair(
  selection: ReviewSelection,
  status: GitSchemas['WebGitReviewStatus'],
): ReviewPair {
  return {
    root: selection.root,
    remote: status.remote ?? selection.remote,
    source_branch: status.source_branch,
    target_branch: status.target_branch,
  };
}

/** Keeps draft and submission state together for exactly one hosted branch pair. */
export function reviewPairKey(pair: ReviewPair, status: GitSchemas['WebGitReviewStatus']) {
  return JSON.stringify([
    pair.root,
    pair.remote,
    status.host,
    status.repo,
    status.provider,
    pair.source_branch,
    pair.target_branch,
  ]);
}

/** Product vocabulary for the host’s review entity. */
export function reviewKind(provider?: GitSchemas['WebGitReviewProvider']) {
  return provider === 'gitlab' ? 'MR' : provider === 'github' ? 'PR' : 'review';
}

/** Compact host-native review identifier (for example, `MR !708` or `PR #12`). */
export function reviewReference(
  provider: GitSchemas['WebGitReviewProvider'] | undefined,
  number: number,
) {
  const kind = reviewKind(provider);
  return `${kind} ${kind === 'MR' ? '!' : '#'}${number}`;
}

/** Review CTA reflects lookup, merged state, and CLI readiness without offering duplicate creation. */
export function reviewLabel(
  status?: Partial<Pick<GitSchemas['WebGitReviewStatus'], 'provider' | 'cli_status' | 'existing'>>,
) {
  const kind = reviewKind(status?.provider);
  if (status?.existing) {
    const ref = reviewReference(status.provider, status.existing.number);
    return status.existing.state === 'merged' ? `${ref} · Merged` : `Open ${ref}`;
  }
  if (status?.cli_status === 'ready') return `Create ${kind}`;
  return kind === 'review' ? 'Prepare review text' : `Prepare ${kind} text`;
}

/** Diagnostic for a failed lookup without CLI output. */
const lookupFailed = 'Could not check pull or merge request status.';

/** Preserve the provider when the first lookup fails before the cache has a snapshot. */
class LookupFailure extends Error {
  /** Hosting service reported by the provider CLI. */
  readonly provider: GitSchemas['WebGitReviewProvider'];
  constructor(status: GitSchemas['WebGitReviewStatus']) {
    super(status.lookup_error ?? lookupFailed);
    this.provider = status.provider;
  }
}

/** Uses pair, publication state, and focus refreshes so external pushes and PRs stay current. */
export function useReviewStatus(context: ReviewContext | undefined, pair?: ReviewSelection) {
  const active = pair ?? context?.pair;
  const remote = active?.remote;
  const source = active?.source_branch;
  const remoteRef = remote && source ? `refs/remotes/${remote}/${source}` : undefined;
  const sourcePublishedOnRemote =
    !!remoteRef &&
    !!context?.state.compare_refs.some((ref) => ref === remoteRef || ref === `${remote}/${source}`);
  const visible = useWorkspaceVisible();
  const query = useQuery({
    queryKey: [
      'gitReview',
      context && workspaceTargetKey(context.target),
      active,
      context?.state.branch,
      context?.state.head_oid,
      context?.state.upstream,
      context?.state.upstream_oid,
      context?.state.upstream_gone,
      context?.state.ahead,
      context?.state.behind,
      sourcePublishedOnRemote,
      context?.state.base_ref,
    ],
    enabled: visible && !!context,
    queryFn: async ({ signal }) => {
      if (!context) throw Error('Checkout is unavailable.');
      const status = await fetchReviewStatus(context.target, active ?? context.pair, signal);
      // The provider can fail inside a successful HTTP response. Keep the last confirmed snapshot.
      if (status.lookup_status === 'error') throw new LookupFailure(status);
      return status;
    },
    retry: retryRead,
    refetchOnWindowFocus: false,
  });
  const { refetch } = query;
  useEffect(() => {
    if (!context) return;
    const refresh = () => {
      if (workspaceVisible()) void refetch({ cancelRefetch: false });
    };
    window.addEventListener('focus', refresh);
    return () => window.removeEventListener('focus', refresh);
  }, [context, refetch]);
  const manual = useManualRead(refetch);
  return {
    ...query,
    refresh: manual.refresh,
    provider: query.error instanceof LookupFailure ? query.error.provider : query.data?.provider,
    manualError: query.error && query.error === manual.failure,
  };
}
