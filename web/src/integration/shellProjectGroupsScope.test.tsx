import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { registerMonitorShellHooks } from '../test/monitorShell';
import {
  authProject,
  defaultProjectGroupsShellResponse,
  makeGroupedTask,
  makeProjectGroupsCatalog,
  personalProject,
  ungroupedProject,
  workProject,
} from '../test/projectGroups';
import { browse, page } from '../test/shell';
import { connect, managed, typeText } from '../test/workbench';

describe('Project groups global scope, badges, empty recovery, and scoped archive', () => {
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
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/tasks')) {
        taskRequests.push(url.searchParams.getAll('group'));
        return Response.json({
          ...page,
          projects: [workProject, authProject, ungroupedProject],
          tasks: [
            {
              group_key: workProject.key,
              task: makeGroupedTask('t-work', 'Ship API', workProject),
            },
          ],
          groups: [{ key: workProject.key, count: 1 }],
        });
      }
      return Response.json({});
    });
    browse();
    await screen.findByText('Ship API');

    // Act by selecting Work and Infra via the TopBar project groups popover.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: All groups' }));
    const dialog = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Work' }));
    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Infra' }));

    // Assert repeated group query params and compact trigger summary.
    await waitFor(() => expect(taskRequests.at(-1)).toEqual(['grp_infra', 'grp_work']));
    expect(screen.getByRole('button', { name: 'Project groups: Infra, Work' })).toBeVisible();

    // Act by isolating Infra with Only.
    fireEvent.click(within(dialog).getByRole('button', { name: 'Only Infra' }));
    await waitFor(() => expect(taskRequests.at(-1)).toEqual(['grp_infra']));
    expect(screen.queryByRole('dialog', { name: 'Project groups' })).toBeNull();

    // Act by selecting Ungrouped with Only, then resetting in the groups menu.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: Infra' }));
    const reopened = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(reopened).getByRole('button', { name: 'Only Ungrouped' }));
    await waitFor(() => expect(taskRequests.at(-1)).toEqual(['ungrouped']));

    fireEvent.click(screen.getByRole('button', { name: 'Project groups: Ungrouped' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Reset' }));
    await waitFor(() => expect(taskRequests.at(-1)).toEqual([]));
    expect(screen.getByRole('button', { name: 'Project groups: All groups' })).toBeVisible();

    // Act by clicking Manage groups… inside popover.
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
    const personalChat = makeGroupedTask('t-personal', 'Personal draft chat', personalProject, {
      status: 'working',
    });
    const workChat = makeGroupedTask('t-work', 'Work API chat', workProject);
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
      if (url.pathname.endsWith('/outcomes')) {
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
      }
      if (url.pathname.endsWith(`/tasks/${personalChat.id}`)) {
        return Response.json({ ...managed, task: personalChat, cursor: 0 });
      }
      if (url.pathname.endsWith('/stop-scope')) {
        return Response.json({ available: false, operations: [] });
      }
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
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

    // Act by collapsing the Chats sidebar so the toggle badge becomes visible.
    fireEvent.click(screen.getByRole('button', { name: 'Chats' }));
    expect(await screen.findByRole('button', { name: /Chats.*1.*failure/i })).toBeVisible();

    // Act by switching TopBar group filter to Work.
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

    // Act by opening Global Activity popover and clicking the personal running task.
    fireEvent.click(activityTrigger);
    fireEvent.click(await screen.findByRole('button', { name: /Personal draft chat/i }));

    // Assert TopBar global group selection stays on Work (not cleared by activity navigation).
    expect(screen.getByRole('button', { name: 'Project groups: Work' })).toBeVisible();
  });

  // Empty group displays clear recovery actions and pre-fills Add project with active groups.
  it('offers Show all groups and pre-filled Add project recovery for an empty group', async () => {
    // Arrange Side quests as an empty group with 0 projects.
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
      if (url.pathname.endsWith('/directories')) {
        return Response.json({ path: '/home/dev', entries: [] });
      }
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

    // Act by selecting empty group Side quests.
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

    // Act by clicking Show all groups recovery button.
    fireEvent.click(within(emptyState).getByRole('button', { name: 'Show all groups' }));
    expect(await screen.findByText('Work item')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Project groups: All groups' })).toBeVisible();
  });

  // Scoped Archive waits for resolved group names, displays full group names, auto-cancels on scope change, and refreshes on 409 conflict.
  it('scopes Archive counts and Empty archive confirmation with fingerprint conflict recovery and auto-cancel', async () => {
    // Arrange a deferred initial catalog load to verify Empty archive stays disabled until names resolve,
    // followed by 3 selected groups ("Alpha, Beta, Gamma") and a first-attempt 409 conflict.
    const archivedChat = makeGroupedTask('t-arch', 'Archived work chat', workProject, {
      archived: true,
    });
    let emptyAttempts = 0;
    let emptyDone = false;
    let resolveInitialCatalog: ((response: Response) => void) | undefined;
    let catalogCalls = 0;
    const deleteCalls: URLSearchParams[] = [];

    globalThis.fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/project-groups')) {
        catalogCalls += 1;
        if (catalogCalls === 1) {
          return new Promise<Response>((resolve) => {
            resolveInitialCatalog = resolve;
          });
        }
        return Response.json(makeProjectGroupsCatalog());
      }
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
      const shared = defaultProjectGroupsShellResponse(url);
      if (shared) return shared;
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
            {
              group_key: workProject.key,
              task: makeGroupedTask('t-live', 'Live chat', workProject),
            },
          ],
          groups: [{ key: workProject.key, count: 1 }],
          archived_count: emptyDone ? 0 : 2,
          archive_scope_fingerprint: 'fp-v1',
        });
      }
      return Response.json({});
    });

    // Arrange persisted 3-group selection before the catalog resolves.
    localStorage.setItem(
      'subfleet:project-groups',
      JSON.stringify(['grp_alpha', 'grp_beta', 'grp_gamma']),
    );
    browse();
    await screen.findByText('Live chat');

    // Assert TopBar shows "3 groups" (never raw grp_ IDs) and scoped Empty archive stays disabled until names resolve.
    expect(screen.getByRole('button', { name: 'Project groups: 3 groups' })).toBeVisible();
    expect(document.body.textContent).not.toContain('grp_alpha');
    fireEvent.click(await screen.findByRole('button', { name: /Archive 2/ }));
    await screen.findByText('Archived work chat');
    expect(screen.getByRole('button', { name: /Empty archive 2/ })).toBeDisabled();

    // Act by resolving the catalog and opening the Empty archive confirmation.
    await act(async () => {
      resolveInitialCatalog?.(Response.json(makeProjectGroupsCatalog()));
    });
    await waitFor(() =>
      expect(screen.getByRole('button', { name: /Empty archive 2/ })).toBeEnabled(),
    );
    fireEvent.click(screen.getByRole('button', { name: /Empty archive 2/ }));

    // Assert confirmation displays the FULL untruncated list of group names, never "Alpha +2".
    const confirmDialog = await screen.findByRole('dialog');
    expect(within(confirmDialog).getByText('Empty archive?')).toBeInTheDocument();
    expect(within(confirmDialog).getByText(/Alpha, Beta, Gamma/)).toBeInTheDocument();
    expect(within(confirmDialog).queryByText(/Alpha \+2/)).toBeNull();

    // Act by changing TopBar groups while confirmation is open.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: Alpha, Beta, Gamma' }));
    const switcher = await screen.findByRole('dialog', { name: 'Project groups' });
    fireEvent.click(within(switcher).getByRole('button', { name: 'Only Side quests' }));

    // Assert confirmation auto-canceled and empty scoped Archive shows recovery.
    await waitFor(() => expect(screen.queryByText('Empty archive?')).toBeNull());
    expect(await screen.findByText('No archived chats in Side quests')).toBeVisible();

    // Act by switching to Work, opening Empty archive, and hitting 409 conflict on first confirm.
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

    // Act by re-confirming with refreshed fingerprint fp-v2.
    fireEvent.click(await screen.findByRole('button', { name: /Empty archive 2/ }));
    const secondConfirm = await screen.findByRole('dialog');
    fireEvent.click(within(secondConfirm).getByRole('button', { name: 'Empty archive' }));
    await waitFor(() => expect(deleteCalls[1]?.get('scope_fingerprint')).toBe('fp-v2'));
    expect(await screen.findByText('No archived chats in Work')).toBeVisible();
  });
});
