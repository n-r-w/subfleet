import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffectEvent, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { fetchOutcomes } from '../api/client';
import type { TaskState } from './taskHistory';
import { useWorkspaceVisible, workspaceVisible } from './workspaceVisibility';

/** Stable storage namespace and the maximum time a pending read can remain unflushed. */
const viewedPrefix = 'subfleet:viewed:';
const flushDelayMs = 1000;

/** The sidebar gives an unread failure priority over newer ordinary replies. */
export type Badge = 'Updated' | 'Failed';

/** Terminal unread alert state for browser tab indicators and sound signals. */
export interface AlertOutcome {
  /** Priority status mirrored in the tab favicon. */
  badge: Badge;
  /** Activity cursor of the terminal outcome triggering the alert. */
  cursor: number;
}

/** Coherent terminal-alert snapshot paired with fetch freshness and start-sequence fences. */
export interface AlertsSnapshot {
  /** Unread terminal alerts across all daemon tasks, already reflecting local visible acknowledgement. */
  alerts: ReadonlyMap<string, AlertOutcome>;
  /** Whether at least one outcomes snapshot has loaded. */
  ready: boolean;
  /** Whether the loaded snapshot is current (not invalidated and not mid-catch-up fetch). */
  fresh: boolean;
  /** Monotonic sequence identifying the fetch start (or direct cache write) that produced this snapshot. */
  settledSeq: number;
  /** Highest fetch-start (or cache-write) sequence initiated so far; fences earlier in-flight fetches. */
  latestStartSeq: number;
}

/** Compares two alert maps by entries so unchanged snapshots keep referential identity. */
function sameAlertMaps(
  left: ReadonlyMap<string, AlertOutcome>,
  right: ReadonlyMap<string, AlertOutcome>,
): boolean {
  if (left.size !== right.size) return false;
  for (const [task, alert] of left) {
    const other = right.get(task);
    if (other?.badge !== alert.badge || other?.cursor !== alert.cursor) return false;
  }
  return true;
}

/** Reads the saved watermarks once; unavailable storage does not prevent local acknowledgement. */
function hydrateViewed() {
  const marks = new Map<string, number>();
  try {
    for (let index = 0; index < localStorage.length; index++) {
      const key = localStorage.key(index);
      if (!key?.startsWith(viewedPrefix)) continue;
      const cursor = Number(localStorage.getItem(key)) || 0;
      if (cursor > 0) marks.set(key.slice(viewedPrefix.length), cursor);
    }
  } catch {
    // Keep any markers already loaded.
  }
  return marks;
}

/** Reads settlement freshness independently of local unread attention and terminal alerts. */
export function useOutcomes(
  snapshot?: TaskState,
  { timelineCovered = false, keepActiveWhenHidden = false } = {},
) {
  const queryClient = useQueryClient();
  const [viewed] = useState(hydrateViewed);
  const dirty = useRef(new Map<string, number>());
  const coveredAttention = useRef(new Map<string, number>());
  const deadline = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const [unseen, setUnseen] = useState(() => new Map<string, Badge>());
  const badges = useRef(unseen);
  const alertsRef = useRef<ReadonlyMap<string, AlertOutcome>>(new Map());
  const [, setAlertTick] = useState(0);
  const fetchStartSeqRef = useRef(0);
  const settledFetchStartRef = useRef(0);

  const setBadge = useCallback((task: string, badge?: Badge) => {
    if (badges.current.get(task) === badge) return;
    const next = new Map(badges.current);
    if (badge) next.set(task, badge);
    else next.delete(task);
    badges.current = next;
    setUnseen(next);
  }, []);

  const visible = useWorkspaceVisible();
  const query = useQuery({
    queryKey: ['outcomes'],
    enabled: visible || keepActiveWhenHidden,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) => {
      // Tag each read with a monotonic start sequence so post-reconnect baselines fence earlier in-flight reads.
      const currentUpdates = queryClient.getQueryState(['outcomes'])?.dataUpdateCount ?? 0;
      const startedAt = Math.max(fetchStartSeqRef.current, currentUpdates) + 1;
      fetchStartSeqRef.current = startedAt;
      // Only a read started after a live mark can use its absence to prove retirement.
      const observed = new Map(coveredAttention.current);
      const response = await fetchOutcomes(signal);
      if (!signal.aborted) {
        settledFetchStartRef.current = startedAt;
        if (observed.size) {
          const active = new Set(response.outcomes.map(({ id }) => id));
          for (const [id, mark] of observed) {
            if (coveredAttention.current.get(id) !== mark || active.has(id)) continue;
            coveredAttention.current.delete(id);
            setBadge(id);
          }
        }
      }
      return response;
    },
  });
  const outcomes = useMemo(
    () => new Map(query.data?.outcomes.map((item) => [item.id, item])),
    [query.data?.outcomes],
  );
  const id = snapshot?.task.id;
  const archived = snapshot?.task.archived === true;
  const cursor = snapshot && Math.max(snapshot.snapshotCursor, snapshot.transportCursor);

  const badgeFor = useCallback(
    (task: string): Badge | undefined => {
      if (task === id && archived) return;
      const last = viewed.get(task) ?? 0;
      const outcome = outcomes.get(task);
      // A newer reply cannot clear a failure that the operator hasn't seen.
      if ((outcome?.failure_cursor ?? 0) > last) return 'Failed';
      if (Math.max(outcome?.attention_cursor ?? 0, coveredAttention.current.get(task) ?? 0) > last)
        return 'Updated';
    },
    [archived, id, outcomes, viewed],
  );

  useLayoutEffect(() => {
    const next = new Map<string, Badge>();
    for (const task of [...outcomes.keys(), ...coveredAttention.current.keys()]) {
      const badge = badgeFor(task);
      if (badge) next.set(task, badge);
    }
    if (
      next.size !== badges.current.size ||
      [...next].some(([task, badge]) => badges.current.get(task) !== badge)
    ) {
      badges.current = next;
      setUnseen(next);
    }
  }, [badgeFor, outcomes]);

  const noteCoveredAttention = useCallback(
    (task: string, mark: number) => {
      if (task !== id || archived || mark <= (coveredAttention.current.get(task) ?? 0)) return;
      coveredAttention.current.set(task, mark);
      setBadge(task, badgeFor(task));
    },
    [archived, badgeFor, id, setBadge],
  );

  const retireCoveredAttention = useCallback(
    (tasks: readonly string[]) => {
      for (const task of tasks) {
        if (coveredAttention.current.delete(task)) setBadge(task, badgeFor(task));
      }
    },
    [badgeFor, setBadge],
  );

  const flush = useCallback((task?: string) => {
    for (const [pending, mark] of dirty.current) {
      if (task !== undefined && task !== pending) continue;
      dirty.current.delete(pending);
      try {
        const key = viewedPrefix + pending;
        // Another tab can write before its storage event is delivered here.
        const saved = Number(localStorage.getItem(key)) || 0;
        if (mark > saved) localStorage.setItem(key, String(mark));
      } catch {
        // The in-memory marker remains authoritative for this tab.
      }
    }
    if (!dirty.current.size && deadline.current !== undefined) {
      clearTimeout(deadline.current);
      deadline.current = undefined;
    }
  }, []);

  const acknowledgeVisible = useCallback(() => {
    if (timelineCovered || archived || !id || !cursor || !workspaceVisible()) return;
    if (cursor <= (viewed.get(id) ?? 0)) return;
    viewed.set(id, cursor);
    dirty.current.set(id, cursor);
    deadline.current ??= setTimeout(() => flush(), flushDelayMs);
    if (badges.current.has(id)) setBadge(id, badgeFor(id));
    if (alertsRef.current.has(id)) setAlertTick((n) => n + 1);
  }, [archived, badgeFor, cursor, flush, id, setBadge, timelineCovered, viewed]);
  const onVisible = useEffectEvent(acknowledgeVisible);

  const onStorage = useEffectEvent((event: StorageEvent) => {
    if (!event.key?.startsWith(viewedPrefix)) return;
    const task = event.key.slice(viewedPrefix.length);
    const cursor = Number(event.newValue) || 0;
    if (cursor <= (viewed.get(task) ?? 0)) return;
    viewed.set(task, cursor);
    if (badges.current.has(task)) setBadge(task, badgeFor(task));
    if (alertsRef.current.has(task)) setAlertTick((n) => n + 1);
  });

  useLayoutEffect(() => {
    const onVisibilityChange = () => {
      if (workspaceVisible()) onVisible();
      else flush();
    };
    const onPageHide = () => flush();
    const onCrossTabWrite = (event: StorageEvent) => onStorage(event);
    document.addEventListener('visibilitychange', onVisibilityChange);
    window.addEventListener('pagehide', onPageHide);
    window.addEventListener('storage', onCrossTabWrite);
    return () => {
      document.removeEventListener('visibilitychange', onVisibilityChange);
      window.removeEventListener('pagehide', onPageHide);
      window.removeEventListener('storage', onCrossTabWrite);
      flush();
    };
  }, [flush]);

  useLayoutEffect(
    () => () => {
      if (id) flush(id);
    },
    [flush, id],
  );
  useLayoutEffect(() => {
    if (id && archived) coveredAttention.current.delete(id);
    acknowledgeVisible();
  }, [acknowledgeVisible, archived, id]);

  const filterUnseen = useCallback(
    (matches: (groupIds?: readonly string[]) => boolean) => {
      const scoped = new Map<string, Badge>();
      for (const [taskId, badge] of unseen) {
        if (matches(outcomes.get(taskId)?.group_ids)) {
          scoped.set(taskId, badge);
        }
      }
      return scoped;
    },
    [outcomes, unseen],
  );

  // Derive alerts synchronously during render so alerts, freshness, and local acknowledgement never lag across renders.
  const visibleAckCursor = !timelineCovered && !archived && id && cursor && visible ? cursor : 0;
  const computedAlerts = new Map<string, AlertOutcome>();
  for (const [task, outcome] of outcomes) {
    if (task === id && archived) continue;
    const alertCursor = outcome.alert_cursor ?? 0;
    const last = Math.max(viewed.get(task) ?? 0, task === id ? visibleAckCursor : 0);
    if (alertCursor <= last) continue;
    computedAlerts.set(task, {
      badge: (outcome.failure_cursor ?? 0) > last ? 'Failed' : 'Updated',
      cursor: alertCursor,
    });
  }
  if (!sameAlertMaps(alertsRef.current, computedAlerts)) {
    alertsRef.current = computedAlerts;
  }

  // Subscribe to query settlement and fetch state so identical-JSON reconnects and stale-cache catch-ups update coherence.
  void query.dataUpdatedAt;
  const queryState = queryClient.getQueryState(['outcomes']);
  const updateCount = queryState?.dataUpdateCount ?? 0;
  const isInvalidated = queryState?.isInvalidated ?? false;
  const ready = query.data !== undefined;
  const fresh = ready && !isInvalidated && !query.isFetching;
  const settledSeq = Math.max(settledFetchStartRef.current, updateCount);
  const latestStartSeq = Math.max(fetchStartSeqRef.current, updateCount);
  const alertsSnapshot: AlertsSnapshot = {
    alerts: alertsRef.current,
    ready,
    fresh,
    settledSeq,
    latestStartSeq,
  };

  return {
    unseen,
    alertsSnapshot,
    filterUnseen,
    outcomeQuery: query.error ? query : undefined,
    // A reply-only row and a missing row both mean no settlement for Changes.
    outcomeCursor: (id && outcomes.get(id)?.cursor) || undefined,
    outcomesCut: query.data?.outcomes_cut,
    awaitingOutcomesCut: query.isPending && query.isFetching,
    noteCoveredAttention,
    retireCoveredAttention,
  };
}
