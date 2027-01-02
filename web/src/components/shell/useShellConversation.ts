import { useQueryClient } from '@tanstack/react-query';
import {
  useCallback,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useLocation, useParams } from 'react-router';
import { ApiError } from '../../api/client';
import { useFileAvailabilityStore } from '../../state/fileAvailabilityStore';
import type { MemoryJump } from '../../state/memoryJump';
import { visibleTranscriptEntries } from '../../state/sessionCache';
import { useProjectGroupsScope } from '../../state/useProjectGroups';
import { useRefreshSessionDetail, useSessionDetail } from '../../state/useSessionDetail';
import { useTask } from '../../state/useTask';
import { useWorkspaceVisible } from '../../state/workspaceVisibility';
import { useChatList } from '../chats/useChatList';
import type { HistoryPositions } from '../transcript/History';
import type { TranscriptPosition } from '../transcript/TranscriptView';

/** Resolve the routed task, synchronize the sidebar and retain per-conversation reading state. */
export function useShellConversation() {
  const { taskId, sessionId, projectKey } = useParams();
  const location = useLocation();
  const locationKey = location.key;
  const [leavingDeleted, setLeavingDeleted] = useState<string>();
  const visible = useWorkspaceVisible();
  // Reconcile the fallback route immediately, but wait to read it until the page is visible.
  useEffect(() => {
    if (visible && leavingDeleted && leavingDeleted !== locationKey) setLeavingDeleted(undefined);
  }, [leavingDeleted, locationKey, visible]);
  const [positions] = useState(() => new Map<string, TranscriptPosition>());
  const queryClient = useQueryClient();
  const detail = useSessionDetail(
    leavingDeleted === locationKey ? undefined : sessionId,
    sessionId ? positions.get(sessionId)?.autoFollow : undefined,
  );
  const { sessionDetail, detailNotFound, sessionDetailQuery } = detail;
  const owner = sessionDetail?.session.root_orchestrator_id;
  const id = taskId || owner;
  const memoryJumpToken = (location.state as { memoryJump?: MemoryJump } | null)?.memoryJump?.token;
  const sidebarRouteTarget = id ? `${id}:${sessionId ?? ''}:${memoryJumpToken ?? ''}` : undefined;
  const projectGroups = useProjectGroupsScope();
  const chatList = useChatList(id, sidebarRouteTarget, projectGroups);
  const { homePath } = chatList;
  const fileAvailability = useFileAvailabilityStore();
  const [grantEpoch, setGrantEpoch] = useState(() => fileAvailability.epoch);
  const [historyPositions] = useState<HistoryPositions>(() => new Map());
  const getGrantEpoch = useCallback(() => fileAvailability.epoch, [fileAvailability]);
  const timeline = useTask(
    leavingDeleted === locationKey ? undefined : id,
    !sessionId,
    !leavingDeleted || visible,
    getGrantEpoch,
    (taskId) => (historyPositions.has(taskId) ? false : undefined),
  );
  const { query: task, mounted, confirmed } = timeline;
  const snapshot = task.data;
  // Prefer the selected list entry over stale detail when reopening an archived chat.
  const selectedTask = mounted ? snapshot?.task : (chatList.selectedCard ?? snapshot?.task);
  const syncedSidebar = useRef<{ target: string; archived: boolean } | undefined>(undefined);
  const confirmedTask =
    confirmed && snapshot && snapshot.task.id === id ? snapshot.task : undefined;
  const confirmedArchived = confirmedTask ? Boolean(confirmedTask.archived) : undefined;
  const confirmedProject = confirmedTask?.project.key;
  // Sync sidebar Active/Archive mode when navigating to a conversation in the opposite view or on
  // in-place restore, while leaving manual Archive/Chats browsing and active-archive redirects alone.
  const syncSidebar = useEffectEvent(
    (
      target: string | undefined,
      isArchived: boolean | undefined,
      projectKey: string | undefined,
      jumpToken: number | undefined,
    ) => {
      if (!target) {
        syncedSidebar.current = undefined;
        return;
      }
      if (isArchived === undefined) return;
      const prev = syncedSidebar.current;
      const routeChanged = prev?.target !== target;
      const restoredInPlace = !routeChanged && prev?.archived === true && !isArchived;
      syncedSidebar.current = { target, archived: isArchived };
      if (!routeChanged && !restoredInPlace) return;
      chatList.syncView(isArchived, projectKey, routeChanged && jumpToken !== undefined);
    },
  );
  useLayoutEffect(() => {
    syncSidebar(sidebarRouteTarget, confirmedArchived, confirmedProject, memoryJumpToken);
  }, [sidebarRouteTarget, confirmedArchived, confirmedProject, memoryJumpToken]);

  const [taskGroups] = useState(() => new Map<string, Set<string>>());
  const [sessionGroups] = useState(() => new Map<string, { root: string; members: Set<string> }>());
  const taskGroupId = snapshot?.task.id;
  const taskGroupMembers = useMemo(
    () => (taskGroupId ? (taskGroups.get(taskGroupId) ?? new Set<string>()) : undefined),
    [taskGroupId, taskGroups],
  );
  const groupSessionId = sessionDetail?.session.id;
  const groupRoot = sessionDetail?.session.root_orchestrator_id;
  const sessionGroup = useMemo(
    () =>
      groupSessionId && groupRoot
        ? (sessionGroups.get(groupSessionId) ?? { root: groupRoot, members: new Set<string>() })
        : undefined,
    [groupRoot, groupSessionId, sessionGroups],
  );
  // Register each mounted view on its own lifecycle so clearing one scope cannot re-register another.
  useLayoutEffect(() => {
    if (taskGroupId && taskGroupMembers) taskGroups.set(taskGroupId, taskGroupMembers);
  }, [taskGroupId, taskGroupMembers, taskGroups]);
  useLayoutEffect(() => {
    if (groupSessionId && sessionGroup) sessionGroups.set(groupSessionId, sessionGroup);
  }, [groupSessionId, sessionGroup, sessionGroups]);
  const viewingSession = !!sessionId;
  const taskNotFound = task.error instanceof ApiError && task.error.status === 404;
  const visibleEntries = useMemo(() => visibleTranscriptEntries(sessionDetail), [sessionDetail]);
  const activeSubagents = snapshot?.task.active_count ?? 0;
  useRefreshSessionDetail(detail, snapshot, id, sessionId);
  return {
    taskId,
    sessionId,
    projectKey,
    location,
    locationKey,
    leavingDeleted,
    setLeavingDeleted,
    visible,
    positions,
    queryClient,
    detail,
    sessionDetail,
    detailNotFound,
    sessionDetailQuery,
    owner,
    id,
    projectGroups,
    chatList,
    homePath,
    fileAvailability,
    grantEpoch,
    setGrantEpoch,
    historyPositions,
    getGrantEpoch,
    task,
    timeline,
    confirmed,
    mounted,
    snapshot,
    selectedTask,
    confirmedArchived,
    confirmedProject,
    taskGroups,
    sessionGroups,
    taskGroupMembers,
    sessionGroup,
    viewingSession,
    taskNotFound,
    visibleEntries,
    activeSubagents,
  };
}
