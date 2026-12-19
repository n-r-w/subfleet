import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useRef, useState } from 'react';
import { buildWebStreamUrl } from '../api/client';
import type {
  Activity,
  SessionDetailCache,
  WebSessionDetail,
  WebStreamSessionMissing,
  WebStreamTranscriptPatches,
} from '../api/types';
import { createFleetRefreshCoalescer, type FleetRefreshCoalescer } from './fleetRefresh';
import { applySessionUpdated, applyTranscriptPatches } from './sessionCache';
import { appendActivity, type TaskState } from './taskHistory';

export type StreamConnectionState = 'connecting' | 'live' | 'disconnected';

export function sessionDetailQueryKey(sessionId: string): readonly ['sessionDetail', string] {
  return ['sessionDetail', sessionId] as const;
}

const BACKOFF_BASE_MS = 1000;
const BACKOFF_MAX_MS = 15000;

export interface UseWebStreamOptions {
  sessionId?: string;
  sessionDetailReady: boolean;
  taskId?: string;
  reset?: Set<string>;
  onReconnect?: () => void;
}

export interface UseWebStreamResult {
  connectionState: StreamConnectionState;
  isSessionMissing: boolean;
  reconnectNow: () => void;
}

export function useWebStream({
  sessionId,
  sessionDetailReady,
  taskId,
  reset,
  onReconnect,
}: UseWebStreamOptions): UseWebStreamResult {
  const queryClient = useQueryClient();
  const [connectionState, setConnectionState] = useState<StreamConnectionState>('connecting');
  const [prevSessionId, setPrevSessionId] = useState(sessionId);
  const [missingSessionId, setMissingSessionId] = useState<string | null>(null);
  const [reconnectNonce, setReconnectNonce] = useState(0);

  if (prevSessionId !== sessionId) {
    setPrevSessionId(sessionId);
    setMissingSessionId(null);
  }

  const lastEventSeqRef = useRef<number>(0);
  const trackedSessionRef = useRef<string | null>(null);
  const wasDisconnectedRef = useRef<boolean>(false);
  const fleetRefreshRef = useRef<FleetRefreshCoalescer | null>(null);
  const backoffAttemptRef = useRef<number>(0);
  const reconnectTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const activeSessionRef = useRef<string | undefined>(sessionId);
  activeSessionRef.current = sessionId;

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

  const isSessionMissing = Boolean(sessionId && missingSessionId === sessionId);
  const attachedSessionId = sessionId && sessionDetailReady && !isSessionMissing ? sessionId : null;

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

    if (trackedSessionRef.current !== attachedSessionId) {
      trackedSessionRef.current = attachedSessionId;
      if (attachedSessionId) {
        const cached = queryClient.getQueryData<SessionDetailCache>(
          sessionDetailQueryKey(attachedSessionId),
        );
        lastEventSeqRef.current = cached?.last_event_seq ?? 0;
      } else {
        lastEventSeqRef.current = 0;
      }
    }

    const url = attachedSessionId
      ? buildWebStreamUrl(attachedSessionId, lastEventSeqRef.current)
      : buildWebStreamUrl(
          null,
          queryClient.getQueryData<TaskState>(['task', taskId])?.cursor,
          taskId,
        );

    const eventSource = new EventSource(url);
    let disposed = false;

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
      if (disposed || !taskId) return;
      eventSource.close();
      setConnectionState('connecting');
      reset?.add(taskId);
      // A missed nested action may no longer be present on the latest page.
      void queryClient.invalidateQueries({ queryKey: ['sessionDetail'] });
      await queryClient.invalidateQueries({ queryKey: ['task', taskId] });
      if (!disposed) setReconnectNonce((value) => value + 1);
    };
    const onTaskActivity = (event: Event) => {
      if (disposed || !taskId) return;
      try {
        const row = JSON.parse((event as MessageEvent<string>).data) as Activity;
        queryClient.setQueryData<TaskState>(['task', taskId], (snapshot) =>
          appendActivity(snapshot, row),
        );
      } catch {
        void onTaskReset();
      }
    };

    const onSessionUpdated = (event: Event) => {
      if (disposed || !attachedSessionId) {
        return;
      }
      const message = event as MessageEvent<string>;
      let payload: WebSessionDetail;
      try {
        payload = JSON.parse(message.data) as WebSessionDetail;
      } catch {
        return;
      }
      queryClient.setQueryData<SessionDetailCache>(
        sessionDetailQueryKey(attachedSessionId),
        (current) => (current ? applySessionUpdated(current, payload) : current),
      );
    };

    const onTranscriptPatches = (event: Event) => {
      if (disposed || !attachedSessionId) {
        return;
      }
      const message = event as MessageEvent<string>;
      let frame: WebStreamTranscriptPatches;
      try {
        frame = JSON.parse(message.data) as WebStreamTranscriptPatches;
      } catch {
        return;
      }
      queryClient.setQueryData<SessionDetailCache>(
        sessionDetailQueryKey(attachedSessionId),
        (current) => {
          if (!current) {
            return current;
          }
          const updated = applyTranscriptPatches(current, frame);
          if (updated !== current) {
            lastEventSeqRef.current = updated.last_event_seq;
          }
          return updated;
        },
      );
    };

    const onSessionMissing = (event: Event) => {
      if (disposed) {
        return;
      }
      const message = event as MessageEvent<string>;
      let payload: WebStreamSessionMissing;
      try {
        payload = JSON.parse(message.data) as WebStreamSessionMissing;
      } catch {
        return;
      }
      if (payload.session_id && payload.session_id === activeSessionRef.current) {
        setMissingSessionId(payload.session_id);
      }
    };

    eventSource.addEventListener('task_changed', onTaskChanged);
    eventSource.addEventListener('task_reset', onTaskReset);
    eventSource.addEventListener('task_activity', onTaskActivity);
    eventSource.addEventListener('fleet_changed', onFleetChanged);
    eventSource.addEventListener('session_updated', onSessionUpdated);
    eventSource.addEventListener('transcript_patches', onTranscriptPatches);
    eventSource.addEventListener('session_missing', onSessionMissing);

    return () => {
      disposed = true;
      clearReconnectTimer();
      eventSource.removeEventListener('task_changed', onTaskChanged);
      eventSource.removeEventListener('task_reset', onTaskReset);
      eventSource.removeEventListener('task_activity', onTaskActivity);
      eventSource.removeEventListener('fleet_changed', onFleetChanged);
      eventSource.removeEventListener('session_updated', onSessionUpdated);
      eventSource.removeEventListener('transcript_patches', onTranscriptPatches);
      eventSource.removeEventListener('session_missing', onSessionMissing);
      eventSource.close();
    };
  }, [
    attachedSessionId,
    clearReconnectTimer,
    queryClient,
    reconnectNonce,
    taskId,
    reset,
    onReconnect,
  ]);

  return {
    connectionState,
    isSessionMissing,
    reconnectNow,
  };
}
