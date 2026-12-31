import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { BoardResponse } from '../api/types';
import { board, cell, lane, qa, stages } from '../test/board';
import { registerMonitorShellHooks } from '../test/monitorShell';
import {
  defaultProjectGroupsShellResponse,
  makeGroupedTask,
  makeProjectGroupsCatalog,
  workProject,
} from '../test/projectGroups';
import { browse, detail, page, StubEventSource } from '../test/shell';

describe('Project groups Workspace board and Global History search overlays', () => {
  registerMonitorShellHooks();

  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
  });

  // Workspace board filters by active groups, uses All in <scope>, forwards group on continuation, and clears out-of-scope focus.
  it('scopes Workspace board lanes, picker, continuation, empty recovery, and clears out-of-scope focus', async () => {
    // Arrange Work board with focusable work-api (having +1 more continuation) and empty Side quests.
    const workCard = makeGroupedTask('t-b1', 'Board work card', workProject, { work_stage: qa });
    const moreCard = makeGroupedTask('t-b2', 'Second page work card', workProject, {
      work_stage: qa,
    });
    const boardRequests: URLSearchParams[] = [];
    const continuationRequests: URLSearchParams[] = [];
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
      if (url.pathname.endsWith('/board')) {
        boardRequests.push(url.searchParams);
        const groups = url.searchParams.getAll('group');
        if (groups.includes('grp_side')) {
          return Response.json(board([], { projects: [] }) satisfies BoardResponse);
        }
        const waitingCell = cell([workCard], 2);
        const workLane = lane(workCard, {
          unstaged: cell([], 0),
          research: cell([], 0),
          active: cell([], 0),
          waiting: waitingCell,
          on_hold: cell([], 0),
          counts: { unstaged: 0, research: 0, active: 0, waiting: 2, on_hold: 0 },
        });
        return Response.json(
          board([workLane], {
            projects: [workProject],
            counts: workLane.counts,
          }) satisfies BoardResponse,
        );
      }
      if (url.pathname.endsWith('/tasks')) {
        if (url.searchParams.get('project')) {
          continuationRequests.push(url.searchParams);
          return Response.json({
            ...page,
            projects: [workProject],
            tasks: [{ group_key: workProject.key, task: moreCard }],
            groups: [{ key: workProject.key, count: 2 }],
            has_more: false,
          });
        }
        return Response.json({ ...page, projects: [workProject] });
      }
      return Response.json({});
    });

    localStorage.setItem('subfleet:project-groups', JSON.stringify(['grp_work']));
    browse();
    fireEvent.click(screen.getByRole('button', { name: 'Workspace board', pressed: false }));
    const boardRegion = within(await screen.findByRole('region', { name: 'Workspace board' }));

    // Assert Board requests group=grp_work and picker shows "All in Work (1)".
    expect(await boardRegion.findByRole('link', { name: 'Board work card' })).toBeVisible();
    expect(boardRequests.at(-1)?.getAll('group')).toEqual(['grp_work']);
    fireEvent.mouseDown(boardRegion.getByRole('combobox', { name: 'Project scope' }));
    expect(await screen.findByRole('option', { name: 'All in Work (1)' })).toBeInTheDocument();

    // Act by focusing work-api and loading continuation cards in the focused column.
    fireEvent.click(boardRegion.getByRole('button', { name: 'Focus project →' }));
    expect(await boardRegion.findByRole('heading', { name: workProject.name })).toBeVisible();
    fireEvent.click(await boardRegion.findByRole('button', { name: '+1 more' }));
    expect(await boardRegion.findByRole('link', { name: 'Second page work card' })).toBeVisible();
    expect(continuationRequests.at(-1)?.getAll('group')).toEqual(['grp_work']);

    // Act by switching TopBar group to empty Side quests while work-api is focused.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: Work' }));
    const pop = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(pop).getByRole('button', { name: 'Only Side quests' }));

    // Assert out-of-scope focus clears cleanly and scoped empty recovery renders.
    expect(await boardRegion.findByText('No projects in Side quests')).toBeVisible();
    expect(boardRegion.queryByRole('heading', { name: workProject.name })).toBeNull();
    fireEvent.click(boardRegion.getByRole('button', { name: 'Show all groups' }));
    expect(await boardRegion.findByRole('link', { name: 'Board work card' })).toBeVisible();
  });

  // Board distinguishes idle assigned groups from truly empty groups and omits zero-count column headers when empty.
  it('shows truthful empty-board copy for assigned idle groups and omits column headers when empty', async () => {
    // Arrange Work (with 2 assigned projects in catalog) and Side quests (0 assigned projects), both with 0 active board lanes.
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
      if (url.pathname.endsWith('/board')) {
        return Response.json(board([], { projects: [] }) satisfies BoardResponse);
      }
      if (url.pathname.endsWith('/tasks')) return Response.json({ ...page, projects: [] });
      return Response.json({});
    });

    localStorage.setItem('subfleet:project-groups', JSON.stringify(['grp_work']));
    browse();
    fireEvent.click(screen.getByRole('button', { name: 'Workspace board', pressed: false }));
    const boardRegion = within(await screen.findByRole('region', { name: 'Workspace board' }));

    // Assert Work (project_count > 0) reports no active chats rather than no projects, with Show all groups and no column headers.
    expect(await boardRegion.findByText('No active chats in Work')).toBeVisible();
    expect(boardRegion.queryByText('No projects in Work')).toBeNull();
    expect(boardRegion.getByRole('button', { name: 'Show all groups' })).toBeVisible();
    expect(boardRegion.queryByText('Active')).toBeNull();
    expect(boardRegion.queryByText('Waiting')).toBeNull();

    // Act by switching TopBar scope to truly empty Side quests (project_count === 0).
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: Work' }));
    const pop = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(pop).getByRole('button', { name: 'Only Side quests' }));

    // Assert Side quests reports no projects, keeps Show all groups, and still omits column headers.
    expect(await boardRegion.findByText('No projects in Side quests')).toBeVisible();
    expect(boardRegion.getByRole('button', { name: 'Show all groups' })).toBeVisible();
    expect(boardRegion.queryByText('Active')).toBeNull();
    expect(boardRegion.queryByText('Waiting')).toBeNull();
  });

  // Stale cached Board focus omissions do not discard valid focus during an in-flight refetch, while settled omissions still clear it.
  it('preserves Board project focus while a stale cached exclusion refetches and clears only on settled omission', async () => {
    // Arrange Work containing work-api, and Infra initially excluding work-api before a deferred refetch admits it.
    const workCard = makeGroupedTask('t-focus', 'Focus card', workProject, { work_stage: qa });
    const workLane = lane(workCard, {
      unstaged: cell([], 0),
      research: cell([], 0),
      active: cell([], 0),
      waiting: cell([workCard], 1),
      on_hold: cell([], 0),
      counts: { unstaged: 0, research: 0, active: 0, waiting: 1, on_hold: 0 },
    });
    let deferInfraFocus = false;
    let resolveInfraFocus!: (response: Response) => void;
    let infraFocusRefetchStarted = false;

    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
      if (url.pathname.endsWith('/board')) {
        const groups = url.searchParams.getAll('group');
        const focused = url.searchParams.get('project');
        if (groups.includes('grp_infra')) {
          if (focused === workProject.key && deferInfraFocus) {
            infraFocusRefetchStarted = true;
            return new Promise<Response>((resolve) => {
              resolveInfraFocus = resolve;
            });
          }
          return Response.json(board([], { projects: [] }) satisfies BoardResponse);
        }
        return Response.json(
          board([workLane], {
            projects: [workProject],
            counts: workLane.counts,
          }) satisfies BoardResponse,
        );
      }
      if (url.pathname.endsWith('/tasks')) {
        return Response.json({ ...page, projects: [workProject] });
      }
      return Response.json({});
    });

    localStorage.setItem('subfleet:project-groups', JSON.stringify(['grp_work']));
    browse();
    fireEvent.click(screen.getByRole('button', { name: 'Workspace board', pressed: false }));
    const boardRegion = within(await screen.findByRole('region', { name: 'Workspace board' }));

    // Act by focusing work-api in Work, then switching to Infra so settled omission clears focus and seeds the cache entry.
    await boardRegion.findByRole('link', { name: 'Focus card' });
    fireEvent.click(boardRegion.getByRole('button', { name: 'Focus project →' }));
    expect(await boardRegion.findByRole('heading', { name: workProject.name })).toBeVisible();

    fireEvent.click(screen.getByRole('button', { name: 'Project groups: Work' }));
    fireEvent.click(
      within(await screen.findByRole('dialog', { name: 'Project groups' })).getByRole('button', {
        name: 'Only Infra',
      }),
    );
    await waitFor(() =>
      expect(boardRegion.queryByRole('heading', { name: workProject.name })).toBeNull(),
    );

    // Act by returning to Work, refocusing work-api, invalidating board via workspace_changed, then switching to Infra with deferred refetch.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: Infra' }));
    fireEvent.click(
      within(await screen.findByRole('dialog', { name: 'Project groups' })).getByRole('button', {
        name: 'Only Work',
      }),
    );
    await boardRegion.findByRole('link', { name: 'Focus card' });
    fireEvent.click(boardRegion.getByRole('button', { name: 'Focus project →' }));
    expect(await boardRegion.findByRole('heading', { name: workProject.name })).toBeVisible();

    deferInfraFocus = true;
    const stream = StubEventSource.instances.at(-1);
    act(() => stream?.emitOpen());
    act(() => stream?.emitEvent('workspace_changed', {}));
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: Work' }));
    fireEvent.click(
      within(await screen.findByRole('dialog', { name: 'Project groups' })).getByRole('button', {
        name: 'Only Infra',
      }),
    );

    // Assert focus stays mounted while the stale cached exclusion is still refetching.
    await waitFor(() => expect(infraFocusRefetchStarted).toBe(true));
    expect(boardRegion.getByRole('heading', { name: workProject.name })).toBeVisible();

    // Act by resolving the refetch returning work-api as a valid member with zero lanes.
    await act(async () => {
      resolveInfraFocus(
        Response.json(board([], { projects: [workProject] }) satisfies BoardResponse),
      );
    });

    // Assert focus remains intact after the settled authoritative response includes work-api.
    await waitFor(() =>
      expect(boardRegion.getByRole('heading', { name: workProject.name })).toBeVisible(),
    );
  });

  // Global History search defaults to Groups on global open, preserves TopBar on All projects override, and defaults to Project from project menu.
  it('scopes Global History search to active groups on global open while keeping All override local and Project menu default intact', async () => {
    // Arrange memory search enabled and Work active in TopBar.
    let catalog = makeProjectGroupsCatalog();
    const searchCalls: URLSearchParams[] = [];
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/project-groups')) return Response.json(catalog);
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
      if (url.pathname.endsWith('/memory/search')) {
        searchCalls.push(url.searchParams);
        return Response.json({ mode: 'full_text', hits: [], excluded_projects_omitted: false });
      }
      if (url.pathname.endsWith('/projects')) {
        return Response.json([
          {
            key: workProject.key,
            name: workProject.name,
            root_path: workProject.path,
            is_git: true,
            memory_excluded: false,
          },
        ]);
      }
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/tasks')) {
        return Response.json({
          ...page,
          projects: [workProject],
          tasks: [
            {
              group_key: workProject.key,
              task: makeGroupedTask('t-work', 'Work chat', workProject),
            },
          ],
          groups: [{ key: workProject.key, count: 1 }],
        });
      }
      if (url.pathname.endsWith('/tasks/t-work')) {
        return Response.json({
          ...detail,
          task: makeGroupedTask('t-work', 'Work chat', workProject),
        });
      }
      return Response.json({});
    });

    localStorage.setItem('subfleet:project-groups', JSON.stringify(['grp_work']));
    browse();
    await screen.findByText('Work chat');
    const searchTrigger = await screen.findByRole('button', { name: 'Search' });

    // Act by opening History search globally from TopBar and running a query.
    fireEvent.click(searchTrigger);
    const searchDialog = await screen.findByRole('dialog');
    expect(within(searchDialog).getByRole('button', { name: 'Groups: Work' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    const queryBox = within(searchDialog).getByRole('textbox', { name: 'Search query' });
    fireEvent.change(queryBox, { target: { value: 'token' } });
    fireEvent.keyDown(queryBox, { key: 'Enter' });

    // Assert request sends scope=groups&group=grp_work and empty state offers Search all projects.
    await waitFor(() =>
      expect(
        searchCalls.some(
          (params) =>
            params.get('scope') === 'groups' && params.getAll('group').join(',') === 'grp_work',
        ),
      ).toBe(true),
    );
    fireEvent.click(
      await within(searchDialog).findByRole('button', { name: 'Search all projects' }),
    );

    // Assert local scope switches to all without mutating TopBar Work selection.
    await waitFor(() =>
      expect(
        searchCalls.some(
          (params) => params.get('scope') === 'all' && params.getAll('group').length === 0,
        ),
      ).toBe(true),
    );
    expect(screen.getByRole('button', { name: 'Project groups: Work' })).toBeVisible();

    // Act by switching back to Groups, deleting grp_work via SSE workspace_changed, and verifying fallback to All projects.
    fireEvent.click(within(searchDialog).getByRole('button', { name: 'Groups: Work' }));
    catalog = makeProjectGroupsCatalog({
      groups: catalog.groups.filter((group) => group.id !== 'grp_work'),
    });
    const stream = StubEventSource.instances.at(-1);
    act(() => stream?.emitOpen());
    act(() => stream?.emitEvent('workspace_changed', {}));
    await waitFor(() =>
      expect(within(searchDialog).queryByRole('button', { name: /^Groups:/ })).toBeNull(),
    );
    expect(within(searchDialog).getByRole('button', { name: 'All projects' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    fireEvent.click(within(searchDialog).getByRole('button', { name: 'Close search' }));

    // Act by re-selecting Infra and opening Search history from the project ⋮ menu.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: All groups' }));
    const pop = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(pop).getByRole('button', { name: 'Only Infra' }));
    fireEvent.click(await screen.findByRole('button', { name: `Actions for ${workProject.name}` }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Search history' }));

    // Assert Project scope is selected by default when opened from the project menu.
    const projectSearchDialog = await screen.findByRole('dialog');
    expect(within(projectSearchDialog).getByRole('button', { name: 'Project' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
  });
});
