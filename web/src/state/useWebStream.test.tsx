import {
  QueryClient,
  QueryClientProvider,
  useInfiniteQuery,
  useQuery,
} from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  SessionDetailResponse,
  TranscriptEntry,
  WebSessionDetail,
  WebStreamTranscriptPatches,
} from '../api/types';
import {
  applySessionUpdated,
  applyTranscriptPatches,
  createSessionDetailCache,
  mergeSessionDetailSnapshot,
  visibleTranscriptEntries,
} from './sessionCache';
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
  return {
    project_key: 'p_abc',
    cursor: seq,
    history: [],
    session: makeSession({ id, last_event_seq: seq }),
    last_event_seq: seq,
    entries,
    subagent_roles: { child1: 'investigator' },
  };
}

describe('sessionCache pure reconciliation', () => {
  // Verifies cursor decoupling, stale patch dropping, hidden filtering, and stale snapshot rejection.
  it('decouples last_event_seq from session_updated, applies multi-patch updates, and filters hidden entries', () => {
    // Arrange initial snapshot at seq 5 with entry 0 (tool) and entry 1 (prompt).
    const initial = createSessionDetailCache(
      makeDetailResponse('sf-1', 5, [
        makeEntry(0, { kind: 'tool', tool_name: 'workflow_transition' }),
        makeEntry(1, { kind: 'prompt', text: 'do work' }),
      ]),
    );

    // Act apply session_updated claiming a higher session.last_event_seq (9) before patches arrive.
    const afterSessionUpdated = applySessionUpdated(
      initial,
      makeSession({ id: 'sf-1', status: 'idle', outcome: 'completed', last_event_seq: 9 }),
    );

    // Assert session metadata updated while cached.last_event_seq stayed at 5.
    expect(afterSessionUpdated.session.status).toBe('idle');
    expect(afterSessionUpdated.last_event_seq).toBe(5);

    // Act drop stale patch seq <= 5.
    const afterStalePatch = applyTranscriptPatches(afterSessionUpdated, {
      seq: 5,
      patches: [{ op: 'append', entry: makeEntry(2, { kind: 'answer', text: 'stale' }) }],
    });
    expect(afterStalePatch).toBe(afterSessionUpdated);

    // Act apply atomic multi-patch at seq 6 that hides index 0 and appends index 2 + merges subagent_roles.
    const patchFrame: WebStreamTranscriptPatches = {
      seq: 6,
      patches: [
        { op: 'update', entry: makeEntry(0, { kind: 'tool', hidden: true }) },
        { op: 'append', entry: makeEntry(2, { kind: 'workflow', text: 'transition' }) },
      ],
      subagent_roles: { child2: 'coder' },
    };
    const afterPatch = applyTranscriptPatches(afterSessionUpdated, patchFrame);

    // Assert index 0 remains in map as hidden, visible list filters it out, seq advanced to 6, and roles merged.
    expect(afterPatch.last_event_seq).toBe(6);
    expect(afterPatch.entriesByIndex[0]?.hidden).toBe(true);
    expect(visibleTranscriptEntries(afterPatch).map((e) => e.index)).toEqual([1, 2]);
    expect(afterPatch.subagent_roles).toEqual({ child1: 'investigator', child2: 'coder' });

    // Assert stale GET snapshot with lower last_event_seq is ignored.
    const staleSnapshot = mergeSessionDetailSnapshot(
      afterPatch,
      makeDetailResponse('sf-1', 5, [makeEntry(0)]),
    );
    expect(staleSnapshot).toBe(afterPatch);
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
    vi.useRealTimers();
    Object.defineProperty(globalThis, 'EventSource', {
      configurable: true,
      writable: true,
      value: originalEventSource,
    });
  });

  // Verifies cross-session ref sync, session_missing detachment, and disconnect/reconnect recovery.
  it('syncs after_seq across session switches, handles session_missing, and recovers after disconnect', () => {
    // Arrange cached details for sf-1 (seq 10) and sf-2 (seq 3).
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

    // Act mount watching sf-1 (loaded).
    const { result, rerender } = renderHook(
      ({ sessionId, ready }: { sessionId?: string; ready: boolean }) =>
        useWebStream({ sessionId, sessionDetailReady: ready }),
      {
        initialProps: { sessionId: 'sf-1', ready: true },
        wrapper: ({ children }) => (
          <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
        ),
      },
    );

    // Assert first EventSource opened with sf-1 and after_seq=10.
    expect(FakeEventSource.instances).toHaveLength(1);
    expect(FakeEventSource.instances[0]?.url).toBe('/api/v1/web/stream?session=sf-1&after_seq=10');

    // Act open connection after an outcome could have been missed.
    act(() => {
      FakeEventSource.instances[0]?.emitOpen();
    });
    expect(result.current.connectionState).toBe('live');
    expect(invalidateSpy).toHaveBeenCalledWith(
      { queryKey: ['outcomes'] },
      { cancelRefetch: false },
    );
    invalidateSpy.mockClear();

    // Act receive transcript_patches at seq 11 (must advance cursor without reopening EventSource).
    act(() => {
      FakeEventSource.instances[0]?.emitEvent('transcript_patches', {
        seq: 11,
        patches: [{ op: 'append', entry: makeEntry(1, { kind: 'answer', text: 'hello' }) }],
      });
    });
    expect(FakeEventSource.instances).toHaveLength(1);
    expect(queryClient.getQueryData(sessionDetailQueryKey('sf-1'))).toMatchObject({
      last_event_seq: 11,
    });

    // Act switch to sf-2, then switch back to cached sf-1.
    rerender({ sessionId: 'sf-2', ready: true });
    expect(FakeEventSource.instances).toHaveLength(2);
    expect(FakeEventSource.instances[1]?.url).toBe('/api/v1/web/stream?session=sf-2&after_seq=3');

    rerender({ sessionId: 'sf-1', ready: true });
    expect(FakeEventSource.instances).toHaveLength(3);
    expect(FakeEventSource.instances[2]?.url).toBe('/api/v1/web/stream?session=sf-1&after_seq=11');

    // Act simulate CLOSED error -> schedules backoff reconnect using latest seq 11.
    act(() => {
      FakeEventSource.instances[2]?.emitOpen();
      FakeEventSource.instances[2]?.emitError(FakeEventSource.CLOSED);
    });
    expect(result.current.connectionState).toBe('disconnected');

    act(() => {
      vi.advanceTimersByTime(1100);
    });
    expect(FakeEventSource.instances).toHaveLength(4);
    expect(FakeEventSource.instances[3]?.url).toBe('/api/v1/web/stream?session=sf-1&after_seq=11');

    // Act reopen after disconnect -> refreshes active grants, leaving inactive sessions stale.
    act(() => {
      FakeEventSource.instances[3]?.emitOpen();
    });
    expect(result.current.connectionState).toBe('live');
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['task'] }, { cancelRefetch: false });
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['tasks'] }, { cancelRefetch: false });
    expect(invalidateSpy).toHaveBeenCalledWith(
      { queryKey: ['outcomes'] },
      { cancelRefetch: false },
    );
    expect(invalidateSpy).toHaveBeenCalledWith({
      queryKey: ['sessionDetail'],
      refetchType: 'none',
    });
    expect(queryClient.getQueryState(sessionDetailQueryKey('sf-2'))?.isInvalidated).toBe(true);
    expect(
      refetchSpy.mock.calls.filter(([filters]) => filters?.queryKey?.[0] === 'sessionDetail'),
    ).toEqual([[{ queryKey: sessionDetailQueryKey('sf-1'), exact: true }]]);

    // Act receive session_missing for sf-1 -> marks missing and detaches ?session= from stream.
    act(() => {
      FakeEventSource.instances[3]?.emitEvent('session_missing', { session_id: 'sf-1' });
    });
    expect(result.current.isSessionMissing).toBe(true);
    expect(FakeEventSource.instances).toHaveLength(5);
    expect(FakeEventSource.instances[4]?.url).toBe('/api/v1/web/stream');
  });

  // Verifies fleet_changed invalidates task and tasks queries.
  it('invalidates task and navigation lists on fleet_changed and omits params before session detail loads', () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries');

    renderHook(() => useWebStream({ sessionId: 'sf-pending', sessionDetailReady: false }), {
      wrapper: ({ children }) => (
        <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
      ),
    });

    // Assert stream omits ?session= until GET /api/v1/sessions/{id} succeeds.
    expect(FakeEventSource.instances).toHaveLength(1);
    expect(FakeEventSource.instances[0]?.url).toBe('/api/v1/web/stream');

    // Act emit fleet_changed.
    act(() => {
      FakeEventSource.instances[0]?.emitOpen();
      FakeEventSource.instances[0]?.emitEvent('fleet_changed', { rev: 2 });
    });

    // Assert task and navigation lists invalidated.
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['task'] }, { cancelRefetch: false });
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['tasks'] }, { cancelRefetch: false });
    expect(invalidateSpy).toHaveBeenCalledWith(
      { queryKey: ['outcomes'] },
      { cancelRefetch: false },
    );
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

    renderHook(() => useWebStream({ sessionId: 'sf-err', sessionDetailReady: false }), {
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
        const stream = useWebStream({ sessionId: undefined, sessionDetailReady: false });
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
      FakeEventSource.instances[0]?.emitEvent('fleet_changed', { rev: 2 });
      FakeEventSource.instances[0]?.emitEvent('fleet_changed', { rev: 3 });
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

  // Verifies Finding #4 Path A: fleet_changed arriving while initial task fetch (data === undefined) is pending triggers one trailing refresh after settlement.
  it('triggers one trailing refresh when fleet_changed arrives during initial task fetch', async () => {
    vi.useRealTimers();
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });

    let resolveInitial!: (value: string[]) => void;
    let callCount = 0;

    const { result } = renderHook(
      () => {
        const stream = useWebStream({ sessionId: undefined, sessionDetailReady: false });
        const task = useQuery<string[]>({
          queryKey: ['task'],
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

    // Act SSE opens and delivers fleet_changed before initial GET resolves.
    act(() => {
      FakeEventSource.instances[0]?.emitOpen();
      FakeEventSource.instances[0]?.emitEvent('fleet_changed', { rev: 1 });
    });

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

  // Verifies Finding #4 Path B: intentional stream replacement on attachedSessionId change reconciles fleet on replacement onopen without refetching healthy sessionDetail.
  it('reconciles fleet lists when a replacement EventSource opens after switching attachedSessionId', () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    queryClient.setQueryData(
      sessionDetailQueryKey('sf-1'),
      createSessionDetailCache(makeDetailResponse('sf-1', 4, [makeEntry(0)])),
    );
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries');
    const refetchSpy = vi.spyOn(queryClient, 'refetchQueries');

    // Arrange mount initial stream without attached session and open it.
    const { rerender } = renderHook(
      ({ sessionId, ready }: { sessionId?: string; ready: boolean }) =>
        useWebStream({ sessionId, sessionDetailReady: ready }),
      {
        initialProps: { sessionId: undefined as string | undefined, ready: false },
        wrapper: ({ children }) => (
          <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
        ),
      },
    );
    act(() => {
      FakeEventSource.instances[0]?.emitOpen();
    });
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['tasks'] }, { cancelRefetch: false });
    invalidateSpy.mockClear();

    // Act attach sf-1, replacing the EventSource, and emit open on the replacement stream.
    rerender({ sessionId: 'sf-1', ready: true });
    expect(FakeEventSource.instances).toHaveLength(2);
    act(() => {
      FakeEventSource.instances[1]?.emitOpen();
    });

    // Assert replacement onopen triggered non-canceling fleet refresh without refetching healthy sessionDetail.
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['task'] }, { cancelRefetch: false });
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['tasks'] }, { cancelRefetch: false });
    expect(refetchSpy).not.toHaveBeenCalledWith(
      expect.objectContaining({ queryKey: sessionDetailQueryKey('sf-1') }),
    );
  });
});
