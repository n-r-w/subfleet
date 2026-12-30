import { EditorView } from '@codemirror/view';
import { fireEvent, screen, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { changed, controls, item, limits, stubAttachmentUrls, working } from '../test/composer';
import { browse, task } from '../test/shell';
import { connect, managed, peer, ready, typeText } from '../test/workbench';

describe('Managed composer', () => {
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
          if (Number(body.item_id) === 6)
            return Response.json({ task_id: task.id, disposition: 'completed', revision: 8 });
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
      await waitFor(() =>
        expect(screen.getByLabelText('Queued message')).toHaveTextContent('Later'),
      );
      expect(screen.getByLabelText('Queued message')).toHaveFocus();
      expect(screen.getByText('Review')).toBeVisible();
      expect(screen.queryByLabelText('Remove image 1')).toBeNull();
      // Act: cancel B under the original hold.
      fireEvent.click(screen.getByText('Cancel'));
      // Assert there was no intervening release or blind resume.
      await waitFor(() => expect(screen.queryByLabelText('Queued message')).toBeNull());
      expect(posts).toHaveLength(3);
      expect(posts[1]).toEqual([
        'tasks/orch-alpha/queue/pause',
        { operation_id: expect.any(String), edit_owner: owner, item_id: 6, revision: 7 },
      ]);
      expect(posts[2]).toEqual([
        'tasks/orch-alpha/queue/cancel-edit',
        { operation_id: expect.any(String), edit_owner: owner, item_id: 6, revision: 8 },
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
    const button = screen.getAllByRole('button', { name: 'Take over edit' })[0] as HTMLElement;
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
    stubAttachmentUrls();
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
              queue_revision: 9 + version - 7,
              queue: [
                { ...item, text: version > 7 ? 'Remote Queue save' : item.text, revision: version },
                controls.queue[1],
              ],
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
    // Act: try reserved commands in the edit card.
    for (const text of [' /compact', '/COMPACT']) {
      typeText(field, text);
      // Assert that neither form can be saved as queued text.
      expect(screen.getByRole('alert')).toBeVisible();
      expect(screen.getByRole('button', { name: /Save/ })).toBeDisabled();
      fireEvent.keyDown(field, { key: 'Enter' });
      expect(mutations).toHaveLength(0);
    }
    // Act: invalidate the target from another tab.
    typeText(field, 'Replace');
    version++;
    changed();
    const warning = await screen.findByText(/changed in another tab/i);
    expect(warning).toBeVisible();
    expect(warning).toHaveClass('sf-queue-warning');
    const recovered = screen.getByLabelText('Queued message');
    fireEvent.keyDown(recovered, { key: 'Enter' });
    // Assert the authoritative Queue row and the private copy coexist, but the latter cannot save.
    expect(screen.getByText('Remote Queue save')).toBeVisible();
    expect(recovered).toHaveTextContent('Replace');
    expect(mutations).toHaveLength(0);
    fireEvent.keyDown(recovered, { key: 'Escape' });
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
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: 'Withdraw' })[0]).toBeEnabled(),
    );
    fireEvent.click(screen.getAllByRole('button', { name: 'Withdraw' })[0] as HTMLElement);
    await waitFor(() =>
      expect(mutations[1]).toEqual([
        expect.stringMatching(/^tasks\/orch-alpha\/queue\/5\?operation_id=.+&revision=8$/),
        {},
      ]),
    );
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
});
