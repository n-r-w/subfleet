import {
  QueryClient,
  QueryClientProvider,
  useInfiniteQuery,
  useQuery,
} from '@tanstack/react-query';
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest';
import * as api from '../api/client';
import { getProjectWorktrees } from '../api/client';
import type {
  Activity,
  SessionDetailResponse,
  TaskSnapshot,
  TranscriptEntry,
  WebSessionDetail,
} from '../api/types';
import { detail } from '../test/fixtures';
import { transcriptHistory } from '../test/transcript';
import {
  createSessionDetailCache,
  reconcileSessionTail,
  visibleTranscriptEntries,
} from './sessionCache';
import { type TaskState, taskState } from './taskHistory';
import { useTask } from './useTask';
import { sessionDetailQueryKey, useWebStream } from './useWebStream';

class FakeEventSource {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  static instances: FakeEventSource[] = [];

  readonly url: string;
  readyState = FakeEventSource.CONNECTING;
  onopen: ((ev: Event) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;
  private listeners = new Map<string, Set<(ev: MessageEvent<string>) => void>>();

  constructor(url: string) {
    this.url = url;
    FakeEventSource.instances.push(this);
  }

  addEventListener(type: string, listener: EventListenerOrEventListenerObject): void {
    const fn =
      typeof listener === 'function'
        ? (listener as (ev: MessageEvent<string>) => void)
        : (ev: MessageEvent<string>) => listener.handleEvent(ev);
    let set = this.listeners.get(type);
    if (!set) {
      set = new Set();
      this.listeners.set(type, set);
    }
    set.add(fn);
  }

  removeEventListener(type: string, listener: EventListenerOrEventListenerObject): void {
    const set = this.listeners.get(type);
    if (set && typeof listener === 'function') {
      set.delete(listener as (ev: MessageEvent<string>) => void);
    }
  }

  close(): void {
    this.readyState = FakeEventSource.CLOSED;
  }

  emitOpen(): void {
    this.readyState = FakeEventSource.OPEN;
    this.onopen?.(new Event('open'));
  }

  emitError(nextReadyState: number = FakeEventSource.CONNECTING): void {
    this.readyState = nextReadyState;
    this.onerror?.(new Event('error'));
  }

  emitEvent(name: string, payload: unknown): void {
    const event = new MessageEvent<string>(name, { data: JSON.stringify(payload) });
    for (const fn of this.listeners.get(name) ?? []) {
      fn(event);
    }
  }
}

function makeSession(overrides: Partial<WebSessionDetail> = {}): WebSessionDetail {
  return {
    transcript_cursor: 0,
    id: 'sf-1',
    local_id: 'local-1',
    agent: 'coder',
    initiator: 'orchestrator',
    cwd: '/repo',
    physical_cwd: '/repo',
    status: 'running',
    description: 'Implement feature',
    waiting: false,
    has_write_fault: false,
    created_at: '2026-12-17T08:00:00Z',
    updated_at: '2026-12-17T08:01:00Z',
    latest_activity_at: '2026-12-17T08:01:00Z',
    orchestrator_id: 'orch-1',
    root_orchestrator_id: 'orch-1',
    backend: 'codex',
    driver: 'codex-cli',
    last_event_seq: 5,
    has_runtime: true,
    ...overrides,
  };
}

function makeEntry(index: number, overrides: Partial<TranscriptEntry> = {}): TranscriptEntry {
  return {
    index,
    kind: 'prompt',
    hidden: false,
    turn_number: 1,
    created_at: '2026-12-17T08:00:10Z',
    status: 'info',
    text: `entry-${index}`,
    ...overrides,
  };
}

function makeDetailResponse(
  id: string,
  seq: number,
  entries: TranscriptEntry[],
): SessionDetailResponse {
  const history = transcriptHistory([...entries].sort((a, b) => a.index - b.index));
  const cursors = [...new Set(history.map((row) => row.cursor))];
  return {
    project_key: 'p_abc',
    cursor: seq,
    history,
    count_before: 0,
    count_within: cursors.length,
    count_after: 0,
    history_indices: history.map(({ cursor }) => cursors.indexOf(cursor)),
    session: makeSession({ id, last_event_seq: seq, transcript_cursor: seq }),
    last_event_seq: seq,
    has_before: false,
    has_after: false,
    subagent_roles: { child1: 'investigator' },
  };
}

describe('sessionCache pure reconciliation', () => {
  it('filters hidden entries and rejects stale detail snapshots', () => {
    // Arrange hidden and unordered entries.
    const current = createSessionDetailCache(
      makeDetailResponse('sf-1', 6, [makeEntry(2), makeEntry(0, { hidden: true }), makeEntry(1)]),
    );

    // Act when an older read arrives after the current snapshot.
    const merged = reconcileSessionTail(
      current,
      makeDetailResponse('sf-1', 5, [makeEntry(0)]),
      1,
      true,
    );

    // Assert the current entries survive and only visible ones appear in order.
    expect(merged).toBe(current);
    expect(merged.history[0]?.entry?.hidden).toBe(true);
    expect(visibleTranscriptEntries(merged).map((entry) => entry.index)).toEqual([1, 2]);
  });
});

function TestQueryWrapper({
  queryClient,
  children,
}: {
  queryClient: QueryClient;
  children: ReactNode;
}) {
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}

describe('useWebStream hook', () => {
  const originalEventSource = globalThis.EventSource;

  beforeEach(() => {
    FakeEventSource.instances = [];
    vi.useFakeTimers();
    Object.defineProperty(globalThis, 'EventSource', {
      configurable: true,
      writable: true,
      value: FakeEventSource,
    });
  });

  afterEach(() => {
    // Unmount hook trees before restoring timers and EventSource.
    cleanup();
    vi.useRealTimers();
    Object.defineProperty(globalThis, 'EventSource', {
      configurable: true,
      writable: true,
      value: originalEventSource,
    });
  });

  it('resumes the task cursor and refreshes only the current session after a switch', async () => {
    // Arrange two sessions with native sequences distinct from the task cursor.
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    queryClient.setQueryData(
      sessionDetailQueryKey('sf-1'),
      createSessionDetailCache(makeDetailResponse('sf-1', 10, [makeEntry(0)])),
    );
    queryClient.setQueryData(
      sessionDetailQueryKey('sf-2'),
      createSessionDetailCache(makeDetailResponse('sf-2', 3, [makeEntry(0)])),
    );
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries');
    const refetchSpy = vi.spyOn(queryClient, 'refetchQueries');

    queryClient.setQueryData(['task', 'orch-1'], { transportCursor: 20 });
    const { result, rerender } = renderHook(
      (sessionId: string) => useWebStream({ sessionId, taskId: 'orch-1' }),
      {
        initialProps: 'sf-1',
        wrapper: ({ children }) => (
          <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
        ),
      },
    );

    // Assert the task cursor selects the stream position.
    expect(FakeEventSource.instances).toHaveLength(1);
    expect(FakeEventSource.instances[0]?.url).toBe('/api/v1/web/stream?task=orch-1&after_seq=20');

    // Act open connection after an outcome could have been missed.
    await act(async () => {
      FakeEventSource.instances[0]?.emitOpen();
    });
    expect(result.current.connectionState).toBe('live');
    expect(invalidateSpy).toHaveBeenCalledWith(
      { queryKey: ['outcomes'] },
      { cancelRefetch: false },
    );
    invalidateSpy.mockClear();

    // Act switch sessions in the same task and disconnect after a newer snapshot.
    rerender('sf-2');
    expect(FakeEventSource.instances).toHaveLength(1);
    queryClient.setQueryData(['task', 'orch-1'], { transportCursor: 25 });
    act(() => {
      FakeEventSource.instances[0]?.emitError(FakeEventSource.CLOSED);
    });
    expect(result.current.connectionState).toBe('disconnected');

    act(() => {
      vi.advanceTimersByTime(1100);
    });
    expect(FakeEventSource.instances).toHaveLength(2);
    expect(FakeEventSource.instances[1]?.url).toBe('/api/v1/web/stream?task=orch-1&after_seq=25');

    // Act reopen after disconnect -> refreshes active grants, leaving inactive sessions stale.
    await act(async () => {
      FakeEventSource.instances[1]?.emitOpen();
    });
    expect(result.current.connectionState).toBe('live');
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['task'], refetchType: 'none' });
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['tasks'] }, { cancelRefetch: false });
    expect(invalidateSpy).toHaveBeenCalledWith(
      { queryKey: ['outcomes'] },
      { cancelRefetch: false },
    );
    expect(invalidateSpy).toHaveBeenCalledWith({
      queryKey: ['sessionDetail'],
      refetchType: 'none',
    });
    expect(queryClient.getQueryState(sessionDetailQueryKey('sf-1'))?.isInvalidated).toBe(true);
    expect(
      refetchSpy.mock.calls.filter(([filters]) => filters?.queryKey?.[0] === 'sessionDetail'),
    ).toEqual([[{ queryKey: sessionDetailQueryKey('sf-2'), exact: true }]]);
  });

  // A fresh historical connection waits for a new snapshot cut; its loaded page never becomes a resume watermark.
  it('resumes a detached subscription from the post-outage snapshot', async () => {
    // Arrange a detached page and a reconnect read that has not resolved yet.
    const queryClient = new QueryClient();
    const key = ['task', 'orch-1'];
    queryClient.setQueryData(key, {
      has_after: true,
      transportCursor: 25,
      loadedBounds: { firstCursor: 1, lastCursor: 5 },
    });
    let complete!: () => void;
    const onReconnect = vi.fn(
      () =>
        new Promise<boolean>((resolve) => {
          complete = () => {
            queryClient.setQueryData(key, {
              has_after: true,
              transportCursor: 30,
              loadedBounds: { firstCursor: 1, lastCursor: 5 },
            });
            resolve(true);
          };
        }),
    );
    renderHook(() => useWebStream({ taskId: 'orch-1', onReconnect }), {
      wrapper: ({ children }) => (
        <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
      ),
    });
    // Act by dropping the connection and waiting for reconnect to request the cut.
    expect(FakeEventSource.instances[0]?.url).toContain('after_seq=25');
    act(() => FakeEventSource.instances[0]?.emitError(FakeEventSource.CLOSED));
    await act(async () => vi.advanceTimersByTimeAsync(1000));
    expect(onReconnect).toHaveBeenCalledOnce();
    expect(FakeEventSource.instances).toHaveLength(1);
    await act(async () => complete());

    // Assert resume selects the newly confirmed cut, not the historical bounds.
    expect(FakeEventSource.instances[1]?.url).toBe('/api/v1/web/stream?task=orch-1&after_seq=30');
  });

  // A losing jump hands recovery back; a winner ignores a late failure of the displaced read.
  it.each([
    ['reset', 'cancel'],
    ['reset', 'fail'],
    ['reset', 'win'],
    ['detached', 'cancel'],
    ['detached', 'win'],
  ] as const)('resumes %s recovery when a history jump ends in %s', async (reason, outcome) => {
    // Arrange held recovery and history reads, with the Workbench's retry enabled for winning jumps.
    const client = new QueryClient({
      defaultOptions: { queries: { retry: outcome === 'win' ? 1 : false, retryDelay: 0 } },
    });
    const taskId = detail.task.id;
    const key = ['task', taskId];
    const snapshot = (cursor: number, rowCursor: number, hasAfter: boolean): TaskSnapshot =>
      ({
        ...detail,
        cursor,
        has_after: hasAfter,
        timeline: [{ cursor: rowCursor, kind: 'text', created_at: detail.task.created_at }],
        count_before: 0,
        count_within: 1,
        count_after: Number(hasAfter),
        history_indices: [0],
      }) as TaskSnapshot;
    client.setQueryData(key, taskState(snapshot(2, 1, reason === 'detached')));
    let settleRecovery!: (page: TaskSnapshot) => void;
    let failRecovery!: (error: Error) => void;
    let settleJump!: (page: TaskSnapshot) => void;
    let failJump!: (error: Error) => void;
    const fetch = vi
      .spyOn(api, 'fetchTask')
      .mockImplementationOnce(
        () =>
          new Promise((resolve, reject) => {
            settleRecovery = resolve;
            failRecovery = reject;
          }),
      )
      .mockImplementationOnce(
        () =>
          new Promise((resolve, reject) => {
            settleJump = resolve;
            failJump = reject;
          }),
      )
      .mockImplementation(async () => {
        if (outcome === 'win') throw new Error('Superseded recovery retry failed');
        return snapshot(302, 302, false);
      });
    onTestFinished(() => fetch.mockRestore());
    const { result, rerender } = renderHook(
      (historyActive: boolean) => {
        const task = useTask(taskId, historyActive);
        const stream = useWebStream({
          taskId,
          onReconnect: task.onReconnect,
          onTaskSynced: (_taskId, proof, cut) => task.acceptStream(proof, cut),
          resumeVersion: task.resumeVersion,
        });
        return { task, stream };
      },
      {
        initialProps: true,
        wrapper: ({ children }) => (
          <TestQueryWrapper queryClient={client}>{children}</TestQueryWrapper>
        ),
      },
    );
    const first = FakeEventSource.instances[0];
    if (!first) throw new Error('Expected the original subscription');

    // Act by starting recovery, then fencing it with a jump before the read finishes.
    await act(async () => {
      first.emitOpen();
      if (reason === 'reset') first.emitEvent('task_reset', {});
      else {
        first.emitError(FakeEventSource.CLOSED);
        await vi.advanceTimersByTimeAsync(1000);
      }
    });
    expect(fetch).toHaveBeenCalledTimes(1);
    let jump!: Promise<unknown>;
    act(() => {
      jump = result.current.task.jumpToTop();
    });
    const cancelWhileReading = reason === 'detached' && outcome === 'cancel';
    if (!cancelWhileReading && outcome !== 'win')
      await act(async () => settleRecovery(snapshot(301, 301, false)));
    expect(client.getQueryData<TaskState>(key)?.transportCursor).toBe(2);
    expect(FakeEventSource.instances).toHaveLength(1);

    // Act by letting the jump win, fail, or get canceled on entering a child.
    if (outcome === 'cancel') {
      rerender(false);
      await act(async () => {
        await jump;
      });
      rerender(true);
      if (cancelWhileReading) await act(async () => settleRecovery(snapshot(301, 301, false)));
    } else {
      await act(async () => {
        if (outcome === 'win') settleJump(snapshot(302, 1, true));
        else failJump(new Error('History page unavailable'));
        await jump;
      });
    }

    // Assert a single reopened stream uses the settled cut and no extra tail read follows a winner.
    await vi.waitFor(() => expect(FakeEventSource.instances).toHaveLength(2));
    const resumed = FakeEventSource.instances[1];
    expect(resumed?.url).toContain('after_seq=302');
    await act(async () => {
      resumed?.emitOpen();
      resumed?.emitEvent('stream_synced', { boot_id: 'boot', task_synced: true });
    });
    expect(result.current.stream.connectionState).toBe('live');
    expect(result.current.stream.grantContinuity).toBe(true);
    expect(result.current.task.confirmed).toBe(true);
    expect(client.getQueryData<TaskState>(key)?.transportCursor).toBe(302);

    if (outcome === 'win') {
      // Act on the old GET failing after the replacement stream confirmed the task.
      await act(async () => {
        failRecovery(new Error('Superseded recovery failed'));
        await vi.advanceTimersByTimeAsync(1);
      });
      // Assert the obsolete failure cannot surface, disable writes, or retry.
      expect(result.current.task.readError).toBeNull();
      expect(result.current.task.confirmed).toBe(true);
    }
    expect(fetch.mock.calls.map(([, options]) => options)).toEqual(
      outcome === 'win'
        ? [{}, { after: 0, before: undefined, limit: 50 }]
        : [{}, { after: 0, before: undefined, limit: 50 }, {}],
    );
    expect(FakeEventSource.instances).toHaveLength(2);
  });

  // An unresolved direct session must not subscribe to the prior task or a fleet stream.
  it('defers the stream until the direct session target resolves', () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries');

    renderHook(() => useWebStream({ sessionId: 'sf-pending', deferred: true }), {
      wrapper: ({ children }) => (
        <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
      ),
    });

    // Assert no subscription or fleet refresh while the owner is unknown.
    expect(FakeEventSource.instances).toHaveLength(0);
    expect(invalidateSpy).not.toHaveBeenCalled();
  });

  // Fleet streaming, workspace changes, and reconnects refresh different families.
  it('invalidates the refresh matrix without running heavy Git status on fleet events', async () => {
    // Arrange an open stream and record family invalidations.
    const queryClient = new QueryClient();
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries');
    const { result } = renderHook(() => useWebStream({}), {
      wrapper: ({ children }) => (
        <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
      ),
    });
    const stream = FakeEventSource.instances[0];
    if (!stream) throw new Error('Expected an open stream');
    const fleet = [
      'tasks',
      'outcomes',
      'stopScope',
      'worktreeCounts',
      'board',
      'workStages',
      'projectSummary',
    ];
    const workspace = [
      'projects',
      'project',
      'worktrees',
      'worktreeCounts',
      'allWorktrees',
      'directories',
      'launch-options',
      'gitRefs',
      'gitReview',
      'settings',
      'tasks',
      'task',
      'projectSummary',
      'webTerminals',
      'memory',
      'board',
      'workStages',
    ];
    const families = () =>
      new Set(invalidate.mock.calls.flatMap(([filter]) => filter?.queryKey ?? []));

    // Act and assert separately so opening the stream cannot mask a fleet invalidation.
    await act(async () => stream.emitEvent('fleet_changed', {}));
    expect(families()).toEqual(new Set(fleet));
    expect(result.current.checkoutRevision).toBe(0);
    invalidate.mockClear();
    await act(async () => stream.emitEvent('workspace_changed', { rev: 2 }));
    expect(families()).toEqual(new Set(workspace));
    expect(result.current.checkoutRevision).toBe(1);
    invalidate.mockClear();
    await act(async () => {
      stream.emitError(FakeEventSource.CONNECTING);
      stream.emitOpen();
    });
    expect(families()).toEqual(new Set([...fleet, ...workspace, 'sessionDetail']));
    expect(result.current.checkoutRevision).toBe(2);
  });

  // Live query observers turn the matrix into real count updates without more Git probes.
  it('refetches lightweight worktree counts but sends no status request on fleet_changed', async () => {
    // Arrange status and count observers using the production API client.
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    let countReads = 0;
    const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      if (String(input).endsWith('false')) countReads++;
      return Response.json({ running_count: countReads });
    });
    try {
      renderHook(
        () => {
          useWebStream({});
          useQuery({
            queryKey: ['worktrees', 'p', 'status'],
            queryFn: ({ signal }) => getProjectWorktrees('p', true, signal),
          });
          useQuery({
            queryKey: ['worktreeCounts', 'p'],
            queryFn: ({ signal }) => getProjectWorktrees('p', false, signal),
          });
        },
        {
          wrapper: ({ children }) => (
            <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
          ),
        },
      );
      await act(async () => {});
      expect(fetch).toHaveBeenCalledTimes(2);
      fetch.mockClear();

      // Act by emitting only the fleet invalidation.
      await act(async () => FakeEventSource.instances[0]?.emitEvent('fleet_changed', {}));

      // Assert the only fetch was lightweight and that its value reached the cache.
      expect(fetch).toHaveBeenCalledOnce();
      expect(fetch.mock.calls[0]?.[0]).toBe(
        '/api/v1/web/projects/p/worktrees?include_status=false',
      );
      expect(queryClient.getQueryData(['worktreeCounts', 'p'])).toEqual({ running_count: 2 });
    } finally {
      fetch.mockRestore();
    }
  });

  // Verifies reconnect refetches sessionDetail also when its query is currently in error state.
  it('refetches errored sessionDetail on reconnect after outage', async () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    // Arrange a failed sessionDetail query in the cache.
    await queryClient
      .fetchQuery({
        queryKey: sessionDetailQueryKey('sf-err'),
        queryFn: () => Promise.reject(new Error('offline')),
      })
      .catch(() => {});
    const refetchSpy = vi.spyOn(queryClient, 'refetchQueries');

    renderHook(() => useWebStream({ sessionId: 'sf-err' }), {
      wrapper: ({ children }) => (
        <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
      ),
    });

    // Act disconnect then reconnect.
    act(() => {
      FakeEventSource.instances[0]?.emitError(FakeEventSource.CONNECTING);
      FakeEventSource.instances[0]?.emitOpen();
    });

    // Assert errored sessionDetail query is refetched.
    expect(refetchSpy).toHaveBeenCalledWith({
      queryKey: sessionDetailQueryKey('sf-err'),
      exact: true,
    });
  });

  // Verifies Finding #1: fleet_changed during fetchNextPage() does not abort next-page fetch and triggers one trailing refresh after settlement.
  it('coalesces fleet_changed during fetchNextPage without aborting pagination and runs one trailing refresh', async () => {
    vi.useRealTimers();
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });

    interface PageData {
      offset: number;
      items: string[];
      hasMore: boolean;
    }

    const requestedOffsets: number[] = [];
    const abortedOffsets: number[] = [];
    let resolvePage1!: (data: PageData) => void;
    let page1Calls = 0;

    const { result } = renderHook(
      () => {
        const stream = useWebStream({});
        const sessions = useInfiniteQuery<
          PageData,
          Error,
          { pages: PageData[] },
          readonly string[],
          number
        >({
          queryKey: ['tasks', 'p_abc'],
          initialPageParam: 0,
          queryFn: ({ pageParam, signal }) => {
            requestedOffsets.push(pageParam);
            signal.addEventListener('abort', () => {
              abortedOffsets.push(pageParam);
            });
            if (pageParam === 1 && page1Calls === 0) {
              page1Calls += 1;
              return new Promise<PageData>((resolve) => {
                resolvePage1 = resolve;
              });
            }
            return Promise.resolve({
              offset: pageParam,
              items: [`page-${pageParam}`],
              hasMore: pageParam === 0,
            });
          },
          getNextPageParam: (lastPage) => (lastPage.hasMore ? lastPage.offset + 1 : undefined),
        });
        return { stream, sessions };
      },
      {
        wrapper: ({ children }) => (
          <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
        ),
      },
    );

    // Arrange wait for initial page 0 to resolve and open SSE stream.
    await waitFor(() => {
      expect(result.current.sessions.data?.pages).toHaveLength(1);
    });
    act(() => {
      FakeEventSource.instances[0]?.emitOpen();
    });

    await waitFor(() => {
      expect(requestedOffsets).toEqual([0, 0]);
      expect(result.current.sessions.isFetching).toBe(false);
    });
    requestedOffsets.shift();

    // Act start fetchNextPage (page 1) and emit multiple fleet_changed events while page 1 is in flight.
    let nextPagePromise!: Promise<unknown>;
    act(() => {
      nextPagePromise = result.current.sessions.fetchNextPage();
    });
    await waitFor(() => {
      expect(requestedOffsets).toEqual([0, 1]);
    });

    act(() => {
      FakeEventSource.instances[0]?.emitEvent('fleet_changed', {});
      FakeEventSource.instances[0]?.emitEvent('fleet_changed', {});
    });

    // Assert page 1 fetch was NOT aborted by fleet_changed.
    expect(abortedOffsets).toEqual([]);

    // Act settle page 1 fetch.
    await act(async () => {
      resolvePage1({ offset: 1, items: ['page-1'], hasMore: false });
      await nextPagePromise;
    });

    // Assert page 1 appended and exactly one coalesced trailing refresh ran across both pages [0, 1].
    await waitFor(() => {
      expect(requestedOffsets).toEqual([0, 1, 0, 1]);
      expect(result.current.sessions.data?.pages).toHaveLength(2);
    });
    expect(abortedOffsets).toEqual([]);
  });

  // A task event racing an active read requires one trailing read of that exact task.
  it('triggers one trailing refresh for a targeted task_changed during an initial read', async () => {
    vi.useRealTimers();
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });

    let resolveInitial!: (value: string[]) => void;
    let callCount = 0;

    const { result } = renderHook(
      () => {
        const stream = useWebStream({ taskId: 'orch-1' });
        const task = useQuery<string[]>({
          queryKey: ['task', 'orch-1'],
          queryFn: () => {
            callCount += 1;
            if (callCount === 1) {
              return new Promise<string[]>((resolve) => {
                resolveInitial = resolve;
              });
            }
            return Promise.resolve(['p_new']);
          },
        });
        return { stream, task };
      },
      {
        wrapper: ({ children }) => (
          <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
        ),
      },
    );

    // Arrange initial task fetch is pending with data === undefined.
    expect(callCount).toBe(1);
    expect(result.current.task.data).toBeUndefined();

    // Act: SSE delivers task_changed before the initial GET resolves.
    await act(async () => FakeEventSource.instances[0]?.emitEvent('task_changed', {}));

    // Act initial GET resolves with stale empty list [].
    act(() => {
      resolveInitial([]);
    });

    // Assert a trailing refresh runs automatically and loads ['p_new'].
    await waitFor(() => {
      expect(result.current.task.data).toEqual(['p_new']);
    });
    expect(callCount).toBe(2);
  });

  // A task replacement carrying accepted family cuts needs no fleet or session reads.
  it('does not refresh fleet or session caches on clean navigation with cuts', async () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    queryClient.setQueryData(
      sessionDetailQueryKey('sf-1'),
      createSessionDetailCache(makeDetailResponse('sf-1', 4, [makeEntry(0)])),
    );
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries');
    const refetchSpy = vi.spyOn(queryClient, 'refetchQueries');

    // Arrange a direct session route before its task is resolved.
    const { rerender } = renderHook(
      (taskId: string | undefined) =>
        useWebStream({ sessionId: 'sf-1', taskId, fleetCut: 'boot:1:1', outcomesCut: 'boot:1' }),
      {
        initialProps: undefined as string | undefined,
        wrapper: ({ children }) => (
          <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
        ),
      },
    );
    await act(async () => FakeEventSource.instances[0]?.emitOpen());
    expect(invalidateSpy).not.toHaveBeenCalled();

    // Act attach the resolved task and open its stream.
    rerender('orch-1');
    expect(FakeEventSource.instances).toHaveLength(2);
    act(() => {
      FakeEventSource.instances[1]?.emitOpen();
    });

    // Assert neither the clean fleet nor session cache needs a reconciliation read.
    expect(invalidateSpy).not.toHaveBeenCalled();
    expect(refetchSpy).not.toHaveBeenCalledWith(
      expect.objectContaining({ queryKey: sessionDetailQueryKey('sf-1') }),
    );
  });

  // Native background and result events update a detached invocation without fetching or moving it.
  it('updates only the matching detached tool and retains its result across bounded reads', async () => {
    vi.useRealTimers();
    // Arrange two attempts that reuse a tool ID and an independent mutable workflow call.
    const client = new QueryClient();
    const key = ['task', detail.task.id];
    const call: Activity = {
      cursor: 1,
      kind: 'tool_call',
      created_at: detail.task.created_at,
      chat: { attempt_id: 1, item_id: 'invocation', tool_id: 'shared', tool: 'exec' },
    };
    const mutable: Activity = {
      ...call,
      cursor: 2,
      chat: {
        attempt_id: 1,
        item_id: 'mutation',
        tool_id: 'workflow',
        tool: 'workflow_transition',
        tool_server: 'subfleet',
      },
    };
    const otherAttempt = { ...call, cursor: 3, chat: { ...call.chat, attempt_id: 2 } };
    const wire = {
      ...detail,
      timeline: [call, mutable, otherAttempt],
      history_indices: [0, 1, 2],
      count_within: 3,
      has_after: true,
    };
    const detached = taskState(wire as TaskSnapshot);
    client.setQueryData(key, detached);
    const fetch = vi.spyOn(api, 'fetchTask').mockImplementation(async (_id, options) => {
      // A bounded HTTP read returns only the facts before its exclusive right edge.
      const timeline = wire.timeline.filter((row) => row.cursor < (options?.before ?? Infinity));
      return {
        ...wire,
        cursor: detail.cursor + 2,
        timeline,
        history_indices: wire.history_indices.slice(0, timeline.length),
        count_within: timeline.length,
      } as TaskSnapshot;
    });
    onTestFinished(() => {
      fetch.mockRestore();
    });
    renderHook(
      () => {
        useTask(detail.task.id);
        useWebStream({ taskId: detail.task.id });
      },
      {
        wrapper: ({ children }) => (
          <TestQueryWrapper queryClient={client}>{children}</TestQueryWrapper>
        ),
      },
    );
    const current = () => client.getQueryData<TaskState>(key);
    const completed = '2026-01-01T00:01:00Z';

    // Act on a live background confirmation while the window is detached.
    await act(async () =>
      FakeEventSource.instances[0]?.emitEvent('task_activity', {
        ...call,
        cursor: detail.cursor + 1,
        chat: { ...call.chat, tool_server: 'shell', tool_background: true },
      }),
    );
    // Assert the retained invocation updates locally, without a metadata or bounded read.
    expect(current()?.history.rows.first()).toMatchObject({
      cursor: call.cursor,
      firstDisplayCursor: call.cursor,
      chat: { tool_background: true },
    });
    expect(fetch).not.toHaveBeenCalled();

    // Act on the later failed result while the window is detached.
    await act(async () =>
      FakeEventSource.instances[0]?.emitEvent('task_activity', {
        ...call,
        kind: 'tool_result',
        cursor: detail.cursor + 2,
        created_at: completed,
        chat: { ...call.chat, tool_failed: true, text: 'Command failed' },
      }),
    );

    // Assert the result supplies failure, output and timing without shifting the window or other call.
    const settlement = {
      kind: 'tool_result',
      firstDisplayCursor: call.cursor,
      completed_at: completed,
      chat: { tool_failed: true, text: 'Command failed', tool_background: true },
    };
    expect(current()?.history.rows.first()).toMatchObject(settlement);
    expect(current()?.history.rows.last()).toMatchObject(otherAttempt);
    expect(current()?.loadedBounds).toEqual(detached.loadedBounds);
    expect(current()?.has_after).toBe(true);
    expect(fetch).not.toHaveBeenCalled();

    // Act on independent reconciliation at the still-mutable workflow operation.
    await act(async () => client.refetchQueries({ queryKey: key, exact: true }));
    // Assert the invocation-only response does not undo the received result.
    expect(fetch).toHaveBeenCalledExactlyOnceWith(
      detail.task.id,
      expect.objectContaining({ before: mutable.cursor + 1 }),
      expect.anything(),
    );
    expect(current()?.history.rows.first()).toMatchObject(settlement);
  });

  // Detached prose does not revalidate even a dirty slice; independent settlement evidence still refreshes it.
  it.each(['turn_finished', 'failed tool', 'MCP tool', 'released visibility'])(
    'gates detached refresh until %s',
    async (settlement) => {
      vi.useRealTimers();
      // Arrange a dirty historical window with both an ordinary and a mutable tool.
      const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
      const key = ['task', detail.task.id];
      const chat = { attempt_id: 1, item_id: 'invoke', tool_id: 'one', tool_failed: false };
      const call: Activity = {
        cursor: 1,
        created_at: detail.task.created_at,
        kind: 'tool_call',
        hidden: settlement === 'released visibility' ? true : undefined,
        chat,
      };
      const mutable = {
        ...call,
        hidden: undefined,
        cursor: 2,
        chat: { ...chat, tool_id: 'two', tool: 'workflow_transition', tool_server: 'subfleet' },
      };
      const detached = {
        ...taskState({ ...detail, timeline: [call, mutable], has_after: true } as TaskSnapshot),
        dirty: true,
      };
      client.setQueryData(key, detached);
      const read = vi.fn(async () => client.getQueryData<TaskState>(key));
      renderHook(
        () => {
          useQuery({ queryKey: key, queryFn: read });
          useWebStream({ taskId: detail.task.id, fleetCut: 'boot:1:1', outcomesCut: 'boot:1' });
        },
        {
          wrapper: ({ children }) => (
            <TestQueryWrapper queryClient={client}>{children}</TestQueryWrapper>
          ),
        },
      );
      const stream = FakeEventSource.instances[0];
      const cursor = detail.cursor + 1;

      // Act on ordinary output, including a tool call with a wire-level false failure flag.
      await act(async () => {
        for (const [offset, kind] of ['text', 'thinking', 'tool_call'].entries())
          stream?.emitEvent('task_activity', {
            ...call,
            cursor: cursor + offset,
            kind,
            hidden: undefined,
            session_id: kind === 'thinking' ? 'sf-1' : undefined,
            chat:
              kind === 'tool_call'
                ? { ...chat, tool_id: 'unloaded' }
                : { attempt_id: 1, item_id: kind, text: 'delta', delta: true },
          });
      });

      // Assert no read and a current session hint, even though the window remains detached.
      expect(read).not.toHaveBeenCalled();
      expect(client.getQueryData<TaskState>(key)?.history.sessionCursors.get('sf-1')).toBe(
        cursor + 1,
      );
      const row = { ...call, cursor: cursor + 3 };

      // Act on a settlement or a correction that may affect the retained slice.
      await act(async () =>
        stream?.emitEvent(
          'task_activity',
          settlement === 'turn_finished'
            ? { ...row, kind: settlement }
            : settlement === 'failed tool'
              ? { ...row, chat: { ...chat, tool_id: 'unloaded', tool_failed: true } }
              : settlement === 'MCP tool'
                ? { ...row, chat: { ...chat, tool_id: 'unloaded', tool_server: 'subfleet' } }
                : { ...call, hidden: false },
        ),
      );

      // Assert a keyed visibility correction needs no read and restores the original invocation.
      if (settlement === 'released visibility') {
        expect(read).not.toHaveBeenCalled();
        expect(client.getQueryData<TaskState>(key)?.history.rows.first()?.cursor).toBe(call.cursor);
        return;
      }
      // Assert other settlement evidence still triggers the retained mutable-edge read.
      expect(read).toHaveBeenCalledTimes(1);
      expect(client.getQueryData<TaskState>(key)?.revalidateEnd).toBe(2);
    },
  );

  // An open task stream relies on task_changed for active task refetches instead of unrelated fleet_changed events.
  it('separates fleet refresh, targeted task refresh, and registry-wide invalidation', async () => {
    vi.useRealTimers();
    // Arrange active observers for the watched task, sidebar list, and stop scope, plus an inactive cached task.
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Infinity } },
    });
    queryClient.setQueryData(['task', 'orch-2'], { transportCursor: 4, has_after: false });
    const fetchTask = vi.fn(async () => ({ transportCursor: 10, has_after: false }));
    const fetchTasks = vi.fn(async () => []);
    const fetchStopScope = vi.fn(async () => ({ available: true }));

    renderHook(
      () => {
        useQuery({ queryKey: ['task', 'orch-1'], queryFn: fetchTask });
        useQuery({ queryKey: ['tasks'], queryFn: fetchTasks });
        useQuery({ queryKey: ['stopScope', 'orch-1'], queryFn: fetchStopScope });
        return useWebStream({ taskId: 'orch-1', fleetCut: 'boot:1:1', outcomesCut: 'boot:1' });
      },
      {
        wrapper: ({ children }) => (
          <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
        ),
      },
    );
    await waitFor(() => {
      expect(fetchTask).toHaveBeenCalledTimes(1);
      expect(fetchTasks).toHaveBeenCalledTimes(1);
      expect(fetchStopScope).toHaveBeenCalledTimes(1);
    });
    await act(async () => FakeEventSource.instances[0]?.emitOpen());
    fetchTask.mockClear();
    fetchTasks.mockClear();
    fetchStopScope.mockClear();

    // Act by emitting an unrelated fleet_changed event.
    act(() => FakeEventSource.instances[0]?.emitEvent('fleet_changed', {}));

    // Assert sidebar and stopScope refetch, without touching either task.
    await waitFor(() => {
      expect(fetchTasks).toHaveBeenCalledTimes(1);
      expect(fetchStopScope).toHaveBeenCalledTimes(1);
    });
    expect(fetchTask).not.toHaveBeenCalled();
    expect(queryClient.getQueryState(['task', 'orch-2'])?.isInvalidated).toBe(false);

    // Act by emitting task_changed when the watched task actually changes.
    act(() => FakeEventSource.instances[0]?.emitEvent('task_changed', {}));

    // Assert task_changed triggers only the watched task refetch.
    await waitFor(() => expect(fetchTask).toHaveBeenCalledTimes(1));
    expect(queryClient.getQueryState(['task', 'orch-2'])?.isInvalidated).toBe(false);

    // Act by emitting workspace_changed once (server no longer pairs it with a duplicate task_changed).
    fetchTask.mockClear();
    act(() => FakeEventSource.instances[0]?.emitEvent('workspace_changed', { rev: 2 }));

    // Assert workspace_changed refetches the active task exactly once.
    await waitFor(() => expect(fetchTask).toHaveBeenCalledTimes(1));
  });
});
