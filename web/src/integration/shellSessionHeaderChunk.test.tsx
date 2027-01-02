import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { registerMonitorShellHooks, SAMPLE_SESSIONS, snapshot } from '../test/monitorShell';
import { browse, detail, page, task } from '../test/shell';

/** Deferred chunk controller for simulating a SessionHeader download failure. */
const headerChunk = vi.hoisted(() => ({ started: false, reject: () => {} }));
vi.mock(
  '../components/sessions/SessionHeader',
  () =>
    new Promise((_resolve, reject) => {
      headerChunk.started = true;
      headerChunk.reject = () => reject(new Error('SessionHeader chunk unavailable'));
    }),
);

describe('SessionHeader chunk fallback', () => {
  registerMonitorShellHooks();

  // A failed SessionHeader import stays contained inside the detail pane with Back navigation intact.
  it('renders inline recovery with Back navigation without unmounting the Workbench', async () => {
    // Arrange a chat route navigating into a child session whose header chunk rejects.
    vi.spyOn(console, 'error').mockImplementation(() => {});
    const child = SAMPLE_SESSIONS[0];
    if (!child) throw new Error('Missing sample session fixture');
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith(child.id)) return Response.json(snapshot);
      if (url.pathname.endsWith(task.id)) return Response.json({ ...detail, sessions: [child] });
      return Response.json({ ...page, outcomes: [] });
    });

    // Act by opening the child session route and rejecting the SessionHeader chunk.
    browse(`/tasks/${task.id}/sessions/${child.id}`);
    await waitFor(() => expect(headerChunk.started).toBe(true));
    await act(async () => headerChunk.reject());

    // Assert inline recovery renders inside Session detail while the Workbench and Back navigation stay usable.
    const review = screen.getByLabelText('Session detail');
    expect(await within(review).findByText('Session header could not be loaded.')).toBeVisible();
    expect(within(review).getByRole('button', { name: 'Reload page' })).toBeVisible();
    expect(screen.getByRole('main')).toBeVisible();

    // Act by clicking Back to return to the parent chat.
    fireEvent.click(
      within(screen.getByLabelText('Session detail')).getByRole('button', { name: 'Back' }),
    );
    await waitFor(() => expect(screen.queryByLabelText('Session detail')).toBeNull());
  });
});
