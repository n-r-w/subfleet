import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { MonitorDemand } from '../api/types';
import { registerMonitorShellHooks } from '../test/monitorShell';
import { browse, detail, PRIOR_DAY_ISO, page, StubEventSource, task } from '../test/shell';
import { formatDateTime, formatFullDateTime } from '../utils/time';

describe('MonitorShell cached data preservation and timestamps', () => {
  registerMonitorShellHooks();

  // Creation time remains fixed for a live chat when the panel reopens.
  it('keeps the creation timestamp fixed when reopening Chats during live work', async () => {
    // Arrange a live chat whose creation time is different from the clock.
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
    try {
      vi.setSystemTime(new Date(Date.parse(PRIOR_DAY_ISO) + 58000));
      const live = { ...task, waiting: true };
      globalThis.fetch = vi.fn(async (input) =>
        Response.json(
          String(input).endsWith('/outcomes')
            ? { outcomes_cut: 'boot:1', outcomes: [] }
            : { ...page, tasks: [{ group_key: live.project.key, task: live }] },
        ),
      );
      const { container } = browse('/');
      await screen.findByText('Plan migration');
      const timing = () => container.querySelector('.sf-card-time');
      const toggle = screen.getByRole('button', { name: 'Chats' });
      expect(timing()?.textContent).toBe(formatDateTime(PRIOR_DAY_ISO));
      // Act by hiding Chats and advancing the clock.
      fireEvent.click(toggle);
      act(() => vi.advanceTimersByTime(70000));
      fireEvent.click(toggle);
      // Assert reopening still shows the same creation timestamp, with no elapsed time.
      expect(timing()?.textContent).toBe(formatDateTime(PRIOR_DAY_ISO));
    } finally {
      vi.useRealTimers();
    }
  });

  // Settled chat cards keep their creation time even after a refresh fails.
  it('keeps cached cards and standalone workflow activity on failed refresh', async () => {
    // Arrange a settled chat whose last activity happened after creation.
    const latestActivityAt = new Date(Date.parse(PRIOR_DAY_ISO) + 300000).toISOString();
    let fail = false;
    globalThis.fetch = vi.fn(async (input) => {
      if (fail) throw new TypeError('Network unavailable');
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      const external = { ...task, initiator: 'orchestrator', latest_activity_at: latestActivityAt };
      return Response.json(
        url.includes('/tasks/')
          ? { ...detail, task: external }
          : { ...page, tasks: [{ group_key: external.project.key, task: external }] },
      );
    });
    // Act by opening the workbench on the settled chat.
    browse('/tasks/orch-alpha');
    await waitFor(() => expect(screen.getByTitle('Check dependencies')).toBeVisible());
    // Assert the card shows creation time rather than time of or since last activity.
    const card = await screen.findByRole('button', { name: /^(?!Actions for).*Plan migration/ });
    const cardTiming = card.querySelector('.sf-card-time');
    expect(cardTiming?.textContent).toBe(formatDateTime(PRIOR_DAY_ISO));
    expect(cardTiming?.querySelector('time')).toHaveAttribute('datetime', PRIOR_DAY_ISO);
    expect(cardTiming?.querySelector('time')).toHaveAttribute(
      'title',
      formatFullDateTime(PRIOR_DAY_ISO),
    );
    expect(card.querySelector('.sf-row time')).toBeNull();
    expect(screen.queryByText(/view only/i)).toBeNull();
    expect(
      await screen.findByRole('button', { name: /^(?!Actions for).*Plan migration/ }),
    ).not.toHaveTextContent('orchestrator');
    expect(screen.queryByText(/orchestrator/i)).toBeNull();
    expect(screen.getAllByRole('img', { name: 'External session' })).toHaveLength(2);
    expect(screen.queryByText(/^external$/i)).toBeNull();
    expect(
      screen
        .getByRole('button', { name: /^(?!Actions for).*Plan migration/ })
        .querySelector('.sf-card-meta'),
    ).toBeNull();
    expect(screen.queryByRole('button', { name: /send|stop|steer/i })).toBeNull();
    fail = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    await waitFor(() => expect(screen.getAllByText('Data out of date').length).toBeGreaterThan(0));
    expect(screen.queryByText(/Network unavailable/)).toBeNull();
    expect(screen.getByTitle('Check dependencies')).toBeVisible();
    expect(screen.getByRole('button', { name: /^(?!Actions for).*Plan migration/ })).toBeVisible();
  });

  // A capped project retains its selected chat and can launch at the project root.
  it('keeps the selected chat in capped projects and starts chats at the project path', async () => {
    // Arrange a registered project with more chats than its initial visible limit.
    localStorage.clear();
    const tasks = Array.from({ length: 8 }, (_, i) => ({
      group_key: 'a',
      task: {
        ...task,
        kind: 'managed',
        status: 'working',
        configuration: 'pi',
        title: i === 7 ? 'pi' : `Chat ${i}`,
        id: i === 7 ? task.id : String(i),
      },
    }));
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.endsWith('/orch-alpha')) return Response.json(detail);
      if (url.endsWith('/projects'))
        return Response.json([
          {
            key: task.project.key,
            name: task.project.name,
            root_path: task.project.path,
            is_git: false,
          },
        ]);
      if (url.endsWith('/launch-options'))
        return Response.json({
          configurations: ['pi'],
          directories: ['/elsewhere'],
          workflows: [],
        });
      if (url.includes('/directories'))
        return Response.json({ path: task.project.path, entries: [] });
      return Response.json({
        ...page,
        tasks,
        groups: [{ key: 'a', count: 8, waiting_count: 0, on_hold_count: 0 }],
        matching: 8,
        total: 8,
      });
    });
    const first = browse('/tasks/orch-alpha');
    const toggle = () => screen.getByRole('button', { name: /alpha-repo 8/ });
    const selected = await screen.findByRole('button', {
      name: /New chat.*working|working.*New chat/,
    });
    expect(selected).toHaveAttribute('aria-current', 'page');
    expect(within(selected).queryByText('pi')).toBeNull();
    expect(
      toggle().querySelector('svg[aria-hidden="true"][width="12"][height="12"]'),
    ).toBeVisible();
    expect(toggle().querySelector('[data-entity="project"]')).toBeVisible();
    expect(within(selected).getByRole('img', { name: 'working' })).toHaveAttribute(
      'data-state',
      'working',
    );
    const chatCards = () =>
      screen.getByRole('complementary', { name: 'Chats' }).querySelectorAll('button.sf-card');
    expect(chatCards()).toHaveLength(6);
    fireEvent.click(screen.getByText('Show more (2)'));
    expect(chatCards()).toHaveLength(8);
    fireEvent.click(screen.getByText('Show less'));
    fireEvent.click(toggle());
    expect(chatCards()).toHaveLength(0);
    first.unmount();
    browse('/tasks/orch-alpha');
    await screen.findByRole('button', { name: /alpha-repo 8/ });
    expect(toggle()).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(toggle());
    fireEvent.change(screen.getByLabelText('Projects & chats'), {
      target: { value: 'chat' },
    });
    await waitFor(() => expect(chatCards()).toHaveLength(8));
    act(() => StubEventSource.instances.at(-1)?.emitOpen());
    await screen.findByRole('status', { name: 'Connected' });
    fireEvent.click(screen.getByLabelText('New chat in alpha-repo'));
    expect(
      await within(await screen.findByRole('dialog')).findByText(task.project.path),
    ).toBeInTheDocument();
    await waitFor(() => expect(screen.getByText('Start chat').closest('button')).toBeEnabled());
  });

  // Verifies project headers surface compact active/failed indicators only when matching tasks are hidden.
  it('shows compact activity indicators on collapsed projects and hidden Show more items', async () => {
    // Arrange visible active and failed cards and a hidden working chat with a reply but no settlement.
    localStorage.clear();
    const items = [
      {
        group_key: 'a',
        task: { ...task, id: 't-1', active_count: 2, status: 'external' as const },
      },
      { group_key: 'a', task: { ...task, id: 't-2', active_count: 0, status: 'failed' as const } },
      ...Array.from({ length: 4 }, (_, i) => ({
        group_key: 'a',
        task: { ...task, id: `t-${i + 3}`, active_count: 0, status: 'finished' as const },
      })),
      {
        group_key: 'a',
        task: { ...task, id: 't-7', kind: 'managed', active_count: 0, status: 'working' },
      },
    ];
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.includes('/outcomes'))
        return Response.json({
          outcomes_cut: 'boot:1',
          outcomes: [
            { id: 't-1', cursor: 4, attention_cursor: 0 },
            { id: 't-7', cursor: 0, attention_cursor: 5 },
          ],
        });
      if (url.includes('/tasks/t-1')) return Response.json(detail);
      return Response.json({
        ...page,
        tasks: items,
        groups: [{ key: 'a', count: 7, waiting_count: 0, on_hold_count: 0 }],
        matching: 7,
        total: 7,
      });
    });

    // Act by opening the project list while expanded with 1 hidden working+updated task under Show more.
    browse('/tasks/t-1');
    const toggle = await screen.findByRole('button', { name: /alpha-repo 7/ });

    // Assert only the hidden task's active count and Updated unread dot appear while expanded.
    expect(within(toggle).getByRole('img', { name: '1 active' })).toHaveTextContent('1');
    expect(within(toggle).getByRole('img', { name: 'Updated' })).toHaveAttribute(
      'data-state',
      'Updated',
    );
    expect(within(toggle).queryByTitle(/failed/i)).toBeNull();
    const cardCount = screen.getByTitle('2 active');
    expect(cardCount).toHaveTextContent(/^2$/);
    expect(cardCount).toHaveAttribute('aria-label', '2 active');
    expect(cardCount.querySelector('[data-entity="subagent"]')).not.toBeNull();
    const activeCard = screen.getByRole('button', { name: /2 active/ });
    expect(within(activeCard).queryByRole('img', { name: 'Updated' })).toBeNull();

    // Act by expanding Show more so all 7 tasks are visible.
    fireEvent.click(screen.getByText('Show more (1)'));
    expect(within(toggle).queryByTitle(/active/i)).toBeNull();
    expect(within(toggle).queryByTitle(/failed/i)).toBeNull();
    expect(within(toggle).queryByRole('img', { name: 'Updated' })).toBeNull();

    // Act by collapsing the project so all 7 tasks are hidden.
    fireEvent.click(toggle);

    // Assert combined active (2 + 1 = 3), failed (1), and Updated unread indicators appear on the collapsed header.
    expect(within(toggle).getByRole('img', { name: '3 active' })).toHaveTextContent('3');
    expect(within(toggle).getByRole('img', { name: '1 failed' })).toHaveTextContent('1');
    expect(within(toggle).getByRole('img', { name: 'Updated' })).toHaveAttribute(
      'data-state',
      'Updated',
    );
  });

  // Active subagent count sits right-aligned on the timing row so cards avoid an extra metadata row.
  it('places the active subagent count on the timing row instead of the metadata row', async () => {
    // Arrange two project-grouped chat cards with active subagents: one without metadata and one with an active workflow.
    localStorage.clear();
    const items = [
      {
        group_key: 'a',
        task: {
          ...task,
          id: 't-no-meta',
          title: 'Active without workflow',
          active_count: 2,
          kind: 'managed' as const,
          status: 'working' as const,
          waiting: true,
          workflow: undefined,
        },
      },
      {
        group_key: 'a',
        task: {
          ...task,
          id: 't-with-workflow',
          title: 'Active with workflow',
          active_count: 3,
          status: 'external' as const,
          waiting: false,
          workflow: {
            run_id: 'run-1',
            workflow_id: 'coding',
            stage_id: 'implement',
            stage_summary: 'Implement change',
            description: 'Build feature',
            cwd: task.project.path,
            status: 'active' as const,
            revision: 1,
          },
        },
      },
    ];
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.includes('/outcomes')) return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.includes('/tasks/t-no-meta')) return Response.json(detail);
      return Response.json({
        ...page,
        tasks: items,
        groups: [{ key: 'a', count: 2, waiting_count: 0, on_hold_count: 0 }],
        matching: 2,
        total: 2,
      });
    });

    // Act by opening the project-grouped chats list.
    browse('/tasks/t-no-meta');
    const plainCard = await screen.findByRole('button', {
      name: /^(?!Actions for).*Active without workflow/,
    });
    const workflowCard = await screen.findByRole('button', {
      name: /^(?!Actions for).*Active with workflow/,
    });

    // Assert a waiting card without workflow omits Waiting and .sf-card-meta, keeping the working chat icon on the title row and <time> plus active count on .sf-card-time.
    expect(plainCard.querySelector('.sf-card-meta')).toBeNull();
    expect(within(plainCard).queryByText('Waiting')).toBeNull();
    expect(plainCard.querySelector('svg[data-entity="chat"]')).toHaveAttribute(
      'data-call-state',
      'pending',
    );
    const plainTime = plainCard.querySelector('.sf-card-time') as HTMLElement;
    expect(plainTime).not.toBeNull();
    const created = plainTime.querySelector('time');
    expect(created).toHaveAttribute('datetime', PRIOR_DAY_ISO);
    expect(created).toHaveAttribute('title', formatFullDateTime(PRIOR_DAY_ISO));
    expect(plainTime.querySelector('.sf-card-time-text')?.textContent).toBe(
      formatDateTime(PRIOR_DAY_ISO),
    );
    const plainActive = within(plainTime).getByRole('img', { name: '2 active' });
    expect(plainActive).toHaveTextContent(/^2$/);

    // Assert the card with an active workflow keeps the badge in .sf-card-meta without the count, and renders the count on .sf-card-time.
    const workflowMeta = workflowCard.querySelector('.sf-card-meta') as HTMLElement;
    expect(workflowMeta).not.toBeNull();
    expect(workflowMeta).toHaveTextContent('coding');
    expect(within(workflowMeta).queryByRole('img', { name: '3 active' })).toBeNull();
    const workflowTime = workflowCard.querySelector('.sf-card-time') as HTMLElement;
    expect(workflowTime).not.toBeNull();
    expect(workflowTime.querySelector('time')).not.toBeNull();
    const workflowActive = within(workflowTime).getByRole('img', { name: '3 active' });
    expect(workflowActive).toHaveTextContent(/^3$/);
  });

  // A collapsed group's opening page carries attention for later cards through pagination and refresh.
  it('keeps server group membership, unread cues and totals across page overlap and refresh', async () => {
    // Arrange a split project that starts on page two, with two distinct unread chats beyond it.
    localStorage.clear();
    localStorage.setItem('subfleet:collapsed-projects', JSON.stringify(['b']));
    let refreshed = false;
    const project = { ...task.project, key: 'b', name: 'Beta' };
    const empty = { ...task.project, key: 'z', name: 'Empty repo', registered: true };
    const alphaKey = task.project.key;
    const first = Array.from({ length: 30 }, (_, i) => ({
      group_key: alphaKey,
      task: { ...task, id: String(i), title: `Card ${i}` },
    }));
    const beta = {
      ...task,
      project,
      id: '31',
      title: 'Start of Beta',
      kind: 'managed',
      status: 'created',
    };
    const failed = { ...beta, id: '32', title: 'Failed build', status: 'failed' };
    const updated = { ...beta, id: '33', title: 'Build review', status: 'finished' };
    const betaTotal = { key: 'b', count: 3, waiting_count: 0, on_hold_count: 0 };
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes')) {
        return Response.json({
          outcomes_cut: 'boot:1',
          outcomes: [
            { id: failed.id, cursor: 8, attention_cursor: 8, failure_cursor: 8 },
            { id: updated.id, cursor: 0, attention_cursor: 9 },
          ],
        });
      }
      if (url.pathname.endsWith('/worktrees')) return Response.json([]);
      if (url.pathname.endsWith(`/tasks/${updated.id}`))
        return Response.json({ ...detail, task: updated });
      if (url.searchParams.get('project_sort') !== 'latest_chat') return Response.json(page);
      if (url.searchParams.get('q') === beta.title) {
        return Response.json({
          ...page,
          groups: [{ ...betaTotal, count: 1 }],
          projects: [project],
          tasks: [{ group_key: 'b', task: beta }],
          total: 34,
          matching: 1,
        });
      }
      const offset = Number(url.searchParams.get('offset'));
      const opening = offset === 30;
      const tasks =
        offset === 0
          ? first
          : opening
            ? [
                first[29],
                { group_key: alphaKey, task: { ...task, id: '30', title: 'End of Alpha' } },
                { group_key: 'b', task: beta },
              ]
            : offset === 33
              ? [{ group_key: 'b', task: failed }]
              : [
                  { group_key: 'b', task: updated },
                  ...(refreshed
                    ? [{ group_key: 'b', task: { ...updated, id: '34', title: 'Added' } }]
                    : []),
                ];
      return Response.json({
        ...page,
        groups: [
          { key: alphaKey, count: 31, waiting_count: 0, on_hold_count: 0 },
          {
            ...betaTotal,
            count: refreshed ? 4 : 3,
            ...(opening && {
              remaining_task_ids: [failed.id, updated.id, ...(refreshed ? ['34'] : [])],
            }),
          },
          { key: 'z', count: 0, waiting_count: 0, on_hold_count: 0 },
        ],
        projects: [task.project, project, empty],
        tasks,
        has_more: offset <= 33,
        total: refreshed ? 35 : 34,
        matching: refreshed ? 35 : 34,
      });
    });

    // Act by opening the workspace on the first list page.
    browse();
    expect(screen.getByRole('combobox', { name: 'Sort projects' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(
      screen.getByText('Projects: Latest · by stage', { selector: '.ant-select-content' }),
    ).toBeVisible();
    // Assert a zero-chat registration appears without promoting a later populated section.
    expect(await screen.findByRole('button', { name: 'alpha-repo 31' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Empty repo' })).toBeVisible();
    expect(screen.getByText('No chats yet')).toBeVisible();
    expect(screen.queryByRole('button', { name: /^Beta/ })).not.toBeInTheDocument();

    // Act by loading the next page, which includes Beta's first card.
    fireEvent.click(screen.getByText('Show more (24)'));
    fireEvent.click(screen.getByRole('button', { name: 'Load more (4)' }));

    // Assert the collapsed header signals both unread chats before either card loads.
    const toggle = await screen.findByRole('button', { name: /^Beta 3/ });
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    expect(await within(toggle).findByRole('img', { name: '1 failed' })).toBeVisible();
    expect(within(toggle).getByRole('img', { name: 'Updated' })).toBeVisible();
    expect(screen.getAllByText('Card 29')).toHaveLength(1);
    expect(
      screen.getByRole('button', { name: 'alpha-repo 31' }).closest('section'),
    ).toContainElement(screen.getByText('End of Alpha'));

    // Act by searching for the one Beta chat without unread activity.
    const search = screen.getByRole('textbox', { name: 'Projects & chats' });
    fireEvent.change(search, { target: { value: beta.title } });

    // Assert the filtered header has no cues from the unfiltered query.
    const filtered = await screen.findByRole('button', { name: 'Beta' });
    expect(within(filtered).queryByRole('img', { name: /failed|Updated/ })).toBeNull();

    // Act by clearing the search and loading the failed card, but not the updated one.
    fireEvent.change(search, { target: { value: '' } });
    const restored = await screen.findByRole('button', { name: /^Beta 3/ });
    const loadMore = screen.getByRole('button', { name: 'Load more (2)' });
    await waitFor(() => expect(loadMore).toBeEnabled());
    fireEvent.click(loadMore);
    await waitFor(() => expect(loadMore).toBeEnabled());

    // Assert the failed card counts once and the opening page's still-unloaded update survives.
    expect(within(restored).getByRole('img', { name: '1 failed' })).toBeVisible();
    expect(within(restored).getByRole('img', { name: 'Updated' })).toBeVisible();

    // Act by expanding the project before the updated card loads.
    fireEvent.click(restored);

    // Assert the failed card loaded and the expanded header ignores the unloaded update.
    expect(await screen.findByText('Failed build')).toBeVisible();
    expect(within(restored).queryByRole('img', { name: 'Updated' })).toBeNull();

    // Act by collapsing the project and loading the updated card.
    fireEvent.click(restored);
    fireEvent.click(loadMore);

    // Assert the collapsed cues are unchanged after both cards load.
    await waitFor(() => expect(loadMore).not.toBeInTheDocument());
    expect(within(restored).getByRole('img', { name: 'Updated' })).toBeVisible();
    expect(within(restored).getByRole('img', { name: '1 failed' })).toBeVisible();

    // Act by opening the updated chat.
    fireEvent.click(restored);
    const updatedCard = (await screen.findByText(updated.title)).closest('button');
    if (!updatedCard) throw new Error('Expected the chat title to be inside its button');
    expect(within(updatedCard).getByRole('img', { name: 'Updated' })).toBeVisible();
    fireEvent.click(updatedCard);

    // Assert viewing clears the update; the failed status remains visible when collapsed.
    await waitFor(() =>
      expect(within(updatedCard).queryByRole('img', { name: 'Updated' })).toBeNull(),
    );
    fireEvent.click(restored);
    expect(within(restored).queryByRole('img', { name: 'Updated' })).toBeNull();
    expect(within(restored).getByRole('img', { name: '1 failed' })).toBeVisible();

    // Act by refreshing the retained pages and expanding to see the new card.
    refreshed = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    const refreshedToggle = await screen.findByRole('button', { name: /^Beta 4/ });
    fireEvent.click(refreshedToggle);

    // Assert the latest totals and fetched cards are visible without repeating the overlapping card.
    expect(refreshedToggle.closest('section')).toContainElement(screen.getByText('Added'));
    expect(screen.getAllByText('Card 29')).toHaveLength(1);
  });

  // A failure outside the active filter is signaled without changing the filtered list.
  it('paginates by server offset, filters before paging and reveals hidden failures without changing filters', async () => {
    // Arrange two pages of external chats and a failure that arrives later.
    localStorage.clear();
    const other = { ...task, id: 'b', title: 'Review patch' };
    let failure = false;
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({
          outcomes_cut: 'boot:1',
          outcomes: failure
            ? [
                {
                  id: 'b',
                  project_key: other.project.key,
                  cursor: 11,
                  attention_cursor: 11,
                  failure_cursor: 10,
                },
              ]
            : [],
        });
      if (url.pathname.endsWith('/project-groups'))
        return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages: [] });
      if (url.pathname.endsWith('/b')) return Response.json({ ...detail, task: other });
      if (url.searchParams.getAll('stage').includes('none'))
        return Response.json({ ...page, matching: 0, tasks: [], groups: [] });
      const more = !url.searchParams.get('offset');
      return Response.json({
        ...page,
        fleet_cut: more ? page.fleet_cut : 'boot:2:1',
        tasks: more
          ? [{ group_key: task.project.key, task }]
          : [{ group_key: other.project.key, task: other }],
        has_more: more,
        total: 2,
        matching: 2,
      });
    });
    browse();

    // Act by loading the next page.
    fireEvent.click(await screen.findByRole('button', { name: 'Load more (1)' }));
    // Assert the second page is visible and cannot replace page one's continuity proof.
    const nextTask = await screen.findByRole('button', { name: /^(?!Actions for).*Review patch/ });
    expect(nextTask).toBeVisible();
    fireEvent.click(nextTask);
    await waitFor(() => {
      const params = new URL(StubEventSource.instances.at(-1)?.url ?? '/', location.origin)
        .searchParams;
      expect(params.get('task')).toBe(other.id);
      expect(params.get('fleet_cut')).toBe(page.fleet_cut);
    });

    // Act by filtering to No stage via the floating filter popover.
    fireEvent.click(screen.getByRole('button', { name: 'Filters' }));
    fireEvent.click(await screen.findByRole('checkbox', { name: 'No stage' }));
    // Assert neither chat matches the filter.
    expect(await screen.findByText('No matching chats')).toBeVisible();

    // Act by closing the sidebar, delivering the live failure, and reopening it via the alert.
    fireEvent.click(screen.getByRole('button', { name: 'Chats' }));
    failure = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    fireEvent.click(await screen.findByRole('button', { name: /Chats.*1.*failure/i }));
    // Assert the alert clears without changing the active stage filter.
    expect(screen.queryByRole('button', { name: /failed outside filter/i })).toBeNull();
    expect(screen.getByRole('button', { name: 'Remove No stage stage filter' })).toBeVisible();
  });

  // A scoped observation updates the same linked label in the header and sidebar.
  it('updates chat branch labels without refreshing the task list', async () => {
    // Arrange a linked task, its visible card, and scoped monitoring replies.
    const worktree = {
      id: 'w',
      path: '/trees/ui',
      branch: 'old-branch',
      is_linked: true,
      removed: false,
      chat_count: 1,
    };
    const linked = { ...task, worktree };
    let demand: MonitorDemand | undefined;
    let lists = 0;
    const fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/monitor/demand')) {
        demand = JSON.parse(String(init?.body)) as MonitorDemand;
        return Response.json({ revision: demand.revision }, { status: 202 });
      }
      if (url.pathname.endsWith('/checkout-observation'))
        return Response.json({ ...worktree, branch: 'new-branch' });
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/tasks/orch-alpha'))
        return Response.json({ ...detail, task: linked });
      lists++;
      return Response.json({ ...page, tasks: [{ group_key: linked.project.key, task: linked }] });
    });
    globalThis.fetch = fetch;
    browse('/tasks/orch-alpha');
    await waitFor(() => expect(screen.getAllByText('old-branch')).toHaveLength(2));
    const stream = StubEventSource.instances.at(-1);
    await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'chat-labels' }));
    await waitFor(() =>
      expect(
        demand?.interests.some(({ kind, task_id }) => kind === 'git' && task_id === 'orch-alpha'),
      ).toBe(true),
    );

    // Act on one dirty row without a fleet event.
    const before = lists;
    await act(async () =>
      stream?.emitEvent('monitor_update', {
        revision: demand?.revision,
        items: [
          {
            key: demand?.interests.find(
              ({ kind, task_id }) => kind === 'git' && task_id === 'orch-alpha',
            )?.key,
            state: 'ready',
            dirty: true,
          },
        ],
      }),
    );

    // Assert one scoped read supplied both surfaces and did not invalidate the list.
    await waitFor(() => expect(screen.getAllByText('new-branch')).toHaveLength(2));
    expect(
      fetch.mock.calls.filter(([url]) =>
        String(url).includes('/checkout-observation?automatic=true'),
      ),
    ).toHaveLength(1);
    expect(lists).toBe(before);
  });

  // The linked checkout is distinct from title and metadata and highlights branch search matches.
  it('shows a removed linked branch and highlights branch matches in Chats search mode', async () => {
    // Arrange a linked chat whose worktree was removed on disk.
    const linked = {
      ...task,
      worktree: {
        id: 'w',
        path: '/trees/ui',
        branch: 'feat/ui',
        is_linked: true,
        removed: true,
        chat_count: 1,
      },
    };
    const fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/project-groups'))
        return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
      return Response.json({ ...page, tasks: [{ group_key: task.project.key, task: linked }] });
    });
    globalThis.fetch = fetch;
    browse();

    // Assert the branch is separately labeled with its checkout path.
    const name = await screen.findByText('feat/ui');
    expect(name.closest('[title]')).toHaveAttribute('title', 'feat/ui · /trees/ui');
    expect(name.closest('del')).not.toBeNull();
    expect(name.closest('[title]')?.querySelector('[data-entity="worktree"]')).toBeVisible();

    // Act by switching search mode to Chats and searching by branch substring.
    fireEvent.change(screen.getByRole('combobox', { name: 'Search mode' }), {
      target: { value: 'chats' },
    });
    fireEvent.change(screen.getByRole('textbox', { name: 'Search chats' }), {
      target: { value: 'feat/ui' },
    });

    // Assert server request carries search_mode=chats and the branch match is highlighted inline.
    await waitFor(() =>
      expect(
        fetch.mock.calls.some(
          ([input]) =>
            String(input).includes('search_mode=chats') && String(input).includes('q=feat%2Fui'),
        ),
      ).toBe(true),
    );
    await waitFor(() =>
      expect(document.querySelector('mark.sf-match-mark')?.textContent).toBe('feat/ui'),
    );
  });

  // Explicit Add project refreshes the sidebar without waiting for a later SSE event.
  it('reveals a newly added project with no chats', async () => {
    // Arrange an empty sidebar and a directory that can be registered.
    const project = { ...task.project, key: 'new', name: 'New repo', registered: true };
    let added = false;
    globalThis.fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/directories'))
        return Response.json({
          path: '/repo',
          entries: [{ path: '/repo/new', name: 'New repo', is_git: true }],
        });
      if (url.pathname.endsWith('/projects') && init?.method === 'POST') {
        added = true;
        return Response.json(
          { key: project.key, name: project.name, root_path: '/repo/new' },
          { status: 201 },
        );
      }
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      return Response.json({
        ...page,
        tasks: [],
        total: 0,
        matching: 0,
        projects: added ? [project] : [],
        groups: added ? [{ key: project.key, count: 0, waiting_count: 0, on_hold_count: 0 }] : [],
      });
    });
    browse();
    // Act by opening the lazy folder dialog and confirming a host folder.
    fireEvent.click(screen.getByRole('button', { name: 'Add project' }));
    fireEvent.click(await screen.findByRole('button', { name: /^New repo/ }));
    fireEvent.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Add project' }),
    );
    // Assert the dialog closed and the new empty section is immediately usable.
    expect(await screen.findByRole('button', { name: 'New repo' })).toBeVisible();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Actions for New repo' })).toBeInTheDocument();
  });

  // Verifies project entry points, the saved sort, and filter state indicators.
  it('renders the project toolbar and persists the project sort while filters change', async () => {
    // Arrange: render the chat sidebar with a loaded task list.
    localStorage.clear();
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/project-groups'))
        return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
      if (url.pathname.endsWith('/work-stages'))
        return Response.json({
          stages: [
            {
              id: 'stg-active',
              name: 'In progress',
              category: 'active',
              position: 0,
              task_count: 1,
            },
            { id: 'stg-wait', name: 'PR review', category: 'waiting', position: 0, task_count: 0 },
          ],
        });
      return Response.json(page);
    });
    browse();
    await screen.findByText(task.title);

    // Assert the search row only offers Add project, and the project header has both entry points.
    const search = screen.getByRole('textbox', { name: 'Projects & chats' });
    const addProject = screen.getByRole('button', { name: 'Add project' });
    const sortProjects = screen.getByRole('combobox', { name: 'Sort projects' });
    expect(within(search.closest('.sf-row') as HTMLElement).getAllByRole('button')).toEqual([
      addProject,
    ]);
    const filterBtn = screen.getByRole('button', { name: 'Filters' });
    expect(screen.getByRole('button', { name: 'New chat in alpha-repo' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Actions for alpha-repo' })).toBeVisible();
    expect(addProject).toHaveAttribute('title', 'Add project');
    expect(addProject.textContent?.trim()).toBe('');
    expect(search.compareDocumentPosition(addProject) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(
      0,
    );
    expect(filterBtn).toHaveAttribute('aria-expanded', 'false');
    expect(filterBtn).toHaveAttribute('title', 'Show filters');
    expect(filterBtn).not.toHaveAttribute('data-filtered');
    expect(
      sortProjects.compareDocumentPosition(filterBtn) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).not.toBe(0);
    expect(document.querySelector('.sf-filter-badge')).toBeNull();

    // Assert the default, then choose each alternate sort before applying filters.
    expect(globalThis.fetch).toHaveBeenCalledWith(
      expect.stringContaining('project_sort=latest_chat&task_sort=stage'),
      expect.anything(),
    );
    for (const [label, project, task] of [
      ['Projects: Latest · newest', 'latest_chat', 'created'],
      ['Projects: A–Z · by stage', 'name', 'stage'],
      ['Projects: A–Z · newest', 'name', 'created'],
    ]) {
      // Act by selecting the combined option.
      fireEvent.mouseDown(sortProjects);
      fireEvent.click(await screen.findByRole('option', { name: label }));
      // Assert independently persisted orders and the effective parked-last flag.
      const query = `project_sort=${project}&task_sort=${task}${task === 'created' ? '&parked_last=true' : ''}`;
      await waitFor(() =>
        expect(globalThis.fetch).toHaveBeenLastCalledWith(
          expect.stringContaining(query),
          expect.anything(),
        ),
      );
      expect(localStorage.getItem('subfleet:project-sort')).toBe(project);
      expect(localStorage.getItem('subfleet:task-sort')).toBe(task);
    }

    // Act: open the floating Stages and folding popover without active filters.
    fireEvent.click(filterBtn);

    // Assert: button reflects expanded state while remaining unfiltered.
    expect(filterBtn).toHaveAttribute('aria-expanded', 'true');
    expect(filterBtn).toHaveAttribute('title', 'Hide filters');
    expect(filterBtn).not.toHaveAttribute('data-filtered');

    // Act: select two work stages and close the popover.
    fireEvent.click(await screen.findByRole('checkbox', { name: 'In progress' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'PR review' }));

    // Assert: button shows filtered state, accessible active count, and numeric badge both while open and after closing.
    expect(filterBtn).toHaveAttribute('data-filtered', 'true');
    expect(filterBtn).toHaveAttribute('aria-label', 'Filters (2 active)');
    expect(filterBtn).toHaveAttribute('title', 'Hide filters (2 active)');
    expect(document.querySelector('.sf-filter-badge')?.textContent).toBe('2');

    fireEvent.click(filterBtn);
    expect(filterBtn).toHaveAttribute('aria-expanded', 'false');
    expect(filterBtn).toHaveAttribute('data-filtered', 'true');
    expect(filterBtn).toHaveAttribute('title', 'Show filters (2 active)');
    expect(document.querySelector('.sf-filter-badge')?.textContent).toBe('2');

    // Act: reopen and clear stages from the popover footer.
    fireEvent.click(filterBtn);
    fireEvent.click(await screen.findByRole('button', { name: 'Clear stages' }));

    // Assert: filtered cues and badge clear while popover stays open.
    expect(filterBtn).toHaveAttribute('aria-expanded', 'true');
    expect(filterBtn).not.toHaveAttribute('data-filtered');
    expect(filterBtn).toHaveAttribute('aria-label', 'Filters');
    expect(document.querySelector('.sf-filter-badge')).toBeNull();
  });

  // Archive reveals all loaded items without a 6-card cap, locks with a spinner in flight, and preserves inline retry across SSE refreshes.
  it('loads Archive continuations without a 6-card cap, locks with a spinner in flight, and retries inline', async () => {
    // Arrange 32 archived chats in one project, a controllable background refresh, and a deferred second page.
    localStorage.clear();
    const archivedCards = Array.from({ length: 32 }, (_, index) => ({
      group_key: task.project.key,
      task: {
        ...task,
        id: `arch-${index}`,
        title: `Archived ${index}`,
        archived: true,
        archived_at: '2026-04-02T10:00:00Z',
      },
    }));
    const firstPage = archivedCards.slice(0, 30);
    const secondPage = archivedCards.slice(30);
    const archivePageBody = (tasks: typeof firstPage, hasMore: boolean) => ({
      ...page,
      tasks,
      groups: [{ key: task.project.key, count: 32, waiting_count: 0, on_hold_count: 0 }],
      total: 32,
      matching: 32,
      archived_count: 32,
      archive_scope_fingerprint: 'fp:32',
      has_more: hasMore,
    });
    let deferRefresh = false;
    let resolveRefresh: ((response: Response) => void) | undefined;
    let pageZeroCalls = 0;
    let nextPageCalls = 0;
    let nextPageSignal: AbortSignal | undefined;
    let resolveNextPage: ((response: Response) => void) | undefined;
    globalThis.fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/project-groups'))
        return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages: [] });
      if (url.searchParams.get('archived') !== 'true') {
        return Response.json({
          ...page,
          archived_count: 32,
          archive_scope_fingerprint: 'fp:32',
        });
      }
      const offset = Number(url.searchParams.get('offset'));
      if (offset === 0) {
        pageZeroCalls += 1;
        if (deferRefresh) {
          return new Promise<Response>((resolve) => {
            resolveRefresh = resolve;
          });
        }
        return Response.json(archivePageBody(firstPage, true));
      }
      nextPageCalls += 1;
      nextPageSignal = init?.signal ?? undefined;
      return new Promise<Response>((resolve) => {
        resolveNextPage = resolve;
      });
    });

    // Act by opening Archive.
    browse();
    fireEvent.click(await screen.findByRole('button', { name: /^Archive/ }));

    // Assert all 30 loaded archived chats appear without a Show more cap and Load more shows the remaining count.
    expect(await screen.findByText('Archived 29')).toBeVisible();
    expect(screen.queryByRole('button', { name: /Show more/ })).not.toBeInTheDocument();
    const loadMore = screen.getByRole('button', { name: 'Load more (2)' });
    expect(loadMore).toBeEnabled();

    // Act by triggering an unrelated background refresh while Archive is open.
    deferRefresh = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    await waitFor(() => expect(loadMore).toBeDisabled());

    // Assert background refresh disables Load more without showing an active loading spinner.
    expect(loadMore).not.toHaveAttribute('aria-busy', 'true');

    // Act by settling the background refresh, clicking Load more twice, and emitting fleet_changed while in flight.
    deferRefresh = false;
    resolveRefresh?.(Response.json(archivePageBody(firstPage, true)));
    await waitFor(() => expect(loadMore).toBeEnabled());
    fireEvent.click(loadMore);
    fireEvent.click(loadMore);

    // Assert Load more locks immediately with a spinner and ignores repeat clicks without aborting.
    await waitFor(() => expect(loadMore).toBeDisabled());
    expect(loadMore).toHaveAttribute('aria-busy', 'true');
    expect(nextPageCalls).toBe(1);
    expect(nextPageSignal?.aborted).toBe(false);

    // Act by emitting a fleet refresh while page 2 is in flight, then failing page 2.
    const callsBeforeRefresh = pageZeroCalls;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    resolveNextPage?.(Response.json({ error: 'Archive page failed' }, { status: 500 }));

    // Assert the queued background refresh completes without erasing the inline error or Retry button.
    await waitFor(() => expect(pageZeroCalls).toBeGreaterThan(callsBeforeRefresh));
    const retry = await screen.findByRole('button', { name: 'Retry (2)' });
    await waitFor(() => expect(retry).toBeEnabled());
    const continuation = retry.closest('.sf-list-continuation');
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('Archive page failed');
    expect(continuation).toContainElement(alert);

    // Act by retrying page 2 and resolving the remaining archived chats.
    fireEvent.click(retry);
    await waitFor(() => expect(nextPageCalls).toBe(2));
    resolveNextPage?.(Response.json(archivePageBody(secondPage, false)));

    // Assert the newly loaded archived chats appear immediately and the continuation control disappears.
    expect(await screen.findByText('Archived 31')).toBeVisible();
    expect(screen.queryByRole('button', { name: /Load more|Retry/ })).not.toBeInTheDocument();
  });

  // When both parked and bottom Load more controls exist, progress and errors stay on the clicked control.
  it('routes continuation progress and retry feedback to the initiating sidebar control', async () => {
    // Arrange a project with 30 primary items, 2 unloaded parked items, and 3 additional items in a later project.
    localStorage.clear();
    const alphaKey = task.project.key;
    const primary = Array.from({ length: 30 }, (_, index) => ({
      group_key: alphaKey,
      task: { ...task, id: `p-${index}`, title: `Primary ${index}` },
    }));
    let resolveNextPage: ((response: Response) => void) | undefined;
    let nextCalls = 0;
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/project-groups'))
        return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages: [] });
      const offset = Number(url.searchParams.get('offset'));
      if (offset === 0) {
        return Response.json({
          ...page,
          tasks: primary,
          groups: [
            { key: alphaKey, count: 32, waiting_count: 1, on_hold_count: 1 },
            { key: 'beta', count: 3, waiting_count: 0, on_hold_count: 0 },
          ],
          total: 35,
          matching: 35,
          has_more: true,
        });
      }
      nextCalls += 1;
      return new Promise<Response>((resolve) => {
        resolveNextPage = resolve;
      });
    });

    // Act by expanding Waiting & on hold so both parked and bottom continuation buttons are visible.
    browse();
    const parkedToggle = await screen.findByRole('button', { name: /Waiting & on hold/ });
    fireEvent.click(parkedToggle);
    const parkedMore = screen.getByRole('button', { name: 'Load more (2)' });
    const bottomMore = screen.getByRole('button', { name: 'Load more (5)' });

    // Act by triggering the bottom continuation and failing it.
    fireEvent.click(bottomMore);
    await waitFor(() => expect(bottomMore).toBeDisabled());

    // Assert only the clicked bottom button shows busy progress while parked locks without a spinner.
    expect(bottomMore).toHaveAttribute('aria-busy', 'true');
    expect(parkedMore).toBeDisabled();
    expect(parkedMore).not.toHaveAttribute('aria-busy', 'true');
    resolveNextPage?.(Response.json({ error: 'Bottom page failed' }, { status: 500 }));

    // Assert error and Retry stay on the clicked bottom button while parked keeps Load more (2).
    const bottomRetry = await screen.findByRole('button', { name: 'Retry (5)' });
    expect(bottomRetry.closest('.sf-list-continuation')).toContainElement(
      screen.getByRole('alert'),
    );
    expect(screen.getByRole('button', { name: 'Load more (2)' })).toBeEnabled();

    // Act by triggering the parked continuation, failing it, and collapsing Waiting & on hold.
    fireEvent.click(screen.getByRole('button', { name: 'Load more (2)' }));
    await waitFor(() => expect(nextCalls).toBe(2));
    expect(screen.getByRole('button', { name: 'Load more (2)' })).toHaveAttribute(
      'aria-busy',
      'true',
    );
    expect(screen.getByRole('button', { name: 'Load more (5)' })).not.toHaveAttribute(
      'aria-busy',
      'true',
    );
    resolveNextPage?.(Response.json({ error: 'Parked page failed' }, { status: 500 }));
    const parkedRetry = await screen.findByRole('button', { name: 'Retry (2)' });
    expect(parkedRetry.closest('.sf-parked-continuation')).toContainElement(
      screen.getByRole('alert'),
    );
    fireEvent.click(parkedToggle);

    // Assert collapsing the initiating parked section falls back to Retry on the bottom control.
    const fallbackRetry = await screen.findByRole('button', { name: 'Retry (5)' });
    expect(fallbackRetry.closest('.sf-list-continuation')).toContainElement(
      screen.getByRole('alert'),
    );
  });
});
