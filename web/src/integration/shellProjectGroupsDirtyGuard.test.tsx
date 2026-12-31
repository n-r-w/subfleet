import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { createMemoryRouter, Outlet, RouterProvider } from 'react-router';
import { VirtuosoMockContext } from 'react-virtuoso';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { MonitorShell } from '../components/shell/MonitorShell';
import { FeedbackProvider } from '../components/ui/FeedbackProvider';
import { DirtyGuardProvider } from '../state/DirtyGuardContext';
import { base, inspect, openFile } from '../test/fileBrowser';
import { registerMonitorShellHooks } from '../test/monitorShell';
import {
  authProject,
  defaultProjectGroupsShellResponse,
  makeGroupedTask,
  workProject,
} from '../test/projectGroups';
import { detail, page } from '../test/shell';

/** Mounts MonitorShell under a real data router and DirtyGuardProvider matching App.tsx. */
function mountGuardedShell(initialPath: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter(
    [
      {
        element: (
          <DirtyGuardProvider>
            <Outlet />
          </DirtyGuardProvider>
        ),
        children: [
          { path: '/', element: <MonitorShell themeMode="dark" onToggleTheme={vi.fn()} /> },
          {
            path: '/tasks/:taskId/sessions?/:sessionId?',
            element: <MonitorShell themeMode="dark" onToggleTheme={vi.fn()} />,
          },
          {
            path: '/projects/:projectKey',
            element: <MonitorShell themeMode="dark" onToggleTheme={vi.fn()} />,
          },
          {
            path: '/sessions/:sessionId',
            element: <MonitorShell themeMode="dark" onToggleTheme={vi.fn()} />,
          },
        ],
      },
    ],
    { initialEntries: [initialPath] },
  );
  const view = render(
    <QueryClientProvider client={client}>
      <ConfigProvider theme={{ token: { motion: false } }}>
        <FeedbackProvider>
          <VirtuosoMockContext.Provider value={{ viewportHeight: 600, itemHeight: 50 }}>
            <RouterProvider router={router} />
          </VirtuosoMockContext.Provider>
        </FeedbackProvider>
      </ConfigProvider>
    </QueryClientProvider>,
  );
  return { ...view, client, router };
}

/** Opens main.go from the Files browser and applies an unsaved edit to trigger dirty state. */
async function openDirtyBrowserFile(editedLine: string) {
  await openFile('main.go');
  const stage = await screen.findByRole('region', { name: 'Inspection' });
  const textbox = await within(stage).findByRole('textbox');
  const line = textbox.querySelector('.cm-line');
  if (!line) throw new Error('Expected CM6 line element');
  act(() => {
    line.textContent = editedLine;
  });
  await within(stage).findByRole('button', { name: 'Save' });
  return { stage, textbox };
}

/** Finds the active Unsaved changes guard modal without colliding with other open dialogs. */
async function findUnsavedDialog() {
  const prompt = await screen.findByText(/Save or discard your changes/);
  const dialog = prompt.closest<HTMLElement>('[role="dialog"]');
  if (!dialog) throw new Error('Expected Unsaved changes dialog');
  return dialog;
}

describe('Project groups, destructive lifecycle actions, and dirty editor navigation guard', () => {
  registerMonitorShellHooks();

  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
  });

  // Switching TopBar project groups keeps an open dirty file editor intact without prompting or discarding edits.
  it('keeps an open dirty file editor intact when switching TopBar project groups', async () => {
    // Arrange an active chat under Work with a project-groups catalog and browser file endpoints.
    const workTask = makeGroupedTask('t-work', 'Ship API', workProject);
    const authTask = makeGroupedTask('t-auth', 'Fix OAuth', authProject);
    const taskRequests: string[][] = [];
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/blame/status'))
        return Response.json({ status: 'not_in_repository' });
      if (url.pathname.endsWith('/files/tree')) {
        const folder = url.searchParams.get('path') ?? '';
        return Response.json({
          root_path: base,
          path: folder,
          truncated: false,
          entries:
            folder === 'src'
              ? [
                  {
                    name: 'main.go',
                    kind: 'file',
                    path: 'src/main.go',
                    abs_path: `${base}/src/main.go`,
                  },
                ]
              : [{ name: 'src', kind: 'dir', path: 'src', abs_path: `${base}/src` }],
        });
      }
      if (url.pathname.endsWith('/files/open') && init?.method === 'POST') {
        return Response.json({
          ...inspect('main.go', 'text', `${base}/src/main.go`),
          origin: { kind: 'task', id: workTask.id },
          content_hash: 'h1',
        });
      }
      if (url.pathname.endsWith(`/tasks/${workTask.id}`)) {
        return Response.json({
          ...detail,
          task: { ...workTask, origin: 'registered', physical_cwd: base },
        });
      }
      if (url.pathname.endsWith('/tasks')) {
        const groups = url.searchParams.getAll('group');
        taskRequests.push(groups);
        const tasks = groups.includes('grp_infra')
          ? [{ group_key: authProject.key, task: authTask }]
          : [
              { group_key: workProject.key, task: workTask },
              { group_key: authProject.key, task: authTask },
            ];
        return Response.json({
          ...page,
          projects: [workProject, authProject],
          tasks,
          groups: tasks.map((entry) => ({ key: entry.group_key, count: 1 })),
        });
      }
      return Response.json({});
    });
    const { router } = mountGuardedShell(`/tasks/${workTask.id}?panel=files`);
    const { stage } = await openDirtyBrowserFile('unsaved-work-edit');

    // Act by scoping TopBar project groups to Infra (excluding the open task's Work project).
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: All groups' }));
    const popover = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(popover).getByRole('button', { name: 'Only Infra' }));

    // Assert the sidebar scope changed while the dirty editor stayed open with its draft intact and no guard prompt.
    await waitFor(() => expect(taskRequests.at(-1)).toEqual(['grp_infra']));
    expect(screen.queryByText('Unsaved changes')).toBeNull();
    expect(router.state.location.pathname).toBe(`/tasks/${workTask.id}`);
    expect(within(stage).getByRole('textbox')).toHaveTextContent('unsaved-work-edit');
    expect(within(stage).getByRole('button', { name: 'Save' })).toBeVisible();
  });

  // Initiating Empty archive or permanent chat deletion while dirty prompts Unsaved changes before deleting.
  it('guards Empty archive and destructive chat delete with Unsaved changes before issuing DELETE requests', async () => {
    // Arrange an archived chat with a dirty open file and spy on DELETE /archive and DELETE /tasks/:id.
    const archivedTask = makeGroupedTask('t-arch', 'Archived cleanup', workProject, {
      archived: true,
    });
    const deleteCalls: string[] = [];
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/blame/status'))
        return Response.json({ status: 'not_in_repository' });
      if (url.pathname.endsWith('/files/tree')) {
        const folder = url.searchParams.get('path') ?? '';
        return Response.json({
          root_path: base,
          path: folder,
          truncated: false,
          entries:
            folder === 'src'
              ? [
                  {
                    name: 'main.go',
                    kind: 'file',
                    path: 'src/main.go',
                    abs_path: `${base}/src/main.go`,
                  },
                ]
              : [{ name: 'src', kind: 'dir', path: 'src', abs_path: `${base}/src` }],
        });
      }
      if (url.pathname.endsWith('/files/open') && init?.method === 'POST') {
        return Response.json({
          ...inspect('main.go', 'text', `${base}/src/main.go`),
          origin: { kind: 'task', id: archivedTask.id },
          content_hash: 'h1',
        });
      }
      if (url.pathname.endsWith(`/tasks/${archivedTask.id}`) && init?.method === 'DELETE') {
        deleteCalls.push(`DELETE ${url.pathname}`);
        return Response.json({ deleted_ids: [archivedTask.id] });
      }
      if (url.pathname.endsWith('/archive') && init?.method === 'DELETE') {
        deleteCalls.push(`DELETE ${url.pathname}`);
        return Response.json({ deleted_ids: [archivedTask.id] });
      }
      if (url.pathname.endsWith(`/tasks/${archivedTask.id}`)) {
        return Response.json({
          ...detail,
          task: { ...archivedTask, origin: 'registered', physical_cwd: base },
        });
      }
      if (url.pathname.endsWith('/tasks')) {
        const archived = url.searchParams.get('archived') === 'true';
        return Response.json({
          ...page,
          projects: [workProject],
          tasks: archived ? [{ group_key: workProject.key, task: archivedTask }] : [],
          groups: archived ? [{ key: workProject.key, count: 1 }] : [],
          total: archived ? 1 : 0,
          matching: archived ? 1 : 0,
          archived_count: 1,
          archive_scope_fingerprint: 'fp-1',
        });
      }
      return Response.json({});
    });
    mountGuardedShell(`/tasks/${archivedTask.id}?panel=files`);
    const { stage } = await openDirtyBrowserFile('precious-archived-draft');

    // Act: enter Archive view while dirty (does not prompt), click Empty archive, then Cancel.
    const chatsPane = screen.getByRole('complementary', { name: 'Chats' });
    fireEvent.click(await within(chatsPane).findByRole('button', { name: /Archive/ }));
    const emptyArchiveButton = await within(chatsPane).findByRole('button', {
      name: /Empty archive/,
    });
    fireEvent.click(emptyArchiveButton);
    const guardDialog = await findUnsavedDialog();
    fireEvent.click(within(guardDialog).getByRole('button', { name: 'Cancel' }));

    // Assert Empty archive modal did not open, no DELETE fired, and the dirty draft remains intact.
    await waitFor(() => expect(screen.queryByText(/Save or discard your changes/)).toBeNull());
    expect(screen.queryByText('Empty archive?')).toBeNull();
    expect(deleteCalls).toEqual([]);
    expect(within(stage).getByRole('textbox')).toHaveTextContent('precious-archived-draft');

    // Act: trigger permanent chat delete from row menu while dirty, then cancel Unsaved changes.
    fireEvent.click(
      within(chatsPane).getByRole('button', { name: `Actions for ${archivedTask.title}` }),
    );
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete permanently' }));
    const popconfirmButtons = await screen.findAllByRole('button', { name: 'Delete permanently' });
    const confirmDeleteButton = popconfirmButtons.at(-1);
    if (!confirmDeleteButton) throw new Error('Expected Delete permanently confirmation button');
    fireEvent.click(confirmDeleteButton);
    const deleteGuard = await findUnsavedDialog();
    fireEvent.click(within(deleteGuard).getByRole('button', { name: 'Cancel' }));

    // Assert chat DELETE did not fire and draft is still preserved.
    await waitFor(() => expect(screen.queryByText(/Save or discard your changes/)).toBeNull());
    expect(deleteCalls).toEqual([]);
    expect(within(stage).getByRole('textbox')).toHaveTextContent('precious-archived-draft');

    // Act: click Empty archive again, choose Discard, then confirm Empty archive? modal.
    fireEvent.click(within(chatsPane).getByRole('button', { name: /Empty archive/ }));
    const discardGuard = await findUnsavedDialog();
    fireEvent.click(within(discardGuard).getByRole('button', { name: 'Discard' }));
    const confirmTitle = await screen.findByText('Empty archive?');
    const confirmModal = confirmTitle.closest<HTMLElement>('[role="dialog"]');
    if (!confirmModal) throw new Error('Expected Empty archive confirmation modal');
    fireEvent.click(within(confirmModal).getByRole('button', { name: 'Empty archive' }));

    // Assert DELETE /archive executes once the operator explicitly discarded the draft.
    await waitFor(() => expect(deleteCalls).toEqual(['DELETE /api/v1/web/archive']));
  });

  // Chats task switch and GlobalSearchOverlay hit selection both prompt Unsaved changes under DirtyGuardProvider.
  it('guards Chats task switch and GlobalSearchOverlay hit activation while a file editor is dirty', async () => {
    // Arrange two active chats and a global history search hit pointing to the second chat.
    const firstTask = makeGroupedTask('t-work', 'First task', workProject);
    const secondTask = makeGroupedTask('t-auth', 'Second task', authProject);
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/blame/status'))
        return Response.json({ status: 'not_in_repository' });
      if (url.pathname.endsWith('/files/tree')) {
        const folder = url.searchParams.get('path') ?? '';
        return Response.json({
          root_path: base,
          path: folder,
          truncated: false,
          entries:
            folder === 'src'
              ? [
                  {
                    name: 'main.go',
                    kind: 'file',
                    path: 'src/main.go',
                    abs_path: `${base}/src/main.go`,
                  },
                ]
              : [{ name: 'src', kind: 'dir', path: 'src', abs_path: `${base}/src` }],
        });
      }
      if (url.pathname.endsWith('/files/open') && init?.method === 'POST') {
        return Response.json({
          ...inspect('main.go', 'text', `${base}/src/main.go`),
          origin: { kind: 'task', id: firstTask.id },
          content_hash: 'h1',
        });
      }
      if (url.pathname.endsWith('/memory/search')) {
        return Response.json({
          query: 'token',
          scope: 'all',
          hits: [
            {
              id: 'hit-1',
              task_id: secondTask.id,
              task_title: secondTask.title,
              project_name: authProject.name,
              project_key: authProject.key,
              block_kind: 'assistant',
              snippet: 'Refresh token fix',
              match_ranges: [{ start: 8, end: 13 }],
              anchor_cursor: 1,
              anchor_slot: 'message',
              created_at: '2026-04-01T10:00:00Z',
              archived: false,
            },
          ],
          truncated: false,
        });
      }
      if (url.pathname.endsWith(`/tasks/${firstTask.id}`)) {
        return Response.json({
          ...detail,
          task: { ...firstTask, origin: 'registered', physical_cwd: base },
        });
      }
      if (url.pathname.endsWith(`/tasks/${secondTask.id}`)) {
        return Response.json({
          ...detail,
          task: { ...secondTask, origin: 'registered', physical_cwd: base },
        });
      }
      if (url.pathname.endsWith('/tasks')) {
        return Response.json({
          ...page,
          projects: [workProject, authProject],
          tasks: [
            { group_key: workProject.key, task: firstTask },
            { group_key: authProject.key, task: secondTask },
          ],
          groups: [
            { key: workProject.key, count: 1 },
            { key: authProject.key, count: 1 },
          ],
        });
      }
      return Response.json({});
    });
    const { router } = mountGuardedShell(`/tasks/${firstTask.id}?panel=files`);
    const { stage } = await openDirtyBrowserFile('dirty-before-switch');

    // Act: click another chat in the Chats sidebar while dirty, then cancel.
    fireEvent.click(await screen.findByText('Second task'));
    const chatGuard = await findUnsavedDialog();
    fireEvent.click(within(chatGuard).getByRole('button', { name: 'Cancel' }));

    // Assert route stayed on First task and dirty draft remained intact.
    await waitFor(() => expect(screen.queryByText(/Save or discard your changes/)).toBeNull());
    expect(router.state.location.pathname).toBe(`/tasks/${firstTask.id}`);
    expect(within(stage).getByRole('textbox')).toHaveTextContent('dirty-before-switch');

    // Act: open GlobalSearchOverlay, search, click hit -> Cancel preserves overlay and draft.
    fireEvent.click(screen.getByTitle('Search history (Ctrl+K)'));
    const searchInput = await screen.findByRole('textbox', { name: 'Search query' });
    fireEvent.change(searchInput, { target: { value: 'token' } });
    const hitButton = await screen.findByText(/Refresh/);
    fireEvent.click(hitButton);
    const searchGuard = await findUnsavedDialog();
    fireEvent.click(within(searchGuard).getByRole('button', { name: 'Cancel' }));

    // Assert Cancel kept route and dirty draft intact.
    await waitFor(() => expect(screen.queryByText(/Save or discard your changes/)).toBeNull());
    expect(router.state.location.pathname).toBe(`/tasks/${firstTask.id}`);
    expect(within(stage).getByRole('textbox')).toHaveTextContent('dirty-before-switch');

    // Act: click the search hit again and choose Discard to navigate.
    fireEvent.click(hitButton);
    const discardDialog = await findUnsavedDialog();
    fireEvent.click(within(discardDialog).getByRole('button', { name: 'Discard' }));

    // Assert navigation proceeded to Second task after discarding edits.
    await waitFor(() => expect(router.state.location.pathname).toBe(`/tasks/${secondTask.id}`));
  });
});
