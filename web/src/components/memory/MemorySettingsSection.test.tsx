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
    // Act by opening the rebuild confirmation.
    fireEvent.click(await screen.findByRole('button', { name: 'Rebuild index' }));
    // Assert diagnostics and that opening confirmation did not mutate the index.
    expect(screen.getByText('Full-text fallback')).toBeVisible();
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

// Settings formats rebuild, embedding ETA, and idle status in a stable two-line Index block.
it('renders approximate remaining time for rebuild, pending embeddings, and idle state cleanly', async () => {
  // Arrange rebuilding, post-rebuild embedding catch-up, and idle responses.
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
  });
  try {
    // Act by rendering during rebuild.
    const first = render(
      <QueryClientProvider client={new QueryClient()}>
        <MemorySettingsSection />
      </QueryClientProvider>,
    );
    // Assert rebuild ETA appears on line two of Index while pending embeddings ETA is suppressed.
    expect(await screen.findByRole('status')).toHaveTextContent('Rebuilding 118 / 536 · ~1m left');
    expect(screen.queryByText(/pending/)).toBeNull();
    first.unmount();

    // Act by rendering post-rebuild embedding catch-up.
    const second = render(
      <QueryClientProvider client={new QueryClient()}>
        <MemorySettingsSection />
      </QueryClientProvider>,
    );
    // Assert pending embeddings and ETA appear on line two without trailing dots.
    expect(await screen.findByText('5401 pending · ~12m left')).toBeVisible();
    expect(screen.getByText('65123 chunks')).toBeVisible();
    second.unmount();

    // Act by rendering the idle state once embedding finishes.
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemorySettingsSection />
      </QueryClientProvider>,
    );
    // Assert line two stays populated as Up to date so layout height stays constant.
    expect(await screen.findByText('Up to date')).toBeVisible();
  } finally {
    fetch.mockRestore();
  }
});
