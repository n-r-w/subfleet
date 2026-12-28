import { expect, it } from 'vitest';
import { checkoutLaunchPreset } from './checkoutLaunchPreset';

// Each available checkout opens the launch form with the correct mode and directory.
it.each([
  [{ kind: 'main' }, { mode: 'main' }],
  [
    { kind: 'linked', worktreeId: 'w' },
    { mode: 'existing', worktreeId: 'w' },
  ],
  [{ kind: 'folder' }, {}],
] as const)('builds the selected checkout preset (%j)', (checkout, expected) => {
  // Arrange the selected project checkout.
  const target = { projectKey: 'p', cwd: '/checkout', ...checkout };
  // Act.
  const preset = checkoutLaunchPreset(target);
  // Assert that plain folders do not implicitly select a Git mode.
  expect(preset).toEqual({ projectKey: 'p', cwd: '/checkout', ...expected });
});

// Missing checkouts remain visible but cannot launch a chat.
it('withholds the launch preset for a missing checkout', () => {
  // Act and assert: registry identity alone is not launch eligibility.
  expect(
    checkoutLaunchPreset({ kind: 'linked', projectKey: 'p', worktreeId: 'w', missingOnDisk: true }),
  ).toBeUndefined();
});
