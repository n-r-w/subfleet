import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import type { TaskSnapshot } from '../api/types';
import { detail } from '../test/fixtures';
import { taskState } from './taskHistory';
import { useOutcomes } from './useOutcomes';

// Prime REST attention so only local cursor handling can change the badges.
function mountOutcomes(timelineCovered = false) {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['outcomes'], {
    outcomes: [{ id: 'other', cursor: 9, attention_cursor: 9, failure_cursor: 9 }],
  });
  const snapshot = taskState({
    ...detail,
    task: { ...detail.task, kind: 'managed', origin: 'observed', status: 'working' },
    timeline: [],
    history_indices: [],
    count_within: 0,
  } satisfies TaskSnapshot);
  let renders = 0;
  const hook = renderHook(
    (state) => {
      renders++;
      return useOutcomes(state, { timelineCovered });
    },
    {
      initialProps: snapshot,
      wrapper: ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    },
  );
  return { ...hook, client, snapshot, renders: () => renders };
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
  localStorage.clear();
});

// Cursor-only changes neither rescan storage nor update an unchanged badge map.
it('flushes 40 streaming deltas on the first dirty deadline without extra badge renders', () => {
  // Arrange an already acknowledged task and an unrelated unread failure.
  vi.useFakeTimers();
  const key = `subfleet:viewed:${detail.task.id}`;
  localStorage.setItem(key, String(detail.cursor));
  const writes = vi.spyOn(Storage.prototype, 'setItem');
  const keys = vi.spyOn(Storage.prototype, 'key');
  const { rerender, result, renders, snapshot } = mountOutcomes();
  const initialRenders = renders();
  const initialKeys = keys.mock.calls.length;
  const badges = result.current.unseen;

  // Act by delivering 40 deltas across a saturated one-second window.
  for (let i = 1; i <= 40; i++) {
    rerender({ ...snapshot, transportCursor: detail.cursor + i });
    if (i !== 40) act(() => vi.advanceTimersByTime(25));
  }

  // Assert the deadline has not slid and no intermediate reads, writes or badge renders occurred.
  expect(writes).not.toHaveBeenCalled();
  expect(keys).toHaveBeenCalledTimes(initialKeys);
  expect(renders()).toBe(initialRenders + 40);
  expect(result.current.unseen).toBe(badges);
  act(() => vi.advanceTimersByTime(25));
  expect(writes.mock.calls).toEqual([[key, String(detail.cursor + 40)]]);
});

// Browser storage can be blocked while the tab still shows accurate unread badges.
it('keeps acknowledgement in memory when writing storage fails', async () => {
  // Arrange unread attention in the currently visible chat and blocked writes.
  const writes = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
    throw new DOMException('Storage blocked', 'SecurityError');
  });
  const { client, result, rerender, snapshot } = mountOutcomes();
  const id = snapshot.task.id;

  // Act by leaving the chat and receiving outcomes for the read chat and an unread neighbor.
  rerender({ ...snapshot, task: { ...snapshot.task, id: 'next' } });
  client.setQueryData(['outcomes'], {
    outcomes: [
      { id, cursor: 0, attention_cursor: detail.cursor },
      { id: 'neighbor', cursor: 0, attention_cursor: detail.cursor },
    ],
  });

  // Assert the failed persistence attempt does not restore unread attention.
  await waitFor(() => expect(result.current.unseen.get('neighbor')).toBe('Updated'));
  expect(writes).toHaveBeenCalledWith(`subfleet:viewed:${id}`, String(detail.cursor));
  expect(result.current.unseen.has(id)).toBe(false);
});

// Outcome group metadata allows instant in-memory scoping of collapsed Chats badges.
it('filters unseen badges by group predicate directly from outcome rows', async () => {
  // Arrange outcomes spanning two groups and an ungrouped project.
  const { client, result } = mountOutcomes();
  client.setQueryData(['outcomes'], {
    outcomes: [
      {
        id: 't-work',
        project_key: 'proj-work',
        group_ids: ['grp_work'],
        cursor: 10,
        attention_cursor: 10,
      },
      {
        id: 't-personal-fail',
        project_key: 'proj-personal',
        group_ids: ['grp_personal'],
        cursor: 11,
        attention_cursor: 11,
        failure_cursor: 11,
      },
      {
        id: 't-ungrouped',
        project_key: 'proj-obs',
        cursor: 12,
        attention_cursor: 12,
      },
    ],
  });

  // Act and assert group-scoped badge filtering without refetching.
  await waitFor(() => expect(result.current.unseen.size).toBe(3));
  const workOnly = result.current.filterUnseen((groupIds) =>
    Boolean(groupIds?.includes('grp_work')),
  );
  expect([...workOnly.entries()]).toEqual([['t-work', 'Updated']]);

  const personalOnly = result.current.filterUnseen((groupIds) =>
    Boolean(groupIds?.includes('grp_personal')),
  );
  expect([...personalOnly.entries()]).toEqual([['t-personal-fail', 'Failed']]);

  const ungroupedOnly = result.current.filterUnseen(
    (groupIds) => !groupIds || groupIds.length === 0,
  );
  expect([...ungroupedOnly.entries()]).toEqual([['t-ungrouped', 'Updated']]);
});

// Local attention bridges a late REST read, without replacing an unseen failure or proving settlement.
it('merges covered attention with REST and retires it on archive or deletion', async () => {
  // Arrange a covered chat and an outcome read that precedes its first reply.
  const { client, result, rerender, snapshot } = mountOutcomes(true);
  const id = snapshot.task.id;
  const key = `subfleet:viewed:${id}`;
  let finish!: (response: Response) => void;
  const response = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  vi.spyOn(globalThis, 'fetch').mockReturnValueOnce(response);
  const read = client.invalidateQueries({ queryKey: ['outcomes'] });

  // Act by receiving live output before the earlier read returns without the chat.
  act(() => result.current.noteCoveredAttention(id, 12));
  await act(async () => {
    finish(Response.json({ outcomes_cut: 'boot:1', outcomes: [] }));
    await read;
  });

  // Assert late absence does not erase the unread reply or count as a settlement.
  expect(result.current.unseen.get(id)).toBe('Updated');
  expect(result.current.outcomeCursor).toBeUndefined();
  expect(localStorage.getItem(key)).toBeNull();

  // Act on a failure from REST, then more covered output.
  client.setQueryData(['outcomes'], {
    outcomes: [{ id, cursor: 10, attention_cursor: 11, failure_cursor: 11 }],
  });
  await waitFor(() => expect(result.current.unseen.get(id)).toBe('Failed'));
  act(() => result.current.noteCoveredAttention(id, 13));

  // Assert new local output neither clears the unseen failure nor raises the settlement cursor.
  expect(result.current.unseen.get(id)).toBe('Failed');
  expect(result.current.outcomeCursor).toBe(10);
  act(() => window.dispatchEvent(new StorageEvent('storage', { key, newValue: '11' })));
  expect(result.current.unseen.get(id)).toBe('Updated');

  // Act on archive and restore, then on a separate new reply and a committed deletion.
  rerender({ ...snapshot, task: { ...snapshot.task, archived: true } });
  expect(result.current.unseen.has(id)).toBe(false);
  rerender(snapshot);
  expect(result.current.unseen.has(id)).toBe(false);
  act(() => result.current.noteCoveredAttention(id, 14));
  expect(result.current.unseen.get(id)).toBe('Updated');
  act(() => result.current.retireCoveredAttention([id]));

  // Assert a retired local mark no longer contributes a badge.
  expect(result.current.unseen.has(id)).toBe(false);
});

// Visibility and route transitions flush accumulated marks without lowering other-tab watermarks.
it('flushes on route switch, tab hide and pagehide and merges only higher storage marks', () => {
  // Arrange a pending active-chat mark and an unrelated unread failure.
  vi.useFakeTimers();
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
  const { rerender, result, snapshot } = mountOutcomes();
  const key = `subfleet:viewed:${snapshot.task.id}`;
  const otherKey = 'subfleet:viewed:other';
  const other = { ...snapshot, task: { ...snapshot.task, id: 'next' } };
  const nextKey = 'subfleet:viewed:next';

  // Act by leaving the initially selected task.
  rerender(other);

  // Assert only the old task is flushed.
  expect(localStorage.getItem(key)).toBe(String(detail.cursor));
  expect(localStorage.getItem(nextKey)).toBeNull();

  // Act by hiding the tab, then dispatching a higher cross-tab mark followed by a stale one.
  act(() => {
    visibility.mockReturnValue('hidden');
    document.dispatchEvent(new Event('visibilitychange'));
    for (const mark of [10, 8])
      window.dispatchEvent(new StorageEvent('storage', { key: otherKey, newValue: String(mark) }));
  });

  // Assert the next task was flushed and the unseen failure stays acknowledged.
  expect(localStorage.getItem(nextKey)).toBe(String(detail.cursor));
  expect(result.current.unseen.has('other')).toBe(false);

  // Act by revealing the tab, receiving more output and leaving the page.
  act(() => {
    visibility.mockReturnValue('visible');
    document.dispatchEvent(new Event('visibilitychange'));
  });
  rerender({ ...other, transportCursor: detail.cursor + 1 });
  act(() => window.dispatchEvent(new Event('pagehide')));

  // Assert the latest mark survived pagehide.
  expect(localStorage.getItem(nextKey)).toBe(String(detail.cursor + 1));

  // Act by letting another tab write ahead before its storage event is delivered.
  rerender({ ...other, transportCursor: detail.cursor + 2 });
  localStorage.setItem(nextKey, String(detail.cursor + 3));
  act(() => vi.advanceTimersByTime(1000));

  // Assert the pending flush leaves the higher persisted mark intact.
  expect(localStorage.getItem(nextKey)).toBe(String(detail.cursor + 3));
});

// Terminal alerts track alert_cursor independently of quiet reply markers and clear via viewed cursors.
it('separates terminal alerts from intermediate replies and clears them locally and across tabs', async () => {
  // Arrange a running reply-only chat, a stopped updated chat, and a stopped failed chat.
  const { client, result, rerender, snapshot } = mountOutcomes();
  client.setQueryData(['outcomes'], {
    outcomes: [
      { id: 'working-reply', cursor: 0, attention_cursor: 12 },
      { id: 'done-chat', cursor: 14, attention_cursor: 14, alert_cursor: 14 },
      {
        id: 'failed-chat',
        cursor: 16,
        attention_cursor: 16,
        failure_cursor: 15,
        alert_cursor: 16,
      },
    ],
  });

  // Assert quiet unseen markers include all three while alerts include only stopped terminal chats.
  await waitFor(() => expect(result.current.unseen.size).toBe(3));
  expect(result.current.alertsSnapshot.alerts.has('working-reply')).toBe(false);
  expect(result.current.alertsSnapshot.alerts.get('done-chat')).toEqual({
    badge: 'Updated',
    cursor: 14,
  });
  expect(result.current.alertsSnapshot.alerts.get('failed-chat')).toEqual({
    badge: 'Failed',
    cursor: 16,
  });

  // Act by acknowledging the failed chat up to its failure cursor from another tab.
  act(() =>
    window.dispatchEvent(
      new StorageEvent('storage', { key: 'subfleet:viewed:failed-chat', newValue: '15' }),
    ),
  );

  // Assert the alert downgrades from Failed to Updated until the newer completion cursor is viewed.
  expect(result.current.alertsSnapshot.alerts.get('failed-chat')).toEqual({
    badge: 'Updated',
    cursor: 16,
  });

  // Act by viewing the failed chat directly in this tab.
  rerender({
    ...snapshot,
    task: { ...snapshot.task, id: 'failed-chat' },
    snapshotCursor: 16,
    transportCursor: 16,
  });

  // Assert the viewed chat clears from both unseen and alerts immediately.
  expect(result.current.alertsSnapshot.alerts.has('failed-chat')).toBe(false);
  expect(result.current.unseen.has('failed-chat')).toBe(false);
  expect(result.current.alertsSnapshot.alerts.get('done-chat')).toEqual({
    badge: 'Updated',
    cursor: 14,
  });
});

// Hidden tabs only fetch outcomes automatically when background notification tracking is enabled.
it('fetches outcomes while hidden only when keepActiveWhenHidden is enabled', async () => {
  // Arrange a hidden document and a mocked outcomes endpoint.
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
  const fetchSpy = vi
    .spyOn(globalThis, 'fetch')
    .mockImplementation(async () => Response.json({ outcomes_cut: 'boot:1', outcomes: [] }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

  // Act by mounting first without background tracking, then enabling keepActiveWhenHidden.
  const { rerender } = renderHook(
    ({ keepActive }) => useOutcomes(undefined, { keepActiveWhenHidden: keepActive }),
    {
      initialProps: { keepActive: false },
      wrapper: ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    },
  );

  // Assert no fetch runs while hidden and disabled.
  expect(fetchSpy).not.toHaveBeenCalled();

  rerender({ keepActive: true });

  // Assert enabling background tracking fetches outcomes even in a hidden tab.
  await waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(1));
});
