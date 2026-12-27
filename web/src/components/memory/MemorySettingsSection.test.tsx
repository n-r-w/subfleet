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
