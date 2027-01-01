import { EditorView } from '@codemirror/view';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { createMemoryRouter, Outlet, RouterProvider } from 'react-router';
import { VirtuosoMockContext } from 'react-virtuoso';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { WebFileResponse } from '../api/types';
import { MonitorShell } from '../components/shell/MonitorShell';
import { FeedbackProvider } from '../components/ui/FeedbackProvider';
import { DirtyGuardProvider } from '../state/DirtyGuardContext';
import { NavigationHistoryProvider } from '../state/NavigationHistoryContext';
import { PROJECT_GROUPS_STORAGE_KEY } from '../state/useProjectGroups';
import { base, inspect, openFile } from '../test/fileBrowser';
import { registerMonitorShellHooks } from '../test/monitorShell';
import {
  authProject,
  defaultProjectGroupsShellResponse,
  makeGroupedTask,
  makeProjectGroupsCatalog,
  workProject,
} from '../test/projectGroups';
import { detail, page, StubEventSource } from '../test/shell';

/** Mounts MonitorShell under a real data router and DirtyGuardProvider matching App.tsx. */
function mountGuardedShell(initialPath: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter(
    [
      {
        element: (
          <NavigationHistoryProvider storage={null} getBrowserBounds={() => ({})}>
            <DirtyGuardProvider>
              <Outlet />
            </DirtyGuardProvider>
          </NavigationHistoryProvider>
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

/** Serves the shared src/main.go tree, open, and blame endpoints for dirty-guard shell scenarios. */
function defaultMainFileResponse(
  url: URL,
  init: RequestInit | undefined,
  origin: WebFileResponse['origin'],
  rootPath = base,
): Response | undefined {
  if (url.pathname.endsWith('/blame/status')) {
    return Response.json({ status: 'not_in_repository' });
  }
  if (url.pathname.endsWith('/files/tree')) {
    const folder = url.searchParams.get('path') ?? '';
    return Response.json({
      root_path: rootPath,
      path: folder,
      truncated: false,
      entries:
        folder === 'src'
          ? [
              {
                name: 'main.go',
                kind: 'file',
                path: 'src/main.go',
                abs_path: `${rootPath}/src/main.go`,
              },
            ]
          : [{ name: 'src', kind: 'dir', path: 'src', abs_path: `${rootPath}/src` }],
    });
  }
  if (url.pathname.endsWith('/files/open') && init?.method === 'POST') {
    return Response.json({
      ...inspect('main.go', 'text', `${rootPath}/src/main.go`),
      origin,
      content_hash: 'h1',
    });
  }
  return undefined;
}

/** Replaces the active Inspection editor contents via a real CodeMirror transaction. */
function editInspectionText(stage: HTMLElement, nextText: string) {
  const textbox = within(stage).getByRole('textbox');
  const view = EditorView.findFromDOM(textbox);
  if (!view) throw new Error('Expected mounted CodeMirror EditorView');
  act(() => {
    view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: nextText } });
  });
}

/** Opens main.go from the Files browser and applies an unsaved edit to trigger dirty state. */
async function openDirtyBrowserFile(editedLine: string) {
  await openFile('main.go');
  const stage = await screen.findByRole('region', { name: 'Inspection' });
  await within(stage).findByRole('textbox');
  editInspectionText(stage, editedLine);
  await within(stage).findByRole('button', { name: 'Save' });
  return { stage, textbox: within(stage).getByRole('textbox') };
}

/** Queries the Unsaved changes guard dialog by dialog role and its distinctive Discard/Cancel actions. */
function queryUnsavedDialog(): HTMLElement | undefined {
  return screen
    .queryAllByRole('dialog')
    .find(
      (dialog) =>
        within(dialog).queryByRole('button', { name: 'Discard' }) !== null &&
        within(dialog).queryByRole('button', { name: 'Cancel' }) !== null,
    );
}

/** Waits for the Unsaved changes guard modal without matching unrelated open dialogs. */
async function findUnsavedDialog() {
  let dialog: HTMLElement | undefined;
  await waitFor(() => {
    dialog = queryUnsavedDialog();
    expect(dialog).toBeDefined();
  });
  if (!dialog) throw new Error('Expected Unsaved changes dialog');
  return dialog;
}

/** Queries an open confirmation dialog by its primary confirm button name. */
function queryDialogByConfirmAction(actionName: string): HTMLElement | undefined {
  return screen
    .queryAllByRole('dialog')
    .find((dialog) => within(dialog).queryByRole('button', { name: actionName }) !== null);
}

/** Waits for a confirmation dialog identified by its primary confirm button name. */
async function findDialogByConfirmAction(actionName: string) {
  let dialog: HTMLElement | undefined;
  await waitFor(() => {
    dialog = queryDialogByConfirmAction(actionName);
    expect(dialog).toBeDefined();
  });
  if (!dialog) throw new Error(`Expected confirmation dialog with "${actionName}" action`);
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
      const fileResponse = defaultMainFileResponse(url, init, { kind: 'task', id: workTask.id });
      if (fileResponse) return fileResponse;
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
    expect(queryUnsavedDialog()).toBeUndefined();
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
      const fileResponse = defaultMainFileResponse(url, init, {
        kind: 'task',
        id: archivedTask.id,
      });
      if (fileResponse) return fileResponse;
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
    await waitFor(() => expect(queryUnsavedDialog()).toBeUndefined());
    expect(queryDialogByConfirmAction('Empty archive')).toBeUndefined();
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
    await waitFor(() => expect(queryUnsavedDialog()).toBeUndefined());
    expect(deleteCalls).toEqual([]);
    expect(within(stage).getByRole('textbox')).toHaveTextContent('precious-archived-draft');

    // Act: click Empty archive again, choose Discard, then confirm the Empty archive dialog.
    fireEvent.click(within(chatsPane).getByRole('button', { name: /Empty archive/ }));
    const discardGuard = await findUnsavedDialog();
    fireEvent.click(within(discardGuard).getByRole('button', { name: 'Discard' }));
    const confirmModal = await findDialogByConfirmAction('Empty archive');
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
      const fileResponse = defaultMainFileResponse(url, init, { kind: 'task', id: firstTask.id });
      if (fileResponse) return fileResponse;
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
    await waitFor(() => expect(queryUnsavedDialog()).toBeUndefined());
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
    await waitFor(() => expect(queryUnsavedDialog()).toBeUndefined());
    expect(router.state.location.pathname).toBe(`/tasks/${firstTask.id}`);
    expect(within(stage).getByRole('textbox')).toHaveTextContent('dirty-before-switch');

    // Act: click the search hit again and choose Discard to navigate.
    fireEvent.click(hitButton);
    const discardDialog = await findUnsavedDialog();
    fireEvent.click(within(discardDialog).getByRole('button', { name: 'Discard' }));

    // Assert navigation proceeded to Second task after discarding edits.
    await waitFor(() => expect(router.state.location.pathname).toBe(`/tasks/${secondTask.id}`));
  });

  // Deleting an unrelated chat while another task has an unsaved draft skips the dirty guard and preserves the draft.
  it('skips the dirty guard and leaves the active draft untouched when deleting an unrelated chat', async () => {
    // Arrange two active chats across projects with an unsaved edit open on the first chat.
    const activeTask = makeGroupedTask('t-work', 'Active draft task', workProject);
    const otherTask = makeGroupedTask('t-auth', 'Unrelated task', authProject);
    const deleteCalls: string[] = [];
    const putCalls: string[] = [];
    let otherDeleted = false;
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      const fileResponse = defaultMainFileResponse(url, init, { kind: 'task', id: activeTask.id });
      if (fileResponse) return fileResponse;
      if (init?.method === 'PUT') {
        putCalls.push(url.pathname);
        return Response.json({});
      }
      if (url.pathname.endsWith(`/tasks/${otherTask.id}`) && init?.method === 'DELETE') {
        otherDeleted = true;
        deleteCalls.push(`DELETE ${url.pathname}`);
        return Response.json({ deleted_ids: [otherTask.id] });
      }
      if (url.pathname.endsWith(`/tasks/${activeTask.id}`)) {
        return Response.json({
          ...detail,
          task: { ...activeTask, origin: 'registered', physical_cwd: base },
        });
      }
      if (url.pathname.endsWith('/tasks')) {
        const tasks = otherDeleted
          ? [{ group_key: workProject.key, task: activeTask }]
          : [
              { group_key: workProject.key, task: activeTask },
              { group_key: authProject.key, task: otherTask },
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
    const { router } = mountGuardedShell(`/tasks/${activeTask.id}?panel=files`);
    const { stage } = await openDirtyBrowserFile('keep-active-draft-intact');

    // Act: permanently delete the unrelated chat from its sidebar menu.
    const chatsPane = screen.getByRole('complementary', { name: 'Chats' });
    fireEvent.click(
      within(chatsPane).getByRole('button', { name: `Actions for ${otherTask.title}` }),
    );
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete permanently' }));
    const confirmButtons = await screen.findAllByRole('button', { name: 'Delete permanently' });
    const confirmDelete = confirmButtons.at(-1);
    if (!confirmDelete) throw new Error('Expected Delete permanently confirmation button');
    fireEvent.click(confirmDelete);

    // Assert DELETE executed for the unrelated chat without any dirty prompt or PUT, and active draft stayed intact.
    await waitFor(() => expect(deleteCalls).toEqual([`DELETE /api/v1/web/tasks/${otherTask.id}`]));
    expect(queryUnsavedDialog()).toBeUndefined();
    expect(putCalls).toEqual([]);
    expect(router.state.location.pathname).toBe(`/tasks/${activeTask.id}`);
    expect(within(stage).getByRole('textbox')).toHaveTextContent('keep-active-draft-intact');
    expect(within(stage).getByRole('button', { name: 'Save' })).toBeVisible();
  });

  it('keeps the active registration and draft when removal is cancelled at the settings guard', async () => {
    // Arrange
    const remove = vi.fn();
    globalThis.fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), location.origin);
      if (init?.method === 'DELETE') remove();
      if (url.pathname.endsWith('/changes'))
        return Response.json({ files: [], root: workProject.path });
      if (url.pathname.endsWith('/summary'))
        return Response.json({
          project: workProject,
          registered: true,
          active_count: 0,
          archived_count: 0,
          managed_worktrees_count: 0,
          running_chats: 0,
          active_subagents: 0,
          external_active_sessions: 0,
        });
      if (url.pathname.endsWith('/tasks'))
        return Response.json({
          ...page,
          projects: [workProject],
          tasks: [],
          groups: [{ key: workProject.key, count: 0 }],
          total: 0,
          matching: 0,
        });
      if (url.pathname.endsWith('/worktrees'))
        return Response.json({ main_checkout: { path: workProject.path }, worktrees: [] });
      return defaultProjectGroupsShellResponse(url) ?? Response.json({});
    });
    mountGuardedShell(`/projects/${workProject.key}?tab=general`);
    const input = await screen.findByLabelText('Project name');
    fireEvent.change(input, { target: { value: 'Unsaved' } });
    // Act
    fireEvent.click(await screen.findByRole('button', { name: `Actions for ${workProject.name}` }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Remove project' }));
    fireEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Remove project' }),
    );
    const guard = await findUnsavedDialog();
    fireEvent.click(within(guard).getByRole('button', { name: 'Cancel' }));
    // Assert
    expect(remove).not.toHaveBeenCalled();
    expect(input).toHaveValue('Unsaved');
  });

  // Edits made while a project deletion summary lookup is pending are caught by the dirty guard at final confirmation.
  it('guards edits typed during project summary lookup at final confirmation and blocks DELETE on Cancel', async () => {
    // Arrange an archived chat with a clean open file and a deferred project summary response.
    const archivedTask = makeGroupedTask('t-arch', 'Archived edit target', workProject, {
      archived: true,
    });
    const deleteCalls: string[] = [];
    let resolveSummary!: (response: Response) => void;
    let summaryCalls = 0;
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      const fileResponse = defaultMainFileResponse(url, init, {
        kind: 'task',
        id: archivedTask.id,
      });
      if (fileResponse) return fileResponse;
      if (url.pathname.endsWith(`/projects/${workProject.key}/summary`)) {
        summaryCalls += 1;
        return new Promise<Response>((resolve) => {
          resolveSummary = resolve;
        });
      }
      if (url.pathname.endsWith(`/projects/${workProject.key}`) && init?.method === 'DELETE') {
        deleteCalls.push(`DELETE ${url.pathname}`);
        return Response.json({ deleted_ids: [archivedTask.id], project_deleted: false });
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
    await openFile('main.go');
    const stage = await screen.findByRole('region', { name: 'Inspection' });
    await within(stage).findByRole('textbox');

    // Act: trigger project Delete archived while clean, type during the pending summary lookup, then confirm.
    const chatsPane = screen.getByRole('complementary', { name: 'Chats' });
    fireEvent.click(await within(chatsPane).findByRole('button', { name: /Archive/ }));
    fireEvent.click(
      await within(chatsPane).findByRole('button', { name: `Actions for ${workProject.name}` }),
    );
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete archived' }));
    await waitFor(() => expect(summaryCalls).toBe(1));

    editInspectionText(stage, 'typed-during-summary-lookup');
    await within(stage).findByRole('button', { name: 'Save' });

    await act(async () => {
      resolveSummary(
        Response.json({
          project: workProject,
          active_count: 0,
          archived_count: 1,
          running_chats: 0,
          active_subagents: 0,
          external_active_sessions: 0,
          managed_worktrees_count: 0,
        }),
      );
    });
    const confirmModal = await findDialogByConfirmAction('Delete archived');
    fireEvent.click(within(confirmModal).getByRole('button', { name: 'Delete archived' }));

    // Assert Unsaved changes guard intercepts the final confirmation and Cancel prevents DELETE.
    const guardDialog = await findUnsavedDialog();
    fireEvent.click(within(guardDialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(queryUnsavedDialog()).toBeUndefined());
    expect(deleteCalls).toEqual([]);
    expect(within(stage).getByRole('textbox')).toHaveTextContent('typed-during-summary-lookup');
  });

  // Removing the selected project group while the Empty archive dirty prompt is open drops the stale confirmation.
  it('does not resurrect a stale Empty archive dialog when the selected group is removed during the dirty prompt', async () => {
    // Arrange a Work-scoped archived task with a dirty file and a mutable group catalog.
    localStorage.setItem(PROJECT_GROUPS_STORAGE_KEY, JSON.stringify(['grp_work']));
    const archivedTask = makeGroupedTask('t-arch', 'Scoped archived task', workProject, {
      archived: true,
    });
    const deleteCalls: string[] = [];
    let catalogRemovedWork = false;
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
      if (url.pathname.endsWith('/project-groups')) {
        const baseCatalog = makeProjectGroupsCatalog();
        return Response.json(
          catalogRemovedWork
            ? makeProjectGroupsCatalog({
                groups: baseCatalog.groups.filter((group) => group.id !== 'grp_work'),
              })
            : baseCatalog,
        );
      }
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      const fileResponse = defaultMainFileResponse(url, init, {
        kind: 'task',
        id: archivedTask.id,
      });
      if (fileResponse) return fileResponse;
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
          archive_scope_fingerprint: 'fp-work-1',
        });
      }
      return Response.json({});
    });
    const { client } = mountGuardedShell(`/tasks/${archivedTask.id}?panel=files`);
    await openDirtyBrowserFile('scoped-draft');

    // Act: click Empty archive while scoped to Work -> Unsaved changes opens -> catalog removes Work -> Discard.
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Project groups: Work' })).toBeVisible(),
    );
    const chatsPane = screen.getByRole('complementary', { name: 'Chats' });
    fireEvent.click(await within(chatsPane).findByRole('button', { name: /Archive/ }));
    const emptyButton = await within(chatsPane).findByRole('button', { name: /Empty archive/ });
    await waitFor(() => expect(emptyButton).toBeEnabled());
    fireEvent.click(emptyButton);
    const guardDialog = await findUnsavedDialog();

    catalogRemovedWork = true;
    await act(async () => {
      await client.invalidateQueries({ queryKey: ['projectGroups'] });
    });
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Project groups: All groups' })).toBeVisible(),
    );

    fireEvent.click(within(guardDialog).getByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(queryUnsavedDialog()).toBeUndefined());

    // Assert the obsolete Work-scoped Empty archive dialog never opens and no DELETE fires.
    expect(queryDialogByConfirmAction('Empty archive')).toBeUndefined();
    expect(deleteCalls).toEqual([]);
  });

  // In-flight single-chat permanent deletion renders the affected workspace inert and releases it on failure.
  it('marks the active workspace inert while single-chat DELETE is pending and releases it on failure', async () => {
    // Arrange a clean task with an open file and a deferred failing DELETE /tasks/:id response.
    const activeTask = makeGroupedTask('t-work', 'Target chat', workProject);
    let resolveDelete!: (response: Response) => void;
    let deleteStarted = false;
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      const fileResponse = defaultMainFileResponse(url, init, { kind: 'task', id: activeTask.id });
      if (fileResponse) return fileResponse;
      if (url.pathname.endsWith(`/tasks/${activeTask.id}`) && init?.method === 'DELETE') {
        deleteStarted = true;
        return new Promise<Response>((resolve) => {
          resolveDelete = resolve;
        });
      }
      if (url.pathname.endsWith(`/tasks/${activeTask.id}`)) {
        return Response.json({
          ...detail,
          task: { ...activeTask, origin: 'registered', physical_cwd: base },
        });
      }
      if (url.pathname.endsWith('/tasks')) {
        return Response.json({
          ...page,
          projects: [workProject],
          tasks: [{ group_key: workProject.key, task: activeTask }],
          groups: [{ key: workProject.key, count: 1 }],
        });
      }
      return Response.json({});
    });
    mountGuardedShell(`/tasks/${activeTask.id}?panel=files`);
    await openFile('main.go');
    await screen.findByRole('region', { name: 'Inspection' });

    // Act: confirm single-chat Delete permanently while the DELETE request stays pending.
    const chatsPane = screen.getByRole('complementary', { name: 'Chats' });
    fireEvent.click(
      within(chatsPane).getByRole('button', { name: `Actions for ${activeTask.title}` }),
    );
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete permanently' }));
    const confirmButtons = await screen.findAllByRole('button', { name: 'Delete permanently' });
    const confirmDelete = confirmButtons.at(-1);
    if (!confirmDelete) throw new Error('Expected Delete permanently confirmation button');
    fireEvent.click(confirmDelete);
    await waitFor(() => expect(deleteStarted).toBe(true));

    // Assert main workspace is inert while DELETE is in flight so no new edits can be entered.
    expect(screen.getByRole('main')).toHaveAttribute('inert');

    // Act: fail the DELETE request and assert interactivity is restored.
    await act(async () => {
      resolveDelete(Response.json({ error: 'delete failed' }, { status: 500 }));
    });
    await waitFor(() => expect(screen.getByRole('main')).not.toHaveAttribute('inert'));
  });

  // Emptying archive guards conservatively while an active task detail refresh is in flight or Archive already reports it archived.
  it('guards Empty archive while active task detail refresh is pending after archiving, while preserving settled active bypass', async () => {
    // Arrange a settled active task with a dirty file, plus an unrelated archived task for the settled bypass check.
    const activeTask = makeGroupedTask('t-work', 'Active becoming archived', workProject, {
      archived: false,
    });
    const otherArchived = makeGroupedTask('t-other-arch', 'Unrelated archived', authProject, {
      archived: true,
    });
    const deleteCalls: string[] = [];
    let activeNowArchived = false;
    let otherArchiveDeleted = false;
    let taskDetailFetches = 0;
    let resolveHeldTaskRefresh!: (response: Response) => void;
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      const fileResponse = defaultMainFileResponse(url, init, { kind: 'task', id: activeTask.id });
      if (fileResponse) return fileResponse;
      if (url.pathname.endsWith('/archive') && init?.method === 'DELETE') {
        deleteCalls.push(`DELETE ${url.pathname}`);
        if (!activeNowArchived) {
          otherArchiveDeleted = true;
          return Response.json({ deleted_ids: [otherArchived.id] });
        }
        return Response.json({ deleted_ids: [activeTask.id] });
      }
      if (url.pathname.endsWith(`/tasks/${activeTask.id}`)) {
        taskDetailFetches += 1;
        if (taskDetailFetches >= 2) {
          return new Promise<Response>((resolve) => {
            resolveHeldTaskRefresh = resolve;
          });
        }
        return Response.json({
          ...detail,
          metadata_digest: 'boot:1',
          task: { ...activeTask, origin: 'registered', physical_cwd: base },
        });
      }
      if (url.pathname.endsWith('/tasks')) {
        const archived = url.searchParams.get('archived') === 'true';
        const archivedRows = activeNowArchived
          ? [{ group_key: workProject.key, task: { ...activeTask, archived: true } }]
          : otherArchiveDeleted
            ? []
            : [{ group_key: authProject.key, task: otherArchived }];
        const activeRows = activeNowArchived
          ? []
          : [{ group_key: workProject.key, task: activeTask }];
        const rows = archived ? archivedRows : activeRows;
        return Response.json({
          ...page,
          fleet_cut: 'boot:1',
          projects: [workProject, authProject],
          tasks: rows,
          groups: rows.map((entry) => ({ key: entry.group_key, count: 1 })),
          total: rows.length,
          matching: rows.length,
          archived_count: archivedRows.length,
          archive_scope_fingerprint: activeNowArchived ? 'fp-active-archived' : 'fp-other-only',
        });
      }
      return Response.json({});
    });
    mountGuardedShell(`/tasks/${activeTask.id}?panel=files`);
    const { stage } = await openDirtyBrowserFile('draft-while-archive-shifts');
    await waitFor(() => expect(StubEventSource.instances.length).toBeGreaterThan(0));
    const stream = StubEventSource.instances.at(-1);
    if (!stream) throw new Error('Expected live stream');
    act(() => stream.emitEvent('stream_synced', { boot_id: 'boot', task_synced: true }));

    // Act: with the active task confirmed active and settled, empty an archive containing only another task.
    const chatsPane = screen.getByRole('complementary', { name: 'Chats' });
    fireEvent.click(await within(chatsPane).findByRole('button', { name: /Archive/ }));
    const emptyButton = await within(chatsPane).findByRole('button', { name: /Empty archive/ });
    await waitFor(() => expect(emptyButton).toBeEnabled());
    fireEvent.click(emptyButton);
    const settledConfirm = await findDialogByConfirmAction('Empty archive');
    expect(queryUnsavedDialog()).toBeUndefined();
    fireEvent.click(within(settledConfirm).getByRole('button', { name: 'Empty archive' }));
    await waitFor(() => expect(deleteCalls).toEqual(['DELETE /api/v1/web/archive']));
    expect(within(stage).getByRole('textbox')).toHaveTextContent('draft-while-archive-shifts');

    // Act: archive the active task via fleet_changed + task_changed while holding its detail refresh.
    activeNowArchived = true;
    act(() => {
      stream.emitEvent('fleet_changed', {});
      stream.emitEvent('task_changed', {});
    });
    await waitFor(() => expect(taskDetailFetches).toBeGreaterThanOrEqual(2));
    await waitFor(() => expect(within(chatsPane).getByText(activeTask.title)).toBeVisible());
    const staleEmptyButton = await within(chatsPane).findByRole('button', {
      name: /Empty archive/,
    });
    await waitFor(() => expect(staleEmptyButton).toBeEnabled());
    fireEvent.click(staleEmptyButton);

    // Assert the dirty guard intercepts before Empty archive can open or DELETE, and Cancel keeps the draft intact.
    const guardDialog = await findUnsavedDialog();
    fireEvent.click(within(guardDialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(queryUnsavedDialog()).toBeUndefined());
    expect(queryDialogByConfirmAction('Empty archive')).toBeUndefined();
    expect(deleteCalls).toEqual(['DELETE /api/v1/web/archive']);
    expect(within(stage).getByRole('textbox')).toHaveTextContent('draft-while-archive-shifts');

    // Clean up held refresh promise after assertions complete.
    await act(async () => {
      resolveHeldTaskRefresh(
        Response.json({
          ...detail,
          metadata_digest: 'boot:2',
          task: { ...activeTask, archived: true, origin: 'registered', physical_cwd: base },
        }),
      );
    });
  });

  // Import must not interrupt edits begun while registration was pending.
  it('keeps a dirty checkout file on its path after inline import', async () => {
    // Arrange
    const path = '/home/dev/work/outside';
    const tree = {
      project_key: workProject.key,
      path,
      branch: 'outside',
      active_chat_count: 0,
      running_count: 0,
    };
    const created = {
      ...tree,
      id: 'external',
      ownership: 'external',
      missing_on_disk: false,
      chat_count: 0,
    };
    let imported = false;
    let finish!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), location.origin);
      const shared =
        defaultProjectGroupsShellResponse(url) ??
        defaultMainFileResponse(url, init, { kind: 'project', id: workProject.key }, path);
      if (shared) return shared;
      if (url.pathname.endsWith('/tasks'))
        return Response.json({ ...page, projects: [workProject], tasks: [], groups: [] });
      if (url.pathname.endsWith('/summary'))
        return Response.json({ project: workProject, registered: true });
      if (url.pathname.endsWith('/git-refs'))
        return Response.json({ local_branches: [], remote_branches: [] });
      if (url.pathname.endsWith('/worktrees/import')) return pending;
      if (url.pathname.endsWith('/worktrees'))
        return Response.json({
          main_checkout: { path: workProject.path },
          worktrees: imported ? [created] : [],
          unregistered_worktrees: imported ? [] : [{ ...tree, detached: false, importable: true }],
        });
      return Response.json({});
    });
    const { router } = mountGuardedShell(
      `/projects/${workProject.key}?worktree_path=${path}&panel=files`,
    );
    const button = await screen.findByRole('button', { name: 'Import outside' });
    // Act
    fireEvent.click(button);
    const { textbox } = await openDirtyBrowserFile('keep-this-edit');
    imported = true;
    await act(async () => finish(Response.json(created)));
    // Assert
    await waitFor(() => expect(button).not.toBeInTheDocument());
    expect(new URLSearchParams(router.state.location.search).get('worktree_path')).toBe(path);
    expect(queryUnsavedDialog()).toBeUndefined();
    expect(textbox).toHaveTextContent('keep-this-edit');
  });

  // Both route forms must guard opt-in removal of the inspected linked checkout.
  const routes = ['checkout=wt-1', 'worktree_path=/home/dev/work/wt-1'];
  it.each(routes)('guards removal of the inspected worktree for %s', async (selector) => {
    // Arrange a registered Git project with two managed linked worktrees and one chat in each.
    const wt1Path = '/home/dev/work/wt-1';
    const wt2Path = '/home/dev/work/wt-2';
    const wt1Task = makeGroupedTask('t-wt-1', 'Worktree one chat', workProject, {
      cwd: wt1Path,
      physical_cwd: wt1Path,
      worktree: {
        id: 'wt-1',
        path: wt1Path,
        branch: 'feat/wt-1',
        is_linked: true,
        ownership: 'managed',
        chat_count: 1,
        removed: false,
      },
    });
    const wt2Task = makeGroupedTask('t-wt-2', 'Worktree two chat', workProject, {
      cwd: wt2Path,
      physical_cwd: wt2Path,
      worktree: {
        id: 'wt-2',
        path: wt2Path,
        branch: 'feat/wt-2',
        is_linked: true,
        ownership: 'managed',
        chat_count: 1,
        removed: false,
      },
    });
    const deleteCalls: string[] = [];
    const deletedTasks = new Set<string>();
    const removedWorktrees = new Set<string>();
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      const fileResponse = defaultMainFileResponse(
        url,
        init,
        { kind: 'project', id: workProject.key },
        wt1Path,
      );
      if (fileResponse) return fileResponse;
      if (url.pathname.endsWith(`/projects/${workProject.key}/summary`)) {
        return Response.json({
          project: workProject,
          registered: true,
          active_count: 2 - deletedTasks.size,
          archived_count: 0,
          running_chats: 0,
          active_subagents: 0,
          external_active_sessions: 0,
          managed_worktrees_count: 2 - removedWorktrees.size,
        });
      }
      if (url.pathname.endsWith('/git-refs'))
        return Response.json({ local_branches: [], remote_branches: [] });
      if (url.pathname.endsWith(`/projects/${workProject.key}/worktrees`)) {
        const trees = [
          {
            id: 'wt-1',
            project_key: workProject.key,
            path: wt1Path,
            branch: 'feat/wt-1',
            ownership: 'managed',
            lifecycle: 'ready',
            chat_count: deletedTasks.has(wt1Task.id) ? 0 : 1,
            running_count: 0,
            status: { dirty: false, tracked_changed: 0, untracked: 0, ignored: false },
          },
          {
            id: 'wt-2',
            project_key: workProject.key,
            path: wt2Path,
            branch: 'feat/wt-2',
            ownership: 'managed',
            lifecycle: 'ready',
            chat_count: deletedTasks.has(wt2Task.id) ? 0 : 1,
            running_count: 0,
            status: { dirty: false, tracked_changed: 0, untracked: 0, ignored: false },
          },
        ].filter((tree) => !removedWorktrees.has(tree.id));
        return Response.json({
          main_checkout: {
            project_key: workProject.key,
            path: workProject.path,
            branch: 'main',
            chat_count: 0,
            running_count: 0,
          },
          worktrees: trees,
        });
      }
      if (
        url.pathname.includes(`/projects/${workProject.key}/worktrees/`) &&
        init?.method === 'DELETE'
      ) {
        const removedId = url.pathname.split('/').at(-1) ?? '';
        removedWorktrees.add(removedId);
        deleteCalls.push(`DELETE ${url.pathname}`);
        return Response.json({ removed: true });
      }
      if (url.pathname.endsWith(`/tasks/${wt1Task.id}`) && init?.method === 'DELETE') {
        deletedTasks.add(wt1Task.id);
        deleteCalls.push(`DELETE ${url.pathname}`);
        return Response.json({ deleted_ids: [wt1Task.id] });
      }
      if (url.pathname.endsWith(`/tasks/${wt2Task.id}`) && init?.method === 'DELETE') {
        deletedTasks.add(wt2Task.id);
        deleteCalls.push(`DELETE ${url.pathname}`);
        return Response.json({ deleted_ids: [wt2Task.id] });
      }
      if (url.pathname.endsWith('/tasks')) {
        const rows = [wt1Task, wt2Task]
          .filter((task) => !deletedTasks.has(task.id))
          .map((task) => ({ group_key: workProject.key, task }));
        return Response.json({
          ...page,
          projects: [workProject],
          tasks: rows,
          groups: rows.length ? [{ key: workProject.key, count: rows.length }] : [],
          total: rows.length,
          matching: rows.length,
        });
      }
      return Response.json({});
    });

    const { client } = mountGuardedShell(`/projects/${workProject.key}?${selector}&panel=files`);
    const { stage } = await openDirtyBrowserFile('linked-worktree-unsaved-edit');
    const chatsPane = screen.getByRole('complementary', { name: 'Chats' });

    // Act: open permanent delete for wt-1's chat, opt into removing wt-1 from disk, confirm, then Cancel guard.
    fireEvent.click(
      await within(chatsPane).findByRole('button', { name: `Actions for ${wt1Task.title}` }),
    );
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete permanently' }));
    const wt1Modal = await findDialogByConfirmAction('Delete permanently');
    const removeCheckbox = within(wt1Modal).getByRole('checkbox', {
      name: 'Also remove worktree from disk',
    });
    fireEvent.click(removeCheckbox);
    const deleteWithWorktreeBtn = await within(wt1Modal).findByRole('button', {
      name: 'Delete chat & worktree',
    });
    await waitFor(() => expect(deleteWithWorktreeBtn).toBeEnabled());
    expect(client.getQueryData(['worktreeDeletePreview', workProject.key, 'wt-1'])).toBeDefined();
    fireEvent.click(deleteWithWorktreeBtn);

    // Assert Unsaved changes guard intercepts before either DELETE and Cancel keeps draft and worktree intact.
    const guardDialog = await findUnsavedDialog();
    fireEvent.click(within(guardDialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(queryUnsavedDialog()).toBeUndefined());
    expect(deleteCalls).toEqual([]);
    expect(within(stage).getByRole('textbox')).toHaveTextContent('linked-worktree-unsaved-edit');

    // Act: uncheck worktree removal and delete wt-1's chat history only.
    fireEvent.click(removeCheckbox);
    const chatOnlyConfirm = await within(wt1Modal).findByRole('button', {
      name: 'Delete permanently',
    });
    fireEvent.click(chatOnlyConfirm);

    // Assert chat-only DELETE executes without any dirty prompt and leaves the linked checkout draft intact.
    await waitFor(() => expect(deleteCalls).toEqual([`DELETE /api/v1/web/tasks/${wt1Task.id}`]));
    expect(queryUnsavedDialog()).toBeUndefined();
    expect(within(stage).getByRole('textbox')).toHaveTextContent('linked-worktree-unsaved-edit');

    // Act: delete wt-2's chat with opt-in removal of the DIFFERENT worktree wt-2.
    fireEvent.click(
      await within(chatsPane).findByRole('button', { name: `Actions for ${wt2Task.title}` }),
    );
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete permanently' }));
    const wt2Modal = await findDialogByConfirmAction('Delete permanently');
    fireEvent.click(
      within(wt2Modal).getByRole('checkbox', { name: 'Also remove worktree from disk' }),
    );
    const deleteWt2Btn = await within(wt2Modal).findByRole('button', {
      name: 'Delete chat & worktree',
    });
    await waitFor(() => expect(deleteWt2Btn).toBeEnabled());
    fireEvent.click(deleteWt2Btn);

    // Assert deleting another worktree runs both DELETEs unguarded and preserves wt-1's dirty draft.
    await waitFor(() =>
      expect(deleteCalls).toEqual([
        `DELETE /api/v1/web/tasks/${wt1Task.id}`,
        `DELETE /api/v1/web/tasks/${wt2Task.id}`,
        `DELETE /api/v1/web/projects/${workProject.key}/worktrees/wt-2`,
      ]),
    );
    expect(queryUnsavedDialog()).toBeUndefined();
    expect(within(stage).getByRole('textbox')).toHaveTextContent('linked-worktree-unsaved-edit');
  });

  // Retrying failed removal of the inspected linked worktree also guards dirty edits before issuing DELETE.
  it('guards retrying failed linked worktree removal when the inspected checkout has unsaved edits', async () => {
    // Arrange a clean file on wt-1 whose initial worktree removal fails with worktree_dirty, opening retry confirmation.
    const wt1Path = '/home/dev/work/wt-1';
    const wt1Task = makeGroupedTask('t-wt-retry', 'Retry worktree chat', workProject, {
      cwd: wt1Path,
      physical_cwd: wt1Path,
      worktree: {
        id: 'wt-1',
        path: wt1Path,
        branch: 'feat/wt-1',
        is_linked: true,
        ownership: 'managed',
        chat_count: 1,
        removed: false,
      },
    });
    let worktreeDeleteAttempts = 0;
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      const fileResponse = defaultMainFileResponse(
        url,
        init,
        { kind: 'project', id: workProject.key },
        wt1Path,
      );
      if (fileResponse) return fileResponse;
      if (url.pathname.endsWith(`/projects/${workProject.key}/summary`)) {
        return Response.json({
          project: workProject,
          registered: true,
          active_count: 1,
          archived_count: 0,
          running_chats: 0,
          active_subagents: 0,
          external_active_sessions: 0,
          managed_worktrees_count: 1,
        });
      }
      if (url.pathname.endsWith('/git-refs'))
        return Response.json({ local_branches: [], remote_branches: [] });
      if (url.pathname.endsWith(`/projects/${workProject.key}/worktrees`)) {
        return Response.json({
          main_checkout: {
            project_key: workProject.key,
            path: workProject.path,
            branch: 'main',
            chat_count: 0,
            running_count: 0,
          },
          worktrees: [
            {
              id: 'wt-1',
              project_key: workProject.key,
              path: wt1Path,
              branch: 'feat/wt-1',
              ownership: 'managed',
              lifecycle: 'ready',
              chat_count: 1,
              running_count: 0,
              status: { dirty: false, tracked_changed: 0, untracked: 0, ignored: false },
            },
          ],
        });
      }
      if (url.pathname.endsWith(`/tasks/${wt1Task.id}`) && init?.method === 'DELETE') {
        return Response.json({ deleted_ids: [wt1Task.id] });
      }
      if (
        url.pathname.endsWith(`/projects/${workProject.key}/worktrees/wt-1`) &&
        init?.method === 'DELETE'
      ) {
        worktreeDeleteAttempts += 1;
        return Response.json(
          {
            code: 'worktree_dirty',
            error: 'Worktree has uncommitted changes',
            workspace: { dirty: true, tracked_changed: 1, untracked: 0, ignored: false },
          },
          { status: 409 },
        );
      }
      if (url.pathname.endsWith('/tasks')) {
        return Response.json({
          ...page,
          projects: [workProject],
          tasks: [{ group_key: workProject.key, task: wt1Task }],
          groups: [{ key: workProject.key, count: 1 }],
        });
      }
      return Response.json({});
    });

    mountGuardedShell(`/projects/${workProject.key}?checkout=wt-1&panel=files`);
    await openFile('main.go');
    const stage = await screen.findByRole('region', { name: 'Inspection' });
    await within(stage).findByRole('textbox');

    // Act: run combined chat + worktree delete while clean so the worktree failure opens recovery confirmation.
    const chatsPane = screen.getByRole('complementary', { name: 'Chats' });
    fireEvent.click(
      await within(chatsPane).findByRole('button', { name: `Actions for ${wt1Task.title}` }),
    );
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete permanently' }));
    const deleteModal = await findDialogByConfirmAction('Delete permanently');
    fireEvent.click(
      within(deleteModal).getByRole('checkbox', { name: 'Also remove worktree from disk' }),
    );
    const deleteBtn = await within(deleteModal).findByRole('button', {
      name: 'Delete chat & worktree',
    });
    await waitFor(() => expect(deleteBtn).toBeEnabled());
    fireEvent.click(deleteBtn);

    const retryModal = await findDialogByConfirmAction('Remove worktree');
    expect(worktreeDeleteAttempts).toBe(1);

    // Act: introduce unsaved edits in wt-1, accept discard-uncommitted in the recovery modal, and click Remove worktree.
    editInspectionText(stage, 'dirty-before-worktree-retry');
    await within(stage).findByRole('button', { name: 'Save' });
    fireEvent.click(within(retryModal).getByRole('checkbox'));
    const removeWorktreeBtn = within(retryModal).getByRole('button', { name: 'Remove worktree' });
    await waitFor(() => expect(removeWorktreeBtn).toBeEnabled());
    fireEvent.click(removeWorktreeBtn);

    // Assert the dirty guard intercepts the retry and Cancel prevents a second worktree DELETE.
    const guardDialog = await findUnsavedDialog();
    fireEvent.click(within(guardDialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(queryUnsavedDialog()).toBeUndefined());
    expect(worktreeDeleteAttempts).toBe(1);
    expect(within(stage).getByRole('textbox')).toHaveTextContent('dirty-before-worktree-retry');
  });
});
