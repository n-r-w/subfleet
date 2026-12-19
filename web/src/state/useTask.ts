import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useLayoutEffect, useState } from 'react';
import { fetchTask } from '../api/client';
import type { Activity, TaskSnapshot } from '../api/types';

function prepend(snapshot: TaskSnapshot, earlier: TaskSnapshot) {
  return {
    ...snapshot,
    timeline: [...earlier.timeline, ...snapshot.timeline],
    has_more: earlier.has_more,
  };
}

// Snapshot reads can race a newer SSE frame. Preserve the tail and any pages
// already being read, filling gaps backwards when returning after a long absence.
function merge(previous: TaskSnapshot | undefined, latest: TaskSnapshot) {
  if (!previous) return latest;
  const first = latest.timeline[0]?.cursor ?? Infinity;
  // Snapshots only contain the invocation. Preserve streamed effects and
  // returns for older invocations when replacing the recent page.
  const updates = new Map(
    previous.timeline.flatMap(({ action }) => (action ? [[action.id, action] as const] : [])),
  );
  const prefix = latest.has_more
    ? previous.timeline
        .filter((row) => row.cursor < first)
        .map((row) => (row.action ? { ...row, action: updates.get(row.action.id) } : row))
    : [];
  const tail = previous.timeline.filter((row) => row.cursor > latest.cursor);
  return {
    ...latest,
    timeline: [...prefix, ...latest.timeline, ...tail],
    cursor: Math.max(latest.cursor, previous.cursor),
    has_more: prefix.length ? previous.has_more : latest.has_more,
  };
}

export function appendActivity(snapshot: TaskSnapshot | undefined, row: Activity) {
  if (!snapshot) return snapshot;
  if (row.cursor > snapshot.cursor)
    return { ...snapshot, cursor: row.cursor, timeline: [...snapshot.timeline, row] };

  // A snapshot can overtake a streamed effect or result without refreshing
  // its invocation on an older page. Only advance that action, not the cursor.
  const { action } = row;
  if (!action) return snapshot;
  const known = snapshot.timeline.findLast((item) => item.action?.id === action.id)?.action;
  if (
    !known ||
    row.cursor <=
      Math.max(known.invoked, known.effect ?? 0, known.returned ?? 0, known.target_cursor ?? 0)
  )
    return snapshot;
  return {
    ...snapshot,
    timeline: snapshot.timeline.map((item) =>
      item.action?.id === action.id ? { ...item, action } : item,
    ),
  };
}

// A page boundary can split a stream of deltas, or separate an empty
// acceptance update from the text reserved at input_sent.
function missingStart(rows: Activity[]) {
  const partial = rows.find((row) => row.chat && (row.chat.delta || row.kind === 'turn_accepted'));
  return (
    partial &&
    !rows.some(
      (row) => row.kind === 'input_sent' && row.chat?.attempt_id === partial.chat?.attempt_id,
    )
  );
}

export function useTask(id?: string) {
  const client = useQueryClient();
  const key = ['task', id];
  const [reset] = useState(() => new Set<string>());
  const [loading, setLoading] = useState<string>();
  const [failure, setFailure] = useState<{ id: string; error: Error }>();
  // Activity and older pages also write the query cache. Only a snapshot read
  // confirms controls or clears a read failure after selection or reconnect.
  const [snapshotRead, setSnapshotRead] = useState<'ready' | Error>();
  useLayoutEffect(() => {
    setSnapshotRead(undefined);
    return client.getQueryCache().subscribe((event) => {
      if (event.type !== 'updated') return;
      const [family, task] = event.query.queryKey;
      if (family !== 'task' || task !== id) return;
      const { action } = event;
      if (action.type === 'success' && !action.manual) setSnapshotRead('ready');
      if (action.type === 'error') setSnapshotRead(action.error);
    });
  }, [client, id]);
  const onReconnect = useCallback(() => {
    if (!id) return;
    setSnapshotRead(undefined);
    // Let the stream refresh start a new read rather than join a pre-outage request.
    void client.cancelQueries({ queryKey: ['task', id] });
  }, [client, id]);

  const current = () => client.getQueryData<TaskSnapshot>(key);
  const query = useQuery({
    queryKey: key,
    enabled: !!id,
    queryFn: async ({ signal }) => {
      if (!id) throw new Error('No task selected');
      let latest = await fetchTask(id, undefined, signal);
      const replace = reset.has(id);
      const previous = replace ? undefined : current();
      while (
        latest.has_more &&
        latest.timeline[0] &&
        (previous ? latest.timeline[0].cursor > previous.cursor : missingStart(latest.timeline))
      ) {
        latest = prepend(latest, await fetchTask(id, latest.timeline[0].cursor, signal));
      }
      if (replace) {
        reset.delete(id);
        return latest;
      }
      return merge(current(), latest);
    },
  });
  async function loadOlder() {
    const before = current()?.timeline[0]?.cursor;
    if (!id || !before) return;
    setLoading(id);
    setFailure(undefined);
    try {
      const earlier = await client.fetchQuery({
        queryKey: ['earlier', id, before],
        queryFn: ({ signal }) => fetchTask(id, before, signal),
      });
      client.setQueryData<TaskSnapshot>(key, (snapshot) =>
        snapshot?.timeline[0]?.cursor === before ? prepend(snapshot, earlier) : snapshot,
      );
    } catch (error) {
      setFailure({ id, error: error as Error });
    } finally {
      setLoading((value) => (value === id ? undefined : value));
    }
  }
  return {
    query,
    onReconnect,
    confirmed: snapshotRead === 'ready',
    readError: snapshotRead instanceof Error ? snapshotRead : query.error,
    loadOlder,
    loading: !!id && loading === id,
    olderError: failure?.id === id ? failure?.error : undefined,
    reset,
  };
}
