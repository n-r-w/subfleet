import 'fake-indexeddb/auto';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { beforeEach, expect, it, vi } from 'vitest';
import { fetchTask } from '../api/client';
import type { Activity, TaskSnapshot } from '../api/types';
import { controls } from '../test/composer';
import { detail } from '../test/fixtures';
import { ready } from '../test/workbench';
import { projectOutgoing, type QueuedRow } from './outgoingProjection';
import { nextReadSequence } from './readSequence';
import { appendActivity, type TaskState } from './taskHistory';
import { useTask } from './useTask';
import { useWorkbench } from './useWorkbench';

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
    count_before: Number(before),
    count_within: rows.length,
    count_after: Number(after),
    history_indices: rows.map((_, index) => Number(before) + index),
  } as TaskSnapshot;
}

// Mount the hook with a real query cache and an isolated task key.
function harness() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: PropsWithChildren) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const key = ['task', detail.task.id];
  const initialProps: { active: boolean; id?: string } = { active: true };
  const view = renderHook(({ active, id }) => useTask(id ?? detail.task.id, active), {
    wrapper,
    initialProps,
  });
  const current = () => client.getQueryData<TaskState>(key);
  return { ...view, client, key, current };
}

// A held HTTP response is released only after the test advances another operation.
function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: Error) => void;
  const promise = new Promise<T>((accept, fail) => {
    resolve = accept;
    reject = fail;
  });
  return { promise, resolve, reject };
}

beforeEach(() => {
  vi.mocked(fetchTask).mockReset();
});

// A Resume receipt can invalidate the task before the Queue claim's placements reach the stream.
it('preserves contiguous history when a claim is larger than a refreshed tail', async () => {
  // Arrange an open chat with one visible row and a paused Queue of sixty members.
  const claim: Activity[] = Array.from({ length: 60 }, (_, i) => ({
    ...fact(i + 2),
    kind: 'ordinary_posted',
    outgoing: {
      origin: 'ordinary',
      attempt_id: 2,
      message_id: i + 1,
      item_id: `claim-${i}`,
      operation_id: `queue-${i}`,
      text: `message ${i}`,
      images: [],
      file_links: [],
    },
  }));
  const queued = claim.flatMap(({ outgoing }) =>
    outgoing
      ? [
          {
            id: outgoing.message_id ?? 0,
            operation_id: outgoing.operation_id,
            text: outgoing.text,
            images: [],
            revision: 1,
          },
        ]
      : [],
  );
  const chat = {
    ...ready,
    controls: { ...controls, queue: queued, paused: true, can_resume: true },
  } as TaskSnapshot['chat'];
  const tail = {
    ...page(claim.slice(-50), 61, true),
    chat: chat && { ...chat, controls: { ...controls, queue: [], queue_revision: 10 } },
    count_before: 11,
    history_indices: claim.slice(-50).map((_, i) => 11 + i),
  };
  vi.mocked(fetchTask)
    .mockResolvedValueOnce({ ...page([fact(1)], 1), chat })
    .mockResolvedValueOnce(tail);
  const { client, key, current } = harness();
  const work = renderHook(() => useWorkbench(true, undefined, vi.fn(), vi.fn()), {
    wrapper: ({ children }: PropsWithChildren) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
  await waitFor(() => expect(current()?.snapshotCursor).toBe(1));
  await waitFor(() => expect(work.result.current.ready).toBe(true));

  // Act by accepting Resume and waiting for its plain cache invalidation before the SSE placements.
  const fetch = vi
    .spyOn(globalThis, 'fetch')
    .mockResolvedValueOnce(Response.json({ task_id: detail.task.id, disposition: 'completed' }));
  try {
    await act(async () => {
      await work.result.current.run({
        kind: 'resume',
        task: detail.task.id,
        body: { revision: controls.queue_revision },
      });
    });
    expect(fetch).toHaveBeenCalledWith(
      expect.stringMatching(/\/queue\/resume$/),
      expect.objectContaining({ method: 'POST' }),
    );
    await waitFor(() => expect(current()?.snapshotCursor).toBe(61));
  } finally {
    fetch.mockRestore();
  }

  // Assert all sixty claimed members remain represented once as non-editable pending entries before SSE arrives.
  const beforeStream = current();
  expect(beforeStream).toBeDefined();
  if (beforeStream) {
    const projected = projectOutgoing(beforeStream, []);
    const pendingRows = (projected.chat?.controls?.queue ?? []) as QueuedRow[];
    expect(pendingRows).toHaveLength(60);
    expect(pendingRows.every((item) => item.awaitingControls)).toBe(true);
    expect(projected.timeline.filter((row) => row.kind === 'ordinary_posted').size).toBe(0);
  }

  // Act halfway through the live placements and assert each member appears once without duplicates.
  act(() => {
    for (const row of claim.slice(0, 30))
      client.setQueryData<TaskState>(key, (state) => appendActivity(state, row));
  });
  const midway = current();
  expect(midway).toBeDefined();
  if (midway) {
    const projected = projectOutgoing(midway, []);
    expect(projected.timeline.filter((row) => row.kind === 'ordinary_posted').size).toBe(30);
    const pendingRows = (projected.chat?.controls?.queue ?? []) as QueuedRow[];
    expect(pendingRows).toHaveLength(30);
    expect(pendingRows.every((item) => item.awaitingControls)).toBe(true);
  }

  act(() => {
    for (const row of claim.slice(30))
      client.setQueryData<TaskState>(key, (state) => appendActivity(state, row));
  });

  // Assert there is no interior hole, no duplicate claim identity, and no leftover pending entries.
  const finalState = current();
  expect(finalState).toBeDefined();
  if (finalState) {
    expect(projectOutgoing(finalState, []).chat?.controls?.queue).toHaveLength(0);
  }
  expect(
    current()
      ?.timeline.map((row) => row.cursor)
      .toArray(),
  ).toEqual(Array.from({ length: 61 }, (_, i) => i + 1));
  expect(current()?.historyWindow.position).toMatchObject({ before: 0, within: 61, after: 0 });
  expect([...(current()?.historyWindow.position.indices.values() ?? [])]).toEqual(
    Array.from({ length: 61 }, (_, i) => i),
  );
  expect(current()?.has_before).toBe(false);
});

// A rejected transport cursor is not an authoritative bound on either viewport intent.
it.each([true, false])(
  'accepts a rejected cursor cut in one read (following=%s)',
  async (following) => {
    // Arrange two separated retained pending tools at an attached edge with a rejected future cursor.
    const pending = (cursor: number, deferred: boolean) =>
      ({
        ...fact(cursor),
        kind: 'tool_call',
        chat: {
          attempt_id: 1,
          item_id: String(cursor),
          tool_id: String(cursor),
          tool_payload_deferred: deferred,
          tool: 'read',
        },
      }) satisfies Activity;
    const script = pending(11, true);
    const rows: Activity[] = [
      pending(10, false),
      {
        ...script,
        kind: 'tool_result',
        completed_at: script.created_at,
        chat: {
          ...script.chat,
          tool: 'codemode',
          nested_tools: [{ id: 'one', name: 'bash', state: 'pending' as const }],
        },
      },
      pending(12, true),
    ];
    const tail = deferred<TaskSnapshot>();
    vi.mocked(fetchTask)
      .mockResolvedValueOnce(page(rows, 900))
      .mockImplementationOnce(() => tail.promise);
    const { result, current } = harness();
    await waitFor(() => expect(current()?.transportCursor).toBe(900));
    let follow = !following;
    const unregister = result.current.registerFollowing(detail.task.id, () => follow);
    // Act by switching intent while the bounded tail is held.
    let recovery!: Promise<boolean>;
    act(() => {
      recovery = result.current.onReconnect('reset');
    });
    await waitFor(() => expect(fetchTask).toHaveBeenCalledTimes(2));
    follow = following;
    await act(async () => {
      tail.resolve(page([fact(30)], 30, true));
      expect(await recovery).toBe(true);
    });
    unregister();
    // Assert follower placement or a retained stale passage, with no second tail or gap read.
    expect(fetchTask).toHaveBeenCalledTimes(2);
    expect(fetchTask).toHaveBeenLastCalledWith(detail.task.id, {}, expect.any(AbortSignal));
    expect(current()).toMatchObject({
      transportCursor: 30,
      has_after: !following,
      placementResetGen: Number(following),
    });
    expect(current()?.timeline.toArray()).toEqual(following ? [fact(30)] : rows);
    if (!following)
      expect([...(current()?.toolRevisions.keys() ?? [])]).toEqual(
        expect.arrayContaining(['tool:1:10', 'tool:1:11', 'tool:1:12']),
      );
  },
);

// A retained wait reconciles from the tail or one bounded read, even when live prose overtakes it.
it.each(['tail', 'bounded', 'pending', 'overtaken'] as const)(
  'reconciles a retained wait from %s',
  async (source) => {
    // Arrange a wait in the retained passage and a new authoritative cut after an outage.
    const pending = {
      ...fact(2),
      kind: 'tool_call',
      chat: undefined,
      action: {
        id: 'wait',
        owner: detail.task.id,
        tool: 'subagent_wait',
        invoked: 2,
        invoked_at: fact(2).created_at,
        targets: [{ local_id: 'child' }],
        timeout_seconds: 30,
      },
    } satisfies Activity;
    const completed: Activity = {
      ...pending,
      action: {
        ...pending.action,
        returned: 3,
        returned_at: '2026-01-01T00:00:05Z',
        targets: [{ local_id: 'child', outcome: 'completed' }],
      },
    };
    const bounded = deferred<TaskSnapshot>();
    vi.mocked(fetchTask)
      .mockResolvedValueOnce(page([pending], 2))
      .mockResolvedValueOnce(
        page(source === 'tail' ? [completed, fact(302)] : [fact(302)], 302, true),
      )
      .mockImplementationOnce(() => bounded.promise);
    const { result, current, client, key } = harness();
    await waitFor(() => expect(current()?.transportCursor).toBe(2));
    const bounds = current()?.loadedBounds;
    const unregister = result.current.registerFollowing(detail.task.id, () => false);

    // Act by accepting a reset while preserving the reader's passage.
    await act(async () => {
      expect(await result.current.onReconnect('reset')).toBe(true);
    });

    if (source !== 'tail') {
      await waitFor(() => expect(fetchTask).toHaveBeenCalledTimes(3));
      // Act by delivering newer detached prose before the bounded response at cut 302.
      await act(async () => {
        if (source === 'overtaken') {
          client.setQueryData<TaskState>(key, (cached) => appendActivity(cached, fact(303)));
          expect(current()?.transportCursor).toBe(303);
        }
        bounded.resolve(page([source === 'pending' ? pending : completed], 302, false, true));
      });
    }

    // Assert only missing returns get a bounded read, without walking the gap or moving either edge.
    await waitFor(() => {
      expect(result.current.query.fetchStatus).toBe('idle');
      expect(current()?.history.rows.first()?.action).toEqual(
        source === 'pending' ? pending.action : completed.action,
      );
      expect(vi.mocked(fetchTask).mock.calls.map(([, params]) => params)).toEqual(
        source === 'tail' ? [{}, {}] : [{}, {}, { before: 3, limit: 50 }],
      );
    });
    expect(current()?.loadedBounds).toEqual(bounds);
    expect(current()?.transportCursor).toBe(source === 'overtaken' ? 303 : 302);
    expect(current()?.revalidateEnd).toBeUndefined();
    unregister();
  },
);

// Recovery after a skipped live range uses one bounded repair for a claim larger than a page.
it.each(['exception', 'return'] as const)(
  'repairs a whole retained claim after a reset: %s',
  async (resolution) => {
    // Arrange 60 ordinary members, a distinct correction, and over 200 newer source records.
    const exception = { status: 'not_delivered', diagnostic: 'Failed during preparation' } as const;
    const member = (cursor: number, origin: 'ordinary' | 'steer'): Activity => ({
      cursor,
      created_at: detail.task.created_at,
      kind: origin === 'ordinary' ? 'ordinary_posted' : 'steer_posted',
      outgoing: {
        origin,
        attempt_id: 1,
        item_id: String(cursor),
        operation_id: `op-${cursor}`,
        text: `message ${cursor}`,
        images: [],
        file_links: [],
        pending_delivery: origin === 'ordinary',
      },
    });
    const correction = member(1, 'steer');
    const claim = Array.from({ length: 60 }, (_, i) => member(i + 2, 'ordinary'));
    const bounded = claim.slice(-50).map(
      (row): Activity => ({
        ...row,
        outgoing: row.outgoing && { ...row.outgoing, exception, pending_delivery: false },
      }),
    );
    vi.mocked(fetchTask)
      .mockResolvedValueOnce(page([correction, ...claim], 61))
      .mockResolvedValueOnce({
        ...page([fact(400)], 400, true),
        count_before: 280,
        history_indices: [280],
      })
      .mockResolvedValueOnce(
        resolution === 'return'
          ? { ...page([correction], 400, false, true), returned_attempt_id: 1 }
          : {
              ...page(bounded, 400, true, true),
              count_before: 11,
              history_indices: bounded.map((_, i) => i + 11),
            },
      );
    const { result, current } = harness();
    await waitFor(() => expect(current()?.transportCursor).toBe(61));
    const unregister = result.current.registerFollowing(detail.task.id, () => false);
    // Act on the reset while the reader stays in the detached passage.
    await act(async () => {
      expect(await result.current.onReconnect('reset')).toBe(true);
    });
    // Assert one bounded read repairs all members and does not append control facts or count skipped output inside the window.
    await waitFor(() => {
      expect(fetchTask).toHaveBeenCalledTimes(3);
      expect(current()?.timeline.size).toBe(resolution === 'return' ? 1 : 61);
      expect(current()?.timeline.first()).toEqual(correction);
      expect(current()?.historyWindow.position.within).toBe(resolution === 'return' ? 1 : 61);
      if (resolution === 'exception')
        expect(
          current()
            ?.timeline.skip(1)
            .every((row) => row.outgoing?.exception?.status === exception.status),
        ).toBe(true);
    });
    expect(fetchTask).toHaveBeenLastCalledWith(
      detail.task.id,
      { before: 62, limit: 50 },
      expect.any(AbortSignal),
    );
    expect(current()?.transportCursor).toBe(400);
    unregister();
  },
);

// A reconnect that cannot finish its bridge uses its original authoritative tail.
it('accepts the initial tail when both bounded bridge pages miss the retained edge', async () => {
  // Arrange a plausible short rank gap whose directional pages find sparse later facts.
  const initial = page([fact(10)], 10);
  const tail = { ...page([fact(80)], 80, true), count_before: 5 };
  vi.mocked(fetchTask)
    .mockResolvedValueOnce(initial)
    .mockResolvedValueOnce(tail)
    .mockResolvedValueOnce({ ...page([fact(70)], 80, true, true), count_before: 4 })
    .mockResolvedValueOnce({ ...page([fact(60)], 80, true, true), count_before: 3 });
  const { result, current } = harness();
  await waitFor(() => expect(current()?.transportCursor).toBe(10));
  // Act on an attached, positively opened reconnect.
  await act(async () => {
    expect(await result.current.onReconnect('reconnect')).toBe(true);
  });
  // Assert the incomplete bridge is not retained and there is no duplicate tail GET.
  expect(
    vi
      .mocked(fetchTask)
      .mock.calls.slice(1)
      .map(([, params]) => params),
  ).toEqual([{}, { before: 80, limit: 50 }, { before: 70, limit: 50 }]);
  expect(current()?.timeline.toArray()).toEqual(tail.timeline);
  expect(current()?.placementResetGen).toBe(1);
});

// Only winning post-proof history metadata can replace a discarded confirmation read.
it.each(['success', 'failure', 'pre-proof', 'child review', 'changed proof'])(
  'reconciles proof across a %s history jump',
  async (outcome) => {
    // Arrange a warm window, an independently held refresh and a head read.
    const initial = { ...page([fact(10)], 10, true), metadata_digest: 'boot:old' };
    const updated = { ...page([fact(10)], 10, true), metadata_digest: 'boot:new' };
    const refresh = deferred<TaskSnapshot>();
    const jump = deferred<TaskSnapshot>();
    vi.mocked(fetchTask)
      .mockResolvedValueOnce(initial)
      .mockImplementationOnce(() => refresh.promise)
      .mockImplementationOnce(() => jump.promise)
      .mockResolvedValue(updated);
    const { result, client, key, current, rerender } = harness();
    await waitFor(() => expect(current()?.metadataDigest).toBe('boot:old'));
    const accept = () =>
      result.current.acceptStream({ bootId: 'boot', grantEpoch: 0, afterRead: nextReadSequence() });
    if (outcome !== 'pre-proof') act(accept);

    // Act by starting a refresh, superseding its window and delivering a live-only write.
    let reading!: ReturnType<typeof result.current.query.refetch>;
    let navigating!: ReturnType<typeof result.current.jumpToTop>;
    act(() => {
      reading = result.current.query.refetch();
      navigating = result.current.jumpToTop();
      if (outcome === 'pre-proof') accept();
      client.setQueryData<TaskState>(key, (cached) => cached && appendActivity(cached, fact(11)));
    });
    await act(async () => {
      refresh.resolve(updated);
      await reading;
    });
    // Assert that neither the discarded result nor the live write confirms the task.
    expect(result.current.confirmed).toBe(false);

    // Act by settling the replacement before any further stream activity.
    await act(async () => {
      if (outcome === 'failure') jump.reject(new Error('head unavailable'));
      else if (outcome === 'child review' || outcome === 'changed proof') {
        if (outcome === 'changed proof') act(accept);
        rerender({ active: false });
      } else jump.resolve({ ...updated, has_after: true });
      if (outcome !== 'child review' && outcome !== 'changed proof') await navigating;
    });
    if (outcome === 'child review' || outcome === 'changed proof') {
      await act(async () => {
        await navigating;
        jump.resolve({ ...updated, has_after: true, timeline: [fact(1)] });
      });
    }
    // Assert the abandoned window never lands and only the current displaced proof can retry.
    if (outcome === 'child review' || outcome === 'changed proof') {
      rerender({ active: true });
      expect(current()?.timeline.first()?.cursor).toBe(10);
      expect(current()?.has_after).toBe(false);
    }
    if (outcome === 'pre-proof' || outcome === 'changed proof') {
      expect(result.current.confirmed).toBe(false);
      expect(fetchTask).toHaveBeenCalledTimes(3);
    } else {
      await waitFor(() => expect(result.current.confirmed).toBe(true));
      expect(fetchTask).toHaveBeenCalledTimes(outcome === 'success' ? 3 : 4);
    }
  },
);

// The historical cut never captures the transport resume watermark or a racing live tail.
it('fences older paging across a disjoint jump and preserves live handoff frames', async () => {
  // Arrange a pending backward page and later a pending jump to the live tail.
  const older = deferred<TaskSnapshot>();
  const tail = deferred<TaskSnapshot>();
  vi.mocked(fetchTask).mockImplementation(async (_id, params) => {
    if (params.before === 10) return older.promise;
    if (params.after === 0) return page([fact(1)], 20, false, true);
    if (params.limit === 1)
      return { ...page([fact(30)], 30, true), count_before: 12, history_indices: [12] };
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
  await waitFor(() =>
    expect(result.current.historyPosition).toMatchObject({
      before: 0,
      within: 1,
      after: 12,
    }),
  );
  expect([...result.current.historyPosition.indices]).toEqual([[1, 0]]);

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

// Only the latest successful seek replaces the cut; a failed move can be retried in place.
it('seeks disjoint task history and updates ranks across reads and live additions', async () => {
  // Arrange sparse cursors, a held seek, and a transient failure at the next target.
  const slow = deferred<TaskSnapshot>();
  let attempts = 0;
  vi.mocked(fetchTask).mockImplementation(async (_id, params) => {
    if (params.seek === 2) return slow.promise;
    if (params.seek === 5) {
      if (++attempts === 1) throw new Error('temporarily unavailable');
      return {
        ...page([fact(30), fact(35)], 100, true, true),
        count_before: 4,
        count_within: 2,
        count_after: 4,
        history_indices: [4, 5],
      };
    }
    if (params.before === 30)
      return {
        ...page([fact(4), fact(12)], 100, true, true),
        count_before: 1,
        count_within: 3,
        count_after: 6,
        history_indices: [1, 3],
      };
    if (params.after === 35)
      return {
        ...page([fact(50), fact(100)], 100, true),
        count_before: 6,
        count_within: 4,
        count_after: 0,
        history_indices: [6, 9],
      };
    return {
      ...page([fact(90), fact(100)], 100, true),
      count_before: 8,
      count_within: 2,
      count_after: 0,
      history_indices: [8, 9],
    };
  });
  const { result, client, key } = harness();
  await waitFor(() => expect(result.current.query.isSuccess).toBe(true));

  // Act by superseding the unresolved jump with a failed seek.
  let pending!: Promise<boolean>;
  act(() => {
    pending = result.current.seekHistory(2);
  });
  await act(async () => expect(await result.current.seekHistory(5)).toBe(false));
  await act(async () => {
    slow.resolve(page([fact(4)], 100, false, true));
    expect(await pending).toBe(false);
  });

  // Assert that neither request moved or replaced the original view.
  expect(result.current.olderError).toBeInstanceOf(Error);
  expect(result.current.historyTarget).toBeNull();
  expect([...result.current.historyPosition.indices]).toEqual([
    [90, 8],
    [100, 9],
  ]);

  // Act by retrying the same destination.
  await act(async () => expect(await result.current.seekHistory(5)).toBe(true));

  // Assert that the response replaces rather than merges the old page.
  expect(result.current.olderError).toBeUndefined();
  expect(result.current.historyTarget).toMatchObject({ index: 5, version: expect.any(Number) });
  expect(result.current.historyPosition).toMatchObject({ before: 4, within: 2, after: 4 });
  expect([...result.current.historyPosition.indices]).toEqual([
    [30, 4],
    [35, 5],
  ]);

  // Act by moving backward, then filling the tail and receiving a sparse live cursor.
  await act(async () => {
    await result.current.loadOlder();
  });
  expect(result.current.historyPosition).toMatchObject({ before: 1, within: 5, after: 4 });
  await act(async () => {
    await result.current.loadNewer();
  });
  act(() => client.setQueryData<TaskState>(key, (cached) => appendActivity(cached, fact(1000))));

  // Assert that both adjacent reads retained absolute ranks and live append added just one rank.
  await waitFor(() => expect(result.current.historyPosition.indices.get(1000)).toBe(10));
  expect(result.current.historyPosition).toMatchObject({ before: 1, within: 10, after: 0 });
  expect(result.current.historyPosition.indices.get(35)).toBe(5);

  // Act and assert that another explicit jump retires the seek landing.
  await act(async () => {
    await result.current.jumpToLatest();
  });
  expect(result.current.historyTarget).toBeNull();
});

// Opening a session hides the task stream without changing the selected task ID.
it.each(['seek', 'top', 'latest'] as const)(
  'discards a pending task %s when the same task stream is hidden',
  async (mode) => {
    // Arrange a pending replacement of the task tail.
    const slow = deferred<TaskSnapshot>();
    vi.mocked(fetchTask).mockResolvedValue(page([fact(90)], 100, true));
    const { current, rerender, result } = harness();
    await waitFor(() => expect(result.current.query.isSuccess).toBe(true));
    let signal: AbortSignal | undefined;
    vi.mocked(fetchTask).mockImplementationOnce((_id, _params, requestSignal) => {
      signal = requestSignal;
      return slow.promise;
    });
    let pending!: Promise<boolean | undefined>;
    act(() => {
      pending = {
        seek: () => result.current.seekHistory(5),
        top: result.current.jumpToTop,
        latest: result.current.jumpToLatest,
      }[mode]();
    });

    // Act by selecting a session and returning before the task replacement arrives.
    rerender({ active: false });
    rerender({ active: true });
    let moved: boolean | undefined;
    await act(async () => {
      slow.resolve(page([fact(30)], 100, true, true));
      moved = await pending;
    });

    // Assert the read was cancelled and the task reopens without a stale landing.
    expect(signal?.aborted).toBe(true);
    expect(moved).not.toBe(true);
    expect(current()?.timeline.first()?.cursor).toBe(90);
    expect(result.current.historyTarget).toBeNull();
    expect(result.current.olderError).toBeUndefined();
  },
);

// Paging failures are only recoverable while the same task's stream is mounted.
it('does not resurrect a paging failure after leaving and returning to a task', async () => {
  // Arrange a failed seek on the first task.
  const failure = new Error('Seek failed');
  vi.mocked(fetchTask).mockImplementation(async (_id, params) => {
    if (params.seek !== undefined) throw failure;
    return page([fact(90)], 100, true);
  });
  const { rerender, result } = harness();
  await waitFor(() => expect(result.current.query.isSuccess).toBe(true));
  await act(async () => {
    await result.current.seekHistory(5);
  });
  expect(result.current.olderError).toBe(failure);

  // Act by selecting another task and then returning without another paging action.
  rerender({ active: true, id: 'other-task' });
  rerender({ active: true });

  // Assert that the old stream's error is no longer offered for retry.
  expect(result.current.olderError).toBeUndefined();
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
