import type { WorktreeGitStatus } from '../../api/types';

/** Current branch label for both registered and candidate worktrees. */
export const detachedCheckout = 'Detached HEAD';

/** Uncommitted changes that require explicit discard consent. */
export function uncommittedChanges(
  status?: Pick<WorktreeGitStatus, 'modified_count' | 'untracked_count' | 'dirty_submodules'>,
) {
  return [
    status?.modified_count ? `${status.modified_count} modified` : undefined,
    status?.untracked_count ? `${status.untracked_count} untracked` : undefined,
    status?.dirty_submodules ? 'Dirty submodules' : undefined,
  ]
    .filter(Boolean)
    .join(' · ');
}
