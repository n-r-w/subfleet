import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { browse, page, StubEventSource, task } from '../test/shell';
import { activity, chooseOption, connect, managed, peer, ready, typeText } from '../test/workbench';

describe('Managed workbench', () => {
  it('filters recent paths, selects in place and browses from the selected project', async () => {
    const directories = Array.from({ length: 100 }, (_, i) => `/work/${i}/project`);
    peer((path) => {
      if (path === 'launch-options')
        return Response.json({
          directories,
          configurations: ['One', 'Two', 'Three', 'Four', 'Five'],
          workflows: [],
          revision: 'r',
        });
      if (path.startsWith('tasks?')) return Response.json({ ...page, home_path: '/work' });
      if (path.startsWith('directories'))
        return Response.json({
          path: new URLSearchParams(path.split('?')[1]).get('path'),
          home_path: '/work',
          entries: [],
        });
    });
    localStorage.setItem('subfleet:last-orchestrator', 'Five');
    browse();
    await connect();
    fireEvent.click(screen.getByLabelText('New chat'));
    const filter = await screen.findByLabelText('Filter recent projects');
    expect(screen.getByRole('combobox', { name: 'Orchestrator' })).toBeEnabled();
    await waitFor(() => expect(screen.getByTitle('Five')).toBeVisible());
    expect(screen.queryByLabelText('Show hidden')).toBeNull();
    expect(screen.queryByLabelText('Workflow')).toBeNull();
    fireEvent.change(filter, { target: { value: 'WORK/78/' } });
    expect(screen.getAllByRole('button', { name: /^\/work/ })).toHaveLength(1);
    const recent = screen.getByRole('button', { name: '/work/78/project' });
    expect(recent.querySelector('[data-entity="project"]')).toBeVisible();
    fireEvent.click(recent);
    expect(filter).toBeVisible();
    expect(screen.getByText('Selected: ~/78/project')).toBeVisible();
    expect(screen.getByText('Start chat').closest('button')).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: 'Browse' }));
    const input = screen.getByLabelText('Workspace path');
    expect(input).toHaveValue('~/78/project');
    expect(screen.queryByText(/^Selected:/)).toBeNull();
    expect(await screen.findByText('No subfolders')).toBeVisible();
    fireEvent.change(input, { target: { value: '~/78/other' } });
    fireEvent.keyDown(input, { key: 'Enter', keyCode: 13 });
    await waitFor(() => expect(input).toHaveAttribute('title', '/work/78/other'));
  });

  it('browses host folders and resolves once per click, retaining choices on rejection', async () => {
    const launches: Record<string, string>[] = [];
    const resolved: string[] = [];
    let revision = 'r';
    peer((path, body) => {
      if (path === 'launch-options')
        return Response.json({
          configurations: ['Review', 'Plan'],
          workflows: ['audit'],
          directories: ['/alias'],
          revision,
        });
      if (path.startsWith('directories')) {
        const query = new URLSearchParams(path.split('?')[1]);
        const cwd = query.get('path') ?? '/home';
        return Response.json({
          path: cwd === '/left/alias/..' ? '/right' : cwd,
          parent_path: '/home',
          entries: [
            { name: 'Project', path: '/home/Project', is_git: true },
            ...(query.get('show_hidden') === 'true'
              ? [{ name: '.hidden', path: '/home/.hidden' }]
              : []),
          ],
        });
      }
      if (path === 'workspace-resolution') {
        resolved.push(body.cwd ?? '');
        if (body.cwd === '/stale') {
          revision = 'next';
          return Response.json({ field: 'revision', error: 'Catalog changed' }, { status: 409 });
        }
        if (body.cwd === '/bad')
          return Response.json(
            { field: 'cwd', error: 'missing directory', recovery: 'Choose another directory' },
            { status: 400 },
          );
        return Response.json({ ...body, physical_cwd: '/actual', workflows: ['audit'] });
      }
      if (path === 'tasks') {
        launches.push(body);
        return Response.json(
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
    fireEvent.click(screen.getByRole('button', { name: 'New chat' }));
    expect(await screen.findByRole('button', { name: 'Review' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Browse' }));
    const input = screen.getByLabelText('Workspace path');
    await waitFor(() => expect(input).toHaveValue('/home'));
    expect(screen.queryByText('.hidden')).toBeNull();
    fireEvent.click(screen.getByLabelText('Show hidden'));
    await screen.findByText('.hidden');
    fireEvent.click(screen.getByRole('button', { name: /Project.*git/ }));
    expect(input).toHaveValue('/home/Project');
    await waitFor(() => expect(screen.getByLabelText('Up one folder')).toBeEnabled());
    fireEvent.click(screen.getByLabelText('Up one folder'));
    expect(input).toHaveValue('/home');
    await chooseOption('Workflow', 'audit');
    fireEvent.click(screen.getByText('Cancel'));
    fireEvent.click(await screen.findByRole('button', { name: 'New chat' }));
    await waitFor(() => expect(screen.getByText('Workflow: None')).toBeVisible());
    fireEvent.click(screen.getByRole('button', { name: 'Plan' }));
    await chooseOption('Workflow', 'audit');
    fireEvent.click(screen.getByRole('button', { name: 'Browse' }));
    for (const [value, message] of [
      ['/bad', 'missing directory'],
      ['/stale', 'Catalog changed'],
    ] as const) {
      fireEvent.change(screen.getByLabelText('Workspace path'), { target: { value } });
      fireEvent.click(screen.getByText('Start chat'));
      await screen.findByText(new RegExp(message));
      expect(screen.getByLabelText('Workspace path')).toHaveValue(value);
      expect(screen.getByRole('button', { name: 'Plan' })).toHaveAttribute('aria-pressed', 'true');
      expect(screen.getByText('audit', { selector: '.ant-select-content' })).toBeVisible();
      expect(launches).toHaveLength(0);
    }
    fireEvent.click(screen.getByRole('button', { name: /Recent/ }));
    fireEvent.click(screen.getByRole('button', { name: /alias/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Browse' }));
    const path = screen.getByLabelText('Workspace path');
    await waitFor(() => expect(path).toHaveValue('/alias'));
    fireEvent.change(path, { target: { value: '/left/alias/..' } });
    fireEvent.keyDown(path, { key: 'Enter', keyCode: 13 });
    const start = screen.getByRole('button', { name: 'Start chat' });
    expect(start).toBeDisabled();
    await waitFor(() => expect(path).toHaveValue('/right'));
    fireEvent.click(start);
    expect(await screen.findByLabelText('Instruction')).toBeVisible();
    expect(resolved).toEqual(['/bad', '/stale', '/right']);
    expect(localStorage.getItem('subfleet:last-orchestrator')).toBe('Plan');
    expect(launches).toEqual([
      {
        operation_id: expect.any(String),
        cwd: '/right',
        physical_cwd: '/actual',
        revision: 'next',
        configuration: 'Plan',
        workflow: 'audit',
      },
    ]);
  });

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
