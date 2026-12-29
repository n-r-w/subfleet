import { useQuery } from '@tanstack/react-query';
import { useEffect, useMemo, useState } from 'react';
import { fetchOutcomes } from '../api/client';
import type { TaskState } from './taskHistory';
import { useWorkspaceVisible, workspaceVisible } from './workspaceVisibility';

const prefix = 'subfleet:viewed:';
function viewed(id: string) {
  try {
    return Number(localStorage.getItem(prefix + id)) || 0;
  } catch {
    return 0;
  }
}

/** Reads live outcomes and acknowledges only a visible, uncovered chat. */
export function useOutcomes(snapshot?: TaskState, { covered = false } = {}) {
  const query = useQuery({
    queryKey: ['outcomes'],
    enabled: useWorkspaceVisible(),
    refetchOnWindowFocus: false,
    queryFn: ({ signal }) => fetchOutcomes(signal),
  });
  const [seen, setSeen] = useState(new Map<string, number>());
  const id = snapshot?.task.id;
  const cursor = snapshot && Math.max(snapshot.snapshotCursor, snapshot.transportCursor);

  useEffect(() => {
    function acknowledge(task: string, mark: number) {
      setSeen((previous) =>
        (previous.get(task) ?? 0) >= mark ? previous : new Map(previous).set(task, mark),
      );
    }
    function onStorage(event: StorageEvent) {
      if (event.key?.startsWith(prefix))
        acknowledge(event.key.slice(prefix.length), Number(event.newValue) || 0);
    }
    function onVisible() {
      if (covered || !id || !cursor || !workspaceVisible()) return;
      acknowledge(id, cursor);
      if (cursor > viewed(id)) {
        try {
          localStorage.setItem(prefix + id, String(cursor));
        } catch {
          // Keep the in-memory marker.
        }
      }
    }
    onVisible();
    document.addEventListener('visibilitychange', onVisible);
    window.addEventListener('storage', onStorage);
    return () => {
      document.removeEventListener('visibilitychange', onVisible);
      window.removeEventListener('storage', onStorage);
    };
  }, [id, cursor, covered]);

  // A later success does not erase a failure that the operator hasn't seen.
  const unseen = useMemo(() => {
    const markers = new Map<string, string>();
    for (const item of query.data?.outcomes ?? []) {
      const last = Math.max(seen.get(item.id) ?? 0, viewed(item.id));
      if (item.attention_cursor > last)
        markers.set(item.id, (item.failure_cursor ?? 0) > last ? 'Failed' : 'Updated');
    }
    return markers;
  }, [seen, query.data]);
  // A reply-only row and a missing row both mean no settlement for Changes.
  const outcomeCursor = query.data?.outcomes.find((item) => item.id === id)?.cursor || undefined;
  return {
    unseen,
    error: query.error,
    outcomeCursor,
    outcomesCut: query.data?.outcomes_cut,
    awaitingOutcomesCut: query.isPending && query.isFetching,
  };
}
