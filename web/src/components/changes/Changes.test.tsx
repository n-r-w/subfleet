import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { expect, it, vi } from 'vitest';
import { ApiError, fetchChanges, fetchOutcomes, fetchTaskCheckouts } from '../../api/client';
import type { Changes } from '../../api/types';
import { retryRead } from '../../state/readFeedback';
import type { TaskState } from '../../state/taskHistory';
import { useOutcomes } from '../../state/useOutcomes';
import { useCheckout } from './useCheckout';
import { useTaskCheckouts } from './useTaskCheckouts';

vi.mock('../../api/client', async (actual) => ({
  ...(await actual<typeof import('../../api/client')>()),
  fetchTaskCheckouts: vi.fn(),
  fetchChanges: vi.fn(),
  fetchOutcomes: vi.fn(),
}));

// Focus and outcome updates share a trailing selected-checkout refresh.
it('coalesces background checkout reads and suspends the covered checkout', async () => {
  // Arrange an observed checkout with one paused response.
  const client = new QueryClient();
  const target = { kind: 'task', taskId: 'live-review' } as const;
  const changes = { root: '/repo', unborn: false, restricted: false, files: [] };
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
    ({ exposed, cursor }) => useCheckout(target, exposed, cursor),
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

  // Assert one trailing selected checkout read, with no overlapping or full scans.
  await waitFor(() => expect(fetchChanges).toHaveBeenCalledTimes(3));
  expect(fetchChanges).toHaveBeenLastCalledWith(
    target,
    expect.objectContaining({ automatic: true }),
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

// Automatic membership reads inherit the app's transient failure policy.
it.each([
  [503, 1, 2],
  [503, 3, 3],
  [403, 1, 1],
])('settles HTTP %i after %i failures', async (status, failures, attempts) => {
  // Arrange
  const client = new QueryClient({
    defaultOptions: { queries: { retry: retryRead, retryDelay: 0 } },
  });
  const read = vi.mocked(fetchTaskCheckouts).mockReset();
  for (let i = 0; i < failures; i++) read.mockRejectedValueOnce(new ApiError(status, 'diagnostic'));
  read.mockResolvedValue({ workspaces: [] });
  // Act
  const { result } = renderHook(() => useTaskCheckouts('t', [], true), {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
  // Assert
  await waitFor(() => expect(result.current.settled || !!result.current.error).toBe(true));
  expect(read).toHaveBeenCalledTimes(attempts);
  expect(result.current.settled).toBe(attempts > failures);
});

// A failed refresh must not make a new member appear to use root.
it('retains the roster and tracks which membership has settled', async () => {
  // Arrange
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const roster = { workspaces: [{ physical_cwd: '/main' }] };
  vi.mocked(fetchTaskCheckouts)
    .mockResolvedValueOnce(roster)
    .mockRejectedValueOnce(Error('offline'))
    .mockResolvedValue(roster);
  const { result, rerender } = renderHook((ids: string[]) => useTaskCheckouts('t', ids, true), {
    initialProps: ['a'],
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
  await waitFor(() => expect(result.current.settled).toBe(true));
  // Act
  rerender(['a', 'b']);
  // Assert
  expect(result.current.settled).toBe(false);
  await waitFor(() => expect(result.current.stale).toBe(true));
  expect(result.current.data).toEqual(roster);
  expect(result.current.settled).toBe(false);

  rerender(['a', 'b', 'c']);
  await waitFor(() => expect(result.current.settled).toBe(true));
});
