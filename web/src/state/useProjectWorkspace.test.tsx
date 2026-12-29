import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook, waitFor } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { MemoryRouter, useLocation } from 'react-router';
import { afterEach, expect, it, vi } from 'vitest';
import { workspaceTargetKey } from '../api/types';
import { useProjectWorkspace } from './useProjectWorkspace';

/** A registered Git project with no active chats. */
const project = { key: 'p', name: 'Repository', path: '/repo', is_git: true };
/** An inventory with no registered linked checkout. */
const mainOnly = {
  main_checkout: {
    project_key: 'p',
    path: '/repo',
    chat_count: 0,
    running_count: 0,
    missing_on_disk: false,
  },
  worktrees: [],
};

/** Mounts the real query and routing hooks against the supplied daemon responses. */
function workspace(summary: Response, inventory: () => Response, worktreeId?: string) {
  const fetch = vi.fn(async (url: string) => (url.endsWith('/summary') ? summary : inventory()));
  vi.stubGlobal('fetch', fetch);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const options = {
    projectKey: 'p',
    exposed: true,
    worktreeId,
    resetCheckout: vi.fn(),
    clearHostedReview: vi.fn(),
    purgeScopes: vi.fn(),
  };
  const wrapper = ({ children }: PropsWithChildren) => (
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={['/projects/p']}>{children}</MemoryRouter>
    </QueryClientProvider>
  );
  const hook = renderHook(() => ({ ...useProjectWorkspace(options), location: useLocation() }), {
    wrapper,
  });
  return { ...hook, ...options, fetch };
}

afterEach(() => vi.unstubAllGlobals());

// A confirmed non-existent or unregistered project leaves Project View and purges its browser state.
it.each([404, 200])('leaves a confirmed missing project (HTTP %s)', async (status) => {
  // Arrange the daemon's authoritative negative response.
  const summary = Response.json({ project, registered: false }, { status });
  // Act by opening Project View.
  const work = workspace(summary, () => Response.json(mainOnly));
  // Assert dismissal and scoped cleanup rather than clearing other workspace state.
  await waitFor(() => expect(work.result.current.location.pathname).toBe('/'));
  expect(work.clearHostedReview).toHaveBeenCalledOnce();
  const match = work.purgeScopes.mock.calls[0]?.[0];
  expect(match?.(workspaceTargetKey({ kind: 'project', projectKey: 'p' }))).toBe(true);
  expect(match?.(workspaceTargetKey({ kind: 'project', projectKey: 'p', worktreeId: 'w' }))).toBe(
    true,
  );
  expect(match?.(workspaceTargetKey({ kind: 'project', projectKey: 'p2' }))).toBe(false);
});

// A transient summary error is not evidence that the route should change.
it('preserves the current project on a transient summary failure', async () => {
  // Arrange a temporary daemon failure.
  const summary = Response.json({ error: 'Temporarily unavailable' }, { status: 503 });
  // Act by opening the selected project checkout.
  const work = workspace(summary, () => Response.json(mainOnly), 'w');
  // Assert the failure is visible without redirecting or clearing local state.
  await waitFor(() => expect(work.result.current.summary.isError).toBe(true));
  expect(work.result.current.location.pathname).toBe('/projects/p');
  expect(work.resetCheckout).not.toHaveBeenCalled();
  expect(work.purgeScopes).not.toHaveBeenCalled();
});

// Only a successful inventory confirms that the selected linked checkout is gone.
it.each([200, 503])(
  'reconciles an absent checkout only from a successful inventory (HTTP %s)',
  async (status) => {
    // Arrange a registered project and a checkout inventory with no selected worktree.
    const summary = Response.json({ project, registered: true });
    // Act by opening the selected linked checkout.
    const work = workspace(summary, () => Response.json(mainOnly, { status }), 'w');
    // Assert that an error is surfaced without resetting; an absence clears the previous scope.
    await waitFor(() =>
      expect(work.result.current.counts.status).toBe(status === 200 ? 'success' : 'error'),
    );
    if (status === 200) {
      await waitFor(() => expect(work.resetCheckout).toHaveBeenCalledOnce());
      expect(work.clearHostedReview).toHaveBeenCalledOnce();
      const match = work.purgeScopes.mock.calls[0]?.[0];
      expect(
        match?.(workspaceTargetKey({ kind: 'project', projectKey: 'p', worktreeId: 'w' })),
      ).toBe(true);
      expect(match?.(workspaceTargetKey({ kind: 'project', projectKey: 'p' }))).toBe(false);
    } else {
      expect(work.resetCheckout).not.toHaveBeenCalled();
      expect(work.purgeScopes).not.toHaveBeenCalled();
    }
    expect(work.result.current.location.pathname).toBe('/projects/p');
  },
);

// A non-Git folder uses the light inventory to determine launch availability without scanning Git.
it('keeps a missing plain folder visible without offering a launch preset', async () => {
  // Arrange a registered non-Git project and a missing main folder.
  const summary = Response.json({ project: { ...project, is_git: false }, registered: true });
  const inventory = {
    ...mainOnly,
    main_checkout: { ...mainOnly.main_checkout, missing_on_disk: true },
  };
  // Act by opening Project View.
  const work = workspace(summary, () => Response.json(inventory));
  // Assert that only the light listing reports the missing folder without dismissing it.
  await waitFor(() => expect(work.result.current.main?.missing_on_disk).toBe(true));
  expect(work.result.current.launch).toBeUndefined();
  expect(work.fetch.mock.calls.map(([url]) => url)).toEqual([
    '/api/v1/web/projects/p/summary',
    '/api/v1/web/projects/p/worktrees?include_status=false',
  ]);
  expect(work.result.current.location.pathname).toBe('/projects/p');
});
