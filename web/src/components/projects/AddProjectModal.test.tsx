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
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/project-groups')) {
      return Response.json({
        groups: [
          { id: 'grp_infra', name: 'Infra', project_count: 0 },
          { id: 'grp_work', name: 'Work', project_count: 1, project_names: ['api'] },
        ],
        ungrouped_count: 0,
        total_project_count: 1,
      });
    }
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

// AddProjectModal pre-fills initialGroupIds and sends selected group_ids on both local add and clone/create.
it('pre-fills active groups and sends group_ids on local add and clone submission', async () => {
  // Arrange mocked directory listing, project groups catalog, and POST captures.
  const posted: Array<{ path: string; body: Record<string, unknown> }> = [];
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/project-groups')) {
      return Response.json({
        groups: [
          { id: 'grp_infra', name: 'Infra', project_count: 0 },
          { id: 'grp_work', name: 'Work', project_count: 0 },
        ],
        ungrouped_count: 0,
        total_project_count: 0,
      });
    }
    if (url.pathname.endsWith('/directories')) {
      return Response.json({
        path: '/dev',
        entries: [{ name: 'billing', path: '/dev/billing', is_git: true }],
      });
    }
    if (init?.method === 'POST') {
      const body = JSON.parse(String(init.body)) as Record<string, unknown>;
      posted.push({ path: url.pathname, body });
      if (url.pathname.endsWith('/projects/create')) {
        return Response.json(
          {
            operation_id: body.operation_id,
            status: 'succeeded',
            project: { key: 'cloned', name: 'billing', root_path: '/dev/billing' },
          },
          { status: 202 },
        );
      }
      return Response.json(
        { key: 'p', name: 'billing', root_path: '/dev/billing' },
        { status: 201 },
      );
    }
    return Response.json({});
  });
  const onAdded = vi.fn();
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  try {
    render(
      <QueryClientProvider client={queryClient}>
        <ConfigProvider theme={{ token: { motion: false } }}>
          <AddProjectModal initialGroupIds={['grp_work']} onAdded={onAdded} onClose={vi.fn()} />
        </ConfigProvider>
      </QueryClientProvider>,
    );

    // Assert pre-filled Work group tag renders in the shared picker.
    await waitFor(() => expect(screen.getByRole('button', { name: 'Remove Work' })).toBeVisible());

    // Act by adding Infra, selecting the local folder, and submitting.
    fireEvent.click(screen.getByRole('combobox', { name: 'Project groups' }));
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Infra' }));
    fireEvent.click(await screen.findByRole('button', { name: /^billing/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Add project' }));

    // Assert local POST /projects carries the sorted selected group_ids.
    await waitFor(() =>
      expect(posted[0]).toEqual({
        path: '/api/v1/web/projects',
        body: { path: '/dev/billing', group_ids: ['grp_infra', 'grp_work'] },
      }),
    );

    // Act by switching to Clone repository tab and submitting a clone with the same group picker.
    fireEvent.click(screen.getByRole('tab', { name: 'Clone repository' }));
    fireEvent.change(screen.getByRole('textbox', { name: 'Repository URL' }), {
      target: { value: 'https://example.com/org/service.git' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Clone and add' }));

    // Assert POST /projects/create carries the selected group_ids.
    await waitFor(() => expect(posted[1]?.path).toBe('/api/v1/web/projects/create'));
    expect(posted[1]?.body).toMatchObject({
      parent_path: '/dev',
      folder_name: 'service',
      repository_url: 'https://example.com/org/service.git',
      group_ids: ['grp_infra', 'grp_work'],
    });
  } finally {
    fetch.mockRestore();
  }
});
