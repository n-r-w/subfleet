import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { ApiError, fetchSessionDetail } from '../api/client';
import {
  emptyHistoryPosition,
  type HistoryLanding,
  mergeHistoryWindow,
  readHistoryWindow,
} from './historyPosition';
import { nextReadSequence } from './readSequence';
import {
  applySessionDetail,
  createSessionDetailCache,
  overlaySession,
  reconcileSessionTail,
  revalidateSessionRange,
  type SessionDetailCache,
} from './sessionCache';
import { retireSessionDetails } from './sourceFiles';
import type { TaskState } from './taskHistory';
import { sessionDetailQueryKey } from './useWebStream';

// Item target shared by detail navigation and dirty-prefix reads.
const PAGE_SIZE = 50;

// The current visible cursor span and attachment intent, independent of overscan.
interface SessionViewport {
  /** First rendered member in the viewport. */
  first: number;
  /** Last rendered member in the viewport. */
  last: number;
  /** Whether live output should stay in view. */
  following: boolean;
}

// Tail recovery and viewport reads share one selected-session query.
type SessionReadIntent = 'live' | 'dirty' | 'recovery';

// Read a bounded tail or revalidate a detached/dirty viewport without replacing its window.
export function useSessionDetail(sessionId?: string, savedFollowing?: boolean) {
  const queryClient = useQueryClient();
  const [paging, setPaging] = useState(false);
  const working = useRef<object | undefined>(undefined);
  const [pagingError, setPagingError] = useState<Error>();
  const [landing, setLanding] = useState<HistoryLanding>();
  const viewport = useRef<SessionViewport | undefined>(undefined);
  const checkedViewport = useRef<SessionViewport | undefined>(undefined);
  const intent = useRef<SessionReadIntent>(undefined);
  const following = useRef<{ id: string; sample: () => boolean }>(undefined);
  const registerFollowing = useCallback((id: string, sample: () => boolean) => {
    const registration = { id, sample };
    following.current = registration;
    return () => {
      if (following.current === registration) following.current = undefined;
    };
  }, []);
  const queryKey = sessionDetailQueryKey(sessionId ?? '');
  const current = () => queryClient.getQueryData<SessionDetailCache>(queryKey);
  useLayoutEffect(() => {
    working.current = undefined;
    viewport.current = undefined;
    checkedViewport.current = undefined;
    intent.current = undefined;
    setPaging(false);
    setPagingError(undefined);
    setLanding(undefined);
    return () => {
      void queryClient.cancelQueries({ queryKey: ['sessionPage', sessionId] });
    };
  }, [queryClient, sessionId]);
  const sessionDetailQuery = useQuery({
    queryKey,
    enabled: Boolean(sessionId),
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: (count, error) =>
      !(error instanceof ApiError && [400, 404].includes(error.status)) && count < 1,
    queryFn: async ({ signal }) => {
      if (!sessionId) throw new Error('session id is required');
      const seq = nextReadSequence();
      const started = current();
      const reason = intent.current;
      intent.current = undefined;
      const span = viewport.current;
      const left = started?.history[0]?.cursor;
      const right = started?.history.at(-1)?.cursor;
      const end = right === undefined ? undefined : Math.min(right, span?.last ?? right);
      const inPlace = started && reason !== 'recovery' && (started.has_after || reason === 'dirty');
      const requestedEnd =
        reason === 'dirty' && started && span ? unvalidatedDirtyEnd(started, span) : end;
      if (inPlace && requestedEnd === undefined) return started;
      const page = await fetchSessionDetail(
        sessionId,
        started ? { limit: PAGE_SIZE, before: inPlace ? (requestedEnd ?? 0) + 1 : undefined } : {},
        signal,
      );
      const cached = current();
      if (!cached) return createSessionDetailCache(page, seq);
      if (
        started &&
        (cached.windowGen !== started.windowGen ||
          cached.has_after !== started.has_after ||
          // A live tail can reconcile against an extended prefix; a range read pins both edges.
          (inPlace && cached.history[0]?.cursor !== left) ||
          cached.history.at(-1)?.cursor !== right)
      )
        return cached;
      if (inPlace && requestedEnd !== undefined)
        return revalidateSessionRange(cached, page, requestedEnd, seq);
      // A reopened transcript may not have measured any rows before the refresh finishes.
      return reconcileSessionTail(
        cached,
        page,
        seq,
        (following.current?.id === sessionId ? following.current?.sample() : undefined) ??
          viewport.current?.following ??
          savedFollowing ??
          true,
      );
    },
  });
  const { refetch, isFetching, data: sessionDetail } = sessionDetailQuery;
  const revisions = sessionDetail?.toolRevisions;
  useEffect(() => {
    if (sessionId && revisions) retireSessionDetails(queryClient, sessionId, revisions);
  }, [queryClient, revisions, sessionId]);
  const request = useCallback(
    (reason: SessionReadIntent, supersede = false) => {
      // A deduplicated refetch will not run queryFn to consume a new intent.
      if (
        supersede ||
        !queryClient.isFetching({ queryKey: sessionDetailQueryKey(sessionId ?? ''), exact: true })
      ) {
        intent.current = reason;
      }
      return refetch({ cancelRefetch: supersede });
    },
    [queryClient, refetch, sessionId],
  );
  const checkViewport = useCallback(
    (onlyMoved = false) => {
      const span = viewport.current;
      if (!sessionId || !span) return;
      const key = sessionDetailQueryKey(sessionId);
      const cache = queryClient.getQueryData<SessionDetailCache>(key);
      if (!cache) return;
      const previous = checkedViewport.current;
      const moved = previous?.first !== span.first || previous.last !== span.last;
      const eligible = (!onlyMoved || moved) && shouldRevalidate(cache, span, moved);
      if (eligible && (working.current || queryClient.isFetching({ queryKey: key, exact: true })))
        return;
      checkedViewport.current = span;
      if (eligible) void request('dirty');
    },
    [queryClient, request, sessionId],
  );
  const setViewport = useCallback(
    (first: number, last: number, following: boolean) => {
      viewport.current = { first, last, following };
      checkViewport();
    },
    [checkViewport],
  );
  // A range entered during a read is eligible once that read completes, without another scroll.
  useEffect(() => {
    if (sessionDetail && !isFetching && !paging) checkViewport(true);
  }, [checkViewport, isFetching, paging, sessionDetail]);

  // Explicit jumps supersede other page reads; adjacent reads must still match their original edge.
  async function navigate(
    mode: 'older' | 'newer' | 'top' | 'latest' | 'seek' | 'around',
    index?: number,
    intent?: AbortSignal,
  ) {
    const base = current();
    if (!sessionId || !base) return;
    const first = base.history[0]?.cursor;
    const last = base.history.at(-1)?.cursor;
    const older = mode === 'older';
    const newer = mode === 'newer';
    const jumping = !older && !newer;
    if (
      (!jumping && working.current) ||
      (older && (!base.has_before || first === undefined)) ||
      (newer && (!base.has_after || last === undefined))
    )
      return;
    const gen = base.windowGen + Number(jumping);
    const ticket = {};
    working.current = ticket;
    setPaging(true);
    setPagingError(undefined);
    if (jumping) setLanding(undefined);
    const seq = nextReadSequence();
    queryClient.setQueryData(queryKey, { ...base, windowGen: gen });
    try {
      const page = await queryClient.fetchQuery({
        queryKey: ['sessionPage', sessionId, gen, mode, index, first, last],
        queryFn: ({ signal }) =>
          fetchSessionDetail(
            sessionId,
            mode === 'around' && index !== undefined
              ? { around_cursor: index, limit: PAGE_SIZE }
              : index !== undefined
                ? { seek: index, limit: PAGE_SIZE }
                : {
                    before: older ? first : undefined,
                    after: newer ? last : mode === 'top' ? 0 : undefined,
                    limit: PAGE_SIZE,
                  },
            intent ? AbortSignal.any([signal, intent]) : signal,
          ),
        gcTime: 0,
      });
      const cached = current();
      if (
        !cached ||
        intent?.aborted ||
        working.current !== ticket ||
        cached.windowGen !== gen ||
        (older && cached.history[0]?.cursor !== first) ||
        (newer && cached.history.at(-1)?.cursor !== last)
      )
        return;
      const metadata = applySessionDetail(cached, page, seq);
      const observed = readHistoryWindow(page, page.history, seq);
      if (jumping) {
        // A refresh begun while the jump was pending must not reattach the new window.
        if (index !== undefined && viewport.current)
          viewport.current = { ...viewport.current, following: false };
        queryClient.setQueryData<SessionDetailCache>(queryKey, {
          ...metadata,
          windowGen: gen + 1,
          history: page.history,
          historyWindow: observed,
          has_before: page.has_before,
          has_after: page.has_after,
          reconciledCursor: page.session.transcript_cursor,
          dirtyBeforeCursor: undefined,
          validatedRanges: [],
          active_turn: page.active_turn,
        });
      } else {
        const history = older
          ? [...page.history, ...cached.history]
          : [...cached.history, ...page.history];
        const state = {
          ...metadata,
          history,
          historyWindow: mergeHistoryWindow(
            cached.historyWindow,
            observed,
            history,
            older ? 'left' : 'right',
          ),
          has_before: older ? page.has_before : cached.has_before,
          has_after: newer ? page.has_after : cached.has_after,
        };
        const span = viewport.current;
        if (newer && !page.has_after && cached.dirtyBeforeCursor !== undefined) {
          queryClient.setQueryData(queryKey, state);
          if (span && shouldRevalidate(state, span)) {
            const refreshed = await request('dirty', true);
            // Failed or superseded reads leave the marker available to Retry.
            if (
              working.current !== ticket ||
              !refreshed.data ||
              refreshed.isError ||
              unvalidatedDirtyEnd(refreshed.data, span) !== undefined
            )
              return;
          }
          queryClient.setQueryData<SessionDetailCache>(queryKey, (value) =>
            value?.windowGen === gen
              ? {
                  ...value,
                  dirtyBeforeCursor: undefined,
                  validatedRanges: [],
                  reconciledCursor: page.session.transcript_cursor,
                }
              : value,
          );
        } else queryClient.setQueryData(queryKey, state);
      }
      if (mode === 'seek' && index !== undefined)
        setLanding({ id: sessionId, generation: gen + 1, target: { index, version: seq } });
      return true;
    } catch (error) {
      if (working.current === ticket && current()?.windowGen === gen) {
        if (mode === 'around') throw error;
        setPagingError(error as Error);
      }
    } finally {
      if (working.current === ticket) {
        working.current = undefined;
        setPaging(false);
      }
    }
  }
  return {
    sessionDetail,
    sessionDetailQuery,
    request,
    viewport,
    setViewport,
    registerFollowing,
    pagingError,
    paging,
    detailNotFound:
      sessionDetailQuery.error instanceof ApiError && sessionDetailQuery.error.status === 404,
    loadOlder: () => navigate('older'),
    loadNewer: () => navigate('newer'),
    loadAround: (cursor: number, signal?: AbortSignal) => navigate('around', cursor, signal),
    jumpToTop: () => navigate('top'),
    jumpToLatest: () => navigate('latest'),
    seekHistory: async (index: number) => (await navigate('seek', index)) === true,
    historyPosition: sessionDetail?.historyWindow.position ?? emptyHistoryPosition,
    historyTarget:
      landing && landing.id === sessionId && landing.generation === sessionDetail?.windowGen
        ? landing.target
        : null,
  };
}

// Return the upper edge only if a bounded viewport slice still needs validation.
function unvalidatedDirtyEnd(cache: SessionDetailCache, span: SessionViewport) {
  const { dirtyBeforeCursor, history, validatedRanges } = cache;
  const loadedEnd = history.at(-1)?.cursor;
  if (dirtyBeforeCursor === undefined || loadedEnd === undefined) return;
  const end = Math.min(span.last, loadedEnd, dirtyBeforeCursor - 1);
  if (span.first > end) return;

  // A collapsed header can report many pages of members. Count only the upper
  // page, letting sparse cursors and hidden markers retain their wire coordinates.
  let start: number | undefined;
  let remaining = PAGE_SIZE;
  for (let i = history.length - 1; i >= 0; i--) {
    const row = history[i];
    if (!row || row.cursor > end) continue;
    if (row.cursor < span.first) break;
    if (row.entry?.hidden) continue;
    start = row.cursor;
    if (--remaining === 0) break;
  }
  if (start === undefined) return;
  const first = start;
  if (!validatedRanges.some((range) => range.first <= first && range.last >= end)) return end;
}

// A dirty attached prefix always needs coverage. Detached reads require movement or visible work.
function shouldRevalidate(cache: SessionDetailCache, span: SessionViewport, rangeChanged = false) {
  return (
    unvalidatedDirtyEnd(cache, span) !== undefined &&
    (!cache.has_after ||
      rangeChanged ||
      cache.history.some(
        (row) =>
          row.cursor >= span.first &&
          row.cursor <= span.last &&
          ((row.action && row.action.returned === undefined) ||
            (row.entry &&
              !row.entry.completed_at &&
              (row.entry.tool_state === 'pending' ||
                row.entry.subagent?.state === 'pending' ||
                row.entry.workflow_call?.state === 'pending'))),
      ))
  );
}

// Apply fresher summary metadata without HTTP; only changed transcript bodies need a page read.
export function useRefreshSessionDetail(
  {
    sessionDetail,
    detailNotFound,
    sessionDetailQuery,
    viewport,
    request,
  }: ReturnType<typeof useSessionDetail>,
  snapshot: TaskState | undefined,
  id: string | undefined,
  sessionId: string | undefined,
) {
  const client = useQueryClient();
  const owner = sessionDetail?.session.root_orchestrator_id;
  const summary = snapshot?.sessions.find((session) => session.id === sessionId);
  const seq = snapshot?.metadataSeq ?? 0;
  const taskCursor = snapshot?.snapshotCursor ?? 0;
  const streamHint = sessionId ? (snapshot?.history.sessionCursors.get(sessionId) ?? 0) : 0;
  const { isFetching } = sessionDetailQuery;
  const requested = useRef<
    | {
        /** Session owning the attempted refresh. */
        id: string;
        /** Window in which the refresh can be applied. */
        generation: number;
        /** Latest transcript hint already requested for that window. */
        cursor: number;
      }
    | undefined
  >(undefined);
  useEffect(() => {
    if (!sessionId || !summary || !sessionDetail || owner !== id || detailNotFound) return;
    const key = sessionDetailQueryKey(sessionId);
    const state = client.getQueryData<SessionDetailCache>(key) ?? sessionDetail;
    const overlaid = overlaySession(state, summary, taskCursor, seq);
    const hint = streamHint > state.cursor ? streamHint : 0;
    const changeCursor = Math.max(summary.transcript_cursor, hint);
    const newer =
      changeCursor > state.reconciledCursor && changeCursor >= state.session.transcript_cursor;
    const changed =
      newer &&
      !(
        requested.current?.id === sessionId &&
        requested.current.generation === state.windowGen &&
        requested.current.cursor >= changeCursor
      );
    if (!changed || isFetching) {
      if (overlaid !== state) client.setQueryData(key, overlaid);
      return;
    }
    // A replacement may retire the previous read without reconciling its transcript hint.
    requested.current = { id: sessionId, generation: state.windowGen, cursor: changeCursor };
    if (!state.has_after) {
      if (overlaid !== state) client.setQueryData(key, overlaid);
      void request('live').then(({ data }) => {
        const span = viewport.current;
        if (data && span && shouldRevalidate(data, span)) void request('dirty');
      });
      return;
    }
    const last = state.history.at(-1)?.cursor;
    const next = {
      ...overlaid,
      dirtyBeforeCursor: last === undefined ? undefined : last + 1,
      validatedRanges: [],
    };
    client.setQueryData(key, next);
    const span = viewport.current;
    if (span && shouldRevalidate(next, span)) void request('dirty');
  }, [
    client,
    detailNotFound,
    id,
    isFetching,
    owner,
    request,
    seq,
    sessionDetail,
    sessionId,
    summary,
    streamHint,
    taskCursor,
    viewport,
  ]);
}
