import { expect, it } from 'vitest';
import type { Worktree } from '../../api/types';
import { isSelectableWorktree, worktreeOverview } from './worktreeOverview';

/** A verified registered checkout before any browser selections. */
const ready: Worktree = {
  id: 'ready',
  project_key: 'p',
  path: '/linked',
  ownership: 'managed',
  chat_count: 0,
  running_count: 0,
  missing_on_disk: false,
};

// Cheap inventory adds live counts and membership without a full Git rescan.
it('merges current membership and counts with the checkout status', () => {
  // Arrange an older status scan and a newer inventory with one additional checkout.
  const status = {
    modified_count: 1,
    untracked_count: 0,
    dirty_submodules: false,
    ignored_present: false,
    detached_unreferenced_commits: false,
    locked: false,
    merged: false,
    can_delete_branch: false,
  } satisfies NonNullable<Worktree['status']>;
  const main_checkout = { ...ready, id: undefined, path: '/repo' };
  const found = { ...ready, id: 'found', path: '/found' };
  const scan = { main_checkout, worktrees: [{ ...ready, status }] };
  const inventory = {
    main_checkout: { ...main_checkout, chat_count: 3 },
    worktrees: [{ ...ready, chat_count: 2, running_count: 1 }, found],
  };

  // Act with both successful observations.
  const merged = worktreeOverview(scan, inventory);

  // Assert live counts and new membership alongside the unchanged checkout's Git status.
  expect(merged?.main_checkout.chat_count).toBe(3);
  expect(merged?.worktrees).toEqual([{ ...ready, status, chat_count: 2, running_count: 1 }, found]);
});

// A slower Git scan cannot revive a row that was removed from the live inventory.
it('keeps removed worktrees out of the overview when a status scan settles later', () => {
  // Arrange two observations spanning the removal.
  const main_checkout = { ...ready, id: undefined, path: '/repo' };
  const live = { main_checkout, worktrees: [] };
  const scan = { main_checkout, worktrees: [ready] };
  // Act and assert: registry membership is sourced from the live inventory.
  expect(worktreeOverview(scan, live)?.worktrees).toEqual([]);
});

// Registry cleanup rows are not selectable, unlike ready checkouts that disappear from disk.
it('retains ready-but-missing worktrees while filtering provisioning diagnostics', () => {
  // Arrange a ready missing checkout and a failed provisioning row.
  const missing = { ...ready, missing_on_disk: true };
  const diagnostic = { ...missing, id: 'provisioning', cleanup_diagnostic: 'Cleanup incomplete' };
  // Act and assert: registry readiness, not filesystem availability, controls selection.
  expect([missing, diagnostic].filter(isSelectableWorktree)).toEqual([missing]);
});
