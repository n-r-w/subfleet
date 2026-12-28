import { useQuery } from '@tanstack/react-query';
import { fetchReviewStatus, type GitSchemas, type ReviewPair } from '../../api/git';

/** Checkout identity and initial review pair owned by the drawer. */
export interface ReviewContext {
  /** Task authorizing the checkout. */ task: string;
  /** Initial pair, retaining the exact comparison ref. */ pair: ReviewPair;
  /** Checkout observation used to isolate cached lookups. */ state: GitSchemas['WebGitCheckoutState'];
  /** Provider and hosted repository when known on open. */ status?: GitSchemas['WebGitReviewStatus'];
}

/** Draft persisted for a specific checkout, hosted repository and branch pair. */
export interface ReviewDraft {
  /** User-editable title. */ title: string;
  /** User-editable description. */ description: string;
  /** Whether creation should mark the review as a draft. */ draft: boolean;
  /** Original submission failure, requiring a recheck before retry. */ blockedReason?: string;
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
export function useReviewStatus(context: ReviewContext | undefined, pair?: ReviewPair) {
  return useQuery({
    queryKey: [
      'gitReview',
      context?.task,
      pair ?? context?.pair,
      context?.status?.repo,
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
