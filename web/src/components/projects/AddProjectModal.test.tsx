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
    if (new URL(String(input), location.origin).searchParams.get('path') !== '/dev')
      return Response.json({
        path: '/huge',
        entries: Array.from({ length: 250 }, (_, i) => ({
          name: `Folder ${i}`,
          path: `/huge/${i}`,
        })),
      });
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
    // Act by visiting the other tab and returning with the shared keyboard navigation.
    const browseTab = screen.getByRole('tab', { selected: true });
    fireEvent.keyDown(browseTab, { key: 'End' });
    // Assert the two-tab dialog remains a separate focus cycle.
    const second = screen.getByRole('tab', { selected: true });
    expect(second).not.toBe(browseTab);
    expect(second).toHaveFocus();
    fireEvent.keyDown(second, { key: 'Home' });
    expect(browseTab).toHaveFocus();
    // Act by filtering beyond the visible window and navigating by absolute path.
    await screen.findByRole('button', { name: 'Browse Folder 0' });
    expect(screen.getAllByRole('button', { name: /^Browse Folder / })).toHaveLength(200);
    expect(screen.getByText('Showing 200 of 250 folders')).toBeInTheDocument();
    fireEvent.change(screen.getByRole('textbox', { name: 'Filter folders' }), {
      target: { value: '249' },
    });
    expect(screen.getByRole('button', { name: 'Browse Folder 249' })).toBeInTheDocument();
    const path = screen.getByRole('textbox', { name: 'Directory path' });
    expect(path).not.toHaveAttribute('readonly');
    fireEvent.change(path, { target: { value: '/dev' } });
    fireEvent.keyDown(path, { key: 'Enter', code: 'Enter', keyCode: 13 });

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
