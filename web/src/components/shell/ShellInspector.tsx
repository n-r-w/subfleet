import { lazy, type ReactNode, Suspense } from 'react';

import type { ThemeMode } from '../../state/theme';
import { Inspector } from '../task/TaskActivity';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { Panel } from './Panel';
import type { useShellChanges } from './useShellChanges';
import type { useShellConversation } from './useShellConversation';
import type { useShellLayout } from './useShellLayout';
import type { useShellNavigation } from './useShellNavigation';
import type { useShellWorkspace } from './useShellWorkspace';

/** The Changes inspector is not part of the default Activity entry graph. */
const ChangesPanel = lazy(() => import('../changes/ChangesPanel'));
/** The Chat Inspector checkout switcher loads only when a checkout-scoped tab needs it. */
const InspectorCheckoutBar = lazy(() =>
  import('../changes/InspectorCheckoutBar').then(({ InspectorCheckoutBar }) => ({
    default: InspectorCheckoutBar,
  })),
);
/** Inline recovery title when the checkout switcher cannot load. */
const CHECKOUT_BAR_LOAD_ERROR = 'Checkout switcher could not be loaded.';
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
/** Render the activity and checkout-scoped inspector tabs. */
export function ShellInspector({
  historyButtons,
  conversation,
  layout,
  workspace,
  changes,
  navigation,
  themeMode,
}: {
  /** History while the expanded terminal covers the center. */
  historyButtons?: ReactNode;
  conversation: ReturnType<typeof useShellConversation>;
  layout: ReturnType<typeof useShellLayout>;
  workspace: ReturnType<typeof useShellWorkspace>;
  changes: ReturnType<typeof useShellChanges>;
  navigation: ReturnType<typeof useShellNavigation>;
  themeMode: ThemeMode;
}) {
  const { sessionId, projectKey, id, homePath, snapshot, activeSubagents } = conversation;
  const {
    project,
    route,
    scopeKey,
    fileBrowser,
    activeWorkspaces,
    removedWorkspaces,
    registeredBase,
    loadedTarget,
    linkedRoot,
    hasCheckoutBar,
  } = workspace;
  return (
    <Panel
      panel={layout.activity}
      inert={layout.inspectorCovered}
      expanded={layout.terminalExpanded}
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
      {id && route.panel !== 'activity' && !workspace.unresolved && (
        <>
          {hasCheckoutBar && (
            <ChunkErrorBoundary key="checkout-bar" errorTitle={CHECKOUT_BAR_LOAD_ERROR}>
              <Suspense fallback={null}>
                <InspectorCheckoutBar
                  root={workspace.chatRoot}
                  activeWorkspaces={activeWorkspaces}
                  removedWorkspaces={removedWorkspaces}
                  observation={changes.observation}
                  session={workspace.member}
                  detailSession={sessionId}
                  worktreePath={workspace.pathSelection}
                  linkedRoot={linkedRoot}
                  homePath={homePath}
                  refresh={() => void workspace.roster.refetch()}
                  select={route.selectTaskCheckout}
                />
              </Suspense>
            </ChunkErrorBoundary>
          )}
          {workspace.rosterIssue}
        </>
      )}
      {workspace.unresolved && route.panel !== 'activity' ? (
        workspace.recovery
      ) : route.panel === 'terminal' ? (
        loadedTarget &&
        (layout.activity.visible || layout.terminalExpanded) && (
          <ChunkErrorBoundary key="terminal" errorTitle={TERMINAL_LOAD_ERROR}>
            <Suspense fallback={<ChunkLoading />}>
              <TerminalPane
                historyButtons={historyButtons}
                target={loadedTarget}
                homePath={homePath}
                themeMode={themeMode}
                emptiedScopes={layout.emptiedTerminalScopes}
                focusExpanded={layout.terminalExpanded}
                canToggleFocus={layout.panels.desktop}
                onToggleFocus={() =>
                  layout.setFocusMode(layout.terminalExpanded ? 'none' : 'terminal')
                }
                onSessionsEmpty={() =>
                  layout.setFocusMode((mode) => (mode === 'terminal' ? 'none' : mode))
                }
              />
            </Suspense>
          </ChunkErrorBoundary>
        )
      ) : loadedTarget && route.panel === 'files' ? (
        <ChunkErrorBoundary key="files" errorTitle={FILES_LOAD_ERROR}>
          <Suspense fallback={<ChunkLoading />}>
            <FilesPane
              key={scopeKey}
              target={loadedTarget}
              exposed={layout.filesExposed}
              git={workspace.filesGitAvailable}
              registeredBase={registeredBase}
              state={fileBrowser.state}
              update={fileBrowser.update}
              activePath={workspace.previewPath}
              recent={fileBrowser.recent}
              remember={fileBrowser.remember}
              onOpen={workspace.openBrowserFile}
            />
          </Suspense>
        </ChunkErrorBoundary>
      ) : loadedTarget && route.panel === 'changes' ? (
        <ChunkErrorBoundary key="changes" errorTitle="Changes could not be loaded.">
          <Suspense fallback={<ChunkLoading />}>
            <ChangesPanel
              target={loadedTarget}
              homePath={homePath}
              registeredBase={registeredBase}
              checkout={changes.checkout}
              review={route}
              linkedRoot={linkedRoot}
              scope={changes.scope}
              effectiveScope={changes.effectiveChangesScope}
              setScope={changes.setScope}
              work={changes.checkoutWork}
              updateWork={changes.updateWork}
              openReview={(context) => route.openHostedReview(context.pair)}
              open={changes.openDiff}
              hasCheckoutBar={hasCheckoutBar}
              removedWorkspaces={activeWorkspaces.length ? [] : removedWorkspaces}
              onShowInFiles={(path) => workspace.showInFiles(path, false)}
            />
          </Suspense>
        </ChunkErrorBoundary>
      ) : snapshot ? (
        <Inspector
          visible={layout.activity.visible}
          homePath={homePath}
          key={id}
          workspace={snapshot.task.physical_cwd || snapshot.task.cwd}
          sessions={snapshot.sessions}
          workflows={snapshot.workflows}
          selected={sessionId}
          onSelect={navigation.handleSelectInspectorSession}
        />
      ) : id ? (
        <div className="sf-center-pad">No activity available</div>
      ) : null}
    </Panel>
  );
}
