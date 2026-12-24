import { useQueryClient } from '@tanstack/react-query';
import { Alert, Button, Empty, Spin } from 'antd';
import {
  lazy,
  type ReactNode,
  Suspense,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useLocation, useParams } from 'react-router';
import { ApiError, postReload } from '../../api/client';
import type { Chat, SessionDetailCache, TasksDeleted } from '../../api/types';
import { FileGrantEpoch } from '../../state/fileGrantEpoch';
import { visibleTranscriptEntries } from '../../state/sessionCache';
import type { TaskState } from '../../state/taskHistory';
import type { ThemeMode } from '../../state/theme';
import { useOutcomes } from '../../state/useOutcomes';
import { usePanels } from '../../state/usePanels';
import { useReview } from '../../state/useReview';
import { useRefreshSessionDetail, useSessionDetail } from '../../state/useSessionDetail';
import { useTask } from '../../state/useTask';
import { useWebStream } from '../../state/useWebStream';
import type { Workbench } from '../../state/useWorkbench';
import { useWorkbench } from '../../state/useWorkbench';
import { ChangeList, DiffView, useBranches, useCheckout } from '../changes/Changes';
import { Chats } from '../chats/Chats';
import { Launch } from '../chats/Launch';
import { LifecycleModal } from '../chats/TaskLifecycleMenu';
import { useChatList } from '../chats/useChatList';
import { type SidebarView, useTaskLifecycle } from '../chats/useTaskLifecycle';
import { FileViewerDrawer } from '../fileviewer/FileViewerDrawer';
import { ProjectDialog } from '../projects/ProjectDialog';
import type { ProjectSettingsTab } from '../projects/ProjectSettingsModal';
import { SessionHeader } from '../sessions/SessionHeader';
import { useStop } from '../task/Stop';
import { Inspector, Timeline } from '../task/TaskActivity';
import type { HistoryPositions } from '../transcript/History';
import { type TranscriptPosition, TranscriptView } from '../transcript/TranscriptView';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { Panel } from './Panel';
import { TopBar } from './TopBar';

/** Project dialogs load on demand and share independent modal recovery. */
const AddProjectModal = lazy(() => import('../projects/AddProjectModal'));
const ProjectSettingsModal = lazy(() => import('../projects/ProjectSettingsModal'));

/** One project dialog at a time; the settings tab can be supplied by its opening surface. */
type OpenProjectDialog =
  { kind: 'add' } | { kind: 'settings'; projectKey: string; initialTab?: ProjectSettingsTab };

/** Keeps the normal close affordance during loading and chunk failure. */
function ProjectDialogBoundary({
  title,
  onClose,
  children,
}: {
  /** Title shared by the fallback and loaded dialog. */
  title: string;
  /** Closes this project dialog independently of its import. */
  onClose: () => void;
  /** Lazy project dialog. */
  children: ReactNode;
}) {
  const wrap = (content: ReactNode) => (
    <ProjectDialog title={title} fixed onClose={onClose}>
      {content}
    </ProjectDialog>
  );
  return (
    <ChunkErrorBoundary errorTitle={`${title} could not be loaded.`} wrapFallback={wrap}>
      <Suspense fallback={wrap(<ChunkLoading />)}>{children}</Suspense>
    </ChunkErrorBoundary>
  );
}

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
}) {
  const stop = useStop(work, task, onSelect, chat, sessionId, current);
  const session = detail?.session;
  const parent = snapshot?.sessions.find((s) => s.id === session?.parent_session_id);
  return (
    <>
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
      />
      {chat && stop.status}
    </>
  );
}

export interface MonitorShellProps {
  themeMode: ThemeMode;
  onToggleTheme: () => void;
}

export function MonitorShell({ themeMode, onToggleTheme }: MonitorShellProps) {
  const { taskId, sessionId } = useParams();
  const locationKey = useLocation().key;
  const [leavingDeleted, setLeavingDeleted] = useState<string>();
  const [projectDialog, setProjectDialog] = useState<OpenProjectDialog>();
  const panels = usePanels();
  const [positions] = useState(() => new Map<string, TranscriptPosition>());
  const review = useRef<HTMLElement>(null);
  const inspectorButton = useRef<HTMLButtonElement>(null);
  const queryClient = useQueryClient();
  const detail = useSessionDetail(leavingDeleted === locationKey ? undefined : sessionId);
  const { sessionDetail, detailNotFound, sessionDetailQuery } = detail;
  const owner = sessionDetail?.session.root_orchestrator_id;
  const id = taskId || owner;
  const chatList = useChatList(id);
  const { homePath } = chatList;
  const {
    query: task,
    loading,
    loadOlder,
    loadNewer,
    jumpToTop,
    jumpToLatest,
    setVisibleEnd,
    olderError,
    resumeVersion,
    reset,
    confirmed,
    mounted,
    readError,
    onReconnect,
  } = useTask(leavingDeleted === locationKey ? undefined : id);
  const snapshot = task.data;
  const [historyPositions] = useState<HistoryPositions>(() => new Map());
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
  const { connectionState, reconnectNow, grantEpoch, refreshWorkspace } = useWebStream({
    sessionId,
    onReconnect,
    taskId: snapshot?.task.id,
    reset,
    resumeVersion,
    onTasksDeleted,
  });
  const visibleEntries = useMemo(() => visibleTranscriptEntries(sessionDetail), [sessionDetail]);
  const work = useWorkbench(connectionState === 'live', snapshot, reconcileDeleted);
  const { unseen, error, outcomeCursor } = useOutcomes(snapshot);
  const { chats, activity, overlay, dismiss } = panels;
  const closeOverlay = overlay === 'Chats' ? chats.close : activity.close;
  const lifecycle = useTaskLifecycle({
    chatList,
    selected: id,
    project: snapshot?.task.project.key,
    archived: confirmed ? snapshot?.task.archived : undefined,
    dismiss,
    reconcileDeleted,
    reconcileProjectDeleted,
  });
  const removedPositions = useRef(new Set<string>());

  // A confirmed deletion has the same effects regardless of its source.
  function reconcileDeleted(ids: string[], previous?: SidebarView) {
    if (!ids.length) return;
    const deleted = new Set(ids);
    if (id && deleted.has(id)) {
      setLeavingDeleted(locationKey);
      lifecycle.redirectRemoved(ids, previous);
    }
    work.purgeTasks(ids);
    const sessions = new Set<string>(ids);
    if (sessionId && id && deleted.has(id)) sessions.add(sessionId);
    for (const task of ids) {
      const cached = queryClient.getQueryData<TaskState>(['task', task]);
      for (const session of cached?.sessions ?? []) sessions.add(session.id);
      reset.delete(task);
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
      if (typeof key === 'string' && cached && deleted.has(cached.session.root_orchestrator_id))
        sessions.add(key);
    }
    const predicate = ({ queryKey: [family, key] }: { queryKey: readonly unknown[] }) =>
      typeof key === 'string' &&
      (family === 'sessionDetail' || family === 'sessionPage'
        ? sessions.has(key)
        : (family === 'task' || family === 'taskPage' || family === 'stopScope') &&
          deleted.has(key));
    void queryClient.cancelQueries({ predicate });
    queryClient.removeQueries({ predicate });
    for (const session of sessions) {
      positions.delete(session);
      if (session === sessionId) removedPositions.current.add(session);
    }
    lifecycle.refresh();
  }
  // Registry-only deletions have no task-deletion event to reconcile.
  function reconcileProjectDeleted(key: string, ids: string[], previous: SidebarView) {
    const selected = id && snapshot?.task.project.key === key ? id : undefined;
    reconcileDeleted(selected && !ids.includes(selected) ? [...ids, selected] : ids, previous);
    refreshWorkspace();
  }
  function onTasksDeleted(event: TasksDeleted) {
    reconcileDeleted(event.task_ids);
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
  const taskNotFound = task.error instanceof ApiError && task.error.status === 404;
  useEffect(() => {
    if (id && taskNotFound) reconcileMissing(id);
  }, [id, taskNotFound]);
  const failures = [...unseen.values()].filter((label) => label === 'Failed').length;
  const route = useReview(id, sessionId);
  const reviewing = !!sessionId || !!route.path;
  const { branch, remember } = useBranches();
  const checkout = useCheckout(
    snapshot,
    route.worktree,
    (activity.visible && route.panel) || !!route.path,
    remember,
    outcomeCursor,
  );
  const handleSelectSession = (target: string) => {
    dismiss();
    route.select(target);
  };
  useRefreshSessionDetail(detail, snapshot, id, sessionId);
  const { refetch } = sessionDetailQuery;

  const returnFocus = useRef<Element | null>(null);
  useLayoutEffect(() => {
    if (reviewing) {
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
  }, [reviewing, sessionId]);
  useEffect(() => {
    function handleEscape(event: KeyboardEvent) {
      if (
        event.key !== 'Escape' ||
        event.defaultPrevented ||
        route.files.length ||
        Array.from(document.querySelectorAll('[role="dialog"], [role="menu"]')).some(
          (dialog) =>
            dialog.checkVisibility?.({ visibilityProperty: true }) ?? !dialog.closest('[hidden]'),
        )
      )
        return;
      if (overlay) closeOverlay();
      else if (reviewing) route.close();
    }
    window.addEventListener('keydown', handleEscape);
    return () => window.removeEventListener('keydown', handleEscape);
  });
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
            description={
              sessionErrorMessage ?? 'Choose another session or project from the navigation panel.'
            }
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
        {sessionErrorMessage && (
          <div role="alert">
            {sessionErrorMessage}{' '}
            <Button size="small" onClick={() => refetch()}>
              Retry
            </Button>
          </div>
        )}

        <TranscriptView
          key={sessionId}
          positions={positions}
          onOpenFile={route.openFile}
          onSelect={handleSelectSession}
          history={sessionDetail.history}
          sessionId={sessionDetail.session.id}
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
          setViewport={detail.setViewport}
          sessions={snapshot?.sessions}
          subagentRoles={sessionDetail.subagent_roles}
        />
      </>
    );
  };

  const shell = (
    <div className="sf-app-shell">
      <LifecycleModal lifecycle={lifecycle} />
      {projectDialog?.kind === 'add' && (
        <ProjectDialogBoundary title="Add project" onClose={() => setProjectDialog(undefined)}>
          <AddProjectModal
            onClose={() => setProjectDialog(undefined)}
            onAdded={(project) => {
              chatList.revealProject(project.key);
              refreshWorkspace();
              setProjectDialog(undefined);
            }}
          />
        </ProjectDialogBoundary>
      )}
      {projectDialog?.kind === 'settings' && (
        <ProjectDialogBoundary
          key={projectDialog.projectKey}
          title="Project settings"
          onClose={() => setProjectDialog(undefined)}
        >
          <ProjectSettingsModal
            projectKey={projectDialog.projectKey}
            initialTab={projectDialog.initialTab}
            name={
              chatList.first?.projects.find((project) => project.key === projectDialog.projectKey)
                ?.name
            }
            homePath={homePath}
            onClose={() => setProjectDialog(undefined)}
            onWorkspaceChanged={refreshWorkspace}
          />
        </ProjectDialogBoundary>
      )}
      <TopBar
        connectionState={connectionState}
        themeMode={themeMode}
        onToggleTheme={onToggleTheme}
        onReloadConfig={postReload}
        onReconnect={reconnectNow}
        navigation={{
          chats,
          activity,
          inspectorButton,
          unseen: unseen.size,
          failures,
          active: snapshot?.task.active_count ?? 0,
        }}
        sending={work.sending}
      />
      <FileViewerDrawer review={route} taskId={id} sessionId={sessionId} />

      <div className="sf-work" ref={panels.container}>
        {overlay && (
          <button
            type="button"
            aria-label="Dismiss panel"
            className="sf-shade"
            onClick={closeOverlay}
          />
        )}
        <Panel panel={chats} inert={overlay === 'Activity'}>
          <Chats
            visible={chats.visible}
            chatList={chatList}
            lifecycle={lifecycle}
            branch={branch}
            launch={<Launch homePath={homePath} work={work} dismiss={dismiss} />}
            selected={id}
            onSelect={dismiss}
            onNewInProject={work.live ? work.setLaunchIn : undefined}
            onNewInCheckout={work.live ? work.setLaunchIn : undefined}
            onOpenAddProject={() => setProjectDialog({ kind: 'add' })}
            onOpenProjectSettings={(projectKey, initialTab) =>
              setProjectDialog({ kind: 'settings', projectKey, initialTab })
            }
            unseen={unseen}
            error={error}
          />
        </Panel>
        <main inert={!!overlay}>
          <section className="sf-task" inert={reviewing} key={id}>
            {readError && (
              <div role="alert">
                {readError.message}{' '}
                <Button size="small" onClick={() => task.refetch()}>
                  Retry
                </Button>
              </div>
            )}
            {!id ? (
              <div className="sf-center-pad">
                <Empty description="Choose a chat to inspect its activity" />
              </div>
            ) : task.isLoading ? (
              <Spin />
            ) : (
              snapshot && (
                <Timeline
                  visible={!reviewing && !overlay && route.files.length === 0}
                  homePath={homePath}
                  snapshot={snapshot}
                  work={work}
                  lifecycle={lifecycle}
                  positions={historyPositions}
                  expandedMembers={taskGroupMembers}
                  onFile={route.openFile}
                  current={confirmed}
                  mounted={mounted}
                  onSelect={handleSelectSession}
                  busy={loading}
                  loadOlder={loadOlder}
                  loadNewer={loadNewer}
                  jumpToTop={jumpToTop}
                  jumpToLatest={jumpToLatest}
                  pagingError={olderError}
                  setVisibleEnd={setVisibleEnd}
                />
              )
            )}
          </section>
          {reviewing && (
            <section
              aria-label={sessionId ? 'Session detail' : 'File review'}
              ref={review}
              tabIndex={-1}
              className="sf-review"
            >
              {sessionId && (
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
                />
              )}
              {sessionId
                ? renderDetailPane()
                : id && (
                    <DiffView
                      key={`${route.worktree ?? ''}:${route.path ?? ''}`}
                      checkout={checkout}
                      task={id}
                      session={route.worktree}
                      review={route}
                      theme={themeMode}
                      back={route.back}
                    />
                  )}
            </section>
          )}
        </main>
        <Panel
          panel={activity}
          inert={overlay === 'Chats'}
          title={
            snapshot && (
              <span className="sf-tabs">
                <Button
                  size="small"
                  aria-label="Show activity"
                  aria-pressed={!route.panel}
                  className="sf-tab"
                  type="text"
                  onClick={() => route.tab(false)}
                >
                  Activity
                </Button>
                <Button
                  size="small"
                  aria-pressed={route.panel}
                  className="sf-tab"
                  type="text"
                  onClick={() => route.tab(true)}
                >
                  Changes
                </Button>
              </span>
            )
          }
        >
          {snapshot && route.panel ? (
            <ChangeList
              homePath={homePath}
              checkout={checkout}
              visiblePath={
                reviewing
                  ? (route.root ?? undefined)
                  : snapshot.task.physical_cwd || snapshot.task.cwd
              }
              review={route}
              session={route.worktree}
              open={(targetRoot, path) => {
                dismiss();
                if (!sessionId && route.root === targetRoot && route.path === path) {
                  route.close();
                  return;
                }
                route.diff(targetRoot, path);
              }}
              select={(target) => route.selectWorktree(target)}
            />
          ) : snapshot ? (
            <Inspector
              visible={activity.visible}
              homePath={homePath}
              key={id}
              snapshot={snapshot}
              selected={sessionId}
              onSelect={(target) => {
                if (target === sessionId) {
                  dismiss();
                  route.close();
                  return;
                }
                handleSelectSession(target);
              }}
            />
          ) : id ? (
            <div className="sf-center-pad">No activity available</div>
          ) : null}
        </Panel>
      </div>
    </div>
  );
  return <FileGrantEpoch.Provider value={grantEpoch}>{shell}</FileGrantEpoch.Provider>;
}
