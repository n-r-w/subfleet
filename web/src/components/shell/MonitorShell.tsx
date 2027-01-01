import { type QueryClient, useQueryClient } from '@tanstack/react-query';
import { Alert, Empty, Spin } from 'antd';
import {
  lazy,
  type ReactNode,
  Suspense,
  startTransition,
  useCallback,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useLocation, useNavigate, useNavigationType, useParams } from 'react-router';
import { ApiError, postReload } from '../../api/client';
import type { MonitorRemoval, WebFileResponse } from '../../api/types';
import {
  type Chat,
  type TaskCard,
  type TasksDeleted,
  type WorkspaceTarget,
  workspaceTargetKey,
} from '../../api/types';
import { useDirtyGuard } from '../../state/DirtyGuardContext';
import {
  FileAvailabilityProvider,
  useFileAvailabilityStore,
} from '../../state/fileAvailabilityStore';
import { isFileGrantQuery, purgeFileGrantQueries } from '../../state/fileQueries';
import type { MemoryJump } from '../../state/memoryJump';
import { memoryKey } from '../../state/memoryQueries';
import { type SessionDetailCache, visibleTranscriptEntries } from '../../state/sessionCache';
import {
  sessionEntryDetailFamily,
  TranscriptGrantContinuity,
  taskActivityDetailFamily,
} from '../../state/sourceFiles';
import { hasTaskAnchor, type TaskState } from '../../state/taskHistory';
import type { ThemeMode } from '../../state/theme';
import { ExternalEditorProvider } from '../../state/useExternalEditor';
import {
  isWorkspaceFileQuery,
  matchesRemovedWorkspace,
  useFileBrowser,
} from '../../state/useFileBrowser';
import { LiveWorkspaceProvider, useLiveWorkspace } from '../../state/useLiveWorkspace';
import { useNotificationPreferences, useTabNotifications } from '../../state/useNotifications';
import { useOutcomes } from '../../state/useOutcomes';
import { usePanels } from '../../state/usePanels';
import { useProjectGroupsScope } from '../../state/useProjectGroups';
import { useProjectWorkspace } from '../../state/useProjectWorkspace';
import { useQuota } from '../../state/useQuota';
import {
  projectCheckout,
  projectDestination,
  taskDestination,
  useReview,
} from '../../state/useReview';
import { useRefreshSessionDetail, useSessionDetail } from '../../state/useSessionDetail';
import { useTask } from '../../state/useTask';
import { useWebStream } from '../../state/useWebStream';
import type { LaunchPreset, Workbench } from '../../state/useWorkbench';
import { useWorkbench } from '../../state/useWorkbench';
import { useWorkspaceVisible } from '../../state/workspaceVisibility';
import type { CheckoutWork } from '../changes/ChangesPanel';
import type { TreeScope } from '../changes/ChangesToolbar';
import type { ReviewContext, ReviewDraft } from '../changes/reviewPair';
import { matchesDiffSelection, useCheckout } from '../changes/useCheckout';
import { Chats } from '../chats/Chats';
import { Launch } from '../chats/Launch';
import { LifecycleModal } from '../chats/TaskLifecycleMenu';
import { useChatList } from '../chats/useChatList';
import { type SidebarView, useTaskLifecycle } from '../chats/useTaskLifecycle';
import { SymbolBack } from '../codenav/host';
import { CenterInspectionStage, centerSurface } from '../fileviewer/CenterInspectionStage';
import { useTryCloseForegroundFind } from '../find/FindShortcutContext';
import { FindBarBoundary, FindTriggerButton } from '../find/FindTrigger';
import { ProjectDialogs } from '../projects/ProjectDialogs';
import { useStop } from '../task/Stop';
import { Inspector, Timeline } from '../task/TaskActivity';
import type { HistoryPositions } from '../transcript/History';
import type { TranscriptPosition } from '../transcript/TranscriptView';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { hasVisibleOverlayPopup } from '../ui/overlayPopup';
import { ReadIssue } from '../ui/ReadIssue';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import { BoardHeader, WORKSPACE_BOARD } from './BoardHeader';
import { Panel } from './Panel';
import { TopBar } from './TopBar';
import { useWorkbenchMemory } from './useWorkbenchMemory';

/** Delegated subagent header and transcript load only when inspecting a child session. */
const SessionHeader = lazy(() =>
  import('../sessions/SessionHeader').then(({ SessionHeader }) => ({ default: SessionHeader })),
);
const TranscriptView = lazy(() =>
  import('../transcript/TranscriptView').then(({ TranscriptView }) => ({
    default: TranscriptView,
  })),
);
/** Pending commands whose status cannot be verified. */
const operationUnavailable = 'Operation status unavailable';
/** Session header chunk fallback. */
const SESSION_HEADER_LOAD_ERROR = 'Session header could not be loaded.';
const TRANSCRIPT_LOAD_ERROR = 'Session transcript could not be loaded.';

/** The Changes inspector is not part of the default Activity entry graph. */
const ChangesPanel = lazy(() => import('../changes/ChangesPanel'));
/** The Project View and its styles load only on a project route. */
const ProjectWorkspace = lazy(() => import('../projects/ProjectWorkspace'));
/** Inline recovery title when Project View cannot load. */
const PROJECT_LOAD_ERROR = 'Project Workspace could not be loaded.';
/** The board and its CSS stay outside the cold workspace entry. */
const WorkspaceBoardOverlay = lazy(() => import('../workstages/WorkspaceBoardOverlay'));
const BOARD_LOAD_ERROR = 'The workspace board could not be loaded.';

/** The terminal emulator is only loaded for a visible Terminal tab. */
const TerminalPane = lazy(() => import('../terminal/TerminalPane'));
/** Inline recovery title when the terminal chunk fails to load. */
const TERMINAL_LOAD_ERROR = 'The terminal could not be loaded.';
/** Files downloads only when the Inspector needs it. */
const FilesPane = lazy(() =>
  import('../files/FilesPane').then(({ FilesPane }) => ({ default: FilesPane })),
);
/** Inline recovery title when the Files chunk fails. */
const FILES_LOAD_ERROR = 'Files could not be loaded.';

/** History search and find are only loaded when explicitly requested. */
const GlobalSearchOverlay = lazy(() => import('../memory/GlobalSearchOverlay'));
const ConversationFindBar = lazy(() => import('../memory/ConversationFindBar'));
const findLabel = 'Find in conversation';
const dismissLabel = 'Close';

/** Labels for the inspector destinations. */
const inspectorTabs = {
  activity: 'Activity',
  showActivity: 'Show activity',
  /** Announce the count alongside the fixed button name. */
  activeCount: (count: number) => `${count} active`,
  changes: 'Changes',
  files: 'Files',
  terminal: 'Terminal',
};

// Owns scope review and receipt state for a single session route.
function BranchHeader({
  sessionId,
  task,
  chat,
  current,
  detail,
  snapshot,
  homePath,
  work,
  onSelect,
  onBack,
  findControl,
}: {
  sessionId: string;
  task: string;
  /** Mounted managed chat used to identify stop feedback. */
  chat?: Chat;
  /** Whether the latest parent snapshot authorizes stop mutations. */
  current: boolean;
  detail?: SessionDetailCache;
  snapshot?: TaskState;
  homePath?: string;
  work: Workbench;
  onSelect: (id: string) => void;
  onBack: () => void;
  /** Full-history find for the managed branch. */
  findControl?: ReactNode;
}) {
  const stop = useStop(work, task, onSelect, chat, sessionId, current);
  const session = detail?.session;
  const parent = snapshot?.sessions.find((s) => s.id === session?.parent_session_id);
  return (
    <ChunkErrorBoundary
      errorTitle={SESSION_HEADER_LOAD_ERROR}
      navigation={<ViewHeader className="sf-detail-head" onBack={onBack} />}
    >
      <Suspense fallback={null}>
        <SessionHeader
          homePath={detail?.home_path ?? homePath}
          session={session}
          parentAgent={parent?.agent}
          parentDescription={parent?.description}
          activeWorkflow={snapshot?.workflows.find(
            (run) => run.session_id === session?.id && run.status === 'active',
          )}
          onSelectSession={onSelect}
          onBack={onBack}
          actions={chat && stop.button}
          findControl={findControl}
        />
      </Suspense>
    </ChunkErrorBoundary>
  );
}

/** The workspace may temporarily show only the center stage or the terminal. */
type FocusMode = 'none' | 'center' | 'terminal';

/** Shell theme controls supplied by the app. */
export interface MonitorShellProps {
  themeMode: ThemeMode;
  onToggleTheme: () => void;
}

/** Cancels and removes cached tool payloads belonging to a removed session. */
function purgeSessionEntryDetails(client: QueryClient, sessionId: string) {
  const filters = { queryKey: [...sessionEntryDetailFamily, sessionId] };
  void client.cancelQueries(filters);
  client.removeQueries(filters);
}

/** Hosts the combined stream and all Workbench demand consumers in one scope. */
export function MonitorShell(props: MonitorShellProps) {
  const monitor = useLiveWorkspace();
  return (
    <LiveWorkspaceProvider.Provider value={monitor}>
      <FileAvailabilityProvider>
        <WorkbenchShell {...props} monitor={monitor} />
      </FileAvailabilityProvider>
    </LiveWorkspaceProvider.Provider>
  );
}

/** Workbench layout and combined stream handlers. */
function WorkbenchShell({
  themeMode,
  onToggleTheme,
  monitor,
}: MonitorShellProps & {
  /** Page-local workspace monitor. */
  monitor: ReturnType<typeof useLiveWorkspace>;
}) {
  const { taskId, sessionId, projectKey } = useParams();
  const location = useLocation();
  const navigate = useNavigate();
  const { confirmNavigation } = useDirtyGuard();
  const locationKey = location.key;
  const navigationType = useNavigationType();
  const [leavingDeleted, setLeavingDeleted] = useState<string>();
  const visible = useWorkspaceVisible();
  // Reconcile the fallback route immediately, but wait to read it until the page is visible.
  useEffect(() => {
    if (visible && leavingDeleted && leavingDeleted !== locationKey) setLeavingDeleted(undefined);
  }, [leavingDeleted, locationKey, visible]);
  const [addingProject, setAddingProject] = useState(false);
  const [launchPreset, setLaunchPreset] = useState<LaunchPreset>();
  const panels = usePanels();
  const [focusMode, setFocusMode] = useState<FocusMode>('none');
  const terminalExpanded = panels.desktop && focusMode === 'terminal';
  const [emptiedTerminalScopes] = useState(() => new Set<string>());
  const [boardOpen, setBoardOpen] = useState(false);
  const boardButtonRef = useRef<HTMLButtonElement>(null);
  const focusBoardFrame = useCallback((frame: HTMLElement | null) => {
    frame?.focus({ preventScroll: true });
  }, []);
  const [positions] = useState(() => new Map<string, TranscriptPosition>());
  const review = useRef<HTMLElement>(null);
  const inspectorButton = useRef<HTMLButtonElement>(null);
  const queryClient = useQueryClient();
  const detail = useSessionDetail(
    leavingDeleted === locationKey ? undefined : sessionId,
    sessionId ? positions.get(sessionId)?.autoFollow : undefined,
  );
  const { sessionDetail, detailNotFound, sessionDetailQuery } = detail;
  useEffect(() => {
    if (!sessionId || !detailNotFound) return;
    purgeSessionEntryDetails(queryClient, sessionId);
  }, [detailNotFound, queryClient, sessionId]);
  const owner = sessionDetail?.session.root_orchestrator_id;
  const id = taskId || owner;
  const memoryJumpToken = (location.state as { memoryJump?: MemoryJump } | null)?.memoryJump?.token;
  const sidebarRouteTarget = id ? `${id}:${sessionId ?? ''}:${memoryJumpToken ?? ''}` : undefined;
  const worktreeId = projectKey ? projectCheckout(new URLSearchParams(location.search)) : undefined;
  const projectWorkspace = useProjectWorkspace({
    projectKey,
    worktreeId,
    exposed: !boardOpen && !terminalExpanded && !panels.overlay,
    purgeScopes: (matches) => fileBrowser.purgeScopes(matches),
    resetCheckout: () => route.selectCheckout(undefined, true),
    clearHostedReview: () => setHostedReview(undefined),
  });
  const project = projectWorkspace.project;
  const projectTarget = project ? projectWorkspace.target : undefined;
  const filesTarget = projectTarget ?? (id ? ({ kind: 'task', taskId: id } as const) : undefined);
  const fileBrowser = useFileBrowser(filesTarget);
  const [loadedPreviewPath, setLoadedPreviewPath] = useState<string>();
  const reportPreviewPath = useCallback((path?: string) => {
    setLoadedPreviewPath(path);
  }, []);
  const projectGroups = useProjectGroupsScope();
  const chatList = useChatList(id, sidebarRouteTarget, projectGroups);
  const { homePath } = chatList;
  const fileAvailability = useFileAvailabilityStore();
  const [grantEpoch, setGrantEpoch] = useState(() => fileAvailability.epoch);
  const [historyPositions] = useState<HistoryPositions>(() => new Map());
  const getGrantEpoch = useCallback(() => fileAvailability.epoch, [fileAvailability]);
  const {
    query: task,
    loading,
    loadOlder,
    loadNewer,
    loadAround,
    jumpToTop,
    jumpToLatest,
    jumpToMessage,
    historyPosition,
    seekHistory,
    historyTarget,
    setVisibleEnd,
    olderError,
    resumeVersion,
    registerFollowing,
    confirmed,
    mounted,
    readError,
    onReconnect,
    acceptStream,
  } = useTask(
    leavingDeleted === locationKey ? undefined : id,
    !sessionId,
    !leavingDeleted || visible,
    getGrantEpoch,
    (taskId) => (historyPositions.has(taskId) ? false : undefined),
  );
  const snapshot = task.data;
  const filesGitAvailable = project?.is_git ?? snapshot?.task.project.is_git ?? false;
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
  const registeredBase = projectKey
    ? projectWorkspace.selected?.path
    : snapshot?.task.origin === 'registered'
      ? snapshot.task.physical_cwd
      : undefined;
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
  const { chats, activity, overlay, dismiss } = panels;
  const projectRoute = projectKey ? { projectKey, isGit: !!project?.is_git } : undefined;
  const route = useReview(id, sessionId, projectRoute);
  const viewingSession = !!sessionId;
  const [hostedReview, setHostedReview] = useState<ReviewContext>();
  const checkoutTarget: WorkspaceTarget | undefined = project?.is_git
    ? projectTarget
    : id
      ? { kind: 'task', taskId: id, sessionId: route.worktree }
      : undefined;
  const scopeKey = checkoutTarget ? workspaceTargetKey(checkoutTarget) : '';
  const hosted =
    hostedReview && workspaceTargetKey(hostedReview.target) === scopeKey ? hostedReview : undefined;
  const inspectionKind = centerSurface(
    route,
    !!hosted,
    !!fileBrowser.previewStack.length,
    !!checkoutTarget,
  );
  const centerStageActive = inspectionKind !== undefined;
  const centerExposed = !boardOpen && !overlay && focusMode !== 'terminal';
  const timelineVisible = centerExposed && !centerStageActive;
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
    archived: lifecycleArchived,
    projectGroupScopeKey: projectGroups.scopeKey,
    dismiss,
    reconcileDeleted,
    reconcileProjectDeleted,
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
  const taskNotFound = task.error instanceof ApiError && task.error.status === 404;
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
      onTasksDeleted,
      monitor,
      onMonitorRemoved,
      onGrantInvalid,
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
  const visibleEntries = useMemo(() => visibleTranscriptEntries(sessionDetail), [sessionDetail]);
  const work = useWorkbench(
    connectionState === 'live',
    snapshot,
    reconcileDeleted,
    setLaunchPreset,
  );
  const activeSubagents = snapshot?.task.active_count ?? 0;
  const closeOverlay = overlay === 'Chats' ? chats.close : activity.close;
  const removedPositions = useRef(new Set<string>());
  // The list and selected route can still expose stale IDs until a hidden tab refreshes.
  const unpairedStreamDeletes = useRef(new Map<string, 'fleet' | 'monitor'>());

  // A confirmed deletion has the same effects regardless of its source.
  function reconcileDeleted(
    ids: string[],
    previous?: SidebarView,
    {
      refresh = true,
    }: {
      /** Refreshes inventory after local deletion. */
      refresh?: boolean;
    } = {},
  ) {
    if (!ids.length) return;
    retireCoveredAttention(ids);
    const deleted = new Set(ids);
    if (id && deleted.has(id)) {
      setLeavingDeleted(locationKey);
      lifecycle.redirectRemoved(ids, previous);
    }
    work.purgeTasks(ids);
    const matchesFiles = (key: string) =>
      ids.some((task_id) => matchesRemovedWorkspace(key, { kind: 'task', task_id }));
    fileBrowser.purgeScopes(matchesFiles);
    const sessions = new Set<string>(ids);
    if (sessionId && id && deleted.has(id)) sessions.add(sessionId);
    for (const task of ids) {
      const cached = queryClient.getQueryData<TaskState>(['task', task]);
      for (const session of cached?.sessions ?? []) sessions.add(session.id);
      for (const row of cached?.timeline ?? []) {
        const chat = row.chat;
        for (const link of chat?.file_links ?? []) fileAvailability.invalidate(link.token);
        for (const links of Object.values(chat?.tool_arg_links ?? {})) {
          for (const link of links) fileAvailability.invalidate(link.token);
        }
      }
      historyPositions.delete(task);
      taskGroups.delete(task);
    }
    for (const [key, group] of sessionGroups) {
      if (sessions.has(key) || deleted.has(group.root)) sessionGroups.delete(key);
    }
    const sessionQueries = queryClient.getQueriesData<SessionDetailCache>({
      queryKey: ['sessionDetail'],
    });
    for (const [[, key], cached] of sessionQueries) {
      if (typeof key === 'string' && cached && deleted.has(cached.session.root_orchestrator_id)) {
        sessions.add(key);
        for (const entry of visibleTranscriptEntries(cached)) {
          for (const link of entry.file_links ?? []) fileAvailability.invalidate(link.token);
          for (const arg of entry.tool_args ?? []) {
            for (const link of arg.file_links ?? []) fileAvailability.invalidate(link.token);
          }
        }
      }
    }
    const predicate = ({
      queryKey,
      meta,
    }: {
      queryKey: readonly unknown[];
      meta?: Record<string, unknown>;
    }) => {
      const [family, key] = queryKey;
      if (family === taskActivityDetailFamily[0] || family === sessionEntryDetailFamily[0])
        return (
          (typeof meta?.taskId === 'string' && deleted.has(meta.taskId)) ||
          (family === sessionEntryDetailFamily[0] && typeof key === 'string' && sessions.has(key))
        );
      return (
        typeof key === 'string' &&
        (family === 'sessionDetail' || family === 'sessionPage'
          ? sessions.has(key)
          : family === 'task' || family === 'taskPage' || family === 'stopScope'
            ? deleted.has(key)
            : isWorkspaceFileQuery(queryKey, matchesFiles))
      );
    };
    void queryClient.cancelQueries({ predicate });
    queryClient.removeQueries({ predicate });
    for (const session of sessions) {
      positions.delete(session);
      if (session === sessionId) removedPositions.current.add(session);
    }
    if (refresh) lifecycle.refresh();
  }
  // Registry-only deletions have no task-deletion event to reconcile.
  function reconcileProjectDeleted(key: string, ids: string[], previous: SidebarView) {
    const selected = id && snapshot?.task.project.key === key ? id : undefined;
    reconcileDeleted(selected && !ids.includes(selected) ? [...ids, selected] : ids, previous);
    projectWorkspace.purgeProject(key);
    refreshWorkspace();
  }
  // Pair the two stream deliveries without repeating journal, navigation, or cache cleanup.
  function reconcileStreamDeleted(ids: string[], source: 'fleet' | 'monitor') {
    const pending = unpairedStreamDeletes.current;
    const fresh = [...new Set(ids)].filter((taskId) => {
      const earlier = pending.get(taskId);
      if (earlier && earlier !== source) pending.delete(taskId);
      return !earlier;
    });
    if (!fresh.length) return;
    if (source === 'monitor' && !hasTrackedTask(fresh)) return;
    for (const taskId of fresh) pending.set(taskId, source);
    reconcileDeleted(fresh, undefined, { refresh: false });
  }

  // Monitor frames may describe owners the full Workbench has never opened or listed.
  function hasTrackedTask(ids: string[]) {
    const deleted = new Set(ids);
    if ((id && deleted.has(id)) || (snapshot && deleted.has(snapshot.task.id))) return true;
    if (ids.some((taskId) => work.tracksTask(taskId))) return true;
    return queryClient
      .getQueryCache()
      .findAll()
      .some(({ queryKey, state }) => {
        const [family, key] = queryKey;
        if (family === 'tasks') {
          const list = state.data as typeof chatList.list.data;
          return list?.pages.some((page) => page.tasks.some(({ task }) => deleted.has(task.id)));
        }
        if (family === 'sessionDetail') {
          const cached = state.data as SessionDetailCache | undefined;
          return !!cached && deleted.has(cached.session.root_orchestrator_id);
        }
        return (
          ((family === 'task' || family === 'taskPage' || family === 'stopScope') &&
            typeof key === 'string' &&
            deleted.has(key)) ||
          isWorkspaceFileQuery(queryKey, (key) =>
            ids.some((task_id) => matchesRemovedWorkspace(key, { kind: 'task', task_id })),
          )
        );
      });
  }

  // Fleet deletion also clears recovery state that has not finished loading locally.
  function onTasksDeleted(event: TasksDeleted) {
    reconcileStreamDeleted(event.task_ids, 'fleet');
  }
  // Clear navigation and cached replacement grants outside the token-keyed purge.
  function onGrantInvalid(token: string) {
    fileAvailability.invalidate(token);
    fileBrowser.purgeToken(token);
    const filters = {
      predicate: ({
        queryKey,
        state,
      }: {
        queryKey: readonly unknown[];
        state: { data: unknown };
      }) =>
        !isFileGrantQuery(queryKey, token) &&
        (queryKey[0] === 'browserFile' ||
          queryKey[0] === 'webFile' ||
          queryKey[0] === 'fileLocation') &&
        (state.data as { token?: string } | undefined)?.token === token,
    };
    const queries = queryClient.getQueryCache().findAll(filters);
    if (
      queries.some((query) => query.getObserversCount() > 0 && query.queryKey[0] === 'fileLocation')
    )
      route.closeFiles();
    if (
      queries.some((query) => query.getObserversCount() > 0 && query.queryKey[0] === 'browserFile')
    )
      fileBrowser.close();
    void queryClient.cancelQueries(filters);
    queryClient.removeQueries(filters);
  }
  // Cancel in-flight reads before dropping their owner-scoped cache entries.
  function purgeScopedQueries(matches: (key: string) => boolean) {
    const filters = {
      predicate: ({ queryKey }: { queryKey: readonly unknown[] }) =>
        isWorkspaceFileQuery(queryKey, matches),
    };
    void queryClient.cancelQueries(filters);
    queryClient.removeQueries(filters);
  }

  // Apply committed ownership changes to mounted state and to inactive cache entries.
  function onMonitorRemoved(items: MonitorRemoval[]) {
    const revoked = new Set<string>();
    for (const [queryKey, file] of queryClient.getQueriesData<WebFileResponse>({
      predicate: ({ queryKey }) => queryKey[0] === 'webFile' || queryKey[0] === 'browserFile',
    })) {
      if (
        file &&
        isWorkspaceFileQuery(
          queryKey,
          (key) => items.some((item) => matchesRemovedWorkspace(key, item)),
          file.origin,
        )
      )
        revoked.add(file.token);
    }
    for (const token of revoked) {
      onGrantInvalid(token);
      purgeFileGrantQueries(queryClient, token);
    }
    const deletedTaskIds: string[] = [];
    for (const item of items) {
      const { project_key, worktree_id, task_id, session_id } = item;
      if (item.kind === 'project' && project_key) projectWorkspace.purgeProject(project_key);
      else if (item.kind === 'checkout' && project_key && worktree_id) {
        projectWorkspace.purgeCheckout(project_key, worktree_id);
        // Task Files use the task's own recorded checkout, not the review session selector.
        const aliases = new Set(
          queryClient
            .getQueriesData<TaskState>({ queryKey: ['task'] })
            .flatMap(([, state]) =>
              state?.task.project.key === project_key && state.task.worktree?.id === worktree_id
                ? [workspaceTargetKey({ kind: 'task', taskId: state.task.id })]
                : [],
            ),
        );
        const matches = (key: string) => aliases.has(key);
        fileBrowser.purgeScopes(matches);
        purgeScopedQueries(matches);
        if (hostedReview && aliases.has(workspaceTargetKey(hostedReview.target)))
          setHostedReview(undefined);
        if (
          route.diffSelection &&
          checkoutTarget &&
          aliases.has(workspaceTargetKey(checkoutTarget))
        )
          route.closeDiff();
      } else if (item.kind === 'task' && task_id) {
        if (hostedReview?.target.kind === 'task' && hostedReview.target.taskId === task_id)
          setHostedReview(undefined);
        deletedTaskIds.push(task_id);
      } else if (item.kind === 'member' && session_id) {
        purgeSessionEntryDetails(queryClient, session_id);
        const matches = (key: string) => matchesRemovedWorkspace(key, item);
        purgeScopedQueries(matches);
        if (hostedReview && matches(workspaceTargetKey(hostedReview.target)))
          setHostedReview(undefined);
        if (checkoutTarget && matches(workspaceTargetKey(checkoutTarget)))
          route.selectWorktree(undefined);
      }
    }
    reconcileStreamDeleted(deletedTaskIds, 'monitor');
  }
  // Transcript cleanup saves its last position on unmount; that final write is also discarded.
  useLayoutEffect(() => {
    for (const session of removedPositions.current) {
      if (session === sessionId) continue;
      positions.delete(session);
      removedPositions.current.delete(session);
    }
  }, [positions, sessionId]);
  const reconcileMissing = useEffectEvent((missing: string) => reconcileDeleted([missing]));
  useEffect(() => {
    if (id && taskNotFound) reconcileMissing(id);
  }, [id, taskNotFound]);
  const scopedUnseen = useMemo(
    () => filterUnseen(projectGroups.matches),
    [filterUnseen, projectGroups.matches],
  );
  const failures = useMemo(
    () => [...scopedUnseen.values()].filter((label) => label === 'Failed').length,
    [scopedUnseen],
  );
  const inspectorCovered = boardOpen || overlay === 'Chats' || focusMode === 'center';
  const filesExposed = activity.visible && !inspectorCovered;
  const canFocusCenter =
    panels.desktop && (focusMode === 'center' || chats.visible || activity.visible);
  const clearTransient = useEffectEvent(() => {
    setHostedReview(undefined);
    fileBrowser.close();
    if (centerStageActive && (route.path || route.files.length) && !panels.desktop) dismiss(true);
  });
  const previousLocation = useRef(locationKey);
  useLayoutEffect(() => {
    if (previousLocation.current !== locationKey && navigationType === 'POP') clearTransient();
    previousLocation.current = locationKey;
  }, [locationKey, navigationType]);
  const findControl = memory.openFind && (
    <FindTriggerButton
      ref={memory.findFocus.triggerRef}
      label={findLabel}
      pressed={memory.findOpen}
      onClick={(event) => memory.openFind?.(event.currentTarget)}
    />
  );
  const findBar = memory.findOpen && (
    <FindBarBoundary open={memory.findOpen} onClose={memory.closeFind}>
      <ConversationFindBar
        key={memory.conversationKey}
        field={memory.findFocus.fieldRef}
        landing={memory.landing.jump}
        taskId={id}
        sessionId={sessionId}
        query={memory.findQuery}
        selected={memory.findSelected}
        onQueryChange={memory.setFindQuery}
        onSelectedChange={memory.setFindSelected}
        ownerId={memory.findOwnerId}
        isForegroundOwner={memory.findForegroundOwner}
        onMatch={memory.selectMatch}
        onClose={memory.closeFind}
      />
    </FindBarBoundary>
  );
  const previewPath =
    route.files.length > 0 || fileBrowser.previewStack.length > 0 ? loadedPreviewPath : undefined;
  const [fileScopes, setFileScopes] = useState<Record<string, TreeScope>>({});
  const terminalTarget: WorkspaceTarget | undefined =
    projectTarget ?? (snapshot ? { kind: 'task', taskId: snapshot.task.id, sessionId } : undefined);
  const terminalKey = terminalTarget && workspaceTargetKey(terminalTarget);
  const previousTerminal = useRef(terminalKey);
  useLayoutEffect(() => {
    const targetChanged = previousTerminal.current !== terminalKey;
    previousTerminal.current = terminalKey;
    if (
      focusMode === 'terminal' &&
      (!panels.desktop || route.panel !== 'terminal' || targetChanged)
    )
      setFocusMode('none');
    if (
      focusMode === 'center' &&
      (!panels.desktop || !inspectionKind || inspectionKind === 'hosted')
    )
      setFocusMode('none');
  }, [focusMode, panels.desktop, route.panel, terminalKey, inspectionKind]);
  const linkedRoot = projectKey ? !!worktreeId : snapshot?.task.worktree?.is_linked;
  const scope = fileScopes[scopeKey] ?? {};
  const [checkoutWork, setCheckoutWork] = useState(() => new Map<string, CheckoutWork>());
  const [reviewDrafts, setReviewDrafts] = useState(() => new Map<string, ReviewDraft>());
  useLayoutEffect(() => {
    setHostedReview((open) =>
      open && workspaceTargetKey(open.target) === scopeKey ? open : undefined,
    );
  }, [scopeKey]);
  const listBase = route.diffBase ?? scope.base;
  const checkout = useCheckout(
    project || snapshot ? checkoutTarget : undefined,
    snapshot,
    !boardOpen &&
      focusMode !== 'terminal' &&
      ((activity.visible && route.panel === 'changes' && overlay !== 'Chats') ||
        (!!route.path && centerExposed)),
    outcomeCursor,
    { base: listBase, commit: route.diffCommit ?? scope.commit },
    checkoutRevision,
  );

  const browserPreview =
    filesTarget && fileBrowser.previewStack.length > 0
      ? {
          target: filesTarget,
          stack: fileBrowser.previewStack,
          positions: fileBrowser.previewPositions,
          onBack: fileBrowser.back,
          onClose: fileBrowser.close,
          onOpenNested: fileBrowser.openNested,
        }
      : undefined;
  function showInFiles(path: string, openFromDiff: boolean) {
    const run = () => {
      if (openFromDiff) {
        // Open the file in FileViewer first, then reveal it in Project Files so pendingReveal and selection survive open's reset.
        const name = path.split('/').at(-1) || path;
        fileBrowser.open('project', path, name);
        fileBrowser.revealProjectFile(path);
        setFocusMode('none');
        route.closeDiff('files');
        if (panels.desktop) activity.open();
        else dismiss(true);
        return;
      }
      fileBrowser.revealProjectFile(path);
      route.tab('files');
      activity.open();
    };
    if (openFromDiff) confirmNavigation(run);
    else run();
  }

  const diff = checkoutTarget
    ? {
        target: checkoutTarget,
        checkout,
        linkedRoot,
        theme: themeMode,
        uncommitted: scope.uncommitted,
        search: scope.search,
        listBase,
        onShowInFiles: (path: string) => showInFiles(path, true),
      }
    : undefined;

  const symbolBack = useRef<(() => void) | null>(null);
  const inspection = (
    <SymbolBack.Provider value={symbolBack}>
      <CenterInspectionStage
        review={route}
        taskId={id}
        sessionId={sessionId}
        gitFilesTarget={filesGitAvailable ? filesTarget : undefined}
        registeredBase={registeredBase}
        onLoadedPath={reportPreviewPath}
        browser={browserPreview}
        diff={diff}
        exposed={centerExposed}
        focusExpanded={focusMode === 'center'}
        canToggleFocus={canFocusCenter}
        onToggleFocus={() => setFocusMode(focusMode === 'center' ? 'none' : 'center')}
        hosted={
          hosted && {
            context: hosted,
            drafts: reviewDrafts,
            updateDraft: (key, update) =>
              setReviewDrafts((previous) => new Map(previous).set(key, update(previous.get(key)))),
            close: () => setHostedReview(undefined),
          }
        }
      />
    </SymbolBack.Provider>
  );

  const closeFileBrowser = useRef(fileBrowser.close);
  useLayoutEffect(() => {
    closeFileBrowser.current = fileBrowser.close;
  }, [fileBrowser.close]);
  const clearLocalInspection = useCallback(() => {
    setHostedReview(undefined);
    closeFileBrowser.current();
  }, []);

  // Only deliberate sidebar navigation opens a closed desktop Inspector.
  const selectProject = useCallback(
    (next: TaskCard['project']) => {
      const run = () => {
        if (next.key !== projectKey) {
          clearLocalInspection();
          void navigate(
            projectDestination({ projectKey: next.key, isGit: next.is_git }, location.search),
          );
        }
        if (activity.fixed) activity.open();
        else dismiss();
      };
      if (next.key !== projectKey) confirmNavigation(run);
      else run();
    },
    [
      activity,
      clearLocalInspection,
      confirmNavigation,
      dismiss,
      location.search,
      navigate,
      projectKey,
    ],
  );

  function openBrowserFile(scope: 'project' | 'host', path: string, name: string) {
    confirmNavigation(() => {
      // The browser projects only the stack belonging to the current workspace target.
      const entry = fileBrowser.previewStack[0];
      const toggling = entry?.kind === 'browser' && entry.path === path && entry.scope === scope;
      clearLocalInspection();
      route.clearInspection();
      if (!panels.desktop) dismiss(true);
      if (toggling) fileBrowser.clearProjectSelection();
      else fileBrowser.open(scope, path, name);
    });
  }

  function openTranscriptFile(request: Parameters<typeof route.openFile>[0]) {
    confirmNavigation(() => {
      clearLocalInspection();
      fileBrowser.clearProjectSelection();
      if (!panels.desktop) dismiss(true);
      route.openFile(request);
    });
  }

  const selectSessionRoute = route.select;
  const handleSelectSession = useCallback(
    (target: string) => {
      confirmNavigation(() => {
        clearLocalInspection();
        dismiss();
        selectSessionRoute(target);
      });
    },
    [clearLocalInspection, confirmNavigation, dismiss, selectSessionRoute],
  );
  useRefreshSessionDetail(detail, snapshot, id, sessionId);

  const returnFocus = useRef<Element | null>(null);
  useLayoutEffect(() => {
    if (viewingSession) {
      returnFocus.current ??= document.activeElement;
      if (sessionId || !review.current?.contains(document.activeElement))
        review.current?.focus({ preventScroll: true });
    } else if (returnFocus.current) {
      const previous = returnFocus.current;
      returnFocus.current = null;
      if (previous instanceof HTMLElement) previous.focus({ preventScroll: true });
      if (document.activeElement === document.body)
        inspectorButton.current?.focus({ preventScroll: true });
    }
  }, [viewingSession, sessionId]);
  // Navigation uncovers the destination without restoring the previous review's focus.
  const uncoverSelection = useCallback(() => {
    returnFocus.current = null;
    clearLocalInspection();
    setFocusMode('none');
    dismiss();
    startTransition(() => setBoardOpen(false));
  }, [clearLocalInspection, dismiss]);

  const closeBoard = useCallback(() => {
    setBoardOpen(false);
    boardButtonRef.current?.focus({ preventScroll: true });
  }, []);

  const tryCloseForegroundFind = useTryCloseForegroundFind();
  const handleEscape = useEffectEvent((event: KeyboardEvent) => {
    if (
      event.key !== 'Escape' ||
      event.defaultPrevented ||
      event.isComposing ||
      hasVisibleOverlayPopup()
    ) {
      return;
    }
    if (boardOpen) {
      event.preventDefault();
      closeBoard();
      return;
    }
    if (overlay) {
      event.preventDefault();
      closeOverlay();
      return;
    }
    if (tryCloseForegroundFind(event)) return;
    if (
      event.target instanceof HTMLElement &&
      (event.target.isContentEditable ||
        event.target.closest('input, textarea, .sf-terminal-viewport'))
    ) {
      return;
    }
    if (focusMode === 'terminal') return;
    if (focusMode === 'center') setFocusMode('none');
    else if (symbolBack.current) symbolBack.current();
    else if (inspectionKind === 'hosted') setHostedReview(undefined);
    else if (inspectionKind === 'link') confirmNavigation(() => route.back());
    else if (inspectionKind === 'browser') confirmNavigation(() => fileBrowser.back());
    else if (inspectionKind === 'diff') confirmNavigation(() => route.closeDiff());
    else if (viewingSession) confirmNavigation(() => route.close());
  });
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => handleEscape(event);
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);
  // A transient read failure revokes mutation permission, not the mounted branch's feedback.
  const branchChat =
    mounted &&
    !taskNotFound &&
    snapshot?.task.kind === 'managed' &&
    !snapshot.task.archived &&
    owner === snapshot.task.id &&
    !detailNotFound
      ? snapshot.chat
      : undefined;
  const sessionErrorMessage = sessionDetailQuery.error?.message;
  const wrongOwner = taskId && owner && taskId !== owner;
  const renderDetailPane = () => {
    if (wrongOwner) return <Alert type="error" title="Session belongs to a different chat" />;
    if (detailNotFound) {
      return (
        <div className="sf-empty-pad">
          <Alert
            type="warning"
            showIcon
            title="Session not found or unavailable"
            description="Choose another session or project from the navigation panel."
          />
        </div>
      );
    }

    if (sessionDetailQuery.isLoading) {
      return (
        <div className="sf-center-pad">
          <Spin size="large" />
        </div>
      );
    }

    if (sessionErrorMessage && !sessionDetail) {
      return (
        <div className="sf-empty-pad">
          <Alert
            type="error"
            showIcon
            title="Failed to load session"
            description={sessionErrorMessage}
          />
        </div>
      );
    }

    if (!sessionDetail) {
      return null;
    }

    return (
      <>
        <ReadIssue query={sessionDetailQuery} />

        <ChunkErrorBoundary key={`transcript:${sessionId}`} errorTitle={TRANSCRIPT_LOAD_ERROR}>
          <Suspense fallback={<ChunkLoading />}>
            <TranscriptView
              key={sessionId}
              positions={positions}
              covered={!timelineVisible}
              onOpenFile={openTranscriptFile}
              onSelect={handleSelectSession}
              history={sessionDetail.history}
              sessionId={sessionDetail.session.id}
              taskId={sessionDetail.session.root_orchestrator_id}
              grantEpoch={grantEpoch}
              toolRevisions={sessionDetail.toolRevisions}
              placementResetGen={sessionDetail.placementResetGen}
              memoryRef={sessionDetail.session.memory_ref}
              sessionActive={sessionDetail.session.status === 'running'}
              expandedMembers={sessionGroup?.members}
              entries={visibleEntries}
              activeTurn={sessionDetail.active_turn}
              pages={{
                before: sessionDetail.has_before,
                after: sessionDetail.has_after,
                busy: detail.paging,
                older: async () => {
                  await detail.loadOlder();
                },
                newer: async () => {
                  await detail.loadNewer();
                },
                top: detail.jumpToTop,
                latest: detail.jumpToLatest,
              }}
              pagingError={detail.pagingError}
              historyPosition={detail.historyPosition}
              seekHistory={detail.seekHistory}
              historyTarget={detail.historyTarget}
              memoryLanding={memory.landing}
              find={findBar}
              notice={memory.notice}
              setViewport={detail.setViewport}
              registerFollowing={detail.registerFollowing}
              sessions={snapshot?.sessions}
              subagentRoles={sessionDetail.subagent_roles}
            />
          </Suspense>
        </ChunkErrorBoundary>
      </>
    );
  };

  const handleReloadConfig = useCallback(async () => {
    const result = await postReload();
    refreshWorkspace();
    void queryClient.invalidateQueries({ queryKey: memoryKey });
    return result;
  }, [queryClient, refreshWorkspace]);
  const handleRestoreWidth = useCallback(() => setFocusMode('none'), []);
  const handleToggleBoard = useCallback(() => {
    if (boardOpen) {
      closeBoard();
      return;
    }
    setBoardOpen(true);
  }, [boardOpen, closeBoard]);
  const topBarNavigation = useMemo(
    () => ({
      chats,
      activity,
      inspectorButton,
      unseen: scopedUnseen.size,
      failures,
      active: activeSubagents,
      projectGit: projectRoute?.isGit,
      restoreWidth: focusMode !== 'none' ? handleRestoreWidth : undefined,
    }),
    [
      activeSubagents,
      activity,
      chats,
      failures,
      focusMode,
      handleRestoreWidth,
      projectRoute?.isGit,
      scopedUnseen.size,
    ],
  );
  const handleSelectActivityTask = useCallback(
    (taskId: string, targetProjectKey: string) => {
      confirmNavigation(() => {
        uncoverSelection();
        chatList.revealProject(targetProjectKey);
        void navigate(taskDestination(taskId, location.search));
      });
    },
    [chatList, confirmNavigation, location.search, navigate, uncoverSelection],
  );
  const handleSelectChat = useCallback(() => {
    clearLocalInspection();
    setFocusMode('none');
    dismiss();
  }, [clearLocalInspection, dismiss]);
  const openSettings = memory.settings[1];
  const handleOpenGroupSettings = useCallback(() => openSettings('groups'), [openSettings]);
  const handleOpenAddProject = useCallback(() => setAddingProject(true), []);
  const handleOpenProjectSettings = useCallback(
    (project: TaskCard['project']) =>
      confirmNavigation(() => {
        clearLocalInspection();
        dismiss();
        void navigate(
          projectDestination({ projectKey: project.key, isGit: project.is_git }, location.search, {
            checkout: project.key === projectKey ? worktreeId : undefined,
          }),
        );
      }),
    [
      confirmNavigation,
      clearLocalInspection,
      dismiss,
      location.search,
      projectKey,
      worktreeId,
      navigate,
    ],
  );
  const openGlobalSearch = memory.openSearch;
  const handleSearchProject = useMemo(
    () =>
      openGlobalSearch
        ? (project: TaskCard['project'], trigger: HTMLElement | null) => {
            openGlobalSearch(trigger, {
              key: project.key,
              name: project.name,
              path: project.path,
            });
          }
        : undefined,
    [openGlobalSearch],
  );
  const handleSelectInspectorSession = useCallback(
    (target: string) => {
      if (target === sessionId) {
        confirmNavigation(() => {
          clearLocalInspection();
          dismiss();
          route.close();
        });
        return;
      }
      handleSelectSession(target);
    },
    [clearLocalInspection, confirmNavigation, dismiss, handleSelectSession, route, sessionId],
  );

  const shell = (
    <div className="sf-app-shell">
      <LifecycleModal lifecycle={lifecycle} homePath={homePath} />
      <ProjectDialogs
        open={addingProject}
        activeGroupIds={projectGroups.realGroupIds}
        onManageGroups={handleOpenGroupSettings}
        onClose={() => setAddingProject(false)}
        onAdded={(project) => {
          chatList.revealProject(project.key);
          refreshWorkspace();
          setAddingProject(false);
        }}
      />
      <TopBar
        connectionState={connectionState}
        activity={chatList.activity}
        quota={quota}
        projectGroups={projectGroups}
        selectedTaskId={id}
        onSelectActivityTask={handleSelectActivityTask}
        themeMode={themeMode}
        onToggleTheme={onToggleTheme}
        onReloadConfig={handleReloadConfig}
        onSearch={openGlobalSearch}
        settings={memory.settings}
        onReconnect={reconnectNow}
        navigation={topBarNavigation}
        sending={work.sending}
        notifications={notifications}
        boardOpen={boardOpen}
        boardButtonRef={boardButtonRef}
        onToggleBoard={handleToggleBoard}
      />
      {memory.searchOpen && (
        <ChunkErrorBoundary
          errorTitle="Search could not be loaded."
          navigation={
            <IconButton label={dismissLabel} icon="×" onClick={() => memory.closeSearch()} />
          }
        >
          <Suspense fallback={null}>
            <GlobalSearchOverlay
              taskId={managedTask ? id : undefined}
              sessionId={managedView ? sessionId : undefined}
              currentProject={
                snapshot?.task.project && !snapshot.task.project.memory_excluded
                  ? {
                      key: snapshot.task.project.key,
                      name: snapshot.task.project.name,
                      path: snapshot.task.project.path,
                      memoryExcluded: false,
                    }
                  : undefined
              }
              initialProject={memory.searchProject}
              activeGroups={projectGroups.selected}
              groupScopeLabel={projectGroups.scopeLabel}
              fullGroupScopeLabel={projectGroups.fullScopeLabel}
              projects={chatList.first?.projects.map((project) => ({
                key: project.key,
                name: project.name,
                path: project.path,
                memoryExcluded: project.memory_excluded,
              }))}
              homePath={homePath}
              onSelect={() => {
                dismiss();
                memory.closeSearch(false);
                uncoverSelection();
              }}
              onClose={() => memory.closeSearch()}
              onDiagnostics={memory.diagnostics}
            />
          </Suspense>
        </ChunkErrorBoundary>
      )}
      <div className="sf-work" ref={panels.container} data-focus={focusMode}>
        {overlay && (
          <button
            type="button"
            aria-label="Dismiss panel"
            className="sf-shade"
            inert={boardOpen}
            onClick={closeOverlay}
          />
        )}
        <Panel panel={chats} inert={boardOpen || overlay === 'Activity' || focusMode !== 'none'}>
          {work.receiptIssue && (
            <ReadIssue
              query={work.receiptIssue}
              disabled={!work.live}
              label={operationUnavailable}
            />
          )}
          <Chats
            exposed={chats.visible && !boardOpen && overlay !== 'Activity' && focusMode === 'none'}
            chatList={chatList}
            projectGroups={projectGroups}
            lifecycle={lifecycle}
            selected={id}
            selectedProject={projectKey}
            onSelect={handleSelectChat}
            onSelectProject={selectProject}
            onNewChat={work.live ? work.setLaunchPreset : undefined}
            onOpenAddProject={handleOpenAddProject}
            onOpenProjectSettings={handleOpenProjectSettings}
            onSearchProject={handleSearchProject}
            unseen={unseen}
            outcomeQuery={outcomeQuery}
          />
          <Launch
            homePath={homePath}
            work={work}
            preset={launchPreset}
            dismiss={dismiss}
            showNotice={!chatList.archived}
            projectSearch={projectKey ? location.search : undefined}
          />
        </Panel>
        <main inert={!centerExposed || lifecycle.deletingActiveOwner}>
          <section
            className="sf-task"
            inert={viewingSession || (!projectKey && centerStageActive)}
            key={id}
          >
            {readError && <ReadIssue query={{ ...task, error: readError }} />}
            {projectKey ? (
              <ChunkErrorBoundary key={projectKey} errorTitle={PROJECT_LOAD_ERROR}>
                <Suspense fallback={<ChunkLoading />}>
                  <ProjectWorkspace
                    workspace={projectWorkspace}
                    review={route}
                    preview={centerStageActive ? inspection : undefined}
                    headerCovered={focusMode === 'center'}
                    homePath={homePath}
                    onLaunch={work.live ? work.setLaunchPreset : undefined}
                    onManageGroups={handleOpenGroupSettings}
                    onWorkspaceChanged={refreshWorkspace}
                    onSelectCheckout={(next) => {
                      if (next === route.checkout) return;
                      confirmNavigation(() => {
                        clearLocalInspection();
                        route.selectCheckout(next);
                      });
                    }}
                  />
                </Suspense>
              </ChunkErrorBoundary>
            ) : !id ? (
              <div className="sf-center-pad">
                <Empty description="Choose a chat to inspect its activity" />
              </div>
            ) : selectedTask && (snapshot || task.isLoading) ? (
              <Timeline
                task={selectedTask}
                visible={timelineVisible && !viewingSession}
                homePath={homePath}
                snapshot={snapshot}
                work={work}
                lifecycle={lifecycle}
                positions={historyPositions}
                expandedMembers={taskGroupMembers}
                onFile={openTranscriptFile}
                current={confirmed}
                mounted={mounted}
                onSelect={handleSelectSession}
                busy={loading}
                loadOlder={loadOlder}
                loadNewer={loadNewer}
                jumpToTop={jumpToTop}
                jumpToLatest={jumpToLatest}
                jumpToMessage={jumpToMessage}
                historyPosition={historyPosition}
                seekHistory={seekHistory}
                historyTarget={historyTarget}
                memoryLanding={sessionId ? undefined : memory.landing}
                find={sessionId ? undefined : findBar}
                notice={sessionId ? undefined : memory.notice}
                findControl={sessionId ? undefined : findControl}
                pagingError={olderError}
                setVisibleEnd={setVisibleEnd}
                registerFollowing={registerFollowing}
              />
            ) : task.isLoading ? (
              <Spin />
            ) : null}
          </section>
          {viewingSession && (
            <section
              aria-label="Session detail"
              ref={review}
              tabIndex={-1}
              className="sf-review"
              inert={centerStageActive}
            >
              <BranchHeader
                key={sessionId}
                sessionId={sessionId}
                task={id ?? ''}
                chat={wrongOwner ? undefined : branchChat}
                current={confirmed}
                detail={detailNotFound || wrongOwner ? undefined : sessionDetail}
                snapshot={snapshot}
                homePath={homePath}
                work={work}
                onSelect={handleSelectSession}
                onBack={route.back}
                findControl={findControl}
              />
              {renderDetailPane()}
            </section>
          )}
          {!projectKey && inspection}
        </main>
        <Panel
          panel={activity}
          inert={inspectorCovered}
          expanded={terminalExpanded}
          title={
            (snapshot || project) && (
              <span className="sf-tabs">
                {!projectKey && (
                  <button
                    type="button"
                    aria-label={inspectorTabs.showActivity}
                    aria-description={
                      activeSubagents > 0 ? inspectorTabs.activeCount(activeSubagents) : undefined
                    }
                    aria-pressed={route.panel === 'activity'}
                    className="sf-workbench-tab"
                    onClick={() => route.tab('activity')}
                  >
                    {inspectorTabs.activity}
                    {activeSubagents > 0 && <span className="sf-count">{activeSubagents}</span>}
                  </button>
                )}
                {(!projectKey || project?.is_git) && (
                  <button
                    type="button"
                    aria-pressed={route.panel === 'changes'}
                    className="sf-workbench-tab"
                    onClick={() => route.tab('changes')}
                  >
                    {inspectorTabs.changes}
                  </button>
                )}
                <button
                  type="button"
                  aria-pressed={route.panel === 'files'}
                  className="sf-workbench-tab"
                  onClick={() => route.tab('files')}
                >
                  {inspectorTabs.files}
                </button>
                <button
                  type="button"
                  aria-pressed={route.panel === 'terminal'}
                  className="sf-workbench-tab"
                  onClick={() => route.tab('terminal')}
                >
                  {inspectorTabs.terminal}
                </button>
              </span>
            )
          }
        >
          {route.panel === 'terminal' ? (
            terminalTarget &&
            (activity.visible || terminalExpanded) && (
              <ChunkErrorBoundary key="terminal" errorTitle={TERMINAL_LOAD_ERROR}>
                <Suspense fallback={<ChunkLoading />}>
                  <TerminalPane
                    target={terminalTarget}
                    homePath={homePath}
                    themeMode={themeMode}
                    emptiedScopes={emptiedTerminalScopes}
                    focusExpanded={terminalExpanded}
                    canToggleFocus={panels.desktop}
                    onToggleFocus={() => setFocusMode(terminalExpanded ? 'none' : 'terminal')}
                    onSessionsEmpty={() =>
                      setFocusMode((mode) => (mode === 'terminal' ? 'none' : mode))
                    }
                  />
                </Suspense>
              </ChunkErrorBoundary>
            )
          ) : (snapshot || project) && filesTarget && route.panel === 'files' ? (
            <ChunkErrorBoundary key="files" errorTitle={FILES_LOAD_ERROR}>
              <Suspense fallback={<ChunkLoading />}>
                <FilesPane
                  key={workspaceTargetKey(filesTarget)}
                  target={filesTarget}
                  exposed={filesExposed}
                  git={filesGitAvailable}
                  registeredBase={registeredBase}
                  state={fileBrowser.state}
                  update={fileBrowser.update}
                  activePath={previewPath}
                  recent={fileBrowser.recent}
                  remember={fileBrowser.remember}
                  onOpen={openBrowserFile}
                />
              </Suspense>
            </ChunkErrorBoundary>
          ) : checkoutTarget && (snapshot || project) && route.panel === 'changes' ? (
            <ChunkErrorBoundary key="changes" errorTitle="Changes could not be loaded.">
              <Suspense fallback={<ChunkLoading />}>
                <ChangesPanel
                  target={checkoutTarget}
                  homePath={homePath}
                  registeredBase={registeredBase}
                  checkout={checkout}
                  review={route}
                  linkedRoot={linkedRoot}
                  scope={scope}
                  setScope={(next) =>
                    setFileScopes((previous) => ({ ...previous, [scopeKey]: next }))
                  }
                  work={checkoutWork}
                  updateWork={(root, patch) =>
                    setCheckoutWork((previous) =>
                      new Map(previous).set(root, {
                        ...(previous.get(root) ?? { draft: { text: '' } }),
                        ...patch,
                      }),
                    )
                  }
                  openReview={(context) => {
                    confirmNavigation(() => {
                      clearLocalInspection();
                      route.clearInspection();
                      if (!panels.desktop) dismiss(true);
                      setHostedReview(context);
                    });
                  }}
                  open={(targetRoot, path, options) => {
                    confirmNavigation(() => {
                      clearLocalInspection();
                      if (!panels.desktop) dismiss(true);
                      if (
                        route.diffSelection &&
                        matchesDiffSelection(
                          route.diffSelection,
                          targetRoot,
                          path,
                          { ...options, layer: options?.layer ?? 'local' },
                          true,
                        )
                      ) {
                        route.closeDiff();
                        return;
                      }
                      route.diff(targetRoot, path, options);
                    });
                  }}
                  select={(target) => {
                    confirmNavigation(() => {
                      clearLocalInspection();
                      route.selectWorktree(target);
                    });
                  }}
                  onShowInFiles={(path) => showInFiles(path, false)}
                />
              </Suspense>
            </ChunkErrorBoundary>
          ) : snapshot ? (
            <Inspector
              visible={activity.visible}
              homePath={homePath}
              key={id}
              workspace={snapshot.task.physical_cwd || snapshot.task.cwd}
              sessions={snapshot.sessions}
              workflows={snapshot.workflows}
              selected={sessionId}
              onSelect={handleSelectInspectorSession}
            />
          ) : id ? (
            <div className="sf-center-pad">No activity available</div>
          ) : null}
        </Panel>
        {boardOpen && (
          <section
            className="sf-board-frame"
            aria-label={WORKSPACE_BOARD}
            tabIndex={-1}
            ref={focusBoardFrame}
          >
            <ChunkErrorBoundary
              navigation={<BoardHeader onClose={closeBoard} />}
              errorTitle={BOARD_LOAD_ERROR}
            >
              <Suspense
                fallback={<ChunkLoading navigation={<BoardHeader onClose={closeBoard} />} />}
              >
                <WorkspaceBoardOverlay
                  onClose={closeBoard}
                  onSelect={uncoverSelection}
                  unseen={unseen}
                  projectSort={chatList.projectSort}
                  projectGroups={projectGroups}
                />
              </Suspense>
            </ChunkErrorBoundary>
          </section>
        )}
      </div>
    </div>
  );
  return (
    <ExternalEditorProvider
      hostUser={chatList.hostUser ?? sessionDetail?.host_user ?? checkout.data?.host_user}
    >
      <TranscriptGrantContinuity.Provider value={grantContinuity}>
        {shell}
      </TranscriptGrantContinuity.Provider>
    </ExternalEditorProvider>
  );
}
