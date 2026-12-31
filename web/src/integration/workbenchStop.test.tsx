import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { browse, PRIOR_DAY_ISO, StubEventSource, task } from '../test/shell';
import { connect, managed, peer, ready, typeText } from '../test/workbench';

describe('Managed workbench', () => {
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
    const inspector = within(screen.getByRole('complementary', { name: 'Inspector' }));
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
    // Act: inspect the persisted refusal from the session header.
    const restored = within(screen.getByLabelText('Session detail'));
    const warning = await restored.findByRole('button', { name: 'Stop issues' });
    fireEvent.click(warning);
    // Assert inspection does not resubmit the stop.
    const details = await screen.findByRole('tooltip');
    expect(details).toHaveTextContent(/Lead.*still be running.*interrupt refused/i);
    expect(posts).toHaveLength(1);

    // Act: lose confirmation of the already mounted parent chat.
    parentUnavailable = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    await screen.findByText('Data out of date');
    expect(screen.queryByText('Parent temporarily unavailable')).toBeNull();
    // Assert the retained warning remains visible but cannot authorize another stop.
    await waitFor(() => expect(screen.getByText(/may still be running/)).toBeVisible());
    fireEvent.click(warning);
    await waitFor(() => expect(screen.queryByRole('tooltip')).toBeNull());
    const retry = restored.getByRole('button', { name: 'Retry stop' });
    expect(retry).toBeDisabled();
    fireEvent.click(retry);
    expect(screen.queryByRole('tooltip')).toBeNull();
    expect(posts).toHaveLength(1);

    // Act: switch sessions with the parent still unconfirmed.
    const restoredInspector = within(screen.getByRole('complementary', { name: 'Inspector' }));
    fireEvent.click(restoredInspector.getByRole('button', { name: /Sibling/ }));
    // Assert the sibling does not inherit the retained warning.
    await restored.findByText('Sibling', { selector: 'strong' });
    expect(restored.queryByRole('button', { name: 'Stop issues' })).toBeNull();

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
    // Assert the retry creates a fresh operation and clears the stop notification.
    await waitFor(() => expect(restored.queryByRole('button', { name: 'Stop issues' })).toBeNull());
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
    const warning = await screen.findByRole('button', { name: 'Stop issues' });
    expect(screen.getByRole('button', { name: 'Stopping…' })).toBeDisabled();
    finished = true;
    // Assert only the unresolved member needs attention after settlement.
    const retry = await screen.findByRole('button', { name: 'Retry stop' }, { timeout: 3000 });
    expect(retry).toBeEnabled();
    // Act: review the retry scope without submitting a new operation.
    fireEvent.click(retry);
    // Assert a branch retry still needs explicit confirmation.
    expect(await screen.findByRole('button', { name: 'Stop chat' })).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    // Act: open the warning in the chat header.
    fireEvent.click(warning);
    const issues = await screen.findByRole('tooltip');
    // Assert the warning identifies the failed member and the chat retains its own status.
    expect(issues).toHaveTextContent(/Lead.*still be running.*cannot cancel/);
    expect(screen.queryByText(/\bstopped\s+by\b/i)).toBeNull();
    const header = screen.getByRole('main').querySelector('header') as HTMLElement;
    expect(within(header).getByRole('img', { name: 'Stopped' })).toBeVisible();
    expect(screen.queryByText('released')).toBeNull();
    // Assert the issue provides direct access to the affected subagent.
    expect(screen.getByRole('button', { name: 'Review subagent Lead' })).toBeEnabled();

    // Another tab cleaned up the resource. The original failure is still historical fact.
    cleaned = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    await waitFor(() => expect(issues).not.toHaveTextContent('still be running'));
    expect(issues).toHaveTextContent('cannot cancel');
    fireEvent.click(warning);
    expect(posts).toHaveLength(0);
    restarted = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    expect(await screen.findByRole('button', { name: 'Stop' })).toBeEnabled();
    expect(screen.queryByRole('button', { name: 'Stop issues' })).toBeNull();
  });

  // Verifies header Stop stays unavailable during content-free startup while still covering active descendants and turns.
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

    // Act by opening the starting chat before any descendants exist.
    browse('/tasks/orch-alpha');
    await screen.findByLabelText('Instruction');
    await connect();
    expect(await screen.findByText('Preparing Plan…')).toBeVisible();
    await waitFor(() => expect(scopeCalls).toBeGreaterThan(0));

    // Assert neither Cancel nor Stop appears in the header.
    expect(screen.queryByRole('button', { name: /^(Cancel|Stop)$/ })).toBeNull();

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
});
