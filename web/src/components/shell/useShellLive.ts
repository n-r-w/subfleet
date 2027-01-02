import { useCallback, useEffect, useLayoutEffect, useMemo, useState } from 'react';
import { postReload } from '../../api/client';
import { memoryKey } from '../../state/memoryQueries';
import { hasTaskAnchor } from '../../state/taskHistory';
import type { useLiveWorkspace } from '../../state/useLiveWorkspace';
import { useNotificationPreferences, useTabNotifications } from '../../state/useNotifications';
import { useOutcomes } from '../../state/useOutcomes';
import { useQuota } from '../../state/useQuota';
import { useWebStream } from '../../state/useWebStream';
import { useWorkbench } from '../../state/useWorkbench';
import { useTaskLifecycle } from '../chats/useTaskLifecycle';
import type { useShellConversation } from './useShellConversation';
import type { useShellLayout } from './useShellLayout';
import { useShellRemovals } from './useShellRemovals';
import type { useShellWorkspace } from './useShellWorkspace';
import { useWorkbenchMemory } from './useWorkbenchMemory';

/** Coordinate lifecycle, attention and stream demand with the active conversation. */
export function useShellLive(
  conversation: ReturnType<typeof useShellConversation>,
  layout: ReturnType<typeof useShellLayout>,
  workspace: ReturnType<typeof useShellWorkspace>,
  monitor: ReturnType<typeof useLiveWorkspace>,
) {
  const {
    taskId,
    sessionId,
    projectKey,
    locationKey,
    leavingDeleted,
    visible,
    positions,
    queryClient,
    detail,
    sessionDetail,
    sessionDetailQuery,
    owner,
    id,
    projectGroups,
    chatList,
    fileAvailability,
    setGrantEpoch,
    historyPositions,
    getGrantEpoch,
    task,
    timeline,
    mounted,
    snapshot,
    confirmedArchived,
    confirmedProject,
    viewingSession,
    taskNotFound,
  } = conversation;
  const { addingProject, launchPreset, setLaunchPreset, dismiss, timelineVisible } = layout;
  const { worktreeId, projectPath } = workspace;
  const { loadAround, jumpToLatest, resumeVersion, onReconnect, acceptStream } = timeline;
  const activeTaskProject =
    confirmedProject ??
    (snapshot && snapshot.task.id === id
      ? snapshot.task.project.key
      : chatList.selectedCard?.project.key);
  // Fall back to uncertain archive status while the active task detail is refetching or contradicted by the loaded list.
  const lifecycleArchived =
    task.isFetching || (confirmedArchived === false && Boolean(chatList.selectedCard?.archived))
      ? undefined
      : confirmedArchived;
  const lifecycle = useTaskLifecycle({
    chatList,
    selected: id,
    onTaskRoute: Boolean(taskId || sessionId),
    project: activeTaskProject,
    routeProjectKey: projectKey,
    selectedWorktreeId: worktreeId,
    selectedWorktreePath: projectPath,
    archived: lifecycleArchived,
    projectGroupScopeKey: projectGroups.scopeKey,
    dismiss,
    reconcileDeleted: (ids, previous) => removals.reconcileDeleted(ids, previous),
    reconcileProjectDeleted: (key, ids, previous) =>
      removals.reconcileProjectDeleted(key, ids, previous),
    onWorkspaceChanged: () => refreshWorkspace(),
  });
  const managedTask = snapshot?.task.kind === 'managed';
  const managedView =
    !!managedTask &&
    (!sessionId || (sessionDetail?.session.id === sessionId && owner === snapshot?.task.id));
  const conversationKey = managedView
    ? sessionId
      ? `session:${sessionId}`
      : id
        ? `task:${id}`
        : undefined
    : undefined;
  const activeTranscriptCovered =
    !timelineVisible || addingProject || !!launchPreset || !!lifecycle.confirmation;
  const memory = useWorkbenchMemory({
    hasSavedPosition: () =>
      sessionId ? positions.has(sessionId) : !!id && historyPositions.has(id),
    conversationKey,
    ready: managedView && (sessionId ? !!sessionDetail : mounted),
    covered: activeTranscriptCovered,
    contains: (jump) =>
      sessionId
        ? !!sessionDetail?.history.some(
            (row) => row.cursor === jump.aroundCursor && row.slot === jump.anchorSlot,
          )
        : !!snapshot?.history.rows.some((row) =>
            hasTaskAnchor(row, jump.resolvedAnchorCursor ?? jump.aroundCursor),
          ),
    around: sessionId ? detail.loadAround : loadAround,
    latest: sessionId ? detail.jumpToLatest : jumpToLatest,
  });
  // Child review can expose its own Find while the root remains covered for attention and viewed writes.
  const timelineCovered =
    activeTranscriptCovered || viewingSession || memory.searchOpen || memory.settings[0] !== null;
  const notifications = useNotificationPreferences();
  const {
    unseen,
    alertsSnapshot,
    filterUnseen,
    outcomeQuery,
    outcomeCursor,
    outcomesCut,
    awaitingOutcomesCut,
    noteCoveredAttention,
    retireCoveredAttention,
  } = useOutcomes(snapshot, { timelineCovered, keepActiveWhenHidden: notifications.enabled });
  const [initialCutsSettled, setInitialCutsSettled] = useState(false);
  const awaitingCuts = chatList.awaitingFleetCut || awaitingOutcomesCut;
  useEffect(() => {
    if (!awaitingCuts) setInitialCutsSettled(true);
  }, [awaitingCuts]);
  // Keep the deletion/monitor feed during a hidden redirect without reading its fallback chat.
  const hiddenDeletion = !!leavingDeleted && !visible;
  const streamTask = !hiddenDeletion && snapshot?.task.id === id ? id : undefined;
  const deferredStream =
    !hiddenDeletion &&
    (leavingDeleted === locationKey ||
      taskNotFound ||
      (!!sessionId && !id && !sessionDetail && !sessionDetailQuery.error) ||
      (!!id && ((!streamTask && !task.error) || (!initialCutsSettled && awaitingCuts))));
  const { connectionState, grantContinuity, reconnectNow, refreshWorkspace, checkoutRevision } =
    useWebStream({
      sessionId,
      onReconnect,
      taskId: streamTask,
      deferred: deferredStream,
      fleetCut: chatList.fleetCut,
      outcomesCut,
      timelineCovered,
      onCoveredAttention: noteCoveredAttention,
      getGrantEpoch,
      onDaemonRestart: () => {
        const epoch = fileAvailability.epoch + 1;
        fileAvailability.setEpoch(epoch);
        setGrantEpoch(epoch);
        return epoch;
      },
      onTaskSynced: (target, proof, cut) => target === streamTask && acceptStream(proof, cut),
      resumeVersion,
      onSessionReconnect: (session) => session === sessionId && detail.request('recovery'),
      onTasksDeleted: (value) => removals.onTasksDeleted(value),
      monitor,
      onMonitorRemoved: (value) => removals.onMonitorRemoved(value),
      onGrantInvalid: (value) => removals.onGrantInvalid(value),
      keepOutcomesActive: notifications.enabled,
    });
  useTabNotifications({
    enabled: notifications.enabled,
    intervalSeconds: notifications.intervalSeconds,
    alertsSnapshot,
    connectionState,
    daemonRestartCount: fileAvailability.epoch,
  });
  const { markActivityStale } = chatList;
  useLayoutEffect(() => {
    if (connectionState === 'disconnected') markActivityStale();
  }, [connectionState, markActivityStale]);
  const quota = useQuota(connectionState);
  const work = useWorkbench(
    connectionState === 'live',
    snapshot,
    (ids) => removals.reconcileDeleted(ids),
    setLaunchPreset,
  );
  const scopedUnseen = useMemo(
    () => filterUnseen(projectGroups.matches),
    [filterUnseen, projectGroups.matches],
  );
  const failures = useMemo(
    () => [...scopedUnseen.values()].filter((label) => label === 'Failed').length,
    [scopedUnseen],
  );
  const handleReloadConfig = useCallback(async () => {
    const result = await postReload();
    refreshWorkspace();
    void queryClient.invalidateQueries({ queryKey: memoryKey });
    return result;
  }, [queryClient, refreshWorkspace]);
  // Stream and command callbacks run after their reconciliation targets are mounted.
  const removals = useShellRemovals(
    conversation,
    layout,
    workspace,
    lifecycle,
    work,
    refreshWorkspace,
    retireCoveredAttention,
  );
  return {
    lifecycle,
    managedTask,
    managedView,
    memory,
    notifications,
    unseen,
    outcomeQuery,
    outcomeCursor,
    connectionState,
    grantContinuity,
    reconnectNow,
    refreshWorkspace,
    checkoutRevision,
    quota,
    work,
    scopedUnseen,
    failures,
    handleReloadConfig,
    removals,
  };
}
