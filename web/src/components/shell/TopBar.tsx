import { MoonOutlined, ReloadOutlined, SettingOutlined, SunOutlined } from '@ant-design/icons';
import { useMutation } from '@tanstack/react-query';
import { Alert } from 'antd';
import { lazy, memo, Suspense, useEffect, useRef, useState } from 'react';
import { ApiError } from '../../api/client';
import type { FleetActivity, ReloadResult } from '../../api/types';
import type { ThemeMode } from '../../state/theme';
import type { usePanels } from '../../state/usePanels';
import type { QuotaController } from '../../state/useQuota';
import type { StreamConnectionState } from '../../state/useWebStream';
import type { Workbench } from '../../state/useWorkbench';
import type { SettingsTab } from '../settings/SettingsModal';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import { SearchIcon } from '../ui/SearchIcons';
import { IconButton } from '../ui/ViewHeader';
import { BoardIcon, CLOSE_WORKSPACE_BOARD, WORKSPACE_BOARD } from './BoardHeader';
import { TopBarStatus } from './TopBarStatus';

// Utility actions and accessible theme hints.
const reloadLabel = 'Reload config';
const settingsLabel = 'Settings';
const themeLabel = 'Toggle theme';
const searchLabel = 'Search';
/** Shortcut hint for the global Search trigger. */
const searchTitle = 'Search history (Ctrl+K)';
const settingsLoadError = 'Settings could not be loaded.';
const quotaLoadError = 'Subscription quota could not be loaded.';

/** Settings modal stays out of the startup bundle until opened. */
const SettingsModal = lazy(() => import('../settings/SettingsModal'));
/** TopBar quota strip stays out of the startup bundle until live quota data arrives. */
const TopBarQuota = lazy(() =>
  import('./TopBarQuota').then((module) => ({ default: module.TopBarQuota })),
);

// Feedback for the last explicit configuration reload.
interface ReloadBannerState {
  /** Severity presented by the alert. */
  type: 'success' | 'warning' | 'error';
  /** Short reload result. */
  title: string;
  /** Actionable detail when the result needs explanation. */
  description?: string;
}

// Sidebar actions are owned by the responsive panel model.
type Panel = ReturnType<typeof usePanels>['chats'];

// A pane's outline and closed-only count show what is available off-screen.
function SidebarToggle({
  panel,
  count,
  failures = 0,
  toggleRef,
  projectGit,
  restoreWidth,
}: {
  /** Sidebar whose preference and actions supply the toggle. */
  panel: Panel;
  /** Unseen or active count represented when the sidebar is hidden. */
  count: number;
  /** Failed outcomes represented alongside unseen work. */
  failures?: number;
  /** Focus return target after dismissing the overlay. */
  toggleRef?: React.Ref<HTMLButtonElement>;
  /** Project capability; undefined describes the chat Inspector. */
  projectGit?: boolean;
  /** Present while full-width focus covers the docked sidebars. */
  restoreWidth?: () => void;
}) {
  const effectiveVisible = !restoreWidth && panel.visible;
  const left = panel.side === 'Chats';
  const surface = left
    ? panel.side
    : inspectorSurfaces[projectGit === undefined ? 'chat' : projectGit ? 'git' : 'folder'];
  const notice =
    !effectiveVisible && count
      ? ` · ${count} ${left ? 'new' : 'active'}${failures ? ` · ${failures} failure${failures === 1 ? '' : 's'}` : ''}`
      : '';
  return (
    <IconButton
      ref={toggleRef}
      className="sf-sidebar-toggle"
      aria-expanded={effectiveVisible}
      icon={
        <svg
          aria-hidden="true"
          width="17"
          height="17"
          viewBox="0 0 20 20"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.5"
        >
          {effectiveVisible && (
            <rect
              x={left ? 2.4 : 12.6}
              y="3.6"
              width="5"
              height="12.8"
              rx="1.2"
              fill="currentColor"
              stroke="none"
              opacity="0.85"
            />
          )}
          <rect x="1.8" y="3" width="16.4" height="14" rx="2.2" />
          <path d={left ? 'M7.4 3v14' : 'M12.6 3v14'} />
        </svg>
      }
      label={surface + notice}
      title={(effectiveVisible ? 'Hide ' : 'Show ') + (left ? 'chats' : surface) + notice}
      onClick={
        restoreWidth
          ? () => {
              restoreWidth();
              panel.open();
            }
          : panel.toggle
      }
    >
      {!effectiveVisible && count > 0 && (
        <b aria-hidden="true" data-state={failures ? 'failed' : left ? 'finished' : 'active'}>
          {count}
        </b>
      )}
    </IconButton>
  );
}

/** Views controlled by the right inspector toggle. */
const inspectorSurfaces = {
  chat: 'Activity, Changes, Files, and Terminal',
  git: 'Changes, Files, and Terminal',
  folder: 'Files and Terminal',
};

// Opens the tabbed Settings modal and restores toolbar focus on dismissal.
function SendingSettings({
  sending,
  quota,
  settings: [activeTab, setActiveTab],
}: Pick<TopBarProps, 'sending' | 'quota' | 'settings'>) {
  const trigger = useRef<HTMLButtonElement>(null);
  const open = activeTab !== null;
  const restoreFocus = () => {
    trigger.current?.focus();
    // Re-apply focus on the next frame after AntD modal unmount releases its focus trap.
    requestAnimationFrame(() => trigger.current?.focus());
  };
  const dismiss = () => {
    setActiveTab(null);
    restoreFocus();
  };
  useEffect(() => {
    if (!open) return;
    // Bubble-phase fallback handles Escape dispatched outside the modal dialog (e.g. on window)
    // without preempting nested Select dropdowns inside the modal.
    function close(e: KeyboardEvent) {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      if (document.querySelector('.ant-select-dropdown:not(.ant-select-dropdown-hidden)')) return;
      e.preventDefault();
      setActiveTab(null);
      trigger.current?.focus();
      requestAnimationFrame(() => trigger.current?.focus());
    }
    window.addEventListener('keydown', close);
    return () => window.removeEventListener('keydown', close);
  }, [open, setActiveTab]);
  return (
    <>
      <IconButton
        ref={trigger}
        label={settingsLabel}
        aria-expanded={open}
        icon={<SettingOutlined />}
        onClick={() => setActiveTab(open ? null : 'general')}
      />
      {activeTab !== null && (
        <ChunkErrorBoundary errorTitle={settingsLoadError}>
          <Suspense fallback={null}>
            <SettingsModal
              activeTab={activeTab}
              onSelectTab={setActiveTab}
              sending={sending}
              quota={quota}
              onClose={dismiss}
              afterClose={restoreFocus}
            />
          </Suspense>
        </ChunkErrorBoundary>
      )}
    </>
  );
}

// Connection feedback, workspace navigation and global actions.
export interface TopBarProps {
  /** Live connection state controlling reconnect and reload availability. */
  connectionState: StreamConnectionState;
  /** Unfiltered daemon-wide active agent summary when available. */
  activity?: FleetActivity;
  /** Shared subscription quota controller when mounted from the live shell. */
  quota?: QuotaController;
  /** Currently selected task ID for highlighting in the global activity popover. */
  selectedTaskId?: string;
  /** Navigates to an active task chosen from the global activity popover. */
  onSelectActivityTask?: (taskId: string, projectKey: string) => void;
  /** Workspace side panes, absent on routes without docked navigation. */
  navigation: {
    /** Chat list visibility and toggle state. */
    chats: Panel;
    /** Inspector visibility and toggle state. */
    activity: Panel;
    /** Project capability; undefined describes the chat Inspector. */
    projectGit?: boolean;
    /** Focus return target when dismissing the inspector. */
    inspectorButton: React.Ref<HTMLButtonElement>;
    /** Chats with unseen outcomes. */
    unseen: number;
    /** Failed sessions in the inspector. */
    failures: number;
    /** Active sessions in the inspector. */
    active: number;
    /** Exits full-width focus before opening a sidebar. */
    restoreWidth?: () => void;
  } | null;
  /** Whether the workspace board is covering the panes. */
  boardOpen: boolean;
  /** Trigger used when dismissing the board. */
  boardButtonRef: React.Ref<HTMLButtonElement>;
  /** Opens or dismisses the workspace board. */
  onToggleBoard: () => void;
  /** Current submit operation, if any. */
  sending: Workbench['sending'];
  /** Opens global search when available; absence hides the control. */
  onSearch?: (invoker: HTMLElement) => void;
  /** Controls the active Settings tab externally when search requests diagnostics. */
  settings: [SettingsTab | null, (tab: SettingsTab | null) => void];
  /** Active color theme. */
  themeMode: ThemeMode;
  /** Switches between light and dark themes. */
  onToggleTheme: () => void;
  /** Reloads the daemon configuration and supplies feedback. */
  onReloadConfig: () => Promise<ReloadResult>;
  /** Reopens the live connection. */
  onReconnect: () => void;
}

// Keeps global controls and connection feedback in stable positions.
export const TopBar = memo(function TopBar({
  connectionState,
  activity,
  quota,
  selectedTaskId,
  onSelectActivityTask,
  navigation,
  boardOpen,
  boardButtonRef,
  onToggleBoard,
  sending,
  settings,
  onSearch,
  themeMode,
  onToggleTheme,
  onReloadConfig,
  onReconnect,
}: TopBarProps) {
  const [reloadBanner, setReloadBanner] = useState<ReloadBannerState | null>(null);
  const reloadInFlightRef = useRef(false);

  const reloadMutation = useMutation({
    mutationFn: onReloadConfig,
    onSuccess: (result) => {
      if (result.warning) {
        setReloadBanner({
          type: 'warning',
          title: 'Configuration reloaded with warning',
          description: result.warning,
        });
      } else {
        setReloadBanner({
          type: 'success',
          title: 'Configuration reloaded.',
        });
      }
    },
    onError: (err) => {
      const detail =
        err instanceof ApiError
          ? err.detail
          : err instanceof Error
            ? err.message
            : 'Unknown reload error';
      setReloadBanner({
        type: 'error',
        title: 'Configuration reload failed',
        description: detail,
      });
    },
    onSettled: () => {
      reloadInFlightRef.current = false;
    },
  });

  const handleReloadClick = () => {
    if (reloadInFlightRef.current || reloadMutation.isPending) {
      return;
    }
    reloadInFlightRef.current = true;
    reloadMutation.mutate();
  };

  return (
    <div className="sf-topbar-wrap">
      <header className="sf-topbar">
        <div className="sf-topbar-left">
          <span className="sf-brand">
            <img src="/favicon.svg" alt="Subfleet" width="21" height="21" />
            <span aria-hidden="true">Subfleet</span>
          </span>
          <TopBarStatus
            connectionState={connectionState}
            activity={activity}
            selectedTaskId={selectedTaskId}
            onReconnect={onReconnect}
            onSelectTask={onSelectActivityTask}
          />
          {quota?.live && quota.visibleSubscriptions.length > 0 && (
            <ChunkErrorBoundary errorTitle={quotaLoadError}>
              <Suspense fallback={null}>
                <TopBarQuota quota={quota} />
              </Suspense>
            </ChunkErrorBoundary>
          )}
        </div>

        <div className="sf-topbar-right">
          {onSearch && (
            <IconButton
              label={searchLabel}
              title={searchTitle}
              icon={<SearchIcon />}
              onClick={(event) => onSearch(event.currentTarget)}
            />
          )}
          <IconButton
            ref={boardButtonRef}
            className="sf-board-toggle"
            icon={<BoardIcon />}
            label={WORKSPACE_BOARD}
            title={boardOpen ? CLOSE_WORKSPACE_BOARD : WORKSPACE_BOARD}
            aria-pressed={boardOpen}
            onClick={onToggleBoard}
          />
          <span className="sf-view-header-divider" aria-hidden="true" />
          <IconButton
            icon={<ReloadOutlined />}
            label={reloadLabel}
            loading={reloadMutation.isPending}
            disabled={reloadMutation.isPending || connectionState !== 'live'}
            onClick={handleReloadClick}
          />
          <SendingSettings sending={sending} quota={quota} settings={settings} />
          <IconButton
            icon={themeMode === 'dark' ? <SunOutlined /> : <MoonOutlined />}
            onClick={onToggleTheme}
            label={themeLabel}
            title={themeMode === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
          />
          {navigation && (
            <>
              <span className="sf-view-header-divider" aria-hidden="true" />
              <SidebarToggle
                panel={navigation.chats}
                restoreWidth={navigation.restoreWidth}
                count={navigation.unseen}
                failures={navigation.failures}
              />
              <SidebarToggle
                toggleRef={navigation.inspectorButton}
                panel={navigation.activity}
                restoreWidth={navigation.restoreWidth}
                projectGit={navigation.projectGit}
                count={navigation.active}
              />
            </>
          )}
        </div>
      </header>

      {reloadBanner ? (
        <Alert
          type={reloadBanner.type}
          banner
          showIcon
          closable
          onClose={() => setReloadBanner(null)}
          title={reloadBanner.title}
          description={reloadBanner.description}
        />
      ) : null}
    </div>
  );
});
