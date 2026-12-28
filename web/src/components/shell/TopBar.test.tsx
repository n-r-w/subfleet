import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../../api/client';
import type { ReloadResult } from '../../api/types';
import type { SettingsTab } from '../settings/SettingsModal';
import { TopBar } from './TopBar';

/** Supplies the same controlled Settings state as the workbench shell. */
function StatefulTopBar(props: Omit<Parameters<typeof TopBar>[0], 'settings'>) {
  const settings = useState<SettingsTab | null>(null);
  return <TopBar {...props} settings={settings} />;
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
    <QueryClientProvider client={queryClient}>
      <StatefulTopBar
        connectionState="live"
        themeMode="dark"
        onToggleTheme={vi.fn()}
        onReloadConfig={postReloadFn}
        navigation={null}
        boardOpen={false}
        boardButtonRef={null}
        onToggleBoard={vi.fn()}
        sending={['queue', vi.fn()]}
        onReconnect={vi.fn()}
        {...overrides}
      />
    </QueryClientProvider>,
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

  // Verifies in-flight duplicate click guard and success alert rendering.
  it('blocks duplicate reload submissions while in flight and renders success alert', async () => {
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

    // Assert success alert renders and button re-enables.
    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent(/configuration reloaded/i);
    });
    expect(button).not.toBeDisabled();
  });

  // Verifies warning alert displays warning detail returned by daemon.
  it('renders warning alert when reload succeeds with a non-fatal warning', async () => {
    const reloadSpy = vi.fn().mockResolvedValue({
      applied: true,
      warning: 'unused backend warning',
    });
    renderTopBar(reloadSpy);

    fireEvent.click(screen.getByRole('button', { name: /reload config/i }));

    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent('unused backend warning');
    });
  });

  // Verifies error alert displays API error message on failure.
  it('renders error alert when reload fails with ApiError', async () => {
    const reloadSpy = vi.fn().mockRejectedValue(new ApiError(400, 'invalid yaml at line 12'));
    renderTopBar(reloadSpy);

    fireEvent.click(screen.getByRole('button', { name: /reload config/i }));

    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent('invalid yaml at line 12');
    });
  });

  // A disconnected Workbench offers reconnect rather than a live-only reload.
  it('replaces Live in place and disables reload when disconnected', () => {
    // Arrange a reconnect handler and render the disconnected toolbar.
    const onReconnect = vi.fn();
    renderTopBar(vi.fn(), { connectionState: 'disconnected', onReconnect });

    // Assert a quiet disconnected state with reload disabled.
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('button', { name: /reload config/i })).toBeDisabled();
    expect(screen.getByAltText('Subfleet')).toHaveAttribute('src', '/favicon.svg');
    // Act by clicking the connection action.
    fireEvent.click(screen.getByRole('button', { name: /reconnect/i }));

    // Assert it requests a reconnect.
    expect(onReconnect).toHaveBeenCalledTimes(1);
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
      renderTopBar(vi.fn());

      // Act by editing Model in Git writing, switching to General, and returning to Git writing.
      fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
      fireEvent.click(await screen.findByRole('tab', { name: 'Git writing' }));
      const model = await screen.findByRole('textbox', { name: 'Model' });
      fireEvent.change(model, { target: { value: 'gpt-5.4-mini' } });
      fireEvent.click(screen.getByRole('tab', { name: 'General' }));
      fireEvent.click(screen.getByRole('tab', { name: 'Git writing' }));

      // Assert the unsaved Model edit remains intact.
      expect(screen.getByRole('textbox', { name: 'Model' })).toHaveValue('gpt-5.4-mini');
    } finally {
      fetchSpy.mockRestore();
    }
  });
});
