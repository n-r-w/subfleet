import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { set } from 'idb-keyval';
import { describe, expect, it, vi } from 'vitest';
import type { Controls } from '../api/types';
import { browse, PRIOR_DAY_ISO, StubEventSource, task } from '../test/shell';
import {
  chooseOption,
  connect,
  managed,
  managedTask,
  peer,
  ready,
  typeText,
} from '../test/workbench';

describe('Managed composer', () => {
  const image = { id: 'a/b', size: 50, width: 10, height: 20, media_type: 'image/png' };
  const item = { id: 5, revision: 7, text: 'Review', images: [image] };
  const limits = {
    max_count: 2,
    max_bytes: 1024,
    max_total_bytes: 1536,
    max_pixels: 1000,
    media_types: ['image/png'],
  };
  const controls = {
    queue: [item, { ...item, id: 6, text: 'Later', images: [] }],
    can_queue: true,
    can_resume: false,
    steer: true,
    can_steer: true,
    paused: false,
    queue_revision: 9,
    settings_revision: 3,
    capability_revision: 4,
    models: [{ model: 'Vision', thinking: ['low', 'high'] }],
    effective: { model: 'Vision', thinking: 'low' },
    commands: [
      { name: '/explain', description: '', kind: 'standalone' as const, source: 'reviewer' },
      { name: '/new', description: '', kind: 'standalone' as const, source: 'bad' },
    ],
    images: limits,
  };
  const hostImages = {
    max_count: 4,
    max_bytes: 5 * 1024 * 1024,
    max_total_bytes: 12 * 1024 * 1024,
    max_pixels: 24_000_000,
    media_types: ['image/png', 'image/jpeg'],
  };
  const starting = {
    ...ready,
    status: 'starting',
    can_send: false,
    controls: {
      ...controls,
      can_select_workflow: false,
      queue: [],
      can_queue: false,
      steer: false,
      can_steer: false,
      capability_revision: 0,
      models: [],
      effective: undefined,
      commands: [],
      images: hostImages,
    },
  };
  const working = { ...ready, status: 'working', can_send: false, attempt_id: 11, controls };

  // Paste a PNG and let the preview report its dimensions as it would in the browser.
  async function pasteScreenshot(
    field: HTMLElement,
    scope: Pick<typeof screen, 'findByRole'> = screen,
    index = 1,
  ) {
    // jsdom cannot give its Blob bytes to the native object URL implementation.
    vi.stubGlobal(
      'URL',
      class extends URL {
        static createObjectURL() {
          return 'blob:screenshot';
        }
      },
    );
    const file = new File([Uint8Array.of(137, 80, 78, 71, 13, 10, 26, 10)], 'shot.png', {
      type: 'image/png',
    });
    fireEvent.paste(field, { clipboardData: { files: [file] } });
    const preview = await scope.findByRole('img', { name: `Attachment ${index}` });
    Object.defineProperties(preview, { naturalWidth: { value: 10 }, naturalHeight: { value: 10 } });
    fireEvent.load(preview);
  }
  const changed = () => act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));

  async function chooseMode(mode: string) {
    fireEvent.click(screen.getByLabelText('Settings'));
    fireEvent.click(await screen.findByRole('radio', { name: mode }));
    fireEvent.click(screen.getByLabelText('Settings'));
  }

  // Verifies a held Stop gesture cannot retarget a successor attempt.
  it('never retargets a held Stop to a successor', async () => {
    // Arrange a leaf whose first attempt will be replaced during the gesture.
    let token = 'first';
    const stops: unknown[] = [];
    peer((path, body) => {
      if (path.endsWith('/stop-scope'))
        return Response.json({
          name: 'Plan migration',
          available: true,
          descendants: 0,
          scope_token: token,
          stopping: false,
          operations: token === 'first' ? [] : ['previous'],
        });
      if (path === 'operations/previous')
        return Response.json({
          task_id: task.id,
          disposition: 'completed',
          members: [{ id: task.id, name: 'Previous attempt', disposition: 'stopped' }],
        });
      if (path === 'stops') {
        stops.push(body.scope_token);
        return Response.json({
          task_id: task.id,
          operation_id: body.operation_id,
          disposition: 'completed',
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    await screen.findByLabelText('Instruction');
    const button = () => screen.getByRole('button', { name: 'Stop' });
    await waitFor(() => expect(button()).toBeEnabled());

    // Act: finish the gesture after the new preview and its prior receipt are visible.
    fireEvent.pointerDown(button());
    token = 'successor';
    changed();
    await screen.findByText(/Previous attempt/);
    const current = button();
    fireEvent.pointerUp(current);
    fireEvent.click(current, { detail: 1 });

    // Assert the old gesture did not start a stop.
    expect(current).toBeEnabled();
    expect(stops).toEqual([]);

    // Act and assert a fresh gesture still stops the new leaf directly.
    fireEvent.pointerDown(current);
    fireEvent.pointerUp(current);
    fireEvent.click(current, { detail: 1 });
    await waitFor(() => expect(stops).toEqual(['successor']));
  });

  // Verifies Stop cascade review, cancel, 409 reconfirmation, and preservation of composer draft and images.
  it('reviews a cascade, cancels and reconfirms changed work through header Stop without clearing the draft', async () => {
    const stops: unknown[] = [];
    let paused = false;
    const scope = {
      name: 'Plan migration',
      available: true,
      descendants: 2,
      scope_token: 'first',
      stopping: false,
      operations: [],
    };
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: { ...working, controls: { ...controls, paused } },
        });
      if (path.endsWith('/stop-scope')) return Response.json({ ...scope, available: !paused });
      if (path === 'stops') {
        stops.push(body);
        if (stops.length === 1)
          return Response.json(
            { error: 'Scope changed', scope: { ...scope, descendants: 3, scope_token: 'updated' } },
            { status: 409 },
          );
        paused = true;
        return Response.json({
          task_id: task.id,
          operation_id: body.operation_id,
          kind: 'stop',
          disposition: 'completed',
        });
      }
    });
    browse('/tasks/orch-alpha');
    const field = await screen.findByLabelText('Instruction');
    await connect();
    const stop = await screen.findByRole('button', { name: 'Stop' });
    await waitFor(() => expect(stop).toBeEnabled());
    fireEvent.click(stop);
    expect(screen.getByRole('dialog')).toHaveTextContent(/Plan migration.*2 active/);
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(stops).toHaveLength(0);
    fireEvent.paste(field, {
      clipboardData: { files: [new File(['bad'], 'bad.gif', { type: 'image/gif' })] },
    });
    typeText(field, 'Keep draft');
    fireEvent.click(stop);
    fireEvent.click(await screen.findByRole('button', { name: 'Stop chat' }));
    await waitFor(() => expect(screen.getByRole('dialog')).toHaveTextContent(/3 active/));
    expect(stops).toHaveLength(1);
    fireEvent.click(screen.getByRole('button', { name: 'Stop chat' }));
    expect(await screen.findByRole('img', { name: 'Queue paused' })).toBeVisible();
    expect(screen.queryByText('Paused')).toBeNull();
    expect(stops).toEqual(
      ['first', 'updated'].map((scope_token) => ({
        scope_token,
        task_id: task.id,
        operation_id: expect.any(String),
      })),
    );
    expect(screen.getByLabelText('Remove image 1')).toBeInTheDocument();
    expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe('Keep draft');
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull());
  });

  // Acquire before editing and reuse the same owner across a switch and cancel.
  it.each([202, 409])(
    'confirms a pause before editing and refreshes on conflict (%i)',
    async (status) => {
      // Arrange a delayed response for the initial acquisition.
      let paused = false;
      let owner = '';
      let requests = 0;
      let finish!: (response: Response) => void;
      const reply = new Promise<Response>((resolve) => {
        finish = resolve;
      });
      const posts: unknown[] = [];
      peer((path, body) => {
        if (path === 'tasks/orch-alpha') {
          requests++;
          return Response.json({
            ...managed,
            chat: {
              ...working,
              controls: { ...controls, paused, editing: false, can_resume: paused },
            },
          });
        }
        if (body.operation_id) {
          posts.push([path, body]);
          if (path.endsWith('/cancel-edit'))
            return Response.json({ task_id: task.id, disposition: 'completed' });
          owner = String(body.edit_owner);
          return reply;
        }
      });
      browse('/tasks/orch-alpha');
      await connect();
      const edit = () => screen.getAllByRole('button', { name: 'Edit' })[0] as HTMLElement;
      await waitFor(() => expect(edit()).toBeEnabled());
      // Act: open a row before its pause receipt arrives.
      fireEvent.click(edit());
      // Assert no unprotected editor opens.
      expect(screen.queryByLabelText('Queued message')).toBeNull();
      await waitFor(() =>
        expect(posts).toEqual([
          [
            'tasks/orch-alpha/queue/pause',
            {
              operation_id: expect.any(String),
              edit_owner: expect.any(String),
              item_id: 5,
              revision: 7,
            },
          ],
        ]),
      );
      const before = requests;
      paused = status === 202;
      finish(
        Response.json(
          paused
            ? { task_id: task.id, disposition: 'completed', kind: 'pause' }
            : { error: 'queue conflict' },
          { status },
        ),
      );
      await waitFor(() => expect(requests).toBeGreaterThan(before));
      if (!paused) {
        expect(screen.getByText(/already sent/)).toBeVisible();
        expect(screen.queryByLabelText('Queued message')).toBeNull();
        return;
      }
      expect(await screen.findByLabelText('Queued message')).toBeVisible();
      // Assert a snapshot predating pause cannot revoke the newly acknowledged hold.
      expect(screen.getByRole('button', { name: /Save/ })).toBeEnabled();
      // Act: switch in place without releasing ownership.
      expect(screen.queryByRole('button', { name: 'Resume queue' })).toBeNull();
      typeText(screen.getByLabelText('Queued message'), 'Unsaved');
      fireEvent.click(screen.getByLabelText('Remove image 1'));
      fireEvent.click(edit());
      // Assert B is focused and saved A is unchanged.
      expect(screen.getByLabelText('Queued message')).toHaveTextContent('Later');
      expect(screen.getByLabelText('Queued message')).toHaveFocus();
      expect(screen.getByText('Review')).toBeVisible();
      expect(screen.queryByLabelText('Remove image 1')).toBeNull();
      // Act: cancel B under the original hold.
      fireEvent.click(screen.getByText('Cancel'));
      // Assert there was no intervening release or blind resume.
      await waitFor(() => expect(screen.queryByLabelText('Queued message')).toBeNull());
      expect(posts).toHaveLength(2);
      expect(posts[1]).toEqual([
        'tasks/orch-alpha/queue/cancel-edit',
        { operation_id: expect.any(String), edit_owner: owner, item_id: 6, revision: 7 },
      ]);
    },
  );
  // A stop can revoke authority while the local editor is still open.
  it('discards a revoked edit without restarting stopped work', async () => {
    // Arrange a hold that will be superseded after opening the editor.
    let stopped = false;
    const posts: string[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...ready,
            controls: {
              ...controls,
              paused: true,
              editing: !stopped,
              queue_revision: stopped ? 11 : 9,
              can_queue: false,
              can_resume: true,
            },
          },
        });
      if (body.operation_id) {
        posts.push(path);
        if (stopped) return Response.json({ error: 'Hold revoked' }, { status: 409 });
        return Response.json({ task_id: task.id, disposition: 'completed' });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const button = screen.getAllByRole('button', { name: 'Edit' })[0] as HTMLElement;
    await waitFor(() => expect(button).toBeEnabled());
    fireEvent.click(button);
    await screen.findByLabelText('Queued message');
    // Act: Stop wins the race against cancellation.
    stopped = true;
    changed();
    await waitFor(() => expect(screen.getByRole('button', { name: /Save/ })).toBeDisabled());
    fireEvent.click(screen.getByText('Cancel'));
    // Assert the draft closes, leaving recovery to an explicit action.
    await waitFor(() => expect(screen.queryByLabelText('Queued message')).toBeNull());
    expect(screen.getByRole('button', { name: 'Resume queue' })).toBeEnabled();
    expect(posts).toEqual(['tasks/orch-alpha/queue/pause', 'tasks/orch-alpha/queue/cancel-edit']);
  });

  // Exercise edit conflicts, empty messages and retained image IDs across capability loss.
  it('keeps queue edits inline and versioned, rejecting a stale edit from another tab', async () => {
    // Arrange a recovery hold that requires an independent edit owner.
    let owner = '';
    let version = 7;
    let stopped = false;
    const mutations: unknown[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...working,
            status: stopped ? 'stopped' : 'working',
            controls: {
              ...controls,
              paused: true,
              can_queue: !stopped,
              images: stopped ? undefined : limits,
              queue: [{ ...item, revision: version }, controls.queue[1]],
            },
          },
        });
      if (body.operation_id || path.includes('?operation_id=')) {
        if (path.endsWith('/pause')) owner = String(body.edit_owner);
        else if (!path.endsWith('/cancel-edit')) mutations.push([path, body]);
        return Response.json({
          task_id: task.id,
          disposition: 'completed',
          operation_id: body.operation_id,
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const edit = () =>
      fireEvent.click(screen.getAllByRole('button', { name: 'Edit' })[0] as HTMLElement);
    await waitFor(() => expect(screen.getAllByRole('button', { name: 'Edit' })[0]).toBeEnabled());
    edit();
    expect(screen.getByText('Later')).toBeVisible();
    await screen.findByLabelText('Queued message');
    // Act: collapse the queue without cancelling the active edit.
    const toggle = screen.getByRole('button', { name: /Queue 2/ });
    fireEvent.click(toggle);
    // Assert the collapsed queue still signals the edit and reopening restores the draft.
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    expect(toggle).toHaveTextContent('Editing');
    expect(screen.queryByLabelText('Queued message')).toBeNull();
    fireEvent.click(toggle);
    const field = await screen.findByLabelText('Queued message');
    // Act: invalidate the target from another tab.
    typeText(field, 'Replace');
    version++;
    changed();
    const warning = await screen.findByText(/changed in another tab/i);
    expect(warning).toBeVisible();
    expect(warning).toHaveClass('sf-queue-warning');
    fireEvent.keyDown(field, { key: 'Enter' });
    // Assert a stale revision cannot be saved.
    expect(mutations).toHaveLength(0);
    fireEvent.keyDown(field, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByLabelText('Queued message')).toBeNull());
    edit();
    const second = await screen.findByLabelText('Queued message');
    typeText(second, '');
    fireEvent.click(screen.getByLabelText('Remove image 1'));
    expect(screen.getByRole('button', { name: /Save/ })).toBeDisabled();
    fireEvent.keyDown(second, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByLabelText('Queued message')).toBeNull());

    // Stop removes the live upload capability, not the queued image.
    stopped = true;
    changed();
    await waitFor(() => expect(screen.queryByText('Working')).toBeNull());
    edit();
    const third = await screen.findByLabelText('Queued message');
    expect(owner).not.toBe('');
    typeText(third, 'Edit');
    fireEvent.paste(third, {
      clipboardData: { files: [new File(['new'], 'new.png', { type: 'image/png' })] },
    });
    expect(screen.getByRole('button', { name: /Save/ })).toBeDisabled();
    fireEvent.click(screen.getByLabelText('Remove image 2'));
    expect(screen.getByRole('button', { name: /Save/ })).toBeEnabled();
    fireEvent.keyDown(third, { key: 'Enter' });
    await waitFor(() =>
      expect(mutations[0]).toEqual([
        'tasks/orch-alpha/queue/5',
        {
          operation_id: expect.any(String),
          edit_owner: owner,
          text: 'Edit',
          revision: 8,
          image_ids: ['a/b'],
        },
      ]),
    );
    await waitFor(() => expect(screen.getAllByRole('button', { name: 'Remove' })[0]).toBeEnabled());
    fireEvent.click(screen.getAllByRole('button', { name: 'Remove' })[0] as HTMLElement);
    await waitFor(() =>
      expect(mutations[1]).toEqual([
        expect.stringMatching(/^tasks\/orch-alpha\/queue\/5\?operation_id=.+&revision=8$/),
        {},
      ]),
    );
  });

  // A pending save blocks switching and cancelling until its receipt arrives.
  it('blocks switching during a slow image upload and releases the saved preview', async () => {
    // Arrange a delayed upload and track local preview cleanup.
    let finish!: (value: Response) => void;
    const reply = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    const sent: unknown[] = [];
    let owner = '';
    const revoke = vi.fn();
    class BlobURLs extends URL {
      static createObjectURL() {
        return 'blob:upload';
      }
      static revokeObjectURL = revoke;
    }
    vi.stubGlobal('URL', BlobURLs);
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: { ...working, controls: { ...controls, paused: true } },
        });
      if (body.operation_id) {
        if (path.endsWith('/pause')) {
          owner = String(body.edit_owner);
          return Response.json({ task_id: task.id, disposition: 'completed' });
        }
        sent.push(body);
        return reply;
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const edit = () => screen.getAllByRole('button', { name: 'Edit' })[0] as HTMLElement;
    await waitFor(() => expect(edit()).toBeEnabled());
    fireEvent.click(edit());
    const field = await screen.findByLabelText('Queued message');
    typeText(field, 'Replace');
    // Act: attach an image and submit after measurement.
    const pngHeader = Uint8Array.of(137, 80, 78, 71, 13, 10, 26, 10);
    const file = new File([pngHeader], 'test.png', { type: 'image/png' });
    fireEvent.paste(field, { clipboardData: { files: [file] } });
    const preview = await screen.findByRole('img', { name: 'Attachment 2' });
    expect(screen.getByRole('button', { name: /Save/ })).toBeDisabled();
    Object.defineProperties(preview, { naturalWidth: { value: 10 }, naturalHeight: { value: 10 } });
    fireEvent.load(preview);
    fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() =>
      expect(sent[0]).toEqual({
        operation_id: expect.any(String),
        text: 'Replace',
        edit_owner: owner,
        revision: 7,
        image_ids: ['a/b', ''],
      }),
    );
    // Assert Escape cannot release the hold mid-save.
    fireEvent.keyDown(field, { key: 'Escape' });
    expect(screen.getByText('Cancel').closest('button')).toBeDisabled();
    expect(edit()).toBeDisabled();
    finish(Response.json({ task_id: task.id, disposition: 'completed', kind: 'edit' }));
    await waitFor(() => expect(edit()).toBeEnabled());
    fireEvent.click(edit());
    expect(revoke).toHaveBeenCalledWith('blob:upload');
    typeText(await screen.findByLabelText('Queued message'), 'Other');
    expect(screen.getByLabelText('Queued message').textContent).toBe('Other');
    expect(screen.queryByRole('img', { name: 'Attachment 2' })).toBeNull();
  });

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
    const receipt = { task_id: task.id, attempt_id: 12, epoch: 1 };
    let phase: 'idle' | 'pending' | 'refused' | 'reopened' | 'ready' = 'idle';
    let sendId: string | undefined;
    const reads: string[] = [];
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
        return Response.json({ ...managed, chat });
      }
      if (path.endsWith('/messages')) {
        sendId = body.operation_id;
        phase = 'pending';
        return Response.json({ ...receipt, disposition: 'admitted', delivery: 'preparing' });
      }
      if (path.startsWith('operations/')) {
        reads.push(path);
        return Response.json(
          phase === 'refused'
            ? { ...receipt, disposition: 'failed', delivery: 'refused', error }
            : { ...receipt, disposition: 'admitted', delivery: 'preparing' },
        );
      }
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
    await waitFor(() => expect(reads).toEqual([`operations/${sendId}`]));

    // Act: publish the failure with no reconnect or polling interval elapsed.
    phase = 'refused';
    changed();

    // Assert the receipt is checked immediately and recovery does not repeat the chat notice.
    await screen.findByRole('button', { name: 'Send ↵' });
    await waitFor(() => expect(reads).toEqual([`operations/${sendId}`, `operations/${sendId}`]));
    fireEvent.click(await screen.findByText('Technical details'));
    expect(screen.getAllByText(error)).toHaveLength(1);
    const summary = await screen.findByText('Original message');
    expect(screen.getByRole('button', { name: 'Restore draft' })).toBeVisible();
    fireEvent.click(summary);
    const original = within(summary.parentElement as HTMLElement);
    expect(original.getByText('First')).toBeVisible();
    expect(original.getByRole('img', { name: 'Attachment 1' })).toBeVisible();

    // Act: restore the input, then either correct it on the live handle or reopen the chat.
    fireEvent.click(screen.getByRole('button', { name: 'Restore draft' }));
    expect(await screen.findByRole('img', { name: 'Attachment 1' })).toBeVisible();
    expect(screen.getByLabelText('Instruction')).toHaveTextContent('First');
    if (status === 'failed') {
      expect(screen.getByLabelText('Instruction')).toHaveAttribute('aria-disabled', 'true');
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
      expect(await screen.findByRole('img', { name: 'Attachment 1' })).toBeVisible();
  });

  it('allows direct correction during pause, queues during admitted Send and resumes by queue revision', async () => {
    const paused = {
      ...ready,
      controls: { ...controls, paused: true, can_queue: false, can_resume: true },
    };
    let active = false;
    const sent: string[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: active
            ? { ...working, delivery: 'acknowledged', controls: { ...controls, paused: true } }
            : paused,
        });
      if (path.startsWith('operations/'))
        return Response.json({ task_id: task.id, disposition: 'admitted', attempt_id: 11 });
      if (body.operation_id) {
        sent.push(path);
        if (path.endsWith('/messages')) active = true;
        if (path.endsWith('/resume')) expect(body.revision).toBe(9);
        return Response.json({
          task_id: task.id,
          operation_id: body.operation_id,
          attempt_id: 11,
          disposition: active && path.endsWith('/messages') ? 'admitted' : 'completed',
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    typeText(field, 'Fix');
    await waitFor(() => expect(screen.getByRole('button', { name: 'Resume queue' })).toBeEnabled());
    fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() => expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe(''));
    expect(screen.getByRole('button', { name: 'Resume queue' })).toBeDisabled();
    typeText(field, 'Append');
    await waitFor(() => expect(screen.getByRole('button', { name: 'Queue ↵' })).toBeEnabled());
    fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() => expect(sent).toHaveLength(2));
    active = false;
    changed();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Resume queue' })).toBeEnabled());
    const resume = screen.getByRole('button', { name: 'Resume queue' });
    expect(resume).toHaveAttribute('title', 'Resume queue');
    expect(resume).not.toHaveTextContent('Resume');
    fireEvent.click(resume);
    await waitFor(() =>
      expect(sent).toEqual([
        'tasks/orch-alpha/messages',
        'tasks/orch-alpha/queue',
        'tasks/orch-alpha/queue/resume',
      ]),
    );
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

  // Overflow keeps recovery unavailable even if a stale snapshot still advertises Resume.
  it('pins the group diagnostic and blocks resume', async () => {
    // Arrange a blocked queue.
    peer((path) =>
      path === 'tasks/orch-alpha'
        ? Response.json({
            ...managed,
            chat: {
              ...ready,
              controls: {
                ...controls,
                paused: true,
                can_queue: false,
                can_resume: true,
                overflow: 'Reduce group size',
              },
            },
          })
        : undefined,
    );
    // Act: connect and inspect the queue.
    browse('/tasks/orch-alpha');
    await connect();
    // Assert recovery cannot dispatch the oversized group.
    expect(await screen.findByText('Reduce group size')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Resume queue' })).toBeDisabled();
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
      await connect();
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
      await screen.findByText(/Snapshot unavailable/);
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
    await waitFor(() => expect(screen.getByRole('button', { name: 'Steer ↵' })).toBeEnabled());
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

  it.each(['Send', 'Queue'])('waits for a complete next-turn choice before %s', async (action) => {
    // Arrange distinct thinking choices and a model with no advertised levels.
    const active = action === 'Queue';
    const sent: unknown[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...(active ? working : ready),
            controls: {
              ...controls,
              can_queue: active,
              models: [
                ...controls.models,
                { model: 'Deep', thinking: ['max'] },
                { model: 'Auto', thinking: [] },
              ],
            },
          },
        });
      if (body.operation_id) {
        sent.push([path, body]);
        return Response.json({
          task_id: task.id,
          disposition: 'completed',
          operation_id: body.operation_id,
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    typeText(field, 'Proceed');
    const primary = () => screen.getByRole('button', { name: `${action} ↵` });
    await waitFor(() => expect(primary()).toBeEnabled());
    const choose = (value: string) => chooseOption('Model', value);

    // Act: switch to a model without a compatible thinking level.
    await choose('Deep');

    // Assert neither submission gesture sends, while Steer remains independent.
    expect(primary()).toBeDisabled();
    fireEvent.keyDown(field, { key: 'Enter' });
    fireEvent.click(primary());
    expect(screen.getByText('Choose thinking')).toBeVisible();
    if (active) {
      await chooseMode('Steer');
      expect(screen.getByRole('button', { name: 'Steer ↵' })).toBeEnabled();
      await chooseMode('Queue');
    }
    await choose('Vision');
    expect(primary()).toBeEnabled();
    expect(sent).toEqual([]);

    // Act: complete the pair or select a model that supports model-only selection.
    await choose('Deep');
    if (active) await choose('Auto');
    else await chooseOption('Thinking', 'max');

    // Assert submission becomes available after exactly the requested settings were posted.
    await waitFor(() => expect(primary()).toBeEnabled());
    expect(sent).toEqual([
      [
        'tasks/orch-alpha/settings',
        expect.objectContaining({
          model: active ? 'Auto' : 'Deep',
          thinking: active ? '' : 'max',
        }),
      ],
    ]);
    expect(field.textContent).toBe('Proceed');
  });

  it('restores remembered thinking level when switching back from a model without levels', async () => {
    // Arrange a chat whose effective model has thinking levels and another model does not.
    const sent: Array<[string, Record<string, unknown>]> = [];
    let current: Controls = {
      ...controls,
      can_select_workflow: false,
      models: [
        { model: 'gemini-4-neon', thinking: ['low', 'medium', 'high'], images: true },
        { model: 'gemini-helium', thinking: [], images: true },
      ],
      effective: { model: 'gemini-4-neon', thinking: 'high' },
      desired: undefined,
      pending: false,
      settings_revision: 1,
    };
    peer((path, body) => {
      if (path === 'tasks/orch-alpha') {
        return Response.json({ ...managed, chat: { ...ready, controls: current } });
      }
      if (path === 'tasks/orch-alpha/settings' && body.operation_id) {
        sent.push([path, body]);
        const nextModel = String(body.model);
        const nextThinking = String(body.thinking);
        current = {
          ...current,
          effective: { model: nextModel, thinking: nextThinking },
          desired: { model: nextModel, thinking: nextThinking },
          pending: false,
          settings_revision: current.settings_revision + 1,
        };
        return Response.json({
          task_id: task.id,
          disposition: 'completed',
          operation_id: body.operation_id,
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    await waitFor(() => expect(screen.getByLabelText('Model')).toBeEnabled());

    // Act: switch to gemini-helium (no thinking levels), then switch back to gemini-4-neon.
    await chooseOption('Model', 'gemini-helium');
    await waitFor(() => expect(sent).toHaveLength(1));
    changed();
    await waitFor(() => expect(screen.queryByLabelText('Thinking')).toBeNull());
    await chooseOption('Model', 'gemini-4-neon');

    // Assert the previous thinking level is restored immediately without an error prompt.
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]?.[1]).toMatchObject({ model: 'gemini-4-neon', thinking: 'high' });
    expect(screen.queryByText('Choose thinking')).toBeNull();
    expect(screen.queryByText(/Choose a thinking level/i)).toBeNull();
  });

  it('displays effective thinking when a model-only desired override is pending on the same model', async () => {
    // Arrange a pending model-only override matching the effective model that reports medium.
    peer((path) => {
      if (path === 'tasks/orch-alpha') {
        return Response.json({
          ...managed,
          chat: {
            ...ready,
            controls: {
              ...controls,
              models: [
                { model: 'gemini-helium', thinking: ['low', 'medium', 'high'], images: true },
              ],
              effective: { model: 'gemini-helium', thinking: 'medium' },
              desired: { model: 'gemini-helium', thinking: '' },
              pending: true,
            },
          },
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();

    // Assert the Thinking selector displays the effective thinking level instead of a placeholder.
    await waitFor(() => expect(screen.getByLabelText('Thinking')).toBeEnabled());
    expect(screen.getByText('medium', { selector: '.ant-select-content' })).toBeVisible();
    expect(screen.queryByText('Choose thinking')).toBeNull();
  });

  it('locks ready settings until a native command settles', async () => {
    let busy = true;
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...ready,
            can_send: !busy,
            controls: {
              ...controls,
              can_queue: false,
              queue: [],
              active_operation: busy ? 'native' : undefined,
            },
          },
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    await screen.findByLabelText('Instruction');
    for (const name of ['Model', 'Thinking']) expect(screen.getByLabelText(name)).toBeDisabled();
    busy = false;
    changed();
    await waitFor(() => {
      for (const name of ['Model', 'Thinking']) expect(screen.getByLabelText(name)).toBeEnabled();
    });
  });

  it('keeps the last confirmed settings visible as quiet text when no choices are currently available', async () => {
    peer((path) =>
      path === 'tasks/orch-alpha'
        ? Response.json({
            ...managed,
            chat: {
              ...ready,
              status: 'failed',
              can_send: false,
              controls: {
                ...controls,
                can_queue: false,
                models: [],
                pending: true,
                desired: { model: 'Vision', thinking: 'low' },
              },
            },
          })
        : undefined,
    );
    browse('/tasks/orch-alpha');
    await connect();
    expect(await screen.findByText('Vision · low')).toBeVisible();
    expect(screen.queryByText(/unavailable/)).toBeNull();
    expect(screen.queryByLabelText('Model')).toBeNull();
  });
  it('shows effective settings and warns if the saved model disappeared', async () => {
    peer((path) =>
      path === 'tasks/orch-alpha'
        ? Response.json({
            ...managed,
            chat: {
              ...working,
              controls: {
                ...controls,
                pending: true,
                desired: { model: 'Missing', thinking: 'high' },
              },
            },
          })
        : undefined,
    );
    browse('/tasks/orch-alpha');
    await connect();
    expect(await screen.findByText(/Missing.*unavailable/)).toBeVisible();
    expect(screen.getByText('Vision', { selector: '.ant-select-content' })).toBeVisible();
  });
  it('filters models by case-insensitive substring without changing the selection', async () => {
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...ready,
            controls: {
              ...controls,
              models: [...controls.models, { model: 'Deep', thinking: [] }],
            },
          },
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    const model = await screen.findByRole('combobox', { name: 'Model' });
    fireEvent.mouseDown(model);
    await waitFor(() => expect(screen.getByRole('option', { name: 'Vision' })).toBeVisible());
    const search = screen.getByLabelText('Filter models');
    fireEvent.change(search, { target: { value: 'Ee' } });
    expect(await screen.findByRole('option', { name: 'Deep' })).toBeVisible();
    expect(screen.queryByRole('option', { name: 'Vision' })).toBeNull();
    const thinking = screen.getByRole('combobox', { name: 'Thinking' });
    fireEvent.mouseDown(thinking);
    expect(thinking).toHaveAttribute('aria-expanded', 'true');
    await waitFor(() => expect(model).toHaveAttribute('aria-expanded', 'false'));
    expect(screen.getByText('Vision', { selector: '.ant-select-content' })).toBeVisible();
  });

  // Header workflow selection must preserve draft text and images while requiring replacement confirmation.
  it('keeps effective thinking until confirmed and requires workflow replacement confirmation from the header', async () => {
    // Arrange a managed task with an active workflow.
    let active = true;
    const sent: unknown[] = [];
    const run = {
      run_id: 'r1',
      workflow_id: 'plan',
      revision: 4,
      status: 'active',
      stage_id: 'test',
    };
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          task: { ...managedTask, workflow: run },
          workflows: [run],
          chat: {
            ...(active ? working : ready),
            controls: { ...controls, can_queue: active, can_select_workflow: !active },
          },
        });
      if (body.operation_id) {
        sent.push([path, body]);
        return Response.json({
          task_id: task.id,
          disposition: 'completed',
          operation_id: body.operation_id,
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    await waitFor(() => expect(screen.getByLabelText('Thinking')).toBeEnabled());
    await chooseOption('Thinking', 'high');
    await waitFor(() =>
      expect(sent[0]).toEqual([
        'tasks/orch-alpha/settings',
        {
          operation_id: expect.any(String),
          model: 'Vision',
          thinking: 'high',
          epoch: 1,
          capability_revision: 4,
          revision: 3,
        },
      ]),
    );
    expect(screen.getByText('low', { selector: '.ant-select-content' })).toBeVisible();
    fireEvent.paste(field, {
      clipboardData: { files: [new File(['bad'], 'bad.gif', { type: 'image/gif' })] },
    });
    typeText(field, 'Unsent text');
    expect(screen.getByRole('button', { name: 'Choose workflow' })).toBeDisabled();
    active = false;
    changed();
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Choose workflow' })).toBeEnabled(),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Choose workflow' }));
    fireEvent.click(await screen.findByRole('button', { name: 'audit' }));
    expect(sent).toHaveLength(1);
    fireEvent.click(screen.getByRole('button', { name: 'Replace workflow' }));
    await waitFor(() =>
      expect(sent[1]).toEqual([
        'tasks/orch-alpha/workflow',
        {
          operation_id: expect.any(String),
          workflow: 'audit',
          catalog_revision: 'r',
          run_id: 'r1',
          revision: 4,
        },
      ]),
    );
    // Assert both draft text and attached image remain untouched after workflow replacement.
    expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe('Unsent text');
    expect(screen.getByLabelText('Remove image 1')).toBeInTheDocument();
    expect(sent).toHaveLength(2);
  });

  it('inserts a host file at the mention without submitting or invoking slash commands', async () => {
    const sent: string[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha/mentions?q=src%2Fi')
        return Response.json({ paths: ['src/invoice.ts'], truncated: true });
      if (body.operation_id) sent.push(path);
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    typeText(field, 'Read ');
    fireEvent.click(screen.getByLabelText('Add'));
    fireEvent.click(await screen.findByText('Mention file'));
    await waitFor(() => expect(field.textContent).toBe('Read @'));
    typeText(field, 'Read @src/i');
    await screen.findByText('src/invoice.ts');
    expect(screen.getByText(/more matches/i)).toBeVisible();
    fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() => expect(field.textContent).toBe('Read src/invoice.ts '));
    expect(sent).toEqual([]);
  });

  it('renders directory and file mention rows with icons, parent paths, highlights, and trailing slash insertion', async () => {
    peer((path) => {
      if (path === 'tasks/orch-alpha/mentions?q=issues')
        return Response.json({
          paths: ['docs/specs/issues/', 'docs/specs/issues/issues.md'],
          truncated: true,
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    typeText(field, 'See @issues');

    // Assert structured folder and file options, section hint, and highlight marks appear.
    expect(await screen.findByText('More matches · keep typing')).toBeVisible();
    const folderIcon = document.querySelector('.sf-mention-icon[data-kind="folder"]');
    const fileIcon = document.querySelector('.sf-mention-icon[data-kind="file"]');
    expect(folderIcon).not.toBeNull();
    expect(fileIcon).not.toBeNull();
    expect(document.querySelectorAll('mark.sf-mention-match').length).toBeGreaterThanOrEqual(2);
    expect(screen.getByText('docs/specs')).toBeVisible();

    // Act: accept the top ranked directory match and confirm trailing slash and space are preserved.
    fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() => expect(field.textContent).toBe('See docs/specs/issues/ '));
  });

  it('filters commands at the caret and selects before executing, even for a colliding name', async () => {
    const sent: string[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha') return Response.json({ ...managed, chat: working });
      if (body.operation_id) sent.push(path);
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    fireEvent.click(screen.getByLabelText('Add'));
    fireEvent.click(await screen.findByText('Commands'));
    await waitFor(() => expect(field.textContent).toBe('/'));
    expect(field).toHaveFocus();
    await waitFor(() =>
      expect(
        Array.from(document.querySelectorAll('.cm-tooltip-autocomplete .sf-command-name')).map(
          (el) => el.textContent?.trim(),
        ),
      ).toContain('/explain'),
    );
    const popup = document.querySelector('.cm-tooltip-autocomplete') as HTMLElement;
    expect(popup.textContent).not.toContain('reviewer');
    expect(popup.textContent).not.toContain('Subfleet');
    typeText(field, '/ne');
    await waitFor(() =>
      expect(
        Array.from(document.querySelectorAll('.cm-tooltip-autocomplete .sf-command-name')).map(
          (el) => el.textContent?.trim(),
        ),
      ).not.toContain('/explain'),
    );
    expect(document.querySelector('.cm-tooltip-autocomplete')?.textContent ?? '').not.toContain(
      'bad',
    );
    fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() => expect(field.textContent).toBe('/new '));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(sent).toHaveLength(0);
  });

  it('ranks slash commands by relevance and hides internal ACP source labels', async () => {
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...ready,
            controls: {
              ...controls,
              commands: [
                { name: '/llm-instructions', source: 'ACP' },
                { name: '/antigravity-guide', source: 'ACP' },
                { name: '/squirrel', source: 'ACP' },
                { name: '/ui-ux', source: 'ACP' },
              ],
            },
          },
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    typeText(field, '/ui');

    await waitFor(() => {
      const names = Array.from(document.querySelectorAll('.sf-command-name')).map((el) =>
        el.textContent?.trim(),
      );
      expect(names).toEqual(['/ui-ux', '/squirrel', '/antigravity-guide', '/llm-instructions']);
    });
    const tooltip = document.querySelector('.cm-tooltip-autocomplete') as HTMLElement;
    expect(tooltip.textContent).not.toContain('ACP');
    expect(tooltip.textContent).not.toContain('Subfleet');
  });

  it.each([false, true])(
    'inserts a prompt skill with images and blocks removal: %s',
    async (removed) => {
      // Arrange a driver-defined token with a purpose.
      vi.stubGlobal(
        'URL',
        class extends URL {
          static createObjectURL() {
            return 'blob:skill';
          }
          static revokeObjectURL = vi.fn();
        },
      );
      let available = true;
      const sent: unknown[] = [];
      const skill = {
        name: '/review',
        kind: 'prompt_bound',
        description: 'Review changes',
        source: 'peer',
      };
      peer((path, body) => {
        if (path === 'tasks/orch-alpha')
          return Response.json({
            ...managed,
            chat: {
              ...ready,
              controls: {
                ...controls,
                can_queue: false,
                queue: [],
                commands: available ? [skill, ...controls.commands] : [],
              },
            },
          });
        if (body.operation_id) {
          sent.push(body);
          return Response.json({
            task_id: task.id,
            disposition: 'completed',
            operation_id: body.operation_id,
          });
        }
      });
      browse('/tasks/orch-alpha');
      await connect();
      const field = await screen.findByLabelText('Instruction');
      // Act through the unified palette and append a task and screenshot.
      typeText(field, '/');
      await screen.findByText('Review changes');
      expect(screen.getByText('Skills')).toBeVisible();
      expect(screen.getAllByText('Commands').length).toBeGreaterThan(0);
      fireEvent.keyDown(field, { key: 'Enter' });
      await waitFor(() => expect(field.textContent).toBe('/review '));
      expect(field.querySelector('.sf-skill-token')?.textContent).toBe('/review');
      typeText(field, '/review check');
      const file = new File([Uint8Array.of(137, 80, 78, 71, 13, 10, 26, 10)], 'a.png', {
        type: 'image/png',
      });
      fireEvent.paste(field, { clipboardData: { files: [file] } });
      const preview = await screen.findByRole('img', { name: 'Attachment 1' });
      Object.defineProperties(preview, {
        naturalWidth: { value: 10 },
        naturalHeight: { value: 10 },
      });
      fireEvent.load(preview);
      await waitFor(() => expect(screen.getByRole('button', { name: /Send ↵/ })).toBeEnabled());
      // Assert a removed entry cannot silently fall back to ordinary text.
      if (removed) {
        available = false;
        changed();
        await waitFor(() => expect(screen.getByRole('button', { name: /Send ↵/ })).toBeDisabled());
        expect(screen.getByRole('alert')).toHaveTextContent(/skill/i);
        fireEvent.keyDown(field, { key: 'Enter' });
        expect(sent).toHaveLength(0);
      } else {
        fireEvent.keyDown(field, { key: 'Enter' });
        await waitFor(() =>
          expect(sent[0]).toMatchObject({
            text: '/review check',
            binding: { kind: 'prompt_bound', token: '/review', epoch: 1, capability_revision: 4 },
          }),
        );
      }
    },
  );

  it.each(['ordinary', 'edited', 'stale command'])(
    'requires explicit selection of the same command text (draft: %s)',
    async (initial) => {
      // Arrange a draft written before the current command advertisement.
      let revision = 4;
      const sent: unknown[] = [];
      peer((path, body) => {
        if (path === 'tasks/orch-alpha')
          return Response.json({
            ...managed,
            chat: {
              ...ready,
              controls: {
                ...controls,
                can_queue: false,
                capability_revision: revision,
                commands: initial !== 'stale command' && revision === 4 ? [] : controls.commands,
                models: [{ model: `Model ${revision}`, thinking: [] }],
              },
            },
          });
        if (body.operation_id) {
          sent.push([path, body]);
          return Response.json({
            task_id: task.id,
            disposition: 'completed',
            operation_id: body.operation_id,
          });
        }
      });
      browse('/tasks/orch-alpha');
      await connect();
      const field = await screen.findByLabelText('Instruction');
      typeText(field, '/explain');
      if (initial === 'stale command') {
        await waitFor(() =>
          expect(
            document.querySelector('.cm-tooltip-autocomplete .sf-command-name')?.textContent,
          ).toBe('/explain'),
        );
        fireEvent.keyDown(field, { key: 'Escape' });
        await waitFor(() => expect(document.querySelector('.cm-tooltip-autocomplete')).toBeNull());
      }

      // Act: replace the advertisement without retyping the name.
      revision++;
      changed();
      const model = screen.getByRole('combobox', { name: 'Model' });
      fireEvent.mouseDown(model);
      await screen.findByRole('option', { name: 'Model 5' });
      fireEvent.keyDown(model, { key: 'Escape', keyCode: 27 });

      // Assert arrival alone cannot grant new command intent, even on an argument edit.
      if (initial === 'edited') {
        typeText(field, '/explain details');
        typeText(field, '/explain');
      }
      if (initial === 'stale command')
        expect(screen.getByRole('button', { name: /Run command/ })).toBeDisabled();
      else expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled();

      // Act: explicitly pick the same text from the current palette.
      fireEvent.keyDown(field, { key: ' ', code: 'Space', ctrlKey: true });
      await waitFor(() =>
        expect(
          document.querySelector('.cm-tooltip-autocomplete .sf-command-name')?.textContent,
        ).toBe('/explain'),
      );
      fireEvent.keyDown(field, { key: 'Enter' });

      // Assert selection inserts a trailing space while binding the command; immediate submission trims it.
      expect(field.textContent).toBe('/explain ');
      expect(screen.getByRole('button', { name: /Run command/ })).toBeEnabled();
      expect(sent).toEqual([]);
      fireEvent.keyDown(field, { key: 'Enter' });
      await waitFor(() =>
        expect(sent).toEqual([
          [
            'tasks/orch-alpha/messages',
            expect.objectContaining({
              text: '/explain',
              command: '/explain',
              epoch: 1,
              capability_revision: 5,
            }),
          ],
        ]),
      );
    },
  );

  it.each(['ordinary', 'stale revision', 'different attachment'])(
    'recovers same-text command intent after an interrupted save (%s)',
    async (saved) => {
      // Arrange a pending selection handed off before its IndexedDB write committed.
      const sent: unknown[] = [];
      peer((path, body) => {
        if (path === 'tasks/orch-alpha')
          return Response.json({
            ...managed,
            chat: { ...ready, controls: { ...controls, can_queue: false, queue: [] } },
          });
        if (body.operation_id) {
          sent.push(body);
          return Response.json({
            task_id: task.id,
            operation_id: body.operation_id,
            disposition: 'completed',
          });
        }
      });
      const text = '/explain';
      const command = {
        command: text,
        epoch: ready.epoch,
        capability_revision: controls.capability_revision,
      };
      const previous =
        saved === 'stale revision' ? { ...command, capability_revision: 3 } : undefined;
      const images = saved === 'different attachment' ? [image] : [];
      const key = `workbench:${saved}`;
      sessionStorage.setItem('subfleet:tab', saved);
      await set(key, {
        drafts: { [task.id]: { text, command: previous, images } },
        pending: {},
        edits: {},
      });
      const parts = images.length ? ['other'] : [];
      sessionStorage.setItem(key, JSON.stringify({ id: task.id, text, command, parts }));

      // Act by reloading the same tab.
      browse('/tasks/orch-alpha');
      const field = await screen.findByLabelText('Instruction');
      await connect();

      // Assert recovery never executes the command or binds it to different attachments.
      expect(field.textContent).toBe(text);
      expect(sessionStorage.getItem(key)).toBeNull();
      expect(sent).toEqual([]);
      if (parts.length) {
        expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled();
        return;
      }
      const run = screen.getByRole('button', { name: /Run command/ });
      expect(run).toBeEnabled();

      // Act on explicit submission and assert the selected capability is used.
      fireEvent.click(run);
      await waitFor(() => expect(sent).toEqual([expect.objectContaining({ text, ...command })]));
    },
  );

  it('previews accepted images and gates unsupported images, runs only advertised commands as such', async () => {
    const sent: unknown[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: { ...ready, controls: { ...controls, can_queue: false, queue: [] } },
          timeline: [
            {
              cursor: 1,
              kind: 'input_sent',
              created_at: PRIOR_DAY_ISO,
              chat: { attempt_id: 1, item_id: 'i', images: [image] },
            },
          ],
        });
      if (body.operation_id) {
        sent.push(body);
        return Response.json({
          task_id: task.id,
          operation_id: body.operation_id,
          disposition: 'completed',
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    expect(await screen.findByRole('img', { name: 'Attachment 1' })).toHaveAttribute(
      'src',
      '/api/v1/web/tasks/orch-alpha/images/a%2Fb',
    );
    expect(screen.queryByLabelText('Copy message')).toBeNull();
    typeText(field, '/explain details');
    fireEvent.paste(field, {
      clipboardData: { files: [new File(['bad'], 'bad.gif', { type: 'image/gif' })] },
    });
    expect(screen.getByRole('button', { name: /Run command/ })).toBeDisabled();
    fireEvent.click(screen.getByLabelText('Remove image 1'));
    await waitFor(() => expect(screen.getByRole('button', { name: /Run command/ })).toBeEnabled());
    fireEvent.click(screen.getByRole('button', { name: /Run command/ }));
    await waitFor(() =>
      expect(sent).toEqual([
        {
          operation_id: expect.any(String),
          text: '/explain details',
          command: '/explain',
          epoch: 1,
          capability_revision: 4,
        },
      ]),
    );
  });

  it.each([
    {
      name: 'retry launch',
      chat: { status: 'failed', can_open: true, can_send: false, attempt_id: 0 },
      expected: 'Retry launch to write a message',
    },
    {
      name: 'resume chat',
      chat: { status: 'failed', can_open: true, can_send: false, attempt_id: 1 },
      expected: 'Resume chat to write a message',
    },
    {
      name: 'new chat only',
      chat: { status: 'failed', can_open: false, can_send: false, attempt_id: 1 },
      expected: 'Start a new chat to continue',
    },
  ])('shows accurate placeholder for failed chat ($name)', async ({ chat, expected }) => {
    // Arrange a failed managed chat with specific recovery capabilities.
    peer((path) =>
      path === 'tasks/orch-alpha'
        ? Response.json({ ...managed, chat: { ...ready, ...chat } })
        : undefined,
    );
    // Act by opening the task in Web Workbench.
    browse('/tasks/orch-alpha');
    await connect();
    // Assert the disabled editor placeholder matches the available recovery action.
    const field = await screen.findByLabelText('Instruction');
    expect(field).toHaveAttribute('aria-disabled', 'true');
    expect(field.textContent).toBe(expected);
  });

  // A second message can be queued and edited with uploads while the first turn prepares.
  it('queues and edits follow-up images during startup even when Steer is preferred', async () => {
    // Arrange a pending first turn without discovered capabilities.
    let queued = false;
    const queuedImage = { ...image, id: 'queued-image' };
    const mutations: unknown[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...starting,
            can_send: false,
            delivery: 'preparing',
            attempt_id: 1,
            controls: {
              ...starting.controls,
              can_queue: true,
              queue: queued
                ? [
                    { ...item, id: 1, text: 'First queued message', images: [] },
                    { ...item, id: 2, text: 'Second queued message', images: [] },
                    { ...item, text: 'Follow-up', images: [queuedImage] },
                    { ...item, id: 6, text: 'Fourth queued message', images: [] },
                    { ...item, id: 7, text: 'Fifth queued message', images: [] },
                    { ...item, id: 8, text: 'Last queued message', images: [] },
                  ]
                : [],
            },
          },
        });
      if (path === 'tasks/orch-alpha/mentions?q=src%2Fi')
        return Response.json({ paths: ['src/invoice.ts'] });
      if (path === 'tasks/orch-alpha/queue') queued = true;
      if (body.operation_id) {
        mutations.push([path, body]);
        return Response.json({ task_id: task.id, disposition: 'completed' });
      }
    });
    const fetch = vi.mocked(globalThis.fetch);
    localStorage.setItem('subfleet:sending', 'steer');
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');

    // Act: submit a follow-up with an image.
    typeText(field, 'Follow-up');
    await pasteScreenshot(field);
    const queueButton = screen.getByRole('button', { name: 'Queue ↵' });
    await waitFor(() => expect(queueButton).toBeEnabled());
    expect(screen.queryByRole('button', { name: 'Steer ↵' })).toBeNull();
    fireEvent.click(queueButton);

    // Assert a multipart queue request and a visible queued row.
    const queue = await screen.findByRole('region', { name: 'Pending messages' });
    expect(within(queue).getByText('Follow-up')).toBeVisible();
    const request = fetch.mock.calls.find(([url]) => String(url).endsWith('/queue'))?.[1];
    expect(request?.method).toBe('POST');
    const upload = request?.body;
    expect(upload instanceof FormData && upload.getAll('images')).toEqual([expect.any(File)]);

    // Act: keep an independent main draft and open the third queue item for editing.
    typeText(field, 'Unsent main draft');
    await pasteScreenshot(field);
    const toggle = within(queue).getByRole('button', { name: 'Queue 6' });
    expect(within(queue).getByRole('img', { name: 'Images: 1' })).toBeVisible();
    fireEvent.click(within(queue).getAllByRole('button', { name: 'Edit' })[2] as HTMLElement);
    const edit = await within(queue).findByLabelText('Queued message');
    const card = within(edit.closest('.sf-queue-edit') as HTMLElement);
    const add = card.getByRole('button', { name: 'Add to queued message' });
    // Assert edit controls are reachable within the card, not the queue header.
    expect(toggle).not.toContainElement(add);
    expect(screen.getByLabelText('Instruction')).toHaveTextContent('Unsent main draft');

    // Act: choose Mention file and use Escape before reopening and selecting with Enter.
    fireEvent.click(add);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Mention file' }));
    await waitFor(() => expect(edit).toHaveTextContent('@'));
    typeText(edit, 'Read @src/i');
    await screen.findByText('src/invoice.ts');
    fireEvent.keyDown(edit, { key: 'Escape' });
    expect(edit).toHaveFocus();
    expect(screen.queryByText('src/invoice.ts')).toBeNull();
    typeText(edit, 'Again @src/i');
    await screen.findByText('src/invoice.ts');
    fireEvent.keyDown(edit, { key: 'Enter' });
    await waitFor(() => expect(edit).toHaveTextContent('Again src/invoice.ts'));
    expect(mutations).not.toContainEqual(['tasks/orch-alpha/queue/5', expect.anything()]);

    // Act: type ordinary text without growing the card.
    const reveal = vi.spyOn(Element.prototype, 'scrollIntoView').mockClear();
    typeText(edit, 'Again src/invoice.ts with more text');
    expect(reveal.mock.contexts).not.toContain(edit.closest('.sf-queue-edit'));

    // Act: add an unsupported image and verify the editor alone reports it.
    reveal.mockClear();
    const save = within(queue).getByRole('button', { name: 'Save ↵' });
    fireEvent.paste(edit, {
      clipboardData: { files: [new File(['GIF'], 'anim.gif', { type: 'image/gif' })] },
    });
    expect(card.getByRole('alert')).toHaveTextContent('Choose PNG or JPEG');
    expect(screen.getAllByRole('alert')).toEqual([card.getByRole('alert')]);
    expect(within(queue).getByText('anim.gif')).toBeVisible();
    expect(save).toBeDisabled();
    const editCard = edit.closest('.sf-queue-edit');
    expect(reveal.mock.contexts).toContain(editCard);
    fireEvent.click(within(queue).getByRole('button', { name: 'Remove image 2' }));
    reveal.mockClear();
    await pasteScreenshot(edit, within(queue), 2);
    await waitFor(() => expect(save).toBeEnabled());
    expect(reveal.mock.contexts).toContain(editCard);
    expect(within(queue).getByLabelText('Queued message')).toBe(edit);
    reveal.mockRestore();
    fireEvent.click(save);

    // Assert save retains the first attachment and uploads the second.
    await waitFor(() =>
      expect(mutations).toContainEqual([
        'tasks/orch-alpha/queue/5',
        expect.objectContaining({ image_ids: ['queued-image', ''] }),
      ]),
    );
    expect(within(queue).queryByText(/Images unavailable/)).toBeNull();
    // Act: collapse after saving, then reopen and select the last item.
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    expect(within(queue).queryByText('Last queued message')).toBeNull();
    fireEvent.click(toggle);
    const last = within(queue).getAllByRole('button', { name: 'Edit' }).at(-1);
    if (!last) throw new Error('Expected last queued message');
    fireEvent.click(last);
    // Assert the new edit and independent main draft are both available.
    expect(await within(queue).findByLabelText('Queued message')).toHaveTextContent(
      'Last queued message',
    );
    expect(screen.getByLabelText('Instruction')).toHaveTextContent('Unsent main draft');
  });

  // Host limit violations block direct sends before capability discovery.
  it('rejects excess images in the starting composer before posting', async () => {
    // Arrange an idle starting chat and five pasted PNGs.
    peer((path) =>
      path === 'tasks/orch-alpha' ? Response.json({ ...managed, chat: starting }) : undefined,
    );
    const fetch = vi.mocked(globalThis.fetch);
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    const files = Array.from(
      { length: 5 },
      (_, i) => new File(['image'], `${i}.png`, { type: 'image/png' }),
    );

    // Act: paste over the count limit and try submitting with the shortcut.
    fireEvent.paste(field, { clipboardData: { files } });
    fireEvent.keyDown(field, { key: 'Enter' });

    // Assert the host limit, not a model warning, prevents submission.
    expect(screen.getByRole('alert')).toHaveTextContent('Remove extra images (maximum 4).');
    expect(screen.getByRole('button', { name: 'Send ↵' })).toBeDisabled();
    expect(fetch.mock.calls.some(([url]) => String(url).endsWith('/messages'))).toBe(false);
  });

  // A new starting chat allows drafting and pasting images while keeping Send disabled until models load.
  it('allows drafting and image paste during initial startup while blocking Send until ready', async () => {
    // Arrange a newly created starting chat that transitions to ready with models.
    let phase: 'starting' | 'ready' = 'starting';
    const posts: string[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha') {
        const taskInfo = { ...managedTask, configuration: 'antigravity' };
        return Response.json({
          ...managed,
          task: taskInfo,
          timeline: [],
          chat:
            phase === 'starting'
              ? starting
              : { ...ready, controls: { ...controls, queue: [], can_queue: false } },
        });
      }
      if (path === 'tasks/orch-alpha/messages' && body.operation_id) {
        posts.push(body.text ?? '');
        return Response.json(
          {
            task_id: task.id,
            operation_id: body.operation_id,
            disposition: 'admitted',
            attempt_id: 1,
            delivery: 'preparing',
          },
          { status: 202 },
        );
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');

    // Act: open +, verify Attach images, type a draft, paste a PNG, and press Enter while starting.
    expect(screen.queryByRole('combobox', { name: 'Model' })).toBeNull();
    expect(
      await screen.findByText('Preparing antigravity…', { selector: '.sf-chat-progress > span' }),
    ).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Add' }));
    await waitFor(() =>
      expect(screen.getByRole('menuitem', { name: 'Attach images' })).toBeVisible(),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Add' }));
    typeText(field, 'Draft while starting');
    await pasteScreenshot(field);
    fireEvent.keyDown(field, { key: 'Enter' });

    // Assert drafting and image preview work without errors, while Send remains disabled.
    expect(screen.queryByText(/Images unavailable/)).toBeNull();
    expect(screen.getByRole('button', { name: 'Send ↵' })).toBeDisabled();
    expect(posts).toEqual([]);

    // Act: complete startup with discovered models.
    phase = 'ready';
    changed();

    // Assert models appear, Send unlocks, and submitting preserves both text and the pasted image.
    const fetch = vi.mocked(globalThis.fetch);
    expect(await screen.findByRole('combobox', { name: 'Model' })).toBeEnabled();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled());
    fireEvent.click(screen.getByRole('button', { name: 'Send ↵' }));
    await waitFor(() => expect(posts).toEqual(['Draft while starting']));
    const request = fetch.mock.calls.find(([url]) => String(url).endsWith('/messages'))?.[1];
    const upload = request?.body;
    expect(upload instanceof FormData && upload.getAll('images')).toEqual([expect.any(File)]);
  });

  // Cold-sending from a released chat shows startup progress in the footer without a duplicate Sending pill.
  it('shows a pending cold send and bottom progress without duplicate Sending badges on the message', async () => {
    // Arrange a released chat with retained settings that enters starting/preparing on cold Send.
    let phase: 'idle' | 'starting' | 'dispatching' | 'ready' = 'idle';
    const desired = { model: 'Vision', thinking: 'low' };
    const posts: string[] = [];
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
            timeline: [
              {
                cursor: 10,
                kind: 'input_sent',
                created_at: PRIOR_DAY_ISO,
                chat: { attempt_id: 1, text: 'Ping cold chat', delivery: 'dispatching' },
              },
            ],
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
          timeline: [
            {
              cursor: 10,
              kind: 'input_sent',
              created_at: PRIOR_DAY_ISO,
              chat: { attempt_id: 1, text: 'Ping cold chat', delivery: 'acknowledged' },
            },
          ],
          chat: { ...ready, status: 'ready', attempt_id: 1, delivery: 'acknowledged' },
        });
      }
      if (path.startsWith('operations/'))
        return Response.json({ task_id: task.id, attempt_id: 1, disposition: 'admitted' });
      if (path === 'tasks/orch-alpha/messages' && body.operation_id) {
        posts.push(body.text ?? '');
        phase = 'starting';
        return Response.json(
          {
            task_id: task.id,
            operation_id: body.operation_id,
            disposition: 'admitted',
            attempt_id: 1,
            delivery: 'preparing',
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

    // Act: transition to working/dispatching with the durable input_sent row.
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

  // Verifies slash completion works at whitespace/line boundaries anywhere, shows skills without local commands, and ignores paths and URLs.
  it('triggers slash skills anywhere at word boundaries, ignores paths, and omits local commands', async () => {
    // Arrange a chat with a prompt-bound skill and a standalone backend command.
    const skill = {
      name: '/review',
      kind: 'prompt_bound' as const,
      description: 'Review changes',
      source: 'peer',
    };
    const backendCmd = {
      name: '/explain',
      kind: 'standalone' as const,
      description: 'Explain output',
      source: 'peer',
    };
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...ready,
            controls: {
              ...controls,
              can_queue: false,
              queue: [],
              commands: [skill, backendCmd],
            },
          },
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    const view = EditorView.findFromDOM(field);
    if (!view) throw Error('Expected composer editor');

    // Act: type a path, a URL, and a slash glued to following text.
    for (const sample of [
      { text: 'docs/arch.md', anchor: 12 },
      { text: 'https://example.com', anchor: 8 },
      { text: 'see /word', anchor: 5 },
    ]) {
      act(() =>
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: sample.text },
          selection: { anchor: sample.anchor },
          userEvent: 'input.type',
        }),
      );
      await act(async () => {
        await new Promise((resolve) => setTimeout(resolve, 25));
      });
      // Assert no slash completion popup appears for paths, URLs, or glued tokens.
      expect(document.querySelector('.cm-tooltip-autocomplete')).toBeNull();
    }

    // Act: type a standalone slash in the middle of a sentence surrounded by spaces.
    act(() =>
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: 'Please / now' },
        selection: { anchor: 8 },
        userEvent: 'input.type',
      }),
    );

    // Assert skills and backend commands appear without built-in /new, /workflow, or /stop.
    await screen.findByText('Review changes');
    const names = Array.from(
      document.querySelectorAll('.cm-tooltip-autocomplete .sf-command-name'),
    ).map((el) => el.textContent?.trim());
    expect(names).toEqual(['/review', '/explain']);
    expect(names).not.toContain('/new');
    expect(names).not.toContain('/workflow');
    expect(names).not.toContain('/stop');

    // Act: accept the highlighted skill using Tab and continue typing at the resulting caret.
    const tabEvent = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    fireEvent(field, tabEvent);

    // Assert Tab accepted the skill cleanly and advanced the caret past the existing space.
    expect(tabEvent.defaultPrevented).toBe(true);
    await waitFor(() => expect(field.textContent).toBe('Please /review now'));
    expect(view.state.selection.main.head).toBe('Please /review '.length);
    expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled();

    // Act: select a skill after leading whitespace and after a leading newline.
    for (const prefix of [' ', '\n']) {
      act(() =>
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: `${prefix}/` },
          selection: { anchor: prefix.length + 1 },
          userEvent: 'input.type',
        }),
      );
      await screen.findByText('Review changes');
      fireEvent(
        field,
        new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true }),
      );
      // Assert whitespace-prefixed skills remain sendable unbound prose with no blocking alert.
      await waitFor(() => expect(view.state.doc.toString()).toBe(`${prefix}/review `));
      expect(screen.queryByRole('alert')).toBeNull();
      expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled();
    }

    // Act: accept a leading skill on an empty line immediately before a newline.
    act(() =>
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: '/\ncheck' },
        selection: { anchor: 1 },
        userEvent: 'input.type',
      }),
    );
    await screen.findByText('Review changes');
    fireEvent(field, new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true }));

    // Assert a literal ASCII space separator is preserved before the newline.
    await waitFor(() => expect(view.state.doc.toString()).toBe('/review \ncheck'));
  });

  // Verifies Tab ignores pending file lookups without a popup and accepts active @ file mentions.
  it('accepts @ file mentions with Tab and leaves Tab alone when completion is closed or pending', async () => {
    // Arrange a controllable mention response so pending state can be verified before the popup opens.
    let resolveMentions!: (response: Response) => void;
    peer((path) => {
      if (path === 'tasks/orch-alpha/mentions?q=src')
        return new Promise<Response>((resolve) => {
          resolveMentions = resolve;
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');

    // Act: press Tab when no completion popup is active.
    const closedTab = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    fireEvent(field, closedTab);
    // Assert default focus traversal is not blocked.
    expect(closedTab.defaultPrevented).toBe(false);

    // Act: trigger @ mention and press Tab while the lookup is still pending.
    typeText(field, 'Inspect @src');
    await waitFor(() => expect(resolveMentions).toBeDefined());
    const pendingTab = new KeyboardEvent('keydown', {
      key: 'Tab',
      bubbles: true,
      cancelable: true,
    });
    fireEvent(field, pendingTab);
    // Assert Tab is not swallowed before a completion menu is actually visible.
    expect(pendingTab.defaultPrevented).toBe(false);

    // Act: resolve the mention list and accept with Tab.
    resolveMentions(Response.json({ paths: ['src/app.ts'], truncated: false }));
    await screen.findByText('app.ts');
    const openTab = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    fireEvent(field, openTab);

    // Assert Tab inserts the selected path with a trailing space and prevents focus jump.
    expect(openTab.defaultPrevented).toBe(true);
    await waitFor(() => expect(field.textContent).toBe('Inspect src/app.ts '));
  });

  // Verifies standalone commands and @ mentions append one trailing space or advance past an existing space without duplicating it.
  it('appends or advances past a trailing space for standalone commands and @ mentions', async () => {
    // Arrange an idle managed chat with a standalone command and workspace file/directory mentions.
    const sent: unknown[] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...ready,
            controls: {
              ...controls,
              can_queue: false,
              queue: [],
              commands: [
                {
                  name: '/explain',
                  kind: 'standalone',
                  description: 'Explain output',
                  source: 'peer',
                },
              ],
            },
          },
        });
      if (path === 'tasks/orch-alpha/mentions?q=src')
        return Response.json({ paths: ['src/app.ts'], truncated: false });
      if (path === 'tasks/orch-alpha/mentions?q=issues')
        return Response.json({ paths: ['docs/specs/issues/'], truncated: false });
      if (body.operation_id) {
        sent.push(body);
        return Response.json({
          task_id: task.id,
          disposition: 'completed',
          operation_id: body.operation_id,
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    const view = EditorView.findFromDOM(field);
    if (!view) throw Error('Expected composer editor');

    // Act: select a standalone command at the end of the draft, append arguments at the caret, and submit.
    typeText(field, '/ex');
    await screen.findByText('Explain output');
    fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() => expect(view.state.doc.toString()).toBe('/explain '));
    expect(view.state.selection.main.head).toBe('/explain '.length);
    act(() =>
      view.dispatch({
        changes: { from: view.state.selection.main.head, insert: 'details' },
        selection: { anchor: view.state.selection.main.head + 'details'.length },
        userEvent: 'input.type',
      }),
    );
    fireEvent.keyDown(field, { key: 'Enter' });

    // Assert continued typing stays separated from the command and submits with arguments intact.
    await waitFor(() =>
      expect(sent[0]).toMatchObject({
        text: '/explain details',
        command: '/explain',
        epoch: 1,
        capability_revision: 4,
      }),
    );

    // Act: select a standalone command immediately before an existing space (leading and mid-sentence) and before a newline.
    for (const sample of [
      { input: '/ details', anchor: 1, wantDoc: '/explain details', wantHead: '/explain '.length },
      {
        input: 'Please / now',
        anchor: 8,
        wantDoc: 'Please /explain now',
        wantHead: 'Please /explain '.length,
      },
      { input: '/\ncheck', anchor: 1, wantDoc: '/explain \ncheck', wantHead: '/explain '.length },
    ]) {
      act(() =>
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: sample.input },
          selection: { anchor: sample.anchor },
          userEvent: 'input.type',
        }),
      );
      await screen.findByText('Explain output');
      fireEvent.keyDown(field, { key: 'Enter' });

      // Assert the existing space is reused without duplication while newlines still get a literal space.
      await waitFor(() => expect(view.state.doc.toString()).toBe(sample.wantDoc));
      expect(view.state.selection.main.head).toBe(sample.wantHead);
    }

    // Act: accept file and directory @ mentions when an existing space already follows the trigger.
    for (const sample of [
      {
        input: 'Check @src now',
        anchor: 10,
        option: 'src/app.ts',
        wantDoc: 'Check src/app.ts now',
        wantHead: 'Check src/app.ts '.length,
      },
      {
        input: 'Check @issues now',
        anchor: 13,
        option: 'docs/specs/issues/',
        wantDoc: 'Check docs/specs/issues/ now',
        wantHead: 'Check docs/specs/issues/ '.length,
      },
    ]) {
      act(() =>
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: sample.input },
          selection: { anchor: sample.anchor },
          userEvent: 'input.type',
        }),
      );
      await screen.findByText(sample.option);
      fireEvent.keyDown(field, { key: 'Enter' });

      // Assert the caret advances past the existing space without inserting a duplicate space.
      await waitFor(() => expect(view.state.doc.toString()).toBe(sample.wantDoc));
      expect(view.state.selection.main.head).toBe(sample.wantHead);
    }
  });

  // Verifies leading whitespace before a bound skill clears the binding without error, tokens highlight consistently across the draft and async command loads, and @ ignores embedded email tokens.
  it('handles leading whitespace, multi-token highlights, async command updates, and @ word boundaries', async () => {
    // Arrange a chat whose command catalog starts empty and then loads one skill and one standalone command.
    let commandsLoaded = false;
    let mentionQueries: string[] = [];
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...ready,
            controls: {
              ...controls,
              can_queue: false,
              queue: [],
              commands: commandsLoaded
                ? [
                    {
                      name: '/check-instructions',
                      kind: 'prompt_bound',
                      description: 'Check instructions',
                      source: 'acp',
                    },
                    {
                      name: '/explain',
                      kind: 'standalone',
                      description: 'Explain output',
                      source: 'peer',
                    },
                  ]
                : [],
            },
          },
        });
      if (path.startsWith('tasks/orch-alpha/mentions?')) {
        mentionQueries.push(path);
        return Response.json({ paths: ['src/app.ts'], truncated: false });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    const view = EditorView.findFromDOM(field);
    if (!view) throw Error('Expected composer editor');

    // Act: type a repeated skill before the command catalog arrives, then deliver the catalog asynchronously.
    typeText(field, '/check-instructions /check-instructions');
    expect(field.querySelectorAll('.sf-skill-token')).toHaveLength(0);
    commandsLoaded = true;
    changed();

    // Assert both repeated skill tokens highlight immediately upon catalog arrival without further editing.
    await waitFor(() =>
      expect(
        Array.from(field.querySelectorAll('.sf-skill-token')).map((el) => el.textContent),
      ).toEqual(['/check-instructions', '/check-instructions']),
    );

    // Act: bind a leading skill and then prepend a leading space and a newline before it.
    typeText(field, '/check-instructions ');
    await waitFor(() =>
      expect(
        Array.from(field.querySelectorAll('.sf-skill-token')).map((el) => el.textContent),
      ).toEqual(['/check-instructions']),
    );
    for (const prefix of [' ', '\n']) {
      act(() =>
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: `${prefix}/check-instructions` },
          selection: { anchor: prefix.length },
          userEvent: 'input.type',
        }),
      );
      // Assert no blocking alert appears, Send remains enabled, and the skill stays highlighted.
      await waitFor(() => expect(view.state.doc.toString()).toBe(`${prefix}/check-instructions`));
      expect(screen.queryByRole('alert')).toBeNull();
      expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled();
      expect(
        Array.from(field.querySelectorAll('.sf-skill-token')).map((el) => el.textContent),
      ).toEqual(['/check-instructions']);
    }

    // Act: verify standalone commands highlight only at offset 0 and unbind when preceded by whitespace.
    typeText(field, '/explain details');
    await waitFor(() =>
      expect(
        Array.from(field.querySelectorAll('.sf-skill-token')).map((el) => el.textContent),
      ).toEqual(['/explain']),
    );
    expect(screen.getByRole('button', { name: 'Run command ↵' })).toBeEnabled();

    typeText(field, ' /explain details');
    await waitFor(() => expect(field.querySelectorAll('.sf-skill-token')).toHaveLength(0));
    expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled();

    typeText(field, 'Please /explain and https://example.com/check-instructions');
    await waitFor(() => expect(field.querySelectorAll('.sf-skill-token')).toHaveLength(0));

    // Act: type an email address and a mid-word @ token.
    mentionQueries = [];
    for (const sample of [
      { text: 'user@example.com', anchor: 16 },
      { text: 'Check @src/app.ts', anchor: 10 },
    ]) {
      act(() =>
        view.dispatch({
          changes: { from: 0, to: view.state.doc.length, insert: sample.text },
          selection: { anchor: sample.anchor },
          userEvent: 'input.type',
        }),
      );
      await act(async () => {
        await new Promise((resolve) => setTimeout(resolve, 25));
      });
      // Assert embedded @ tokens do not trigger file mention lookups or popups.
      expect(document.querySelector('.cm-tooltip-autocomplete')).toBeNull();
      expect(mentionQueries).toEqual([]);
    }
  });

  // Verifies Queue editing offers prompt-bound skills via slash, Tab, and its Add menu while omitting standalone commands.
  it('accepts prompt-bound skills with Tab inside queued message editing', async () => {
    // Arrange a working chat with a queued message, one skill, and one standalone command.
    const skill = {
      name: '/review',
      kind: 'prompt_bound' as const,
      description: 'Review changes',
      source: 'peer',
    };
    const standalone = {
      name: '/explain',
      kind: 'standalone' as const,
      description: 'Explain output',
      source: 'peer',
    };
    let paused = false;
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...working,
            controls: {
              ...controls,
              paused,
              editing: paused,
              commands: [skill, standalone],
            },
          },
        });
      if (path.endsWith('/queue/pause')) {
        paused = true;
        return Response.json({
          task_id: task.id,
          disposition: 'completed',
          kind: 'pause',
          operation_id: body.operation_id,
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();

    // Act: open the first queued message for editing and trigger slash completion via the Add menu.
    fireEvent.click(screen.getAllByRole('button', { name: 'Edit' })[0] as HTMLElement);
    const edit = await screen.findByLabelText('Queued message');
    typeText(edit, 'Please');
    fireEvent.click(screen.getByRole('button', { name: 'Add to queued message' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Skills' }));

    // Assert only prompt-bound skills appear and Tab accepts the skill inside the queue editor.
    await screen.findByText('Review changes');
    const names = Array.from(
      document.querySelectorAll('.cm-tooltip-autocomplete .sf-command-name'),
    ).map((el) => el.textContent?.trim());
    expect(names).toEqual(['/review']);
    const tabEvent = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    fireEvent(edit, tabEvent);
    expect(tabEvent.defaultPrevented).toBe(true);
    await waitFor(() => expect(edit.textContent).toBe('Please /review '));
  });

  // Verifies workflow selection moved to the task header next to Archive/Delete and preserves the composer draft.
  it('chooses workflow from the task header without clearing the composer draft', async () => {
    // Arrange a managed chat that starts active and then settles to idle.
    let active = true;
    const sent: unknown[] = [];
    const run = {
      run_id: 'r1',
      workflow_id: 'review',
      stage_id: 'check',
      status: 'active',
      revision: 4,
    };
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          task: { ...managedTask, workflow: run },
          workflows: [run],
          chat: {
            ...(active ? working : ready),
            controls: { ...controls, can_queue: active, can_select_workflow: !active },
          },
        });
      if (body.operation_id) {
        sent.push([path, body]);
        return Response.json({
          task_id: task.id,
          disposition: 'completed',
          operation_id: body.operation_id,
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    const header = within(document.querySelector('.sf-task-head') as HTMLElement);

    // Assert Choose workflow sits in the task header and is disabled while the turn is active.
    const workflowButton = header.getByRole('button', { name: 'Choose workflow' });
    expect(workflowButton).toBeDisabled();
    typeText(field, 'Keep this draft');

    // Act: settle to idle, open WorkflowPicker from the header, and confirm replacement.
    active = false;
    changed();
    await waitFor(() => expect(workflowButton).toBeEnabled());
    fireEvent.click(workflowButton);
    fireEvent.click(await screen.findByRole('button', { name: 'audit' }));
    fireEvent.click(screen.getByRole('button', { name: 'Replace workflow' }));

    // Assert the workflow request was sent and the existing composer draft stayed intact.
    await waitFor(() =>
      expect(sent).toEqual([
        [
          'tasks/orch-alpha/workflow',
          {
            operation_id: expect.any(String),
            workflow: 'audit',
            catalog_revision: 'r',
            run_id: 'r1',
            revision: 4,
          },
        ],
      ]),
    );
    expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe('Keep this draft');
  });
});
