import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { BoardResponse, ProjectGroupsResponse, TaskCard } from '../api/types';
import { board, cell, lane, qa, stages, waiting } from '../test/board';
import { registerMonitorShellHooks } from '../test/monitorShell';
import { browse, detail, page, StubEventSource, task } from '../test/shell';
import { connect, managed, typeText } from '../test/workbench';

/** Shared project fixtures spanning multiple project groups and an ungrouped observed directory. */
const workProject: TaskCard['project'] = {
  key: 'proj-work',
  name: 'work-api',
  path: '/home/dev/work/work-api',
  is_git: true,
  registered: true,
  memory_excluded: false,
};
const authProject: TaskCard['project'] = {
  key: 'proj-auth',
  name: 'auth-service',
  path: '/home/dev/work/auth-service',
  is_git: true,
  registered: true,
  memory_excluded: false,
};
const personalProject: TaskCard['project'] = {
  key: 'proj-personal',
  name: 'personal-app',
  path: '/home/dev/personal/personal-app',
  is_git: true,
  registered: true,
  memory_excluded: false,
};
const ungroupedProject: TaskCard['project'] = {
  key: 'proj-observed',
  name: 'scratch-dir',
  path: '/tmp/scratch-dir',
  is_git: false,
  registered: false,
  memory_excluded: false,
};

/** Default multi-group catalog fixture used across shell integration scenarios. */
function makeCatalog(overrides: Partial<ProjectGroupsResponse> = {}): ProjectGroupsResponse {
  return {
    groups: [
      { id: 'grp_alpha', name: 'Alpha', project_count: 1, project_names: ['work-api'] },
      { id: 'grp_beta', name: 'Beta', project_count: 1, project_names: ['auth-service'] },
      { id: 'grp_gamma', name: 'Gamma', project_count: 1, project_names: ['personal-app'] },
      { id: 'grp_infra', name: 'Infra', project_count: 1, project_names: ['auth-service'] },
      { id: 'grp_personal', name: 'Personal', project_count: 1, project_names: ['personal-app'] },
      { id: 'grp_side', name: 'Side quests', project_count: 0, project_names: [] },
      {
        id: 'grp_work',
        name: 'Work',
        project_count: 2,
        project_names: ['auth-service', 'work-api'],
      },
    ],
    ungrouped_count: 1,
    total_project_count: 4,
    ...overrides,
  };
}

/** Builds a realistic managed task card for the requested project. */
function makeTask(
  id: string,
  title: string,
  project: TaskCard['project'],
  extra: Partial<TaskCard> = {},
): TaskCard {
  return {
    ...task,
    id,
    title,
    kind: 'managed',
    origin: project.registered ? 'registered' : 'observed',
    status: 'finished',
    cwd: project.path ?? '',
    physical_cwd: project.path ?? '',
    project,
    ...extra,
  };
}

describe('Project groups and streamlined sidebar integration', () => {
  registerMonitorShellHooks();

  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
  });

  // TopBar switcher drives multi-select OR, Only isolation, Ungrouped, reset, and Settings > Project groups navigation.
  it('supports TopBar multi-select OR, Only, Ungrouped, reset, and Manage groups navigation', async () => {
    // Arrange a catalog with Work, Infra, and Ungrouped projects and capture tasks query params.
    const taskRequests: string[][] = [];
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/project-groups')) return Response.json(makeCatalog());
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: false });
      if (url.pathname.endsWith('/quota'))
        return Response.json({
          display_mode: 'remaining',
          refreshing: false,
          disabled_subscriptions: [],
          subscriptions: [],
        });
      if (url.pathname.endsWith('/tasks')) {
        taskRequests.push(url.searchParams.getAll('group'));
        return Response.json({
          ...page,
          projects: [workProject, authProject, ungroupedProject],
          tasks: [
            { group_key: workProject.key, task: makeTask('t-work', 'Ship API', workProject) },
          ],
          groups: [{ key: workProject.key, count: 1 }],
        });
      }
      return Response.json({});
    });
    browse();
    await screen.findByText('Ship API');

    // Act: select Work and Infra via the TopBar project groups popover.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: All groups' }));
    const dialog = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Work' }));
    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Infra' }));

    // Assert repeated group query params and compact trigger summary.
    await waitFor(() => expect(taskRequests.at(-1)).toEqual(['grp_infra', 'grp_work']));
    expect(screen.getByRole('button', { name: 'Project groups: Infra, Work' })).toBeVisible();

    // Act: isolate Infra with Only.
    fireEvent.click(within(dialog).getByRole('button', { name: 'Only Infra' }));
    await waitFor(() => expect(taskRequests.at(-1)).toEqual(['grp_infra']));
    expect(screen.queryByRole('dialog', { name: 'Project groups' })).toBeNull();

    // Act: open again, select Ungrouped with Only, then clear via TopBar reset ×.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: Infra' }));
    const reopened = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(reopened).getByRole('button', { name: 'Only Ungrouped' }));
    await waitFor(() => expect(taskRequests.at(-1)).toEqual(['ungrouped']));

    fireEvent.click(screen.getByRole('button', { name: 'Show all project groups' }));
    await waitFor(() => expect(taskRequests.at(-1)).toEqual([]));
    expect(screen.getByRole('button', { name: 'Project groups: All groups' })).toBeVisible();

    // Act: click Manage groups… inside popover.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: All groups' }));
    const manageDialog = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(manageDialog).getByRole('button', { name: 'Manage groups…' }));

    // Assert Settings opens directly on the Project groups tab.
    const settingsModal = await screen.findByRole('dialog');
    expect(
      await within(settingsModal).findByRole('tab', { name: 'Project groups' }),
    ).toHaveAttribute('aria-selected', 'true');
  });

  // Collapsed Chats badge scopes unseen/failures to active groups while Global Activity stays daemon-wide and open chat/draft remain intact.
  it('scopes collapsed Chats badges to active groups while keeping daemon-wide activity and open composer draft intact', async () => {
    // Arrange personal-app with a running chat + unseen failure, and work-api with 1 unseen update.
    const personalChat = makeTask('t-personal', 'Personal draft chat', personalProject, {
      status: 'working',
    });
    const workChat = makeTask('t-work', 'Work API chat', workProject);
    const activity = {
      running_chats: 1,
      active_subagents: 0,
      items: [
        {
          id: personalChat.id,
          title: personalChat.title,
          kind: 'managed' as const,
          project_key: personalProject.key,
          project_name: personalProject.name,
          running_chat: true,
          active_subagents: 0,
        },
      ],
    };
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/project-groups')) return Response.json(makeCatalog());
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({
          outcomes_cut: 'boot:1',
          outcomes: [
            {
              id: 't-personal-fail',
              project_key: personalProject.key,
              group_ids: ['grp_personal'],
              cursor: 10,
              attention_cursor: 10,
              failure_cursor: 10,
            },
            {
              id: workChat.id,
              project_key: workProject.key,
              group_ids: ['grp_work'],
              cursor: 8,
              attention_cursor: 8,
            },
          ],
        });
      if (url.pathname.endsWith(`/tasks/${personalChat.id}`))
        return Response.json({ ...managed, task: personalChat, cursor: 0 });
      if (url.pathname.endsWith('/stop-scope'))
        return Response.json({ available: false, operations: [] });
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: false });
      if (url.pathname.endsWith('/quota'))
        return Response.json({
          display_mode: 'remaining',
          refreshing: false,
          disabled_subscriptions: [],
          subscriptions: [],
        });
      if (url.pathname.endsWith('/tasks')) {
        const groups = url.searchParams.getAll('group');
        const visibleTasks = groups.includes('grp_work')
          ? [{ group_key: workProject.key, task: workChat }]
          : [
              { group_key: personalProject.key, task: personalChat },
              { group_key: workProject.key, task: workChat },
            ];
        return Response.json({
          ...page,
          activity,
          projects: groups.includes('grp_work') ? [workProject] : [personalProject, workProject],
          tasks: visibleTasks,
          groups: visibleTasks.map(({ group_key }) => ({ key: group_key, count: 1 })),
          total: visibleTasks.length,
          matching: visibleTasks.length,
        });
      }
      return Response.json({});
    });

    browse(`/tasks/${personalChat.id}`);
    await connect({ taskId: personalChat.id });
    const composer = await screen.findByLabelText('Instruction');
    await waitFor(() => expect(composer).toHaveAttribute('contenteditable', 'true'));
    typeText(composer, 'Unsent personal draft');

    // Act: collapse the Chats sidebar so the toggle badge becomes visible.
    fireEvent.click(screen.getByRole('button', { name: 'Chats' }));
    expect(await screen.findByRole('button', { name: /Chats.*1.*failure/i })).toBeVisible();

    // Act: switch TopBar group filter to Work.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: All groups' }));
    const pop = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(pop).getByRole('button', { name: 'Only Work' }));

    // Assert collapsed Chats badge drops personal-app's failure and counts only work-api's 1 update.
    await waitFor(() => {
      const chatsToggle = screen.getByRole('button', { name: /Chats.*1 new/i });
      expect(chatsToggle).toBeVisible();
      expect(chatsToggle.getAttribute('aria-label')).not.toMatch(/failure/i);
    });
    // Assert TopBar Global Activity stays daemon-wide (1 running chat) and open chat + draft remain intact.
    const activityTrigger = screen.getByRole('button', { name: /Active agents · 1 chat/i });
    expect(activityTrigger).toBeVisible();
    expect(composer.textContent).toBe('Unsent personal draft');

    // Act: open Global Activity popover and click the personal running task.
    fireEvent.click(activityTrigger);
    fireEvent.click(await screen.findByRole('button', { name: /Personal draft chat/i }));

    // Assert TopBar global group selection stays on Work (not cleared by activity navigation).
    expect(screen.getByRole('button', { name: 'Project groups: Work' })).toBeVisible();
  });

  // Active search modes (All/Projects/Chats), inline highlights, path subline, compact Projects mode, and floating Stages & folding popover.
  it('supports All/Projects/Chats search modes with highlights, compact Projects rows, floating stage popover, and stage chips', async () => {
    // Arrange projects where one matches by name, one matches by path, and one chat matches by title/branch/workflow.
    const pathProject: TaskCard['project'] = {
      key: 'proj-path',
      name: 'billing',
      path: '/home/dev/auth-tools/billing',
      is_git: true,
      registered: true,
      memory_excluded: false,
    };
    const authChat = makeTask('t-auth', 'Fix auth token refresh', workProject, {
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
      if (url.pathname.endsWith('/project-groups')) return Response.json(makeCatalog());
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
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
              { group_key: authProject.key, task: makeTask('t-inner', 'Inner chat', authProject) },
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

    // Act: search "auth" in default All mode.
    const modeSelect = screen.getByRole('combobox', { name: 'Search mode' });
    expect(modeSelect).toHaveAttribute('data-mode', 'all');
    const searchInput = screen.getByRole('textbox', { name: 'Projects & chats' });
    fireEvent.change(searchInput, { target: { value: 'auth' } });

    // Assert chat title, linked branch, and active workflow badge are all highlighted inline.
    await waitFor(() =>
      expect(
        requests.some((params) => params.get('q') === 'auth' && !params.has('search_mode')),
      ).toBe(true),
    );
    await waitFor(() => {
      const marks = Array.from(document.querySelectorAll('mark.sf-match-mark')).map(
        (el) => el.textContent,
      );
      expect(marks.filter((text) => text?.toLowerCase() === 'auth').length).toBeGreaterThanOrEqual(
        4,
      );
    });

    // Act: switch to Projects mode.
    fireEvent.change(modeSelect, { target: { value: 'projects' } });
    expect(modeSelect).toHaveAttribute('data-mode', 'projects');
    expect(screen.getByRole('textbox', { name: 'Search projects' })).toBeVisible();
    await waitFor(() =>
      expect(requests.some((params) => params.get('search_mode') === 'projects')).toBe(true),
    );

    // Assert matched projects start compact/collapsed, name match highlights project name, and path-only match renders muted path subline.
    await screen.findByRole('button', { name: 'Expand auth-service' });
    expect(screen.queryByText('Inner chat')).toBeNull();
    expect(document.querySelector('.sf-project-path-sub')?.textContent).toBe(
      '~/auth-tools/billing',
    );

    // Act: expand auth-service temporarily during Projects search without mutating persisted collapsed preference.
    fireEvent.click(screen.getByRole('button', { name: 'Expand auth-service' }));
    expect(screen.getByText('Inner chat')).toBeVisible();
    expect(localStorage.getItem('subfleet:collapsed-projects')).toBeNull();

    // Act: open floating Stages & folding popover while searching.
    const filterButton = screen.getByRole('button', { name: 'Filters' });
    fireEvent.click(filterButton);
    const popover = await screen.findByRole('dialog', { name: 'Stages and folding' });
    expect(
      within(popover).getByText('Paused while searching or filtering by stage'),
    ).toBeInTheDocument();
    expect(within(popover).queryByLabelText('Hide external')).toBeNull();
    expect(within(popover).queryByLabelText('Active workflow only')).toBeNull();

    // Act: select two stages and dismiss with Escape.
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

    // Act: dismiss one chip via ×.
    fireEvent.click(
      within(chipStrip).getByRole('button', { name: `Remove ${qa.name} stage filter` }),
    );
    expect(screen.getByRole('button', { name: 'Filters (1 active)' })).toBeVisible();
    expect(within(chipStrip).queryByText(qa.name)).toBeNull();
  });

  // Empty group displays clear recovery actions and pre-fills Add project with active groups.
  it('offers Show all groups and pre-filled Add project recovery for an empty group', async () => {
    // Arrange Side quests as an empty group with 0 projects.
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/project-groups')) return Response.json(makeCatalog());
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/directories'))
        return Response.json({ path: '/home/dev', entries: [] });
      if (url.pathname.endsWith('/tasks')) {
        const groups = url.searchParams.getAll('group');
        if (groups.includes('grp_side')) {
          return Response.json({
            ...page,
            projects: [],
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
            { group_key: workProject.key, task: makeTask('t-work', 'Work item', workProject) },
          ],
          groups: [{ key: workProject.key, count: 1 }],
        });
      }
      return Response.json({});
    });

    browse();
    await screen.findByText('Work item');

    // Act: select empty group Side quests.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: All groups' }));
    const pop = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(pop).getByRole('button', { name: 'Only Side quests' }));

    // Assert empty group copy and both recovery actions appear.
    expect(await screen.findByText('No projects in Side quests')).toBeVisible();
    const emptyState = screen.getByText('No projects in Side quests').parentElement as HTMLElement;
    fireEvent.click(within(emptyState).getByRole('button', { name: 'Add project' }));

    // Assert AddProjectModal opens with Side quests pre-selected.
    const cancelAdd = await screen.findByRole('button', { name: 'Cancel' });
    const addDialog = cancelAdd.closest('[role="dialog"]') as HTMLElement;
    expect(await within(addDialog).findByText('Side quests')).toBeInTheDocument();
    fireEvent.click(cancelAdd);
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull());

    // Act: click Show all groups recovery button.
    fireEvent.click(within(emptyState).getByRole('button', { name: 'Show all groups' }));
    expect(await screen.findByText('Work item')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Project groups: All groups' })).toBeVisible();
  });

  // Scoped Archive isolates counts across switches, displays full group names, auto-cancels on scope change, and refreshes on 409 conflict.
  it('scopes Archive counts and Empty archive confirmation with fingerprint conflict recovery and auto-cancel', async () => {
    // Arrange 3 selected groups (compact "Alpha +2", full "Alpha, Beta, Gamma") and a first-attempt 409 conflict.
    const archivedChat = makeTask('t-arch', 'Archived work chat', workProject, { archived: true });
    let emptyAttempts = 0;
    let emptyDone = false;
    const deleteCalls: URLSearchParams[] = [];
    globalThis.fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/project-groups')) return Response.json(makeCatalog());
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/archive') && init?.method === 'DELETE') {
        deleteCalls.push(url.searchParams);
        emptyAttempts += 1;
        if (emptyAttempts === 1) {
          return Response.json(
            { error: 'Archive scope changed before deletion.' },
            { status: 409 },
          );
        }
        emptyDone = true;
        return Response.json({ deleted_ids: [archivedChat.id] });
      }
      if (url.pathname.endsWith('/tasks')) {
        const archived = url.searchParams.get('archived') === 'true';
        const groups = url.searchParams.getAll('group');
        if (groups.includes('grp_side')) {
          return Response.json({
            ...page,
            projects: [],
            tasks: [],
            groups: [],
            total: 0,
            matching: 0,
            archived_count: 0,
            archive_scope_fingerprint: 'fp-empty',
          });
        }
        if (archived) {
          return Response.json({
            ...page,
            projects: emptyDone ? [] : [workProject],
            tasks: emptyDone ? [] : [{ group_key: workProject.key, task: archivedChat }],
            groups: emptyDone ? [] : [{ key: workProject.key, count: 1 }],
            total: emptyDone ? 0 : 1,
            matching: emptyDone ? 0 : 1,
            archived_count: emptyDone ? 0 : 2,
            archive_scope_fingerprint: emptyAttempts >= 1 ? 'fp-v2' : 'fp-v1',
          });
        }
        return Response.json({
          ...page,
          projects: [workProject],
          tasks: [
            { group_key: workProject.key, task: makeTask('t-live', 'Live chat', workProject) },
          ],
          groups: [{ key: workProject.key, count: 1 }],
          archived_count: emptyDone ? 0 : 2,
          archive_scope_fingerprint: 'fp-v1',
        });
      }
      return Response.json({});
    });

    browse();
    await screen.findByText('Live chat');

    // Act: select 3 groups so TopBar shows compact "Alpha +2" while fullScopeLabel is "Alpha, Beta, Gamma".
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: All groups' }));
    const pop = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(pop).getByRole('checkbox', { name: 'Alpha' }));
    fireEvent.click(within(pop).getByRole('checkbox', { name: 'Beta' }));
    fireEvent.click(within(pop).getByRole('checkbox', { name: 'Gamma' }));
    fireEvent.keyDown(within(pop).getByRole('searchbox', { name: 'Filter groups' }), {
      key: 'Escape',
    });

    // Act: enter Archive and click Empty archive.
    fireEvent.click(await screen.findByRole('button', { name: /Archive 2/ }));
    await screen.findByText('Archived work chat');
    fireEvent.click(screen.getByRole('button', { name: /Empty archive 2/ }));

    // Assert confirmation displays the FULL untruncated list of group names, never "Alpha +2".
    const confirmDialog = await screen.findByRole('dialog');
    expect(within(confirmDialog).getByText('Empty archive?')).toBeInTheDocument();
    expect(within(confirmDialog).getByText(/Alpha, Beta, Gamma/)).toBeInTheDocument();
    expect(within(confirmDialog).queryByText(/Alpha \+2/)).toBeNull();

    // Act: change TopBar groups while confirmation is open.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: Alpha, Beta, Gamma' }));
    const switcher = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(switcher).getByRole('button', { name: 'Only Side quests' }));

    // Assert confirmation auto-canceled and empty scoped Archive shows recovery.
    await waitFor(() => expect(screen.queryByText('Empty archive?')).toBeNull());
    expect(await screen.findByText('No archived chats in Side quests')).toBeVisible();

    // Act: switch to Work, open Empty archive, and hit 409 conflict on first confirm.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: Side quests' }));
    const workPop = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(workPop).getByRole('button', { name: 'Only Work' }));
    await screen.findByText('Archived work chat');
    fireEvent.click(screen.getByRole('button', { name: /Empty archive 2/ }));
    const firstConfirm = await screen.findByRole('dialog');
    fireEvent.click(within(firstConfirm).getByRole('button', { name: 'Empty archive' }));

    // Assert 409 closes dialog, sends captured group + fingerprint, and refreshes to updated fingerprint fp-v2.
    await waitFor(() => expect(screen.queryByText('Empty archive?')).toBeNull());
    expect(deleteCalls[0]?.getAll('group')).toEqual(['grp_work']);
    expect(deleteCalls[0]?.get('scope_fingerprint')).toBe('fp-v1');

    // Act: re-confirm with refreshed fingerprint fp-v2.
    fireEvent.click(await screen.findByRole('button', { name: /Empty archive 2/ }));
    const secondConfirm = await screen.findByRole('dialog');
    fireEvent.click(within(secondConfirm).getByRole('button', { name: 'Empty archive' }));
    await waitFor(() => expect(deleteCalls[1]?.get('scope_fingerprint')).toBe('fp-v2'));
    expect(await screen.findByText('No archived chats in Work')).toBeVisible();
  });

  // Workspace board filters by active groups, uses All in <scope>, forwards group on continuation, and clears out-of-scope focus.
  it('scopes Workspace board lanes, picker, continuation, empty recovery, and clears out-of-scope focus', async () => {
    // Arrange Work board with focusable work-api (having +1 more continuation) and empty Side quests.
    const workCard = makeTask('t-b1', 'Board work card', workProject, { work_stage: qa });
    const moreCard = makeTask('t-b2', 'Second page work card', workProject, { work_stage: qa });
    const boardRequests: URLSearchParams[] = [];
    const continuationRequests: URLSearchParams[] = [];
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/project-groups')) return Response.json(makeCatalog());
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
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

    // Act: focus work-api and load continuation cards in the focused Active column.
    fireEvent.click(boardRegion.getByRole('button', { name: 'Focus project →' }));
    expect(await boardRegion.findByRole('heading', { name: workProject.name })).toBeVisible();
    fireEvent.click(await boardRegion.findByRole('button', { name: '+1 more' }));
    expect(await boardRegion.findByRole('link', { name: 'Second page work card' })).toBeVisible();
    expect(continuationRequests.at(-1)?.getAll('group')).toEqual(['grp_work']);

    // Act: switch TopBar group to empty Side quests while work-api is focused.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: Work' }));
    const pop = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(pop).getByRole('button', { name: 'Only Side quests' }));

    // Assert out-of-scope focus clears cleanly and scoped empty recovery renders.
    expect(await boardRegion.findByText('No projects in Side quests')).toBeVisible();
    expect(boardRegion.queryByRole('heading', { name: workProject.name })).toBeNull();
    fireEvent.click(boardRegion.getByRole('button', { name: 'Show all groups' }));
    expect(await boardRegion.findByRole('link', { name: 'Board work card' })).toBeVisible();
  });

  // Global History search defaults to Groups on global open, preserves TopBar on All projects override, and defaults to Project from project menu.
  it('scopes Global History search to active groups on global open while keeping All override local and Project menu default intact', async () => {
    // Arrange memory search enabled and Work active in TopBar.
    let catalog = makeCatalog();
    const searchCalls: URLSearchParams[] = [];
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/project-groups')) return Response.json(catalog);
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
      if (url.pathname.endsWith('/memory/search')) {
        searchCalls.push(url.searchParams);
        return Response.json({ mode: 'full_text', hits: [], excluded_projects_omitted: false });
      }
      if (url.pathname.endsWith('/projects'))
        return Response.json([
          {
            key: workProject.key,
            name: workProject.name,
            root_path: workProject.path,
            is_git: true,
            memory_excluded: false,
          },
        ]);
      if (url.pathname.endsWith('/tasks'))
        return Response.json({
          ...page,
          projects: [workProject],
          tasks: [
            { group_key: workProject.key, task: makeTask('t-work', 'Work chat', workProject) },
          ],
          groups: [{ key: workProject.key, count: 1 }],
        });
      if (url.pathname.endsWith('/tasks/t-work'))
        return Response.json({ ...detail, task: makeTask('t-work', 'Work chat', workProject) });
      return Response.json({});
    });

    localStorage.setItem('subfleet:project-groups', JSON.stringify(['grp_work']));
    browse();
    await screen.findByText('Work chat');
    const searchTrigger = await screen.findByRole('button', { name: 'Search' });

    // Act: open History search globally from TopBar and run a query.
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

    // Act: switch back to Groups, delete grp_work via SSE workspace_changed, and verify fallback to All projects.
    fireEvent.click(within(searchDialog).getByRole('button', { name: 'Groups: Work' }));
    catalog = makeCatalog({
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

    // Act: re-select Infra and open Search history from project ⋮ menu.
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
          makeCatalog({
            groups: makeCatalog().groups.map((group) =>
              group.id === 'grp_side' && registered
                ? { ...group, project_count: 1, project_names: [addedProject.name] }
                : group,
            ),
          }),
        );
      }
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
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
            { group_key: workProject.key, task: makeTask('t-work', 'Work item', workProject) },
          ],
          groups: [{ key: workProject.key, count: 1 }],
        });
      }
      return Response.json({});
    });

    browse();
    await screen.findByText('Work item');

    // Act: switch sidebar search mode to Chats, then scope TopBar to empty Side quests.
    const modeSelect = screen.getByRole('combobox', { name: 'Search mode' });
    fireEvent.change(modeSelect, { target: { value: 'chats' } });
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: All groups' }));
    const pop = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(pop).getByRole('button', { name: 'Only Side quests' }));

    // Act: use empty-group Add project recovery to register side-starter.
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
    const mainCheckoutChat = makeTask('t-main-branch', 'Routine maintenance', workProject, {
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
      if (url.pathname.endsWith('/project-groups')) return Response.json(makeCatalog());
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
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

    // Act: switch to Chats search mode and search by branch substring.
    fireEvent.change(screen.getByRole('combobox', { name: 'Search mode' }), {
      target: { value: 'chats' },
    });
    const searchInput = screen.getByRole('textbox', { name: 'Search chats' });
    fireEvent.change(searchInput, { target: { value: 'checkout-branch' } });

    // Assert the plain branch line renders with a highlighted mark and without the linked-worktree icon.
    const branchRow = await waitFor(() => {
      const el = document.querySelector('.sf-card-branch');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(branchRow.textContent).toBe('feat/main-checkout-branch');
    expect(branchRow.querySelector('mark.sf-match-mark')?.textContent).toBe('checkout-branch');
    expect(branchRow.querySelector('[data-entity="worktree"]')).toBeNull();

    // Act: clear search.
    fireEvent.change(searchInput, { target: { value: '' } });

    // Assert the main-checkout branch line disappears once search is cleared.
    await waitFor(() => expect(document.querySelector('.sf-card-branch')).toBeNull());
  });

  // Board distinguishes idle assigned groups from truly empty groups and omits sticky zero-count column headers when empty.
  it('shows truthful empty-board copy for assigned idle groups and omits sticky zero-count column headers', async () => {
    // Arrange Work (with 2 assigned projects in catalog) and Side quests (0 assigned projects), both with 0 active board lanes.
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/project-groups')) return Response.json(makeCatalog());
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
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

    // Assert Work (project_count > 0) reports no active chats rather than no projects, with Show all groups and no sticky headers.
    expect(await boardRegion.findByText('No active chats in Work')).toBeVisible();
    expect(boardRegion.queryByText('No projects in Work')).toBeNull();
    expect(boardRegion.getByRole('button', { name: 'Show all groups' })).toBeVisible();
    expect(document.querySelector('.sf-board-sticky')).toBeNull();

    // Act: switch TopBar scope to truly empty Side quests (project_count === 0).
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: Work' }));
    const pop = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(pop).getByRole('button', { name: 'Only Side quests' }));

    // Assert Side quests reports no projects, keeps Show all groups, and still omits sticky headers.
    expect(await boardRegion.findByText('No projects in Side quests')).toBeVisible();
    expect(boardRegion.getByRole('button', { name: 'Show all groups' })).toBeVisible();
    expect(document.querySelector('.sf-board-sticky')).toBeNull();
  });

  // Stale cached Board focus omissions do not discard valid focus during an in-flight refetch, while settled omissions still clear it.
  it('preserves Board project focus while a stale cached exclusion refetches and clears only on settled omission', async () => {
    // Arrange Work containing work-api, and Infra initially excluding work-api before a deferred refetch admits it.
    const workCard = makeTask('t-focus', 'Focus card', workProject, { work_stage: qa });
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
      if (url.pathname.endsWith('/project-groups')) return Response.json(makeCatalog());
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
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
      if (url.pathname.endsWith('/tasks'))
        return Response.json({ ...page, projects: [workProject] });
      return Response.json({});
    });

    localStorage.setItem('subfleet:project-groups', JSON.stringify(['grp_work']));
    browse();
    fireEvent.click(screen.getByRole('button', { name: 'Workspace board', pressed: false }));
    const boardRegion = within(await screen.findByRole('region', { name: 'Workspace board' }));

    // Act: focus work-api in Work, switch to Infra so settled omission clears focus and seeds the Infra+work-api cache entry.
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

    // Act: return to Work, refocus work-api, invalidate board queries via workspace_changed, then switch to Infra with a deferred refetch.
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

    // Act: resolve the refetch returning work-api as a valid member with zero lanes.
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
});
