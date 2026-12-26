import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { registerMonitorShellHooks } from '../test/monitorShell';
import { browse, page } from '../test/shell';

// The browser can leave a dynamic import pending and subsequently reject it.
const chunk = vi.hoisted(() => ({ started: false, reject: () => {} }));
vi.mock(
  '../components/workstages/WorkspaceBoardOverlay',
  () =>
    new Promise((_resolve, reject) => {
      chunk.started = true;
      chunk.reject = () => reject(new Error('Board chunk unavailable'));
    }),
);

describe('Board chunk fallback', () => {
  registerMonitorShellHooks();

  // The eager header can dismiss the board before or after a failed download.
  it('allows cancellation during loading and dismissal after chunk failure', async () => {
    // Arrange the production shell with a delayed module import.
    vi.spyOn(console, 'error').mockImplementation(() => {});
    globalThis.fetch = vi.fn(async () => Response.json({ ...page, outcomes: [] }));
    browse();
    const trigger = screen.getByRole('button', { name: 'Workspace board' });

    // Act and assert: the pending cover has a usable close control.
    fireEvent.click(trigger);
    const loadingClose = screen.getByRole('button', { name: 'Close workspace board' });
    fireEvent.click(loadingClose);
    expect(trigger).toHaveFocus();

    // Act and assert: reopening the failed import still allows dismissal and focus return.
    fireEvent.click(trigger);
    await waitFor(() => expect(chunk.started).toBe(true));
    await act(async () => chunk.reject());
    expect(await screen.findByText('The workspace board could not be loaded.')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Close workspace board' }));
    expect(trigger).toHaveFocus();
    expect(screen.getByRole('main')).not.toHaveAttribute('inert');
  });
});
