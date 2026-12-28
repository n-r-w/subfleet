import type { GitSchemas } from '../../api/git';
import type { Changes } from '../../api/types';

/** Git projection used by the component tests. */
export const checkoutState: GitSchemas['WebGitCheckoutState'] = {
  head_oid: 'head',
  branch: 'feat',
  detached: false,
  unborn: false,
  index_hash: 'index-1',
  upstream: 'origin/feat',
  upstream_remote: 'origin',
  upstream_branch: 'feat',
  upstream_oid: 'head',
  upstream_gone: false,
  upstream_unknown: false,
  remote: 'origin',
  remotes: ['origin'],
  ahead: 0,
  behind: 0,
  has_conflicts: false,
  conflict_files: [],
  base_ref: 'origin/main',
  compare_refs: ['origin/main', 'origin/release'],
  local_branches: ['feat', 'fix'],
};

/** Checkout with independent working copy and staged versions of the same file. */
export const mixedChanges: Changes = {
  root: '/repo',
  branch: 'feat',
  unborn: false,
  restricted: false,
  workspaces: [],
  git_state: checkoutState,
  files: [
    {
      path: 'src/new.ts',
      original: 'old/previous.ts',
      index: { status: 'R' },
      worktree: { status: 'M' },
      preview: 'text',
    },
    { path: 'src/ignored.txt', index: { status: '' }, worktree: { status: '?' }, preview: 'text' },
  ],
};

/** Successful hosted lookup for a reviewable published pair. */
export const reviewStatus: GitSchemas['WebGitReviewStatus'] = {
  provider: 'gitlab',
  repo: 'app/example',
  remote: 'origin',
  cli_name: 'glab',
  cli_status: 'ready',
  source_branch: 'feat',
  target_branch: 'main',
  source_published: true,
  source_ahead: 0,
  source_behind: 0,
  same_branch: false,
  commit_count: 2,
  lookup_status: 'not_found',
  source_branches: ['feat', 'fix'],
  target_branches: ['main', 'release'],
};
