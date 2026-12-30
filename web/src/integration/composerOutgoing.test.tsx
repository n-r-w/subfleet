import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Activity, SteeringItem } from '../api/types';
import { changed, controls, image, stubAttachmentUrls, working } from '../test/composer';
import { browse, PRIOR_DAY_ISO, StubEventSource, task } from '../test/shell';
import { connect, managed, peer, ready, typeText } from '../test/workbench';

// A suspended first response must render the submitted reservation rather than later editor text.
it('shows a direct receipt placement without clearing newer typing', async () => {
  // Arrange a pending POST whose committed row is not yet in the available task cut.
  let finish: ((result: Response) => void) | undefined;
  let operation: string | undefined;
  const row = () => ({
    cursor: 15,
    created_at: PRIOR_DAY_ISO,
    kind: 'ordinary_posted',
    outgoing: {
      origin: 'ordinary',
      attempt_id: 1,
      item_id: 'input',
      message_id: 1,
      operation_id: operation,
      accepted_at: PRIOR_DAY_ISO,
      text: 'Submitted',
      images: [],
      file_links: [],
      pending_delivery: true,
    },
  });
  peer((path, body) => {
    if (path === 'tasks/orch-alpha')
      return Response.json({
        ...managed,
        chat: { ...ready, controls: { ...controls, can_queue: false } },
      });
    if (path.endsWith('/messages')) {
      operation = body.operation_id;
      return new Promise((resolve) => {
        finish = resolve;
      });
    }
  });
  browse('/tasks/orch-alpha');
  await connect();
  const field = await screen.findByLabelText('Instruction');
  typeText(field, 'Submitted');
  const send = screen.getByRole('button', { name: /Send/ });
  await waitFor(() => expect(send).toBeEnabled());
  fireEvent.click(send);
  await waitFor(() => expect(operation).toBeTruthy());
  // Act by typing past the reservation and releasing the original commit response.
  typeText(field, 'New draft');
  finish?.(
    Response.json(
      {
        task_id: task.id,
        operation_id: operation,
        kind: 'send',
        epoch: 1,
        attempt_id: 1,
        item_id: 1,
        placement_cursor: 15,
        accepted_at: PRIOR_DAY_ISO,
        images: [],
        delivery: 'preparing',
        disposition: 'admitted',
      },
      { status: 202 },
    ),
  );
  // Assert one original bubble, then deliver the authoritative stream placement.
  expect(await screen.findByText('Submitted', { selector: '.sf-message pre' })).toBeInTheDocument();
  expect(field).toHaveTextContent('New draft');
  act(() => StubEventSource.instances.at(-1)?.emitEvent('task_activity', row()));
  await waitFor(() =>
    expect(screen.getAllByText('Submitted', { selector: 'pre' })).toHaveLength(1),
  );
  expect(field).toHaveTextContent('New draft');
});

// A recovered direct Send can render its authoritative image parts ahead of the task refresh.
it('renders the stored parts of an image-only Send recovered by GET', async () => {
  // Arrange an idle task whose normalized timeline stays behind the operation lookup.
  stubAttachmentUrls();
  const parts = [
    { ...image, id: 'stored-first' },
    { ...image, id: 'stored-second' },
  ];
  let operation = '';
  peer((path, body) => {
    if (path === 'tasks/orch-alpha')
      return Response.json({
        ...managed,
        chat: { ...ready, controls: { ...controls, can_queue: false } },
      });
    if (path.endsWith('/messages')) {
      operation = body.operation_id ?? '';
      expect(body.text).toBe('');
      return Promise.reject(new Error('Lost acceptance response'));
    }
    if (path === `operations/${operation}` && operation)
      return Response.json({
        task_id: task.id,
        operation_id: operation,
        kind: 'send',
        epoch: 1,
        attempt_id: 1,
        item_id: 1,
        placement_cursor: 15,
        accepted_at: PRIOR_DAY_ISO,
        images: parts,
        disposition: 'admitted',
        delivery: 'preparing',
      });
  });
  browse('/tasks/orch-alpha');
  await connect();
  const field = await screen.findByLabelText('Instruction');
  // Act by sending images without text and recovering the lost response by operation ID.
  fireEvent.paste(field, {
    clipboardData: {
      files: [
        new File(['a'], 'first.png', { type: 'image/png' }),
        new File(['b'], 'second.png', { type: 'image/png' }),
      ],
    },
  });
  const send = screen.getByRole('button', { name: /Send/ });
  await waitFor(() => expect(send).toBeEnabled());
  fireEvent.click(send);
  // Assert history uses server part IDs in manifest order without needing a task placement.
  await waitFor(() =>
    expect(
      Array.from(document.querySelectorAll('.sf-message-prompt img'), (img) =>
        img.getAttribute('src'),
      ),
    ).toEqual(parts.map(({ id }) => `/api/v1/web/tasks/${task.id}/images/${id}`)),
  );
  expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe('');
});

// Sending remains the only row status during dispatch and disappears at the posted placement.
it('keeps Steering and Queue disclosures independent through a correction handoff', async () => {
  // Arrange a pending correction and an unrelated queued instruction.
  let sending = false;
  let revision = 1;
  const mutations: unknown[] = [];
  const correction: SteeringItem = {
    operation_id: 'correction',
    attempt_id: 11,
    admission_cursor: 8,
    accepted_at: PRIOR_DAY_ISO,
    edit_revision: 0,
    text: 'Correct the heading',
    images: [image],
    sending,
    can_edit: true,
    can_withdraw: true,
  };
  peer((path, body) => {
    if (path === 'tasks/orch-alpha')
      return Response.json({
        ...managed,
        chat: {
          ...working,
          controls: {
            ...controls,
            steering_total: 1,
            steering_revision: revision,
            steering: [
              {
                ...correction,
                sending,
                can_edit: !sending,
                can_withdraw: !sending && !correction.edit_owner,
              },
            ],
          },
        },
      });
    if (path.includes('/steering/correction')) {
      mutations.push([path, body]);
      revision++;
      correction.edit_revision++;
      if (path.endsWith('/edit')) correction.edit_owner = String(body.edit_owner);
      else {
        correction.edit_owner = undefined;
        correction.text = body.text ?? '';
      }
      return Response.json({
        task_id: task.id,
        operation_id: body.operation_id,
        disposition: 'completed',
        revision: correction.edit_revision,
      });
    }
  });
  browse('/tasks/orch-alpha');
  await connect();
  const group = await screen.findByRole('region', { name: 'Steering' });
  const queue = screen.getByRole('region', { name: 'Queue' });
  // Act by collapsing Queue and holding the correction before changing it.
  fireEvent.click(within(queue).getByRole('button', { name: /Queue 2/ }));
  expect(within(group).getByRole('button', { name: 'Withdraw' })).toBeVisible();
  fireEvent.click(within(group).getByRole('button', { name: 'Edit' }));
  typeText(
    await within(group).findByRole('textbox', { name: 'Steering message' }),
    'Saved correction',
  );
  const disclosure = within(group).getByRole('button', { name: /Steering 1/ });
  fireEvent.click(disclosure);
  expect(disclosure).toHaveTextContent('Editing');
  fireEvent.click(disclosure);
  expect(within(group).getByRole('textbox', { name: 'Steering message' })).toHaveTextContent(
    'Saved correction',
  );
  fireEvent.click(within(group).getByRole('button', { name: /Save/ }));
  // Assert save uses the held revision and preserves the retained multipart part ID.
  await waitFor(() =>
    expect(mutations).toEqual([
      [
        'tasks/orch-alpha/steering/correction/edit',
        expect.objectContaining({ expected_revision: 0 }),
      ],
      [
        'tasks/orch-alpha/steering/correction',
        expect.objectContaining({
          expected_revision: 1,
          text: 'Saved correction',
          image_ids: [image.id],
        }),
      ],
    ]),
  );
  // Act once the saved correction is authorized for delivery.
  sending = true;
  revision++;
  changed();
  // Assert the timestamp remains and controls are replaced by one persistent non-button pill.
  expect(await within(group).findByText('Sending')).toHaveClass('sf-pill');
  expect(within(group).queryByRole('button', { name: 'Withdraw' })).toBeNull();
  expect(group.querySelector('time')).toHaveAttribute('datetime', PRIOR_DAY_ISO);
  // Act on a placement arriving ahead of refreshed controls.
  act(() =>
    StubEventSource.instances.at(-1)?.emitEvent('task_activity', {
      cursor: 14,
      created_at: PRIOR_DAY_ISO,
      kind: 'steer_posted',
      outgoing: { ...correction, origin: 'steer', item_id: 'correction', file_links: [] },
    }),
  );
  // Assert one row now lives in history, with Queue still collapsed.
  expect(await screen.findByText(correction.text, { selector: 'pre' })).toBeInTheDocument();
  expect(screen.queryByText('Sending', { exact: true })).toBeNull();
  expect(within(queue).getByRole('button', { name: /Queue 2/ })).toHaveAttribute(
    'aria-expanded',
    'false',
  );
});

// Authorization after a takeover does not hide the saved correction behind the revoked editor.
it('shows the authorized correction beside an independently recoverable local edit', async () => {
  // Arrange an editable correction and preserve a separate main draft.
  let revision = 1;
  const correction: SteeringItem = {
    operation_id: 'correction',
    attempt_id: 11,
    admission_cursor: 8,
    edit_revision: 0,
    text: 'Original correction',
    images: [],
    sending: false,
    can_edit: true,
    can_withdraw: true,
  };
  peer((path, body) => {
    if (path === 'tasks/orch-alpha')
      return Response.json({
        ...managed,
        chat: {
          ...working,
          controls: {
            ...controls,
            steering_total: 1,
            steering_revision: revision,
            steering: [correction],
          },
        },
      });
    if (path.endsWith('/correction/edit')) {
      correction.edit_owner = String(body.edit_owner);
      revision++;
      return Response.json({
        task_id: task.id,
        operation_id: body.operation_id,
        disposition: 'completed',
        revision: ++correction.edit_revision,
      });
    }
    if (path.endsWith('/correction/cancel-edit'))
      return Response.json({ message: 'Hold revoked' }, { status: 409 });
  });
  browse('/tasks/orch-alpha');
  await connect();
  const main = await screen.findByLabelText('Instruction');
  typeText(main, 'Main draft');
  const group = within(await screen.findByRole('region', { name: 'Steering' }));
  fireEvent.click(group.getByRole('button', { name: 'Edit' }));
  const editor = await group.findByRole('textbox', { name: 'Steering message' });
  typeText(editor, 'Private correction');
  await waitFor(() => expect(group.getByRole('button', { name: /Save/ })).toBeEnabled());

  // Act by taking over, saving remotely, and authorizing the latest version.
  correction.edit_owner = 'remote';
  revision++;
  correction.edit_revision++;
  changed();
  await waitFor(() => expect(group.getByRole('button', { name: /Save/ })).toBeDisabled());
  Object.assign(correction, {
    text: 'Remotely saved',
    edit_owner: undefined,
    sending: true,
    can_edit: false,
    can_withdraw: false,
  });
  correction.edit_revision++;
  revision++;
  changed();

  // Assert the authoritative content and private copy remain separately visible.
  expect(await group.findByText('Remotely saved')).toBeVisible();
  expect(group.getByText('Sending')).toBeVisible();
  expect(group.getByRole('textbox', { name: 'Steering message' })).toHaveTextContent(
    'Private correction',
  );
  expect(group.getByRole('button', { name: /Save/ })).toBeDisabled();
  expect(main).toHaveTextContent('Main draft');

  // Act by dismissing the private edit after the server revoked the hold.
  fireEvent.click(group.getByRole('button', { name: 'Cancel' }));
  // Assert dismissal neither cancels delivery nor changes the main draft.
  await waitFor(() =>
    expect(group.queryByRole('textbox', { name: 'Steering message' })).toBeNull(),
  );
  expect(group.getByText('Remotely saved')).toBeVisible();
  expect(group.getByText('Sending')).toBeVisible();
  expect(main).toHaveTextContent('Main draft');
});

// A reset can skip both refusal and posting of a known correction.
it('finds only failed corrections missing across a skipped cut and lands on demand', async () => {
  // Arrange three pending corrections and a transcript with no prior delivery problems.
  const pending: SteeringItem[] = ['refused', 'delivered', 'withdrawn'].map((operation_id, i) => ({
    operation_id,
    attempt_id: 11,
    admission_cursor: 6 + i,
    edit_revision: 0,
    accepted_at: PRIOR_DAY_ISO,
    text: operation_id,
    images: [],
    sending: false,
    can_edit: true,
    can_withdraw: true,
  }));
  const lookups: string[] = [];
  const jumps: string[] = [];
  let reset = false;
  peer((path) => {
    if (path.startsWith('operations/')) {
      const id = path.split('/').at(-1) ?? '';
      lookups.push(id);
      return Response.json({
        operation_id: id,
        task_id: task.id,
        attempt_id: 11,
        disposition: id === 'refused' ? 'failed' : id === 'delivered' ? 'completed' : 'withdrawn',
        admission_cursor: 6,
        placement_cursor: id === 'withdrawn' ? undefined : 22,
        accepted_at: PRIOR_DAY_ISO,
      });
    }
    if (path.startsWith('tasks/orch-alpha')) {
      const around = path.includes('around_cursor=');
      if (around) jumps.push(path);
      return Response.json({
        ...managed,
        cursor: reset ? 330 : 10,
        chat: {
          ...working,
          controls: {
            ...controls,
            steering_revision: reset ? 8 : 3,
            steering: reset ? [] : pending,
            steering_total: reset ? 0 : pending.length,
          },
        },
        timeline: around
          ? [
              {
                cursor: 22,
                created_at: PRIOR_DAY_ISO,
                kind: 'steer_posted',
                outgoing: {
                  ...pending[0],
                  origin: 'steer',
                  item_id: 'refused',
                  text: 'Recovered correction',
                  file_links: [],
                  exception: { status: 'not_delivered', diagnostic: 'Refused' },
                },
              },
            ]
          : [
              {
                cursor: reset ? 330 : 10,
                created_at: PRIOR_DAY_ISO,
                kind: 'text',
                chat: {
                  attempt_id: 11,
                  item_id: 'output',
                  text: reset ? 'Later output' : 'Earlier output',
                },
              },
            ],
      });
    }
  });
  browse('/tasks/orch-alpha');
  await connect();
  await screen.findByText('refused', { selector: '.sf-queue-body' });
  const viewedKey = `subfleet:viewed:${task.id}`;
  const viewedBefore = localStorage.getItem(viewedKey);
  expect(lookups).toEqual([]);

  // Act by replacing the cut past the refusal and the disappeared corrections.
  reset = true;
  act(() => StubEventSource.instances.at(-1)?.emitEvent('task_reset', {}));
  const cue = await screen.findByRole('button', { name: /Show message with a delivery issue/ });
  // Assert only one cue appears, with no unsolicited history navigation.
  expect(lookups.sort()).toEqual(['delivered', 'refused', 'withdrawn']);
  expect(jumps).toEqual([]);
  expect(
    screen.getAllByRole('button', { name: /Show message with a delivery issue/ }),
  ).toHaveLength(1);
  fireEvent.click(cue);
  expect(await screen.findByText('Recovered correction', { selector: 'pre' })).toBeVisible();
  expect(jumps).toEqual([expect.stringContaining('around_cursor=22')]);
  expect(localStorage.getItem(viewedKey)).toBe(viewedBefore);
});

// Recovery copies originals atomically into the editor and never resends automatically.
it('restores uncertain original parts in order after an occupied draft and a failed fetch', async () => {
  // Arrange a failed chat whose posted instruction owns an uncertain delivery exception.
  stubAttachmentUrls();
  const diagnostic = 'Connection ended after submission';
  const images = ['image/heic', 'image/tiff'].map((media_type, index) => ({
    id: `saved-${index}`,
    media_type,
    size: 15,
    width: 1,
    height: 1,
  }));
  const row: Activity = {
    cursor: 9,
    created_at: PRIOR_DAY_ISO,
    kind: 'ordinary_posted',
    outgoing: {
      origin: 'ordinary',
      operation_id: 'send',
      attempt_id: 1,
      item_id: 'input',
      text: 'Saved instruction',
      images,
      accepted_at: PRIOR_DAY_ISO,
      file_links: [],
      exception: { status: 'uncertain', diagnostic },
    },
  };
  const reads: string[] = [];
  const sent: string[] = [];
  let offline = true;
  let resumed = false;
  let holdOriginal = false;
  let releaseOriginal: ((value: Response) => void) | undefined;
  peer((path, body) => {
    if (path === 'tasks/orch-alpha')
      return Response.json({
        ...managed,
        timeline: [row],
        chat: resumed
          ? { ...ready, controls: { ...controls, can_queue: false } }
          : {
              ...ready,
              status: 'failed',
              can_send: false,
              can_open: true,
              attempt_id: 1,
              delivery: 'uncertain',
              outcome: 'failed',
              error: diagnostic,
            },
      });
    if (path.includes('/images/')) {
      reads.push(path);
      if (offline && path.endsWith('saved-1'))
        return Response.json({ error: 'Original is unavailable' }, { status: 503 });
      if (holdOriginal && path.endsWith('saved-1'))
        return new Promise((resolve) => {
          releaseOriginal = resolve;
        });
      // The response MIME is deliberately uninformative; the canonical manifest owns it.
      return new Response(path.endsWith('saved-0') ? 'heic original' : 'tiff original');
    }
    if (path.endsWith('/open')) {
      resumed = true;
      return Response.json({ task_id: task.id, disposition: 'completed' });
    }
    if (path.endsWith('/messages')) {
      sent.push(body.text ?? '');
      return Response.json({ task_id: task.id, disposition: 'completed' });
    }
  });
  browse('/tasks/orch-alpha');
  await connect();
  const field = await screen.findByLabelText('Instruction');
  const restore = await screen.findByRole('button', { name: 'Restore draft' });
  // Act on the visible exception status and verify there's only one diagnostic owner.
  expect(screen.queryByText(diagnostic)).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Delivery uncertain' }));
  expect(screen.getAllByText(diagnostic)).toHaveLength(1);
  fireEvent.click(screen.getByRole('button', { name: 'Delivery uncertain' }));
  typeText(field, 'New work');
  fireEvent.click(restore);
  expect(await screen.findByText(/Clear the current draft/)).toBeVisible();
  expect(field).toHaveTextContent('New work');
  expect(reads).toEqual([]);
  // Act on an empty editor but fail the second original image read.
  typeText(field, '');
  fireEvent.click(restore);
  expect(await screen.findByText(/Original is unavailable/)).toBeVisible();
  expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe('');
  // Act with a delayed original while the operator types and then clears newer work.
  offline = false;
  holdOriginal = true;
  fireEvent.click(restore);
  await waitFor(() => expect(releaseOriginal).toBeDefined());
  typeText(field, 'Typed during restore');
  typeText(field, '');
  releaseOriginal?.(new Response('tiff original'));
  // Assert clearing back to empty did not give the superseded restore permission to write.
  expect(await screen.findByText(/Draft changed while restoring/)).toBeVisible();
  expect(EditorView.findFromDOM(field)?.state.doc.toString()).toBe('');
  // Act again with a stable empty draft, before resuming the chat.
  holdOriginal = false;
  fireEvent.click(restore);
  await waitFor(() => expect(field).toHaveTextContent('Saved instruction'));
  expect(screen.getByText(/Sending it again could duplicate work/)).toBeVisible();
  expect(reads.slice(-2)).toEqual(images.map(({ id }) => `tasks/orch-alpha/images/${id}`));
  expect(sent).toEqual([]);
  fireEvent.click(screen.getByRole('button', { name: 'Resume chat' }));
  await waitFor(() => expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled());
  // Assert the rebuilt draft submits canonical MIME types, retaining manifest order.
  fireEvent.click(screen.getByRole('button', { name: /Send/ }));
  await waitFor(() => expect(sent).toEqual(['Saved instruction']));
  const body = vi
    .mocked(globalThis.fetch)
    .mock.calls.find(([url]) => String(url).endsWith('/messages'))?.[1]?.body;
  const files = body instanceof FormData ? (body.getAll('images') as File[]) : [];
  expect(files.map((file) => file.type)).toEqual(['image/heic', 'image/tiff']);
  const originals = await Promise.all(
    files.map(
      (file) =>
        new Promise((resolve, reject) => {
          const reader = new FileReader();
          reader.onload = () => resolve(reader.result);
          reader.onerror = () => reject(reader.error);
          reader.readAsText(file);
        }),
    ),
  );
  expect(originals).toEqual(['heic original', 'tiff original']);
});

// Older continuations never replace the pinned Steering cut, while prose does not invalidate it.
it('revalidates loaded Steering pages only when their revision changes', async () => {
  // Arrange a pending first page and a continuation served from a controlled revision.
  let revision = 2;
  let returned = 1;
  const correction = (id: number, text: string): SteeringItem => ({
    operation_id: `part-${id}`,
    attempt_id: 11,
    admission_cursor: id,
    accepted_at: PRIOR_DAY_ISO,
    edit_revision: 0,
    text,
    images: [],
    sending: false,
    can_edit: true,
    can_withdraw: true,
  });
  const requests: string[] = [];
  peer((path) => {
    if (path === 'tasks/orch-alpha')
      return Response.json({
        ...managed,
        chat: {
          ...working,
          controls: {
            ...controls,
            steering: [correction(8, 'Pinned')],
            steering_total: 2,
            steering_revision: revision,
            has_more_steering: true,
          },
        },
      });
    if (path.includes('/steering?')) {
      requests.push(path);
      return Response.json({
        items: [correction(9, `Continuation ${returned}`)],
        steering_revision: returned,
        steering_total: 2,
        has_more: false,
      });
    }
  });
  browse('/tasks/orch-alpha');
  await connect();
  const steering = within(await screen.findByRole('region', { name: 'Steering' }));
  // Act on the first attempt to load more from an overtaken server response.
  fireEvent.click(steering.getByRole('button', { name: 'More corrections' }));
  expect(await screen.findByRole('alert')).toHaveTextContent(/Steering changed/);
  expect(steering.queryByText('Continuation 1')).toBeNull();
  // Act again with a page from the current revision.
  returned = 2;
  fireEvent.click(steering.getByRole('button', { name: 'More corrections' }));
  expect(await steering.findByText('Continuation 2')).toBeVisible();
  expect(requests).toEqual(Array(2).fill(expect.stringContaining('after_cursor=8&limit=50')));
  // Assert a prose event cannot evict or refetch the continuation.
  act(() =>
    StubEventSource.instances.at(-1)?.emitEvent('task_activity', {
      cursor: 15,
      kind: 'text',
      created_at: PRIOR_DAY_ISO,
      chat: { attempt_id: 11, item_id: 'answer', text: 'Progress' },
    }),
  );
  expect(steering.getByText('Continuation 2')).toBeVisible();
  expect(requests).toHaveLength(2);
  // Act on a new pinned revision; the already requested continuation renews automatically.
  revision = returned = 3;
  changed();
  expect(await steering.findByText('Continuation 3')).toBeVisible();
  expect(steering.queryByText('Continuation 2')).toBeNull();
  expect(requests).toHaveLength(3);
});
