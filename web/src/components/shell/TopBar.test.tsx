import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../../api/client';
import type { ReloadResult } from '../../api/types';
import type { ProjectGroupsScope } from '../../state/useProjectGroups';
import { stubElementWidth } from '../../test/layout';
import type { SettingsTab } from '../settings/SettingsModal';
import settingsModalStyles from '../settings/settings-modal.css?inline';
import { FeedbackProvider } from '../ui/FeedbackProvider';
import activityStyles from './ActivityPopover.module.css';
import { TopBar } from './TopBar';

/** Supplies the same controlled Settings state as the workbench shell. */
function StatefulTopBar(props: Omit<Parameters<typeof TopBar>[0], 'settings'>) {
  const settings = useState<SettingsTab | null>(null);
  return (
    <FeedbackProvider>
      <TopBar {...props} settings={settings} />
    </FeedbackProvider>
  );
}

/** Mounts the toolbar with mocked operator actions. */
function renderTopBar(
  postReloadFn: () => Promise<ReloadResult>,
  overrides: Partial<Parameters<typeof TopBar>[0]> = {},
) {
  const queryClient = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  });
  return render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <QueryClientProvider client={queryClient}>
        <StatefulTopBar
          connectionState="live"
          themeMode="dark"
          onToggleTheme={vi.fn()}
          onReloadConfig={postReloadFn}
          historyActions={{}}
          navigation={null}
          boardOpen={false}
          boardButtonRef={null}
          onToggleBoard={vi.fn()}
          sending={['queue', vi.fn()]}
          notifications={{
            enabled: false,
            intervalSeconds: 30,
            setEnabled: vi.fn(),
            setIntervalSeconds: vi.fn(),
          }}
          onReconnect={vi.fn()}
          {...overrides}
        />
      </QueryClientProvider>
    </ConfigProvider>,
  );
}

describe('TopBar reload config and status indicators', () => {
  // Sidebar counts describe hidden activity without duplicating open panels.
  it('orders panel toggles after utilities and only announces closed panel counts', async () => {
    // Arrange one open and one closed sidebar.
    const toggle = vi.fn();
    const theme = vi.fn();
    const toggleBoard = vi.fn();
    const updateSending = vi.fn();
    const controls = {
      fixed: true,
      open: vi.fn(),
      toggle,
      close: vi.fn(),
      width: 260,
      min: 200,
      max: 420,
      resize: vi.fn(),
      reset: vi.fn(),
    };
    renderTopBar(vi.fn(), {
      onToggleTheme: theme,
      boardOpen: true,
      onToggleBoard: toggleBoard,
      sending: ['queue', updateSending],
      navigation: {
        chats: { ...controls, visible: true, side: 'Chats' },
        activity: { ...controls, visible: false, side: 'Activity' },
        inspectorButton: null,
        unseen: 1,
        failures: 0,
        active: 2,
      },
    });
    // Assert toolbar order and matching tooltip/accessible labels.
    const buttons = screen.getAllByRole('button');
    expect(buttons.map((b) => b.getAttribute('aria-label'))).toEqual([
      'Back',
      'Forward',
      'Workspace board',
      'Reload config',
      'Settings',
      'Toggle theme',
      'Chats',
      'Activity, Changes, Files, and Terminal · 2 active',
    ]);
    const board = screen.getByRole('button', { name: 'Workspace board', pressed: true });
    expect(board).toHaveAttribute('title', 'Close workspace board');
    expect(board.nextElementSibling).toHaveClass('sf-view-header-divider');
    fireEvent.click(board);
    expect(toggleBoard).toHaveBeenCalledOnce();
    const chats = screen.getByRole('button', { name: 'Chats' });
    const activity = screen.getByRole('button', {
      name: 'Activity, Changes, Files, and Terminal · 2 active',
    });
    expect(chats).toHaveAttribute('aria-expanded', 'true');
    expect(chats).not.toHaveTextContent('1');
    expect(activity).toHaveTextContent('2');
    // Act and assert that the relocated panel toggle still delegates.
    fireEvent.click(chats);
    expect(toggle).toHaveBeenCalledOnce();

    // Act: change a sending preference using the same toolbar and close with Escape.
    const settings = screen.getByRole('button', { name: 'Settings' });
    fireEvent.click(settings);
    expect(await screen.findByRole('radio', { name: 'Queue' })).toBeChecked();
    fireEvent.click(screen.getByRole('radio', { name: 'Steer' }));
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(updateSending).toHaveBeenCalledWith('steer');
    expect(settings).toHaveFocus();
    fireEvent.click(screen.getByRole('button', { name: 'Toggle theme' }));
    expect(theme).toHaveBeenCalledOnce();
  });

  // Verifies in-flight duplicate click guard and success notification placement.
  it('blocks duplicate reload submissions while in flight and shows success at the bottom right', async () => {
    // Arrange deferred reload promise.
    let resolveReload!: (value: ReloadResult) => void;
    const reloadSpy = vi.fn(
      () =>
        new Promise<ReloadResult>((resolve) => {
          resolveReload = resolve;
        }),
    );
    renderTopBar(reloadSpy);

    const button = screen.getByRole('button', { name: /reload config/i });

    // Act click twice rapidly while the first request is still pending.
    fireEvent.click(button);
    fireEvent.click(button);

    // Assert only one request was dispatched and button is disabled while pending.
    await waitFor(() => {
      expect(reloadSpy).toHaveBeenCalledTimes(1);
      expect(button).toBeDisabled();
    });
    // Clicking again while pending still does not trigger a second call.
    fireEvent.click(button);
    expect(reloadSpy).toHaveBeenCalledTimes(1);

    // Act resolve with success.
    resolveReload({ applied: true });

    // Assert success appears in the shared notification area and the button re-enables.
    const success = await screen.findByText(/configuration reloaded/i);
    expect(success.closest('.ant-notification-bottomRight')).toBeInTheDocument();
    expect(button).not.toBeDisabled();
  });

  // Verifies warning notification displays warning detail returned by daemon.
  it('renders warning notification when reload succeeds with a non-fatal warning', async () => {
    // Arrange
    const reloadSpy = vi.fn().mockResolvedValue({
      applied: true,
      warning: 'unused backend warning',
    });
    renderTopBar(reloadSpy);

    // Act
    fireEvent.click(screen.getByRole('button', { name: /reload config/i }));

    // Assert
    const detail = await screen.findByText('unused backend warning');
    const notice = detail.closest('.ant-notification-notice-warning');
    expect(notice?.closest('.ant-notification-bottomRight')).toBeInTheDocument();
  });

  // Verifies error notification displays API error message on failure.
  it('renders error notification when reload fails with ApiError', async () => {
    // Arrange
    const reloadSpy = vi.fn().mockRejectedValue(new ApiError(400, 'invalid yaml at line 12'));
    renderTopBar(reloadSpy);

    // Act
    fireEvent.click(screen.getByRole('button', { name: /reload config/i }));

    // Assert
    const detail = await screen.findByText('invalid yaml at line 12');
    const notice = detail.closest('.ant-notification-notice-error');
    expect(notice?.closest('.ant-notification-bottomRight')).toBeInTheDocument();
  });

  // A disconnected Workbench offers reconnect rather than a live-only reload or stale activity.
  it('replaces the connected indicator with a reconnect button, hides activity, and disables reload when disconnected', () => {
    // Arrange a reconnect handler and active fleet summary in the disconnected toolbar.
    const onReconnect = vi.fn();
    renderTopBar(vi.fn(), {
      connectionState: 'disconnected',
      onReconnect,
      activity: {
        running_chats: 1,
        active_subagents: 1,
        items: [
          {
            id: 'chat-1',
            kind: 'managed',
            title: 'Active chat',
            project_key: 'p_alpha',
            project_name: 'alpha',
            running_chat: true,
            active_subagents: 1,
          },
        ],
      },
    });

    // Assert disconnected reconnect button, no stale activity trigger, and reload disabled.
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByRole('status')).toBeNull();
    expect(screen.queryByRole('button', { name: /active agents/i })).toBeNull();
    expect(screen.getByRole('button', { name: /reload config/i })).toBeDisabled();
    expect(screen.getByAltText('Subfleet')).toHaveAttribute('src', '/favicon.svg');

    // Act by clicking the connection action.
    fireEvent.click(screen.getByRole('button', { name: 'Reconnect' }));

    // Assert it requests a reconnect.
    expect(onReconnect).toHaveBeenCalledTimes(1);
  });

  // Connecting state exposes a non-interactive status indicator, hides stale activity, and disables reload.
  it('shows a non-interactive connecting status and hides global activity while connecting', () => {
    // Arrange a connecting toolbar carrying cached active agents.
    renderTopBar(vi.fn(), {
      connectionState: 'connecting',
      activity: {
        running_chats: 1,
        active_subagents: 0,
        items: [
          {
            id: 'chat-1',
            kind: 'managed',
            title: 'Working',
            project_key: 'p_alpha',
            project_name: 'alpha',
            running_chat: true,
            active_subagents: 0,
          },
        ],
      },
    });

    // Assert connecting renders a non-interactive status and hides the activity trigger.
    const connecting = screen.getByRole('status', { name: 'Reconnecting…' });
    expect(connecting.tagName).not.toBe('BUTTON');
    expect(screen.queryByRole('button', { name: /active agents/i })).toBeNull();
    expect(screen.getByRole('button', { name: /reload config/i })).toBeDisabled();
  });

  // Live idle state exposes a non-interactive Connected status and opens an empty-state popover.
  it('opens an idle popover confirming no active chats or subagents when live', async () => {
    // Arrange a live toolbar with zero active agents.
    renderTopBar(vi.fn(), {
      connectionState: 'live',
      activity: { running_chats: 0, active_subagents: 0, items: [] },
    });

    const connected = screen.getByRole('status', { name: 'Connected' });
    expect(connected.tagName).not.toBe('BUTTON');
    const trigger = screen.getByRole('button', { name: 'No active agents' });
    expect(trigger).not.toHaveTextContent(/\d/);

    // Act by opening the popover.
    fireEvent.click(trigger);

    // Assert the idle status and empty state message render inside the dialog and focus moves into the dialog.
    const dialog = await screen.findByRole('dialog', { name: 'Active agents' });
    expect(dialog).toHaveTextContent('Idle');
    expect(dialog).toHaveTextContent('No running chats or subagents.');
    await waitFor(() => expect(dialog).toHaveFocus());

    // Act by pressing Escape.
    fireEvent.keyDown(document, { key: 'Escape' });

    // Assert the popover closes and focus returns to the trigger.
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Active agents' })).toBeNull());
    expect(trigger).toHaveFocus();
  });

  // Active global activity distinguishes running vs child-only managed rows, focuses the first row, exposes tooltips, and navigates on click.
  it('displays combined active count, metadata breakdown, and navigates to the selected task', async () => {
    // Arrange running managed, child-only managed, untitled managed, and external active entries.
    const onSelectActivityTask = vi.fn();
    renderTopBar(vi.fn(), {
      connectionState: 'live',
      selectedTaskId: 'chat-1',
      onSelectActivityTask,
      activity: {
        running_chats: 2,
        active_subagents: 4,
        items: [
          {
            id: 'chat-1',
            kind: 'managed',
            title: 'Implement topbar',
            configuration: 'antigravity',
            project_key: 'p_subfleet',
            project_name: 'subfleet',
            worktree: { branch: 'feat/topbar', removed: false },
            workflow: { workflow_id: 'coding', stage_id: 'implement' },
            running_chat: true,
            active_subagents: 2,
          },
          {
            id: 'chat-child-only',
            kind: 'managed',
            title: 'Idle parent with child',
            configuration: 'antigravity',
            project_key: 'p_subfleet',
            project_name: 'subfleet',
            running_chat: false,
            active_subagents: 1,
          },
          {
            id: 'chat-2',
            kind: 'managed',
            title: 'antigravity',
            configuration: 'antigravity',
            project_key: 'p_docs',
            project_name: 'docs',
            worktree: { removed: true },
            running_chat: true,
            active_subagents: 0,
          },
          {
            id: 'ext-1',
            kind: 'external',
            title: 'External review',
            project_key: 'p_ext',
            project_name: 'ext-repo',
            running_chat: false,
            active_subagents: 1,
          },
        ],
      },
    });

    // Assert the trigger shows the combined count badge and descriptive accessible label.
    const trigger = screen.getByRole('button', {
      name: 'Active agents · 2 chats · 4 subagents',
    });
    expect(trigger).toHaveTextContent('6');

    // Act by opening the popover.
    fireEvent.click(trigger);

    // Assert header counts, dialog entry focus, running vs child-only icon state, tooltips, and row metadata.
    const dialog = await screen.findByRole('dialog', { name: 'Active agents' });
    expect(dialog).toHaveTextContent('2 chats · 4 subagents');
    await waitFor(() => expect(dialog).toHaveFocus());
    const firstRow = screen.getByRole('button', { name: /Implement topbar/i });
    expect(firstRow).toHaveAttribute('aria-current', 'true');
    expect(firstRow.querySelector('[data-entity="chat"]')).toHaveAttribute(
      'data-call-state',
      'pending',
    );
    expect(firstRow.querySelector(`.${activityStyles.project}`)).toHaveAttribute(
      'title',
      'subfleet',
    );
    expect(firstRow.querySelector(`.${activityStyles.worktree}`)).toHaveAttribute(
      'title',
      'feat/topbar',
    );
    expect(firstRow).toHaveTextContent('coding');
    expect(firstRow).toHaveTextContent('implement');
    expect(firstRow).toHaveTextContent('2');

    const childOnlyRow = screen.getByRole('button', { name: /Idle parent with child/i });
    expect(childOnlyRow.querySelector('[data-entity="chat"]')).not.toHaveAttribute(
      'data-call-state',
    );
    expect(childOnlyRow).toHaveTextContent('1');

    const untitledRow = screen.getByRole('button', { name: /New chat/i });
    expect(untitledRow.querySelector(`.${activityStyles.project}`)).toHaveAttribute(
      'title',
      'docs',
    );
    expect(untitledRow.querySelector(`.${activityStyles.worktree}`)).toHaveAttribute(
      'title',
      'Detached HEAD (removed)',
    );

    const externalRow = screen.getByRole('button', { name: /External review/i });
    expect(externalRow).toHaveTextContent('ext-repo');
    expect(externalRow).toHaveTextContent('External session');
    expect(externalRow).toHaveTextContent('1');

    // Act by selecting the untitled task row.
    fireEvent.click(untitledRow);

    // Assert the callback fires with task ID and project key and the popover closes.
    expect(onSelectActivityTask).toHaveBeenCalledWith('chat-2', 'p_docs');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Active agents' })).toBeNull());
  });

  // Switching outer Settings tabs preserves unsaved Git writing edits until the modal closes.
  it('preserves unsaved Git writing edits across Settings tab switches', async () => {
    // Arrange global writing preferences served to the Settings modal.
    const stringValue = (string_value: string) => ({ kind: 'string' as const, string_value });
    const field = (key: string, val: string) => ({
      key,
      kind: 'string',
      value: stringValue(val),
      source: 'default',
      explicit: false,
      inherited_value: stringValue(val),
      default_value: stringValue(val),
      allow_project_override: true,
      allow_empty: true,
    });
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      if (String(input).endsWith('/writing-backends'))
        return Response.json({ backends: [{ name: 'pi', available: true }] });
      return Response.json({
        namespaces: [
          {
            namespace: 'git.commit',
            scope: 'global',
            fields: [
              field('backend', ''),
              field('model', ''),
              field('thinking', ''),
              field('instructions', 'Use Conventional Commits.'),
            ],
          },
        ],
      });
    });
    try {
      render(<style>{settingsModalStyles}</style>);
      renderTopBar(vi.fn());

      // Act by editing Model in Git writing and switching away to General.
      fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
      fireEvent.click(await screen.findByRole('tab', { name: 'Git writing' }));
      const model = await screen.findByRole('textbox', { name: 'Model' });
      fireEvent.change(model, { target: { value: 'gpt-5.4-mini' } });
      fireEvent.click(screen.getByRole('tab', { name: 'General' }));

      // Assert the mounted Git writing panel is hidden with settings-modal.css applied.
      const gitPanel = document.getElementById('sf-settings-git-panel');
      expect(gitPanel).not.toBeNull();
      expect(gitPanel).toHaveAttribute('hidden');
      expect(window.getComputedStyle(gitPanel as HTMLElement).display).toBe('none');

      // Act by returning to Git writing.
      fireEvent.click(screen.getByRole('tab', { name: 'Git writing' }));

      // Assert the panel becomes visible again with the unsaved Model edit intact.
      expect(window.getComputedStyle(gitPanel as HTMLElement).display).toBe('flex');
      expect(screen.getByRole('textbox', { name: 'Model' })).toHaveValue('gpt-5.4-mini');
    } finally {
      fetchSpy.mockRestore();
    }
  });

  // Switching outer Settings tabs preserves unsaved Chat titles edits and refetches status on return.
  it('preserves unsaved Chat titles edits across Settings tab switches and refetches status', async () => {
    // Arrange global chat.title settings and a status endpoint whose last_failure updates on refetch.
    const stringValue = (string_value: string) => ({ kind: 'string' as const, string_value });
    const boolValue = (bool_value: boolean) => ({ kind: 'bool' as const, bool_value });
    let statusCalls = 0;
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      if (String(input).endsWith('/chat-titles/status')) {
        statusCalls += 1;
        return Response.json({
          backends: [{ name: 'pi', available: true }],
          prompt_template: {
            before_instructions: 'Before <project name>\n\n',
            after_instructions: '\n\n---\nAfter',
            empty_instructions_prompt: 'Before <project name>\n\nAfter',
            project_placeholder: '<project name>',
          },
          last_failure:
            statusCalls >= 2
              ? {
                  backend: 'pi',
                  error: 'Chat title generation failed: rate limit exceeded',
                  occurred_at_ms: Date.now() - 60_000,
                }
              : undefined,
        });
      }
      return Response.json({
        namespaces: [
          {
            namespace: 'chat.title',
            scope: 'global',
            fields: [
              {
                key: 'enabled',
                kind: 'bool',
                value: boolValue(false),
                source: 'default',
                explicit: false,
                inherited_value: boolValue(false),
                default_value: boolValue(false),
                allow_project_override: false,
                allow_empty: false,
              },
              {
                key: 'backend',
                kind: 'string',
                value: stringValue(''),
                source: 'default',
                explicit: false,
                inherited_value: stringValue(''),
                default_value: stringValue(''),
                allow_project_override: false,
                allow_empty: true,
              },
              {
                key: 'model',
                kind: 'string',
                value: stringValue(''),
                source: 'default',
                explicit: false,
                inherited_value: stringValue(''),
                default_value: stringValue(''),
                allow_project_override: false,
                allow_empty: true,
              },
              {
                key: 'thinking',
                kind: 'string',
                value: stringValue(''),
                source: 'default',
                explicit: false,
                inherited_value: stringValue(''),
                default_value: stringValue(''),
                allow_project_override: false,
                allow_empty: true,
              },
              {
                key: 'instructions',
                kind: 'string',
                value: stringValue('Write a concise title.'),
                source: 'default',
                explicit: false,
                inherited_value: stringValue('Write a concise title.'),
                default_value: stringValue('Write a concise title.'),
                allow_project_override: true,
                allow_empty: true,
              },
            ],
          },
        ],
      });
    });
    try {
      render(<style>{settingsModalStyles}</style>);
      renderTopBar(vi.fn());

      // Act by editing Model in Chat titles and switching away to General.
      fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
      fireEvent.click(await screen.findByRole('tab', { name: 'Chat titles' }));
      const model = await screen.findByRole('textbox', { name: 'Model' });
      fireEvent.change(model, { target: { value: 'claude-haiku-draft' } });
      fireEvent.click(screen.getByRole('tab', { name: 'General' }));

      // Assert the mounted Chat titles panel is hidden while General is active.
      const titlesPanel = document.getElementById('sf-settings-titles-panel');
      expect(titlesPanel).not.toBeNull();
      expect(titlesPanel).toHaveAttribute('hidden');
      expect(titlesPanel).not.toBeVisible();

      // Act: open prompt suggestions without losing the title edits.
      fireEvent.click(screen.getByRole('tab', { name: 'Prompt suggestions' }));
      // Assert
      expect(
        await screen.findByRole('region', { name: 'Prompt suggestion preferences' }),
      ).toBeVisible();

      // Act by returning to Chat titles.
      fireEvent.click(screen.getByRole('tab', { name: 'Chat titles' }));

      // Assert the panel is visible again with the unsaved Model edit intact and status refetched.
      expect(titlesPanel).toBeVisible();
      expect(screen.getByRole('textbox', { name: 'Model' })).toBeVisible();
      expect(screen.getByRole('textbox', { name: 'Model' })).toHaveValue('claude-haiku-draft');
      expect(
        await screen.findByText('Chat title generation failed: rate limit exceeded'),
      ).toBeVisible();
      expect(statusCalls).toBeGreaterThanOrEqual(2);
    } finally {
      fetchSpy.mockRestore();
    }
  });

  // TopBar renders the quota indicator after status and surfaces Subscription quota switches in Settings > General.
  it('renders TopBarQuota after TopBarStatus and wires Subscription quota switches in Settings General', async () => {
    // Arrange a live TopBar with one enabled and one disabled subscription.
    const setSubscriptionEnabled = vi.fn();
    const subscriptions = [
      {
        id: 'antigravity:default',
        name: 'Antigravity',
        short_name: 'AGY',
        enabled: true,
        updated_at: '2026-12-30T09:58:12Z',
        has_error: false,
        summary_windows: [
          {
            key: '5h',
            label: '5h',
            duration_seconds: 18000,
            remaining_percent: 87,
          },
        ],
      },
      {
        id: 'codex:default',
        name: 'Codex',
        short_name: 'Codex',
        enabled: false,
        plan: 'Prolite',
        has_error: false,
        summary_windows: [],
      },
    ];
    renderTopBar(vi.fn(), {
      quota: {
        live: true,
        displayMode: 'remaining',
        updatedAt: '2026-12-30T09:58:12Z',
        refreshing: false,
        subscriptions,
        visibleSubscriptions: subscriptions.filter((sub) => sub.enabled),
        popoverOpen: false,
        setPopoverOpen: vi.fn(),
        summaryError: null,
        retrySummary: vi.fn(),
        detailLoading: false,
        detailError: null,
        retryDetail: vi.fn(),
        saveError: null,
        refreshError: null,
        setDisplayMode: vi.fn(),
        setSubscriptionEnabled,
        refresh: vi.fn(),
      },
    });

    // Assert TopBarQuota trigger follows the accessible TopBarStatus indicator after its divider.
    const status = screen.getByRole('status', { name: 'Connected' });
    const quotaTrigger = await screen.findByRole('button', { name: 'Subscription quota' });
    expect(
      status.compareDocumentPosition(quotaTrigger) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).not.toBe(0);
    expect(quotaTrigger.previousElementSibling).toHaveClass('sf-view-header-divider');

    // Act by opening Settings > General and toggling Codex on.
    fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
    const codexSwitch = await screen.findByRole('switch', { name: 'Enable Codex quota' });
    expect(codexSwitch).not.toBeChecked();
    fireEvent.click(codexSwitch);

    // Assert Settings delegates toggling back to the shared quota controller.
    expect(setSubscriptionEnabled).toHaveBeenCalledWith('codex:default', true);
  });

  // Below 480px, daemon utilities move into the overflow menu while keeping pinned controls and quota visible.
  it('collapses daemon utilities into the overflow menu on narrow bars and restores Settings focus', async () => {
    // Arrange a narrow 340px TopBar with search, quota, and sidebar toggles.
    stubElementWidth('sf-topbar', 340, 34);
    const reload = vi.fn().mockResolvedValue({});
    const toggleTheme = vi.fn();
    const controls = {
      fixed: false,
      open: vi.fn(),
      toggle: vi.fn(),
      close: vi.fn(),
      width: 260,
      min: 200,
      max: 420,
      resize: vi.fn(),
      reset: vi.fn(),
    };
    renderTopBar(reload, {
      onSearch: vi.fn(),
      onToggleTheme: toggleTheme,
      navigation: {
        chats: { ...controls, visible: false, side: 'Chats' },
        activity: { ...controls, visible: false, side: 'Activity' },
        inspectorButton: null,
        unseen: 3,
        failures: 0,
        active: 0,
      },
    });

    // Assert pinned buttons stay directly visible and utilities collapse into More actions.
    expect(screen.getByRole('button', { name: 'Back' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Forward' })).toBeVisible();
    expect(screen.queryByRole('img', { name: 'Subfleet' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Search' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Workspace board' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Chats · 3 new' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Reload config' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Settings' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Toggle theme' })).toBeNull();

    // Act by opening the overflow menu and invoking theme toggle and reload.
    const more = screen.getByRole('button', { name: 'More actions' });
    fireEvent.click(more);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Switch to light theme' }));
    expect(toggleTheme).toHaveBeenCalledOnce();

    fireEvent.click(more);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Reload config' }));
    await waitFor(() => expect(reload).toHaveBeenCalledOnce());

    // Act by opening Settings from the overflow menu and closing it.
    fireEvent.click(more);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Settings' }));
    await waitFor(() => expect(screen.getByRole('tab', { name: 'General' })).toBeVisible());
    fireEvent.keyDown(window, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByRole('tab', { name: 'General' })).toBeNull());
    // Assert focus returns to the overflow trigger after dismissing Settings.
    expect(more).toHaveFocus();
  });

  // Multiple subscriptions step TopBarQuota down to compact mode on mid-width bars before crowding controls.
  it('switches TopBarQuota to compact pill mode when multiple subscriptions exceed the mid-width budget', async () => {
    // Arrange a 1265px desktop bar carrying five enabled quota subscriptions.
    stubElementWidth('sf-topbar', 1265, 34);
    const subscriptions = ['sub-1', 'sub-2', 'sub-3', 'sub-4', 'sub-5'].map((id) => ({
      id,
      name: id,
      short_name: id,
      enabled: true,
      updated_at: '2026-12-30T09:58:12Z',
      has_error: false,
      summary_windows: [{ key: '5h', label: '5h', duration_seconds: 18000, remaining_percent: 62 }],
    }));
    renderTopBar(vi.fn(), {
      quota: {
        live: true,
        displayMode: 'remaining',
        updatedAt: '2026-12-30T09:58:12Z',
        refreshing: false,
        subscriptions,
        visibleSubscriptions: subscriptions,
        popoverOpen: false,
        setPopoverOpen: vi.fn(),
        summaryError: null,
        retrySummary: vi.fn(),
        detailLoading: false,
        detailError: null,
        retryDetail: vi.fn(),
        saveError: null,
        refreshError: null,
        setDisplayMode: vi.fn(),
        setSubscriptionEnabled: vi.fn(),
        refresh: vi.fn(),
      },
    });

    // Assert TopBarQuota compacts to its pill mode while right-side utilities stay inline.
    const quotaTrigger = await screen.findByRole('button', { name: 'Subscription quota' });
    expect(quotaTrigger).toHaveAttribute('data-compact', 'pill');
    expect(screen.getByRole('button', { name: 'Settings' })).toBeVisible();
  });

  // Group selection stays before Search as quota and utilities compact.
  it.each([
    { width: 340, expectedQuotaMode: 'icon', compactUtilities: true },
    { width: 480, expectedQuotaMode: 'icon', compactUtilities: false },
    { width: 679, expectedQuotaMode: 'icon', compactUtilities: false },
    { width: 680, expectedQuotaMode: 'pill', compactUtilities: false },
    { width: 1079, expectedQuotaMode: 'pill', compactUtilities: false },
    { width: 1080, expectedQuotaMode: null, compactUtilities: false },
  ])(
    'keeps the group count between quota and Search at $width px',
    async ({ width, expectedQuotaMode, compactUtilities }) => {
      // Arrange a bar at the target width with an active group filter and two quota subscriptions.
      stubElementWidth('sf-topbar', width, 34);
      const subscriptions = ['sub-1', 'sub-2'].map((id) => ({
        id,
        name: id,
        short_name: id,
        enabled: true,
        updated_at: '2026-12-30T09:58:12Z',
        has_error: false,
        summary_windows: [
          { key: '5h', label: '5h', duration_seconds: 18000, remaining_percent: 72 },
        ],
      }));
      const projectGroups: ProjectGroupsScope = {
        catalog: {
          groups: [{ id: 'grp_work', name: 'Work', project_count: 2 }],
          ungroupedCount: 0,
          totalProjectCount: 2,
          isPending: false,
          isError: false,
          error: null,
          refetch: vi.fn().mockResolvedValue(undefined),
        },
        selected: ['grp_work'],
        scopeKey: 'grp_work',
        active: true,
        realGroupIds: ['grp_work'],
        scopeLabel: 'Work',
        fullScopeLabel: 'Work',
        groupsResolved: true,
        toggle: vi.fn(),
        selectOnly: vi.fn(),
        reset: vi.fn(),
        matches: () => true,
      };

      // Act by rendering TopBar at the target viewport width.
      renderTopBar(vi.fn(), {
        projectGroups,
        onSearch: vi.fn(),
        quota: {
          live: true,
          displayMode: 'remaining',
          updatedAt: '2026-12-30T09:58:12Z',
          refreshing: false,
          subscriptions,
          visibleSubscriptions: subscriptions,
          popoverOpen: false,
          setPopoverOpen: vi.fn(),
          summaryError: null,
          retrySummary: vi.fn(),
          detailLoading: false,
          detailError: null,
          retryDetail: vi.fn(),
          saveError: null,
          refreshError: null,
          setDisplayMode: vi.fn(),
          setSubscriptionEnabled: vi.fn(),
          refresh: vi.fn(),
        },
      });

      // Assert action order and the visible group count.
      const quotaTrigger = await screen.findByRole('button', { name: 'Subscription quota' });
      const groupTrigger = screen.getByRole('button', { name: 'Project groups: Work' });
      const search = screen.getByRole('button', { name: 'Search' });
      expect(
        quotaTrigger.compareDocumentPosition(groupTrigger) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).not.toBe(0);
      expect(
        groupTrigger.compareDocumentPosition(search) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).not.toBe(0);
      expect(groupTrigger).toHaveTextContent(/^1$/);
      if (expectedQuotaMode === null) {
        expect(quotaTrigger).not.toHaveAttribute('data-compact');
      } else {
        expect(quotaTrigger).toHaveAttribute('data-compact', expectedQuotaMode);
      }
      if (compactUtilities) {
        expect(screen.getByRole('button', { name: 'More actions' })).toBeVisible();
      } else {
        expect(screen.getByRole('button', { name: 'Settings' })).toBeVisible();
      }
    },
  );
});
