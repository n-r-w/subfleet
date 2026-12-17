import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client';
import type { ReloadResult } from '../api/types';
import { TopBar } from './TopBar';

function renderTopBar(
  postReloadFn: () => Promise<ReloadResult>,
  overrides: Partial<Parameters<typeof TopBar>[0]> = {},
) {
  const queryClient = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <TopBar
        connectionState="live"
        webMode="local"
        webAddr="127.0.0.1:7337"
        themeMode="dark"
        onToggleTheme={vi.fn()}
        onReloadConfig={postReloadFn}
        isNarrow={false}
        onOpenProjects={vi.fn()}
        onOpenSessions={vi.fn()}
        onReconnect={vi.fn()}
        {...overrides}
      />
    </QueryClientProvider>,
  );
}

describe('TopBar reload config and status indicators', () => {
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

  // Verifies LAN mode badge and disconnected banner with Reconnect trigger.
  it('renders LAN mode badge and disconnected banner with reconnect button', () => {
    const onReconnect = vi.fn();
    renderTopBar(vi.fn(), {
      connectionState: 'disconnected',
      webMode: 'lan',
      webAddr: '0.0.0.0:7338',
      onReconnect,
    });

    expect(screen.getByText('LAN · 0.0.0.0:7338')).toBeInTheDocument();
    expect(screen.queryByText(/MCP local-only/i)).not.toBeInTheDocument();
    const reconnectBtn = screen.getByRole('button', { name: /reconnect/i });
    fireEvent.click(reconnectBtn);
    expect(onReconnect).toHaveBeenCalledTimes(1);
  });
});
