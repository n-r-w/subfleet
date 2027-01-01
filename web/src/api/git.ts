import type { components, operations } from './schema.gen';
import { ApiError, jsonBody, type ParsedError, requestJson, webUrl } from './transport';
import type { WorkspaceTarget } from './types';
import { workspaceCheckoutParams, workspaceUrl } from './workspace';

/** Generated Git wire models. */
export type GitSchemas = components['schemas'];
/** Review selector arguments as sent by the drawer. */
export type ReviewPair = Omit<
  GitSchemas['WebProjectGitReviewPair'],
  'worktree_id' | 'worktree_path' | 'session_id'
>;

/** Structured Git command failure retaining the original diagnostic. */
export class GitApiError extends ApiError {
  constructor(
    status: number,
    message: string,
    /** Git error code when available. */ readonly code?: GitSchemas['WebGitErrorCode'],
  ) {
    super(status, message);
    this.name = 'GitApiError';
  }
}

/** Keeps the API's error code and original diagnostic together. */
function gitError(status: number, { error, code }: ParsedError) {
  return new GitApiError(status, error, code as GitSchemas['WebGitErrorCode'] | undefined);
}

/** Sends one explicit Git command with the checkout selector owned by its target. */
function post<Input, Output>(path: string) {
  return (
    target: WorkspaceTarget,
    body: Omit<Input, 'worktree_id' | 'worktree_path' | 'session_id'>,
    signal?: AbortSignal,
  ) =>
    requestJson<Output>(
      `${workspaceUrl(target)}/git/${path}`,
      {
        ...jsonBody({ ...body, ...workspaceCheckoutParams(target) }),
        signal,
      },
      gitError,
    );
}

/** Checkout operations, separately callable and typed against the generated API. */
export const git = {
  stage: post<GitSchemas['WebProjectGitPathSelection'], GitSchemas['WebGitActionResult']>('stage'),
  unstage: post<GitSchemas['WebProjectGitPathSelection'], GitSchemas['WebGitActionResult']>(
    'unstage',
  ),
  discard: post<GitSchemas['WebProjectGitPathSelection'], GitSchemas['WebGitActionResult']>(
    'discard',
  ),
  deleteUntracked: post<
    GitSchemas['WebProjectGitDeleteUntrackedRequest'],
    GitSchemas['WebGitDeleteUntrackedResult']
  >('delete-untracked'),
  checkout: post<GitSchemas['WebProjectGitCheckoutRequest'], GitSchemas['WebGitCheckoutResult']>(
    'checkout',
  ),
  commit: post<GitSchemas['WebProjectGitCommitRequest'], GitSchemas['WebGitCommitResult']>(
    'commit',
  ),
  push: post<GitSchemas['WebProjectGitPushRequest'], GitSchemas['WebGitPushResult']>('push'),
  pull: post<GitSchemas['WebProjectGitCheckoutTarget'], GitSchemas['WebGitPullResult']>('pull'),
  fetch: post<GitSchemas['WebProjectGitFetchRequest'], GitSchemas['WebGitFetchResult']>('fetch'),
  draftCommit: post<
    GitSchemas['WebProjectGitDraftCommitRequest'],
    GitSchemas['WebGitDraftCommitResult']
  >('draft-commit'),
  draftReview: post<ReviewPair, GitSchemas['WebGitDraftReviewResult']>('draft-review'),
  createReview: post<
    GitSchemas['WebProjectGitCreateReviewRequest'],
    GitSchemas['WebGitCreateReviewResult']
  >('review'),
};

/** Looks up the exact review pair without creating a review. */
export function fetchReviewStatus(
  target: WorkspaceTarget,
  pair: Pick<ReviewPair, 'root'> & Partial<ReviewPair>,
  signal?: AbortSignal,
) {
  const selection: operations['ProjectGitReviewStatus']['parameters']['query'] = {
    root: pair.root,
    remote: pair.remote,
    source: pair.source_branch,
    target: pair.target_branch,
  };
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries({ ...selection, ...workspaceCheckoutParams(target) })) {
    if (value) query.set(key, value);
  }
  return requestJson<GitSchemas['WebGitReviewStatus']>(
    `${workspaceUrl(target)}/git/review?${query}`,
    { signal, cache: 'no-store' },
    gitError,
  );
}

/** Lists the configured backends that can draft isolated text. */
export function fetchWritingBackends(signal?: AbortSignal) {
  return requestJson<GitSchemas['WebWritingBackendsResponse']>(`${webUrl}/git/writing-backends`, {
    signal,
    cache: 'no-store',
  });
}
