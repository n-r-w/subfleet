import type { ProjectWorktrees, Worktree } from '../../api/types';

/** Combines bounded Git status with the authoritative lightweight membership and counts. */
export function worktreeOverview(
  status?: ProjectWorktrees,
  live?: ProjectWorktrees,
): ProjectWorktrees | undefined {
  if (!live || !status) return live ?? status;
  const scans = new Map(status.worktrees.map((tree) => [tree.id, tree]));
  function merge(tree: Worktree, scan?: Worktree) {
    // Status can arrive late or describe an earlier branch, but must never override the live roster.
    return !tree.missing_on_disk && scan?.path === tree.path && scan.branch === tree.branch
      ? { ...tree, status: scan.status }
      : tree;
  }
  return {
    main_checkout: merge(live.main_checkout, status.main_checkout),
    worktrees: live.worktrees.map((tree) => merge(tree, scans.get(tree.id))),
  };
}

/** Selectable Project View checkouts exclude lingering provisioning diagnostics. */
export function isSelectableWorktree(
  tree: Worktree,
): tree is Worktree & { /** Registered linked checkout ID. */ id: string } {
  return !!tree.id && tree.cleanup_diagnostic === undefined;
}
