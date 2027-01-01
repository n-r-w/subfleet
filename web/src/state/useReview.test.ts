import { act, renderHook } from '@testing-library/react';
import { createElement, type PropsWithChildren } from 'react';
import { MemoryRouter, useLocation, useNavigate } from 'react-router';
import { expect, it } from 'vitest';
import { NavigationHistoryProvider } from './NavigationHistoryContext';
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

// The sidebar settings shortcut keeps the current checkout but clears the preview.
it('opens General for a linked checkout without carrying diff state', () => {
  expect(
    projectDestination({ projectKey: 'a/b', isGit: true }, '?diff=path&panel=files', {
      checkout: 'w1',
    }),
  ).toBe('/projects/a%2Fb?panel=files&checkout=w1&tab=general');
});

// Inspector tabs and diff navigation retain the selected project checkout independently of chat state.
it('preserves a project checkout across tabs and diff navigation', () => {
  // Arrange a project URL with both kinds of selectors.
  const wrapper = ({ children }: PropsWithChildren) =>
    createElement(
      MemoryRouter,
      {
        initialEntries: ['/projects/p?checkout=w&worktree=s'],
      },
      createElement(NavigationHistoryProvider, { storage: null }, children),
    );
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
  expect(result.current).toMatchObject({
    diffSelection: { path: 'a.ts' },
    panel: 'files',
    checkout: 'w',
  });
  act(() => result.current.closeInspection());
  expect(result.current).toMatchObject({ inspection: undefined, checkout: 'w' });
});

// Selecting the provisional default tab before Git metadata loads persists the user's choice.
it('persists an explicit Files selection before project Git status settles', () => {
  // Arrange a project URL before the project metadata identifies it as a Git repository.
  const wrapper = ({ children }: PropsWithChildren) =>
    createElement(
      MemoryRouter,
      {
        initialEntries: ['/projects/p'],
      },
      createElement(NavigationHistoryProvider, { storage: null }, children),
    );
  const { result, rerender } = renderHook(
    ({ isGit }: { isGit: boolean }) => ({
      review: useReview(undefined, undefined, { projectKey: 'p', isGit }),
      location: useLocation(),
    }),
    { initialProps: { isGit: false }, wrapper },
  );
  expect(result.current.review.panel).toBe('files');

  // Act by explicitly selecting Files, then resolving the project as a Git repository.
  act(() => result.current.review.tab('files'));
  rerender({ isGit: true });

  // Assert the explicit tab stays selected instead of flipping to Changes.
  expect(result.current.location.search).toBe('?panel=files');
  expect(result.current.review.panel).toBe('files');
});

// A diff follows a transcript inspection without navigating away from its session or Inspector.
it('keeps the session and Inspector while leaving a link and paging diffs', () => {
  // Arrange a session link opened in the Terminal tab.
  const parent = '/tasks/t/sessions/s';
  const wrapper = ({ children }: PropsWithChildren) =>
    createElement(
      MemoryRouter,
      {
        initialEntries: [
          `${parent}?panel=files&worktree=w`,
          {
            pathname: parent,
            search: '?panel=files&worktree=w&file=docs%2FREADME.md&source=4&slot=1&arg=path',
          },
        ],
      },
      createElement(NavigationHistoryProvider, { storage: null }, children),
    );
  const { result } = renderHook(
    () => ({ review: useReview('t', 's'), location: useLocation(), navigate: useNavigate() }),
    { wrapper },
  );

  // Act and assert: a tab switch changes only the tab and retains provenance and history.
  act(() => result.current.review.tab('terminal'));
  expect(result.current.location).toMatchObject({
    pathname: parent,
  });
  expect(result.current.review).toMatchObject({
    panel: 'terminal',
    worktree: 'w',
    files: ['docs/README.md'],
  });
  expect(result.current.review.query.get('arg')).toBe('path');

  // Act and assert: identical spellings resolve relative to different directories.
  act(() =>
    result.current.review.nestedFile({
      sameDocument: false,
      rawTarget: 'docs/README.md',
      token: 'child',
    }),
  );
  expect(result.current.review.files).toEqual(['docs/README.md', 'docs/README.md']);
  act(() => void result.current.navigate(-1));
  expect(result.current.review.files).toEqual(['docs/README.md']);

  // Act and assert: each comparison has its own visit.
  act(() => result.current.review.diff('/repo', 'a.ts'));
  act(() => result.current.review.diff('/repo', 'b.ts'));
  expect(result.current.location.pathname).toBe(parent);
  expect(result.current.review).toMatchObject({
    panel: 'terminal',
    worktree: 'w',
    files: [],
    diffSelection: { path: 'b.ts' },
  });
  expect(result.current.review.query.has('source')).toBe(false);
  act(() => void result.current.navigate(-1));
  expect(result.current.review.diffSelection?.path).toBe('a.ts');
});

// Open in Files selects both a browser preview and its Inspector.
it('opens the diff file and switches to Files together', () => {
  // Arrange a task route displaying a diff while Changes is active.
  const wrapper = ({ children }: PropsWithChildren) =>
    createElement(
      MemoryRouter,
      {
        initialEntries: ['/tasks/t?panel=changes&root=%2Frepo&diff=src%2Fapp.ts&layer=unstaged'],
      },
      createElement(NavigationHistoryProvider, { storage: null }, children),
    );
  const { result } = renderHook(() => useReview('t'), { wrapper });

  // Act by closing the diff straight into Files.
  act(() => result.current.openBrowserFile('project', 'src/app.ts', { panel: 'files' }));

  // Assert the diff parameters are cleared and Files is selected.
  expect(result.current).toMatchObject({
    panel: 'files',
    inspection: { kind: 'browser', path: 'src/app.ts' },
    diffSelection: undefined,
  });
});
