import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query';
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
