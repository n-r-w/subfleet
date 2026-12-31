import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { expect, it, vi } from 'vitest';
import { ApiError, fetchChanges, fetchOutcomes } from '../../api/client';
import type { Changes } from '../../api/types';
import type { TaskState } from '../../state/taskHistory';
import { useOutcomes } from '../../state/useOutcomes';
import { useCheckout } from './useCheckout';

vi.mock('../../api/client', async (actual) => ({
  ...(await actual<typeof import('../../api/client')>()),
  fetchChanges: vi.fn(),
  fetchOutcomes: vi.fn(),
}));

// Focus and outcome updates share a trailing selected-checkout refresh.
it('coalesces background checkout reads and suspends the covered checkout', async () => {
  // Arrange an observed checkout with one paused response.
  const client = new QueryClient();
  const target = { kind: 'task', taskId: 'live-review' } as const;
  const changes = { root: '/repo', unborn: false, restricted: false, files: [], workspaces: [] };
  let settle!: (data: Changes) => void;
  const pending = new Promise<Changes>((resolve) => {
    settle = resolve;
  });
  vi.mocked(fetchChanges)
    .mockReset()
    .mockResolvedValueOnce(changes)
    .mockReturnValueOnce(pending)
    .mockResolvedValue(changes);
  const { rerender, result } = renderHook(
    ({ exposed, cursor }) => useCheckout(target, undefined, exposed, cursor),
    {
      wrapper: ({ children }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
      initialProps: { exposed: true, cursor: 0 },
    },
  );
  await waitFor(() => expect(result.current.isSuccess).toBe(true));

  // Act: focus starts a background read, then two settlements arrive during it.
  await act(async () => window.dispatchEvent(new Event('focus')));
  await waitFor(() => expect(fetchChanges).toHaveBeenCalledTimes(2));
  rerender({ exposed: true, cursor: 1 });
  rerender({ exposed: true, cursor: 2 });
  expect(fetchChanges).toHaveBeenCalledTimes(2);
  settle(changes);

  // Assert one trailing selected-only read, with no overlapping or full scans.
  await waitFor(() => expect(fetchChanges).toHaveBeenCalledTimes(3));
  expect(fetchChanges).toHaveBeenLastCalledWith(
    target,
    expect.objectContaining({ selectedOnly: true, automatic: true }),
    expect.any(AbortSignal),
  );

  // Act and assert: cover the checkout during focus and outcomes; reveal once.
  rerender({ exposed: false, cursor: 3 });
  await act(async () => window.dispatchEvent(new Event('focus')));
  expect(fetchChanges).toHaveBeenCalledTimes(3);
  rerender({ exposed: true, cursor: 3 });
  await waitFor(() => expect(fetchChanges).toHaveBeenCalledTimes(4));
});

// Only a settlement refreshes Changes, even if a reply becomes unread in a detached timeline.
it.each(['ready', 'pending success', 'pending failure', 'pending across tabs'] as const)(
  'refreshes checkout on settlement but not on the first reply (%s)',
  async (initial) => {
    // Arrange a historical task window with no prior outcome.
    const client = new QueryClient();
    const snapshot = {
      task: { id: 'detached' },
      sessions: [],
      snapshotCursor: 120,
      transportCursor: 120,
      has_after: true,
      history: { settlement: 3 },
    } as unknown as TaskState;
    vi.mocked(fetchOutcomes).mockResolvedValue({ outcomes_cut: 'boot:1', outcomes: [] });
    const stale: Changes = {
      root: '/repo',
      unborn: false,
      restricted: false,
      files: [],
      workspaces: [],
    };
    const fresh: Changes = {
      ...stale,
      files: [
        { path: 'result.txt', index: { status: '' }, worktree: { status: 'M' }, preview: 'text' },
      ],
    };
    let finishInitial!: (value: Changes | PromiseLike<Changes>) => void;
    const initialRead = new Promise<Changes>((resolve) => {
      finishInitial = resolve;
    });
    if (initial === 'ready') finishInitial(stale);
    vi.mocked(fetchChanges).mockReset().mockReturnValueOnce(initialRead).mockResolvedValue(fresh);
    const wrapper = ({ children }: PropsWithChildren) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );
    const { result, rerender } = renderHook(
      ({ changesOpen }) => {
        const outcomes = useOutcomes(snapshot);
        const checkout = useCheckout(
          { kind: 'task', taskId: snapshot.task.id },
          snapshot,
          changesOpen,
          outcomes.outcomeCursor,
        );
        return { ...outcomes, changes: checkout.data, isFetching: checkout.isFetching };
      },
      { wrapper, initialProps: { changesOpen: true } },
    );
    await waitFor(() => expect(fetchChanges).toHaveBeenCalledTimes(1));
    if (initial === 'ready') await waitFor(() => expect(result.current.changes).toEqual(stale));

    // Act: publish the first reply without changing the historical window.
    vi.mocked(fetchOutcomes).mockResolvedValue({
      outcomes_cut: 'boot:1',
      outcomes: [
        { id: 'detached', project_key: 'proj-detached', cursor: 0, attention_cursor: 123 },
      ],
    });
    await client.invalidateQueries({ queryKey: ['outcomes'] });

    // Assert the reply is unread without triggering a checkout read.
    await waitFor(() => expect(result.current.unseen.get('detached')).toBe('Updated'));
    expect(fetchChanges).toHaveBeenCalledTimes(1);

    // Act: a delegated agent settles without adding operator-facing attention.
    vi.mocked(fetchOutcomes).mockResolvedValue({
      outcomes_cut: 'boot:1',
      outcomes: [
        { id: 'detached', project_key: 'proj-detached', cursor: 124, attention_cursor: 123 },
      ],
    });
    await client.invalidateQueries({ queryKey: ['outcomes'] });

    // Assert the settlement arrived without changing the existing attention marker.
    await waitFor(() => expect(result.current.outcomeCursor).toBe(124));
    expect(result.current.unseen.get('detached')).toBe('Updated');

    if (initial === 'pending across tabs') {
      // Act: switch to Activity and back while the settled checkout's first read is pending.
      rerender({ changesOpen: false });
      rerender({ changesOpen: true });
    }

    if (initial !== 'ready') {
      // Assert the cold read has not been duplicated before releasing its stale result or failure.
      expect(fetchChanges).toHaveBeenCalledTimes(1);
      // Act: complete the original read after the settlement.
      finishInitial(
        initial === 'pending failure' ? Promise.reject(new Error('initial read failed')) : stale,
      );
    }

    // Assert exactly one refresh delivers the new file without a timeline change.
    await waitFor(() =>
      expect(result.current.changes?.files.map(({ path }) => path)).toEqual(['result.txt']),
    );
    expect(fetchChanges).toHaveBeenCalledTimes(2);

    if (initial === 'ready') {
      // Act: switch away with cached data and no new settlement.
      rerender({ changesOpen: false });
      // Assert leaving does not request anything.
      expect(fetchChanges).toHaveBeenCalledTimes(2);

      // Act: reopen Changes normally.
      rerender({ changesOpen: true });
      // Assert reopening uses only the usual stale-cache read.
      await waitFor(() => {
        expect(fetchChanges).toHaveBeenCalledTimes(3);
        expect(result.current.isFetching).toBe(false);
      });
    }
  },
);

// A failed selected-only refresh preserves the prior chat identity and sibling navigation roster.
it('preserves chat root identity and sibling workspaces when a selected-only refresh fails', async () => {
  // Arrange an initial full roster load while viewing subagent s1 alongside healthy sibling s2.
  const client = new QueryClient();
  const target = { kind: 'task', taskId: 'live-review', sessionId: 's1' } as const;
  const initial: Changes = {
    root: '/wt-a',
    branch: 'feat/alpha',
    root_branch: 'master',
    root_path: '/repo',
    unborn: false,
    restricted: false,
    files: [],
    workspaces: [
      { physical_cwd: '/repo', root: '/repo', branch: 'master', shared: false },
      {
        session_id: 's1',
        physical_cwd: '/wt-a',
        root: '/wt-a',
        branch: 'feat/alpha',
        session_count: 3,
        shared: true,
      },
      {
        session_id: 's2',
        physical_cwd: '/wt-b',
        root: '/wt-b',
        branch: 'feat/beta',
        session_count: 1,
        shared: false,
      },
    ],
  };
  const partialError = new ApiError(422, 'Directory missing', undefined, undefined, {
    code: 'missing_directory',
    error: 'Directory missing',
    root_path: '/wt-a',
    workspaces: [
      {
        session_id: 's1',
        physical_cwd: '/wt-a',
        shared: false,
        problem: { code: 'missing_directory', error: 'Directory missing' },
      },
    ],
  });
  vi.mocked(fetchChanges)
    .mockReset()
    .mockResolvedValueOnce(initial)
    .mockRejectedValueOnce(partialError);

  const { result } = renderHook(() => useCheckout(target, undefined, true, 0), {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
  await waitFor(() => expect(result.current.isSuccess).toBe(true));

  // Act by triggering a manual refresh after s1 disappears on disk.
  await act(async () => {
    await result.current.refresh();
  });

  // Assert the error keeps chat identity, marks s1 missing with its prior session count, and retains s2.
  await waitFor(() => expect(result.current.isError).toBe(true));
  expect(result.current.error).toBeInstanceOf(ApiError);
  const review = (result.current.error as ApiError).review;
  expect(review?.root_branch).toBe('master');
  expect(review?.root_path).toBe('/repo');
  expect(review?.workspaces).toEqual([
    initial.workspaces[0],
    {
      session_id: 's1',
      physical_cwd: '/wt-a',
      session_count: 3,
      shared: true,
      problem: { code: 'missing_directory', error: 'Directory missing' },
    },
    initial.workspaces[2],
  ]);
});
