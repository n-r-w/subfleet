import { useCallback, useEffect, useEffectEvent, useLayoutEffect, useMemo, useRef } from 'react';
import { useNavigate, useNavigationType } from 'react-router';
import type { TaskCard } from '../../api/types';
import { useNavigationHistory } from '../../state/NavigationHistoryContext';
import { projectDestination, taskDestination } from '../../state/useReview';
import { useTryCloseForegroundFind } from '../find/FindShortcutContext';
import { hasVisibleOverlayPopup } from '../ui/overlayPopup';
import type { useShellConversation } from './useShellConversation';
import type { useShellLayout } from './useShellLayout';
import type { useShellLive } from './useShellLive';
import type { useShellWorkspace } from './useShellWorkspace';

/** Coordinate history commits, focus restoration and keyboard dismissal. */
export function useShellNavigation(
  conversation: ReturnType<typeof useShellConversation>,
  layout: ReturnType<typeof useShellLayout>,
  workspace: ReturnType<typeof useShellWorkspace>,
  live: ReturnType<typeof useShellLive>,
) {
  const { sessionId, projectKey, location, chatList, viewingSession, activeSubagents } =
    conversation;
  const {
    centerStageActive,
    panels,
    focusMode,
    setFocusMode,
    boardOpen,
    setBoardOpen,
    review,
    inspectorButton,
    chats,
    activity,
    overlay,
    dismiss,
    closeOverlay,
    returnFocus,
    uncoverSelection,
    closeBoard,
    handleRestoreWidth,
  } = layout;
  const { worktreeId, projectPath, projectRoute, route, inspectionKind, terminalKey } = workspace;
  const { memory, scopedUnseen, failures } = live;
  const navigate = useNavigate();
  const history = useNavigationHistory();
  const navigationType = useNavigationType();
  const previousVisit = useRef(history.visitId);
  useLayoutEffect(() => {
    if (previousVisit.current === history.visitId) return;
    previousVisit.current = history.visitId;
    setBoardOpen(false);
    memory.closeSearch(false);
    if (focusMode === 'terminal' && (centerStageActive || navigationType === 'POP'))
      setFocusMode('none');
    if (!panels.desktop && (centerStageActive || boardOpen)) dismiss(centerStageActive);
    if (!viewingSession) returnFocus.current = null;
  }, [
    history.visitId,
    memory.closeSearch,
    focusMode,
    centerStageActive,
    navigationType,
    panels.desktop,
    dismiss,
    viewingSession,
    boardOpen,
    setBoardOpen,
    returnFocus,
    setFocusMode,
  ]);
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
  }, [focusMode, panels.desktop, route.panel, terminalKey, inspectionKind, setFocusMode]);
  const pushOwner = useCallback(
    (dest: string, run: () => void) => {
      const state = history.buildPushState();
      history.stageCommand({ targetVisitId: state.nav.visitId, run });
      void navigate(dest, { state });
    },
    [history, navigate],
  );
  const selectProject = useCallback(
    (next: TaskCard['project']) => {
      const reveal = () => {
        if (activity.fixed) activity.open();
        else dismiss();
      };
      if (next.key === projectKey && !centerStageActive) return reveal();
      pushOwner(
        projectDestination({ projectKey: next.key, isGit: next.is_git }, location.search),
        reveal,
      );
    },
    [projectKey, centerStageActive, pushOwner, location.search, activity, dismiss],
  );
  const handleSelectSession = useCallback(
    (target: string) => route.select(target, () => dismiss()),
    [route, dismiss],
  );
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
  }, [viewingSession, sessionId, review, returnFocus, inspectorButton]);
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
    else if (centerStageActive || viewingSession) route.historyActions.back?.();
  });
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => handleEscape(event);
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);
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
      inspectorButton,
    ],
  );
  const handleSelectActivityTask = useCallback(
    (taskId: string, targetProjectKey: string) => {
      pushOwner(taskDestination(taskId, location.search), () => {
        uncoverSelection();
        chatList.revealProject(targetProjectKey);
      });
    },
    [pushOwner, location.search, uncoverSelection, chatList],
  );
  const handleSelectChat = useCallback(() => {
    setFocusMode('none');
    dismiss();
  }, [dismiss, setFocusMode]);
  const openSettings = memory.settings[1];
  const handleOpenGroupSettings = useCallback(() => openSettings('groups'), [openSettings]);
  const handleOpenProjectSettings = useCallback(
    (project: TaskCard['project']) =>
      pushOwner(
        projectDestination({ projectKey: project.key, isGit: project.is_git }, location.search, {
          checkout: project.key === projectKey ? worktreeId : undefined,
          worktreePath: project.key === projectKey ? projectPath : undefined,
        }),
        () => {
          if (activity.fixed) activity.open();
          else dismiss();
        },
      ),
    [pushOwner, location.search, projectKey, worktreeId, projectPath, activity, dismiss],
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
      if (target === sessionId) route.closeToRoot();
      else handleSelectSession(target);
    },
    [sessionId, route, handleSelectSession],
  );
  return {
    selectProject,
    handleSelectSession,
    topBarNavigation,
    handleSelectActivityTask,
    handleSelectChat,
    handleOpenGroupSettings,
    handleOpenProjectSettings,
    openGlobalSearch,
    handleSearchProject,
    handleSelectInspectorSession,
  };
}
