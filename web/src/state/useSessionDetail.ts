import { replaceEqualDeep, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { ApiError, fetchSessionDetail } from '../api/client';
import type { SessionDetailCache } from '../api/types';
import { mergeSessionDetailSnapshot } from './sessionCache';
import type { TaskState } from './taskHistory';
import { sessionDetailQueryKey } from './useWebStream';

// Fetch and retain the inspected session's transcript and refresh expired links on entry.
export function useSessionDetail(sessionId?: string) {
  const queryClient = useQueryClient();
  const sessionDetailQuery = useQuery({
    queryKey: sessionId ? sessionDetailQueryKey(sessionId) : (['sessionDetail', null] as const),
    enabled: Boolean(sessionId),
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: (failureCount, error) => {
      if (error instanceof ApiError && (error.status === 404 || error.status === 400)) {
        return false;
      }
      return failureCount < 1;
    },
    queryFn: async ({ signal }) => {
      if (!sessionId) {
        throw new Error('session id is required');
      }
      const raw = await fetchSessionDetail(sessionId, {}, signal);
      const existing = queryClient.getQueryData<SessionDetailCache>(
        sessionDetailQueryKey(sessionId),
      );
      return mergeSessionDetailSnapshot(existing, raw);
    },
  });

  const sessionDetail = sessionDetailQuery.data;
  const detailNotFound =
    sessionDetailQuery.error instanceof ApiError && sessionDetailQuery.error.status === 404;

  // A quiet cached transcript may still contain expired native links. Refresh only on entry.
  useEffect(() => {
    if (!sessionId) return;
    const queryKey = sessionDetailQueryKey(sessionId);
    const cached = queryClient.getQueryData<SessionDetailCache>(queryKey);
    if (
      cached?.history.some(({ entry }) => {
        return entry?.file_links?.length || entry?.tool_args?.some((arg) => arg.file_links?.length);
      })
    ) {
      void queryClient.refetchQueries({ queryKey, exact: true }, { cancelRefetch: false });
    }
  }, [queryClient, sessionId]);
  return { sessionDetail, detailNotFound, sessionDetailQuery };
}

// Catch the detail up to changes in the authoritative task snapshot.
export function useRefreshSessionDetail(
  { sessionDetail, detailNotFound, sessionDetailQuery }: ReturnType<typeof useSessionDetail>,
  snapshot: TaskState | undefined,
  id: string | undefined,
  sessionId: string | undefined,
) {
  const owner = sessionDetail?.session.root_orchestrator_id;
  // A verified action can settle without advancing the native session sequence.
  // Don't abort an in-flight read for every new frame; catch up after it returns.
  const summary = snapshot?.sessions.find((session) => session.id === sessionId);
  const selected = sessionDetail?.session;
  // Native output may only be reflected in the snapshot's session summary.
  // Never apply that summary at a newer, unrelated streaming cursor.
  const changed =
    summary &&
    selected &&
    (summary.transcript_cursor !== selected.transcript_cursor ||
      summary.updated_at !== selected.updated_at ||
      summary.last_activity_at !== selected.last_activity_at ||
      summary.status !== selected.status ||
      summary.waiting !== selected.waiting ||
      summary.has_write_fault !== selected.has_write_fault ||
      replaceEqualDeep(summary.write_fault, selected.write_fault) !== summary.write_fault ||
      replaceEqualDeep(summary.failure, selected.failure) !== summary.failure);
  const cursor = Math.max(
    sessionId ? (snapshot?.history.sessionCursors.get(sessionId) ?? 0) : 0,
    changed ? (snapshot?.snapshotCursor ?? 0) : 0,
  );
  const { refetch, isFetching } = sessionDetailQuery;
  // A live fault can change at the same cursor. A racing detail read can also
  // be newer than the summary: reconcile once per signal, not until equal.
  const requested = useRef<{ cursor: number; summary: typeof summary } | undefined>(undefined);
  useEffect(() => {
    if (!sessionDetail || owner !== id || detailNotFound) return;
    if (sessionDetail.cursor > cursor || (sessionDetail.cursor === cursor && !changed)) {
      requested.current = undefined;
      return;
    }
    const last = requested.current;
    if (isFetching || (last?.cursor === cursor && last.summary === summary)) return;
    requested.current = { cursor, summary };
    void refetch();
  }, [cursor, summary, changed, sessionDetail, owner, id, detailNotFound, isFetching, refetch]);
}
