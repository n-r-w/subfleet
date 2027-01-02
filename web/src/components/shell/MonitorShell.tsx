import { lazy, Suspense } from 'react';
import { FileAvailabilityProvider } from '../../state/fileAvailabilityStore';
import { TranscriptGrantContinuity } from '../../state/sourceFiles';
import type { ThemeMode } from '../../state/theme';
import { ExternalEditorProvider } from '../../state/useExternalEditor';
import { LiveWorkspaceProvider, useLiveWorkspace } from '../../state/useLiveWorkspace';
import { LifecycleModal } from '../chats/TaskLifecycleMenu';
import { ProjectDialogs } from '../projects/ProjectDialogs';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { HistoryButtons } from '../ui/ViewHeader';
import { BoardHeader, WORKSPACE_BOARD } from './BoardHeader';
import { ShellCenter } from './ShellCenter';
import { ShellInspector } from './ShellInspector';
import { ShellSearch } from './ShellSearch';
import { ShellSidebar } from './ShellSidebar';
import { TopBar } from './TopBar';
import { useShellChanges } from './useShellChanges';
import { useShellConversation } from './useShellConversation';
import { useShellLayout } from './useShellLayout';
import { useShellLive } from './useShellLive';
import { useShellNavigation } from './useShellNavigation';
import { useShellWorkspace } from './useShellWorkspace';

/** The board and its CSS stay outside the cold workspace entry. */
const WorkspaceBoardOverlay = lazy(() => import('../workstages/WorkspaceBoardOverlay'));
/** Recovery title for the lazy board. */
const BOARD_LOAD_ERROR = 'The workspace board could not be loaded.';
// Accessible action for closing the overlay panel.
const dismissPanelLabel = 'Dismiss panel';
/** Shell theme controls supplied by the app. */
export interface MonitorShellProps {
  /** Active color scheme. */
  themeMode: ThemeMode;
  /** Switch the app color scheme. */
  onToggleTheme: () => void;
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
  const conversation = useShellConversation();
  const layout = useShellLayout(conversation.location);
  const workspace = useShellWorkspace(conversation, layout);
  const live = useShellLive(conversation, layout, workspace, monitor);
  const changes = useShellChanges(conversation, layout, workspace, live, themeMode);
  const navigation = useShellNavigation(conversation, layout, workspace, live);
  const { projectGroups, chatList } = conversation;
  const historyButtons = <HistoryButtons {...workspace.route.historyActions} />;
  const boardHeader = <BoardHeader historyButtons={historyButtons} onClose={layout.closeBoard} />;
  const shell = (
    <div className="sf-app-shell">
      <LifecycleModal lifecycle={live.lifecycle} homePath={conversation.homePath} />
      <ProjectDialogs
        open={layout.addingProject}
        activeGroupIds={projectGroups.realGroupIds}
        onManageGroups={navigation.handleOpenGroupSettings}
        onClose={() => layout.setAddingProject(false)}
        onAdded={(project) => {
          chatList.revealProject(project.key);
          live.refreshWorkspace();
          layout.setAddingProject(false);
        }}
      />
      <TopBar
        connectionState={live.connectionState}
        activity={chatList.activity}
        quota={live.quota}
        projectGroups={projectGroups}
        selectedTaskId={conversation.id}
        onSelectActivityTask={navigation.handleSelectActivityTask}
        themeMode={themeMode}
        onToggleTheme={onToggleTheme}
        onReloadConfig={live.handleReloadConfig}
        onSearch={navigation.openGlobalSearch}
        settings={live.memory.settings}
        onReconnect={live.reconnectNow}
        navigation={navigation.topBarNavigation}
        sending={live.work.sending}
        notifications={live.notifications}
        boardOpen={layout.boardOpen}
        boardButtonRef={layout.boardButtonRef}
        onToggleBoard={layout.handleToggleBoard}
      />
      <ShellSearch conversation={conversation} layout={layout} live={live} />
      <div className="sf-work" ref={layout.panels.container} data-focus={layout.focusMode}>
        {layout.overlay && (
          <button
            type="button"
            aria-label={dismissPanelLabel}
            className="sf-shade"
            inert={layout.boardOpen}
            onClick={layout.closeOverlay}
          />
        )}
        <ShellSidebar
          conversation={conversation}
          layout={layout}
          live={live}
          navigation={navigation}
        />
        <ShellCenter
          historyButtons={!layout.boardOpen && !layout.terminalExpanded && historyButtons}
          conversation={conversation}
          layout={layout}
          workspace={workspace}
          live={live}
          changes={changes}
          navigation={navigation}
        />
        <ShellInspector
          historyButtons={!layout.boardOpen && layout.terminalExpanded && historyButtons}
          conversation={conversation}
          layout={layout}
          workspace={workspace}
          changes={changes}
          navigation={navigation}
          themeMode={themeMode}
        />
        {layout.boardOpen && (
          <section
            className="sf-board-frame"
            aria-label={WORKSPACE_BOARD}
            tabIndex={-1}
            ref={layout.focusBoardFrame}
          >
            <ChunkErrorBoundary navigation={boardHeader} errorTitle={BOARD_LOAD_ERROR}>
              <Suspense fallback={<ChunkLoading navigation={boardHeader} />}>
                <WorkspaceBoardOverlay
                  historyButtons={historyButtons}
                  onClose={layout.closeBoard}
                  onSelect={layout.uncoverSelection}
                  unseen={live.unseen}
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
      hostUser={
        chatList.hostUser ??
        conversation.sessionDetail?.host_user ??
        changes.checkout.data?.host_user
      }
    >
      <TranscriptGrantContinuity.Provider value={live.grantContinuity}>
        {shell}
      </TranscriptGrantContinuity.Provider>
    </ExternalEditorProvider>
  );
}
