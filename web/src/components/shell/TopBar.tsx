import {
  LoadingOutlined,
  MoonOutlined,
  ReloadOutlined,
  SettingOutlined,
  SunOutlined,
} from '@ant-design/icons';
import { useMutation } from '@tanstack/react-query';
import { Alert, type MenuProps } from 'antd';
import { lazy, memo, type RefObject, Suspense, useEffect, useRef, useState } from 'react';
import { ApiError } from '../../api/client';
import type { FleetActivity, ReloadResult } from '../../api/types';
import type { ThemeMode } from '../../state/theme';
import type { NotificationPreferences } from '../../state/useNotifications';
import type { usePanels } from '../../state/usePanels';
import type { ProjectGroupsScope } from '../../state/useProjectGroups';
import type { QuotaController } from '../../state/useQuota';
import type { StreamConnectionState } from '../../state/useWebStream';
import type { Workbench } from '../../state/useWorkbench';
import {
  ProjectGroupSwitcher,
  type ProjectGroupSwitcherMode,
} from '../projectgroups/ProjectGroupSwitcher';
import type { SettingsTab } from '../settings/SettingsModal';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import { SearchIcon } from '../ui/SearchIcons';
import { isBelowWidth, useElementWidth } from '../ui/useElementWidth';
import { ActionOverflowMenu, IconButton } from '../ui/ViewHeader';
import { BoardIcon, CLOSE_WORKSPACE_BOARD, WORKSPACE_BOARD } from './BoardHeader';
import { TopBarStatus } from './TopBarStatus';

// Utility actions and accessible theme hints.
const reloadLabel = 'Reload config';
const settingsLabel = 'Settings';
const themeLabel = 'Toggle theme';
const lightThemeLabel = 'Switch to light theme';
const darkThemeLabel = 'Switch to dark theme';
const searchLabel = 'Search';
/** Shortcut hint for the global Search trigger. */
const searchTitle = 'Search history (Ctrl+K)';
const settingsLoadError = 'Settings could not be loaded.';
const quotaLoadError = 'Subscription quota could not be loaded.';
/** Width threshold below which TopBar collapses daemon utilities into the overflow menu and compacts the group switcher to an icon. */
const TOPBAR_UTILITY_OVERFLOW_WIDTH = 480;
/** Minimum bar width for displaying the separate project-group reset button beside the trigger. */
const TOPBAR_GROUP_RESET_MIN_WIDTH = 540;
/** Minimum bar width for stepping TopBarQuota from icon mode up to its compact pill tier. */
const TOPBAR_QUOTA_PILL_MIN_WIDTH = 680;
/** Minimum bar width for full desktop quota micro-bars plus per-subscription allowance. */
const TOPBAR_QUOTA_FULL_MIN_WIDTH = 1080;
const TOPBAR_QUOTA_BASE_WIDTH = 640;
const TOPBAR_QUOTA_PER_SUBSCRIPTION_WIDTH = 185;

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

// Hosts the tabbed Settings modal and restores focus to whichever TopBar trigger opened it.
function SettingsHost({
  sending,
  notifications,
  quota,
  settings: [activeTab, setActiveTab],
  triggerRef,
}: Pick<TopBarProps, 'sending' | 'notifications' | 'quota' | 'settings'> & {
  /** Active TopBar trigger (Settings button or overflow menu trigger) receiving focus on close. */
  triggerRef: RefObject<HTMLButtonElement | null>;
}) {
  const open = activeTab !== null;
  const restoreFocus = () => {
    triggerRef.current?.focus();
    // Re-apply focus on the next frame after AntD modal unmount releases its focus trap.
    requestAnimationFrame(() => triggerRef.current?.focus());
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
      triggerRef.current?.focus();
      requestAnimationFrame(() => triggerRef.current?.focus());
    }
    window.addEventListener('keydown', close);
    return () => window.removeEventListener('keydown', close);
  }, [open, setActiveTab, triggerRef]);
  if (activeTab === null) return null;
  return (
    <ChunkErrorBoundary errorTitle={settingsLoadError}>
      <Suspense fallback={null}>
        <SettingsModal
          activeTab={activeTab}
          onSelectTab={setActiveTab}
          sending={sending}
          notifications={notifications}
          quota={quota}
          onClose={dismiss}
          afterClose={restoreFocus}
        />
      </Suspense>
    </ChunkErrorBoundary>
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
  /** Shared browser-local project groups scope for the TopBar switcher. */
  projectGroups?: ProjectGroupsScope;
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
  /** Browser-local tab and sound notification preferences. */
  notifications: NotificationPreferences;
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
  projectGroups,
  selectedTaskId,
  onSelectActivityTask,
  navigation,
  boardOpen,
  boardButtonRef,
  onToggleBoard,
  sending,
  notifications,
  settings,
  onSearch,
  themeMode,
  onToggleTheme,
  onReloadConfig,
  onReconnect,
}: TopBarProps) {
  const [reloadBanner, setReloadBanner] = useState<ReloadBannerState | null>(null);
  const reloadInFlightRef = useRef(false);
  const settingsTriggerRef = useRef<HTMLButtonElement>(null);
  const [barRef, barWidth] = useElementWidth<HTMLElement>();
  const compactUtilities = isBelowWidth(barWidth, TOPBAR_UTILITY_OVERFLOW_WIDTH);
  const [activeSettingsTab, setActiveSettingsTab] = settings;
  const settingsOpen = activeSettingsTab !== null;
  const subscriptionCount = quota?.live ? quota.visibleSubscriptions.length : 0;
  // Single bar-width owner coordinates utility overflow, group switcher tiers, and quota tiers.
  const groupSwitcherMode: ProjectGroupSwitcherMode =
    barWidth > 0 && barWidth < TOPBAR_UTILITY_OVERFLOW_WIDTH
      ? 'icon'
      : barWidth > 0 && barWidth < TOPBAR_GROUP_RESET_MIN_WIDTH
        ? 'no-reset'
        : 'full';
  const quotaCompactMode =
    barWidth === 0
      ? undefined
      : barWidth < TOPBAR_QUOTA_PILL_MIN_WIDTH
        ? ('icon' as const)
        : barWidth <
            Math.max(
              TOPBAR_QUOTA_FULL_MIN_WIDTH,
              TOPBAR_QUOTA_BASE_WIDTH + subscriptionCount * TOPBAR_QUOTA_PER_SUBSCRIPTION_WIDTH,
            )
          ? ('pill' as const)
          : undefined;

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

  const reloadDisabled = reloadMutation.isPending || connectionState !== 'live';
  const themeActionLabel = themeMode === 'dark' ? lightThemeLabel : darkThemeLabel;
  const themeIcon = themeMode === 'dark' ? <SunOutlined /> : <MoonOutlined />;
  const themeMenuIcon =
    themeMode === 'dark' ? <SunOutlined aria-hidden /> : <MoonOutlined aria-hidden />;
  const utilityMenuItems: NonNullable<MenuProps['items']> = [
    {
      key: 'reload',
      icon: reloadMutation.isPending ? (
        <LoadingOutlined spin aria-hidden />
      ) : (
        <ReloadOutlined aria-hidden />
      ),
      label: reloadLabel,
      disabled: reloadDisabled,
      onClick: handleReloadClick,
    },
    {
      key: 'settings',
      icon: <SettingOutlined aria-hidden />,
      label: settingsLabel,
      onClick: () => setActiveSettingsTab(settingsOpen ? null : 'general'),
    },
    {
      key: 'theme',
      icon: themeMenuIcon,
      label: themeActionLabel,
      onClick: onToggleTheme,
    },
  ];

  return (
    <div className="sf-topbar-wrap">
      <header ref={barRef} className="sf-topbar" data-compact-left={compactUtilities || undefined}>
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
          {projectGroups && (
            <>
              {!compactUtilities && <span className="sf-view-header-divider" aria-hidden="true" />}
              <ProjectGroupSwitcher
                scope={projectGroups}
                mode={groupSwitcherMode}
                onManageGroups={() => setActiveSettingsTab('groups')}
              />
            </>
          )}
          {quota?.live && quota.visibleSubscriptions.length > 0 && (
            <ChunkErrorBoundary errorTitle={quotaLoadError}>
              <Suspense fallback={null}>
                <TopBarQuota quota={quota} compactMode={quotaCompactMode} />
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
          {compactUtilities ? (
            <ActionOverflowMenu buttonRef={settingsTriggerRef} items={utilityMenuItems} />
          ) : (
            <>
              <span className="sf-view-header-divider" aria-hidden="true" />
              <IconButton
                icon={<ReloadOutlined />}
                label={reloadLabel}
                loading={reloadMutation.isPending}
                disabled={reloadDisabled}
                onClick={handleReloadClick}
              />
              <IconButton
                ref={settingsTriggerRef}
                label={settingsLabel}
                aria-expanded={settingsOpen}
                icon={<SettingOutlined />}
                onClick={() => setActiveSettingsTab(settingsOpen ? null : 'general')}
              />
              <IconButton
                icon={themeIcon}
                onClick={onToggleTheme}
                label={themeLabel}
                title={themeActionLabel}
              />
            </>
          )}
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
      <SettingsHost
        sending={sending}
        notifications={notifications}
        quota={quota}
        settings={settings}
        triggerRef={settingsTriggerRef}
      />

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
