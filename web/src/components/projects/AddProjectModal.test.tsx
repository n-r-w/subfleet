import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { expect, it, vi } from 'vitest';
import AddProjectModal from './AddProjectModal';

// Folder browsing marks duplicates and real mutation errors do not dismiss the modal.
it('registers a selected folder and leaves the dialog open on a concurrent duplicate', async () => {
  // Arrange a browsable host directory and sequential add responses.
  const added = { key: 'p', name: 'Repo' };
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    if (init?.method === 'POST') {
      if (JSON.parse(String(init.body)).path === '/dev/repo')
        return Response.json(
          { code: 'project_already_exists', error: 'Concurrent registration' },
          { status: 409 },
        );
      return Response.json(added, { status: 201 });
    }
    expect(String(input)).toContain('check_projects=true');
    return Response.json({
      path: '/dev',
      home_path: '/dev',
      entries: [
        { name: 'Existing', path: '/dev/existing', already_added: true, is_git: true },
        { name: 'Repo', path: '/dev/repo', is_git: true },
        { name: 'Plain folder', path: '/dev/plain', is_git: false },
      ],
    });
  });
  const onAdded = vi.fn();
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  try {
    render(
      <QueryClientProvider client={queryClient}>
        <ConfigProvider theme={{ token: { motion: false } }}>
          <AddProjectModal onAdded={onAdded} onClose={vi.fn()} />
        </ConfigProvider>
      </QueryClientProvider>,
    );
    // Assert a duplicate cannot be selected, and Git status is visible before choosing.
    const existing = await screen.findByRole('button', { name: /^Existing/ });
    expect(existing).toBeDisabled();
    await waitFor(() => expect(within(existing).getByText('added')).toBeVisible());
    expect(within(screen.getByRole('button', { name: /^Repo/ })).getByText('git')).toBeVisible();
    // Act by selecting a folder registered concurrently.
    fireEvent.click(screen.getByRole('button', { name: /^Repo/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Add project' }));
    // Assert its error stays in the dialog and no success is reported.
    expect(await screen.findByText('Concurrent registration')).toBeVisible();
    expect(onAdded).not.toHaveBeenCalled();
    // Act and assert: a different folder succeeds in the same dialog.
    fireEvent.click(screen.getByRole('button', { name: /^Plain folder/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Add project' }));
    await vi.waitFor(() => expect(onAdded).toHaveBeenCalledWith(added));
  } finally {
    fetch.mockRestore();
  }
});
