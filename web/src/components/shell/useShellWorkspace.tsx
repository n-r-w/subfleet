import { Button } from 'antd';
import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import { useDirtyGuard } from '../../state/DirtyGuardContext';
import { parseCheckoutSelection } from '../../state/navigationHistory';
import { useDelayedValue } from '../../state/useDelayedValue';
import { useFileBrowser } from '../../state/useFileBrowser';
import { useProjectWorkspace } from '../../state/useProjectWorkspace';
import { useReview } from '../../state/useReview';
import { useDetailCheckout } from '../changes/useCheckoutIdentity';
import { selectedWorkspace, useTaskCheckouts } from '../changes/useTaskCheckouts';
import { projectSettingsTab } from '../projects/projectSettingsTabs';
import { ReadIssue } from '../ui/ReadIssue';
import type { useShellConversation } from './useShellConversation';
import type { useShellLayout } from './useShellLayout';

/** Scoped recovery while determining the Detail checkout. */
const checkoutLabels = {
  loading: 'Loading checkouts…',

  root: 'Inspect chat checkout',
  stale: 'Checkouts may be outdated.',
};
/** Resolve the project or chat checkout and keep file navigation scoped to that target. */
export function useShellWorkspace(
  conversation: ReturnType<typeof useShellConversation>,
  layout: ReturnType<typeof useShellLayout>,
) {
  const { sessionId, projectKey, location, visible, sessionDetail, id, snapshot } = conversation;
  const {
    centerStageActive,
    panels,
    setFocusMode,
    terminalExpanded,
    boardOpen,
    activity,
    overlay,
    dismiss,
  } = layout;
  const projectSelector = projectKey
    ? parseCheckoutSelection(location.pathname, new URLSearchParams(location.search))
    : undefined;
  const worktreeId = projectSelector?.kind === 'id' ? projectSelector.worktreeId : undefined;
  const projectPath = projectSelector?.kind === 'path' ? projectSelector.worktreePath : undefined;
  const projectWorkspace = useProjectWorkspace({
    projectKey,
    worktreeId,
    worktreePath: projectPath,
    worktreesTabExposed:
      projectSettingsTab(true, new URLSearchParams(location.search)) === 'worktrees',
    exposed: !boardOpen && !terminalExpanded && !panels.overlay,
    purgeScopes: (matches) => fileBrowser.purgeScopes(matches),
    resetCheckout: () => route.selectProjectCheckout({}, true),
    hasActiveInspection: centerStageActive,
  });
  const project = projectWorkspace.project;
  const projectTarget = project ? projectWorkspace.target : undefined;
  const [loadedPreviewPath, setLoadedPreviewPath] = useState<string>();
  const reportPreviewPath = useCallback((path?: string) => {
    setLoadedPreviewPath(path);
  }, []);
  const filesGitAvailable = project?.is_git ?? snapshot?.task.project.is_git ?? false;
  const projectRoute = projectKey ? { projectKey, isGit: !!project?.is_git } : undefined;
  const route = useReview(id, sessionId, projectRoute);
  const checkoutSurfaceVisible =
    activity.visible && route.panel !== 'activity' && overlay !== 'Chats' && !boardOpen;
  const needsRoster =
    visible &&
    !!id &&
    (checkoutSurfaceVisible ||
      (!!sessionId && !route.explicitSelection && (!!route.inspection || terminalExpanded)));
  const members = snapshot?.sessions.map((s) => s.id) ?? [];
  // A direct Detail visit can precede the task update announcing this member.
  if (sessionId && !route.explicitSelection && !members.includes(sessionId))
    members.push(sessionId);
  const roster = useTaskCheckouts(id, members, needsRoster);
  const selection = useDetailCheckout(id, sessionId, route.explicitSelection, roster);
  const member = selection?.kind === 'session' ? selection.sessionId : undefined;
  const pathSelection = selection?.kind === 'path' ? selection.worktreePath : undefined;
  const checkoutTarget: WorkspaceTarget | undefined = projectKey
    ? projectTarget
    : id && selection
      ? { kind: 'task', taskId: id, sessionId: member, worktreePath: pathSelection }
      : undefined;
  const fileBrowser = useFileBrowser(checkoutTarget);
  const { hasDirty } = useDirtyGuard();
  // Import may settle after a checkout switch, inspection or edit.
  const promotion = { projectKey, projectPath, centerStageActive, hasDirty, fileBrowser, route };
  const latestPromotion = useRef(promotion);
  useLayoutEffect(() => {
    latestPromotion.current = promotion;
  });
  function promoteImported(created: import('../../api/types').Worktree) {
    const current = latestPromotion.current;
    if (
      !created.id ||
      current.projectKey !== created.project_key ||
      current.projectPath !== created.path ||
      current.centerStageActive ||
      current.hasDirty()
    )
      return;
    const project = { kind: 'project', projectKey: created.project_key } as const;
    current.fileBrowser.rekeyScope(
      workspaceTargetKey({ ...project, worktreePath: created.path }),
      workspaceTargetKey({ ...project, worktreeId: created.id }),
    );
    current.route.selectProjectCheckout({ worktreeId: created.id }, true);
  }
  const { root: chatRoot, activeWorkspaces, removedWorkspaces } = roster;
  const activeRow = selectedWorkspace(roster, member, pathSelection);
  const registeredBase = projectKey
    ? projectWorkspace.activeBase
    : member
      ? (snapshot?.sessions.find((s) => s.id === member)?.physical_cwd ??
        (sessionDetail?.session.id === member ? sessionDetail.session.physical_cwd : undefined))
      : pathSelection
        ? (activeRow?.root ?? activeRow?.worktree_path)
        : snapshot?.task.origin === 'registered'
          ? snapshot.task.physical_cwd
          : undefined;
  const unresolved = !!id && !!sessionId && !selection;
  const pendingCheckout = useDelayedValue(
    unresolved && needsRoster ? checkoutLabels.loading : undefined,
    { delayInitial: true, resetKey: sessionId },
  );
  const rosterIssue = roster.error && (
    <ReadIssue query={roster} label={roster.stale ? checkoutLabels.stale : undefined} />
  );
  const recovery = (rosterIssue || pendingCheckout) && (
    <div className="sf-center-pad">
      {rosterIssue ?? pendingCheckout}
      <Button size="small" onClick={() => route.selectTaskCheckout({ kind: 'root' })}>
        {checkoutLabels.root}
      </Button>
    </div>
  );
  const scopeKey = checkoutTarget ? workspaceTargetKey(checkoutTarget) : '';
  const inspectionKind = route.inspection?.kind;
  const previewPath =
    inspectionKind === 'link' || inspectionKind === 'grant' || inspectionKind === 'browser'
      ? loadedPreviewPath
      : undefined;
  const loadedTarget = project || snapshot ? checkoutTarget : undefined;
  const terminalKey = loadedTarget && scopeKey;
  const linkedRoot = projectKey
    ? !!(worktreeId || projectPath)
    : snapshot?.task.worktree?.is_linked;
  const hasCheckoutBar = !!id && !!(activeWorkspaces.length || member || pathSelection);

  function showInFiles(path: string, openFromDiff: boolean) {
    if (openFromDiff) {
      route.openBrowserFile('project', path, {
        panel: 'files',
        onCommit: () => {
          fileBrowser.revealProjectFile(path);
          setFocusMode('none');
          if (panels.desktop) activity.open();
          else dismiss(true);
        },
      });
      return;
    }
    fileBrowser.revealProjectFile(path);
    route.tab('files');
    activity.open();
  }

  function commitFileSelection() {
    fileBrowser.clearProjectSelection();
    if (!panels.desktop) dismiss(true);
  }
  function openBrowserFile(scope: 'project' | 'host', path: string) {
    const active = route.inspection;
    if (active?.kind === 'browser' && active.scope === scope && active.path === path)
      route.closeInspection(commitFileSelection);
    else route.openBrowserFile(scope, path, { onCommit: commitFileSelection });
  }
  function openTranscriptFile(request: Parameters<typeof route.openFile>[0]) {
    route.openFile(request, commitFileSelection);
  }
  return {
    worktreeId,
    projectPath,
    projectWorkspace,
    project,
    reportPreviewPath,
    filesGitAvailable,
    projectRoute,
    route,
    checkoutSurfaceVisible,
    roster,
    member,
    pathSelection,
    checkoutTarget,

    fileBrowser,
    promoteImported,
    chatRoot,
    activeWorkspaces,
    removedWorkspaces,
    activeRow,
    registeredBase,
    unresolved,
    rosterIssue,
    recovery,
    scopeKey,
    inspectionKind,
    previewPath,
    loadedTarget,
    terminalKey,
    linkedRoot,
    hasCheckoutBar,
    showInFiles,
    openBrowserFile,
    openTranscriptFile,
  };
}
