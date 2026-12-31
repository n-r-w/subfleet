import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { TaskCard } from '../api/types';
import { qa, stages, waiting } from '../test/board';
import { registerMonitorShellHooks } from '../test/monitorShell';
import {
  authProject,
  defaultProjectGroupsShellResponse,
  makeGroupedTask,
  makeProjectGroupsCatalog,
  workProject,
} from '../test/projectGroups';
import { browse, page } from '../test/shell';

describe('Sidebar search modes, highlights, stages popover, and empty-group Add project', () => {
  registerMonitorShellHooks();

  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
  });

  // Active search modes (All/Projects/Chats), field-scoped highlights, path subline, compact Projects mode, and floating Stages & folding popover.
  it('supports All/Projects/Chats search modes with field-scoped highlights, compact Projects rows, floating stage popover, and stage chips', async () => {
    // Arrange projects where one matches by name, one matches by path, and one chat matches by title/branch/workflow.
    const pathProject: TaskCard['project'] = {
      key: 'proj-path',
      name: 'billing',
      path: '/home/dev/auth-tools/billing',
      is_git: true,
      registered: true,
      memory_excluded: false,
    };
    const authChat = makeGroupedTask('t-auth', 'Fix auth token refresh', workProject, {
      worktree: {
        id: 'wt-1',
        path: '/trees/auth-fix',
        branch: 'feat/auth-fix',
        is_linked: true,
        removed: false,
        chat_count: 1,
      },
      workflow: {
        run_id: 'run-1',
        workflow_id: 'auth-flow',
        stage_id: 'auth-verify',
        stage_summary: 'Verify auth',
        description: 'Auth',
        cwd: workProject.path ?? '/home/dev/work/work-api',
        physical_cwd: workProject.path ?? '/home/dev/work/work-api',
        status: 'active',
        revision: 1,
      },
    });
    const requests: URLSearchParams[] = [];
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
      if (url.pathname.endsWith('/tasks')) {
        requests.push(url.searchParams);
        const mode = url.searchParams.get('search_mode') ?? 'all';
        const q = url.searchParams.get('q') ?? '';
        if (mode === 'projects' && q) {
          return Response.json({
            ...page,
            home_path: '/home/dev',
            projects: [authProject, pathProject],
            tasks: [
              {
                group_key: authProject.key,
                task: makeGroupedTask('t-inner', 'Inner chat', authProject),
              },
            ],
            groups: [
              { key: authProject.key, count: 1 },
              { key: pathProject.key, count: 0 },
            ],
            total: 2,
            matching: 1,
          });
        }
        return Response.json({
          ...page,
          home_path: '/home/dev',
          projects: [workProject],
          tasks: [{ group_key: workProject.key, task: authChat }],
          groups: [{ key: workProject.key, count: 1 }],
          total: 2,
          matching: 1,
        });
      }
      return Response.json({});
    });

    browse();
    await screen.findByText('Fix auth token refresh');

    // Act by searching "auth" in default All mode.
    const modeSelect = screen.getByRole('combobox', { name: 'Search mode' });
    expect(modeSelect).toHaveValue('all');
    const searchInput = screen.getByRole('textbox', { name: 'Projects & chats' });
    fireEvent.change(searchInput, { target: { value: 'auth' } });

    // Assert chat title, linked branch, and active workflow badge each carry their own highlighted <mark>.
    await waitFor(() =>
      expect(
        requests.some((params) => params.get('q') === 'auth' && !params.has('search_mode')),
      ).toBe(true),
    );
    await waitFor(() => {
      const titleEl = screen.getByTitle('Fix auth token refresh');
      const branchEl = screen.getByTitle('feat/auth-fix · /trees/auth-fix');
      const workflowEl = screen.getByTitle('auth-flow · auth-verify · active');
      expect(titleEl.querySelector('mark')?.textContent).toBe('auth');
      expect(branchEl.querySelector('mark')?.textContent).toBe('auth');
      expect(Array.from(workflowEl.querySelectorAll('mark')).map((el) => el.textContent)).toEqual([
        'auth',
        'auth',
      ]);
    });

    // Act by switching to Projects mode.
    fireEvent.change(modeSelect, { target: { value: 'projects' } });
    expect(modeSelect).toHaveValue('projects');
    expect(screen.getByRole('textbox', { name: 'Search projects' })).toBeVisible();
    await waitFor(() =>
      expect(requests.some((params) => params.get('search_mode') === 'projects')).toBe(true),
    );

    // Assert matched projects start compact/collapsed, name match highlights project name, and path-only match renders muted path subline.
    await screen.findByRole('button', { name: 'Expand auth-service' });
    expect(screen.queryByText('Inner chat')).toBeNull();
    const authProjectButton = screen.getByRole('button', { name: 'auth-service' });
    expect(authProjectButton.querySelector('mark')?.textContent).toBe('auth');
    const pathSub = screen
      .getAllByTitle('/home/dev/auth-tools/billing')
      .find((el) => el.textContent === '~/auth-tools/billing');
    expect(pathSub?.querySelector('mark')?.textContent).toBe('auth');

    // Act by expanding auth-service temporarily during Projects search without mutating persisted collapsed preference.
    fireEvent.click(screen.getByRole('button', { name: 'Expand auth-service' }));
    expect(screen.getByText('Inner chat')).toBeVisible();
    expect(localStorage.getItem('subfleet:collapsed-projects')).toBeNull();

    // Act by opening floating Stages & folding popover while searching.
    const filterButton = screen.getByRole('button', { name: 'Filters' });
    fireEvent.click(filterButton);
    const popover = await screen.findByRole('dialog', { name: 'Stages and folding' });
    expect(
      within(popover).getByText('Paused while searching or filtering by stage'),
    ).toBeInTheDocument();

    // Act by selecting two stages and dismissing with Escape.
    fireEvent.click(await within(popover).findByRole('checkbox', { name: qa.name }));
    fireEvent.click(within(popover).getByRole('checkbox', { name: waiting.name }));
    fireEvent.keyDown(within(popover).getByRole('searchbox', { name: 'Filter stages' }), {
      key: 'Escape',
    });

    // Assert popover closed with focus restored to trigger, badge shows 2, and removable stage chips appear.
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Stages and folding' })).toBeNull(),
    );
    expect(screen.getByRole('button', { name: 'Filters (2 active)' })).toHaveFocus();
    const chipStrip = screen.getByRole('group', { name: 'Active stage filters' });
    expect(within(chipStrip).getByText(qa.name)).toBeVisible();
    expect(within(chipStrip).getByText(waiting.name)).toBeVisible();

    // Act by dismissing one chip via ×.
    fireEvent.click(
      within(chipStrip).getByRole('button', { name: `Remove ${qa.name} stage filter` }),
    );
    expect(screen.getByRole('button', { name: 'Filters (1 active)' })).toBeVisible();
    expect(within(chipStrip).queryByText(qa.name)).toBeNull();
  });

  // Completing empty-group Add project while in Chats mode resets search mode so the new zero-chat project appears.
  it('resets Chats search mode on empty-group Add project so the new zero-chat project surfaces', async () => {
    // Arrange Side quests as initially empty, then populated with a newly registered zero-chat project.
    const addedProject: TaskCard['project'] = {
      key: 'proj-side-new',
      name: 'side-starter',
      path: '/home/dev/side-starter',
      is_git: true,
      registered: true,
      memory_excluded: false,
    };
    let registered = false;
    const taskRequests: URLSearchParams[] = [];
    globalThis.fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/project-groups')) {
        return Response.json(
          makeProjectGroupsCatalog({
            groups: makeProjectGroupsCatalog().groups.map((group) =>
              group.id === 'grp_side' && registered
                ? { ...group, project_count: 1, project_names: [addedProject.name] }
                : group,
            ),
          }),
        );
      }
      if (url.pathname.endsWith('/directories')) {
        return Response.json({
          path: '/home/dev',
          home_path: '/home/dev',
          entries: [{ name: 'side-starter', path: '/home/dev/side-starter', is_git: true }],
        });
      }
      if (url.pathname.endsWith('/projects') && init?.method === 'POST') {
        registered = true;
        return Response.json(
          { key: addedProject.key, name: addedProject.name, root_path: addedProject.path },
          { status: 201 },
        );
      }
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/tasks')) {
        taskRequests.push(url.searchParams);
        const groups = url.searchParams.getAll('group');
        const mode = url.searchParams.get('search_mode') ?? 'all';
        if (groups.includes('grp_side')) {
          if (registered && mode !== 'chats') {
            return Response.json({
              ...page,
              projects: [addedProject],
              tasks: [],
              groups: [{ key: addedProject.key, count: 0 }],
              total: 0,
              matching: 0,
            });
          }
          return Response.json({
            ...page,
            projects: registered ? [addedProject] : [],
            tasks: [],
            groups: [],
            total: 0,
            matching: 0,
          });
        }
        return Response.json({
          ...page,
          projects: [workProject],
          tasks: [
            {
              group_key: workProject.key,
              task: makeGroupedTask('t-work', 'Work item', workProject),
            },
          ],
          groups: [{ key: workProject.key, count: 1 }],
        });
      }
      return Response.json({});
    });

    browse();
    await screen.findByText('Work item');

    // Act by switching sidebar search mode to Chats, then scoping TopBar to empty Side quests.
    const modeSelect = screen.getByRole('combobox', { name: 'Search mode' });
    fireEvent.change(modeSelect, { target: { value: 'chats' } });
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: All groups' }));
    const pop = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(pop).getByRole('button', { name: 'Only Side quests' }));

    // Act by using empty-group Add project recovery to register side-starter.
    expect(await screen.findByText('No projects in Side quests')).toBeVisible();
    const emptyState = screen.getByText('No projects in Side quests').parentElement as HTMLElement;
    fireEvent.click(within(emptyState).getByRole('button', { name: 'Add project' }));
    const folderBtn = await screen.findByRole('button', { name: /^side-starter/ });
    const addDialog = folderBtn.closest('[role="dialog"]') as HTMLElement;
    fireEvent.click(folderBtn);
    taskRequests.length = 0;
    fireEvent.click(within(addDialog).getByRole('button', { name: 'Add project' }));

    // Assert search mode resets to All (dropping search_mode=chats), TopBar keeps Side quests, and the new project renders.
    expect(await screen.findByRole('button', { name: addedProject.name })).toBeVisible();
    expect(modeSelect).toHaveValue('all');
    expect(
      taskRequests.some(
        (params) => params.getAll('group').includes('grp_side') && !params.has('search_mode'),
      ),
    ).toBe(true);
    expect(screen.getByRole('button', { name: 'Project groups: Side quests' })).toBeVisible();
  });

  // Main-checkout branch matches surface a plain highlighted branch line during metadata search and hide when cleared.
  it('highlights matching main-checkout branches during metadata search without a linked-worktree fork icon', async () => {
    // Arrange a chat on a non-linked main checkout whose branch matches the query while its title does not.
    const mainCheckoutChat = makeGroupedTask('t-main-branch', 'Routine maintenance', workProject, {
      worktree: {
        id: 'wt-main',
        path: '/home/dev/work/work-api',
        branch: 'feat/main-checkout-branch',
        is_linked: false,
        removed: false,
        chat_count: 1,
      },
    });
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/tasks')) {
        return Response.json({
          ...page,
          projects: [workProject],
          tasks: [{ group_key: workProject.key, task: mainCheckoutChat }],
          groups: [{ key: workProject.key, count: 1 }],
        });
      }
      return Response.json({});
    });

    browse();
    await screen.findByText('Routine maintenance');
    expect(screen.queryByText('feat/main-checkout-branch')).toBeNull();

    // Act by switching to Chats search mode and searching by branch substring.
    fireEvent.change(screen.getByRole('combobox', { name: 'Search mode' }), {
      target: { value: 'chats' },
    });
    const searchInput = screen.getByRole('textbox', { name: 'Search chats' });
    fireEvent.change(searchInput, { target: { value: 'checkout-branch' } });

    // Assert the plain branch line renders with a highlighted <mark> and without the linked-worktree icon.
    const branchRow = await waitFor(() => {
      const el = document.querySelector('.sf-card-branch');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(branchRow.textContent).toBe('feat/main-checkout-branch');
    expect(branchRow.querySelector('mark')?.textContent).toBe('checkout-branch');
    expect(branchRow.querySelector('[data-entity="worktree"]')).toBeNull();

    // Act by clearing search.
    fireEvent.change(searchInput, { target: { value: '' } });

    // Assert the main-checkout branch line disappears once search is cleared.
    await waitFor(() => expect(document.querySelector('.sf-card-branch')).toBeNull());
  });
});
