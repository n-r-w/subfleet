import { useQuery } from '@tanstack/react-query';
import { fetchReviewStatus, type GitSchemas, type ReviewPair } from '../../api/git';

/** Selector for the status lookup; the host resolves an omitted target. */
type ReviewSelection = Omit<ReviewPair, 'target_branch'> & {
  /** Explicit hosted target, if selected. */ target_branch?: string;
};

/** Checkout identity and initial review selection owned by the drawer. */
export interface ReviewContext {
  /** Task authorizing the checkout. */ task: string;
  /** Initial lookup, with a target only if explicitly selected. */ pair: ReviewSelection;
  /** Checkout observation used to isolate cached lookups. */ state: GitSchemas['WebGitCheckoutState'];
  /** Provider and hosted repository when known on open. */ status?: GitSchemas['WebGitReviewStatus'];
}

/** Draft persisted for a specific checkout, hosted repository and branch pair. */
export interface ReviewDraft {
  /** User-editable title. */ title: string;
  /** User-editable description. */ description: string;
  /** Whether creation should mark the review as a draft. */ draft: boolean;
  /** Creation is in flight, even if the drawer is closed. */ submitting?: boolean;
  /** Original error from creation, if any. */ submitError?: string;
  /** An uncertain result requires a fresh lookup before retry. */ needsRecheck?: boolean;
  /** Creation succeeded for this pair. */ createdReview?: GitSchemas['WebGitHostedReview'];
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
    session_id: selection.session_id,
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

/** Review CTA reflects lookup and CLI readiness without offering duplicate creation. */
export function reviewLabel(
  status?: Partial<Pick<GitSchemas['WebGitReviewStatus'], 'provider' | 'cli_status' | 'existing'>>,
) {
  const kind = reviewKind(status?.provider);
  if (status?.existing) return `Open ${kind} ${kind === 'MR' ? '!' : '#'}${status.existing.number}`;
  if (status?.cli_status === 'ready') return `Create ${kind}`;
  return kind === 'review' ? 'Prepare review text' : `Prepare ${kind} text`;
}

/** Uses pair and checkout identity rather than sharing status between unrelated refs. */
export function useReviewStatus(context: ReviewContext | undefined, pair?: ReviewSelection) {
  return useQuery({
    queryKey: [
      'gitReview',
      context?.task,
      pair ?? context?.pair,
      context?.state.branch,
      context?.state.head_oid,
      context?.state.upstream_oid,
      context?.state.base_ref,
    ],
    enabled: !!context,
    queryFn: ({ signal }) => {
      if (!context) throw Error('Checkout is unavailable.');
      return fetchReviewStatus(context.task, pair ?? context.pair, signal);
    },
    retry: false,
  });
}
