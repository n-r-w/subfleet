import { expect, it } from 'vitest';
import type { Worktree } from '../../api/types';
import { isSelectableWorktree } from './worktreeCounts';
import { worktreeOverview } from './worktreeOverview';

/** A verified registered checkout before any browser selections. */
const ready: Worktree = {
  id: 'ready',
  project_key: 'p',
  path: '/linked',
  ownership: 'managed',
  active_chat_count: 0,
  chat_count: 0,
  running_count: 0,
  missing_on_disk: false,
};

// Physical rows must not collide with main when neither has an ID.
it.each([undefined, 'topic'])('updates path eligibility for branch %s', (branch) => {
  // Arrange
  const tree = {
    ...ready,
    id: undefined,
    branch: branch ? undefined : 'before',
    detached: !!branch,
    importable: !branch,
  };
  const main_checkout = { ...ready, id: undefined, path: '/main', branch: 'main' };
  // Act
  const merged = worktreeOverview(
    undefined,
    { main_checkout, worktrees: [], unregistered_worktrees: [tree] },
    [{ key: 'path:/linked', started: 1, data: { ...ready, id: undefined, branch } }],
  );
  // Assert
  expect(merged?.unregistered_worktrees?.[0]).toMatchObject({
    branch,
    detached: !branch,
    importable: !!branch,
  });
  expect(merged?.main_checkout.branch).toBe('main');
});

// A failed path scan cannot roll back to an older row probe or erase the more recent probe.
it('orders path status against its last successful scan independently of registered status', () => {
  // Arrange
  const tree = { ...ready, id: undefined, branch: 'scanned', importable: true, detached: false };
  const live = {
    main_checkout: { ...ready, id: undefined, path: '/main' },
    worktrees: [],
    unregistered_worktrees: [tree],
  };
  const scan = { ...live, unregistered_error: 'Discovery failed' };
  const probe = { key: 'path:/linked' as const, data: { ...tree, branch: 'probed' } };
  // Act
  const before = worktreeOverview(scan, live, [{ ...probe, started: 1 }], 4, 2);
  const after = worktreeOverview(scan, live, [{ ...probe, started: 3 }], 4, 2);
  // Assert
  expect(before?.unregistered_worktrees?.[0]?.branch).toBe('scanned');
  expect(after?.unregistered_worktrees?.[0]?.branch).toBe('probed');
});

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
// A newer scoped observation updates one checkout without restoring stale roster membership.
it('accepts a newer scoped branch, availability and status as one observation', () => {
  // Arrange a roster and a delayed full observation for the prior branch.
  const main: Worktree = {
    project_key: 'project',
    path: '/repo',
    branch: 'main',
    missing_on_disk: false,
    active_chat_count: 2,
    chat_count: 7,
    running_count: 2,
  };
  const live = { main_checkout: main, worktrees: [] };
  const scoped = {
    ...main,
    branch: 'next',
    missing_on_disk: true,
    chat_count: 1,
    status: undefined,
  };
  const delayed = { main_checkout: { ...main, branch: 'stale' }, worktrees: [] };

  // Act and assert: only the observation's fields replace the roster presentation fields.
  expect(
    worktreeOverview(delayed, live, [{ key: 'main', started: 2, data: scoped }], 1)?.main_checkout,
  ).toMatchObject({ branch: 'next', missing_on_disk: true, chat_count: 7 });
  expect(
    worktreeOverview(delayed, live, [{ key: 'main', started: 1, data: scoped }], 2)?.main_checkout
      .branch,
  ).toBe('main');
  expect(
    worktreeOverview(
      delayed,
      live,
      [{ key: 'main', started: 3, data: { ...scoped, path: '/elsewhere' } }],
      2,
    )?.main_checkout.branch,
  ).toBe('main');
});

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
