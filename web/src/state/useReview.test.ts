import { expect, it } from 'vitest';
import { taskDestination } from './useReview';

// A chat switch preserves the selected Inspector tab, not the previous chat's review.
it.each([
  ['?panel=changes&worktree=old&root=old&diff=a.ts', '?panel=changes'],
  ['?panel=files&source=1&file=a.ts', '?panel=files'],
  ['?panel=terminal', '?panel=terminal'],
  ['?panel=activity', ''],
  ['?panel=unknown', ''],
  ['', ''],
])('opens another chat from %s with only the active tab', (search, expected) => {
  expect(taskDestination('next', search)).toBe(`/tasks/next${expected}`);
});
