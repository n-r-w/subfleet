import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { useLocation } from 'react-router';
import { afterEach, expect, it, vi } from 'vitest';
import { workspaceTargetKey } from '../api/types';
import { useProjectCounts } from '../components/projects/worktreeCounts';
import { useProjectStatus } from '../components/projects/worktreeOverview';
import { NavigationRouter } from '../test/NavigationRouter';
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
function workspace(
  summary: Response,
  inventory: () => Response,
  worktreeId?: string,
  worktreePath?: string,
) {
  const fetch = vi.fn(async (url: string) => (url.endsWith('/summary') ? summary : inventory()));
  vi.stubGlobal('fetch', fetch);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const options = {
    projectKey: 'p',
    exposed: true,
    worktreeId,
    worktreePath,
    resetCheckout: vi.fn(),
    purgeScopes: vi.fn(),
  };
  const wrapper = ({ children }: PropsWithChildren) => (
    <QueryClientProvider client={client}>
      <NavigationRouter initialEntries={['/projects/p']}>{children}</NavigationRouter>
    </QueryClientProvider>
  );
  const hook = renderHook(() => ({ ...useProjectWorkspace(options), location: useLocation() }), {
    wrapper,
  });
  return { ...hook, ...options, fetch, client, wrapper };
}

afterEach(() => vi.unstubAllGlobals());

// Scoped observations must not survive disappearance, recovery or removal.
it('retires checkout probes by owner across availability and purge', async () => {
  // Arrange
  const main = { ...mainOnly.main_checkout, active_chat_count: 0 };
  const linked = { ...main, id: 'w', path: '/linked' };
  const outside = {
    ...main,
    path: '/outside:a',
    branch: 'topic',
    importable: true,
    detached: false,
  };
  const data = { main_checkout: main, worktrees: [linked], unregistered_worktrees: [outside] };
  const work = workspace(Response.json({ project, registered: true }), () => Response.json(data));
  const { client, wrapper } = work;
  await waitFor(() => expect(work.result.current.counts.isSuccess).toBe(true));
  const rows = renderHook(
    () => useProjectStatus('p', useProjectCounts('p', false, true), true, true, true),
    { wrapper },
  );
  const key = (id: string, path: string, worktreeId?: string, worktreePath?: string) => [
    'checkoutStatus',
    workspaceTargetKey({ kind: 'project', projectKey: 'p', worktreeId, worktreePath }),
    id,
    path,
  ];
  const root = key('main', main.path);
  const registered = key('id:w', linked.path, 'w');
  const physical = key(`path:${outside.path}`, outside.path, undefined, outside.path);
  await waitFor(() => expect(rows.result.current.status.isSuccess).toBe(true));
  for (const k of [root, registered, physical]) expect(client.getQueryState(k)).toBeDefined();
  const probe = (missing: boolean) => ({
    started: performance.now(),
    key: 'id:w',
    data: { ...linked, missing_on_disk: missing },
  });
  client.setQueryData(registered, probe(false));
  let aborted = false;
  const pending = client
    .fetchQuery({
      queryKey: registered,
      queryFn: ({ signal }) =>
        new Promise<void>((resolve) =>
          signal.addEventListener('abort', () => {
            aborted = true;
            resolve();
          }),
        ),
    })
    .catch(() => undefined);
  // Act
  async function transition(missing: boolean) {
    linked.missing_on_disk = missing;
    await act(async () => {
      await work.result.current.counts.refetch();
    });
    await waitFor(() =>
      expect(work.result.current.counts.data?.worktrees[0]?.missing_on_disk).toBe(missing),
    );
  }
  // Assert
  await transition(true);
  expect(aborted).toBe(true);
  await pending;
  await waitFor(() =>
    expect(rows.result.current.inventory?.worktrees[0]?.missing_on_disk).toBe(true),
  );
  client.setQueryData(registered, probe(true));
  await transition(false);
  await waitFor(() =>
    expect(rows.result.current.inventory?.worktrees[0]?.missing_on_disk).toBe(false),
  );
  client.setQueryData(registered, probe(false));
  act(() => work.result.current.purgeCheckout('p', 'w'));
  expect(client.getQueryData(registered)).toBeUndefined();
  for (const k of [root, physical]) expect(client.getQueryState(k)).toBeDefined();
  act(() => work.result.current.purgeProject('p'));
  for (const k of [root, physical]) expect(client.getQueryState(k)).toBeUndefined();
});

// The physical route keeps its launch and editor capabilities tied to live membership.
it('resolves a path across external registration, failure, disappearance and recovery', async () => {
  // Arrange
  const path = '/tmp/live';
  const tree = { ...mainOnly.main_checkout, path, branch: 'outside', active_chat_count: 0 };
  let data: object = {
    ...mainOnly,
    unregistered_worktrees: [{ ...tree, importable: true, detached: false }],
  };
  const work = workspace(
    Response.json({ project, registered: true }),
    () => Response.json(data),
    undefined,
    path,
  );
  expect(work.result.current.activeBase).toBeUndefined();
  await waitFor(() => expect(work.result.current.activeBase).toBe(path));
  expect(work.result.current.launch).toEqual({ projectKey: 'p', cwd: project.path });
  // Act
  data = {
    ...mainOnly,
    worktrees: [{ ...tree, id: 'ext', ownership: 'external' }],
    unregistered_error: 'Failed',
  };
  await act(async () => {
    await work.result.current.counts.refetch();
  });
  // Assert
  await waitFor(() => expect(work.result.current.selected).toMatchObject({ id: 'ext' }));
  expect(work.result.current.activeBase).toBe(path);
  expect(work.result.current.unregistered).toHaveLength(0);
  // Act
  data = mainOnly;
  await act(async () => {
    await work.result.current.counts.refetch();
  });
  // Assert
  await waitFor(() => expect(work.result.current.activeBase).toBeUndefined());
  expect(work.result.current.launch).toBeUndefined();
  expect(work.resetCheckout).not.toHaveBeenCalled();
});

// A confirmed non-existent or unregistered project leaves Project View and purges its browser state.
it.each([404, 200])('leaves a confirmed missing project (HTTP %s)', async (status) => {
  // Arrange the daemon's authoritative negative response.
  const summary = Response.json({ project, registered: false }, { status });
  // Act by opening Project View.
  const work = workspace(summary, () => Response.json(mainOnly));
  // Assert dismissal and scoped cleanup rather than clearing other workspace state.
  await waitFor(() => expect(work.result.current.location.pathname).toBe('/'));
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
    '/api/v1/web/projects/p/worktrees?include_status=false&include_unregistered=true',
  ]);
  expect(work.result.current.location.pathname).toBe('/projects/p');
});
