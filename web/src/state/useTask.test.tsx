import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { beforeEach, expect, it, vi } from 'vitest';
import { fetchTask } from '../api/client';
import type { Activity, TaskSnapshot } from '../api/types';
import { detail } from '../test/fixtures';
import { appendActivity, type TaskState } from './taskHistory';
import { useTask } from './useTask';

vi.mock('../api/client', async (load) => ({
  ...(await load<typeof import('../api/client')>()),
  fetchTask: vi.fn(),
}));

// A wire row with an independent identity and a short visible body.
function fact(cursor: number): Activity {
  return {
    cursor,
    kind: 'text',
    created_at: '2026-01-01T00:00:00Z',
    chat: { attempt_id: 1, item_id: String(cursor), text: `row ${cursor}` },
  };
}

// Keep window flags separate from the task's current snapshot cursor in fixtures.
function page(rows: Activity[], cursor: number, before = false, after = false): TaskSnapshot {
  return {
    ...detail,
    cursor,
    has_before: before,
    has_after: after,
    timeline: rows,
  } as TaskSnapshot;
}

// Mount the hook with a real query cache and an isolated task key.
function harness() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: PropsWithChildren) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const key = ['task', detail.task.id];
  const view = renderHook(() => useTask(detail.task.id), { wrapper });
  const current = () => client.getQueryData<TaskState>(key);
  return { ...view, client, key, current };
}

// A held HTTP response is released only after the test advances another operation.
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((accept) => {
    resolve = accept;
  });
  return { promise, resolve };
}

beforeEach(() => {
  vi.mocked(fetchTask).mockReset();
});

// The historical cut never captures the transport resume watermark or a racing live tail.
it('fences older paging across a disjoint jump and preserves live handoff frames', async () => {
  // Arrange a pending backward page and later a pending jump to the live tail.
  const older = deferred<TaskSnapshot>();
  const tail = deferred<TaskSnapshot>();
  vi.mocked(fetchTask).mockImplementation(async (_id, params) => {
    if (params.before === 10) return older.promise;
    if (params.after === 0) return page([fact(1)], 20, false, true);
    if (params.limit === 1) return page([fact(30)], 30);
    if (params.limit === 50) return tail.promise;
    return page([fact(10), fact(20)], 20, true);
  });
  const { result, client, key, current } = harness();
  await waitFor(() => expect(current()?.loadedBounds.firstCursor).toBe(10));

  // Act by jumping to the head while the backward request is still in flight.
  act(() => {
    void result.current.loadOlder();
  });
  await act(async () => {
    await result.current.jumpToTop();
  });
  await act(async () => {
    older.resolve(page([fact(4)], 24));
    await older.promise;
  });
  await act(async () => {
    await client.invalidateQueries({ queryKey: key });
  });

  // Assert late paging was ignored, metadata advanced, and transport did not rewind.
  expect(
    current()
      ?.timeline.map((row) => row.cursor)
      .toArray(),
  ).toEqual([1]);
  expect(current()).toMatchObject({ transportCursor: 20, snapshotCursor: 30, has_after: true });
  expect(fetchTask).toHaveBeenLastCalledWith(detail.task.id, { limit: 1 }, expect.any(AbortSignal));

  // Act by jumping to the newest page and delivering a live frame after its pinned cut.
  act(() => {
    void result.current.jumpToLatest();
  });
  act(() => client.setQueryData<TaskState>(key, (cached) => appendActivity(cached, fact(41))));
  await act(async () => {
    tail.resolve(page([fact(40)], 40, true));
    await tail.promise;
  });

  // Assert the stream is attached with exactly one copy of the racing fact.
  await waitFor(() =>
    expect(
      current()
        ?.timeline.map((row) => row.cursor)
        .toArray(),
    ).toEqual([40, 41]),
  );
  expect(current()).toMatchObject({ has_after: false, snapshotCursor: 40, transportCursor: 41 });
});

// An attached refresh begun during a head jump cannot extend a detached window to the tail.
it('keeps the head boundary when a racing attached refresh completes last', async () => {
  // Arrange independently held head and tail reads.
  const head = deferred<TaskSnapshot>();
  const refresh = deferred<TaskSnapshot>();
  vi.mocked(fetchTask)
    .mockResolvedValueOnce(page([fact(20)], 20, true))
    .mockReturnValueOnce(head.promise)
    .mockReturnValueOnce(refresh.promise)
    .mockResolvedValueOnce(page([fact(4)], 30, true, true));
  const { result, client, key, current } = harness();
  await waitFor(() => expect(current()?.loadedBounds.lastCursor).toBe(20));

  // Act by starting a refresh after initiating the jump and resolving it after the head lands.
  let jumped: ReturnType<typeof result.current.jumpToTop>;
  let refreshed: Promise<void>;
  act(() => {
    jumped = result.current.jumpToTop();
    refreshed = client.invalidateQueries({ queryKey: key });
  });
  await waitFor(() => expect(fetchTask).toHaveBeenCalledTimes(3));
  await act(async () => {
    head.resolve(page([fact(1), fact(3)], 20, false, true));
    await jumped;
    refresh.resolve(page([fact(20), fact(30)], 30, true));
    await refreshed;
  });

  // Assert late tail rows never enter the head, and forward paging requests the adjacent cut.
  expect(
    current()
      ?.timeline.map((row) => row.cursor)
      .toArray(),
  ).toEqual([1, 3]);
  expect(current()).toMatchObject({
    loadedBounds: { firstCursor: 1, lastCursor: 3 },
    has_after: true,
  });
  await act(async () => {
    await result.current.loadNewer();
  });
  expect(fetchTask).toHaveBeenLastCalledWith(
    detail.task.id,
    { after: 3, limit: 50 },
    expect.any(AbortSignal),
  );
});

// A historical tool failure is not made mutable by the absence of a local settlement row.
it.each([
  { attempt: 2, status: 'working', outcome: undefined, bounded: false },
  { attempt: 1, status: 'released', outcome: 'completed', bounded: false },
  { attempt: 1, status: 'ready', outcome: undefined, bounded: false },
  { attempt: 1, status: 'working', outcome: undefined, bounded: true },
  { attempt: 1, status: 'released', outcome: 'completed', bounded: true, toolAttempt: 2 },
  { attempt: 1, status: 'released', outcome: 'completed', bounded: true, independent: true },
] as const)(
  'uses the authoritative attempt summary to scope detached refreshes (%o)',
  async (scenario) => {
    // Arrange a failed tool without a local settlement, or an independent unreturned action.
    const failed: Activity = {
      ...fact(3),
      kind: 'tool_result',
      chat: {
        attempt_id: scenario.toolAttempt ?? 1,
        item_id: 'read',
        tool_failed: true,
      },
    };
    const head: Activity = scenario.independent
      ? {
          ...failed,
          chat: undefined,
          action: {
            id: 'independent',
            owner: detail.task.id,
            tool: 'subagent_wait',
            invoked: failed.cursor,
            invoked_at: failed.created_at,
            targets: [],
            timeout_seconds: 30,
          },
        }
      : failed;
    const chat = {
      status: scenario.status,
      attempt_id: scenario.attempt,
      outcome: scenario.outcome,
      epoch: 1,
      revision: 1,
      can_send: false,
      can_open: false,
    };
    vi.mocked(fetchTask).mockImplementation(async (_id, params) => ({
      ...(params.after === 0 || params.before === 4
        ? page([head], 20, false, true)
        : page([fact(20)], 20, true)),
      chat,
    }));
    const { result, client, key, current } = harness();
    await waitFor(() => expect(current()).toBeDefined());
    await act(async () => {
      await result.current.jumpToTop();
    });

    // Act and assert two unrelated task changes each use the expected read scope.
    for (let tick = 0; tick < 2; tick++) {
      await act(async () => {
        await client.invalidateQueries({ queryKey: key });
      });
      expect(fetchTask).toHaveBeenLastCalledWith(
        detail.task.id,
        scenario.bounded ? { before: 4, limit: 50 } : { limit: 1 },
        expect.any(AbortSignal),
      );
    }
    expect(current()?.timeline.toArray()).toEqual([head]);
  },
);

// A row omitted by a bounded authoritative read no longer keeps the window mutable.
it('uses a bounded revalidation for a retracted edge then returns to metadata-only', async () => {
  // Arrange a detached window ending at an unsettled mutation.
  const pending: Activity = {
    ...fact(3),
    kind: 'tool_call',
    chat: {
      attempt_id: 1,
      item_id: 'invoke',
      tool_server: 'subfleet',
      tool: 'workflow_transition',
    },
  };
  vi.mocked(fetchTask).mockImplementation(async (_id, params) => {
    if (params.after === 0) return page([fact(1), fact(2), pending], 20, false, true);
    if (params.before === 4) return page([fact(1), fact(2)], 21, false, true);
    if (params.limit === 1) return page([fact(23)], 23);
    return page([fact(20)], 20, true);
  });
  const { result, client, key, current } = harness();
  await waitFor(() => expect(current()).toBeDefined());
  await act(async () => {
    await result.current.jumpToTop();
  });

  // Act on two task changes: the first revalidates the pending row, the second is settled.
  await act(async () => {
    await client.invalidateQueries({ queryKey: key });
  });
  expect(fetchTask).toHaveBeenLastCalledWith(
    detail.task.id,
    { before: 4, limit: 50 },
    expect.any(AbortSignal),
  );
  await act(async () => {
    await client.invalidateQueries({ queryKey: key });
  });

  // Assert the retraction removed the pending invocation, not the logical window or its flags.
  expect(fetchTask).toHaveBeenLastCalledWith(detail.task.id, { limit: 1 }, expect.any(AbortSignal));
  expect(
    current()
      ?.timeline.map((row) => row.cursor)
      .toArray(),
  ).toEqual([1, 2]);
  expect(current()).toMatchObject({
    loadedBounds: { firstCursor: 1, lastCursor: 3 },
    snapshotCursor: 23,
    transportCursor: 20,
    has_after: true,
  });
});
