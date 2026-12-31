import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { changed, chooseMode, working } from '../test/composer';
import { browse, PRIOR_DAY_ISO, StubEventSource } from '../test/shell';
import { activity, connect, managed, peer, ready, typeText } from '../test/workbench';

describe('Managed workbench', () => {
  // A cold task open waits for its REST cut and requires SSE confirmation for controls.
  it('subscribes once with the initial cuts and waits for positive confirmation', async () => {
    // Arrange a pending task snapshot with both fleet-family reads available.
    let finish!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    const reads: string[] = [];
    peer((path) => {
      reads.push(path);
      if (path === 'tasks/orch-alpha') return pending;
      if (path === 'tasks/outcomes') return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      return undefined;
    });
    // Act: open the task while its snapshot is pending.
    browse('/tasks/orch-alpha');
    await waitFor(() => expect(reads).toContain('tasks/orch-alpha'));
    // Assert no intermediate fleet subscription.
    expect(StubEventSource.instances).toHaveLength(0);

    // Act: finish the snapshot and open only the transport.
    finish(Response.json({ ...managed, cursor: 0, metadata_digest: 'boot:alpha' }));
    await waitFor(() => expect(StubEventSource.instances).toHaveLength(1));
    const stream = StubEventSource.instances[0];
    if (!stream) throw new Error('Missing task stream');
    act(() => stream.emitOpen({ synced: false }));
    // Assert the task cut and locked controls, even though transport is live.
    const params = new URL(stream.url, window.location.origin).searchParams;
    expect(params.get('task')).toBe('orch-alpha');
    expect(params.get('task_digest')).toBe('boot:alpha');
    expect(params.get('outcomes_cut')).toBe('boot:1');
    const field = await screen.findByLabelText('Instruction');
    await waitFor(() => expect(field).toHaveAttribute('contenteditable', 'true'));
    typeText(field, 'early draft');
    const send = () => screen.getByRole('button', { name: 'Send ↵' });
    expect(send()).toBeDisabled();

    // Act: confirm the empty task's exact snapshot cut.
    act(() => stream.emitEvent('stream_synced', { boot_id: 'boot', task_synced: true }));
    // Assert the composer becomes available without another task or outcome read.
    await waitFor(() => expect(send()).toBeEnabled());
    expect(params.get('fleet_cut')).toBe('boot:1:1');
    expect(params.get('after_seq')).toBe('0');
    expect(reads.filter((path) => path.startsWith('tasks?'))).toHaveLength(1);
    expect(reads.filter((path) => path === 'tasks/orch-alpha')).toHaveLength(1);
    // Initial stream_synced reconciles outcomes once after the initial read to converge group memberships.
    await waitFor(() => expect(reads.filter((path) => path === 'tasks/outcomes')).toHaveLength(2));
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
    const step = rows[0]?.closest('details');
    expect(step).not.toBeNull();
    expect(screen.queryByText('file contents')).not.toBeInTheDocument();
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
    const diagnostic = thought
      .closest('.sf-history')
      ?.querySelectorAll<HTMLElement>('article[data-anchor]')[1];
    const summary = diagnostic?.querySelector('summary');
    if (!diagnostic || !summary) throw new Error('Missing diagnostic disclosure');
    fireEvent.click(summary);
    await waitFor(() => {
      expect(
        within(diagnostic).getByText('Unavailable', { selector: 'pre' }).closest('details'),
      ).toHaveAttribute('open');
    });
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
    expect(await screen.findByText('Check the UI', { selector: 'pre' })).toBeVisible();

    // Assert multi-line thinking also expands from its single-line summary.
    const multiSummary = screen.getByText(/Read files/, { selector: 'summary .sf-step-preview' });
    fireEvent.click(multiSummary.closest('summary') as HTMLElement);
    expect(await screen.findByText(/Check usage/, { selector: 'pre' })).toBeVisible();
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

  // Shows each approved progress label in the existing live status row.
  it.each([
    [false, { subagents: 0, commands: 0 }, 'Working…'],
    [false, { subagents: 2, commands: 0 }, 'Working… · 2 subagents'],
    [false, { subagents: 0, commands: 1 }, 'Working… · 1 command'],
    [false, { subagents: 2, commands: 1 }, 'Working… · 2 subagents · 1 command'],
    [true, { subagents: 2, commands: 1 }, 'Waiting for 2 subagents and 1 command…'],
    [false, { subagents: 1, commands: 1 }, 'Working… · 1 subagent · 1 command'],
    [true, { subagents: 1, commands: 0 }, 'Waiting for 1 subagent…'],
    [true, { subagents: 0, commands: 1 }, 'Waiting for 1 command…'],
    [true, { subagents: 0, commands: 0 }, 'Waiting…'],
    [false, undefined, 'Working…'],
    [true, undefined, 'Waiting for subagents…'],
  ] as const)(
    'shows progress for waiting=%s, background=%j: %s',
    async (waiting, background, label) => {
      // Arrange automatic counts or a manual snapshot without background data.
      peer((path) =>
        path === 'tasks/orch-alpha'
          ? Response.json({
              ...managed,
              task: { ...managed.task, waiting, background },
              chat: working,
            })
          : undefined,
      );

      // Act by opening the task.
      browse('/tasks/orch-alpha');
      await connect();

      // Assert the exact contract copy is visible and announced as status.
      expect((await screen.findByText(label)).closest('[role="status"]')).toBeVisible();
    },
  );

  // Startup and delivery take precedence even when there is pending work and the task is waiting.
  it.each([
    ['starting', 'dispatching', 'Preparing Plan…'],
    ['working', 'preparing', 'Sending to Plan…'],
    ['working', 'dispatching', 'Sending to Plan…'],
  ])('prefers %s/%s over background progress', async (status, delivery, label) => {
    // Arrange a pending background snapshot overlapping startup or delivery.
    const task = { ...managed.task, waiting: true, background: { subagents: 2, commands: 1 } };
    peer((path) =>
      path === 'tasks/orch-alpha'
        ? Response.json({ ...managed, task, chat: { ...working, status, delivery } })
        : undefined,
    );

    // Act by opening the task.
    browse('/tasks/orch-alpha');
    await connect();

    // Assert only startup or delivery copy is shown.
    expect((await screen.findByText(label)).closest('[role="status"]')).toBeVisible();
    expect(screen.queryByText('Waiting for 2 subagents and 1 command…')).not.toBeInTheDocument();
  });

  // Refreshes progress without history changes and reconciles work missed while disconnected.
  it('updates live progress on cursor-free task changes, Steer and reconnect', async () => {
    // Arrange ongoing work at a fixed history cursor. The peer accepts Steer without retiring any work.
    const task = { ...managed.task, waiting: false, background: { subagents: 2, commands: 1 } };
    const sent: unknown[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha') return Response.json({ ...managed, task, chat: working });
      if (path === 'tasks/orch-alpha/messages' && body.steer_attempt) {
        sent.push(body);
        return Response.json({
          task_id: task.id,
          operation_id: body.operation_id,
          kind: 'steer',
          disposition: 'completed',
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const status = (await screen.findByText('Working… · 2 subagents · 1 command')).closest(
      '[role="status"]',
    );
    expect(status).toBeVisible();

    // Act and assert: a cursor-free invalidation updates the same row when work parks.
    task.waiting = true;
    changed();
    expect(await screen.findByText('Waiting for 2 subagents and 1 command…')).toBeVisible();
    expect(status).toHaveTextContent(/^Waiting for 2 subagents and 1 command…$/);

    // Act and assert: accepted Steer resumes work while preserving both counts.
    await chooseMode('Steer');
    const field = screen.getByLabelText('Instruction');
    typeText(field, 'Focus on tests');
    const steer = screen.getByRole('button', { name: 'Steer ↵' });
    await waitFor(() => expect(steer).toBeEnabled());
    fireEvent.click(steer);
    await waitFor(() =>
      expect(sent).toEqual([
        expect.objectContaining({ text: 'Focus on tests', steer_attempt: 11 }),
      ]),
    );
    task.waiting = false;
    changed();
    await waitFor(() => expect(status).toHaveTextContent(/^Working… · 2 subagents · 1 command$/));

    // Act and assert: a partial result leaves one of each kind, then work parks again.
    task.background.subagents = 1;
    changed();
    await waitFor(() => expect(status).toHaveTextContent(/^Working… · 1 subagent · 1 command$/));
    task.waiting = true;
    changed();
    await waitFor(() =>
      expect(status).toHaveTextContent(/^Waiting for 1 subagent and 1 command…$/),
    );

    // Act: miss a result while disconnected; the daemon rejects the earlier metadata cut.
    act(() => StubEventSource.instances.at(-1)?.emitError());
    task.background.subagents = 0;
    task.waiting = false;
    await connect({ mismatch: true });

    // Assert that reconnect refreshes the same row and cursor from the authoritative snapshot.
    await waitFor(() => expect(status).toHaveTextContent(/^Working… · 1 command$/));
  });

  // Clears the live row on every settlement and while an accepted stop is in flight.
  it.each([
    ['completion', { status: 'ready', outcome: 'completed' }],
    ['failure', { status: 'failed', outcome: 'failed', error: 'Delivery failed' }],
    ['stop in flight', { status: 'working', stopping: true }],
    ['stopped settlement', { status: 'ready', outcome: 'stopped' }],
  ] as const)('clears live progress on %s', async (_phase, transition) => {
    // Arrange a visible waiting row. Terminal and stopping snapshots no longer include counts.
    let settled = false;
    peer((path) => {
      if (path !== 'tasks/orch-alpha') return;
      return Response.json(
        settled
          ? { ...managed, chat: { ...ready, ...transition } }
          : {
              ...managed,
              task: { ...managed.task, waiting: true, background: { subagents: 1, commands: 0 } },
              chat: working,
            },
      );
    });
    browse('/tasks/orch-alpha');
    await connect();
    const status = (await screen.findByText('Waiting for 1 subagent…')).closest('[role="status"]');
    expect(status).toBeVisible();

    // Act by publishing the lifecycle change.
    settled = true;
    changed();

    // Assert progress disappears rather than switching to a fallback label.
    await waitFor(() => expect(status).not.toBeInTheDocument());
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
    const firstWait = (await screen.findAllByRole('img', { name: /Wait: succeeded/ }))[0];
    const waitSummary = firstWait?.closest('summary');
    if (!waitSummary) throw new Error('Missing wait disclosure');
    fireEvent.click(waitSummary);
    expect(await screen.findByText('Stopped')).toBeVisible();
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
    const toolSummary = entries[1]?.querySelector('summary');
    if (!toolSummary) throw new Error('Missing tool disclosure');
    fireEvent.click(toolSummary);
    await waitFor(() => {
      expect(entries[1]).toHaveTextContent('web');
      expect(entries[1]).toHaveTextContent('raw result');
    });
    expect(entries.at(-1)).not.toHaveTextContent('Stopped');
    // A snapshot folds results at invocation, which can now be on a previous page.
    if (!paged) await refresh();
    expect(screen.getAllByText('Stopped')).toHaveLength(1);
    expect(screen.getAllByText('Timed out')).toHaveLength(1);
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
    fireEvent.contextMenu(reply, { button: 2, clientX: 80, clientY: 60 });
    fireEvent.click(await screen.findByRole('menuitem', { name: /Copy message/ }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('letters'));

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
    let recoveryReads = 0;
    // Once folded, an older fragment should not be read again on a live update.
    const fragment = activity(6, 'text', 'ear', true, 1);
    const readFragment = vi.fn(() => fragment.chat);
    peer((path) => {
      if (path !== 'tasks/orch-alpha') return;
      if (reset) recoveryReads++;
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
    expect(Object.fromEntries(new URL(stream?.url ?? '/', location.origin).searchParams)).toEqual({
      task: 'orch-alpha',
      after_seq: '9',
      task_digest: 'boot:task',
      fleet_cut: 'boot:1:1',
      outcomes_cut: 'boot:1',
      monitor: 'true',
    });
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
    fireEvent.contextMenu(final, { button: 2, clientX: 80, clientY: 60 });
    fireEvent.click(await screen.findByRole('menuitem', { name: /Copy message/ }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(markdown));
    // Act by reopening before the server delivers its reset and registry frames.
    await act(async () => {
      reset = true;
      stream?.emitError();
      stream?.emitOpen({ synced: false });
      stream?.emitEvent('stream_synced', { boot_id: 'boot', task_synced: false });
    });
    expect(recoveryReads).toBe(0);
    await act(async () => {
      stream?.emitEvent('task_reset', {});
      stream?.emitEvent('workspace_changed', { rev: 2 });
    });
    // Assert a single cut and one new viewport, rather than a second workspace-triggered read.
    await waitFor(() => expect(screen.getByText('Recovered')).toBeVisible());
    await waitFor(() => expect(StubEventSource.instances.at(-1)?.url).toContain('after_seq=21'));
    expect(recoveryReads).toBe(1);
  });
});
