import { startTransition, useCallback, useRef, useState } from 'react';
import type { Location } from 'react-router';
import { parseWorkbenchInspection } from '../../state/navigationHistory';
import { usePanels } from '../../state/usePanels';
import type { LaunchPreset } from '../../state/useWorkbench';

/** The workspace may temporarily show only the center stage or the terminal. */
type FocusMode = 'none' | 'center' | 'terminal';
/** Own panel visibility, focus modes and overlay controls. */
export function useShellLayout(location: Location) {
  const centerStageActive = !!parseWorkbenchInspection(location);
  const [addingProject, setAddingProject] = useState(false);
  const [launchPreset, setLaunchPreset] = useState<LaunchPreset>();
  const panels = usePanels(centerStageActive);
  const [focusMode, setFocusMode] = useState<FocusMode>('none');
  const terminalExpanded = panels.desktop && focusMode === 'terminal';
  const [emptiedTerminalScopes] = useState(() => new Set<string>());
  const [boardOpen, setBoardOpen] = useState(false);
  const boardButtonRef = useRef<HTMLButtonElement>(null);
  const focusBoardFrame = useCallback((frame: HTMLElement | null) => {
    frame?.focus({ preventScroll: true });
  }, []);
  const review = useRef<HTMLElement>(null);
  const inspectorButton = useRef<HTMLButtonElement>(null);
  const { chats, activity, overlay, dismiss } = panels;
  const centerExposed = !boardOpen && !overlay && focusMode !== 'terminal';
  const timelineVisible = centerExposed && !centerStageActive;
  const closeOverlay = overlay === 'Chats' ? chats.close : activity.close;
  const inspectorCovered = boardOpen || overlay === 'Chats' || focusMode === 'center';
  const filesExposed = activity.visible && !inspectorCovered;
  const canFocusCenter =
    panels.desktop && (focusMode === 'center' || chats.visible || activity.visible);
  const returnFocus = useRef<Element | null>(null);
  // Navigation uncovers the destination without restoring the previous review's focus.
  const uncoverSelection = useCallback(() => {
    returnFocus.current = null;
    setFocusMode('none');
    dismiss();
    startTransition(() => setBoardOpen(false));
  }, [dismiss]);

  const closeBoard = useCallback(() => {
    setBoardOpen(false);
    boardButtonRef.current?.focus({ preventScroll: true });
  }, []);

  const handleRestoreWidth = useCallback(() => setFocusMode('none'), []);
  const handleToggleBoard = useCallback(() => {
    if (boardOpen) {
      closeBoard();
      return;
    }
    setBoardOpen(true);
  }, [boardOpen, closeBoard]);
  const handleOpenAddProject = useCallback(() => setAddingProject(true), []);
  return {
    centerStageActive,
    addingProject,
    setAddingProject,
    launchPreset,
    setLaunchPreset,
    panels,
    focusMode,
    setFocusMode,
    terminalExpanded,
    emptiedTerminalScopes,
    boardOpen,
    setBoardOpen,
    boardButtonRef,
    focusBoardFrame,
    review,
    inspectorButton,
    chats,
    activity,
    overlay,
    dismiss,
    centerExposed,
    timelineVisible,
    closeOverlay,
    inspectorCovered,
    filesExposed,
    canFocusCenter,
    returnFocus,
    uncoverSelection,
    closeBoard,
    handleRestoreWidth,
    handleToggleBoard,
    handleOpenAddProject,
  };
}
