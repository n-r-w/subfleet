import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  changed,
  controls,
  image,
  invoiceMention,
  item,
  mentionResults,
  pasteScreenshot,
  starting,
  stubAttachmentUrls,
  working,
} from '../test/composer';
import { browse, PRIOR_DAY_ISO, task } from '../test/shell';
import { connect, managed, managedTask, peer, ready, typeText } from '../test/workbench';

describe('Managed composer', () => {
  beforeEach(stubAttachmentUrls);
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
    // Act: attach an image and save without waiting for the preview.
    expect(screen.getAllByLabelText('Attach images')[0]).toHaveAttribute('accept', 'image/*');
    const file = new File(['image'], 'test.webp', { type: 'image/webp' });
    fireEvent.paste(field, { clipboardData: { files: [file] } });
    expect(screen.getByRole('button', { name: /Save/ })).toBeEnabled();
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

  // Standalone commands do not allow attachments, even if ordinary messages allow them.
  it('runs an advertised standalone command after removing its attachment', async () => {
    // Arrange a ready chat with a standalone command and a saved timeline image.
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
    // Act: draft a command with an image, then remove the attachment.
    typeText(field, '/explain details');
    fireEvent.paste(field, {
      clipboardData: { files: [new File(['bad'], 'bad.gif', { type: 'image/gif' })] },
    });
    expect(screen.getByRole('button', { name: /Run command/ })).toBeDisabled();
    fireEvent.click(screen.getByLabelText('Remove image 1'));
    await waitFor(() => expect(screen.getByRole('button', { name: /Run command/ })).toBeEnabled());
    fireEvent.click(screen.getByRole('button', { name: /Run command/ }));

    // Assert the advertised command is dispatched with its capability revision.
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
    const files = Array.from(
      { length: 5 },
      (_, i) => new File(['image'], `${i}.webp`, { type: 'image/webp' }),
    );
    const queuedImages = files.map((file, i) => ({
      ...image,
      id: `queued-image-${i}`,
      size: file.size,
      media_type: file.type,
    }));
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
                    { ...item, text: 'Follow-up', images: queuedImages },
                    { ...item, id: 6, text: 'Fourth queued message', images: [] },
                    { ...item, id: 7, text: 'Fifth queued message', images: [] },
                    { ...item, id: 8, text: 'Last queued message', images: [] },
                  ]
                : [],
            },
          },
        });
      if (path === 'tasks/orch-alpha/mentions?q=src%2Fi') return mentionResults([invoiceMention]);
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

    // Act: queue more than four images while capabilities are still unknown.
    typeText(field, 'Follow-up');
    fireEvent.paste(field, { clipboardData: { files } });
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
    expect(upload instanceof FormData && upload.getAll('images')).toEqual(files);

    // Act: keep an independent main draft and open the third queue item for editing.
    typeText(field, 'Unsent main draft');
    await pasteScreenshot(field);
    const toggle = within(queue).getByRole('button', { name: 'Queue 6' });
    expect(within(queue).getByRole('img', { name: 'Images: 5' })).toBeVisible();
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

    // Act: add a clearly non-image file and verify the editor alone reports it.
    reveal.mockClear();
    const save = within(queue).getByRole('button', { name: 'Save ↵' });
    fireEvent.paste(edit, {
      clipboardData: { files: [new File(['PDF'], 'notes.pdf', { type: 'application/pdf' })] },
    });
    expect(card.getByRole('alert')).toHaveTextContent('Replace unsupported file. Choose an image.');
    expect(screen.getAllByRole('alert')).toEqual([card.getByRole('alert')]);
    expect(within(queue).getByText('notes.pdf')).toBeVisible();
    expect(save).toBeDisabled();
    const editCard = edit.closest('.sf-queue-edit');
    expect(reveal.mock.contexts).toContain(editCard);
    fireEvent.click(within(queue).getByRole('button', { name: 'Remove image 6' }));
    reveal.mockClear();
    await pasteScreenshot(edit, within(queue), 6);
    await waitFor(() => expect(save).toBeEnabled());
    expect(reveal.mock.contexts).toContain(editCard);
    expect(within(queue).getByLabelText('Queued message')).toBe(edit);
    reveal.mockRestore();
    fireEvent.click(save);

    // Assert save retains the stored attachments in order and uploads the new file.
    await waitFor(() =>
      expect(mutations).toContainEqual([
        'tasks/orch-alpha/queue/5',
        expect.objectContaining({ image_ids: [...queuedImages.map(({ id }) => id), ''] }),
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

  // Published counts and invalid local files are reported before submission.
  it.each([
    [{ max_per_message: 1 }, ['image/webp', 'image/webp'], 'maximum 1 per message'],
    [{ max_per_request: 1 }, ['image/webp', 'image/webp'], 'maximum 1 per request'],
    [{}, ['image/png'], 'Remove empty image file.'],
    [{}, ['text/plain'], 'Replace unsupported file. Choose an image.'],
  ] as const)('reports an attachment constraint: %s %s', async (images, types, warning) => {
    // Arrange a ready chat with the advertised image budget.
    peer((path) =>
      path === 'tasks/orch-alpha'
        ? Response.json({
            ...managed,
            chat: { ...ready, controls: { ...controls, can_queue: false, images } },
          })
        : undefined,
    );
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    const files = types.map(
      (type, i) => new File(type === 'image/png' ? [] : ['content'], `file-${i}`, { type }),
    );

    // Act: paste the invalid set and try submitting with the shortcut.
    fireEvent.paste(field, { clipboardData: { files } });
    fireEvent.keyDown(field, { key: 'Enter' });

    // Assert the model constraint or invalid file is explained before submission.
    expect(screen.getByRole('alert')).toHaveTextContent(warning);
    expect(screen.getByRole('button', { name: 'Send ↵' })).toBeDisabled();
    expect(vi.mocked(fetch).mock.calls.some(([url]) => String(url).endsWith('/messages'))).toBe(
      false,
    );
  });

  // Local preview success is not a condition of sending image files.
  it('submits a generic PNG, parameterized SVG and HEIC even when the HEIC cannot preview', async () => {
    // Arrange a ready chat that supports images without a published ceiling.
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: { ...ready, controls: { ...controls, can_queue: false, images: {} } },
        });
      if (path === 'tasks/orch-alpha/messages')
        return Response.json({ task_id: task.id, disposition: 'completed' });
    });
    browse('/tasks/orch-alpha');
    await connect();
    const files = [
      new File([Uint8Array.of(137, 80, 78, 71, 13, 10, 26, 10)], 'diagram.png', {
        type: 'application/octet-stream',
      }),
      new File(['<svg xmlns="http://www.w3.org/2000/svg"/>'], 'diagram.svg', {
        type: 'image/svg+xml;charset=utf-8',
      }),
      new File(['image'], 'photo.heic', { type: 'image/heic' }),
    ];

    // Act: wait for journal restore, use the general image picker, and simulate HEIC decode failure.
    await screen.findByLabelText('Instruction');
    const picker = await screen.findByLabelText('Attach images');
    expect(picker).toHaveAttribute('accept', 'image/*');
    fireEvent.change(picker, { target: { files } });
    fireEvent.error(await screen.findByRole('img', { name: 'Attachment 3' }));

    // Assert the failed preview remains removable and all original files are submitted.
    expect(screen.getByText('photo.heic')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Remove image 3' })).toBeEnabled();
    const send = screen.getByRole('button', { name: 'Send ↵' });
    expect(send).toBeEnabled();
    fireEvent.click(send);
    await waitFor(() => {
      const request = vi
        .mocked(fetch)
        .mock.calls.find(([url]) => String(url).endsWith('/messages'))?.[1];
      const upload = request?.body;
      expect(upload instanceof FormData && upload.getAll('images')).toEqual(files);
    });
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
});
