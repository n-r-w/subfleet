import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import MemorySettingsSection from './MemorySettingsSection';

// Only available, pending embedding work triggers repeated global diagnostics reads.
it('polls the active embedding queue and stops when the section unmounts', async () => {
  // Arrange a healthy hybrid provider and a pending index. The fake clock controls poll cadence.
  vi.useFakeTimers();
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async () =>
    Response.json({
      enabled: true,
      interactive_mode: 'hybrid',
      embeddings: { status: 'healthy', model: 'embedding-model' },
      reranker: { status: 'healthy', model: 'reranker-model' },
      index: { chunks_total: 20, embeddings_pending: 5, rebuilding: false },
    }),
  );
  try {
    const view = render(
      <QueryClientProvider client={new QueryClient()}>
        <MemorySettingsSection />
      </QueryClientProvider>,
    );
    // Act by consuming the initial request then advancing one poll interval.
    await act(() => vi.advanceTimersByTimeAsync(20));
    expect(screen.getByText('Hybrid')).toBeVisible();
    expect(screen.getByText('Reranker')).toHaveAttribute('title');
    expect(screen.getByText('reranker-model')).toBeVisible();
    await act(() => vi.advanceTimersByTimeAsync(2000));
    // Assert a second status request fired, but not after closing the section.
    expect(fetch).toHaveBeenCalledTimes(2);
    view.unmount();
    await act(() => vi.advanceTimersByTimeAsync(6000));
    expect(fetch).toHaveBeenCalledTimes(2);
  } finally {
    fetch.mockRestore();
    vi.useRealTimers();
  }
});

// Idle open Memory & Search diagnostics keep refreshing gently so settled turns appear without reopening Settings.
it('refreshes idle status while open to pick up newly indexed turns and stops on unmount', async () => {
  // Arrange an idle snapshot followed by a newly settled turn with pending embeddings.
  vi.useFakeTimers();
  let calls = 0;
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => {
    calls++;
    return Response.json({
      enabled: true,
      interactive_mode: 'hybrid',
      embeddings: { status: 'healthy', model: 'bge-m3' },
      reranker: { status: 'disabled' },
      index:
        calls === 1
          ? { chunks_total: 100, embeddings_pending: 0, rebuilding: false }
          : { chunks_total: 104, embeddings_pending: 3, rebuilding: false },
    });
  });
  try {
    const view = render(
      <QueryClientProvider client={new QueryClient()}>
        <MemorySettingsSection />
      </QueryClientProvider>,
    );
    // Act by waiting for the initial idle fetch.
    await act(() => vi.advanceTimersByTimeAsync(20));

    // Assert the initial chunk count renders with no pending embedding backlog.
    expect(screen.getByText('100 chunks')).toBeVisible();
    expect(screen.queryByText(/to embed/)).toBeNull();
    expect(fetch).toHaveBeenCalledTimes(1);

    // Act by advancing one idle refresh interval (4s).
    await act(() => vi.advanceTimersByTimeAsync(4000));

    // Assert the updated chunk count and embedding backlog appear live.
    expect(screen.getByText('104 chunks')).toBeVisible();
    expect(screen.getByText('3 to embed')).toBeVisible();
    expect(fetch).toHaveBeenCalledTimes(2);

    // Act by unmounting the popover and advancing past multiple polling intervals.
    view.unmount();
    await act(() => vi.advanceTimersByTimeAsync(10000));

    // Assert polling stops after unmount.
    expect(fetch).toHaveBeenCalledTimes(2);
  } finally {
    fetch.mockRestore();
    vi.useRealTimers();
  }
});

// Diagnostics keep provider failures independent and rebuild requires explicit confirmation.
it('shows fallback diagnostics and only starts a rebuild after confirmation', async () => {
  // Arrange an enabled index with two unavailable providers.
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (_, init) =>
    init?.method === 'POST'
      ? new Response(null, { status: 202 })
      : Response.json({
          enabled: true,
          interactive_mode: 'full_text_fallback',
          embeddings: {
            status: 'unavailable',
            model: 'e-model',
            error: 'Embedding server refused connection',
          },
          reranker: { status: 'unavailable', model: 'r-model', error: 'Reranker HTTP 503' },
          index: { chunks_total: 12, embeddings_pending: 4, rebuilding: false },
        }),
  );
  try {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemorySettingsSection />
      </QueryClientProvider>,
    );
    // Act by waiting for fallback diagnostics to load, then opening the rebuild confirmation.
    expect(await screen.findByText('Full-text fallback')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Rebuild index' }));
    // Assert diagnostics and that opening confirmation did not mutate the index.
    expect(screen.getByText('Embedding server refused connection')).toBeVisible();
    expect(screen.getByText('Reranker HTTP 503')).toBeVisible();
    expect(fetch.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(false);
    // Act by explicitly confirming.
    fireEvent.click(screen.getByRole('button', { name: 'Rebuild' }));
    // Assert admission was requested without touching the conversation history.
    await waitFor(() =>
      expect(fetch).toHaveBeenCalledWith(
        '/api/v1/web/memory/rebuild',
        expect.objectContaining({ method: 'POST' }),
      ),
    );
  } finally {
    fetch.mockRestore();
  }
});

// Settings renders rebuild, pending embedding, idle, and storage-error Index snapshots cleanly.
it('renders grouped counts, units, approximate ETA, and storage-error status snapshots cleanly', async () => {
  // Arrange rebuilding, post-rebuild embedding catch-up, idle, and storage-error responses.
  let call = 0;
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => {
    call++;
    if (call === 1) {
      return Response.json({
        enabled: true,
        interactive_mode: 'hybrid',
        embeddings: { status: 'healthy', model: 'bge-m3' },
        reranker: { status: 'disabled' },
        index: {
          chunks_total: 65123,
          embeddings_pending: 5401,
          rebuilding: true,
          rebuild_done: 118,
          rebuild_total: 536,
          rebuild_eta_seconds: 95,
          embeddings_eta_seconds: 720,
        },
      });
    }
    if (call === 2) {
      return Response.json({
        enabled: true,
        interactive_mode: 'hybrid',
        embeddings: { status: 'healthy', model: 'bge-m3' },
        reranker: { status: 'disabled' },
        index: {
          chunks_total: 65123,
          embeddings_pending: 5401,
          rebuilding: false,
          embeddings_eta_seconds: 720,
        },
      });
    }
    if (call === 3) {
      return Response.json({
        enabled: true,
        interactive_mode: 'hybrid',
        embeddings: { status: 'healthy', model: 'bge-m3' },
        reranker: { status: 'disabled' },
        index: {
          chunks_total: 65123,
          embeddings_pending: 0,
          rebuilding: false,
        },
      });
    }
    return Response.json({
      enabled: true,
      interactive_mode: 'hybrid',
      embeddings: { status: 'healthy', model: 'bge-m3' },
      reranker: { status: 'disabled' },
      index: {
        chunks_total: 0,
        embeddings_pending: 0,
        rebuilding: false,
        storage_error: 'count indexed chunks and pending embeddings: disk I/O error',
      },
    });
  });
  try {
    // Act by rendering during rebuild.
    const first = render(
      <QueryClientProvider client={new QueryClient()}>
        <MemorySettingsSection />
      </QueryClientProvider>,
    );
    // Assert rebuild progress includes chat units and ETA while embedding backlog is omitted.
    const rebuildStatus = await screen.findByRole('status');
    expect(rebuildStatus).toHaveTextContent(/Rebuilding 118 \/ 536 chats/);
    expect(rebuildStatus).toHaveTextContent(/~1m left/);
    expect(screen.queryByText(/to embed/)).toBeNull();
    first.unmount();

    // Act by rendering post-rebuild embedding catch-up.
    const second = render(
      <QueryClientProvider client={new QueryClient()}>
        <MemorySettingsSection />
      </QueryClientProvider>,
    );
    // Assert grouped chunk count, explicit embedding unit, and ETA appear cleanly.
    expect(await screen.findByText(/65,123 chunks/)).toBeVisible();
    const pending = screen.getByText(/5,401 to embed/);
    expect(pending).toHaveTextContent(/~12m left/);
    second.unmount();

    // Act by rendering the idle state once embedding finishes.
    const third = render(
      <QueryClientProvider client={new QueryClient()}>
        <MemorySettingsSection />
      </QueryClientProvider>,
    );
    // Assert idle status confirms the index is up to date.
    expect(await screen.findByText('Up to date')).toBeVisible();
    third.unmount();

    // Act by rendering a storage failure with zero counts.
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemorySettingsSection />
      </QueryClientProvider>,
    );
    // Assert the full diagnostic stays visible and completion is not claimed.
    expect(
      await screen.findByText('count indexed chunks and pending embeddings: disk I/O error'),
    ).toBeVisible();
    expect(screen.getByText('Check storage error')).toBeVisible();
    expect(screen.queryByText('Up to date')).toBeNull();
  } finally {
    fetch.mockRestore();
  }
});

// Reserved 4-row geometry renders immediately while status is pending to avoid layout shift.
it('reserves all four diagnostic rows while status is still loading', async () => {
  // Arrange a pending status fetch that resolves after initial mount.
  let release!: (response: Response) => void;
  const pending = new Promise<Response>((resolve) => {
    release = resolve;
  });
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(() => pending);
  try {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemorySettingsSection />
      </QueryClientProvider>,
    );

    // Assert all four diagnostic labels and the disabled Rebuild index action exist immediately while loading.
    expect(screen.getByText('Interactive search')).toBeVisible();
    expect(screen.getByText('Embeddings')).toBeVisible();
    expect(screen.getByText('Reranker')).toBeVisible();
    expect(screen.getByText('Index')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Rebuild index' })).toBeDisabled();

    // Act by resolving the status payload.
    release(
      Response.json({
        enabled: true,
        interactive_mode: 'hybrid',
        embeddings: { status: 'healthy', model: 'bge-m3' },
        reranker: { status: 'healthy', model: 'bge-reranker-v2-m3' },
        index: { chunks_total: 42, embeddings_pending: 0, rebuilding: false },
      }),
    );

    // Assert live values replace the skeletons in place and enable Rebuild index.
    expect(await screen.findByText('Hybrid')).toBeVisible();
    expect(screen.getByText('42 chunks')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Rebuild index' })).toBeEnabled();
  } finally {
    fetch.mockRestore();
  }
});
