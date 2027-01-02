import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Activity, SteeringItem } from '../api/types';
import pendingGroupStyles from '../components/composer/PendingGroup.module.css';
import { controls, stubAttachmentUrls, working } from '../test/composer';
import { browse, PRIOR_DAY_ISO, StubEventSource, task } from '../test/shell';
import { connect, managed, peer, ready, typeText } from '../test/workbench';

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
  await screen.findByText('refused', { selector: `.${pendingGroupStyles.queueBody}` });
  const viewedKey = `subfleet:viewed:${task.id}`;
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
  // Flush the visible reset cut before jumping so the delayed write cannot be mistaken for navigation.
  fireEvent(window, new Event('pagehide'));
  expect(localStorage.getItem(viewedKey)).toBe('330');
  fireEvent.click(cue);
  expect(await screen.findByText('Recovered correction', { selector: 'pre' })).toBeVisible();
  expect(jumps).toEqual([expect.stringContaining('around_cursor=22')]);
  fireEvent(window, new Event('pagehide'));
  expect(localStorage.getItem(viewedKey)).toBe('330');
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
  const emptyDraft = field.textContent ?? '';
  // Assert the diagnostic starts collapsed.
  expect(screen.queryByText(diagnostic)).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Delivery uncertain' }));
  // Assert the expanded exception is the only diagnostic owner.
  expect(screen.getAllByText(diagnostic)).toHaveLength(1);
  // Act by attempting recovery with an occupied draft.
  fireEvent.click(screen.getByRole('button', { name: 'Delivery uncertain' }));
  typeText(field, 'New work');
  fireEvent.click(restore);
  // Assert recovery shows an alert without touching the draft or fetching attachments.
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(field).toHaveTextContent('New work');
  expect(reads).toEqual([]);
  // Act on an empty editor but fail the second original image read.
  typeText(field, '');
  fireEvent.click(restore);
  // Assert the failed read leaves the empty draft untouched.
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(reads).toEqual(images.map(({ id }) => `tasks/orch-alpha/images/${id}`));
  expect(field.textContent).toBe(emptyDraft);
  // Act with a delayed original while the operator types and then clears newer work.
  offline = false;
  holdOriginal = true;
  fireEvent.click(restore);
  await waitFor(() => expect(releaseOriginal).toBeDefined());
  typeText(field, 'Typed during restore');
  typeText(field, '');
  releaseOriginal?.(new Response('tiff original'));
  // Assert clearing back to empty did not give the superseded restore permission to write.
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(field.textContent).toBe(emptyDraft);
  // Act again with a stable empty draft, before resuming the chat.
  holdOriginal = false;
  fireEvent.click(restore);
  // Assert a successful restore copies the originals without submitting them.
  await waitFor(() => expect(field).toHaveTextContent('Saved instruction'));
  expect(screen.getByText(/Sending it again could duplicate work/)).toBeVisible();
  expect(reads.slice(-2)).toEqual(images.map(({ id }) => `tasks/orch-alpha/images/${id}`));
  expect(sent).toEqual([]);
  // Act by resuming the chat and explicitly sending the restored draft.
  fireEvent.click(screen.getByRole('button', { name: 'Resume chat' }));
  await waitFor(() => expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled());
  fireEvent.click(screen.getByRole('button', { name: /Send/ }));
  // Assert the rebuilt draft submits canonical MIME types, retaining manifest order.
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
