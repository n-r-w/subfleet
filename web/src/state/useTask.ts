import { isCancelledError, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { fetchTask } from '../api/client';
import type { TaskSnapshot } from '../api/types';
import { nextReadSequence } from './readSequence';
import { replaceTimeline, type TaskState, taskState } from './taskHistory';
import {
  attachTask,
  joinTaskPage,
  overlayTask,
  revalidateTaskWindow,
  unsettledTaskEdge,
} from './taskWindow';

// Item target for task history paging and reconciliation.
const PAGE_SIZE = 50;

// Select the freshness and scope of a refresh independently of the visible window.
export function useTask(id?: string) {
  const client = useQueryClient();
  const key = ['task', id];
  const [reset] = useState(() => new Set<string>());
  const [loading, setLoading] = useState<string>();
  const [failure, setFailure] = useState<{ id: string; error: Error }>();
  const [resumeVersion, setResumeVersion] = useState(0);
  const visibleEnd = useRef(0);
  const activePage = useRef<object | undefined>(undefined);
  const [snapshotRead, setSnapshotRead] = useState<{
    /** Task whose metadata was read. */
    id: string;
    /** Whether the selected task is past its initial read. */
    mounted: boolean;
    /** Latest read result. */
    result?: 'ready' | Error;
  }>();
  const read = snapshotRead?.id === id ? snapshotRead : undefined;
  useLayoutEffect(() => {
    visibleEnd.current = 0;
    activePage.current = undefined;
    setLoading(undefined);
    setSnapshotRead(undefined);
    const unsubscribe = client.getQueryCache().subscribe((event) => {
      if (event.type !== 'updated') return;
      const [family, task] = event.query.queryKey;
      if (!id || family !== 'task' || task !== id) return;
      const { action } = event;
      if (action.type === 'success' && !action.manual)
        setSnapshotRead({ id, mounted: true, result: 'ready' });
      if (action.type === 'error')
        setSnapshotRead((prev) => ({
          id,
          mounted: prev?.id === id && prev.mounted,
          result: action.error,
        }));
    });
    return () => {
      unsubscribe();
      void client.cancelQueries({ queryKey: ['taskPage', id] });
    };
  }, [client, id]);
  const onReconnect = useCallback(async () => {
    if (!id) return;
    setSnapshotRead((prev) => (prev?.id === id ? { ...prev, result: undefined } : undefined));
    const queryKey = ['task', id];
    const state = client.getQueryData<TaskState>(queryKey);
    await client.cancelQueries({ queryKey, exact: true }, { revert: true });
    client.setQueryData<TaskState>(queryKey, (cached) => {
      // Query cancellation can restore pre-request data; preserve live corrections already received.
      const current = state && (!cached || state.windowGen >= cached.windowGen) ? state : cached;
      return current && { ...current, dirty: current.has_after || current.dirty };
    });
    if (!state?.has_after) return;
    await client.refetchQueries({ queryKey, exact: true });
    client.setQueryData<TaskState>(queryKey, (cached) => {
      if (!cached?.has_after) return cached;
      const cursor = Math.max(cached.transportCursor, cached.snapshotCursor);
      return { ...cached, transportCursor: cursor };
    });
  }, [client, id]);

  const current = () => client.getQueryData<TaskState>(key);
  const query = useQuery({
    queryKey: key,
    enabled: !!id,
    queryFn: async ({ signal }) => {
      if (!id) throw new Error('No task selected');
      const seq = nextReadSequence();
      const started = current();
      const replacing = reset.has(id);
      if (started?.has_after && !replacing) {
        const { firstCursor, lastCursor } = started.loadedBounds;
        const mutable = started.revalidateEnd ?? unsettledTaskEdge(started);
        const end =
          mutable ??
          (started.dirty
            ? Math.min(lastCursor, Math.max(firstCursor, visibleEnd.current || lastCursor))
            : undefined);
        const page = await fetchTask(
          id,
          end ? { before: end + 1, limit: PAGE_SIZE } : { limit: 1 },
          signal,
        );
        const cached = current() ?? started;
        if (cached.windowGen !== started.windowGen) return cached;
        const state = overlayTask(cached, page, seq);
        if (
          !end ||
          cached.loadedBounds.firstCursor !== firstCursor ||
          cached.loadedBounds.lastCursor !== lastCursor ||
          cached.snapshotCursor > page.cursor ||
          cached.transportCursor > page.cursor
        )
          return state;
        return revalidateTaskWindow(state, page, end);
      }
      let page = await fetchTask(id, {}, signal);
      // An attached window can miss a span during an outage. Fill only its gap;
      // a detached refresh never joins the historical window to a new tail.
      const through = started && !replacing ? started.transportCursor : 0;
      while (
        through &&
        page.has_before &&
        (page.timeline[0]?.cursor ?? 0) > through &&
        current()?.windowGen === started?.windowGen
      ) {
        const before = page.timeline[0]?.cursor;
        if (before === undefined) break;
        const gap = await fetchTask(id, { before, limit: PAGE_SIZE }, signal);
        if (current()?.windowGen !== started?.windowGen) break;
        page = {
          ...page,
          timeline: [...gap.timeline, ...page.timeline],
          has_before: gap.has_before && gap.timeline.length > 0,
        };
      }
      const cached = current();
      if (cached && started && cached.windowGen !== started.windowGen) return cached;
      if (!cached || replacing) {
        if (replacing) reset.delete(id);
        return {
          ...taskState(page, cached),
          windowGen: (cached?.windowGen ?? 0) + 1,
          metadataSeq: seq,
        };
      }
      return refreshTail(cached, page, seq);
    },
  });
  async function navigate(mode: 'older' | 'newer' | 'top' | 'latest') {
    const started = current();
    if (!id || !started) return;
    const { firstCursor, lastCursor } = started.loadedBounds;
    const older = mode === 'older';
    const newer = mode === 'newer';
    const jumping = !older && !newer;
    const gen = started.windowGen + Number(jumping);
    if (
      (!jumping && activePage.current) ||
      (older && (!firstCursor || !started.has_before)) ||
      (newer && (!lastCursor || !started.has_after))
    )
      return;
    const ticket = {};
    activePage.current = ticket;
    setLoading(id);
    setFailure(undefined);
    const seq = nextReadSequence();
    client.setQueryData<TaskState>(key, {
      ...started,
      windowGen: gen,
      handoff: newer || mode === 'latest' ? [] : undefined,
    });
    try {
      const page = await client.fetchQuery({
        queryKey: ['taskPage', id, gen, mode, firstCursor, lastCursor],
        queryFn: ({ signal }) =>
          fetchTask(
            id,
            {
              before: older ? firstCursor : undefined,
              after: newer ? lastCursor : mode === 'top' ? 0 : undefined,
              limit: PAGE_SIZE,
            },
            signal,
          ),
        gcTime: 0,
      });
      let cached = current();
      if (
        !cached ||
        activePage.current !== ticket ||
        cached.windowGen !== gen ||
        (older && cached.loadedBounds.firstCursor !== firstCursor) ||
        (newer && cached.loadedBounds.lastCursor !== lastCursor)
      )
        return;
      if (mode === 'latest' || (newer && !page.has_after)) {
        const mutable = cached.revalidateEnd ?? unsettledTaskEdge(cached);
        if (newer && (cached.dirty || mutable !== undefined)) {
          const end = mutable ?? Math.min(lastCursor, visibleEnd.current || lastCursor);
          const refreshSeq = nextReadSequence();
          const patch = await client.fetchQuery({
            queryKey: ['taskPage', id, gen, 'reconcile', end],
            queryFn: ({ signal }) => fetchTask(id, { before: end + 1, limit: PAGE_SIZE }, signal),
            gcTime: 0,
          });
          const latest = current();
          if (
            !latest ||
            activePage.current !== ticket ||
            latest.windowGen !== gen ||
            latest.loadedBounds.lastCursor !== lastCursor
          )
            return;
          cached = revalidateTaskWindow(overlayTask(latest, patch, refreshSeq), patch, end);
        }
        const tail =
          mode === 'latest'
            ? page
            : {
                ...page,
                timeline: joinTaskPage(cached, page, false).timeline.toArray(),
                has_before: cached.has_before,
              };
        client.setQueryData(key, attachTask(cached, tail, seq));
        if (cached.transportCursor < page.cursor) setResumeVersion((value) => value + 1);
      } else if (mode === 'top') {
        client.setQueryData(key, {
          ...overlayTask(cached, page, seq),
          ...pickWindow(taskState(page, cached)),
          // Retire attached reads started while the head request was still pending.
          windowGen: gen + 1,
          handoff: undefined,
          dirty: false,
          revalidateEnd: undefined,
        });
      } else {
        client.setQueryData(key, {
          ...joinTaskPage(overlayTask(cached, page, seq), page, older),
          handoff: undefined,
        });
      }
      return true;
    } catch (error) {
      if (activePage.current === ticket && !isCancelledError(error))
        setFailure({ id, error: error as Error });
      client.setQueryData<TaskState>(key, (cached) =>
        cached?.windowGen === gen ? { ...cached, handoff: undefined } : cached,
      );
    } finally {
      if (activePage.current === ticket) {
        activePage.current = undefined;
        setLoading(undefined);
      }
    }
  }
  return {
    query,
    onReconnect,
    resumeVersion,
    confirmed: read?.result === 'ready',
    mounted: read?.mounted ?? false,
    readError: read?.result instanceof Error ? read.result : query.error,
    loadOlder: () => navigate('older'),
    loadNewer: () => navigate('newer'),
    jumpToTop: () => navigate('top'),
    jumpToLatest: () => navigate('latest'),
    setVisibleEnd: (cursor: number) => {
      visibleEnd.current = cursor;
    },
    loading: !!id && loading === id,
    olderError: failure?.id === id ? failure?.error : undefined,
    reset,
  };
}

// A disjoint head read changes only the loaded slice.
function pickWindow({ timeline, history, loadedBounds, has_before, has_after }: TaskState) {
  return { timeline, history, loadedBounds, has_before, has_after };
}

// An attached read updates the overlapping tail, retaining older and racing facts.
function refreshTail(cached: TaskState, page: TaskSnapshot, seq: number): TaskState {
  if (page.cursor < cached.snapshotCursor) return cached;
  const first = page.timeline[0]?.cursor ?? 0;
  const prefix =
    page.has_before && first > 0
      ? cached.timeline.filter((row) => row.cursor < first)
      : cached.timeline.clear();
  const racing = cached.timeline.filter((row) => row.cursor > page.cursor);
  const state = overlayTask(cached, page, seq);
  return replaceTimeline(
    { ...state, has_before: prefix.size ? cached.has_before : page.has_before },
    prefix.concat(page.timeline, racing),
  );
}
