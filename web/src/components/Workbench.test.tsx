import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { browse, PRIOR_DAY_ISO, page, StubEventSource, task, wheelEarlier } from '../test/shell';
import { chooseOption, connect, managed, peer, ready, typeText } from '../test/workbench';

vi.mock('@pierre/diffs/react', () => {
  throw new Error('Diff chunk unavailable');
});

describe('Managed workbench', () => {
  const activity = (
    cursor: number,
    kind: string,
    text: string,
    delta = false,
    attempt = 1,
    item = 'reply',
  ) => ({
    cursor,
    kind,
    created_at: PRIOR_DAY_ISO,
    chat: { attempt_id: attempt, item_id: item, text, delta },
  });
  // A leaf requires confirmation; retained stop feedback survives an unconfirmed parent read.
  it('stops only a managed leaf, recovers a lost reply and exposes retained work for explicit retry', async () => {
    // Arrange a leaf with a lost first response.
    const posts: Record<string, string>[] = [];
    const session = {
      id: 'sf-1',
      root_orchestrator_id: task.id,
      agent: 'Lead',
      status: 'running',
      transcript_cursor: 0,
      created_at: PRIOR_DAY_ISO,
      latest_activity_at: PRIOR_DAY_ISO,
    };
    const sibling = { ...session, id: 'sf-2', agent: 'Sibling' };
    const member = {
      id: session.id,
      name: 'Lead',
      attempt_id: 1,
      disposition: 'stopping',
      retained: false,
    };
    let failed = false;
    let parentUnavailable = false;
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return parentUnavailable
          ? Response.json({ error: 'Parent temporarily unavailable' }, { status: 503 })
          : Response.json({ ...managed, sessions: [session, sibling] });
      if (!path)
        return Response.json({
          cursor: 0,
          has_before: false,
          has_after: false,
          session,
          history: [],
          last_event_seq: 1,
          subagent_roles: {},
        });
      if (path === 'tasks/orch-alpha/stop-scope?session_id=sf-2')
        return Response.json({
          name: 'Sibling',
          available: false,
          descendants: 0,
          scope_token: 'sibling',
          operations: [],
        });
      if (path === 'tasks/orch-alpha/stop-scope?session_id=sf-1')
        return Response.json({
          name: 'Lead',
          available: posts.length < 2,
          descendants: 0,
          scope_token: 'leaf',
          stopping: posts.length === 1 && !failed,
          operations: posts.length === 1 ? [posts[0]?.operation_id] : [],
        });
      if (path === 'stops') {
        posts.push(body);
        if (posts.length === 1) throw Error('lost');
        return Response.json({
          task_id: task.id,
          kind: 'stop',
          operation_id: body.operation_id,
          disposition: 'completed',
          members: [{ ...member, disposition: 'stopped', stopped_by: 'user' }],
        });
      }
      if (path === `operations/${posts[0]?.operation_id}`)
        return Response.json({
          task_id: task.id,
          kind: 'stop',
          operation_id: posts[0]?.operation_id,
          disposition: failed ? 'failed' : 'stopping',
          members: [
            failed
              ? { ...member, disposition: 'failed', error: 'interrupt refused', retained: true }
              : member,
          ],
        });
    });
    const peerFetch = globalThis.fetch;
    globalThis.fetch = async (input, init) =>
      String(input).endsWith('/sessions/sf-2')
        ? Response.json({
            cursor: 0,
            has_before: false,
            has_after: false,
            session: sibling,
            history: [],
            last_event_seq: 1,
            subagent_roles: {},
          })
        : peerFetch(input, init);
    const path = '/tasks/orch-alpha/sessions/sf-1';
    const first = browse(path);
    await within(screen.getByLabelText('Session detail')).findByText('Lead', {
      selector: 'strong',
    });
    await connect();
    const pane = within(screen.getByLabelText('Session detail'));
    // Assert the header starts with Back and keeps Stop on the trailing edge.
    const button = await pane.findByRole('button', { name: 'Stop' });
    const back = pane.getByRole('button', { name: 'Back' });
    expect(back).toAppearBefore(button);
    expect(back).toHaveAttribute('title', 'Back');
    expect(button).toHaveAttribute('title', 'Stop');
    await waitFor(() => expect(button).toBeEnabled());
    // Act: open and dismiss confirmation by keyboard without interrupting the leaf.
    fireEvent.click(button);
    const cancel = await screen.findByRole('button', { name: 'Cancel' });
    await waitFor(() => expect(cancel).toHaveFocus());
    fireEvent.keyDown(cancel, { key: 'Escape' });
    expect(button).toHaveFocus();
    expect(posts).toHaveLength(0);
    // Act: leave an open confirmation by selecting a sibling from Activity.
    fireEvent.click(button);
    await screen.findByRole('tooltip');
    const inspector = within(screen.getByRole('complementary', { name: 'Activity' }));
    fireEvent.click(await inspector.findByRole('button', { name: /Sibling/ }));
    // Assert the sibling does not inherit the previous confirmation or submit any stop.
    await pane.findByText('Sibling', { selector: 'strong' });
    expect(screen.queryByRole('tooltip')).toBeNull();
    expect(posts).toHaveLength(0);

    // Act: return to the leaf and explicitly confirm its stop.
    fireEvent.click(inspector.getByRole('button', { name: /Lead/ }));
    const returnedStop = await pane.findByRole('button', { name: 'Stop' });
    expect(screen.queryByRole('tooltip')).toBeNull();
    fireEvent.click(returnedStop);
    fireEvent.click(
      within(await screen.findByRole('tooltip')).getByRole('button', { name: 'Stop' }),
    );
    // Assert the submission is scoped to the leaf.
    expect(await pane.findByRole('button', { name: 'Stopping…' })).toBeDisabled();
    await waitFor(() =>
      expect(posts).toEqual([
        {
          operation_id: expect.any(String),
          task_id: task.id,
          session_id: 'sf-1',
          scope_token: 'leaf',
        },
      ]),
    );
    // Act: remount the page after the stop request is refused.
    first.unmount();
    failed = true;
    browse(path);
    await within(screen.getByLabelText('Session detail')).findByText('Lead', {
      selector: 'strong',
    });
    await connect();
    // Assert the persisted refusal remains visible without resubmitting.
    const restored = within(screen.getByLabelText('Session detail'));
    expect(await restored.findByText(/interrupt refused/)).toHaveTextContent(
      /Lead.*still be running/i,
    );
    expect(posts).toHaveLength(1);

    // Act: lose confirmation of the already mounted parent chat.
    parentUnavailable = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    await screen.findByText('Parent temporarily unavailable');
    // Assert the retained warning remains visible but cannot authorize another stop.
    expect(restored.getByText(/may still be running/)).toBeVisible();
    const retry = restored.getByRole('button', { name: 'Retry stop' });
    expect(retry).toBeDisabled();
    fireEvent.click(retry);
    expect(screen.queryByRole('tooltip')).toBeNull();
    expect(posts).toHaveLength(1);

    // Act: switch sessions with the parent still unconfirmed.
    const restoredInspector = within(screen.getByRole('complementary', { name: 'Activity' }));
    fireEvent.click(restoredInspector.getByRole('button', { name: /Sibling/ }));
    // Assert the sibling does not inherit the retained warning.
    await restored.findByText('Sibling', { selector: 'strong' });
    expect(restored.queryByText(/may still be running/)).toBeNull();

    // Act: recover the parent snapshot and return to the original leaf to retry explicitly.
    parentUnavailable = false;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    fireEvent.click(restoredInspector.getByRole('button', { name: /Lead/ }));
    const recoveredRetry = await restored.findByRole('button', { name: 'Retry stop' });
    await waitFor(() => expect(recoveredRetry).toBeEnabled());
    fireEvent.click(recoveredRetry);
    fireEvent.click(
      within(await screen.findByRole('tooltip')).getByRole('button', { name: 'Stop' }),
    );
    // Assert the retry creates a fresh operation and the final feedback stays below the header.
    const feedback = await restored.findByText(/ · Stopped$/);
    expect(feedback.closest('.sf-stop-status')?.previousElementSibling).toHaveClass(
      'sf-detail-head',
    );
    await waitFor(() => expect(restored.queryByRole('button', { name: /^Stop/ })).toBeNull());
    expect(posts).toHaveLength(2);
    expect(posts[1]?.operation_id).not.toEqual(posts[0]?.operation_id);
  });

  // A completed parent can still have an interruptible branch.
  it('keeps Back focused through loading and reviews active descendants before stopping', async () => {
    // Arrange an idle parent with one active descendant.
    const posts: string[] = [];
    peer((path) => {
      if (!path)
        return Response.json({
          cursor: 0,
          has_before: false,
          has_after: false,
          session: {
            id: 'sf-1',
            root_orchestrator_id: task.id,
            agent: 'Lead',
            status: 'idle',
            outcome: 'completed',
            transcript_cursor: 0,
            created_at: PRIOR_DAY_ISO,
            latest_activity_at: PRIOR_DAY_ISO,
          },
          history: [],
          last_event_seq: 1,
          subagent_roles: {},
        });
      if (path === 'tasks/orch-alpha/stop-scope?session_id=sf-1')
        return Response.json({
          name: 'Lead',
          available: true,
          descendants: 1,
          scope_token: 'branch',
          stopping: false,
          operations: [],
        });
      if (path === 'stops') posts.push(path);
    });
    browse('/tasks/orch-alpha/sessions/sf-1');
    const pane = within(screen.getByLabelText('Session detail'));
    const back = pane.getByRole('button', { name: 'Back' });
    back.focus();
    // Act: load the session while Back has focus.
    await connect();
    const stop = await pane.findByRole('button', { name: 'Stop' });

    // Assert navigation stays focused as the scope becomes available.
    expect(back).toHaveFocus();
    expect(pane.getByRole('img', { name: 'Subagent: succeeded' })).toHaveAttribute(
      'data-call-state',
      'succeeded',
    );
    expect(pane.queryByText('completed')).toBeNull();
    // Act: request a stop on the idle parent.
    fireEvent.click(stop);
    // Assert descendants require review before submission.
    await waitFor(() => expect(screen.getByRole('dialog')).toBeVisible());
    expect(posts).toHaveLength(0);

    // Act: cancel the review and return to the chat.
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    fireEvent.click(back);
    // Assert no interruption was submitted.
    await waitFor(() => expect(screen.queryByLabelText('Session detail')).toBeNull());
    expect(posts).toHaveLength(0);
  });

  // A known interruption occupies its header slot before the detailed stop scope arrives.
  it('follows an existing stop to settlement without replay and marks the chat as stopped', async () => {
    // Arrange a working stop receipt and hold the initial scope read.
    let releaseScope!: () => void;
    const initialScope = new Promise<void>((resolve) => {
      releaseScope = resolve;
    });
    let finished = false;
    let cleaned = false;
    let restarted = false;
    const posts: string[] = [];
    peer((path, body) => {
      if (body.operation_id) posts.push(path);
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: restarted
            ? { ...ready, status: 'working', epoch: 2, attempt_id: 2 }
            : finished
              ? {
                  ...ready,
                  status: 'released',
                  outcome: 'stopped',
                  stopped_by: 'user',
                  stopping: !cleaned,
                }
              : { ...ready, stopping: true },
        });
      if (path.endsWith('/stop-scope'))
        return initialScope.then(() =>
          Response.json({
            name: task.title,
            available: restarted || !cleaned,
            descendants: cleaned ? 0 : finished ? 1 : 2,
            scope_token: 'scope',
            stopping: !finished,
            operations: cleaned ? [] : ['existing'],
          }),
        );
      if (path === 'operations/existing')
        return Response.json({
          task_id: task.id,
          operation_id: 'existing',
          kind: 'stop',
          disposition: finished ? 'failed' : 'stopping',
          members: [
            {
              id: 'sf-failed',
              name: 'Lead',
              disposition: 'failed',
              error: 'cannot cancel',
              retained: !cleaned,
            },
            {
              id: 'sf-two',
              name: 'Review',
              disposition: finished ? 'completed' : 'stopping',
              retained: false,
            },
          ],
        });
    });
    browse('/tasks/orch-alpha');
    await screen.findByLabelText('Instruction');
    await connect();
    // Assert a fixed, disabled stop slot even while scope loading is blocked.
    const stopping = await screen.findByRole('button', { name: 'Stopping…' });
    expect(stopping).toBeDisabled();
    expect(stopping).toHaveAttribute('title', 'Stopping…');
    // Act: complete the scope read and let the existing receipt settle.
    releaseScope();
    await screen.findByText(/Review.*stopping/);
    finished = true;
    await screen.findByText(/Review.*completed/, {}, { timeout: 3000 });
    expect(screen.queryByText(/\bstopped\s+by\b/i)).toBeNull();
    const header = screen.getByRole('main').querySelector('header') as HTMLElement;
    expect(within(header).getByRole('img', { name: 'Stopped' })).toBeVisible();
    expect(screen.queryByText('released')).toBeNull();
    const retry = await screen.findByRole('button', { name: 'Retry stop' });
    expect(retry).toBeEnabled();
    fireEvent.click(retry);
    expect(await screen.findByRole('button', { name: 'Stop chat' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Review subagent Lead' })).toBeEnabled();
    expect(screen.getByText(/cannot cancel/)).toHaveTextContent('still be running');
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));

    // Another tab cleaned up the resource. The original failure is still historical fact.
    cleaned = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    await waitFor(() =>
      expect(screen.getByText(/cannot cancel/)).not.toHaveTextContent('still be running'),
    );
    expect(posts).toHaveLength(0);
    restarted = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    expect(await screen.findByRole('button', { name: 'Stop' })).toBeEnabled();
    expect(screen.queryByText(/cannot cancel/)).toBeNull();
  });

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

  // An unavailable diff renderer does not remove navigation or the rest of the Workbench.
  it('contains a rejected lazy diff and keeps Back usable', async () => {
    // Arrange a text file with a hunk so opening it loads the rejected module.
    const file = { path: 'src/Header.tsx', worktree: { status: 'M' }, index: {}, preview: 'text' };
    peer((path) => {
      if (path === 'tasks/orch-alpha/changes')
        return Response.json({ root: '/actual', branch: 'main', files: [file], workspaces: [] });
      if (path.startsWith('tasks/orch-alpha/diff?'))
        return Response.json({
          file,
          worktree: '--- a/src/Header.tsx\n+++ b/src/Header.tsx\n@@ -1 +1 @@\n-old\n+new',
        });
    });
    browse('/tasks/orch-alpha');

    // Act by opening the hunk from the workbench inspector.
    fireEvent.click(await screen.findByRole('button', { name: 'Changes' }));
    fireEvent.click(await screen.findByRole('button', { name: /Header\.tsx/ }));

    // Assert the failure is inline with a recovery action and Back still works.
    const diff = within(await screen.findByRole('region', { name: 'Diff' }));
    expect(await diff.findByText('The diff preview could not be loaded.')).toBeVisible();
    expect(diff.getByRole('button', { name: 'Reload page' })).toBeVisible();
    expect(diff.getByText('Header.tsx')).toBeVisible();
    fireEvent.click(diff.getByRole('button', { name: 'Back' }));
    expect(screen.queryByRole('region', { name: 'Diff' })).toBeNull();
    expect(screen.getByRole('button', { name: /Header\.tsx/ })).toBeVisible();
    expect(screen.getByLabelText('Instruction')).toBeVisible();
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
    typeText(field, '/workflow');
    expect(screen.getByRole('button', { name: /Choose workflow/ })).toBeEnabled();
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

  it('merges a tool result into its own call without losing arguments or grouping a different attempt', async () => {
    const timeline = ['tool_call', 'tool_result', 'tool_call'].map((kind, i) => {
      const row = activity(
        i + 1,
        kind,
        i === 1 ? 'file contents' : '',
        false,
        i === 2 ? 2 : 1,
        kind,
      );
      return {
        ...row,
        chat: {
          ...row.chat,
          tool: 'Read',
          tool_id: 't',
          tool_args: i === 0 ? { file: 'a.ts' } : undefined,
        },
      };
    });
    peer((path) =>
      path === 'tasks/orch-alpha' ? Response.json({ ...managed, timeline }) : undefined,
    );
    browse('/tasks/orch-alpha');
    await connect();
    const rows = await screen.findAllByText('Read');
    expect(rows).toHaveLength(2);
    const step = screen.getByText('file contents').closest('details');
    expect(step).toContainElement(rows[0] as HTMLElement);
    fireEvent.click(rows[0]?.closest('summary') as HTMLElement);
    expect(step).toHaveAttribute('open');
    await waitFor(() => expect(screen.getByText(/a\.ts/)).toBeVisible());
    expect(screen.getByText('file contents')).toBeVisible();
  });
  it('omits empty thoughts but keeps later content and diagnostics in the history', async () => {
    // Arrange blank snapshots, a streamed thought, and a diagnostic without text.
    const failure = activity(6, 'thinking', '', false, 1, 'failure');
    const timeline = [
      activity(1, 'thinking', '', false, 1, 'empty'),
      activity(2, 'thinking', '  \n', false, 1, 'blank'),
      activity(3, 'thinking', '', true, 1, 'stream'),
      activity(4, 'thinking', 'Reading files', true, 1, 'stream'),
      activity(5, 'thinking', ' ', true, 1, 'stream'),
      { ...failure, chat: { ...failure.chat, error: 'Unavailable' } },
      activity(7, 'thinking', 'Draft', true, 1, 'cleared'),
      activity(8, 'thinking', '', false, 1, 'cleared'),
    ];
    peer((path) =>
      path === 'tasks/orch-alpha' ? Response.json({ ...managed, timeline }) : undefined,
    );

    // Act by opening the managed task.
    browse('/tasks/orch-alpha');
    await connect();

    // Assert that only meaningful entries occupy virtual rows.
    const thought = await screen.findByText('Reading files', {
      selector: 'summary .sf-step-preview',
    });
    expect(thought.closest('.sf-history')?.querySelectorAll('article[data-anchor]')).toHaveLength(
      2,
    );
    expect(screen.getByText('Unavailable')).toBeInTheDocument();
  });
  it('renders all thoughts consistently as collapsible rows', async () => {
    // Arrange both short single-line and multi-line thinking entries.
    const timeline = [
      activity(1, 'thinking', 'Check the UI', false, 1, 'first'),
      activity(2, 'thinking', 'Read files\nCheck usage', false, 1, 'second'),
    ];
    peer((path) =>
      path === 'tasks/orch-alpha' ? Response.json({ ...managed, timeline }) : undefined,
    );

    // Act by opening the managed task and expanding both thoughts.
    browse('/tasks/orch-alpha');
    await connect();
    fireEvent.click(await screen.findByRole('button', { name: /2 thoughts/ }));
    const shortSummary = await screen.findByText('Check the UI', {
      selector: 'summary .sf-step-preview',
    });
    await waitFor(() => expect(shortSummary).toBeVisible());
    expect(shortSummary.closest('details')).not.toBeNull();
    fireEvent.click(shortSummary.closest('summary') as HTMLElement);
    expect(screen.getByText('Check the UI', { selector: 'pre' })).toBeVisible();

    // Assert multi-line thinking also expands from its single-line summary.
    const multiSummary = screen.getByText(/Read files/, { selector: 'summary .sf-step-preview' });
    fireEvent.click(multiSummary.closest('summary') as HTMLElement);
    expect(screen.getByText(/Check usage/, { selector: 'pre' })).toBeVisible();
  });
  it('does not guess which message was interrupted from a separate terminal event', async () => {
    // Arrange progress followed by a tool, a failed stream, and a successful turn.
    const timeline = [
      activity(1, 'text', 'Checking files', true, 1, 'update'),
      activity(2, 'tool_call', 'Read', false, 1, 'read'),
      { ...activity(3, 'turn_finished', '', false, 1, ''), outcome: 'stopped' },
      activity(4, 'text', 'Running tests', true, 2, 'progress'),
      activity(5, 'text', 'Test results so far', true, 2, 'result'),
      { ...activity(6, 'turn_finished', '', false, 2, ''), outcome: 'failed' },
      activity(7, 'text', 'Trying again', true, 3, 'progress'),
      { ...activity(8, 'turn_finished', 'Done', false, 3), outcome: 'completed' },
    ];
    peer((path) =>
      path === 'tasks/orch-alpha' ? Response.json({ ...managed, timeline }) : undefined,
    );

    // Act by opening history after settlement.
    browse('/tasks/orch-alpha');
    await connect();

    // Assert that no progress message inherited a terminal failure.
    await waitFor(() => expect(screen.getByText('Done')).toBeVisible());
    expect(screen.getByText('Test results so far')).toBeVisible();
    expect(screen.queryByText('Partial')).toBeNull();
  });

  // Verifies user prompts render only delivery-exception badges with semantic states while replies mark partial states.
  it('shows exceptional delivery and answer states without routine or in-flight prompt badges', async () => {
    // Arrange ongoing text, prompt deliveries (including dispatching and steered), and terminal replies.
    const timeline = [
      ...[
        undefined,
        'preparing',
        'dispatching',
        'canceled',
        'refused',
        'uncertain',
        'acknowledged',
      ].map((delivery, index) => {
        const row = activity(
          index + 1,
          'input_sent',
          `Request ${index}`,
          false,
          index + 1,
          'instruction',
        );
        return { ...row, chat: { ...row.chat, delivery } };
      }),
      activity(8, 'turn_steered', 'Correction', false, 8),
      activity(9, 'text', 'In progress', false, 9),
      activity(10, 'text', 'Interrupted draft', true, 9, 'draft'),
      {
        ...activity(11, 'turn_finished', '', false, 9, ''),
        chat: { attempt_id: 9, item_id: '', interrupted_answer_id: 'draft' },
        outcome: 'stopped',
      },
      ...['failed', 'stopped', 'completed'].map((outcome, index) => ({
        ...activity(index + 12, 'turn_finished', `Reply ${index}`, false, index + 10),
        outcome,
      })),
    ];
    peer((path) =>
      path === 'tasks/orch-alpha' ? Response.json({ ...managed, timeline }) : undefined,
    );
    // Act by opening the task.
    browse('/tasks/orch-alpha');
    await connect();

    // Assert that only the stopped and failed replies are partial, and prompt bubbles show only failure badges.
    await waitFor(() => expect(screen.getByText('Reply 2')).toBeVisible());
    expect(
      screen.getAllByText('Partial').map((badge) => badge.closest('article')?.textContent),
    ).toEqual([
      expect.stringContaining('Interrupted draft'),
      expect.stringContaining('Reply 0'),
      expect.stringContaining('Reply 1'),
    ]);
    for (const state of ['Canceled', 'Not delivered', 'Delivery uncertain', 'failed'])
      expect(screen.getByText(state)).toBeVisible();
    expect(screen.getByText('Not delivered')).toHaveAttribute('data-state', 'failed');
    expect(screen.getByText('Delivery uncertain')).toHaveAttribute('data-state', 'uncertain');
    expect(screen.getByText('Canceled')).not.toHaveAttribute('data-state');
    for (const omitted of ['Pending', 'Sending', 'Steered'])
      expect(screen.queryByText(omitted)).toBeNull();
    expect(
      within(screen.getByText('Reply 1').closest('article') as HTMLElement).getByText('Stopped'),
    ).toBeVisible();
    expect(screen.getByText('Request 6')).toBeVisible();
    expect(screen.getByText('Correction')).toBeVisible();
    expect(screen.queryByText('Accepted')).toBeNull();
    expect(screen.queryByText('completed')).toBeNull();
  });

  // Verifies header Stop and /stop stay unavailable during content-free startup while still covering active descendants and turns.
  it('omits header Stop during content-free startup but stops active turns and descendants', async () => {
    // Arrange a starting managed chat with a stop-scope endpoint reporting availability.
    let status = 'starting';
    let descendants = 0;
    let scopeCalls = 0;
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...ready,
            status,
            can_send: status === 'ready',
            attempt_id: status === 'working' ? 2 : 1,
            outcome: status === 'working' ? undefined : 'completed',
          },
        });
      if (path.endsWith('/stop-scope')) {
        scopeCalls++;
        return Response.json({
          available: status !== 'ready',
          descendants,
          scope_token: status,
          operations: [],
        });
      }
    });
    const refresh = () =>
      act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));

    // Act by opening the starting chat and checking /stop before any descendants exist.
    browse('/tasks/orch-alpha');
    const field = await screen.findByLabelText('Instruction');
    await connect();
    expect(await screen.findByText('Preparing Plan…')).toBeVisible();
    await waitFor(() => expect(scopeCalls).toBeGreaterThan(0));

    // Assert neither Cancel nor Stop appears in the header and /stop stays disabled.
    expect(screen.queryByRole('button', { name: /^(Cancel|Stop)$/ })).toBeNull();
    typeText(field, '/stop');
    expect(screen.getByRole('button', { name: /Stop/ })).toBeDisabled();
    typeText(field, '');

    // Act by exposing an active descendant while the chat is still starting.
    descendants = 1;
    refresh();

    // Assert Stop appears for the active descendant and opens the confirmation modal.
    fireEvent.click(await screen.findByRole('button', { name: 'Stop' }));
    fireEvent.click(within(await screen.findByRole('dialog')).getByText('Cancel'));

    // Act by transitioning to ready with no active descendants.
    descendants = 0;
    status = 'ready';
    refresh();

    // Assert header Stop disappears once nothing is active.
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: /^(Cancel|Stop)$/ })).toBeNull(),
    );
    expect(screen.queryByText('Starting…')).toBeNull();

    // Act by starting an active turn.
    status = 'working';
    refresh();

    // Assert Working progress and header Stop appear together.
    expect(
      await screen.findByText('Working…', { selector: '.sf-chat-progress > span' }),
    ).toBeVisible();
    const header = within(document.querySelector('.sf-task-head') as HTMLElement);
    expect(header.queryByRole('button', { name: 'Working' })).toBeNull();
    const stop = await header.findByRole('button', { name: 'Stop' });
    expect(stop).toBeEnabled();
    expect(stop).toHaveAttribute('title', 'Stop');
    expect(stop).toAppearBefore(header.getByRole('button', { name: 'Archive' }));
    expect(stop).toAppearBefore(header.getByRole('button', { name: 'Delete permanently' }));
  });

  // Reopening a failed chat while preferring Steer drops its old interactive settings.
  it('allows Stop beside recovery only for remaining descendants and clears failure on resume', async () => {
    // Arrange a failed chat with retained settings and an active descendant.
    const desired = { model: 'Saved model', thinking: 'low' };
    const failed = {
      ...ready,
      status: 'failed',
      attempt_id: 4,
      can_send: false,
      can_open: true,
      outcome: 'failed',
      error: 'Turn lost',
      controls: {
        queue: [],
        commands: [],
        models: [{ model: desired.model, thinking: ['low'] }],
        effective: desired,
        desired,
        steer: true,
        can_steer: false,
        can_queue: false,
      },
    };
    let chat = failed;
    let descendants = 1;
    peer((path) => {
      if (path === 'tasks/orch-alpha') return Response.json({ ...managed, chat });
      if (path.endsWith('/stop-scope'))
        return Response.json({
          available: descendants > 0 || chat.status === 'starting',
          descendants,
          scope_token: chat.status,
          operations: [],
        });
      if (path.endsWith('/open')) {
        chat = {
          ...failed,
          status: 'starting',
          error: '',
          can_open: false,
          can_send: true,
          controls: { ...failed.controls, models: [], steer: false },
        };
        return Response.json({ task_id: task.id, disposition: 'completed' });
      }
    });
    localStorage.setItem('subfleet:sending', 'steer');
    browse('/tasks/orch-alpha');
    await connect();

    // Act: remove the last descendant, then reopen the chat.
    await waitFor(() => expect(screen.getByRole('button', { name: 'Stop' })).toBeEnabled());
    expect(screen.getByText('Resume chat')).toBeVisible();
    descendants = 0;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    await waitFor(() => expect(screen.queryByText('Stop')).toBeNull());
    expect(screen.getByText('Resume chat')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Resume chat' }));

    // Assert idle starting allows Send and shows the previous choice only as static text.
    await screen.findByText('Preparing Plan…');
    expect(screen.queryByRole('button', { name: /^(Cancel|Stop)$/ })).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByRole('combobox', { name: 'Model' })).toBeNull();
    expect(screen.getByText('Saved model · low')).toHaveClass('sf-settings-static');
    expect(screen.queryByRole('button', { name: /^(Steer|Queue) ↵$/ })).toBeNull();
    typeText(screen.getByLabelText('Instruction'), 'After reopen');
    expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled();

    // Act and assert: readiness removes progress without reviving the past failure.
    chat = { ...chat, ...ready };
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    await waitFor(() => expect(screen.queryByText('Preparing Plan…')).toBeNull());
    expect(screen.queryByRole('alert')).toBeNull();
  });

  // Reconnect can expose a reopened chat whose diagnostic no longer belongs to the send.
  it('checks a rebound attempt by operation ID instead of using the current chat diagnostic', async () => {
    // Arrange an admitted send and hold the task refresh until reconnect has checked its receipt.
    let opId: string | undefined;
    let settled = false;
    let heldSnapshot: Promise<Response> | undefined;
    let nextSnapshot: (() => Response) | undefined;
    const reads: string[] = [];
    const receipt = { task_id: task.id, attempt_id: 7, epoch: 1 };
    peer((path, body) => {
      if (path === 'tasks/orch-alpha') return nextSnapshot?.() ?? heldSnapshot;
      if (path.endsWith('/messages')) {
        opId = body.operation_id;
        return Response.json({ ...receipt, disposition: 'admitted', delivery: 'preparing' });
      }
      if (path.startsWith('operations/')) {
        reads.push(path);
        return Response.json(
          settled
            ? {
                ...receipt,
                disposition: 'failed',
                delivery: 'refused',
                error: 'Original launch error',
              }
            : { ...receipt, disposition: 'admitted', delivery: 'preparing' },
        );
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    typeText(field, 'Original draft');
    await waitFor(() => expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled());
    fireEvent.click(screen.getByRole('button', { name: 'Send ↵' }));
    await waitFor(() => expect(reads).toEqual([`operations/${opId}`]));

    // Act: reconnect while another tab's reopened snapshot is on the way.
    let showReopened!: (response: Response) => void;
    heldSnapshot = new Promise((resolve) => {
      showReopened = resolve;
    });
    act(() => StubEventSource.instances.at(-1)?.emitError());
    await connect();
    await waitFor(() => expect(reads).toHaveLength(2));
    const rebound = { ...ready, attempt_id: 7, epoch: 2, status: 'starting', delivery: 'refused' };
    showReopened(Response.json({ ...managed, chat: { ...rebound, attempt_id: 8 } }));
    await screen.findByText('Preparing Plan…');
    expect(reads).toHaveLength(2);

    // Act: publish terminal evidence for the original attempt, with no chat diagnostic.
    const refresh = (configuration: string, chat = rebound) => {
      nextSnapshot = () =>
        Response.json({
          ...managed,
          task: { ...managed.task, configuration },
          chat,
        });
      act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    };
    refresh('Reopened');

    // Assert the rebound snapshot triggers a new read of the same operation before the timer.
    await screen.findByText('Preparing Reopened…');
    await waitFor(() => expect(reads).toEqual(Array(3).fill(`operations/${opId}`)));

    // Act and assert: unrelated snapshot updates do not repeat the read while still admitted.
    refresh('Refreshed');
    await screen.findByText('Preparing Refreshed…');
    expect(reads).toHaveLength(3);

    // Act and assert: a new settled state reads the original error from the operation.
    settled = true;
    refresh('Refreshed', { ...rebound, status: 'ready' });
    fireEvent.click(await screen.findByText('Technical details'));
    expect(reads).toEqual(Array(4).fill(`operations/${opId}`));
    expect(screen.getByText('Original launch error')).toBeVisible();
    fireEvent.click(screen.getByText('Original message'));
    expect(screen.getByText('Original draft')).toBeVisible();
  });

  it('reconciles lost Send by ID across disconnect and reload without replay or erasing later edits', async () => {
    const sent: Record<string, string>[] = [];
    let found = false;
    const checks: string[] = [];
    peer((path, body) => {
      if (path.endsWith('/messages')) {
        sent.push(body);
        throw new TypeError('lost reply');
      }
      if (path.startsWith('operations/')) {
        checks.push(path);
        if (!found) return Response.json({ error: 'not found' }, { status: 404 });
        return Response.json({
          operation_id: sent[0]?.operation_id,
          kind: 'send',
          task_id: task.id,
          attempt_id: 1,
          disposition: 'completed',
        });
      }
      if (found && path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: { ...ready, can_send: false, delivery: 'acknowledged' },
          timeline: [activity(9, 'input_sent', 'first', false, 1, 'instruction')],
        });
    });
    const first = browse('/tasks/orch-alpha');
    const input = await screen.findByLabelText('Instruction');
    await connect();
    typeText(input, 'first');
    await waitFor(() => expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled());
    fireEvent.keyDown(input, { key: 'Enter', isComposing: true });
    fireEvent.keyDown(input, { key: 'Enter', shiftKey: true });
    expect(input.querySelectorAll('.cm-line')).toHaveLength(2);
    typeText(input, 'first');
    fireEvent.keyDown(input, { key: 'Enter' });
    await screen.findByText(/Sending message/i);
    // Pending state renders before IndexedDB has committed and permitted the POST.
    await waitFor(() =>
      expect(sent).toEqual([{ operation_id: expect.any(String), text: 'first' }]),
    );
    act(() => StubEventSource.instances.at(-1)?.emitError());
    expect(screen.getByText('Reconnect')).toBeVisible();
    expect(screen.getByRole('button', { name: /Send/ })).toBeDisabled();
    typeText(input, 'second');
    first.unmount();
    found = true;
    browse('/tasks/orch-alpha');
    await screen.findByLabelText('Instruction');
    await connect();
    await waitFor(() => expect(screen.getByLabelText('Instruction').textContent).toBe('second'));
    await waitFor(() => expect(checks.at(-1)).toBe(`operations/${sent[0]?.operation_id}`));
    await waitFor(() => expect(screen.getByText('first')).toBeVisible());
    await waitFor(() => expect(screen.queryByText(/Sending message/i)).toBeNull());
    expect(sent).toHaveLength(1);
  });

  it('isolates copied tab storage without Web Locks and restores the original on reload', async () => {
    vi.stubGlobal('navigator', { ...navigator, locks: undefined });
    peer(() => undefined);
    const first = browse('/tasks/orch-alpha');
    const field = await screen.findByLabelText('Instruction');
    typeText(field, 'Keep this draft');
    // Simulate the duplicate's independent sessionStorage copied from the live tab.
    const original = { ...sessionStorage };
    const second = browse('/tasks/orch-alpha');
    const other = await within(second.container).findByLabelText('Instruction');
    expect(EditorView.findFromDOM(other)?.state.doc.toString()).toBe('');
    typeText(other, 'Separate draft');
    second.unmount();
    first.unmount();
    // A discarded document may never run pagehide. Restore its last live storage.
    sessionStorage.clear();
    Object.assign(sessionStorage, original);
    browse('/tasks/orch-alpha');
    expect((await screen.findByLabelText('Instruction')).textContent).toBe('Keep this draft');
  });

  it('keeps the draft and never claims an uncertain submission if journaling fails', async () => {
    const sent: string[] = [];
    peer((path, body) => {
      if (body.operation_id) sent.push(path);
      return undefined;
    });
    browse('/tasks/orch-alpha');
    const field = await screen.findByLabelText('Instruction');
    await connect();
    typeText(field, 'important');
    await waitFor(() => expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled());
    const storage = vi.spyOn(IDBObjectStore.prototype, 'put').mockImplementation(() => {
      throw new Error('disk full');
    });
    try {
      fireEvent.click(screen.getByRole('button', { name: /Send/ }));
      expect(await screen.findByText(/disk full/)).toBeVisible();
      expect(field.textContent).toBe('important');
      expect(screen.queryByText(/Sending message/i)).toBeNull();
      expect(sent).toHaveLength(0);
    } finally {
      storage.mockRestore();
    }
  });

  it('reconciles an unanswered request when the connection returns before POST resolves', async () => {
    const sent: Record<string, string>[] = [];
    let restored = false;
    peer((path, body) => {
      if (path.endsWith('/messages')) {
        sent.push(body);
        return new Promise<Response>(() => {});
      }
      if (path.startsWith('operations/')) {
        if (!restored) return Response.json({ error: 'not found' }, { status: 404 });
        return Response.json({
          operation_id: sent[0]?.operation_id,
          kind: 'send',
          task_id: task.id,
          disposition: 'completed',
          attempt_id: 1,
        });
      }
    });
    browse('/tasks/orch-alpha');
    const field = await screen.findByLabelText('Instruction');
    await connect();
    typeText(field, 'lost');
    fireEvent.click(screen.getByRole('button', { name: /Send/ }));
    await waitFor(() => expect(sent).toHaveLength(1));
    act(() => StubEventSource.instances.at(-1)?.emitError());
    restored = true;
    fireEvent.click(screen.getByText('Reconnect'));
    await connect();
    await waitFor(() => expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe(''));
    expect(sent).toHaveLength(1);
  });

  it('recovers the exact original submission explicitly after a missing receipt, not a later draft', async () => {
    const sent: Record<string, string>[] = [];
    const opens: Record<string, string>[] = [];
    let failed = false;
    peer((path, body) => {
      if (path === 'tasks/orch-alpha' && failed)
        return Response.json({
          ...managed,
          chat: { ...ready, status: 'failed', can_send: false, can_open: true },
        });
      if (path.endsWith('/open')) {
        opens.push(body);
        failed = false;
        return Response.json({
          operation_id: body.operation_id,
          kind: 'open',
          task_id: task.id,
          disposition: 'admitted',
        });
      }
      if (path.endsWith('/messages')) {
        sent.push(body);
        if (sent.length === 1) throw new TypeError('no reply');
        return Response.json({
          operation_id: body.operation_id,
          kind: 'send',
          task_id: task.id,
          disposition: 'completed',
          attempt_id: 1,
        });
      }
      if (path.startsWith('operations/'))
        return Response.json({ error: 'not found' }, { status: 404 });
    });
    browse('/tasks/orch-alpha');
    const field = await screen.findByLabelText('Instruction');
    await connect();
    typeText(field, 'original draft');
    fireEvent.click(screen.getByRole('button', { name: /Send/ }));
    const retry = await screen.findByRole('button', { name: 'Retry original request' });
    typeText(field, 'new draft');
    expect(screen.getByText('original draft')).toBeInTheDocument();
    // A launch failure requires a content-free reopen, never a new Send.
    failed = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    const reopen = await screen.findByRole('button', { name: 'Retry launch' });
    expect(retry).toBeDisabled();
    expect(reopen).toBeEnabled();
    fireEvent.click(reopen);
    await waitFor(() => expect(opens).toEqual([{ operation_id: expect.any(String) }]));
    expect(opens[0]?.operation_id).not.toBe(sent[0]?.operation_id);
    const resumed = await screen.findByRole('button', { name: 'Retry original request' });
    await waitFor(() => expect(resumed).toBeEnabled());
    expect(sent).toHaveLength(1);
    expect(screen.getByRole('button', { name: /Send/ })).toBeDisabled();
    fireEvent.click(resumed);
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toEqual(sent[0]);
    expect(field.textContent).toBe('new draft');
  });

  it('restores the submitted text on refusal even when a new draft was typed', async () => {
    let refused = false;
    peer((path, body) => {
      if (path.endsWith('/messages'))
        return Response.json({
          operation_id: body.operation_id,
          kind: 'send',
          task_id: task.id,
          disposition: 'admitted',
          attempt_id: 1,
        });
      if (path.startsWith('operations/'))
        return Response.json({
          operation_id: path.split('/')[1],
          kind: 'send',
          task_id: task.id,
          disposition: refused ? 'failed' : 'admitted',
          error: refused ? 'not accepted' : undefined,
        });
    });
    browse('/tasks/orch-alpha');
    const field = await screen.findByLabelText('Instruction');
    await connect();
    typeText(field, 'first draft');
    fireEvent.click(screen.getByRole('button', { name: /Send/ }));
    await waitFor(() => expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe(''));
    expect(screen.queryByText(/Sending message/i)).toBeNull();
    typeText(field, 'revised draft');
    act(() => StubEventSource.instances.at(-1)?.emitError());
    refused = true;
    await connect();
    fireEvent.click(await screen.findByText('Technical details'));
    expect(await screen.findByText(/not accepted/)).toBeVisible();
    expect(field.textContent).toBe('revised draft');
    expect(screen.getByText('first draft')).toBeInTheDocument();
  });

  it('shows the recovered task in the launch dialog after losing a create reply', async () => {
    let operation: string | undefined;
    peer((path, body) => {
      if (path === 'workspace-resolution')
        return Response.json({ ...body, physical_cwd: '/actual', workflows: [] });
      if (path === 'tasks') {
        operation = body.operation_id;
        throw new TypeError('lost reply');
      }
      if (path === `operations/${operation}`)
        return Response.json({
          operation_id: operation,
          kind: 'create',
          task_id: task.id,
          disposition: 'admitted',
        });
    });
    browse();
    await connect();
    fireEvent.click(screen.getByLabelText('New chat'));
    await screen.findByRole('button', { name: 'Plan' });
    fireEvent.click(screen.getByRole('button', { name: /alias/ }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Start chat' })).toBeEnabled());
    fireEvent.click(screen.getByText('Start chat'));
    const dialog = within(screen.getByRole('dialog'));
    fireEvent.click(await dialog.findByRole('link', { name: 'Open new chat' }));
    expect(await screen.findByLabelText('Instruction')).toBeVisible();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it.each(['stream', 'snapshot'])('folds wait results with %s first', async (first) => {
    const targets = [
      { local_id: 'first', session_id: 'one' },
      { local_id: 'second', session_id: 'two' },
    ];
    const action = {
      id: 'w',
      tool: 'subagent_wait',
      targets,
      timeout_seconds: 3,
      invoked: 4,
      invoked_at: PRIOR_DAY_ISO,
    };
    const row = { cursor: 4, kind: 'tool_call', created_at: PRIOR_DAY_ISO, action };
    let paged = false;
    peer((path) => {
      if (paged && path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          cursor: 13,
          has_before: true,
          task: { ...managed.task, waiting: true, active_count: 10 },
          chat: { ...ready, status: 'working' },
          timeline: [
            activity(7, 'text', 'Latest page'),
            {
              ...row,
              cursor: 11,
              action: { ...action, id: 'other', invoked: 11, returned: 12, timed_out: true },
            },
          ],
        });
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          task: { ...managed.task, waiting: true, active_count: 10 },
          chat: { ...ready, status: 'working' },
          timeline: [
            row,
            {
              ...activity(6, 'tool_result', 'raw result'),
              chat: {
                tool: 'subagent_wait',
                tool_id: 'unverified-call',
                call_id: 'private-call',
                item_id: 'tool',
                attempt_id: 1,
                tool_subject: 'unit tests',
                tool_args: { suite: 'web' },
                tool_failed: true,
                text: 'raw result',
              },
            },
          ],
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    expect(
      await screen.findByText('Waiting for subagents…', { selector: '.sf-chat-progress > span' }),
    ).toBeVisible();
    expect(screen.queryByText('Waiting', { selector: '.sf-view-header-actions *' })).toBeNull();
    await waitFor(() =>
      expect(screen.getByRole('img', { name: 'Wait: running' })).toHaveAttribute(
        'data-call-state',
        'pending',
      ),
    );
    expect(screen.getByTitle('10 active')).toHaveTextContent(/^10$/);
    const stream = StubEventSource.instances.at(-1);
    async function refresh() {
      paged = true;
      act(() => stream?.emitEvent('task_changed', {}));
      await screen.findByText('Latest page');
    }
    if (first === 'snapshot') await refresh();
    act(() => {
      stream?.emitEvent('task_activity', {
        ...row,
        cursor: 10,
        action: {
          ...action,
          returned: 10,
          targets: [{ ...targets[0], outcome: 'stopped', stopped_by: 'user' }, targets[1]],
        },
      });
      stream?.emitEvent('task_activity', {
        ...row,
        cursor: 12,
        action: { ...action, id: 'other', invoked: 11, returned: 12, timed_out: true },
      });
    });
    await screen.findByText(/Timed out/);
    await screen.findByText('Stopped');
    const entries = await screen.findAllByRole('article');
    expect(entries).toHaveLength(paged ? 4 : 3);
    expect(entries[0]?.querySelector('svg[data-entity="wait"]')).toHaveAttribute(
      'data-call-state',
      'succeeded',
    );
    expect(entries[0]?.querySelector('summary')).not.toHaveTextContent(/Waited|Waiting/);
    expect(entries[0]).toHaveTextContent('Wait results');
    expect(entries[0]).toHaveTextContent('Stopped');
    expect(entries[1]).toHaveTextContent('unit tests');
    expect(entries[1]).not.toHaveTextContent(/unverified-call|private-call/);
    expect(entries[1]).not.toHaveTextContent('Stopped');
    expect(entries[1]).toHaveTextContent('web');
    expect(entries[1]).toHaveTextContent('raw result');
    expect(entries.at(-1)).not.toHaveTextContent('Stopped');
    // A snapshot folds results at invocation, which can now be on a previous page.
    if (!paged) await refresh();
    expect(screen.getAllByText('Stopped')).toHaveLength(1);
    expect(screen.getAllByText('Timed out')).toHaveLength(1);
  });

  it('opens only available task grants, refreshing the original item on expiry', async () => {
    let expired = false;
    peer((path) => {
      if (path === 'tasks/orch-alpha' || path === 'tasks/orch-alpha?before=8&limit=5')
        return Response.json({
          ...managed,
          timeline: [
            {
              ...activity(7, 'turn_finished', ''),
              chat: {
                attempt_id: 1,
                item_id: 'reply',
                text: '[docs](doc.md) [missing](other.md)',
                file_links: [
                  { raw_target: 'doc.md', token: expired ? 'new' : 'old' },
                  { raw_target: 'other.md', token: 'missing' },
                ],
              },
            },
          ],
        });
      if (path.startsWith('file-availability?')) return Response.json(['old', 'new']);
      if (path === 'files/old') {
        expired = true;
        return Response.json({ code: 'grant_invalid', error: 'expired' }, { status: 404 });
      }
      if (path === 'files/new')
        return Response.json({
          token: 'new',
          origin: { kind: 'task', id: task.id },
          name: 'doc.md',
          path: '/actual/doc.md',
          preview_kind: 'markdown',
          text: 'Fresh evidence',
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    fireEvent.click(await screen.findByRole('link', { name: 'docs' }));
    expect(screen.getByText('missing')).not.toHaveAttribute('href');
    expect(await screen.findByText('Fresh evidence')).toBeVisible();
    // Assert a separate tab will inspect the same managed grant as the drawer.
    expect(screen.getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
      'href',
      '/files/new',
    );
  });

  // A row consumes its bounded renewal only after all availability batches are accounted for.
  it.each([false, true])(
    'renews 129 expired grants together (second batch first: %s)',
    async (reverse) => {
      // Arrange one answer with enough independent grants to require two availability requests.
      const files = Array.from({ length: 129 }, (_, i) => `file-${i}.md`);
      const renewal = 'tasks/orch-alpha?before=8&limit=5';
      const renewals: string[] = [];
      const availability = new Map<number, () => void>();
      peer((path) => {
        if (path === 'tasks/orch-alpha' || path === renewal) {
          const refresh = path === renewal;
          if (refresh) renewals.push(path);
          const row = activity(
            7,
            'turn_finished',
            files.map((name) => `[${name}](${name})`).join(' '),
          );
          return Response.json({
            ...managed,
            timeline: [
              {
                ...row,
                chat: {
                  ...row.chat,
                  file_links: files.map((raw_target, i) => ({
                    raw_target,
                    token: `${refresh ? 'new' : 'old'}-${i}`,
                  })),
                },
              },
            ],
          });
        }
        if (path.startsWith('file-availability?')) {
          const tokens = new URLSearchParams(path.split('?')[1]).getAll('token');
          if (tokens[0]?.startsWith('old-'))
            return new Promise<Response>((resolve) =>
              availability.set(tokens.length, () => resolve(Response.json([]))),
            );
          return Response.json(tokens);
        }
      });
      browse('/tasks/orch-alpha');
      await waitFor(() => expect([...availability.keys()].sort((a, b) => a - b)).toEqual([1, 128]));

      // Act: complete both batches in the chosen order.
      await act(async () => availability.get(reverse ? 1 : 128)?.());
      await act(async () => availability.get(reverse ? 128 : 1)?.());

      // Assert every renewed target is clickable after exactly one source read.
      await waitFor(() => {
        expect(screen.getByRole('link', { name: 'file-0.md' })).toBeVisible();
        expect(screen.getByRole('link', { name: 'file-128.md' })).toBeVisible();
        expect(screen.getAllByRole('link', { name: /^file-\d+\.md$/ })).toHaveLength(129);
      });
      expect(renewals).toEqual([renewal]);
    },
  );

  function linkedPage(kept: string, removed: string) {
    const row = activity(7, 'turn_finished', '[keep](kept.md) [remove](removed.md)');
    const file_links = [
      { raw_target: 'kept.md', token: kept },
      { raw_target: 'removed.md', token: removed },
    ];
    return Response.json({
      ...managed,
      timeline: [{ ...row, chat: { ...row.chat, file_links } }],
    });
  }

  it('renews earlier task links in place on reconnect and rechecks removed files', async () => {
    // Arrange a page which will be retained outside the next snapshot.
    let restarted = false;
    let active = 0;
    let earlierReads = 0;
    const other = { ...task, id: 'beta', title: 'Other task' };
    peer((path) => {
      if (path.startsWith('tasks?'))
        return Response.json({
          ...page,
          tasks: [...page.tasks, { group_key: 'feed', task: other }],
        });
      if (path === 'tasks/beta') return Response.json({ ...managed, task: other });
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          task: { ...managed.task, active_count: active },
          has_before: true,
          timeline: [activity(9, 'input_sent', 'Recent', false, 2, 'instruction')],
        });
      if (path.startsWith('tasks/orch-alpha?before=')) {
        earlierReads++;
        return linkedPage(restarted ? 'fresh' : 'old', restarted ? 'removed' : 'present');
      }
      if (path.startsWith('file-availability?'))
        return Response.json(restarted ? ['fresh'] : ['old', 'present']);
    });
    browse('/tasks/orch-alpha');
    await screen.findByText('Recent');
    await connect();
    wheelEarlier();
    const anchor = (await screen.findByRole('link', { name: 'keep' })).closest('article');
    expect(screen.getByRole('link', { name: 'remove' })).toBeVisible();

    // Act by reopening the stream after the daemon lost its grant store.
    restarted = true;
    const stream = StubEventSource.instances.at(-1);
    act(() => {
      stream?.emitError();
      stream?.emitOpen();
    });

    // Assert the existing row stays mounted and only a surviving file activates.
    await waitFor(() =>
      expect(screen.getByRole('link', { name: 'keep' })).toHaveAttribute('href', '/files/fresh'),
    );
    expect(screen.getByText('keep').closest('article')).toBe(anchor);
    expect(screen.getByText('remove')).not.toHaveAttribute('href');
    expect(screen.queryByText('Earlier activity')).toBeNull();

    // Act on an unrelated controls refresh, then unmount and revisit the page.
    active = 4;
    act(() => stream?.emitEvent('task_changed', {}));
    expect(await screen.findByTitle('4 active')).toHaveTextContent(/^4$/);
    expect(earlierReads).toBe(2);
    fireEvent.click(screen.getByRole('button', { name: /^(?!Actions for).*Other task/ }));
    await waitFor(() => expect(anchor).not.toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /^(?!Actions for).*Plan migration/ }));

    // Assert a remounted row requests availability with the renewed grant.
    expect(await screen.findByRole('link', { name: 'keep' })).toHaveAttribute(
      'href',
      '/files/fresh',
    );
    expect(screen.getByText('remove')).not.toHaveAttribute('href');
  });

  it('renews expired links on virtual remount without retrying removed paths', async () => {
    // Arrange a retained page outside the latest snapshot and enough rows to scroll it away.
    let expired = false;
    const reads: string[] = [];
    const checks: string[] = [];
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          cursor: 28,
          has_before: true,
          timeline: Array.from({ length: 20 }, (_, i) =>
            activity(i + 9, 'input_sent', `Recent ${i}`, false, i + 2, 'instruction'),
          ),
        });
      if (path.startsWith('tasks/orch-alpha?before=')) {
        reads.push(path);
        return linkedPage(expired ? 'fresh' : 'old', 'removed');
      }
      if (path.startsWith('file-availability?')) {
        checks.push(path);
        return Response.json(expired ? ['fresh'] : ['old', 'removed']);
      }
    });
    const view = browse('/tasks/orch-alpha');
    await connect();
    // Wait for the virtual viewport to render the tail before prepending a page.
    await screen.findByText('Recent 19');
    wheelEarlier();
    const scroller = view.container.querySelector('.sf-timeline') as HTMLElement;
    Object.defineProperties(scroller, {
      scrollHeight: { value: 1050 },
      offsetHeight: { value: 600 },
      clientHeight: { value: 600 },
    });
    fireEvent.scroll(scroller, { target: { scrollTop: 0 } });
    const original = await screen.findByRole('link', { name: 'keep' });
    expect(screen.getByRole('link', { name: 'remove' })).toBeVisible();

    // Act by using the header shortcut and returning after grant expiry.
    const latest = await screen.findByRole('button', { name: 'Jump to latest' });
    expect(latest.closest('header')).toBeNull();
    expect(screen.queryByText('Ready')).toBeNull();
    expired = true;
    fireEvent.click(latest);
    // jsdom does not dispatch the native scroll event produced by scrollToIndex.
    fireEvent.scroll(scroller, { target: { scrollTop: 450 } });
    expect(await screen.findByText('Recent 19')).toBeVisible();
    await waitFor(() => expect(screen.queryByLabelText('Jump to latest')).toBeNull());
    await waitFor(() => expect(original).not.toBeInTheDocument());
    fireEvent.scroll(scroller, { target: { scrollTop: 0 } });

    // Assert one source read, rechecking only the changed token.
    expect(await screen.findByRole('link', { name: 'keep' })).toHaveAttribute(
      'href',
      '/files/fresh',
    );
    expect(screen.getByText('remove')).not.toHaveAttribute('href');
    expect(reads).toEqual([
      'tasks/orch-alpha?before=9&limit=50',
      'tasks/orch-alpha?before=8&limit=5',
    ]);
    expect(checks[0]).toBe('file-availability?token=old&token=removed');
    expect(checks.at(-1)).toBe('file-availability?token=fresh');
  });

  it('renders complete earlier logical items from one edge request', async () => {
    // Arrange the reserved input, bodyless acceptance and a split reply before a complete page.
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const input = activity(4, 'input_sent', 'Original request', false, 2, 'instruction');
    const accepted = activity(5, 'turn_accepted', '', false, 2, 'instruction');
    const rows = [
      { ...input, chat: { ...input.chat, images: [{ id: 'preview' }] } },
      { ...accepted, chat: { ...accepted.chat, delivery: 'acknowledged' } },
      activity(6, 'text', 'First ', true, 2),
      activity(7, 'text', 'part', true, 2),
    ];
    const prior = [
      activity(1, 'input_sent', 'Earlier request', false, 1, 'instruction'),
      activity(2, 'text', 'Earlier ', true),
      activity(3, 'text', 'reply', true),
    ];
    let finishPrior: () => void;
    const preceding = new Promise<Response>((resolve) => {
      finishPrior = () => resolve(Response.json({ ...managed, timeline: prior }));
    });
    const reads: string[] = [];
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          has_before: true,
          timeline: [activity(9, 'input_sent', 'Next request', false, 3, 'instruction')],
        });
      if (path.startsWith('tasks/orch-alpha?before=')) reads.push(path);
      if (path === 'tasks/orch-alpha?before=9&limit=50')
        return Response.json({ ...managed, has_before: true, timeline: rows });
      if (path === 'tasks/orch-alpha?before=4&limit=50') return preceding;
    });
    browse('/tasks/orch-alpha');
    await screen.findByText('Next request');
    await connect();

    // Act once, even when acceptance became a separate row at first output.
    const scroller = wheelEarlier();
    Object.defineProperties(scroller, {
      clientHeight: { value: 600 },
      scrollHeight: { value: 200 },
    });

    // Assert complete, ordered messages with original attachment and copy payloads.
    const first = await screen.findByText('Original request');
    await waitFor(() => expect(first).toBeVisible());
    const instruction = within(first.closest('article') ?? first);
    expect(instruction.queryByText('Pending')).toBeNull();
    expect(instruction.queryByText('Accepted')).toBeNull();
    expect(instruction.getByRole('img', { name: 'Attachment 1' })).toHaveAttribute(
      'src',
      '/api/v1/web/tasks/orch-alpha/images/preview',
    );
    expect(screen.getAllByText('Original request')).toHaveLength(1);
    const reply = screen.getByText('First part');
    expect(first.compareDocumentPosition(reply) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    fireEvent.click(instruction.getByRole('button', { name: 'Copy message' }));
    fireEvent.click(
      within(reply.closest('article') ?? reply).getByRole('button', { name: 'Copy message' }),
    );
    expect(writeText.mock.calls).toEqual([['Original request'], ['First part']]);
    // The short page still fits the viewport, so Virtuoso reaches the new start.
    await waitFor(() =>
      expect(reads).toEqual([
        'tasks/orch-alpha?before=9&limit=50',
        'tasks/orch-alpha?before=4&limit=50',
      ]),
    );
    expect(screen.queryByText('reply')).toBeNull();
    expect(screen.queryByText('Earlier request')).toBeNull();

    // Act by completing the automatic request for the preceding turn.
    expect(await screen.findByRole('status', { name: 'Loading activity' })).toBeVisible();
    await act(async () => finishPrior());

    // Assert the omitted prefix is still reachable and appears exactly once.
    expect(await screen.findByText('Earlier reply')).toBeVisible();
    expect(screen.queryByText('Earlier activity')).toBeNull();
  });

  it('renders a complete streamed answer before copying it', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    let active = 0;
    const start = activity(2, 'input_sent', 'start', false, 1, 'instruction');
    const readStart = vi.fn(() => start.chat);
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          task: { ...managed.task, active_count: active },
          has_before: active > 0,
          timeline: [
            ...(active
              ? []
              : [
                  {
                    ...start,
                    get chat() {
                      return readStart();
                    },
                  },
                  activity(4, 'turn_accepted', '', false, 1, 'instruction'),
                ]),
            activity(5, 'text', 'let', true),
            activity(7, 'text', 'ter', true),
            activity(9, 'text', 's', true),
          ],
        });
    });
    browse('/tasks/orch-alpha');
    const reply = await screen.findByText('letters');
    expect(screen.getAllByText('start')).toHaveLength(1);
    fireEvent.click(
      await within(reply.closest('article') ?? reply).findByRole('button', {
        name: 'Copy message',
      }),
    );
    expect(writeText).toHaveBeenCalledWith('letters');

    // A controls-only refresh must not fold the earlier page again.
    await connect();
    readStart.mockClear();
    active = 3;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    expect(await screen.findByTitle('3 active')).toHaveTextContent(/^3$/);
    expect(readStart).not.toHaveBeenCalled();
    expect(screen.getAllByText('start')).toHaveLength(1);
  });

  it('merges task SSE by attempt and item, replaces deltas, copies Markdown and resets a cursor gap', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    let reset = false;
    // Once folded, an older fragment should not be read again on a live update.
    const fragment = activity(6, 'text', 'ear', true, 1);
    const readFragment = vi.fn(() => fragment.chat);
    peer((path) => {
      if (path !== 'tasks/orch-alpha') return;
      const response = Response.json({});
      vi.spyOn(response, 'json').mockResolvedValue({
        ...managed,
        cursor: reset ? 21 : 9,
        timeline: reset
          ? [activity(21, 'turn_finished', 'Recovered')]
          : [
              {
                ...fragment,
                get chat() {
                  return readFragment();
                },
              },
              activity(7, 'text', 'lier', true, 1),
              activity(9, 'text', 'par', true, 2),
            ],
      });
      return response;
    });
    browse('/tasks/orch-alpha');
    await screen.findByText('earlier');
    await connect();
    const stream = StubEventSource.instances.at(-1);
    expect(stream?.url).toBe('/api/v1/web/stream?task=orch-alpha&after_seq=9');
    readFragment.mockClear();
    const delta = activity(12, 'text', 'tial', true, 2);
    act(() => {
      stream?.emitEvent('task_activity', delta);
      stream?.emitEvent('task_activity', delta);
    });
    await waitFor(() => expect(screen.getByText('partial')).toBeVisible());
    // Assert that an active stream is not labeled as interrupted.
    expect(screen.queryByText('Partial')).toBeNull();
    expect(readFragment).not.toHaveBeenCalled();
    const markdown = '**final**\n\n    indented';
    act(() =>
      stream?.emitEvent('task_activity', activity(14, 'turn_finished', markdown, false, 2)),
    );
    const final = await screen.findByText('final');
    expect(screen.queryByText('partial')).toBeNull();
    expect(screen.getByText('earlier')).toBeVisible();
    fireEvent.click(
      within(final.closest('article') ?? final).getByRole('button', { name: 'Copy message' }),
    );
    expect(writeText).toHaveBeenCalledWith(markdown);
    act(() => {
      reset = true;
      stream?.emitEvent('task_reset', {});
    });
    expect(await screen.findByText('Recovered')).toBeVisible();
    await waitFor(() => expect(StubEventSource.instances.at(-1)?.url).toContain('after_seq=21'));
  });
});
