import {
  isCancelledError,
  replaceEqualDeep,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { fetchTask } from '../api/client';
import type { Activity, TaskSnapshot } from '../api/types';
import { replaceTimeline, type TaskState, taskState } from './taskHistory';
import { useAvailableFiles } from './useAvailableFiles';

function prepend(snapshot: TaskSnapshot, earlier: TaskSnapshot) {
  return {
    ...snapshot,
    timeline: [...earlier.timeline, ...snapshot.timeline],
    has_more: earlier.has_more,
  };
}

// Snapshot reads can race a newer SSE frame. Preserve the tail and any pages
// already being read, filling gaps backwards when returning after a long absence.
function merge(
  previous: TaskState | undefined,
  latest: TaskSnapshot,
  renewed?: Map<number, Activity>,
) {
  if (!previous) return taskState(latest);
  const first = latest.timeline[0]?.cursor ?? Infinity;
  // Controls can change without activity. Compare the entire returned page
  // (including folded actions and file links), not the loaded history.
  const offset = previous.timeline.size - latest.timeline.length;
  if (
    !renewed?.size &&
    latest.cursor === previous.cursor &&
    (offset === 0 ||
      (offset > 0 &&
        latest.has_more &&
        (previous.timeline.get(offset - 1)?.cursor ?? Infinity) < first)) &&
    latest.timeline.every(
      (row, i) => replaceEqualDeep(row, previous.timeline.get(offset + i)) === row,
    )
  ) {
    return {
      ...latest,
      snapshotCursor: latest.cursor,
      timeline: previous.timeline,
      history: previous.history,
      has_more: offset ? previous.has_more : latest.has_more,
    };
  }
  const rows = previous.timeline.toArray();
  // Snapshots only contain the invocation. Preserve streamed effects and
  // returns for older invocations when replacing the recent page.
  const updates = new Map(
    rows.flatMap(({ action }) => (action ? [[action.id, action] as const] : [])),
  );
  const prefix = latest.has_more
    ? rows
        .filter((row) => row.cursor < first)
        .map((row) =>
          row.action
            ? { ...row, action: updates.get(row.action.id) }
            : (renewed?.get(row.cursor) ?? row),
        )
    : [];
  const tail = rows.filter((row) => row.cursor > latest.cursor);
  return taskState(
    {
      ...latest,
      timeline: [...prefix, ...latest.timeline, ...tail],
      has_more: prefix.length ? previous.has_more : latest.has_more,
    },
    previous,
  );
}

// Fill a gap to the retained timeline, or complete the first message of a new slice.
async function readPage(
  id: string,
  before: number | undefined,
  signal: AbortSignal,
  through?: number,
) {
  let page = await fetchTask(id, before, signal);
  if (through !== undefined) {
    while (page.has_more && page.timeline[0] && page.timeline[0].cursor > through) {
      page = prepend(page, await fetchTask(id, page.timeline[0].cursor, signal));
    }
    return page;
  }

  // Acceptance omits the reserved body and deltas can span several pages.
  // Complete only this attempt, leaving any older prefix for the next click.
  const attempt = page.timeline.find(
    (row) => row.chat && (row.chat.delta || row.kind === 'turn_accepted'),
  )?.chat?.attempt_id;
  const startsAttempt = (row: Activity) =>
    row.kind === 'input_sent' && row.chat?.attempt_id === attempt;
  if (attempt === undefined || page.timeline.some(startsAttempt)) return page;
  while (page.has_more && page.timeline[0]) {
    const earlier = await fetchTask(id, page.timeline[0].cursor, signal);
    const start = earlier.timeline.findIndex(startsAttempt);
    if (start >= 0)
      return prepend(page, {
        ...earlier,
        timeline: earlier.timeline.slice(start),
        has_more: start > 0 || earlier.has_more,
      });
    page = prepend(page, earlier);
  }
  return page;
}

// Only the daemon can renew grants. Read each affected page once, skipping
// stretches without links and keeping the loaded range and SSE tail intact.
async function renewLinks(
  id: string,
  previous: TaskState,
  latest: TaskSnapshot,
  signal: AbortSignal,
) {
  const renewed = new Map<number, Activity>();
  let before = latest.timeline[0]?.cursor ?? Infinity;
  for (const row of previous.timeline.toSeq().reverse()) {
    if (row.cursor >= before || !row.chat?.file_links?.length) continue;
    const page = await fetchTask(id, row.cursor + 1, signal);
    for (const item of page.timeline) {
      if (item.chat) renewed.set(item.cursor, item);
    }
    before = page.timeline[0]?.cursor ?? row.cursor;
  }
  return renewed;
}

// A virtualized row can outlive its grants without a reconnect. Only probe
// the source once per mount: a fresh grant can also point to a missing file.
export function useTaskFiles(id: string, row: Activity) {
  const client = useQueryClient();
  const links = row.chat?.file_links;
  const initial = useRef(links);
  const cursor = row.cursor;
  const renew = useCallback(
    async (signal: AbortSignal) => {
      if (!links || initial.current !== links) return;
      initial.current = undefined;
      const page = await fetchTask(id, cursor + 1, signal);
      const fresh = page.timeline.find((item) => item.cursor === cursor)?.chat?.file_links;
      if (signal.aborted || !fresh || replaceEqualDeep(links, fresh) === links) return;
      client.setQueryData<TaskState>(['task', id], (snapshot) => {
        if (!snapshot) return;
        const entry = snapshot.timeline.findEntry((item) => item.cursor === cursor);
        if (!entry) return snapshot;
        const [index, source] = entry;
        if (source.chat?.file_links !== links) return snapshot;
        return replaceTimeline(
          snapshot,
          snapshot.timeline.set(index, {
            ...source,
            chat: { ...source.chat, file_links: fresh },
          }),
        );
      });
    },
    [client, id, cursor, links],
  );
  return useAvailableFiles(links, renew);
}

// Reads task history while tracking authoritative snapshot readiness for this selection.
export function useTask(id?: string) {
  const client = useQueryClient();
  const key = ['task', id];
  const renew = useRef(true);
  const [reset] = useState(() => new Set<string>());
  const [loading, setLoading] = useState<string>();
  const [failure, setFailure] = useState<{ id: string; error: Error }>();
  // Activity and older pages also write the query cache. Only a snapshot read
  // confirms controls or clears a read failure after selection or reconnect.
  const [snapshotRead, setSnapshotRead] = useState<{
    /** Selected task whose read produced this state. */
    id: string;
    /** Whether this selection has ever had an authoritative snapshot. */
    mounted: boolean;
    /** Latest read state, cleared when reconnecting. */
    result?: 'ready' | Error;
  }>();
  const read = snapshotRead?.id === id ? snapshotRead : undefined;
  useLayoutEffect(() => {
    renew.current = true;
    setSnapshotRead(undefined);
    return client.getQueryCache().subscribe((event) => {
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
  }, [client, id]);
  const onReconnect = useCallback(() => {
    if (!id) return;
    renew.current = true;
    setSnapshotRead((prev) => (prev?.id === id ? { ...prev, result: undefined } : undefined));
    void client.cancelQueries({ queryKey: ['earlier', id] });
    // Let the stream refresh start a new read rather than join a pre-outage request.
    void client.cancelQueries({ queryKey: ['task', id] });
  }, [client, id]);

  const current = () => client.getQueryData<TaskState>(key);
  const query = useQuery({
    queryKey: key,
    enabled: !!id,
    queryFn: async ({ signal }) => {
      if (!id) throw new Error('No task selected');
      const replace = reset.has(id);
      const previous = replace ? undefined : current();
      const latest = await readPage(id, undefined, signal, previous?.cursor);
      const renewed =
        renew.current && previous && latest.has_more
          ? await renewLinks(id, previous, latest, signal)
          : undefined;
      signal.throwIfAborted();
      renew.current = false;
      if (replace) {
        reset.delete(id);
        return taskState(latest);
      }
      return merge(current(), latest, renewed);
    },
  });
  async function loadOlder() {
    const before = current()?.timeline.first()?.cursor;
    if (!id || !before) return;
    setLoading(id);
    setFailure(undefined);
    try {
      const earlier = await client.fetchQuery({
        queryKey: ['earlier', id, before],
        queryFn: ({ signal }) => readPage(id, before, signal),
      });
      client.setQueryData<TaskState>(key, (snapshot) =>
        snapshot?.timeline.first()?.cursor === before
          ? replaceTimeline(
              { ...snapshot, has_more: earlier.has_more },
              snapshot.timeline.unshift(...earlier.timeline),
            )
          : snapshot,
      );
    } catch (error) {
      if (!isCancelledError(error)) setFailure({ id, error: error as Error });
    } finally {
      setLoading((value) => (value === id ? undefined : value));
    }
  }
  return {
    query,
    onReconnect,
    confirmed: read?.result === 'ready',
    mounted: read?.mounted ?? false,
    readError: read?.result instanceof Error ? read.result : query.error,
    loadOlder,
    loading: !!id && loading === id,
    olderError: failure?.id === id ? failure?.error : undefined,
    reset,
  };
}
