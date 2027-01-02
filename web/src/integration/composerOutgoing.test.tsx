import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { expect, it } from 'vitest';
import type { SteeringItem } from '../api/types';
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
  const emptyDraft = field.textContent ?? '';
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
  await waitFor(() => {
    const message = screen
      .getAllByRole('article')
      .find((article) => within(article).queryAllByRole('img').length > 0);
    expect(message).toBeDefined();
    if (!message) return;
    expect(
      within(message)
        .getAllByRole('img')
        .map((img) => img.getAttribute('src')),
    ).toEqual(parts.map(({ id }) => `/api/v1/web/tasks/${task.id}/images/${id}`));
  });
  expect(field.textContent).toBe(emptyDraft);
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
  expect(within(group).getByRole('button', { name: /Steering 1/ })).toHaveAttribute(
    'aria-expanded',
    'true',
  );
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
  expect(await within(group).findByText('Sending')).toBeVisible();
  expect(within(group).queryByRole('button', { name: 'Sending' })).toBeNull();
  expect(within(group).queryByRole('button', { name: 'Withdraw' })).toBeNull();
  expect(within(group).queryByRole('button', { name: 'Edit' })).toBeNull();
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
  let deferSteering = true;
  let resolveSteering: ((response: Response) => void) | undefined;
  const steeringBody = () => ({
    items: [correction(9, `Continuation ${returned}`)],
    steering_revision: returned,
    steering_total: 2,
    has_more: false,
  });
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
      if (deferSteering) {
        deferSteering = false;
        return new Promise<Response>((resolve) => {
          resolveSteering = resolve;
        });
      }
      return Response.json(steeringBody());
    }
  });
  browse('/tasks/orch-alpha');
  await connect();
  const steering = within(await screen.findByRole('region', { name: 'Steering' }));
  // Act on the first attempt with a duplicate click while the continuation is in flight.
  const moreButton = steering.getByRole('button', { name: 'More corrections (1)' });
  fireEvent.click(moreButton);
  fireEvent.click(moreButton);
  // Assert the button locks immediately with busy state and does not duplicate the fetch.
  await waitFor(() => expect(moreButton).toBeDisabled());
  expect(moreButton).toHaveAttribute('aria-busy', 'true');
  expect(requests).toHaveLength(1);
  resolveSteering?.(Response.json(steeringBody()));
  // Assert the mismatched page is rejected with an inline retryable error inside Steering.
  expect(await steering.findByRole('alert')).toHaveTextContent(/Steering changed/);
  expect(steering.queryByText('Continuation 1')).toBeNull();
  // Act again with a page from the current revision.
  returned = 2;
  fireEvent.click(steering.getByRole('button', { name: 'Retry (1)' }));
  // Assert the continuation appears and retries from the same raw boundary.
  expect(await steering.findByText('Continuation 2')).toBeVisible();
  expect(requests).toEqual(Array(2).fill(expect.stringContaining('after_cursor=8&limit=50')));
  // Act by receiving unrelated prose.
  act(() =>
    StubEventSource.instances.at(-1)?.emitEvent('task_activity', {
      cursor: 15,
      kind: 'text',
      created_at: PRIOR_DAY_ISO,
      chat: { attempt_id: 11, item_id: 'answer', text: 'Progress' },
    }),
  );
  // Assert prose does not evict or refetch the continuation.
  expect(steering.getByText('Continuation 2')).toBeVisible();
  expect(requests).toHaveLength(2);
  // Act on a new pinned revision while deferring renewal; automatic restoration locks without spinning.
  revision = returned = 3;
  deferSteering = true;
  changed();
  const renewalButton = await steering.findByRole('button', { name: 'More corrections (1)' });
  await waitFor(() => expect(renewalButton).toBeDisabled());
  expect(renewalButton).not.toHaveAttribute('aria-busy', 'true');
  resolveSteering?.(Response.json(steeringBody()));
  // Assert the renewed page replaces the prior continuation.
  expect(await steering.findByText('Continuation 3')).toBeVisible();
  expect(steering.queryByText('Continuation 2')).toBeNull();
  expect(requests).toHaveLength(3);
});
