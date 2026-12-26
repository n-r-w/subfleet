import {
  QueryClient,
  QueryClientProvider,
  useInfiniteQuery,
  useQuery,
} from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ApiError } from '../api/client';
import {
  useCreateWorkStage,
  useDeleteWorkStage,
  useReorderWorkStages,
  useSetTaskWorkStage,
  useUpdateWorkStage,
  useWorkStages,
} from './useWorkStages';

// Catalog reads stay disabled until a visible consumer is enabled.
it('loads only while the catalog observer is enabled', async () => {
  // Arrange a catalog response and disabled observer.
  const client = new QueryClient();
  const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(Response.json({ stages: [] }));
  const { result, rerender } = renderHook(({ enabled }) => useWorkStages(enabled), {
    initialProps: { enabled: false },
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
  expect(fetch).not.toHaveBeenCalled();

  // Act by enabling, then disabling the observer before invalidation.
  rerender({ enabled: true });
  await waitFor(() => expect(result.current.data).toEqual({ stages: [] }));
  rerender({ enabled: false });
  await act(() => client.invalidateQueries({ queryKey: ['workStages'] }));

  // Assert only the enabled read reached the transport.
  expect(fetch).toHaveBeenCalledTimes(1);
  fetch.mockRestore();
});

// A successful assignment leaves the board's pending continuation intact.
it('keeps an in-flight board page when a stage assignment succeeds', async () => {
  // Arrange an active board with a held second page.
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(Response.json({}));
  let releasePage: ((page: number) => void) | undefined;
  let pageSignal: AbortSignal | undefined;
  const { result } = renderHook(
    () => ({
      board: useInfiniteQuery({
        queryKey: ['board', 'overview'],
        initialPageParam: 0,
        getNextPageParam: (last) => (last === 0 ? 1 : undefined),
        queryFn: ({ pageParam, signal }) => {
          if (pageParam === 0) return Promise.resolve(0);
          pageSignal = signal;
          return new Promise<number>((resolve) => {
            releasePage = resolve;
          });
        },
      }),
      assign: useSetTaskWorkStage(),
    }),
    {
      wrapper: ({ children }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    },
  );
  try {
    await waitFor(() => expect(result.current.board.hasNextPage).toBe(true));

    // Act by loading more and changing a stage before the requested page returns.
    const nextPage = result.current.board.fetchNextPage();
    await waitFor(() => expect(pageSignal).toBeDefined());
    await act(async () => {
      await result.current.assign.mutateAsync({ id: 'task-a', stageId: 'a' });
    });

    // Assert the read is not aborted and its results append to the existing page.
    expect(pageSignal?.aborted).toBe(false);
    await act(async () => {
      releasePage?.(1);
      await nextPage;
    });
    await waitFor(() => expect(result.current.board.data?.pages).toEqual([0, 1]));
  } finally {
    releasePage?.(1);
    fetch.mockRestore();
  }
});

// Every stage write refreshes all active dependent projections and preserves application errors.
it('refreshes stage data after each successful write but not after a rejected write', async () => {
  // Arrange active observers for the real cache families and a mutable transport result.
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  let reject = false;
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (_input, options) => {
    if (options?.method && reject)
      return Response.json({ error: 'Stage conflict' }, { status: 409 });
    return Response.json({ stages: [] });
  });
  const tasks = vi.fn(async () => []);
  const task = vi.fn(async () => ({}));
  const board = vi.fn(async () => ({}));
  const inactive = vi.fn(async () => ({}));
  const { result } = renderHook(
    () => {
      useWorkStages(true);
      useQuery({ queryKey: ['tasks', 'sidebar'], queryFn: tasks });
      useQuery({ queryKey: ['task', 'task-a'], queryFn: task });
      useQuery({ queryKey: ['board', 'current'], queryFn: board });
      useQuery({ queryKey: ['board', 'inactive'], queryFn: inactive, enabled: false });
      return {
        create: useCreateWorkStage(),
        update: useUpdateWorkStage(),
        reorder: useReorderWorkStages(),
        remove: useDeleteWorkStage(),
        assign: useSetTaskWorkStage(),
      };
    },
    {
      wrapper: ({ children }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    },
  );
  const catalogReads = () =>
    fetch.mock.calls.filter(
      ([url, options]) => String(url).endsWith('/work-stages') && !options?.method,
    ).length;
  await waitFor(() => expect(catalogReads()).toBe(1));

  // Act and assert each mutation refreshes each family once, leaving the inactive query unfetched.
  const writes = [
    () => result.current.create.mutateAsync({ name: 'QA', category: 'waiting' }),
    () => result.current.update.mutateAsync({ id: 'a', body: { name: 'Review' } }),
    () => result.current.reorder.mutateAsync({ category: 'waiting', stage_ids: ['a'] }),
    () => result.current.remove.mutateAsync('a'),
    () => result.current.assign.mutateAsync({ id: 'task-a', stageId: 'a' }),
  ];
  for (const [index, write] of writes.entries()) {
    await act(async () => {
      await write();
    });
    await waitFor(() => expect(catalogReads()).toBe(index + 2));
    for (const read of [tasks, task, board]) expect(read).toHaveBeenCalledTimes(index + 2);
    expect(inactive).not.toHaveBeenCalled();
  }

  // Act with a conflict; assert the original diagnostic reaches the caller without refetching.
  reject = true;
  await act(async () => {
    const pending = result.current.assign.mutateAsync({ id: 'task-a' });
    await expect(pending).rejects.toBeInstanceOf(ApiError);
    await expect(pending).rejects.toThrow('Stage conflict');
  });
  expect(catalogReads()).toBe(writes.length + 1);
  fetch.mockRestore();
});
