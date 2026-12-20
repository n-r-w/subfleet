import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useRef, useState } from 'react';
import { buildWebStreamUrl } from '../api/client';
import type { Activity, TasksDeleted } from '../api/types';
import { createFleetRefreshCoalescer, type FleetRefreshCoalescer } from './fleetRefresh';
import { appendActivity, type TaskState } from './taskHistory';

export type StreamConnectionState = 'connecting' | 'live' | 'disconnected';

export function sessionDetailQueryKey(sessionId: string): readonly ['sessionDetail', string] {
  return ['sessionDetail', sessionId] as const;
}

const BACKOFF_BASE_MS = 1000;
const BACKOFF_MAX_MS = 15000;

export interface UseWebStreamOptions {
  sessionId?: string;
  taskId?: string;
  reset?: Set<string>;
  onReconnect?: () => void;
  /** Reconcile committed deletions without changing the stream subscription. */
  onTasksDeleted?: (event: TasksDeleted) => void;
}

export interface UseWebStreamResult {
  connectionState: StreamConnectionState;
  reconnectNow: () => void;
}

export function useWebStream({
  sessionId,
  taskId,
  reset,
  onReconnect,
  onTasksDeleted,
}: UseWebStreamOptions): UseWebStreamResult {
  const queryClient = useQueryClient();
  const [connectionState, setConnectionState] = useState<StreamConnectionState>('connecting');
  const [reconnectNonce, setReconnectNonce] = useState(0);

  const wasDisconnectedRef = useRef<boolean>(false);
  const fleetRefreshRef = useRef<FleetRefreshCoalescer | null>(null);
  const backoffAttemptRef = useRef<number>(0);
  const reconnectTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const activeSessionRef = useRef<string | undefined>(sessionId);
  activeSessionRef.current = sessionId;
  const deletionHandler = useRef(onTasksDeleted);
  deletionHandler.current = onTasksDeleted;

  useEffect(() => {
    const coalescer = createFleetRefreshCoalescer(queryClient);
    fleetRefreshRef.current = coalescer;
    return () => {
      coalescer.dispose();
      if (fleetRefreshRef.current === coalescer) {
        fleetRefreshRef.current = null;
      }
    };
  }, [queryClient]);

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
    setReconnectNonce((value) => value + 1);
  }, [clearReconnectTimer]);

  useEffect(() => {
    // Reference reconnectNonce so manual/backoff increments recreate the EventSource.
    void reconnectNonce;
    clearReconnectTimer();

    const url = buildWebStreamUrl(
      null,
      queryClient.getQueryData<TaskState>(['task', taskId])?.cursor,
      taskId,
    );

    const eventSource = new EventSource(url);
    let disposed = false;
    let resetting = false;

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

      if (wasDisconnectedRef.current) {
        wasDisconnectedRef.current = false;
        onReconnect?.();

        // A restart invalidates grants even for previously healthy sessions.
        void queryClient.invalidateQueries({ queryKey: ['sessionDetail'], refetchType: 'none' });
        const currentSession = activeSessionRef.current;
        if (currentSession) {
          void queryClient.refetchQueries({
            queryKey: sessionDetailQueryKey(currentSession),
            exact: true,
          });
        }
      }
      // Even the first connection can miss changes after the initial HTTP reads.
      fleetRefreshRef.current?.requestAll();
    };

    eventSource.onerror = () => {
      if (disposed) {
        return;
      }
      wasDisconnectedRef.current = true;
      setConnectionState('disconnected');

      if (eventSource.readyState === EventSource.CLOSED) {
        eventSource.close();
        scheduleReconnect();
      }
    };

    const onFleetChanged = () => {
      if (disposed) {
        return;
      }
      fleetRefreshRef.current?.requestAll();
    };

    const onTaskChanged = () => {
      if (!disposed && taskId) {
        fleetRefreshRef.current?.requestFamily('task');
        fleetRefreshRef.current?.requestFamily('stopScope');
      }
    };
    const onTaskReset = async () => {
      if (disposed || !taskId || resetting) return;
      // Stop applying the stale task cursor, but keep receiving fleet deletions during the read.
      resetting = true;
      setConnectionState('connecting');
      reset?.add(taskId);
      // A missed nested action may no longer be present on the latest page.
      void queryClient.invalidateQueries({ queryKey: ['sessionDetail'] });
      await queryClient.invalidateQueries({ queryKey: ['task', taskId] });
      if (!disposed) setReconnectNonce((value) => value + 1);
    };
    const onTaskActivity = (event: Event) => {
      if (disposed || !taskId || resetting) return;
      try {
        const row = JSON.parse((event as MessageEvent<string>).data) as Activity;
        queryClient.setQueryData<TaskState>(['task', taskId], (snapshot) =>
          appendActivity(snapshot, row),
        );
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
      )
        deletionHandler.current?.(payload);
    };

    eventSource.addEventListener('tasks_deleted', onDeleted);
    eventSource.addEventListener('task_changed', onTaskChanged);
    eventSource.addEventListener('task_reset', onTaskReset);
    eventSource.addEventListener('task_activity', onTaskActivity);
    eventSource.addEventListener('fleet_changed', onFleetChanged);

    return () => {
      disposed = true;
      clearReconnectTimer();
      eventSource.removeEventListener('tasks_deleted', onDeleted);
      eventSource.removeEventListener('task_changed', onTaskChanged);
      eventSource.removeEventListener('task_reset', onTaskReset);
      eventSource.removeEventListener('task_activity', onTaskActivity);
      eventSource.removeEventListener('fleet_changed', onFleetChanged);
      eventSource.close();
    };
  }, [clearReconnectTimer, queryClient, reconnectNonce, taskId, reset, onReconnect]);

  return {
    connectionState,
    reconnectNow,
  };
}
