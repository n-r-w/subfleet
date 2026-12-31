import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import * as idb from 'idb-keyval';
import { describe, expect, it, vi } from 'vitest';
import type { StoredLocal } from '../state/workbenchJournal';
import {
  changed,
  chooseMode,
  controls,
  pasteScreenshot,
  starting,
  working,
} from '../test/composer';
import { browse, PRIOR_DAY_ISO, StubEventSource, task } from '../test/shell';
import { connect, managed, managedTask, peer, ready, typeText } from '../test/workbench';

vi.mock('idb-keyval', { spy: true });

describe('Managed composer', () => {
  // CodeMirror Enter must reach the synchronous reservation even before the UI can disable Send.
  it('sends one durable submission for two immediate Enter presses', async () => {
    // Arrange a ready editor and a peer that checks durability at the POST boundary.
    const posts: string[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha') return Response.json(managed);
      if (!path.endsWith('/messages')) return undefined;
      const id = body.operation_id ?? '';
      return idb.get<StoredLocal>(key).then((record) => {
        expect(record?.pending[id]?.source?.text).toBe('immediate');
        posts.push(id);
        return Response.json({ task_id: task.id, operation_id: id, disposition: 'completed' });
      });
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    await waitFor(() => expect(field).toHaveAttribute('contenteditable', 'true'));
    typeText(field, 'immediate');
    await waitFor(() => expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled());
    const tab =
      sessionStorage.getItem('subfleet:tab') ?? sessionStorage.getItem('subfleet:live-tab');
    const key = `workbench:${tab}`;
    await waitFor(async () =>
      expect((await idb.get<StoredLocal>(key))?.drafts[task.id]?.text).toBe('immediate'),
    );
    const real = await vi.importActual<typeof idb>('idb-keyval');
    let commit!: () => void;
    const beforeCommit = new Promise<void>((resolve) => {
      commit = resolve;
    });
    vi.mocked(idb.set).mockImplementationOnce(async (name, value, store) => {
      await beforeCommit;
      await real.set(name, value, store);
    });

    // Act by pressing Enter twice in the same editor turn while storage is waiting.
    act(() => {
      fireEvent.keyDown(field, { key: 'Enter' });
      fireEvent.keyDown(field, { key: 'Enter' });
    });

    // Assert neither Enter dispatched before the journal write.
    expect(posts).toEqual([]);
    expect((await idb.get<StoredLocal>(key))?.pending).toEqual({});

    // Act by allowing the reservation to commit.
    await act(async () => commit());

    // Assert the original instruction was delivered once and the editor was cleared.
    await waitFor(() => expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe(''));
    expect(posts).toHaveLength(1);
  });

  // An explicit restore selects the same skill once, even if discovery finishes later.
  it.each(['ready', 'missing', 'standalone'])(
    'recovers a refused skill with a %s catalog entry after reconnect',
    async (entry) => {
      // Arrange a skill sent before the session reopens.
      const skill = {
        name: '/review',
        kind: 'prompt_bound',
        description: 'Review',
        source: 'peer',
      };
      const sent: unknown[] = [];
      let revision = 4;
      peer((path, body) => {
        if (path === 'tasks/orch-alpha') {
          const commands =
            revision !== 5 || entry === 'ready'
              ? [skill]
              : entry === 'missing'
                ? []
                : [{ ...skill, kind: 'standalone' }];
          return Response.json({
            ...managed,
            chat: {
              ...ready,
              epoch: revision === 4 ? 1 : 2,
              controls: {
                ...controls,
                queue: [],
                can_queue: false,
                commands,
                capability_revision: revision,
              },
            },
          });
        }
        if (path.endsWith('/messages')) {
          sent.push(body);
          revision = 5;
          return Response.json({
            task_id: task.id,
            operation_id: body.operation_id,
            kind: 'send',
            disposition: 'admitted',
            delivery: 'preparing',
            attempt_id: 12,
          });
        }
        if (path.startsWith('operations/'))
          return Response.json({
            task_id: task.id,
            operation_id: path.split('/')[1],
            kind: 'send',
            disposition: 'failed',
            delivery: 'refused',
            attempt_id: 12,
          });
      });
      browse('/tasks/orch-alpha');
      await connect();
      const field = await screen.findByLabelText('Instruction');
      const send = () => screen.getByRole('button', { name: 'Send ↵' });
      typeText(field, '/review changes');
      await waitFor(() => expect(send()).toBeEnabled());
      fireEvent.click(send());
      const restore = await screen.findByRole('button', { name: 'Restore draft' });

      // Act: restore without manually selecting the skill again.
      fireEvent.click(restore);

      // Assert no implicit retry or conversion to prose or a standalone command.
      expect(field).toHaveTextContent('/review changes');
      expect(sent).toHaveLength(1);
      if (entry !== 'ready') {
        expect(send()).toBeDisabled();
        // Act: the current session finally advertises the skill.
        revision = 6;
        changed();
      }
      // Assert explicit retry uses the current session and preserves the arguments.
      await waitFor(() => expect(send()).toBeEnabled());
      fireEvent.click(send());
      await waitFor(() =>
        expect(sent[1]).toMatchObject({
          text: '/review changes',
          binding: {
            token: '/review',
            kind: 'prompt_bound',
            epoch: 2,
            capability_revision: entry === 'ready' ? 5 : 6,
          },
        }),
      );
    },
  );

  it.each(['acknowledged', 'uncertain'])(
    'does not present %s delivery as refusal when a turn fails',
    async (delivery) => {
      let settled = false;
      peer((path, body) => {
        if (path === 'tasks/orch-alpha' && settled)
          return Response.json({
            ...managed,
            chat: {
              ...ready,
              status: 'failed',
              error: 'interrupted',
              can_send: false,
              can_open: true,
              attempt_id: 1,
              delivery,
              outcome: 'failed',
            },
            timeline: [
              {
                cursor: 1,
                kind: 'turn_finished',
                created_at: PRIOR_DAY_ISO,
                outcome: 'failed',
                chat: { attempt_id: 1, item_id: 'result', error: 'interrupted' },
              },
            ],
          });
        if (body.operation_id)
          return Response.json({
            task_id: task.id,
            kind: 'send',
            disposition: 'failed',
            attempt_id: 1,
            delivery,
            error: 'interrupted',
          });
      });
      browse('/tasks/orch-alpha');
      await connect();
      const field = await screen.findByLabelText('Instruction');
      typeText(field, 'Start');
      await waitFor(() => expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled());
      fireEvent.keyDown(field, { key: 'Enter' });
      fireEvent.click(await screen.findByText('Technical details'));
      expect(await screen.findByText(/interrupted/)).toBeVisible();
      expect(screen.queryByText(/Not delivered/)).toBeNull();
      if (delivery === 'uncertain') expect(screen.getByText(/Delivery uncertain/)).toBeVisible();
      expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe(
        delivery === 'acknowledged' ? '' : 'Start',
      );
      // The persisted result and the operation receipt report the same failure.
      settled = true;
      changed();
      expect(await screen.findByText('Resume chat')).toBeVisible();
      fireEvent.click(screen.getByText('Technical details'));
      expect(screen.getByText('interrupted')).toBeVisible();
      expect(screen.getAllByText(/interrupted/)).toHaveLength(1);
      expect(screen.getAllByRole('alert')).toHaveLength(1);
      if (delivery === 'uncertain') expect(screen.getByText(/Delivery uncertain/)).toBeVisible();
      else expect(screen.getByText(/Accepted/)).toBeVisible();
    },
  );

  it('allows a follow-up during native delivery without duplicating the submitted draft or losing a later refusal', async () => {
    const sent: string[] = [];
    let active = false;
    let refused = false;
    peer((path, body) => {
      if (path === 'tasks/orch-alpha' && active)
        return Response.json({ ...managed, chat: { ...working, delivery: 'dispatching' } });
      if (path.startsWith('operations/'))
        return Response.json({
          task_id: task.id,
          disposition: refused ? 'failed' : 'admitted',
          error: refused ? 'Native refusal' : undefined,
          attempt_id: 11,
        });
      if (body.operation_id) {
        active = true;
        sent.push(body.text ?? '');
        return Response.json({
          task_id: task.id,
          operation_id: body.operation_id,
          attempt_id: 11,
          disposition: path.endsWith('messages') ? 'admitted' : 'completed',
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    typeText(field, 'First');
    await waitFor(() => expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled());
    fireEvent.keyDown(field, { key: 'Enter' });
    const queue = await screen.findByRole('button', { name: 'Queue ↵' });
    await waitFor(() => expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe(''));
    expect(screen.queryByText(/Sending message/i)).toBeNull();
    expect(queue).toBeDisabled();
    typeText(field, 'Second');
    await waitFor(() => expect(queue).toBeEnabled());
    fireEvent.click(queue);
    await waitFor(() => expect(sent).toEqual(['First', 'Second']));
    act(() => StubEventSource.instances.at(-1)?.emitError());
    refused = true;
    await connect();
    fireEvent.click(await screen.findByText('Technical details'));
    expect(await screen.findByText(/Native refusal/)).toBeVisible();
    expect(screen.getByText('First')).toBeInTheDocument();
  });

  // Both startup and post-discovery refusal of a cold send reconcile on SSE and recover text and images.
  it.each(['ready', 'failed'])('restores a refused starting send in a %s chat', async (status) => {
    // Arrange a released chat whose cold send enters starting/preparing before failing or being refused.
    const error = status === 'failed' ? 'Launch timed out' : 'Selected model rejects images';
    const image = { id: 'refused-part', media_type: 'image/png', size: 8, width: 1, height: 1 };
    const receipt = {
      task_id: task.id,
      attempt_id: 12,
      epoch: 1,
      item_id: 1,
      placement_cursor: 10,
      accepted_at: PRIOR_DAY_ISO,
      images: [image],
    };
    let phase: 'idle' | 'pending' | 'refused' | 'reopened' | 'ready' = 'idle';
    let sendId: string | undefined;
    peer((path, body) => {
      if (path === 'tasks/orch-alpha') {
        const chat =
          phase === 'idle'
            ? {
                ...ready,
                status: 'released',
                attempt_id: 0,
                controls: { ...controls, queue: [], can_queue: false },
              }
            : phase === 'refused'
              ? {
                  ...ready,
                  ...receipt,
                  status,
                  error,
                  delivery: 'refused',
                  can_send: status === 'ready',
                  can_open: status === 'failed',
                  controls: { ...starting.controls, models: controls.models, images: undefined },
                }
              : phase === 'ready'
                ? {
                    ...ready,
                    epoch: 2,
                    attempt_id: 0,
                    controls: { ...controls, queue: [], can_queue: false },
                  }
                : {
                    ...starting,
                    epoch: phase === 'reopened' ? 2 : 1,
                    attempt_id: phase === 'reopened' ? 0 : 12,
                    delivery: phase === 'pending' ? 'preparing' : undefined,
                    can_send: false,
                    controls: { ...starting.controls, can_queue: phase === 'pending' },
                  };
        return Response.json({
          ...managed,
          chat,
          cursor: phase === 'idle' ? managed.cursor : 10,
          timeline:
            phase === 'idle'
              ? []
              : [
                  {
                    cursor: 10,
                    kind: 'ordinary_posted',
                    created_at: PRIOR_DAY_ISO,
                    outgoing: {
                      origin: 'ordinary',
                      attempt_id: 12,
                      item_id: 'input',
                      message_id: 1,
                      operation_id: sendId,
                      text: 'First',
                      images: [image],
                      file_links: [],
                      accepted_at: PRIOR_DAY_ISO,
                      pending_delivery: phase === 'pending',
                      exception:
                        phase === 'pending'
                          ? undefined
                          : { status: 'not_delivered', diagnostic: error },
                    },
                  },
                ],
        });
      }
      if (path.endsWith('/messages')) {
        sendId = body.operation_id;
        phase = 'pending';
        return Response.json({ ...receipt, disposition: 'admitted', delivery: 'preparing' });
      }
      if (path.endsWith('/images/refused-part')) return new Response('original image bytes');
      if (path.endsWith('/open')) {
        phase = 'reopened';
        return Response.json({ task_id: task.id, disposition: 'completed' });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    typeText(field, 'First');
    await pasteScreenshot(field);
    const send = screen.getByRole('button', { name: 'Send ↵' });
    await waitFor(() => expect(send).toBeEnabled());
    fireEvent.click(send);
    await screen.findByRole('button', { name: 'Queue ↵' });
    expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe('');

    // Act: publish the failure with no reconnect or polling interval elapsed.
    phase = 'refused';
    changed();

    // Assert the posted message alone owns recovery and the original diagnostic.
    await screen.findByRole('button', { name: 'Send ↵' });
    fireEvent.click(await screen.findByRole('button', { name: 'Not delivered' }));
    expect(screen.getAllByText(error)).toHaveLength(1);
    const original = within(
      screen.getByText('First', { selector: 'pre' }).closest('article') as HTMLElement,
    );
    expect(original.getByRole('button', { name: 'Restore draft' })).toBeVisible();
    expect(original.getByRole('img', { name: 'Attachment 1' })).toBeVisible();

    // Act: restore the input, then either correct it on the live handle or reopen the chat.
    fireEvent.click(screen.getByRole('button', { name: 'Restore draft' }));
    await waitFor(() => expect(screen.getByLabelText('Instruction')).toHaveTextContent('First'));
    expect(screen.getAllByRole('img', { name: 'Attachment 1' })).toHaveLength(2);
    if (status === 'failed') {
      expect(screen.getByLabelText('Instruction')).toHaveAttribute('aria-disabled', 'false');
      expect(screen.queryByText(/Images unavailable/)).toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'Resume chat' }));
      // Assert reopened idle starting keeps the restored image draft while Send waits for readiness.
      await waitFor(() =>
        expect(screen.getByLabelText('Instruction')).toHaveAttribute('aria-disabled', 'false'),
      );
      expect(screen.getByRole('button', { name: 'Send ↵' })).toBeDisabled();
      expect(screen.queryByText(/Images unavailable/)).toBeNull();
      phase = 'ready';
      changed();
    } else {
      expect(screen.getByRole('combobox', { name: 'Model' })).toBeEnabled();
      expect(screen.getByRole('button', { name: 'Send ↵' })).toBeDisabled();
      fireEvent.click(screen.getByRole('button', { name: 'Remove image 1' }));
    }

    // Assert the draft is ready to send again, retaining its image after readiness.
    await waitFor(() => expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled());
    expect(screen.getByLabelText('Instruction')).toHaveTextContent('First');
    if (status === 'failed')
      expect(screen.getAllByRole('img', { name: 'Attachment 1' })).toHaveLength(2);
  });

  // A preferred mode applies again after remount and adapts to live capability changes.
  it('remembers the preferred mode and falls back only for unsupported sessions', async () => {
    // Arrange a chat that initially supports steering.
    let supported = true;
    peer((path) =>
      path === 'tasks/orch-alpha'
        ? Response.json({
            ...managed,
            chat: { ...working, controls: { ...controls, steer: supported } },
          })
        : undefined,
    );
    const first = browse('/tasks/orch-alpha');
    await connect();
    await screen.findByText('Queue ↵');
    expect(screen.queryByRole('button', { name: /Steer/ })).toBeNull();
    await chooseMode('Steer');
    expect(screen.queryByText('Queue ↵')).toBeNull();
    first.unmount();
    browse('/tasks/orch-alpha');
    await connect();
    await screen.findByText('Steer ↵');
    // Act: lose support while the preference remains Steer.
    supported = false;
    changed();
    await screen.findByText('Queue ↵');
    // Assert unsupported steering switches cleanly to Queue without extra toolbar notes.
    expect(screen.queryByText('Steer ↵')).toBeNull();
    expect(screen.queryByRole('note')).toBeNull();
  });

  it.each(['Queue', 'Steer'])(
    'keeps %s usable during streaming refresh but waits for reconnect reconciliation',
    async (mode) => {
      let release!: () => void;
      const pending = new Promise<void>((resolve) => {
        release = resolve;
      });
      let hold = false;
      let reads = 0;
      peer((path) => {
        if (path !== 'tasks/orch-alpha') return;
        const snapshot = () => Response.json({ ...managed, chat: working });
        if (!hold) return snapshot();
        reads++;
        return pending.then(() =>
          Response.json({ error: 'Snapshot unavailable' }, { status: 503 }),
        );
      });
      browse('/tasks/orch-alpha');
      await connect();
      const field = await screen.findByLabelText('Instruction');
      if (mode === 'Steer') await chooseMode(mode);
      const button = screen.getByRole('button', { name: `${mode} ↵` });
      typeText(field, 'Focus');

      hold = true;
      changed();
      await waitFor(() => expect(reads).toBe(1));
      typeText(field, 'Focus on tests');
      expect(button).toBeEnabled();

      act(() => StubEventSource.instances.at(-1)?.emitError());
      expect(button).toBeDisabled();
      await connect({ mismatch: true });
      await waitFor(() => expect(reads).toBe(2));
      act(() =>
        StubEventSource.instances.at(-1)?.emitEvent('task_activity', {
          cursor: 10,
          kind: 'turn_started',
          created_at: PRIOR_DAY_ISO,
        }),
      );
      expect(button).toBeDisabled();
      hold = false;
      release();
      await screen.findByText('Data out of date');
      expect(screen.queryByText(/Snapshot unavailable/)).toBeNull();
      act(() =>
        StubEventSource.instances.at(-1)?.emitEvent('task_activity', {
          cursor: 11,
          kind: 'turn_finished',
          created_at: PRIOR_DAY_ISO,
        }),
      );
      typeText(field, 'Continue drafting');
      expect(button).toBeDisabled();
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      await waitFor(() => expect(button).toBeEnabled());
      expect(field.textContent).toBe('Continue drafting');
    },
  );

  it('never retargets a held Steer or converts a rejected correction to queue', async () => {
    let attempt = 11;
    const sent: unknown[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...working,
            attempt_id: attempt,
            controls: { ...controls, can_steer: attempt !== 12 },
          },
        });
      if (body.operation_id) {
        sent.push([path, body]);
        return Response.json({
          task_id: task.id,
          operation_id: body.operation_id,
          kind: path.endsWith('queue') ? 'queue' : 'steer',
          disposition: path.endsWith('queue') ? 'completed' : 'failed',
          error: path.endsWith('queue') ? undefined : 'Turn ended',
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    await chooseMode('Steer');
    typeText(field, 'Focus');
    await waitFor(() => expect(screen.getByRole('button', { name: 'Steer ↵' })).toBeEnabled());
    fireEvent.pointerDown(screen.getByRole('button', { name: 'Steer ↵' }));
    attempt = 12;
    changed();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Steer ↵' })).toBeDisabled());
    expect(screen.queryByRole('button', { name: 'Queue ↵' })).toBeNull();
    attempt = 13;
    changed();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Steer ↵' })).toBeEnabled());
    fireEvent.click(screen.getByRole('button', { name: 'Steer ↵' }), { detail: 1 });
    fireEvent.keyDown(field, { key: 'Enter' });
    fireEvent.click(await screen.findByText('Technical details'));
    expect(await screen.findByText(/Turn ended/)).toBeVisible();
    expect(sent).toEqual([
      [
        'tasks/orch-alpha/messages',
        {
          operation_id: expect.any(String),
          text: 'Focus',
          epoch: 1,
          capability_revision: 4,
          steer_attempt: 13,
        },
      ],
    ]);
    expect(field.textContent).toBe('Focus');

    // Queue unrelated work. It must not consume the failed correction.
    await chooseMode('Queue');
    typeText(field, 'Unrelated');
    fireEvent.click(screen.getByRole('button', { name: /Queue ↵/ }));
    await waitFor(() => expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe(''));
    expect(screen.getByText('Focus')).toBeInTheDocument();
    fireEvent.click(screen.getByText('Original message'));
    fireEvent.click(screen.getByRole('button', { name: 'Restore draft' }));
    expect(field.textContent).toBe('Focus');
    expect(screen.queryByText(/Not delivered/)).toBeNull();
    expect(sent).toHaveLength(2);
  });

  // Cold-sending shows the receipt placement immediately without another bubble or Sending pill.
  it('shows a pending cold send and bottom progress without duplicate Sending badges on the message', async () => {
    // Arrange a released chat with retained settings that enters starting/preparing on cold Send.
    let phase: 'idle' | 'starting' | 'dispatching' | 'ready' = 'idle';
    const desired = { model: 'Vision', thinking: 'low' };
    const posts: string[] = [];
    let operation = '';
    const image = { id: 'cold-part', media_type: 'image/png', width: 10, height: 10, size: 20 };
    const placement = (pending: boolean) => ({
      cursor: 10,
      kind: 'ordinary_posted',
      created_at: PRIOR_DAY_ISO,
      outgoing: {
        origin: 'ordinary',
        attempt_id: 1,
        item_id: 'prompt',
        message_id: 2,
        operation_id: operation,
        text: 'Ping cold chat',
        images: [image],
        file_links: [],
        accepted_at: PRIOR_DAY_ISO,
        pending_delivery: pending,
      },
    });
    peer((path, body) => {
      if (path === 'tasks/orch-alpha') {
        const taskInfo = { ...managedTask, configuration: 'antigravity' };
        if (phase === 'idle') {
          return Response.json({
            ...managed,
            task: taskInfo,
            timeline: [],
            chat: {
              ...ready,
              status: 'released',
              attempt_id: 0,
              controls: { ...controls, desired, queue: [], can_queue: false },
            },
          });
        }
        if (phase === 'starting') {
          return Response.json({
            ...managed,
            task: taskInfo,
            timeline: [],
            chat: {
              ...starting,
              attempt_id: 1,
              delivery: 'preparing',
              can_send: false,
              controls: {
                ...starting.controls,
                can_queue: true,
                desired,
              },
            },
          });
        }
        if (phase === 'dispatching') {
          return Response.json({
            ...managed,
            cursor: 10,
            task: taskInfo,
            timeline: [placement(true)],
            chat: {
              ...ready,
              status: 'working',
              attempt_id: 1,
              delivery: 'dispatching',
              can_send: false,
            },
          });
        }
        return Response.json({
          ...managed,
          cursor: 11,
          task: taskInfo,
          timeline: [placement(false)],
          chat: { ...ready, status: 'ready', attempt_id: 1, delivery: 'acknowledged' },
        });
      }
      if (path.startsWith('operations/'))
        return Response.json({ task_id: task.id, attempt_id: 1, disposition: 'admitted' });
      if (path === 'tasks/orch-alpha/messages' && body.operation_id) {
        posts.push(body.text ?? '');
        operation = body.operation_id;
        phase = 'starting';
        return Response.json(
          {
            task_id: task.id,
            operation_id: body.operation_id,
            disposition: 'admitted',
            attempt_id: 1,
            delivery: 'preparing',
            item_id: 2,
            placement_cursor: 10,
            accepted_at: PRIOR_DAY_ISO,
            images: [image],
          },
          { status: 202 },
        );
      }
    });
    const fetch = vi.mocked(globalThis.fetch);
    localStorage.setItem('subfleet:sending', 'steer');
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');

    // Act: verify the picker is offered, then paste and send a screenshot.
    fireEvent.click(screen.getByRole('button', { name: 'Add' }));
    await waitFor(() =>
      expect(screen.getByRole('menuitem', { name: 'Attach images' })).toBeVisible(),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Add' }));
    typeText(field, 'Ping cold chat');
    await pasteScreenshot(field);
    expect(screen.queryByText(/Images unavailable/)).toBeNull();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled());
    fireEvent.click(screen.getByRole('button', { name: 'Send ↵' }));

    // Assert the pending message bubble and startup progress appear without a duplicate Sending pill.
    expect(
      await screen.findByText('Preparing antigravity…', { selector: '.sf-chat-progress > span' }),
    ).toBeVisible();
    expect(screen.queryByText('Preparing chat…')).toBeNull();
    expect(
      screen.queryByText('Starting…', { selector: '.sf-task-head .sf-view-header-actions *' }),
    ).toBeNull();
    const queue = await screen.findByRole('button', { name: 'Queue ↵' });
    expect(posts).toEqual(['Ping cold chat']);
    const request = fetch.mock.calls.find(([url]) => String(url).endsWith('/messages'))?.[1];
    expect(request?.method).toBe('POST');
    const upload = request?.body;
    expect(upload instanceof FormData && upload.getAll('images')).toEqual([expect.any(File)]);
    const message = (await screen.findByText('Ping cold chat', { selector: 'pre' })).closest(
      '.sf-message',
    );
    expect(message).not.toBeNull();
    expect(
      await within(message as HTMLElement).findByRole('img', { name: 'Attachment 1' }),
    ).toBeVisible();
    expect(screen.queryByText('Sending', { exact: true })).toBeNull();
    expect(screen.getAllByText('Ping cold chat')).toHaveLength(1);
    expect(queue).toBeDisabled();
    expect(screen.queryByRole('button', { name: 'Steer ↵' })).toBeNull();
    expect(screen.queryByRole('combobox', { name: 'Model' })).toBeNull();
    expect(screen.getByText('Vision · low')).toHaveClass('sf-settings-static');

    // Act: transition to working/dispatching with the durable outgoing row.
    phase = 'dispatching';
    changed();

    // Assert progress updates to Sending to antigravity… without adding a Sending pill on the bubble.
    await waitFor(() => {
      expect(screen.getByText('Sending to antigravity…')).toBeVisible();
      expect(screen.getAllByText('Ping cold chat')).toHaveLength(1);
    });
    expect(screen.queryByText('Sending', { exact: true })).toBeNull();

    // Act: settle back to ready.
    phase = 'ready';
    changed();

    // Assert the progress indicator disappears once settled.
    await waitFor(() => expect(screen.queryByText('Sending to antigravity…')).toBeNull());
    expect(screen.queryByText('Preparing antigravity…')).toBeNull();
  });

  it('shows ephemeral startup_status while starting with a full tooltip and clears once ready', async () => {
    // Arrange a starting managed chat that updates its ephemeral startup_status before becoming ready.
    const retryText =
      'Retrying startup (2/4 in 2s) · model catalog unavailable: TLS handshake timeout';
    let startupStatus: string | undefined;
    let status: 'starting' | 'ready' = 'starting';
    const taskInfo = { ...managedTask, configuration: 'antigravity' };
    peer((path) => {
      if (path === 'tasks/orch-alpha') {
        return Response.json({
          ...managed,
          task: taskInfo,
          timeline: [],
          chat:
            status === 'starting'
              ? {
                  ...starting,
                  startup_status: startupStatus,
                }
              : {
                  ...ready,
                  status: 'ready',
                },
        });
      }
    });

    // Act by opening the starting chat before any retry status arrives.
    browse('/tasks/orch-alpha');
    await connect();

    // Assert the default preparing label appears initially.
    const initial = await screen.findByText('Preparing antigravity…', {
      selector: '.sf-chat-progress > span',
    });
    expect(initial).toBeVisible();

    // Act by delivering an ephemeral startup retry status update over SSE.
    startupStatus = retryText;
    changed();

    // Assert the progress row shows the startup retry detail with a full tooltip and adds no transcript rows.
    const retryLabel = await screen.findByText(retryText, {
      selector: '.sf-chat-progress > span',
    });
    expect(retryLabel).toBeVisible();
    expect(retryLabel).toHaveAttribute('title', retryText);
    expect(screen.queryByText('Preparing antigravity…')).toBeNull();

    // Act by transitioning the chat to ready.
    status = 'ready';
    startupStatus = undefined;
    changed();

    // Assert the transient startup status disappears once ready.
    await waitFor(() => expect(screen.queryByText(retryText)).toBeNull());
  });
});
