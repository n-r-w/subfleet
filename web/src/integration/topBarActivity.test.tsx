import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ALPHA_PROJECT, detail, page, task } from '../test/fixtures';
import { browse, StubEventSource } from '../test/shell';
import { connect, ready } from '../test/workbench';

const BETA_PROJECT = {
  key: 'p_beta',
  name: 'beta-repo',
  path: '/work/beta-repo',
  is_git: true,
  registered: true,
  memory_excluded: false,
};

const activeBetaTask = {
  ...task,
  id: 'chat-beta-active',
  kind: 'managed' as const,
  title: 'Ship header status',
  status: 'working' as const,
  configuration: 'antigravity',
  project: BETA_PROJECT,
  active_count: 1,
};

const archivedAlphaTask = {
  ...task,
  id: 'chat-alpha-archived',
  title: 'Old archived task',
  archived: true,
  archived_at: '2026-12-10T15:00:00Z',
};

const fleetActivity = {
  running_chats: 1,
  active_subagents: 2,
  items: [
    {
      id: activeBetaTask.id,
      kind: 'managed' as const,
      title: activeBetaTask.title,
      configuration: 'antigravity',
      project_key: BETA_PROJECT.key,
      project_name: BETA_PROJECT.name,
      worktree: { branch: 'feat/topbar', removed: false },
      workflow: { workflow_id: 'coding', stage_id: 'implement' },
      running_chat: true,
      active_subagents: 1,
    },
    {
      id: 'ext-cli-1',
      kind: 'external' as const,
      title: 'External CLI run',
      project_key: ALPHA_PROJECT.key,
      project_name: ALPHA_PROJECT.name,
      running_chat: false,
      active_subagents: 1,
    },
  ],
};

describe('TopBar connection and global activity integration', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  // Verifies the TopBar global activity popover stays accurate across Archive, Board, and collapsed projects and navigates cleanly.
  it('retains daemon activity across archive and board views, prioritizes Escape for the popover, and jumps to a collapsed active chat', async () => {
    // Arrange collapsed beta-repo, active fleet summary, archive page, and empty board response.
    localStorage.setItem('subfleet:collapsed-projects', JSON.stringify([BETA_PROJECT.key]));
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes')) {
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      }
      if (url.pathname.endsWith('/work-stages')) {
        return Response.json({ stages: [] });
      }
      if (url.pathname.endsWith('/board')) {
        return Response.json({
          counts: { research: 0, active: 0, waiting: 0, on_hold: 0, unassigned: 0 },
          projects: [ALPHA_PROJECT, BETA_PROJECT],
          lanes: [],
          total_lanes: 0,
          has_more_lanes: false,
        });
      }
      if (url.pathname.endsWith(`/tasks/${activeBetaTask.id}`)) {
        return Response.json({
          ...detail,
          task: activeBetaTask,
          chat: {
            ...ready,
            status: 'working',
            can_send: false,
          },
        });
      }
      if (url.pathname.endsWith('/tasks')) {
        if (url.searchParams.get('archived') === 'true') {
          return Response.json({
            ...page,
            archived_count: 1,
            activity: fleetActivity,
            tasks: [{ group_key: ALPHA_PROJECT.key, task: archivedAlphaTask }],
            projects: [ALPHA_PROJECT],
            groups: [{ key: ALPHA_PROJECT.key, count: 1, waiting_count: 0, on_hold_count: 0 }],
          });
        }
        return Response.json({
          ...page,
          archived_count: 1,
          activity: fleetActivity,
          tasks: [
            { group_key: ALPHA_PROJECT.key, task },
            { group_key: BETA_PROJECT.key, task: activeBetaTask },
          ],
          projects: [ALPHA_PROJECT, BETA_PROJECT],
          groups: [
            { key: ALPHA_PROJECT.key, count: 1, waiting_count: 0, on_hold_count: 0 },
            { key: BETA_PROJECT.key, count: 1, waiting_count: 0, on_hold_count: 0 },
          ],
          total: 2,
          matching: 2,
        });
      }
      return Response.json(detail);
    });

    browse('/tasks/orch-alpha');
    await connect({ taskId: 'orch-alpha' });

    // Assert global activity badge reflects unfiltered daemon activity (1 chat + 2 subagents = 3).
    const activityTrigger = await screen.findByRole('button', { name: /active agents/i });
    expect(activityTrigger).toHaveTextContent('3');

    // Act by switching the sidebar to Archive and opening Workspace board.
    fireEvent.click(screen.getByRole('button', { name: 'Archive 1' }));
    await screen.findByText('Old archived task');
    fireEvent.click(screen.getByRole('button', { name: 'Workspace board' }));
    expect(await screen.findByRole('region', { name: 'Workspace board' })).toBeVisible();

    // Act by opening the global activity popover while Board is open, then dismissing with Escape.
    fireEvent.click(activityTrigger);
    await waitFor(() =>
      expect(screen.getByRole('dialog', { name: 'Active agents' })).toBeVisible(),
    );
    fireEvent.keyDown(document, { key: 'Escape' });

    // Assert Escape closes only the activity popover and leaves Workspace board open.
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Active agents' })).toBeNull());
    expect(screen.getByRole('region', { name: 'Workspace board' })).toBeVisible();

    // Act by reopening the popover and clicking the active chat in the collapsed project.
    fireEvent.click(activityTrigger);
    const dialog = await screen.findByRole('dialog', { name: 'Active agents' });
    fireEvent.click(within(dialog).getByRole('button', { name: /Ship header status/i }));

    // Assert Board closes, Archive exits, the collapsed project expands, and the selected chat opens.
    await waitFor(() =>
      expect(screen.queryByRole('region', { name: 'Workspace board' })).toBeNull(),
    );
    await waitFor(() =>
      expect(
        screen.getByText('Ship header status', { selector: '.sf-task-head strong' }),
      ).toBeVisible(),
    );
    expect(screen.queryByText('Old archived task')).toBeNull();
    expect(
      screen.getByRole('button', { name: /^(?!Actions for).*Ship header status/i }),
    ).toBeVisible();
  });

  // Verifies reconnect withholds stale activity until a post-reconnect tasks response succeeds and ignores older filter caches.
  it('hides stale activity after reconnect until refresh succeeds and does not regress on cached archive views', async () => {
    // Arrange an initial active snapshot, a cached archive view, and controlled reconnect responses.
    const idleActivity = { running_chats: 0, active_subagents: 0, items: [] };
    let currentActivity: typeof fleetActivity = fleetActivity;
    const heldRequests: Array<(response: Response) => void> = [];
    let failNextTasks = false;
    let holdNextTasks = false;

    const tasksPayload = (archived: boolean) =>
      Response.json({
        ...page,
        archived_count: 1,
        activity: currentActivity,
        tasks: [
          {
            group_key: ALPHA_PROJECT.key,
            task: archived ? archivedAlphaTask : task,
          },
        ],
        projects: [ALPHA_PROJECT],
        groups: [{ key: ALPHA_PROJECT.key, count: 1, waiting_count: 0, on_hold_count: 0 }],
      });

    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes')) {
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      }
      if (url.pathname.endsWith('/tasks')) {
        if (failNextTasks) {
          failNextTasks = false;
          return Response.json({ error: 'backend unavailable' }, { status: 500 });
        }
        if (holdNextTasks) {
          holdNextTasks = false;
          return new Promise<Response>((resolve) => {
            heldRequests.push(resolve);
          });
        }
        return tasksPayload(url.searchParams.get('archived') === 'true');
      }
      return Response.json(detail);
    });

    browse('/tasks/orch-alpha');
    await connect({ taskId: 'orch-alpha' });

    // Visit Archive once so TanStack Query caches the active snapshot for the archived query key.
    const activeTrigger = await screen.findByRole('button', { name: /active agents/i });
    expect(activeTrigger).toHaveTextContent('3');
    fireEvent.click(screen.getByRole('button', { name: 'Archive 1' }));
    await screen.findByText('Old archived task');

    // Return to active view where work has now finished; then revisit Archive with refetch held.
    currentActivity = idleActivity;
    fireEvent.click(screen.getByRole('button', { name: 'Back to chats' }));
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'No active agents' })).toBeVisible(),
    );
    holdNextTasks = true;
    fireEvent.click(screen.getByRole('button', { name: 'Archive 1' }));
    await screen.findByText('Old archived task');

    // Assert revisiting the cached Archive query does not regress the idle activity back to 3.
    expect(screen.getByRole('button', { name: 'No active agents' })).toBeVisible();
    heldRequests.shift()?.(tasksPayload(true));

    // Act by switching back to active work, dropping SSE, and reconnecting while the refresh is held.
    currentActivity = fleetActivity;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    await waitFor(() =>
      expect(screen.getByRole('button', { name: /active agents/i })).toHaveTextContent('3'),
    );

    act(() => StubEventSource.instances.at(-1)?.emitError());
    expect(screen.queryByRole('button', { name: /active agents/i })).toBeNull();

    currentActivity = idleActivity;
    holdNextTasks = true;
    fireEvent.click(screen.getByRole('button', { name: 'Reconnect' }));
    await connect({ taskId: 'orch-alpha' });

    // Assert even though SSE is Connected, stale pre-disconnect activity stays hidden while refresh is in flight.
    expect(screen.queryByRole('button', { name: /active agents/i })).toBeNull();

    // Act by resolving the post-reconnect refresh with idle activity.
    await waitFor(() => expect(heldRequests).toHaveLength(1));
    heldRequests.shift()?.(tasksPayload(true));

    // Assert the fresh post-reconnect Idle state now renders.
    expect(await screen.findByRole('button', { name: 'No active agents' })).toBeVisible();

    // Act by disconnecting again and failing the post-reconnect refresh with HTTP 500.
    act(() => StubEventSource.instances.at(-1)?.emitError());
    failNextTasks = true;
    fireEvent.click(screen.getByRole('button', { name: 'Reconnect' }));
    await connect({ taskId: 'orch-alpha' });

    // Assert failed post-reconnect refresh keeps activity hidden rather than restoring cached data.
    await waitFor(() => expect(failNextTasks).toBe(false));
    expect(screen.queryByRole('button', { name: /active agents/i })).toBeNull();
  });
});
