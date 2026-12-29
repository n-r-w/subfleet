import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useEffectEvent, useRef, useState } from 'react';
import { buildWebStreamUrl } from '../api/client';
import type {
  Activity,
  MonitorReady,
  MonitorRemoval,
  MonitorUpdate,
  TasksDeleted,
} from '../api/types';
import { createFleetRefreshCoalescer, type FleetRefreshCoalescer } from './fleetRefresh';
import { appendActivity, itemKey, type TaskState } from './taskHistory';
import { unsettledTaskEdge } from './taskWindow';
import { isWorkspaceFileQuery } from './useFileBrowser';
import type { useLiveWorkspace } from './useLiveWorkspace';
import { onWorkspaceVisibility, workspaceVisible } from './workspaceVisibility';

export type StreamConnectionState = 'connecting' | 'live' | 'disconnected';

export function sessionDetailQueryKey(sessionId: string): readonly ['sessionDetail', string] {
  return ['sessionDetail', sessionId] as const;
}

const BACKOFF_BASE_MS = 1000;
const BACKOFF_MAX_MS = 15000;

/** SSE events for monitor admission, coverage updates and committed removals. */
const monitorReadyEvent = 'monitor_ready';
const monitorUpdateEvent = 'monitor_update';
const monitorRemovedEvent = 'monitor_removed';

export interface UseWebStreamOptions {
  sessionId?: string;
  taskId?: string;
  reset?: Set<string>;
  /** Read an authoritative cut before resuming a detached task. */
  onReconnect?: () => void | Promise<void>;
  /** Changes when a tail read overtakes the old task subscription. */
  resumeVersion?: number;
  /** Reconcile committed deletions without changing the stream subscription. */
  onTasksDeleted?: (event: TasksDeleted) => void;
  /** Enables combined or standalone workspace monitoring. */
  monitor?: ReturnType<typeof useLiveWorkspace>;
  /** Suppresses fleet and history subscriptions on standalone pages. */
  monitorOnly?: boolean;
  /** Handles committed removals independently of tab visibility. */
  onMonitorRemoved?: (items: MonitorRemoval[]) => void;
  /** Drops cached content for a revoked grant. */
  onGrantInvalid?: (token: string) => void;
}

export interface UseWebStreamResult {
  connectionState: StreamConnectionState;
  reconnectNow: () => void;
  /** Advances when process-local file grants may have been lost. */
  grantEpoch: number;
  /** Refreshes workspace families after a successful local mutation. */
  refreshWorkspace: () => void;
  /** Sends registry/reconnect changes through the checkout's scoped read gate. */
  checkoutRevision: number;
}

export function useWebStream({
  sessionId,
  taskId,
  reset,
  onReconnect,
  resumeVersion,
  onTasksDeleted,
  monitor,
  monitorOnly,
  onMonitorRemoved,
  onGrantInvalid,
}: UseWebStreamOptions): UseWebStreamResult {
  const queryClient = useQueryClient();
  const [connectionState, setConnectionState] = useState<StreamConnectionState>('connecting');
  const [reconnectNonce, setReconnectNonce] = useState(0);
  const [grantEpoch, setGrantEpoch] = useState(0);
  const [checkoutRevision, setCheckoutRevision] = useState(0);

  const wasDisconnectedRef = useRef<boolean>(false);
  const fleetRefreshRef = useRef<FleetRefreshCoalescer | null>(null);
  const backoffAttemptRef = useRef<number>(0);
  const reconnectTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const currentSession = useEffectEvent(() => sessionId);
  const handleDeleted = useEffectEvent((event: TasksDeleted) => onTasksDeleted?.(event));
  const handleRemoved = useEffectEvent((items: MonitorRemoval[]) => onMonitorRemoved?.(items));
  const handleGrant = useEffectEvent((token: string) => {
    onGrantInvalid?.(token);
    const filters = { queryKey: ['webFile', token], exact: true };
    void queryClient.cancelQueries(filters);
    queryClient.removeQueries(filters);
  });

  useEffect(() => {
    if (monitorOnly) return;
    const coalescer = createFleetRefreshCoalescer(queryClient);
    fleetRefreshRef.current = coalescer;
    return () => {
      coalescer.dispose();
      if (fleetRefreshRef.current === coalescer) {
        fleetRefreshRef.current = null;
      }
    };
  }, [queryClient, monitorOnly]);

  const clearReconnectTimer = useCallback(() => {
    if (reconnectTimerRef.current !== null) {
      clearTimeout(reconnectTimerRef.current);
      reconnectTimerRef.current = null;
    }
  }, []);

  const reconnectNow = useCallback(() => {
    clearReconnectTimer();
    backoffAttemptRef.current = 0;
    setConnectionState('connecting');
    wasDisconnectedRef.current = true;
    setReconnectNonce((value) => value + 1);
  }, [clearReconnectTimer]);

  useEffect(() => {
    // The standalone readers still support manual inspection without EventSource.
    if (typeof EventSource === 'undefined') return;
    // Reference reconnectNonce so manual/backoff increments recreate the EventSource.
    void reconnectNonce;
    void resumeVersion;
    clearReconnectTimer();
    const taskKey = ['task', taskId];
    const detachedReconnect =
      !monitorOnly &&
      wasDisconnectedRef.current &&
      queryClient.getQueryData<TaskState>(taskKey)?.has_after;
    let disposed = false;
    let detach: (() => void) | undefined;
    const open = () => {
      if (disposed) return;
      detach = subscribe();
    };
    let deferredReconnect = false;
    function recover() {
      if (!workspaceVisible()) {
        deferredReconnect = true;
        return;
      }
      return onReconnect?.();
    }
    function reconcileSession() {
      const session = currentSession();
      if (workspaceVisible() && session)
        void queryClient.refetchQueries({ queryKey: sessionDetailQueryKey(session), exact: true });
    }
    const unsubscribe = onWorkspaceVisibility(() => {
      if (!workspaceVisible() || !deferredReconnect) return;
      deferredReconnect = false;
      void recover();
      reconcileSession();
    });
    if (detachedReconnect) {
      void Promise.resolve(recover()).then(open, open);
    } else open();
    return () => {
      disposed = true;
      clearReconnectTimer();
      unsubscribe();
      detach?.();
    };

    function subscribe() {
      const url = buildWebStreamUrl(
        null,
        queryClient.getQueryData<TaskState>(taskKey)?.transportCursor,
        taskId,
        { monitor: !!monitor, monitorOnly },
      );

      const eventSource = new EventSource(url);
      let resetting = false;
      // The daemon emits one bootstrap task_changed after each new subscription.
      let skipBootstrapTask =
        detachedReconnect && !queryClient.getQueryData<TaskState>(taskKey)?.dirty;

      const scheduleReconnect = () => {
        if (disposed || reconnectTimerRef.current !== null) {
          return;
        }
        const delay = Math.min(BACKOFF_MAX_MS, BACKOFF_BASE_MS * 2 ** backoffAttemptRef.current);
        backoffAttemptRef.current += 1;
        reconnectTimerRef.current = setTimeout(() => {
          reconnectTimerRef.current = null;
          if (!disposed) {
            setReconnectNonce((value) => value + 1);
          }
        }, delay);
      };

      eventSource.onopen = () => {
        if (disposed) {
          return;
        }
        clearReconnectTimer();
        backoffAttemptRef.current = 0;
        setConnectionState('live');
        monitor?.opened(reconnectNow, (token) => handleGrant(token));
        if (monitorOnly) return;

        if (wasDisconnectedRef.current) {
          setCheckoutRevision((current) => current + 1);
          wasDisconnectedRef.current = false;
          setGrantEpoch((epoch) => epoch + 1);
          if (!queryClient.getQueryData<TaskState>(taskKey)?.has_after) void recover();

          // A restart invalidates grants even for previously healthy sessions.
          void queryClient.invalidateQueries({ queryKey: ['sessionDetail'], refetchType: 'none' });
          reconcileSession();
        }
        // Even the first connection can miss changes after the initial HTTP reads.
        fleetRefreshRef.current?.request('reconnect', skipBootstrapTask ? 'task' : undefined);
      };

      eventSource.onerror = () => {
        if (disposed) {
          return;
        }
        wasDisconnectedRef.current = true;
        setConnectionState('disconnected');
        if (monitor?.disconnected()) {
          // A disconnected stream cannot prove that cached workspace ownership still holds.
          const filters = {
            predicate: ({ queryKey }: { queryKey: readonly unknown[] }) =>
              queryKey[0] === 'webFile' ||
              queryKey[0] === 'fileLocation' ||
              isWorkspaceFileQuery(queryKey, () => true),
          };
          void queryClient.cancelQueries(filters);
          queryClient.removeQueries(filters);
        }

        if (
          eventSource.readyState === EventSource.CLOSED ||
          queryClient.getQueryData<TaskState>(taskKey)?.has_after
        ) {
          eventSource.close();
          scheduleReconnect();
        }
      };

      const onFleetChanged = () => {
        if (disposed) return;
        // Task streams receive task_changed when the watched task changes; mark inactive cached
        // tasks stale without refetching the active watched task on unrelated fleet updates.
        if (taskId) {
          fleetRefreshRef.current?.request('fleet', 'task');
          return;
        }
        fleetRefreshRef.current?.request('fleet');
      };

      const onWorkspaceChanged = () => {
        if (disposed) return;
        setCheckoutRevision((current) => current + 1);
        fleetRefreshRef.current?.request('workspace');
      };

      const onTaskChanged = () => {
        if (!disposed && taskId) {
          if (!skipBootstrapTask) fleetRefreshRef.current?.requestFamily('task');
          skipBootstrapTask = false;
          fleetRefreshRef.current?.requestFamily('stopScope');
        }
      };
      const onTaskReset = async () => {
        if (disposed || !taskId || resetting) return;
        // Stop applying the stale task cursor, but keep receiving fleet deletions during the read.
        resetting = true;
        setConnectionState('connecting');
        reset?.add(taskId);
        queryClient.setQueryData<TaskState>(
          taskKey,
          (state) => state && { ...state, windowGen: state.windowGen + 1, handoff: undefined },
        );
        // A missed nested action may no longer be present on the latest page.
        void queryClient.invalidateQueries({ queryKey: ['sessionDetail'] });
        await queryClient.invalidateQueries({ queryKey: ['task', taskId] });
        if (!disposed) setReconnectNonce((value) => value + 1);
      };
      const onTaskActivity = (event: Event) => {
        if (disposed || !taskId || resetting) return;
        try {
          const row = JSON.parse((event as MessageEvent<string>).data) as Activity;
          const cached = queryClient.getQueryData<TaskState>(taskKey);
          const next = appendActivity(cached, row);
          if (!cached?.has_after || !next || row.cursor <= cached.transportCursor) {
            queryClient.setQueryData<TaskState>(taskKey, next);
            return;
          }
          // Direct corrections need no HTTP, even when an action phase has a new cursor.
          const keyed = cached.timeline.some((fact) =>
            row.action
              ? fact.action?.id === row.action.id
              : fact.cursor === row.cursor && itemKey(fact) === itemKey(row),
          );
          const target = keyed ? undefined : unsettledTaskEdge(cached);
          queryClient.setQueryData<TaskState>(
            taskKey,
            target === undefined ? next : { ...next, revalidateEnd: target },
          );
          if (!keyed && (target !== undefined || next.dirty))
            fleetRefreshRef.current?.requestFamily('task');
        } catch {
          void onTaskReset();
        }
      };

      const onDeleted = (event: Event) => {
        if (disposed) return;
        let payload: TasksDeleted;
        try {
          payload = JSON.parse((event as MessageEvent<string>).data) as TasksDeleted;
        } catch {
          return;
        }
        if (
          Array.isArray(payload?.task_ids) &&
          payload.task_ids.every((id) => typeof id === 'string')
        ) {
          handleDeleted(payload);
          refreshRemoval();
        }
      };

      function refreshRemoval() {
        fleetRefreshRef.current?.requestFamily('tasks');
        fleetRefreshRef.current?.requestFamily('outcomes');
        fleetRefreshRef.current?.requestFamily('memory');
      }

      function listen<T>(name: string, receive: (payload: T) => void) {
        const handler = (event: Event) => {
          if (disposed) return;
          let payload: T;
          try {
            payload = JSON.parse((event as MessageEvent<string>).data) as T;
          } catch {
            return;
          }
          receive(payload);
        };
        eventSource.addEventListener(name, handler);
        return () => eventSource.removeEventListener(name, handler);
      }
      const detachMonitor = monitor && [
        listen<MonitorReady>(monitorReadyEvent, (event) => {
          if (event?.connection_id) monitor.ready(event);
        }),
        listen<MonitorUpdate>(monitorUpdateEvent, (event) => {
          if (Array.isArray(event?.items)) monitor.update(event);
        }),
        listen<{ items: MonitorRemoval[] }>(monitorRemovedEvent, (event) => {
          if (!Array.isArray(event?.items)) return;
          const { items } = event;
          monitor.removed(items);
          handleRemoved(items);
          if (items.some(({ kind }) => kind === 'task' || kind === 'member')) refreshRemoval();
        }),
      ];
      eventSource.addEventListener('tasks_deleted', onDeleted);
      eventSource.addEventListener('task_changed', onTaskChanged);
      eventSource.addEventListener('task_reset', onTaskReset);
      eventSource.addEventListener('task_activity', onTaskActivity);
      eventSource.addEventListener('fleet_changed', onFleetChanged);
      eventSource.addEventListener('workspace_changed', onWorkspaceChanged);

      return () => {
        for (const detach of detachMonitor ?? []) detach();
        monitor?.close();
        eventSource.removeEventListener('tasks_deleted', onDeleted);
        eventSource.removeEventListener('task_changed', onTaskChanged);
        eventSource.removeEventListener('task_reset', onTaskReset);
        eventSource.removeEventListener('task_activity', onTaskActivity);
        eventSource.removeEventListener('fleet_changed', onFleetChanged);
        eventSource.removeEventListener('workspace_changed', onWorkspaceChanged);
        eventSource.close();
      };
    }
  }, [
    clearReconnectTimer,
    queryClient,
    reconnectNonce,
    reconnectNow,
    taskId,
    reset,
    onReconnect,
    resumeVersion,
    monitor,
    monitorOnly,
  ]);

  // Local mutations use the same matrix and coalescing as the server's workspace event.
  const refreshWorkspace = useCallback(() => {
    setCheckoutRevision((current) => current + 1);
    fleetRefreshRef.current?.request('workspace');
  }, []);
  return {
    connectionState,
    reconnectNow,
    grantEpoch,
    refreshWorkspace,
    checkoutRevision,
  };
}
