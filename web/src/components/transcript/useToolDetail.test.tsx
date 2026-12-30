import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { Activity, TranscriptEntry } from '../../api/types';
import { ToolDetailBody } from './ToolPayload';
import { useSessionToolDetail, useTaskToolDetail } from './useToolDetail';

const version = { revision: 1, grantEpoch: 0 };
const row: Activity = {
  cursor: 9,
  kind: 'tool_result',
  created_at: '2026-01-01T00:00:00Z',
  completed_at: '2026-01-01T00:01:00Z',
  chat: { attempt_id: 1, item_id: 'tool', tool_id: 'tool', tool_payload_deferred: true },
};

function TaskTool({ activity = row }: { activity?: Activity }) {
  return <ToolDetailBody detail={useTaskToolDetail('task', activity, version)} />;
}

function SessionTool() {
  const entry: TranscriptEntry = {
    index: 4,
    slot: 2,
    kind: 'tool',
    hidden: false,
    turn_number: 1,
    created_at: row.created_at,
    status: 'success',
    tool_payload_deferred: true,
  };
  return <ToolDetailBody detail={useSessionToolDetail('task', 'session', entry, version)} />;
}

afterEach(() => vi.restoreAllMocks());

// A prepended invocation can change endpoint coordinates without changing a cached logical tool.
it('reuses the settled tool detail after a cursor-only prepend', async () => {
  // Arrange an expanded detailed row and its response.
  const fetch = vi
    .spyOn(globalThis, 'fetch')
    .mockResolvedValue(Response.json({ text: 'full output' }));
  const client = new QueryClient();
  const view = (activity: Activity) => (
    <QueryClientProvider client={client}>
      <TaskTool activity={activity} />
    </QueryClientProvider>
  );
  const rendered = render(view(row));
  await screen.findByText('full output');

  // Act by replacing only the loaded endpoint cursor.
  rendered.rerender(view({ ...row, cursor: 3 }));
  await act(async () => {});

  // Assert the expanded body stays ready and does not issue another GET.
  expect(screen.getByText('full output')).toBeVisible();
  expect(fetch).toHaveBeenCalledTimes(1);
});

// Slow detail reads reveal an inline indicator after the delay without holding the ready body.
it('delays the initial indicator but replaces it immediately when the detail arrives', async () => {
  // Arrange an expanded row and a response held by the test.
  vi.useFakeTimers();
  let resolve: ((response: Response) => void) | undefined;
  vi.spyOn(globalThis, 'fetch').mockImplementation(
    () =>
      new Promise((done) => {
        resolve = done;
      }),
  );
  const client = new QueryClient();
  const rendered = render(
    <QueryClientProvider client={client}>
      <TaskTool />
    </QueryClientProvider>,
  );
  try {
    // Act by advancing just before and up to the loading threshold.
    await act(() => vi.advanceTimersByTimeAsync(149));
    expect(screen.queryByRole('status')).toBeNull();
    await act(() => vi.advanceTimersByTimeAsync(1));
    expect(screen.getByRole('status')).toHaveAttribute('data-tool-detail-state', 'loading');

    // Act by settling the request while the indicator would otherwise stay visible.
    resolve?.(Response.json({ text: 'ready output' }));
    await act(() => vi.advanceTimersByTimeAsync(5));

    // Assert the ready body takes precedence without waiting out the indicator hold.
    expect(screen.getByText('ready output')).toBeVisible();
    expect(screen.queryByRole('status')).toBeNull();
  } finally {
    rendered.unmount();
    vi.useRealTimers();
  }
});

// A missing tool does not retry automatically or evict the owning task.
it('keeps an item 404 local to the disclosure', async () => {
  // Arrange a task cache and a missing item.
  const fetch = vi
    .spyOn(globalThis, 'fetch')
    .mockImplementation(async () => Response.json({ error: 'tool is missing' }, { status: 404 }));
  const client = new QueryClient({ defaultOptions: { queries: { retryDelay: 0 } } });
  const task = { id: 'task' };
  client.setQueryData(['task', 'task'], task);
  // Act by opening the item.
  render(
    <QueryClientProvider client={client}>
      <TaskTool />
    </QueryClientProvider>,
  );
  // Assert the error is actionable, the item was tried once, and the task remains cached.
  expect(await screen.findByRole('alert')).toHaveTextContent('tool is missing');
  expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible();
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(client.getQueryData(['task', 'task'])).toBe(task);
});

// A full fetch diagnostic remains visible until an explicit retry can recover.
it('presents the original server error and recovers on Retry', async () => {
  // Arrange a failed first read and a successful second read.
  const diagnostic = 'detail read failed: storage returned an unexpected result';
  const fetch = vi
    .spyOn(globalThis, 'fetch')
    .mockResolvedValueOnce(Response.json({ error: diagnostic }, { status: 500 }))
    .mockResolvedValueOnce(Response.json({ text: 'recovered output' }));
  const client = new QueryClient();
  const { container } = render(
    <QueryClientProvider client={client}>
      <TaskTool />
    </QueryClientProvider>,
  );
  expect(await screen.findByRole('alert')).toHaveTextContent(diagnostic);

  // Act by retrying the affected disclosure.
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }));

  // Assert the original error is replaced by the payload without a loading flash.
  expect(container.querySelector('[data-tool-detail-state="loading"]')).toBeNull();
  expect(await screen.findByText('recovered output')).toBeVisible();
  expect(screen.queryByRole('alert')).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(2);
});

// A session's detail retains owning-task metadata independent of its session page.
it('labels session detail with its owning task for deletion', async () => {
  // Arrange a session tool and detail response without a session page in cache.
  vi.spyOn(globalThis, 'fetch').mockResolvedValue(Response.json({ result: 'session output' }));
  const client = new QueryClient();
  // Act by expanding the slot.
  render(
    <QueryClientProvider client={client}>
      <SessionTool />
    </QueryClientProvider>,
  );
  expect(await screen.findByText('session output')).toBeVisible();
  // Assert the owner is available to the task deletion predicate.
  expect(
    client.getQueryCache().find({ queryKey: ['sessionEntryDetail', 'session'], exact: false })
      ?.meta,
  ).toEqual({ taskId: 'task' });
});
