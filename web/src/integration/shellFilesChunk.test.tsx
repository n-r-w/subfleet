import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { openWorkbench } from '../test/fileBrowser';
import { registerMonitorShellHooks } from '../test/monitorShell';
import { connect } from '../test/workbench';

// Model the chunk request independently of the daemon's Files API.
const chunk = vi.hoisted(() => ({ start: vi.fn(), reject: () => {} }));
vi.mock(
  '../components/files/FilesPane',
  () =>
    new Promise((_resolve, reject) => {
      chunk.start();
      chunk.reject = () => reject(new Error('Files chunk unavailable'));
    }),
);

registerMonitorShellHooks();

// An unavailable Files chunk is confined to the inspector and leaves its tabs usable.
it('requests the Files chunk on demand and shows an explicit recovery action', async () => {
  // Arrange an idle chat with Changes selected rather than Files.
  vi.spyOn(console, 'error').mockImplementation(() => {});
  openWorkbench({
    path: '/tasks/orch-alpha?panel=changes',
    override: (url) =>
      url.pathname.endsWith('/changes')
        ? Response.json({ root: '/work/alpha-repo', files: [] })
        : undefined,
  });
  await connect();
  expect(await screen.findByText('No local changes.')).toBeVisible();
  expect(chunk.start).not.toHaveBeenCalled();
  // Act by selecting Files, then failing its download.
  fireEvent.click(await screen.findByRole('button', { name: 'Files' }));
  await waitFor(() => expect(chunk.start).toHaveBeenCalledOnce());
  await act(async () => chunk.reject());
  // Assert the fallback offers a reload and does not take over the Workbench.
  expect(await screen.findByText('Files could not be loaded.')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Reload page' })).toBeVisible();
  expect(screen.getByRole('main')).toBeVisible();
  // Act by switching directly from the failed Files tab to Changes.
  fireEvent.click(screen.getByRole('button', { name: 'Changes' }));
  // Assert the healthy tab mounts its own content rather than inheriting the error.
  expect(await screen.findByText('No local changes.')).toBeVisible();
});
