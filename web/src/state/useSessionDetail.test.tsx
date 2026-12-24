import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { beforeEach, expect, it, vi } from 'vitest';
import { fetchSessionDetail } from '../api/client';
import type {
  SessionDetailResponse,
  TaskSnapshot,
  TranscriptEntry,
  WebSessionDetail,
} from '../api/types';
import { detail } from '../test/fixtures';
import { transcriptHistory } from '../test/transcript';
import { nextReadSequence } from './readSequence';
import { taskState } from './taskHistory';
import { useRefreshSessionDetail, useSessionDetail } from './useSessionDetail';

vi.mock('../api/client', async (load) => ({
  ...(await load<typeof import('../api/client')>()),
  fetchSessionDetail: vi.fn(),
}));

// A projected session row whose cursor is independent of page placement.
function fact(index: number, text = `answer ${index}`) {
  return {
    index,
    text,
    kind: 'answer',
    created_at: '2026-01-01T00:00:00Z',
    hidden: false,
    turn_number: 1,
    status: 'info',
  } as const;
}

// Build a server snapshot with a fixed session identity and an independent metadata watermark.
function page(
  transcript: number,
  rows: TranscriptEntry[],
  hasBefore = false,
): SessionDetailResponse {
  const session = {
    id: 's',
    root_orchestrator_id: detail.task.id,
    transcript_cursor: transcript,
    status: 'running',
    backend: 'backend',
    has_write_fault: false,
  } as WebSessionDetail;
  return {
    cursor: transcript,
    session,
    project_key: 'p',
    last_event_seq: transcript,
    has_before: hasBefore,
    has_after: false,
    subagent_roles: {},
    history: transcriptHistory(rows),
  };
}

// Run the detail query and its live refresh subscriber with real cache semantics.
function harness() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: PropsWithChildren) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  return renderHook<ReturnType<typeof useSessionDetail>, { task?: ReturnType<typeof taskState> }>(
    ({ task }: { task?: ReturnType<typeof taskState> }) => {
      const result = useSessionDetail('s');
      useRefreshSessionDetail(result, task, detail.task.id, 's');
      return result;
    },
    { wrapper, initialProps: { task: undefined } },
  );
}

// Simulate a later task metadata read in the same tab.
function summary(page: SessionDetailResponse) {
  return {
    ...taskState({
      ...detail,
      cursor: page.cursor,
      sessions: [page.session],
      timeline: [],
    } as TaskSnapshot),
    metadataSeq: nextReadSequence(),
  };
}

beforeEach(() => {
  vi.mocked(fetchSessionDetail).mockReset();
});

// Prefix freshness is local to the visible transcript range, not a whole history refetch.
it('revalidates an overlapping dirty prefix once when the reader enters it', async () => {
  // Arrange a retained prefix and a newer overlapping live tail.
  const initial = page(10, [fact(1), fact(4), fact(8)]);
  const tail = page(12, [fact(8), fact(12)], true);
  vi.mocked(fetchSessionDetail).mockImplementation(async (_id, params) => {
    if (params.before === 5) return page(12, [fact(1), fact(4, 'corrected')]);
    return params.limit === 50 ? tail : initial;
  });
  const { result, rerender } = harness();
  await waitFor(() => expect(result.current.sessionDetail).toBeDefined());
  act(() => result.current.setViewport(8, 8, false));

  // Act on fresh task metadata while the viewport is out of the dirty prefix.
  rerender({ task: summary(tail) });
  await waitFor(() => expect(result.current.sessionDetail?.dirtyBeforeCursor).toBe(8));
  expect(fetchSessionDetail).toHaveBeenCalledTimes(2);
  act(() => result.current.setViewport(1, 4, false));
  await waitFor(() =>
    expect(result.current.sessionDetail?.history[1]?.entry?.text).toBe('corrected'),
  );
  act(() => result.current.setViewport(1, 4, false));

  // Assert one bounded read, no jump and unchanged fresh tail membership.
  expect(fetchSessionDetail).toHaveBeenLastCalledWith(
    's',
    { limit: 50, before: 5 },
    expect.any(AbortSignal),
  );
  expect(fetchSessionDetail).toHaveBeenCalledTimes(3);
  expect(result.current.sessionDetail?.history.map((row) => row.cursor)).toEqual([1, 4, 8, 12]);
});

// A collapsed row can span several pages, but only its upper dirty page is revalidated.
it.each(['overlapping tail', 'forward reattachment'])(
  'bounds collapsed dirty coverage on %s',
  async (mode) => {
    // Arrange a three-page collapsed run and a newer session snapshot.
    const forward = mode === 'forward reattachment';
    const rows = (first: number, last: number) =>
      Array.from({ length: last - first + 1 }, (_, i) => fact(first + i));
    const tail = page(151, rows(102, 151), true);
    vi.mocked(fetchSessionDetail).mockImplementation(async (_id, params) => {
      if (params.before === 102) return page(151, rows(52, 101), true);
      if (params.before === 52)
        return forward
          ? page(101, rows(2, 51), true)
          : page(151, [fact(2, 'corrected after exposure'), ...rows(3, 51)], true);
      if (params.before === 101) return page(150, rows(51, 100), true);
      if (params.before === 51) return page(150, rows(1, 50));
      if (params.after === 101) return tail;
      if (forward && params.before === 2) return page(101, rows(1, 1));
      if (!params.limit)
        return forward
          ? { ...page(101, rows(52, 101), true), has_after: true }
          : page(150, rows(101, 150), true);
      return tail;
    });
    const { result, rerender } = harness();
    await waitFor(() => expect(result.current.sessionDetail).toBeDefined());
    await act(async () => {
      await result.current.loadOlder();
    });
    await act(async () => {
      await result.current.loadOlder();
    });

    // Act by refreshing one collapsed span across the dirty boundary.
    act(() => result.current.setViewport(1, 101, !forward));
    rerender({ task: summary(tail) });
    await waitFor(() => expect(result.current.sessionDetail?.dirtyBeforeCursor).toBe(102));
    if (forward) {
      await act(async () => {
        await result.current.loadNewer();
      });
    } else {
      await waitFor(() => expect(result.current.sessionDetailQuery.isFetching).toBe(false));
    }
    const dirtyReads = () =>
      vi.mocked(fetchSessionDetail).mock.calls.filter(([, params]) => params.before === 102);
    await waitFor(() => expect(dirtyReads()).toHaveLength(1));

    // Assert a repeated report cannot re-request the same page or block reattachment.
    act(() => result.current.setViewport(1, 151, !forward));
    expect(dirtyReads()).toHaveLength(1);
    if (forward) {
      expect(result.current.sessionDetail).toMatchObject({
        has_after: false,
        reconciledCursor: 151,
        dirtyBeforeCursor: undefined,
      });
    } else {
      // Act by exposing earlier members; only then should an earlier page be read.
      act(() => result.current.setViewport(2, 51, false));
      await waitFor(() =>
        expect(result.current.sessionDetail?.history[1]?.entry?.text).toBe(
          'corrected after exposure',
        ),
      );
      // Assert exposure refreshed a distinct page.
      expect(fetchSessionDetail).toHaveBeenLastCalledWith(
        's',
        { limit: 50, before: 52 },
        expect.any(AbortSignal),
      );
    }
  },
);

// Rerendering a settled detached viewport does not authorize a read on every live cursor.
it('keeps stationary detached spans quiet until navigation, pending work or recovery', async () => {
  // Arrange a detached window with two settled rows and one visible-on-demand pending call.
  const pending = { ...fact(3), kind: 'tool' as const, tool_state: 'pending' as const };
  const detached = { ...page(10, [fact(1), fact(2), pending]), has_after: true };
  vi.mocked(fetchSessionDetail).mockImplementation(async (_id, params) =>
    params.before
      ? {
          ...page(
            13,
            [fact(1), fact(2), pending].filter((row) => row.index < (params.before ?? 0)),
          ),
          has_after: true,
        }
      : detached,
  );
  const { result, rerender } = harness();
  await waitFor(() => expect(result.current.sessionDetail).toBeDefined());
  act(() => result.current.setViewport(1, 1, false));
  vi.mocked(fetchSessionDetail).mockClear();

  // Act and assert: live advances re-report the same range without reading it.
  for (const cursor of [11, 12]) {
    rerender({ task: summary(page(cursor, [])) });
    await waitFor(() =>
      expect(result.current.sessionDetail?.session.transcript_cursor).toBe(cursor),
    );
    await act(async () => result.current.setViewport(1, 1, false));
    expect(fetchSessionDetail).not.toHaveBeenCalled();
  }

  // Arrange a recovery read still in flight for row 1.
  const recovery = holdPage();
  vi.mocked(fetchSessionDetail).mockImplementationOnce(() => recovery.pending);
  act(() => {
    void result.current.sessionDetailQuery.refetch();
  });

  // Act by entering a different dirty row before the recovery read finishes.
  act(() => result.current.setViewport(2, 2, false));
  expect(fetchSessionDetail).toHaveBeenCalledTimes(1);
  await act(async () => recovery.release(page(13, [fact(1)])));

  // Assert the newly visible range gets one bounded read after recovery.
  await waitFor(() => expect(fetchSessionDetail).toHaveBeenCalledTimes(2));
  expect(fetchSessionDetail).toHaveBeenLastCalledWith(
    's',
    { limit: 50, before: 3 },
    expect.any(AbortSignal),
  );
  await waitFor(() => expect(result.current.sessionDetailQuery.isFetching).toBe(false));

  // Act and assert: pending work refreshes even if the visible range stays unchanged.
  act(() => result.current.setViewport(3, 3, false));
  await waitFor(() => expect(result.current.sessionDetailQuery.isFetching).toBe(false));
  vi.mocked(fetchSessionDetail).mockClear();
  rerender({ task: summary(page(14, [])) });
  await waitFor(() =>
    expect(fetchSessionDetail).toHaveBeenCalledExactlyOnceWith(
      's',
      { limit: 50, before: 4 },
      expect.any(AbortSignal),
    ),
  );
  await waitFor(() => expect(result.current.sessionDetailQuery.isFetching).toBe(false));

  // Act and assert: a direct refetch still revalidates the detached viewport.
  vi.mocked(fetchSessionDetail).mockClear();
  await act(async () => {
    await result.current.sessionDetailQuery.refetch();
  });
  expect(fetchSessionDetail).toHaveBeenCalledExactlyOnceWith(
    's',
    { limit: 50, before: 4 },
    expect.any(AbortSignal),
  );
});

// Allow navigation and viewport changes while a live response is still in flight.
function holdPage() {
  let release!: (response: SessionDetailResponse) => void;
  const pending = new Promise<SessionDetailResponse>((resolve) => {
    release = resolve;
  });
  return { pending, release };
}

// A live tail overlaps the updated window even when a prepend has moved its left edge.
it('preserves a concurrent prepend and applies the live response once', async () => {
  // Arrange an attached tail, its older page, and a held overlapping live response.
  const initial = page(10, [fact(4), fact(8)], true);
  const tail = page(12, [fact(8), fact(12)], true);
  const live = holdPage();
  vi.mocked(fetchSessionDetail).mockImplementation(async (_id, params) => {
    if (params.before === 4) return page(12, [fact(1)]);
    return params.limit === 50 ? live.pending : initial;
  });
  const { result, rerender } = harness();
  await waitFor(() => expect(result.current.sessionDetail).toBeDefined());

  // Act by completing the prepend after the live request starts, then releasing the tail.
  rerender({ task: summary(tail) });
  await waitFor(() => expect(fetchSessionDetail).toHaveBeenCalledTimes(2));
  await act(async () => {
    await result.current.loadOlder();
    live.release(tail);
  });

  // Assert the full contiguous window and the new cut without a further cursor advance.
  await waitFor(() => expect(result.current.sessionDetailQuery.isFetching).toBe(false));
  expect(result.current.sessionDetail?.history.map((row) => row.cursor)).toEqual([1, 4, 8, 12]);
  expect(result.current.sessionDetail).toMatchObject({ reconciledCursor: 12, has_after: false });
  expect(fetchSessionDetail).toHaveBeenCalledTimes(3);
});

// A burst cannot force a reader off a disjoint historical page.
it('detaches when a fresh tail is disjoint and the reader has paused follow', async () => {
  // Arrange a short historical view and advance the live transcript by more than a page.
  const initial = page(10, [fact(1), fact(4), fact(8)]);
  const tail = page(101, [fact(51), fact(101)], true);
  const live = holdPage();
  vi.mocked(fetchSessionDetail).mockImplementation(async (_id, params) =>
    params.limit === 50 ? live.pending : initial,
  );
  const { result, rerender } = harness();
  await waitFor(() => expect(result.current.sessionDetail).toBeDefined());
  act(() => result.current.setViewport(4, 8, true));

  // Act by pausing follow while a disjoint live tail response is still in flight.
  rerender({ task: summary(tail) });
  await waitFor(() => expect(fetchSessionDetail).toHaveBeenCalledTimes(2));
  act(() => result.current.setViewport(1, 4, false));
  await act(async () => live.release(tail));
  await waitFor(() => expect(result.current.sessionDetail?.has_after).toBe(true));

  // Assert the metadata advances but the old body and dirty edge remain addressable.
  expect(result.current.sessionDetail?.history).toEqual(initial.history);
  expect(result.current.sessionDetail).toMatchObject({
    dirtyBeforeCursor: 9,
    reconciledCursor: 10,
    session: { transcript_cursor: 101 },
  });
  expect(fetchSessionDetail).toHaveBeenCalledTimes(2);
});
