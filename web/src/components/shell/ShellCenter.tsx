import { Alert, Empty, Spin } from 'antd';
import { lazy, type ReactNode, Suspense } from 'react';
import type { Chat } from '../../api/types';
import type { SessionDetailCache } from '../../state/sessionCache';
import type { TaskState } from '../../state/taskHistory';
import type { Workbench } from '../../state/useWorkbench';
import { FindBarBoundary, FindTriggerButton } from '../find/FindTrigger';
import { useStop } from '../task/Stop';
import { Timeline } from '../task/TaskActivity';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { ReadIssue } from '../ui/ReadIssue';
import { ViewHeader } from '../ui/ViewHeader';
import type { useShellChanges } from './useShellChanges';
import type { useShellConversation } from './useShellConversation';
import type { useShellLayout } from './useShellLayout';
import type { useShellLive } from './useShellLive';
import type { useShellNavigation } from './useShellNavigation';
import type { useShellWorkspace } from './useShellWorkspace';

/** Delegated subagent header and transcript load only when inspecting a child session. */
const SessionHeader = lazy(() =>
  import('../sessions/SessionHeader').then(({ SessionHeader }) => ({ default: SessionHeader })),
);
const TranscriptView = lazy(() =>
  import('../transcript/TranscriptView').then(({ TranscriptView }) => ({
    default: TranscriptView,
  })),
);
/** Session header chunk fallback. */
const SESSION_HEADER_LOAD_ERROR = 'Session header could not be loaded.';
const TRANSCRIPT_LOAD_ERROR = 'Session transcript could not be loaded.';

/** Inspection routing and grant recovery load only for an active preview. */
const CenterInspectionStage = lazy(() =>
  import('../fileviewer/CenterInspectionStage').then(({ CenterInspectionStage }) => ({
    default: CenterInspectionStage,
  })),
);
/** The Project View and its styles load only on a project route. */
const ProjectWorkspace = lazy(() => import('../projects/ProjectWorkspace'));
/** Inline recovery title when Project View cannot load. */
const PROJECT_LOAD_ERROR = 'Project Workspace could not be loaded.';
/** Load find controls only during a conversation search. */
const ConversationFindBar = lazy(() => import('../memory/ConversationFindBar'));
/** Accessible name of the conversation search trigger. */
const findLabel = 'Find in conversation';
// Center pane labels for chat selection and session inspection.
const chooseChatPrompt = 'Choose a chat to inspect its activity';
const sessionDetailLabel = 'Session detail';
// Owns scope review and receipt state for a single session route.
function BranchHeader({
  historyButtons,
  sessionId,
  task,
  chat,
  current,
  detail,
  snapshot,
  homePath,
  work,
  onSelect,
  onClose,
  findControl,
}: {
  /** History when this view owns the central header. */
  historyButtons?: ReactNode;
  /** Delegated session selected by the route. */
  sessionId: string;
  /** Root chat for stop operations. */
  task: string;
  /** Mounted managed chat used to identify stop feedback. */
  chat?: Chat;
  /** Whether the latest parent snapshot authorizes stop mutations. */
  current: boolean;
  /** Selected session and its home directory. */
  detail?: SessionDetailCache;
  /** Parent task used for workflow and branch navigation. */
  snapshot?: TaskState;
  /** Fallback home directory for path labels. */
  homePath?: string;
  work: Workbench;
  /** Navigate to another session. */
  onSelect: (id: string) => void;
  /** Return to the main chat. */ onClose: () => void;
  /** Full-history find for the managed branch. */
  findControl?: ReactNode;
}) {
  const stop = useStop(work, task, onSelect, chat, sessionId, current);
  const session = detail?.session;
  const parent = snapshot?.sessions.find((s) => s.id === session?.parent_session_id);
  const navigation = (
    <ViewHeader className="sf-detail-head" historyButtons={historyButtons} onClose={onClose} />
  );
  return (
    <ChunkErrorBoundary errorTitle={SESSION_HEADER_LOAD_ERROR} navigation={navigation}>
      <Suspense fallback={navigation}>
        <SessionHeader
          historyButtons={historyButtons}
          homePath={detail?.home_path ?? homePath}
          session={session}
          parentAgent={parent?.agent}
          parentDescription={parent?.description}
          activeWorkflow={snapshot?.workflows.find(
            (run) => run.session_id === session?.id && run.status === 'active',
          )}
          onSelectSession={onSelect}
          onClose={onClose}
          actions={chat && stop.button}
          findControl={findControl}
        />
      </Suspense>
    </ChunkErrorBoundary>
  );
}
/** Keep the main timeline mounted beneath delegated sessions and file previews. */
export function ShellCenter({
  historyButtons,
  conversation,
  layout,
  workspace,
  live,
  changes,
  navigation,
}: {
  /** History when this view owns the central header. */
  historyButtons?: ReactNode;
  conversation: ReturnType<typeof useShellConversation>;
  layout: ReturnType<typeof useShellLayout>;
  workspace: ReturnType<typeof useShellWorkspace>;
  live: ReturnType<typeof useShellLive>;
  changes: ReturnType<typeof useShellChanges>;
  navigation: ReturnType<typeof useShellNavigation>;
}) {
  const {
    taskId,
    sessionId,
    projectKey,
    detail,
    sessionDetail,
    detailNotFound,
    sessionDetailQuery,
    owner,
    id,
    homePath,
    task,
    timeline,
    confirmed,
    mounted,
    snapshot,
    selectedTask,
    taskNotFound,
  } = conversation;
  const { projectWorkspace, route, checkoutTarget, inspectionKind, openTranscriptFile } = workspace;
  const { removals } = live;
  const findControl = live.memory.openFind && (
    <FindTriggerButton
      ref={live.memory.findFocus.triggerRef}
      label={findLabel}
      pressed={live.memory.findOpen}
      onClick={(event) => live.memory.openFind?.(event.currentTarget)}
    />
  );
  const findBar = live.memory.findOpen && (
    <FindBarBoundary open={live.memory.findOpen} onClose={live.memory.closeFind}>
      <ConversationFindBar
        key={live.memory.conversationKey}
        field={live.memory.findFocus.fieldRef}
        landing={live.memory.landing.jump}
        taskId={id}
        sessionId={sessionId}
        query={live.memory.findQuery}
        selected={live.memory.findSelected}
        onQueryChange={live.memory.setFindQuery}
        onSelectedChange={live.memory.setFindSelected}
        ownerId={live.memory.findOwnerId}
        isForegroundOwner={live.memory.findForegroundOwner}
        onMatch={live.memory.selectMatch}
        onClose={live.memory.closeFind}
      />
    </FindBarBoundary>
  );
  // Covered views stay mounted for scroll and draft continuity, but only the top view owns history.
  const baseHistory = !sessionId && !layout.centerStageActive && historyButtons;
  const stageNavigation = (
    <ViewHeader
      className="sf-viewer-header"
      historyButtons={historyButtons}
      onClose={layout.centerStageActive ? route.closeToRoot : undefined}
    />
  );
  const inspection =
    layout.centerStageActive &&
    (workspace.unresolved && inspectionKind !== 'grant' && inspectionKind !== 'link' ? (
      <>
        {stageNavigation}
        {workspace.recovery}
      </>
    ) : (
      <ChunkErrorBoundary navigation={stageNavigation}>
        <Suspense fallback={<ChunkLoading navigation={stageNavigation} />}>
          <CenterInspectionStage
            historyButtons={historyButtons}
            review={route}
            taskId={id}
            sessionId={sessionId}
            gitFilesTarget={workspace.filesGitAvailable ? checkoutTarget : undefined}
            registeredBase={workspace.registeredBase}
            filesTarget={checkoutTarget}
            denied={
              projectWorkspace.checkoutGone ||
              changes.checkout.removed ||
              removals.deniedScope === workspace.scopeKey
            }
            revokedToken={removals.revokedToken}
            onLoadedPath={workspace.reportPreviewPath}
            diff={changes.diff}
            exposed={layout.centerExposed}
            focusExpanded={layout.focusMode === 'center'}
            canToggleFocus={layout.canFocusCenter}
            onToggleFocus={() =>
              layout.setFocusMode(layout.focusMode === 'center' ? 'none' : 'center')
            }
            hosted={changes.hosted}
          />
        </Suspense>
      </ChunkErrorBoundary>
    ));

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
              positions={conversation.positions}
              covered={!layout.timelineVisible}
              onOpenFile={openTranscriptFile}
              onSelect={navigation.handleSelectSession}
              history={sessionDetail.history}
              sessionId={sessionDetail.session.id}
              taskId={sessionDetail.session.root_orchestrator_id}
              grantEpoch={conversation.grantEpoch}
              toolRevisions={sessionDetail.toolRevisions}
              placementResetGen={sessionDetail.placementResetGen}
              memoryRef={sessionDetail.session.memory_ref}
              sessionActive={sessionDetail.session.status === 'running'}
              expandedMembers={conversation.sessionGroup?.members}
              entries={conversation.visibleEntries}
              activeTurn={sessionDetail.active_turn}
              pages={{
                before: sessionDetail.has_before,
                after: sessionDetail.has_after,
                busy: detail.paging,
                older: detail.loadOlder,
                newer: detail.loadNewer,
                top: detail.jumpToTop,
                latest: detail.jumpToLatest,
              }}
              pagingError={detail.pagingError}
              historyPosition={detail.historyPosition}
              seekHistory={detail.seekHistory}
              historyTarget={detail.historyTarget}
              memoryLanding={live.memory.landing}
              find={findBar}
              notice={live.memory.notice}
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
  return (
    <main inert={!layout.centerExposed || live.lifecycle.deletingActiveOwner}>
      <section
        className="sf-task"
        inert={conversation.viewingSession || (!projectKey && layout.centerStageActive)}
        key={id}
      >
        {timeline.readError && <ReadIssue query={{ ...task, error: timeline.readError }} />}
        {projectKey ? (
          <ChunkErrorBoundary
            key={projectKey}
            errorTitle={PROJECT_LOAD_ERROR}
            navigation={stageNavigation}
          >
            <Suspense fallback={<ChunkLoading navigation={stageNavigation} />}>
              <ProjectWorkspace
                historyButtons={baseHistory}
                workspace={projectWorkspace}
                observation={changes.observation}
                review={route}
                preview={layout.centerStageActive ? inspection : undefined}
                headerCovered={layout.focusMode === 'center'}
                homePath={homePath}
                onLaunch={live.work.live ? live.work.setLaunchPreset : undefined}
                onManageGroups={navigation.handleOpenGroupSettings}
                onWorkspaceChanged={live.refreshWorkspace}
                onSelectCheckout={route.selectProjectCheckout}
                onImported={workspace.promoteImported}
              />
            </Suspense>
          </ChunkErrorBoundary>
        ) : selectedTask && id && (snapshot || task.isLoading) ? (
          <Timeline
            historyButtons={baseHistory}
            task={selectedTask}
            visible={layout.timelineVisible && !conversation.viewingSession}
            homePath={homePath}
            snapshot={snapshot}
            work={live.work}
            lifecycle={live.lifecycle}
            positions={conversation.historyPositions}
            expandedMembers={conversation.taskGroupMembers}
            onFile={openTranscriptFile}
            current={confirmed}
            mounted={mounted}
            onSelect={navigation.handleSelectSession}
            busy={timeline.loading}
            loadOlder={timeline.loadOlder}
            loadNewer={timeline.loadNewer}
            jumpToTop={timeline.jumpToTop}
            jumpToLatest={timeline.jumpToLatest}
            jumpToMessage={timeline.jumpToMessage}
            historyPosition={timeline.historyPosition}
            seekHistory={timeline.seekHistory}
            historyTarget={timeline.historyTarget}
            memoryLanding={sessionId ? undefined : live.memory.landing}
            find={sessionId ? undefined : findBar}
            notice={sessionId ? undefined : live.memory.notice}
            findControl={sessionId ? undefined : findControl}
            pagingError={timeline.olderError}
            setVisibleEnd={timeline.setVisibleEnd}
            registerFollowing={timeline.registerFollowing}
          />
        ) : (
          <>
            {baseHistory && stageNavigation}
            {!id ? (
              <div className="sf-center-pad">
                <Empty description={chooseChatPrompt} />
              </div>
            ) : (
              task.isLoading && <Spin />
            )}
          </>
        )}
      </section>
      {!!sessionId && (
        <section
          aria-label={sessionDetailLabel}
          ref={layout.review}
          tabIndex={-1}
          className="sf-review"
          inert={layout.centerStageActive}
        >
          <BranchHeader
            historyButtons={!layout.centerStageActive && historyButtons}
            key={sessionId}
            sessionId={sessionId}
            task={id ?? ''}
            chat={wrongOwner ? undefined : branchChat}
            current={confirmed}
            detail={detailNotFound || wrongOwner ? undefined : sessionDetail}
            snapshot={snapshot}
            homePath={homePath}
            work={live.work}
            onSelect={navigation.handleSelectSession}
            onClose={route.closeToRoot}
            findControl={findControl}
          />
          {renderDetailPane()}
        </section>
      )}
      {!projectKey && inspection}
    </main>
  );
}
