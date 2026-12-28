import { act, renderHook } from '@testing-library/react';
import { createElement, type PropsWithChildren } from 'react';
import { MemoryRouter } from 'react-router';
import { expect, it } from 'vitest';
import { projectDestination, taskDestination, useReview } from './useReview';

// A chat switch preserves the selected Inspector tab, not the previous chat's review.
it.each([
  ['?panel=changes&worktree=old&root=old&diff=a.ts', '?panel=changes'],
  ['?panel=files&source=1&file=a.ts', '?panel=files'],
  ['?panel=files&checkout=linked', '?panel=files'],
  ['?panel=terminal', '?panel=terminal'],
  ['?panel=activity', ''],
  ['?panel=unknown', ''],
  ['', ''],
])('opens another chat from %s with only the active tab', (search, expected) => {
  // Act and assert: only the compatible Inspector tab crosses views.
  expect(taskDestination('next', search)).toBe(`/tasks/next${expected}`);
});

// Project destinations carry compatible tabs and fall back to their own defaults.
it.each([
  [true, '?panel=activity', ''],
  [true, '?panel=terminal&worktree=s', '?panel=terminal'],
  [true, '?panel=changes&worktree=s', '?panel=changes'],
  [false, '?panel=files&checkout=other', '?panel=files'],
  [false, '?panel=changes&worktree=s', ''],
  [false, '?panel=terminal', '?panel=terminal'],
])('normalizes the destination for a project (Git: %s) from %s', (isGit, search, expected) => {
  // Act and assert: carry only compatible tabs, not route-specific worktree IDs.
  expect(projectDestination({ projectKey: 'a/b', isGit }, search)).toBe(
    `/projects/a%2Fb${expected}`,
  );
});

// Inspector tabs and diff navigation retain the selected project checkout independently of chat state.
it('preserves a project checkout across tabs and diff navigation', () => {
  // Arrange a project URL with both kinds of selectors.
  const wrapper = ({ children }: PropsWithChildren) =>
    createElement(MemoryRouter, {
      initialEntries: ['/projects/p?checkout=w&worktree=s'],
      children,
    });
  const { result } = renderHook(
    () => useReview(undefined, undefined, { projectKey: 'p', isGit: true }),
    { wrapper },
  );

  // Assert project defaults and independence from the chat selector.
  expect(result.current).toMatchObject({ panel: 'changes', checkout: 'w', worktree: undefined });

  // Act and assert across a tab change, diff open, and close.
  act(() => result.current.tab('files'));
  expect(result.current).toMatchObject({ panel: 'files', checkout: 'w' });
  act(() => result.current.diff('/repo', 'a.ts'));
  expect(result.current).toMatchObject({ path: 'a.ts', checkout: 'w' });
  act(() => result.current.closeDiff());
  expect(result.current).toMatchObject({ path: null, checkout: 'w' });
});
