import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { emptyProjectPage } from '../test/fixtures';
import { browse, StubEventSource, task } from '../test/shell';
import { activity, connect, managed, peer, ready, typeText } from '../test/workbench';

describe('Managed workbench', () => {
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
    await connect({ mismatch: true });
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
    expect(screen.getByRole('button', { name: 'Reconnect' })).toBeVisible();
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
    fireEvent.click(screen.getByRole('button', { name: 'Reconnect' }));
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

  // Recover the durable chat after the initial create reply is lost.
  it('shows the recovered task in the launch dialog after losing a create reply', async () => {
    // Arrange a registered project and a server that loses the original reply.
    let operation: string | undefined;
    const project = { key: 'demo', name: 'Demo', root_path: '/alias', is_git: false };
    peer((path, body) => {
      if (path === 'projects') return Response.json([project]);
      if (path.startsWith('tasks?')) return Response.json(emptyProjectPage(project));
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
    fireEvent.click(await screen.findByRole('button', { name: 'New chat in Demo' }));
    await screen.findByRole('button', { name: 'Plan' });
    // Act by starting a chat in the selected project.
    await waitFor(() => expect(screen.getByRole('button', { name: 'Start chat' })).toBeEnabled());
    fireEvent.click(screen.getByText('Start chat'));
    // Assert the recovered receipt can open the same chat.
    const dialog = within(screen.getByRole('dialog'));
    fireEvent.click(await dialog.findByRole('link', { name: 'Open new chat' }));
    expect(await screen.findByLabelText('Instruction')).toBeVisible();
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});
