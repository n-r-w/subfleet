import type { components } from './schema.gen';
import { ApiError, jsonBody, type ParsedError, requestJson, webUrl } from './transport';

/** Generated Git wire models. */
export type GitSchemas = components['schemas'];
/** Review selector arguments as sent by the drawer. */
export type ReviewPair = GitSchemas['WebGitReviewPair'];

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

/** Task checkout Git namespace. */
const gitUrl = (task: string) => `${webUrl}/tasks/${encodeURIComponent(task)}/git`;

/** Sends one explicit Git command to the selected checkout. */
function post<Input, Output>(path: string) {
  return (task: string, body: Input, signal?: AbortSignal) =>
    requestJson<Output>(
      `${gitUrl(task)}/${path}`,
      {
        ...jsonBody(body),
        signal,
      },
      gitError,
    );
}

/** Checkout operations, separately callable and typed against the generated API. */
export const git = {
  stage: post<GitSchemas['WebGitPathSelection'], GitSchemas['WebGitActionResult']>('stage'),
  unstage: post<GitSchemas['WebGitPathSelection'], GitSchemas['WebGitActionResult']>('unstage'),
  discard: post<GitSchemas['WebGitPathSelection'], GitSchemas['WebGitActionResult']>('discard'),
  deleteUntracked: post<
    GitSchemas['WebGitDeleteUntrackedRequest'],
    GitSchemas['WebGitDeleteUntrackedResult']
  >('delete-untracked'),
  checkout: post<GitSchemas['WebGitCheckoutRequest'], GitSchemas['WebGitCheckoutResult']>(
    'checkout',
  ),
  commit: post<GitSchemas['WebGitCommitRequest'], GitSchemas['WebGitCommitResult']>('commit'),
  push: post<GitSchemas['WebGitPushRequest'], GitSchemas['WebGitPushResult']>('push'),
  pull: post<GitSchemas['WebGitCheckoutTarget'], GitSchemas['WebGitPullResult']>('pull'),
  fetch: post<GitSchemas['WebGitFetchRequest'], GitSchemas['WebGitFetchResult']>('fetch'),
  draftCommit: post<GitSchemas['WebGitDraftCommitRequest'], GitSchemas['WebGitDraftCommitResult']>(
    'draft-commit',
  ),
  draftReview: post<ReviewPair, GitSchemas['WebGitDraftReviewResult']>('draft-review'),
  createReview: post<
    GitSchemas['WebGitCreateReviewRequest'],
    GitSchemas['WebGitCreateReviewResult']
  >('review'),
};

/** Looks up the exact review pair without creating a review. */
export function fetchReviewStatus(
  task: string,
  pair: GitSchemas['WebGitCheckoutTarget'] & Partial<ReviewPair>,
  signal?: AbortSignal,
) {
  const query = new URLSearchParams({ root: pair.root });
  if (pair.session_id) query.set('session_id', pair.session_id);
  if (pair.remote) query.set('remote', pair.remote);
  if (pair.source_branch) query.set('source', pair.source_branch);
  if (pair.target_branch) query.set('target', pair.target_branch);
  return requestJson<GitSchemas['WebGitReviewStatus']>(
    `${gitUrl(task)}/review?${query}`,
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
