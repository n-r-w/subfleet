import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { expect, it, vi } from 'vitest';
import AddProjectModal from './AddProjectModal';

/** Mount a project picker with two directories and an observable operation lifecycle. */
function picker() {
  const onAdded = vi.fn();
  const project = { key: 'p', name: 'demo', root_path: '/dev/demo' };
  const requests: Record<string, unknown>[] = [];
  const cancel = vi.fn();
  let status = 'running';
  let published = false;
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const path = new URL(String(input), location.origin).pathname;
    if (path.endsWith('/project-groups')) {
      return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
    }
    if (path.endsWith('/directories'))
      return Response.json({
        path: '/dev',
        entries: [
          { name: 'taken', path: '/dev/taken' },
          { name: 'parent', path: '/dev/parent' },
          ...(published ? [{ name: 'demo', path: '/dev/demo' }] : []),
        ],
      });
    if (path.endsWith('/projects') && init?.method === 'POST') {
      requests.push(JSON.parse(String(init.body)));
      return Response.json(project, { status: 201 });
    }
    if (path.endsWith('/projects/create') && init?.method === 'POST') {
      const body = JSON.parse(String(init.body));
      requests.push(body);
      status = body.repository_url ? 'running' : 'succeeded';
      return Response.json(
        {
          operation_id: body.operation_id,
          status,
          project: status === 'succeeded' ? project : undefined,
        },
        { status: 202 },
      );
    }
    if (path.endsWith(`/worktree-operations/${requests.at(-1)?.operation_id}`)) {
      if (init?.method === 'DELETE') {
        cancel();
        status = 'canceled';
      }
      return Response.json({
        status,
        project: status === 'succeeded' ? project : undefined,
        error:
          status === 'failed'
            ? published
              ? 'Could not save project'
              : 'Git remote unavailable'
            : undefined,
      });
    }
    throw new Error(path);
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(
    <QueryClientProvider client={client}>
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AddProjectModal onAdded={onAdded} onClose={vi.fn()} />
      </ConfigProvider>
    </QueryClientProvider>,
  );
  return {
    onAdded,
    requests,
    project,
    cancel,
    publishWithoutRegistration: () => {
      published = true;
      status = 'failed';
      return client.invalidateQueries({ queryKey: ['directories'] });
    },
    finish: (next: string) => {
      status = next;
    },
    close: () => {
      view.unmount();
      client.clear();
      fetch.mockRestore();
    },
  };
}

// Folder changes update the default label without overwriting an explicit name.
it('adds an existing folder with its own display name', async () => {
  // Arrange a folder with a suggested name.
  const ui = picker();
  try {
    fireEvent.click(await screen.findByText('taken'));
    const field = screen.getByRole('textbox', { name: 'Project name' });
    expect(field).toHaveAttribute('placeholder', 'taken');
    // Act by choosing another folder after typing a name.
    fireEvent.change(field, { target: { value: 'My project' } });
    fireEvent.click(screen.getByText('parent'));
    fireEvent.click(screen.getByRole('button', { name: 'Add project' }));
    // Assert the display name and path are independent.
    await waitFor(() =>
      expect(ui.requests).toEqual([{ path: '/dev/parent', display_name: 'My project' }]),
    );
  } finally {
    ui.close();
  }
});

// A new local directory can be plain or initialized and never reuses an existing name.
it.each([false, true])('creates and registers a new folder (Git: %s)', async (init) => {
  // Arrange the existing directory and optional Git preference.
  const ui = picker();
  try {
    await screen.findByText('taken');
    fireEvent.click(screen.getByRole('button', { name: 'New folder' }));
    const input = screen.getByRole('textbox', { name: 'Folder name' });
    const checkbox = screen.getByRole('checkbox', { name: 'Initialize Git repository' });
    // Assert a name can be typed immediately, without first clicking below the list.
    expect(input).toHaveFocus();
    expect(checkbox).not.toBeChecked();
    if (init) fireEvent.click(checkbox);
    // Act with a conflicting child name.
    fireEvent.change(input, { target: { value: 'taken' } });
    // Assert a duplicate can't be submitted.
    const submit = screen.getByRole('button', { name: 'Create and add' });
    expect(submit).toBeDisabled();
    // Act by editing the destination while a valid name is ready.
    fireEvent.change(input, { target: { value: 'demo' } });
    const path = screen.getByRole('textbox', { name: 'Directory path' });
    fireEvent.change(path, { target: { value: '/another' } });
    // Assert a draft path cannot send a request to the old destination.
    expect(submit).toBeDisabled();
    // Act by restoring the displayed parent without navigating.
    fireEvent.change(path, { target: { value: '/dev' } });
    // Assert the original selection becomes usable again.
    expect(submit).toBeEnabled();
    // Act with a label distinct from the directory name.
    fireEvent.change(screen.getByRole('textbox', { name: 'Project name' }), {
      target: { value: 'Demo app' },
    });
    fireEvent.click(submit);
    // Assert the selected parent and Git mode reach the server before reveal.
    await waitFor(() => expect(ui.onAdded).toHaveBeenCalledWith(ui.project));
    expect(ui.requests).toEqual([
      {
        operation_id: expect.any(String),
        parent_path: '/dev',
        folder_name: 'demo',
        display_name: 'Demo app',
        initialize_git: init,
      },
    ]);
  } finally {
    ui.close();
  }
});

// A directory refresh can reveal the completed clone before a failed registration is reported.
it('keeps the registration error visible while preventing a second clone over the result', async () => {
  // Arrange a pending clone.
  const ui = picker();
  try {
    await screen.findByText('taken');
    fireEvent.click(screen.getByRole('tab', { name: 'Clone repository' }));
    fireEvent.change(screen.getByRole('textbox', { name: 'Repository URL' }), {
      target: { value: 'https://example.org/demo.git' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Clone and add' }));
    await waitFor(() => expect(ui.requests).toHaveLength(1));
    // Act by refreshing folders once the clone is on disk but registration failed.
    await ui.publishWithoutRegistration();
    // Assert the original cause remains visible and the completed checkout is selectable locally.
    expect(await screen.findByText('Could not save project', {}, { timeout: 2000 })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Retry clone' })).toBeDisabled();
    expect(ui.onAdded).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('tab', { name: 'Local folder' }));
    expect(screen.getByRole('button', { name: 'demo' })).toBeEnabled();
  } finally {
    ui.close();
  }
});

// Cloning owns one cancellable operation, retains a custom directory and supports retry after failure.
it('clones from SSH or HTTPS and only reveals the project on success', async () => {
  // Arrange a URL that supplies a default directory name.
  const ui = picker();
  try {
    await screen.findByText('taken');
    fireEvent.click(screen.getByRole('tab', { name: 'Clone repository' }));
    const url = screen.getByRole('textbox', { name: 'Repository URL' });
    const name = screen.getByRole('textbox', { name: 'Folder name' });
    fireEvent.change(url, { target: { value: 'git@example.org:org/demo.git' } });
    expect(name).toHaveValue('demo');
    // Act with a custom name and a revised URL.
    fireEvent.change(name, { target: { value: 'my-copy' } });
    fireEvent.change(url, { target: { value: 'https://example.org/org/source.git' } });
    fireEvent.click(screen.getByRole('button', { name: 'Clone and add' }));
    // Assert only the requested remote and destination were submitted.
    await waitFor(() =>
      expect(ui.requests).toEqual([
        {
          operation_id: expect.any(String),
          parent_path: '/dev',
          folder_name: 'my-copy',
          repository_url: 'https://example.org/org/source.git',
        },
      ]),
    );
    // Act and assert cancellation keeps the form available.
    fireEvent.click(await screen.findByRole('button', { name: 'Cancel clone' }));
    await waitFor(() => expect(ui.cancel).toHaveBeenCalledOnce());
    expect(await screen.findByRole('textbox', { name: 'Folder name' })).toHaveValue('my-copy');
    expect(ui.onAdded).not.toHaveBeenCalled();
    // Act and assert a remote error is recoverable without dismissing the dialog.
    fireEvent.click(screen.getByRole('button', { name: 'Clone and add' }));
    await waitFor(() => expect(ui.requests).toHaveLength(2));
    ui.finish('failed');
    expect(await screen.findByText('Git remote unavailable', {}, { timeout: 2000 })).toBeVisible();
    // Act by retrying the failed operation.
    fireEvent.click(screen.getByRole('button', { name: 'Retry clone' }));
    await waitFor(() => expect(ui.requests).toHaveLength(3));
    ui.finish('succeeded');
    // Assert each settled attempt has its own identity and only success reveals the project.
    await waitFor(() => expect(ui.onAdded).toHaveBeenCalledOnce(), { timeout: 2000 });
    expect(new Set(ui.requests.map((r) => r.operation_id)).size).toBe(3);
  } finally {
    ui.close();
  }
});
