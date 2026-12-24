import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { browse, page, StubEventSource, task } from '../test/shell';
import { activity, chooseOption, connect, managed, peer, ready, typeText } from '../test/workbench';

describe('Managed workbench', () => {
  // Browsing chooses a project without registering it or starting a chat.
  it('inspects a recent folder without writing when New chat is canceled', async () => {
    // Arrange recent folders sharing a long parent path and an ordinary directory entry.
    const parent = `/work/${'shared-parent/'.repeat(10).slice(0, -1)}`;
    const recent = `${parent}/plain`;
    const requests: string[] = [];
    peer((path) => {
      requests.push(path);
      if (path === 'projects') return Response.json([]);
      if (path === 'launch-options')
        return Response.json({
          directories: [recent, `${parent}/other`],
          configurations: ['Plan'],
          workflows: [],
          revision: 'r',
        });
      if (path === 'projects/inspect')
        return Response.json({
          key: 'plain',
          name: 'plain',
          root_path: recent,
          is_git: false,
          registered: false,
          has_setup_script: false,
        });
      if (path.startsWith('directories'))
        return Response.json({
          path: '/work',
          entries: [{ path: '/work/nested', name: 'nested' }],
        });
    });
    browse();
    await connect();
    // Act by choosing a folder and closing the launcher without starting.
    fireEvent.click(screen.getByLabelText('New chat'));
    fireEvent.click(await screen.findByRole('button', { name: 'Switch project' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Browse folder…' }));
    // Assert the recent paths lead with distinct basenames and child folders have their own section.
    const folder = await screen.findByRole('button', { name: /^plain / });
    expect(folder).toHaveAttribute('title', recent);
    expect(screen.getByRole('button', { name: /^other / })).toBeVisible();
    expect(await screen.findByText('Folders', { exact: true })).toBeVisible();
    expect(screen.getByRole('checkbox', { name: 'Show hidden' })).toBeVisible();
    // Act by selecting the recent folder.
    fireEvent.click(folder);
    // Assert a plain directory has no worktree modes and Cancel sends no mutation.
    await waitFor(() => expect(screen.getByRole('button', { name: 'Start chat' })).toBeEnabled());
    expect(screen.queryByRole('group', { name: 'Workspace' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(
      requests.filter(
        (path) => path.startsWith('projects/') || path === 'worktrees' || path === 'tasks',
      ),
    ).toEqual(['projects/inspect']);
  });

  // A task-creation failure after setup does not provision the checkout twice.
  it('retries chat creation with the same provisioned worktree', async () => {
    // Arrange a registered project, default remote branch, and task rejection.
    const provisions: unknown[] = [];
    const tasks: unknown[] = [];
    const checkout = {
      id: 'wt',
      project_key: 'demo',
      path: '/scratch/wt',
      branch: 'wt/demo',
      missing_on_disk: false,
      chat_count: 0,
      running_count: 0,
    };
    peer((path, body) => {
      if (path === 'projects')
        return Response.json([
          {
            key: 'demo',
            name: 'Demo',
            root_path: '/work/demo',
            is_git: true,
            has_setup_script: true,
          },
        ]);
      if (path === 'launch-options')
        return Response.json({
          directories: [],
          configurations: ['Plan'],
          workflows: [],
          revision: 'r',
        });
      if (path === 'projects/demo/git-refs')
        return Response.json({
          remote_branches: [
            {
              ref: 'refs/remotes/origin/main',
              name: 'origin/main',
              remote: 'origin',
              has_local: true,
            },
          ],
          local_branches: [],
          default_ref: 'refs/remotes/origin/main',
          default_branch: 'main',
          has_remote: true,
          occupancy: {},
        });
      if (path.startsWith('projects/demo/worktrees')) return Response.json({ worktrees: [] });
      if (path === 'worktrees') {
        provisions.push(body);
        return Response.json(
          { operation_id: body.operation_id, status: 'running', phase: 'setup' },
          { status: 202 },
        );
      }
      if (path.startsWith('worktree-operations/'))
        return Response.json({
          operation_id: path.split('/').at(-1),
          status: 'succeeded',
          phase: 'ready',
          worktree: checkout,
        });
      if (path === 'tasks') {
        tasks.push(body);
        return tasks.length === 1
          ? Response.json({ error: 'Could not start chat' }, { status: 400 })
          : Response.json(
              {
                operation_id: body.operation_id,
                task_id: task.id,
                disposition: 'admitted',
                kind: 'create',
                epoch: 1,
              },
              { status: 202 },
            );
      }
    });
    browse();
    await connect();
    fireEvent.click(screen.getByLabelText('New chat'));
    fireEvent.click(await screen.findByRole('button', { name: 'New worktree' }));
    // Act by starting a chat from the remote default without running the setup script.
    fireEvent.click(screen.getByRole('checkbox', { name: 'Run project setup script' }));
    const start = screen.getByRole('button', { name: 'Start chat' });
    await waitFor(() => expect(start).toBeEnabled());
    fireEvent.click(start);
    await screen.findByText('Running setup script…');
    await screen.findByText('Could not start chat');
    // Act on the in-place retry and assert only the task request is repeated.
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(tasks).toHaveLength(2));
    expect(provisions).toEqual([
      expect.objectContaining({
        project_key: 'demo',
        base_ref: 'refs/remotes/origin/main',
        run_setup_script: false,
        fetch_before_create: true,
      }),
    ]);
    expect(tasks).toEqual(
      Array.from({ length: 2 }, () =>
        expect.objectContaining({
          cwd: '/scratch/wt',
          physical_cwd: '/scratch/wt',
          worktree_id: 'wt',
        }),
      ),
    );
  });

  // Removed checkouts remain readable without exposing an input box.
  it.each(['managed', 'external', 'archived'])(
    'keeps %s removed checkout history read-only',
    async (kind) => {
      // Arrange a removed linked checkout whose branch still exists.
      peer((path) => {
        if (path === 'tasks/orch-alpha')
          return Response.json({
            ...managed,
            task: {
              ...managed.task,
              kind: kind === 'external' ? 'external' : 'managed',
              archived: kind === 'archived',
              worktree: {
                id: 'wt',
                path: '/gone',
                branch: 'old',
                is_linked: true,
                removed: true,
                branch_exists: true,
                branch_occupied: false,
                chat_count: 2,
              },
            },
            chat: kind === 'external' ? undefined : ready,
          });
      });
      // Act by opening the historical chat.
      browse('/tasks/orch-alpha');
      await connect();
      // Assert checkout identity and the appropriate read-only footer.
      expect(await within(screen.getByRole('main')).findByTitle('old · /gone')).toHaveTextContent(
        'old · 2 chats',
      );
      expect(screen.queryByLabelText('Instruction')).toBeNull();
      if (kind === 'archived') expect(screen.getByText('Archived chat · read-only')).toBeVisible();
      else expect(screen.getByRole('button', { name: 'New chat on old' })).toBeVisible();
    },
  );

  it('gates send on current controls, retries launch without text and renames without sending', async () => {
    let chat = { ...ready, status: 'starting', can_send: false };
    const diagnostic = 'Assistant failed to start: unavailable';
    const timeline = [activity(1, 'launch_bound', 'binding')];
    const commands: unknown[] = [];
    let scopeCalls = 0;
    peer((path, body) => {
      if (body.operation_id) {
        commands.push([path, body]);
        return Response.json({
          task_id: task.id,
          operation_id: body.operation_id,
          disposition: 'completed',
          kind: path.endsWith('open') ? 'open' : 'rename',
        });
      }
      if (path.endsWith('/stop-scope')) {
        scopeCalls++;
        return Response.json({
          available: chat.status === 'starting',
          descendants: 0,
          scope_token: 'startup',
          operations: [],
        });
      }
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          timeline,
          chat: { ...chat, error: chat.status === 'failed' ? diagnostic : undefined },
        });
    });
    browse('/tasks/orch-alpha');
    const field = await screen.findByLabelText('Instruction');
    await connect();
    typeText(field, 'draft');
    expect(await screen.findByText('Preparing Plan…')).toBeVisible();
    await waitFor(() => expect(scopeCalls).toBeGreaterThan(0));
    expect(screen.queryByRole('button', { name: /^(Cancel|Stop)$/ })).toBeNull();
    expect(screen.queryByText('Starting…')).toBeNull();
    expect(screen.queryByText('launch bound')).toBeNull();
    chat = { ...ready, status: 'failed', can_send: false, can_open: true };
    timeline.push(activity(2, 'observation_lost', diagnostic));
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    await screen.findByText('Launch failed');
    expect(screen.getByLabelText('Instruction')).toHaveAttribute('contenteditable', 'false');
    expect(screen.getByLabelText('Add')).toBeDisabled();
    expect(screen.queryByText('observation lost')).toBeNull();
    expect(screen.queryByText('Stop')).toBeNull();
    fireEvent.click(screen.getByText('Technical details'));
    expect(screen.getByText(diagnostic)).toBeVisible();
    expect(screen.getByRole('button', { name: /Send/ })).toBeDisabled();
    fireEvent.click(screen.getByText('Retry launch'));
    await waitFor(() => expect(commands).toHaveLength(1));
    expect(commands[0]).toEqual(['tasks/orch-alpha/open', { operation_id: expect.any(String) }]);
    chat = ready;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    await waitFor(() => expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled());
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull();
    expect(screen.queryByText('Ready')).toBeNull();
    fireEvent.click(screen.getByLabelText('Rename chat'));
    fireEvent.change(screen.getByLabelText('Chat title'), { target: { value: 'New title' } });
    fireEvent.click(screen.getByText('Save title'));
    await waitFor(() =>
      expect(commands[1]).toEqual([
        'tasks/orch-alpha',
        { title: 'New title', operation_id: expect.any(String) },
      ]),
    );
    expect(field.textContent).toBe('draft');
  });

  it.each([
    [{ outcome: 'completed' }, undefined],
    [{ outcome: 'stopped', stopped_by: 'user' }, undefined],
    [{ error: 'Continuity lost' }, 'Failed'],
    [{}, undefined],
  ] as const)('shows a released chat with %o cleanly', async (result, label) => {
    const chat = { ...ready, status: 'released', can_send: true, can_open: true, ...result };
    peer((path) => (path === 'tasks/orch-alpha' ? Response.json({ ...managed, chat }) : undefined));
    browse('/tasks/orch-alpha');
    await connect();
    await screen.findByLabelText('Instruction');
    if (label)
      expect(
        await screen.findByText(label, { selector: '.sf-task-meta > .sf-meta-state:first-child' }),
      ).toBeVisible();
    else {
      expect(screen.queryByText('Completed')).toBeNull();
      expect(screen.queryByText('Idle')).toBeNull();
    }
    expect(screen.queryByRole('button', { name: 'Resume chat' })).toBeNull();
  });

  // Sidebar cards omit the profile even when an untitled chat still needs it in the header.
  it('marks a stopped chat and limits flat card context to its project', async () => {
    // Arrange an untitled stopped chat whose profile matches the stored title.
    const card = { ...managed.task, title: 'Plan', status: 'finished', outcome: 'stopped' };
    peer((path) =>
      path.startsWith('tasks?')
        ? Response.json({ ...page, tasks: [{ group_key: 'feed', task: card }] })
        : path === 'tasks/orch-alpha'
          ? Response.json({
              ...managed,
              task: card,
              chat: { ...ready, status: 'released', outcome: 'stopped' },
            })
          : undefined,
    );
    // Act by opening the stopped chat.
    browse('/tasks/orch-alpha');
    await connect();
    const sidebar = screen.getByRole('complementary', { name: 'Chats' });
    const findCard = () =>
      within(sidebar).findByRole('button', { name: /New chat.*Stopped|Stopped.*New chat/ });

    // Assert grouped cards don't repeat the project or profile.
    const grouped = await findCard();
    expect(grouped).not.toHaveTextContent('Plan');
    expect(grouped).not.toHaveTextContent(card.project.name);

    // Act by switching to the flat list.
    await chooseOption('Grouping', 'Recent first');

    // Assert flat cards retain the project, while the profile stays in the open chat.
    const item = await findCard();
    expect(await within(item).findByText(card.project.name)).toBeVisible();
    expect(item).not.toHaveTextContent('Plan');
    const icon = await within(item).findByRole('img', { name: 'Stopped' });
    expect(icon).toHaveAttribute('data-call-state', 'stopped');
    const header = screen.getByRole('main').querySelector('header') as HTMLElement;
    expect(header).toHaveTextContent('Plan');
    expect(within(header).queryByText('Stopped', { selector: ':not(title)' })).toBeNull();
    expect(within(header).getByRole('img', { name: 'Stopped' })).toHaveAttribute(
      'data-call-state',
      'stopped',
    );
  });

  // List reload and archive navigation do not depend on selected chat details.
  it('preserves stopped badges across reload and archive until work resumes', async () => {
    // Arrange a stopped chat and an archived chat, both with recorded outcomes.
    const stopped = { ...managed.task, title: 'Stopped task', outcome: 'stopped' };
    const archived = { ...stopped, id: 'archived-task', title: 'Archived task', archived: true };
    let status = 'finished';
    let activeCount = 0;
    peer((path) => {
      if (!path.startsWith('tasks?')) return;
      const inArchive = new URLSearchParams(path.split('?')[1]).get('archived') === 'true';
      return Response.json({
        ...page,
        archived_count: 1,
        tasks: [
          {
            group_key: 'feed',
            task: inArchive
              ? { ...archived, status: 'finished' }
              : { ...stopped, status, active_count: activeCount },
          },
        ],
      });
    });
    const sidebar = () => within(screen.getByRole('complementary', { name: 'Chats' }));
    const badge = async (name: RegExp, label: string) =>
      within(
        await sidebar().findByRole('button', {
          name: new RegExp(`^(?!Actions for ).*${name.source}`),
        }),
      ).findByRole('img', { name: label });

    // Act and assert: both a cold list and a reloaded list show the unselected stop.
    const first = browse();
    expect(await badge(/Stopped task/, 'Stopped')).toBeVisible();
    first.unmount();
    browse();
    expect(await badge(/Stopped task/, 'Stopped')).toBeVisible();

    // Act and assert: archive uses the same summary field.
    fireEvent.click(sidebar().getByRole('button', { name: /Archive 1/ }));
    expect(await badge(/Archived task/, 'Stopped')).toBeVisible();

    // Act and assert: active work and failure override a retained stop outcome.
    status = 'working';
    activeCount = 1;
    fireEvent.click(sidebar().getByRole('button', { name: 'Back to chats' }));
    await waitFor(async () =>
      expect(await badge(/Stopped task/, 'working')).toHaveAttribute('data-call-state', 'pending'),
    );
    status = 'failed';
    activeCount = 0;
    fireEvent.click(sidebar().getByRole('button', { name: /Archive 1/ }));
    await badge(/Archived task/, 'Stopped');
    fireEvent.click(sidebar().getByRole('button', { name: 'Back to chats' }));
    expect(await badge(/Stopped task/, 'failed')).toHaveAttribute('data-call-state', 'failed');
  });

  it('offers the retained catalog and sends directly from a released chat without running live-only commands', async () => {
    const sent: Record<string, string>[] = [];
    const controls = {
      models: [{ model: 'Vision', thinking: ['high', 'low'] }],
      effective: { model: 'Vision', thinking: 'high' },
      can_select_workflow: true,
      paused: true,
      can_resume: true,
      images: { media_types: ['image/png'] },
      commands: [
        { name: '/explain', source: 'peer' },
        { name: '/skill:review', kind: 'prompt_bound' },
      ],
      capability_revision: 2,
      queue: [{ id: 2, revision: 6, text: 'Queued', images: [] }],
      can_queue: false,
    };
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: { ...ready, status: 'released', can_open: true, controls },
        });
      if (path === 'tasks/orch-alpha/messages') {
        sent.push(body);
        return Response.json({
          operation_id: body.operation_id,
          kind: 'send',
          task_id: task.id,
          disposition: 'completed',
          delivery: 'acknowledged',
        });
      }
    });
    browse('/tasks/orch-alpha');
    const field = await screen.findByLabelText('Instruction');
    await connect();
    typeText(field, '/explain details');
    expect(screen.getByRole('button', { name: /Run command/ })).toBeDisabled();
    expect(screen.getByLabelText('Model')).toBeEnabled();
    expect(screen.getByLabelText('Thinking')).toBeEnabled();
    expect(screen.getByLabelText('Attach images')).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Resume queue' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Choose workflow' })).toBeEnabled();
    expect(screen.queryByText('Resume chat')).toBeNull();
    // Act: type an advertised skill while the catalog has no live handle.
    typeText(field, '/skill:review details');
    // Assert Send submits the retained binding without a separate open action.
    expect(screen.queryByRole('button', { name: /Reopen chat/ })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /Send/ }));
    await waitFor(() =>
      expect(sent).toMatchObject([
        {
          text: '/skill:review details',
          binding: { token: '/skill:review', kind: 'prompt_bound' },
        },
      ]),
    );
    // Act with ordinary text on the same released snapshot.
    typeText(field, 'continue');
    const send = screen.getByRole('button', { name: /Send/ });
    expect(send).toBeEnabled();
    fireEvent.click(send);
    await waitFor(() => expect(sent).toMatchObject([{}, { text: 'continue' }]));
  });
});
