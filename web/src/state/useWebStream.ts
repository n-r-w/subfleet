import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useEffectEvent, useRef, useState } from 'react';
import { buildWebStreamUrl } from '../api/client';
import { bootIdFromCut } from '../api/streamCut';
import type {
  Activity,
  MonitorReady,
  MonitorRemoval,
  MonitorUpdate,
  StreamSynced,
  TasksDeleted,
} from '../api/types';
import { isFileGrantQuery, purgeFileGrantQueries } from './fileQueries';
import { createFleetRefreshCoalescer, type FleetRefreshCoalescer } from './fleetRefresh';
import { nextReadSequence } from './readSequence';
import { appendActivity, type TaskState } from './taskHistory';
import { detachedActivityRefresh } from './taskWindow';
import { isWorkspaceFileQuery } from './useFileBrowser';
import type { useLiveWorkspace } from './useLiveWorkspace';
import type { TaskRecovery, TaskStreamProof } from './useTask';
import { onWorkspaceVisibility, workspaceVisible } from './workspaceVisibility';

/** Status of the transport, independent of task confirmation. */
export type StreamConnectionState = 'connecting' | 'live' | 'disconnected';

/** Addresses an individual session's retained transcript. */
export function sessionDetailQueryKey(sessionId: string): readonly ['sessionDetail', string] {
  return ['sessionDetail', sessionId] as const;
}

/** Limits for replacing an EventSource after transport exhaustion. */
const BACKOFF_BASE_MS = 1000;
const BACKOFF_MAX_MS = 15000;

/** SSE events for monitor admission, coverage updates and committed removals. */
const monitorReadyEvent = 'monitor_ready';
const monitorUpdateEvent = 'monitor_update';
const monitorRemovedEvent = 'monitor_removed';
/** SSE event signaling subscription quota cache or preference changes. */
const quotaChangedEvent = 'quota_changed';

/** Selection, accepted continuity proofs and consumers for the shared subscription. */
export interface UseWebStreamOptions {
  /** Session detail to reconcile after an outage. */
  sessionId?: string;
  /** Task whose metadata and history the stream should watch. */
  taskId?: string;
  /** Delays subscription until the selected route can supply its initial cut. */
  deferred?: boolean;
  /** First-page cut of the active fleet query. */
  fleetCut?: string;
  /** Accepted cut of the outcomes query. */
  outcomesCut?: string;
  /** Returns the current grant epoch, including a restart observed during an SSE callback. */
  getGrantEpoch?: () => number;
  /** Retires process-local grants and returns the new epoch. */
  onDaemonRestart?: () => number;
  /** Installs subscription authority and optionally confirms the exact opening snapshot. */
  onTaskSynced?: (taskId: string, proof?: TaskStreamProof, expectedCut?: TaskState) => boolean;
  /** Whether a shell surface currently covers the watched timeline. */
  timelineCovered?: boolean;
  /** Advances unread attention without refreshing the outcomes family. */
  onCoveredAttention?: (taskId: string, cursor: number) => void;
  /** Sends selected-task recovery to its sole generation owner. */
  onReconnect?: (reason: TaskRecovery) => boolean | Promise<boolean>;
  /** Coordinates a child read with parent transcript hints. */
  onSessionReconnect?: (sessionId: string) => unknown;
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
  /** Keeps outcomes invalidations refetching while hidden so tab notifications stay live. */
  keepOutcomesActive?: boolean;
}

/** Transport state and commands needed by the Workbench. */
export interface UseWebStreamResult {
  /** Current transport status. */
  connectionState: StreamConnectionState;
  /** The current subscription has established the serving daemon's identity. */
  grantContinuity: boolean;
  /** Reopens the transport without waiting for backoff. */
  reconnectNow: () => void;
  /** Refreshes workspace families after a successful local mutation. */
  refreshWorkspace: () => void;
  /** Sends registry/reconnect changes through the checkout's scoped read gate. */
  checkoutRevision: number;
}

/** Owns one EventSource and applies ordered subscription proofs and invalidations. */
export function useWebStream({
  sessionId,
  taskId,
  deferred,
  fleetCut,
  outcomesCut,
  getGrantEpoch,
  onDaemonRestart,
  onTaskSynced,
  timelineCovered,
  onCoveredAttention,
  onReconnect,
  onSessionReconnect,
  resumeVersion,
  onTasksDeleted,
  monitor,
  monitorOnly,
  onMonitorRemoved,
  onGrantInvalid,
  keepOutcomesActive,
}: UseWebStreamOptions): UseWebStreamResult {
  const queryClient = useQueryClient();
  const [connectionState, setConnectionState] = useState<StreamConnectionState>('connecting');
  const [reconnectNonce, setReconnectNonce] = useState(0);
  const [checkoutRevision, setCheckoutRevision] = useState(0);
  const [syncedSubscription, setSyncedSubscription] = useState<{
    /** Task targeted by the confirmed subscription, if any. */
    taskId?: string;
    /** Transport replacement on manual reconnect, reset, or backoff. */
    reconnectNonce: number;
    /** Transport replacement on advancing the history cut. */
    resumeVersion?: number;
  }>();

  const wasDisconnectedRef = useRef<boolean>(false);
  const initialGroupsReconciledRef = useRef<boolean>(false);
  const rejected = useRef<{ taskId: string; resumeVersion?: number }>(undefined);
  const previousResume = useRef<{ taskId?: string; version?: number }>(undefined);
  const fleetRefreshRef = useRef<FleetRefreshCoalescer | null>(null);
  const backoffAttemptRef = useRef<number>(0);
  const reconnectTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const lastBootIdRef = useRef<string>(undefined);
  const currentSession = useEffectEvent(() => sessionId);
  const taskOwner = useRef<string | undefined>(undefined);
  taskOwner.current = onReconnect ? taskId : undefined;
  const keepOutcomesActiveRef = useRef<boolean>(false);
  keepOutcomesActiveRef.current = Boolean(keepOutcomesActive);
  const ensureHiddenFallbackRef = useRef<(() => void) | null>(null);
  const recoverChild = useEffectEvent((session: string) => onSessionReconnect?.(session));
  const acceptedCuts = useEffectEvent(() => ({ fleetCut, outcomesCut }));
  const currentGrantEpoch = useEffectEvent(() => getGrantEpoch?.() ?? 0);
  const restartDaemon = useEffectEvent(() => onDaemonRestart?.() ?? 0);
  const acceptTask = useEffectEvent(
    (id: string, proof?: TaskStreamProof, expectedCut?: TaskState) =>
      onTaskSynced?.(id, proof, expectedCut),
  );
  const handleCoveredAttention = useEffectEvent((task: string, row: Activity) => {
    if (timelineCovered && row.attention_eligible === true) onCoveredAttention?.(task, row.cursor);
  });
  const handleDeleted = useEffectEvent((event: TasksDeleted) => onTasksDeleted?.(event));
  const handleRemoved = useEffectEvent((items: MonitorRemoval[]) => onMonitorRemoved?.(items));
  const handleGrant = useEffectEvent((token: string) => {
    // Let the surface inspect navigation and replacement grants before evicting token-keyed reads.
    onGrantInvalid?.(token);
    purgeFileGrantQueries(queryClient, token);
  });

  useEffect(() => {
    if (monitorOnly) return;
    const coalescer = createFleetRefreshCoalescer(
      queryClient,
      () => taskOwner.current,
      () => keepOutcomesActiveRef.current,
    );
    fleetRefreshRef.current = coalescer;
    return () => {
      coalescer.dispose();
      if (fleetRefreshRef.current === coalescer) {
        fleetRefreshRef.current = null;
      }
    };
  }, [queryClient, monitorOnly]);

  useEffect(() => {
    if (keepOutcomesActive) ensureHiddenFallbackRef.current?.();
  }, [keepOutcomesActive]);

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
    const cut = rejected.current;
    if (cut?.taskId === taskId && cut?.resumeVersion === resumeVersion && onReconnect) {
      void Promise.resolve(onReconnect('reset')).then((accepted) => {
        if (accepted && rejected.current === cut) {
          rejected.current = undefined;
          setReconnectNonce((value) => value + 1);
        }
      });
      return;
    }
    wasDisconnectedRef.current = true;
    setReconnectNonce((value) => value + 1);
  }, [clearReconnectTimer, onReconnect, resumeVersion, taskId]);

  useEffect(() => {
    setSyncedSubscription(undefined);
    // A replacement must establish its own proof, even when the target did not change.
    if (taskId) acceptTask(taskId);
    // The standalone readers still support manual inspection without EventSource.
    if (typeof EventSource === 'undefined' || deferred) return;
    clearReconnectTimer();
    const taskKey = ['task', taskId];
    const rejectedCut = rejected.current?.taskId === taskId ? rejected.current : undefined;
    const resumedRejected = rejectedCut && rejectedCut.resumeVersion !== resumeVersion;
    // A replacement can also settle a detached reconnect before its subscription opens.
    const previous = previousResume.current;
    const replacedCut =
      !!previous && previous.taskId === taskId && previous.version !== resumeVersion;
    previousResume.current = { taskId, version: resumeVersion };
    if (resumedRejected) rejected.current = undefined;
    const detachedReconnect =
      !monitorOnly &&
      !resumedRejected &&
      !replacedCut &&
      wasDisconnectedRef.current &&
      queryClient.getQueryData<TaskState>(taskKey)?.has_after;
    let disposed = false;
    let detach: (() => void) | undefined;
    let fallbackActive = false;
    const open = () => {
      if (disposed) return;
      ensureHiddenFallbackRef.current = null;
      fallbackActive = false;
      detach?.();
      detach = subscribe(false);
    };
    const openHiddenTasklessFallback = () => {
      if (disposed || fallbackActive || workspaceVisible() || !keepOutcomesActiveRef.current)
        return;
      fallbackActive = true;
      detach?.();
      detach = subscribe(true);
    };
    let deferredRecovery: { reason: TaskRecovery; after?: (accepted: boolean) => void } | undefined;
    let deferredChild = false;
    let proof: TaskStreamProof | undefined;
    function recover(reason: TaskRecovery, after?: (accepted: boolean) => void) {
      if (!onReconnect) return;
      if (!workspaceVisible()) {
        if (deferredRecovery?.reason !== 'reset') deferredRecovery = { reason, after };
        if (reason === 'reset' || reason === 'detached') {
          ensureHiddenFallbackRef.current = openHiddenTasklessFallback;
          openHiddenTasklessFallback();
        }
        return;
      }
      void Promise.resolve(onReconnect(reason)).then(
        (accepted) => {
          if (!disposed) after?.(accepted !== false);
        },
        () => {
          if (!disposed) after?.(false);
        },
      );
    }
    function reconcileSession() {
      const session = currentSession();
      if (!session) return;
      if (!workspaceVisible()) deferredChild = true;
      else recoverChild(session);
    }
    const unsubscribe = onWorkspaceVisibility(() => {
      if (!workspaceVisible()) return;
      ensureHiddenFallbackRef.current = null;
      const pending = deferredRecovery;
      deferredRecovery = undefined;
      if (pending) recover(pending.reason, pending.after);
      if (deferredChild) {
        deferredChild = false;
        reconcileSession();
      }
    });
    if (rejectedCut && !resumedRejected) {
      recover('reset', (accepted) => {
        if (accepted) {
          rejected.current = undefined;
          open();
        }
      });
    } else if (detachedReconnect)
      recover('detached', (accepted) => {
        if (accepted) open();
      });
    else open();
    return () => {
      disposed = true;
      ensureHiddenFallbackRef.current = null;
      clearReconnectTimer();
      unsubscribe();
      detach?.();
    };

    function subscribe(taskless = false) {
      const subscribedTaskId = taskless ? undefined : taskId;
      const cut = subscribedTaskId ? queryClient.getQueryData<TaskState>(taskKey) : undefined;
      const { fleetCut, outcomesCut } = acceptedCuts();
      const url = buildWebStreamUrl(null, cut?.transportCursor, subscribedTaskId, {
        monitor: !!monitor,
        monitorOnly,
        fleetCut,
        outcomesCut,
        taskDigest: cut?.metadataDigest,
      });
      const openingBootIds = [cut?.metadataDigest, fleetCut, outcomesCut].map(bootIdFromCut);
      const firstOpeningBoot = lastBootIdRef.current === undefined;
      lastBootIdRef.current ??= openingBootIds.find((boot) => boot !== undefined);
      const eventSource = new EventSource(url);
      let resetting = false;
      let reconciledOpening = false;
      let registryChanged = false;
      let receivedSync = false;
      let quotaReconciled = false;
      let reconnecting = false;
      let childRequested = false;
      const recoverSelectedChild = () => {
        if (childRequested) return;
        childRequested = true;
        reconcileSession();
      };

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
          reconnecting = !detachedReconnect && !replacedCut;
          childRequested = false;
          // HTTP onopen only restores fleet/child demand; the opening protocol decides task recovery.
          quotaReconciled = true;
          initialGroupsReconciledRef.current = true;
          fleetRefreshRef.current?.request('reconnect', 'task');
          void queryClient.invalidateQueries({ queryKey: ['sessionDetail'], refetchType: 'none' });
          if (!onReconnect || !taskId || !reconnecting) recoverSelectedChild();
        }
        if (!reconciledOpening) {
          reconciledOpening = true;
          if (!fleetCut) fleetRefreshRef.current?.reconcileUnproven('tasks');
          if (!outcomesCut) fleetRefreshRef.current?.reconcileUnproven('outcomes');
        }
      };

      eventSource.onerror = () => {
        if (disposed) {
          return;
        }
        wasDisconnectedRef.current = true;
        setConnectionState('disconnected');
        proof = undefined;
        registryChanged = false;
        quotaReconciled = false;
        setSyncedSubscription(undefined);
        if (taskId) acceptTask(taskId);
        if (monitor?.disconnected()) {
          // A disconnected stream cannot prove that cached workspace ownership still holds.
          const filters = {
            predicate: ({ queryKey }: { queryKey: readonly unknown[] }) =>
              isFileGrantQuery(queryKey) ||
              queryKey[0] === 'fileLocation' ||
              isWorkspaceFileQuery(queryKey, () => true),
          };
          void queryClient.cancelQueries(filters);
          queryClient.removeQueries(filters);
        }

        if (resetting) {
          eventSource.close();
          return;
        }
        if (
          eventSource.readyState === EventSource.CLOSED ||
          (!taskless && queryClient.getQueryData<TaskState>(taskKey)?.has_after)
        ) {
          eventSource.close();
          scheduleReconnect();
        }
      };

      const onFleetChanged = () => {
        if (disposed) return;
        fleetRefreshRef.current?.request('fleet');
      };

      const onQuotaChanged = () => {
        if (disposed) return;
        fleetRefreshRef.current?.request('quota');
      };

      const onWorkspaceChanged = () => {
        if (disposed) return;
        registryChanged = true;
        setCheckoutRevision((current) => current + 1);
        if (!resetting) {
          if (reconnecting) recoverSelectedChild();
          requireTaskRead();
          if (onReconnect && taskId) recover(reconnecting ? 'reconnect' : 'changed');
          reconnecting = false;
        }
        fleetRefreshRef.current?.request('workspace');
      };

      const onTaskChanged = () => {
        if (!disposed && taskId && !resetting) {
          if (reconnecting) recoverSelectedChild();
          recover(reconnecting ? 'reconnect' : 'changed');
          reconnecting = false;
          fleetRefreshRef.current?.requestFamily('stopScope');
        }
      };
      // Reads started before a metadata invalidation cannot confirm the subscribed task.
      function requireTaskRead() {
        if (!taskId || !proof) return;
        proof = { ...proof, afterRead: nextReadSequence() };
        acceptTask(taskId, proof);
      }

      const onStreamSynced = ({ boot_id: bootId, task_synced: taskSynced }: StreamSynced) => {
        if (!bootId || monitorOnly) return;
        if (!quotaReconciled) {
          quotaReconciled = true;
          fleetRefreshRef.current?.request('quota');
        }
        // Converge project groups and outcome memberships once after the initial live stream opens.
        if (!initialGroupsReconciledRef.current) {
          initialGroupsReconciledRef.current = true;
          fleetRefreshRef.current?.reconcileUnproven('projectGroups');
          fleetRefreshRef.current?.reconcileUnproven('outcomes');
        }
        const previousBoot = lastBootIdRef.current;
        const taskBoot = openingBootIds[0];
        // A task snapshot can be from the old process even if both list reads reached the new one.
        const restarted =
          (previousBoot !== undefined && previousBoot !== bootId) ||
          (firstOpeningBoot &&
            !receivedSync &&
            openingBootIds.some((id) => id !== undefined && id !== bootId)) ||
          (taskBoot !== undefined &&
            taskBoot !== bootId &&
            cut?.grantEpoch === currentGrantEpoch());
        receivedSync = true;
        lastBootIdRef.current = bootId;
        const epoch = restarted ? restartDaemon() : currentGrantEpoch();
        if (restarted) {
          void queryClient.cancelQueries({ queryKey: ['sessionDetail'] });
          void queryClient.invalidateQueries({ queryKey: ['sessionDetail'], refetchType: 'none' });
          reconnecting = true;
        }
        setSyncedSubscription({ taskId: subscribedTaskId, reconnectNonce, resumeVersion });
        proof = { bootId, grantEpoch: epoch, afterRead: nextReadSequence() };
        if (!subscribedTaskId) return;
        const matched = !restarted && taskSynced && cut?.grantEpoch === epoch && !registryChanged;
        const accepted = acceptTask(subscribedTaskId, proof, matched ? cut : undefined);
        if (restarted) void queryClient.cancelQueries({ queryKey: taskKey, exact: true });
        // Either foreign family cut guarantees a workspace frame; a foreign task digest alone does not.
        const [, fleetBoot, outcomesBoot] = openingBootIds;
        const openingWorkspace = [fleetBoot, outcomesBoot].some(
          (id) => id !== undefined && id !== bootId,
        );
        if (taskSynced && !openingWorkspace) {
          if (reconnecting) recoverSelectedChild();
          // A quiet hidden subscription has already proved its task cut; reveal needs no REST read.
          if (!accepted || (reconnecting && workspaceVisible()))
            recover(reconnecting ? 'reconnect' : 'changed');
          reconnecting = false;
        }
      };

      const onTaskReset = () => {
        if (disposed || !subscribedTaskId || resetting) return;
        // Stop applying the stale task cursor, but keep receiving fleet deletions during the read.
        resetting = true;
        const cut = { taskId: subscribedTaskId, resumeVersion };
        rejected.current = cut;
        proof = undefined;
        setSyncedSubscription(undefined);
        acceptTask(subscribedTaskId);
        setConnectionState('connecting');
        // This is a new cut, even if a previous reconnect already refreshed the child.
        recover('reset', (accepted) => {
          if (accepted && rejected.current === cut) {
            rejected.current = undefined;
            wasDisconnectedRef.current = false;
            reconcileSession();
            setReconnectNonce((value) => value + 1);
          }
        });
      };
      const onTaskActivity = (event: Event) => {
        if (disposed || !subscribedTaskId || resetting) return;
        try {
          const row = JSON.parse((event as MessageEvent<string>).data) as Activity;
          const cached = queryClient.getQueryData<TaskState>(taskKey);
          if (!cached) return;
          // A turn boundary retires its mutable edge during append; inspect the old cut first.
          const refresh = detachedActivityRefresh(cached, row);
          const next = appendActivity(cached, row);
          queryClient.setQueryData<TaskState>(
            taskKey,
            next && refresh?.end !== undefined ? { ...next, revalidateEnd: refresh.end } : next,
          );
          if (!row.outgoing_change && row.cursor > cached.transportCursor)
            handleCoveredAttention(subscribedTaskId, row);
          // Keep the old placement visible until controls include the safe return.
          const returning =
            row.outgoing_change?.returned &&
            (row.outgoing_change.queue_revision ?? 0) >
              (cached.chat?.controls?.queue_revision ?? 0);
          if (refresh || returning) recover('changed');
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
          if (payload != null) receive(payload);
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
      const detachSynced = !monitorOnly && listen<StreamSynced>('stream_synced', onStreamSynced);
      const detachOutcomes =
        !monitorOnly &&
        listen('outcomes_changed', () => {
          fleetRefreshRef.current?.requestFamily('outcomes');
        });
      eventSource.addEventListener('tasks_deleted', onDeleted);
      eventSource.addEventListener('task_changed', onTaskChanged);
      eventSource.addEventListener('task_reset', onTaskReset);
      eventSource.addEventListener('task_activity', onTaskActivity);
      eventSource.addEventListener('fleet_changed', onFleetChanged);
      eventSource.addEventListener('workspace_changed', onWorkspaceChanged);
      if (!monitorOnly) eventSource.addEventListener(quotaChangedEvent, onQuotaChanged);

      return () => {
        if (detachSynced) detachSynced();
        if (detachOutcomes) detachOutcomes();
        for (const detach of detachMonitor ?? []) detach();
        monitor?.close();
        eventSource.removeEventListener('tasks_deleted', onDeleted);
        eventSource.removeEventListener('task_changed', onTaskChanged);
        eventSource.removeEventListener('task_reset', onTaskReset);
        eventSource.removeEventListener('task_activity', onTaskActivity);
        eventSource.removeEventListener('fleet_changed', onFleetChanged);
        eventSource.removeEventListener('workspace_changed', onWorkspaceChanged);
        if (!monitorOnly) eventSource.removeEventListener(quotaChangedEvent, onQuotaChanged);
        eventSource.close();
      };
    }
  }, [
    clearReconnectTimer,
    queryClient,
    reconnectNonce,
    reconnectNow,
    taskId,
    deferred,
    onReconnect,
    resumeVersion,
    monitor,
    monitorOnly,
  ]);

  // Local mutations use the same matrix and coalescing as the server's workspace event.
  const refreshWorkspace = useCallback(() => {
    setCheckoutRevision((current) => current + 1);
    fleetRefreshRef.current?.request('workspace');
    if (taskId) void onReconnect?.('changed');
  }, [onReconnect, taskId]);
  return {
    connectionState,
    grantContinuity:
      !deferred &&
      !!syncedSubscription &&
      syncedSubscription.taskId === taskId &&
      syncedSubscription.reconnectNonce === reconnectNonce &&
      syncedSubscription.resumeVersion === resumeVersion,
    reconnectNow,
    refreshWorkspace,
    checkoutRevision,
  };
}
