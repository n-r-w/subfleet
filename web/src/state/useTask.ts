import { isCancelledError, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { fetchTask } from '../api/client';
import { bootIdFromCut } from '../api/streamCut';
import type { TaskSnapshot } from '../api/types';
import {
  emptyHistoryPosition,
  estimateHistoryAppend,
  type HistoryLanding,
  mergeHistoryWindow,
  readHistoryWindow,
} from './historyPosition';
import { nextReadSequence } from './readSequence';
import { replaceTimeline, type TaskState, taskState } from './taskHistory';
import {
  attachTask,
  joinTaskPage,
  overlayTask,
  overlayTaskPosition,
  revalidateTaskWindow,
  unsettledTaskEdge,
} from './taskWindow';

// Item target for task history paging and reconciliation.
const PAGE_SIZE = 50;

// Adjacent reads extend the current cut; explicit navigation replaces it.
type TaskPageMode = 'older' | 'newer' | 'top' | 'latest' | 'seek' | 'around';

/** The current subscribed daemon and the boundary for accepting a subsequent REST read. */
export type TaskStreamProof = {
  /** Identity of the subscribed daemon. */
  bootId: string;
  /** Grant epoch of this subscription. */
  grantEpoch: number;
  /** Reads started at or before this sequence do not prove freshness. */
  afterRead: number;
};

/** Checks whether metadata was read under the current subscription's proof boundary. */
function provesTaskSnapshot(
  proof: TaskStreamProof | undefined,
  digest: string | undefined,
  seq: number,
  epoch: number,
) {
  return (
    !!proof &&
    epoch === proof.grantEpoch &&
    seq > proof.afterRead &&
    bootIdFromCut(digest) === proof.bootId
  );
}

/** Default epoch for readers without a grant lifecycle. */
const initialGrantEpoch = () => 0;

// Keep the root loaded for a selected session; callers can defer reads without changing its identity.
export function useTask(
  id?: string,
  historyActive = true,
  readEnabled = true,
  getGrantEpoch = initialGrantEpoch,
) {
  const client = useQueryClient();
  const key = ['task', id];
  const [reset] = useState(() => new Set<string>());
  const [loading, setLoading] = useState<string>();
  const [failure, setFailure] = useState<{ id: string; error: Error }>();
  const [resumeVersion, setResumeVersion] = useState(0);
  const [landing, setLanding] = useState<HistoryLanding>();
  const visibleEnd = useRef(0);
  const activePage = useRef<
    | {
        /** Explicit replacement mode used in the page request key, if any. */
        replacement: Exclude<TaskPageMode, 'older' | 'newer'> | undefined;
        /** Generation used to address and fence the request. */
        generation: number;
        /** A proof-bearing refresh displaced while this replacement was in flight. */
        discardedProof?: TaskStreamProof;
      }
    | undefined
  >(undefined);
  const [snapshotRead, setSnapshotRead] = useState<{
    /** Task whose metadata was read. */
    id: string;
    /** Whether the selected task is past its initial read. */
    mounted: boolean;
    /** Latest read result. */
    result?: 'ready' | Error;
  }>();
  const proofRef = useRef<TaskStreamProof | undefined>(undefined);
  const read = snapshotRead?.id === id ? snapshotRead : undefined;
  // Only a matching stream cut or a read started under that subscription can enable controls.
  const acceptStream = (proof?: TaskStreamProof, expectedCut?: TaskState) => {
    proofRef.current = proof;
    if (!id) return false;
    const cached = client.getQueryData<TaskState>(['task', id]);
    const ready =
      !!proof &&
      !!expectedCut?.metadataDigest &&
      !!cached &&
      cached.metadataDigest === expectedCut.metadataDigest &&
      cached.grantEpoch === proof.grantEpoch;
    setSnapshotRead((prev) => ({
      id,
      // Revocation must not promote a cached pre-sync snapshot over the current fleet card.
      mounted: (!!proof && !!cached) || (prev?.id === id && prev.mounted),
      result: ready
        ? 'ready'
        : prev?.id === id && prev.result instanceof Error
          ? prev.result
          : undefined,
    }));
    return ready;
  };
  useLayoutEffect(() => {
    proofRef.current = undefined;
    visibleEnd.current = 0;
    activePage.current = undefined;
    setLoading(undefined);
    // The old task's keyed stream also loses its retry action.
    setFailure(undefined);
    setSnapshotRead(undefined);
    setLanding(undefined);
    const unsubscribe = client.getQueryCache().subscribe((event) => {
      if (event.type !== 'updated') return;
      const [family, task] = event.query.queryKey;
      if (!id || family !== 'task' || task !== id) return;
      const { action } = event;
      if (action.type === 'success' && !action.manual) {
        const cached = client.getQueryData<TaskState>(['task', id]);
        const ready =
          cached &&
          provesTaskSnapshot(
            proofRef.current,
            cached.metadataDigest,
            cached.metadataSeq,
            cached.grantEpoch,
          );
        setSnapshotRead((prev) => ({
          id,
          mounted: true,
          result: ready || (prev?.id === id && prev.result === 'ready') ? 'ready' : undefined,
        }));
      }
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
  // Retry only the current proof whose authoritative read the replacement fenced out.
  const reconcileDiscardedProof = useCallback(
    (discarded: TaskStreamProof | undefined) => {
      const proof = proofRef.current;
      if (!proof || proof !== discarded) return;
      const queryKey = ['task', id];
      const cached = client.getQueryData<TaskState>(queryKey);
      if (
        cached &&
        !provesTaskSnapshot(proof, cached.metadataDigest, cached.metadataSeq, cached.grantEpoch)
      )
        void client.refetchQueries({ queryKey, exact: true });
    },
    [client, id],
  );
  useLayoutEffect(() => {
    if (historyActive) return;
    setLanding(undefined);
    const request = activePage.current;
    if (!request?.replacement) return;
    void client.cancelQueries({
      queryKey: ['taskPage', id, request.generation, request.replacement],
    });
    reconcileDiscardedProof(request.discardedProof);
    activePage.current = undefined;
    setLoading(undefined);
  }, [client, id, historyActive, reconcileDiscardedProof]);
  const onReconnect = useCallback(async () => {
    if (!id) return;
    const queryKey = ['task', id];
    const state = client.getQueryData<TaskState>(queryKey);
    if (state?.has_after)
      setSnapshotRead((prev) => (prev?.id === id ? { ...prev, result: undefined } : undefined));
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
  // Preserve a fresh metadata sample when no replacement is pending, but never merge its rows.
  const replaceFencedRead = (state: TaskState, page: TaskSnapshot, seq: number, epoch: number) => {
    const proof = proofRef.current;
    if (!proof || !provesTaskSnapshot(proof, page.metadata_digest, seq, epoch)) return state;
    const replacement = activePage.current;
    if (!replacement?.replacement) return overlayTask(state, page, seq, epoch);
    replacement.discardedProof = proof;
    return state;
  };
  const query = useQuery({
    queryKey: key,
    enabled: readEnabled && !!id,
    staleTime: Infinity,
    queryFn: async ({ signal }) => {
      if (!id) throw new Error('No task selected');
      const seq = nextReadSequence();
      const grantEpoch = getGrantEpoch();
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
        if (cached.windowGen !== started.windowGen)
          return replaceFencedRead(cached, page, seq, grantEpoch);
        const state = overlayTask(cached, page, seq, grantEpoch);
        if (
          !end ||
          cached.loadedBounds.firstCursor !== firstCursor ||
          cached.loadedBounds.lastCursor !== lastCursor ||
          cached.snapshotCursor > page.cursor ||
          cached.transportCursor > page.cursor
        )
          return cached.snapshotCursor > page.cursor
            ? state
            : overlayTaskPosition(state, page, seq);
        return revalidateTaskWindow(state, page, end, seq);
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
          history_indices: [...gap.history_indices, ...page.history_indices],
          count_before: gap.count_before,
          count_within: page.count_before + page.count_within - gap.count_before,
          has_before: gap.has_before && gap.timeline.length > 0,
        };
      }
      const cached = current();
      if (cached && started && cached.windowGen !== started.windowGen)
        return replaceFencedRead(cached, page, seq, grantEpoch);
      if (!cached || replacing) {
        if (replacing) reset.delete(id);
        return {
          ...taskState(page, cached, seq, grantEpoch),
          windowGen: (cached?.windowGen ?? 0) + 1,
        };
      }
      return refreshTail(cached, page, seq, grantEpoch);
    },
  });
  // Explicit jumps supersede other page reads; adjacent reads must still match their original edge.
  async function navigate(mode: TaskPageMode, index?: number, intent?: AbortSignal) {
    const started = current();
    if (!id || !started) return;
    const { firstCursor, lastCursor } = started.loadedBounds;
    const older = mode === 'older';
    const newer = mode === 'newer';
    const jumping = !older && !newer;
    const gen = started.windowGen + Number(jumping);
    if (
      (jumping && !historyActive) ||
      (!jumping && activePage.current) ||
      (older && (!firstCursor || !started.has_before)) ||
      (newer && (!lastCursor || !started.has_after))
    )
      return;
    const ticket: NonNullable<typeof activePage.current> = {
      replacement: jumping ? mode : undefined,
      generation: gen,
      discardedProof: activePage.current?.discardedProof,
    };
    activePage.current = ticket;
    setLoading(id);
    setFailure(undefined);
    if (jumping) setLanding(undefined);
    const seq = nextReadSequence();
    const grantEpoch = getGrantEpoch();
    client.setQueryData<TaskState>(key, {
      ...started,
      windowGen: gen,
      handoff: newer || mode === 'latest' || mode === 'seek' ? [] : undefined,
    });
    try {
      const page = await client.fetchQuery({
        queryKey: ['taskPage', id, gen, mode, index, firstCursor, lastCursor],
        queryFn: ({ signal }) =>
          fetchTask(
            id,
            mode === 'around' && index !== undefined
              ? { around_cursor: index, limit: PAGE_SIZE }
              : index !== undefined
                ? { seek: index, limit: PAGE_SIZE }
                : {
                    before: older ? firstCursor : undefined,
                    after: newer ? lastCursor : mode === 'top' ? 0 : undefined,
                    limit: PAGE_SIZE,
                  },
            intent ? AbortSignal.any([signal, intent]) : signal,
          ),
        gcTime: 0,
      });
      let cached = current();
      if (
        !cached ||
        intent?.aborted ||
        grantEpoch !== getGrantEpoch() ||
        activePage.current !== ticket ||
        cached.windowGen !== gen ||
        (older && cached.loadedBounds.firstCursor !== firstCursor) ||
        (newer && cached.loadedBounds.lastCursor !== lastCursor)
      )
        return;
      let installed: TaskState | undefined;
      if (mode === 'latest' || (!page.has_after && (newer || mode === 'seek'))) {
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
            grantEpoch !== getGrantEpoch() ||
            latest.loadedBounds.lastCursor !== lastCursor
          )
            return;
          cached = revalidateTaskWindow(
            overlayTask(latest, patch, refreshSeq, grantEpoch),
            patch,
            end,
            refreshSeq,
          );
        }
        const joined = newer ? joinTaskPage(cached, page, false, seq) : undefined;
        installed = client.setQueryData<TaskState>(
          key,
          attachTask(cached, page, seq, joined, grantEpoch),
        );
        if (cached.transportCursor < page.cursor) setResumeVersion((value) => value + 1);
      } else if (jumping) {
        installed = client.setQueryData<TaskState>(key, {
          ...overlayTask(cached, page, seq, grantEpoch),
          ...pickWindow(taskState(page, cached, seq)),
          // Retire reads started while the replacement was still pending.
          windowGen: gen + 1,
          handoff: undefined,
          dirty: false,
          revalidateEnd: undefined,
        });
      } else {
        client.setQueryData(key, {
          ...joinTaskPage(overlayTask(cached, page, seq, grantEpoch), page, older, seq),
          handoff: undefined,
        });
      }
      // Only a replacement that won metadata can prove a manual cache write.
      if (
        jumping &&
        installed?.metadataSeq === seq &&
        provesTaskSnapshot(proofRef.current, installed.metadataDigest, seq, installed.grantEpoch)
      )
        setSnapshotRead({ id, mounted: true, result: 'ready' });
      if (mode === 'seek' && index !== undefined)
        setLanding({ id, generation: gen + 1, target: { index, version: seq } });
      return true;
    } catch (error) {
      const applicable =
        activePage.current === ticket && current()?.windowGen === gen && !isCancelledError(error);
      if (applicable && mode !== 'around') setFailure({ id, error: error as Error });
      client.setQueryData<TaskState>(key, (cached) =>
        cached?.windowGen === gen ? { ...cached, handoff: undefined } : cached,
      );
      if (applicable && mode === 'around') throw error;
    } finally {
      if (activePage.current === ticket) {
        activePage.current = undefined;
        setLoading(undefined);
        reconcileDiscardedProof(ticket.discardedProof);
      }
    }
  }
  return {
    query,
    onReconnect,
    acceptStream,
    resumeVersion,
    confirmed: read?.result === 'ready',
    mounted: read?.mounted ?? false,
    readError: read?.result instanceof Error ? read.result : query.error,
    loadOlder: () => navigate('older'),
    loadNewer: () => navigate('newer'),
    jumpToTop: () => navigate('top'),
    jumpToLatest: () => navigate('latest'),
    seekHistory: async (index: number) => (await navigate('seek', index)) === true,
    loadAround: (cursor: number, signal?: AbortSignal) => navigate('around', cursor, signal),
    historyPosition: query.data?.historyWindow.position ?? emptyHistoryPosition,
    historyTarget:
      landing && landing.id === id && landing.generation === query.data?.windowGen
        ? landing.target
        : null,
    setVisibleEnd: (cursor: number) => {
      visibleEnd.current = cursor;
    },
    loading: !!id && loading === id,
    olderError: failure?.id === id ? failure?.error : undefined,
    reset,
  };
}

// A disjoint historical read changes only the loaded slice.
function pickWindow({
  timeline,
  history,
  historyWindow,
  loadedBounds,
  has_before,
  has_after,
}: TaskState) {
  return { timeline, history, historyWindow, loadedBounds, has_before, has_after };
}

// An attached read updates the overlapping tail, retaining older and racing facts.
function refreshTail(
  cached: TaskState,
  page: TaskSnapshot,
  seq: number,
  grantEpoch: number,
): TaskState {
  if (grantEpoch === cached.grantEpoch && page.cursor < cached.snapshotCursor) return cached;
  const first = page.timeline[0]?.cursor ?? 0;
  const prefix =
    page.has_before && first > 0
      ? cached.timeline.filter((row) => row.cursor < first)
      : cached.timeline.clear();
  const racing = cached.timeline.filter((row) => row.cursor > page.cursor);
  const state = overlayTask(cached, page, seq, grantEpoch);
  const observed = readHistoryWindow(page, page.timeline, seq);
  const positioned = prefix.size
    ? mergeHistoryWindow(cached.historyWindow, observed, prefix.concat(page.timeline), 'right')
    : observed;
  const historyWindow = racing.reduce(
    (window, row) => estimateHistoryAppend(window, row.cursor),
    positioned,
  );
  return replaceTimeline(
    { ...state, historyWindow, has_before: prefix.size ? cached.has_before : page.has_before },
    prefix.concat(page.timeline, racing),
  );
}
