import type { WorktreeGitStatus } from '../../api/types';

import { detachedCheckoutLabel } from '../../utils/format';

/** Branch label for a registered worktree, including detached checkouts. */
export function checkoutBranchLabel(branch?: string) {
  return branch ?? detachedCheckoutLabel;
}

/** Accessible launch action for the selected or listed branch. */
export function newChatIn(branch: string) {
  return `New chat in ${branch}`;
}

/** Git status fields relevant to discarding uncommitted files. */
type DirtyStatus = Pick<
  WorktreeGitStatus,
  'modified_count' | 'untracked_count' | 'dirty_submodules'
>;

/** Whether the observed status requires discard consent. */
export function hasDirtyChanges(status?: DirtyStatus): boolean {
  return (
    !!status && (status.modified_count > 0 || status.untracked_count > 0 || status.dirty_submodules)
  );
}

/** Formats uncommitted changes independently of discard consent. */
export function uncommittedChanges(status?: DirtyStatus) {
  return [
    status?.modified_count ? `${status.modified_count} modified` : undefined,
    status?.untracked_count ? `${status.untracked_count} untracked` : undefined,
    status?.dirty_submodules ? 'Dirty submodules' : undefined,
  ]
    .filter(Boolean)
    .join(' · ');
}
