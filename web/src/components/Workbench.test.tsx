import 'fake-indexeddb/auto';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { browse, detail, PRIOR_DAY_ISO, page, StubEventSource, task } from '../test/shell';

describe('Managed workbench', () => {
  const originalFetch = globalThis.fetch;
  beforeEach(() => {
    StubEventSource.instances = [];
    vi.stubGlobal('EventSource', StubEventSource);
  });
  afterEach(() => {
    globalThis.fetch = originalFetch;
    vi.unstubAllGlobals();
  });
  const options = {
    configurations: ['Review', 'Plan'],
    revision: 'r',
    directories: ['/alias'],
    workflows: ['audit'],
  };
  const managedTask = {
    ...task,
    kind: 'managed',
    configuration: 'Plan',
    physical_cwd: '/actual',
    status: 'active',
  };
  const ready = { status: 'ready', revision: 1, epoch: 1, can_send: true, can_open: false };
  const managed = { ...detail, task: managedTask, chat: ready, timeline: [] as unknown[] };
  const activity = (
    cursor: number,
    kind: string,
    text: string,
    delta = false,
    attempt = 1,
    item = 'reply',
  ) => ({
    cursor,
    kind,
    created_at: PRIOR_DAY_ISO,
    chat: { attempt_id: attempt, item_id: item, text, delta },
  });
  function peer(
    handle: (
      path: string,
      body: Record<string, string>,
    ) => Response | Promise<Response> | undefined,
  ) {
    localStorage.clear();
    sessionStorage.clear();
    globalThis.fetch = vi.fn(async (input, init) => {
      const path = String(input).split('/web/')[1] ?? '';
      const response = handle(path, JSON.parse(String(init?.body ?? '{}')));
      if (response) return response;
      if (path === 'launch-options') return Response.json(options);
      if (path === 'tasks/outcomes') return Response.json({ outcomes: [] });
      if (path.startsWith('tasks?')) return Response.json(page);
      if (path === 'tasks/orch-alpha') return Response.json(managed);
      throw new Error(`Unexpected ${path}`);
    });
  }
  async function connect() {
    await waitFor(() => expect(StubEventSource.instances.at(-1)).toBeDefined());
    act(() => StubEventSource.instances.at(-1)?.emitOpen());
    await screen.findByText('Live');
  }

  it('reviews host resolution and permitted workflow before launch, retaining choices on rejection', async () => {
    const launches: Record<string, string>[] = [];
    peer((path, body) => {
      if (path === 'workspace-resolution') {
        if (body.cwd === '/bad')
          return Response.json(
            { field: 'cwd', error: 'missing directory', recovery: 'Choose another directory' },
            { status: 400 },
          );
        return Response.json({ ...body, physical_cwd: '/actual', workflows: ['audit'] });
      }
      if (path === 'tasks') {
        launches.push(body);
        return Response.json(
          {
            operation_id: body.operation_id,
            task_id: task.id,
            disposition: 'admitted',
            kind: 'create',
            epoch: 1,
          },
          { status: 202 },
        );
      }
    });
    browse();
    await connect();
    fireEvent.click(screen.getByRole('button', { name: 'New chat' }));
    await screen.findByRole('option', { name: 'Plan' });
    fireEvent.change(screen.getByLabelText('Orchestrator'), { target: { value: 'Plan' } });
    fireEvent.change(screen.getByLabelText('Workspace path'), { target: { value: '/bad' } });
    fireEvent.click(screen.getByText('Review workspace'));
    await waitFor(() => expect(screen.getByText(/missing directory/)).toBeVisible());
    expect(screen.getByLabelText('Orchestrator')).toHaveValue('Plan');
    fireEvent.change(screen.getByLabelText('Workspace'), { target: { value: '/alias' } });
    fireEvent.click(screen.getByText('Review workspace'));
    await waitFor(() => expect(screen.getByText('/actual')).toBeVisible());
    expect(launches).toHaveLength(0);
    fireEvent.change(screen.getByLabelText('Initial workflow'), { target: { value: 'audit' } });
    fireEvent.click(screen.getByText('Start chat'));
    expect(await screen.findByLabelText('Instruction')).toBeVisible();
    expect(launches).toEqual([
      {
        operation_id: expect.any(String),
        cwd: '/alias',
        physical_cwd: '/actual',
        revision: 'r',
        configuration: 'Plan',
        workflow: 'audit',
      },
    ]);
  });

  it('gates send on current controls, retries launch without text and renames without sending', async () => {
    let chat = { ...ready, status: 'failed', can_send: false, can_open: true };
    const commands: unknown[] = [];
    peer((path, body) => {
      if (body.operation_id) {
        commands.push([path, body]);
        return Response.json({
          task_id: task.id,
          operation_id: body.operation_id,
          disposition: 'completed',
          kind: path.endsWith('open') ? 'open' : 'rename',
        });
      }
      if (path === 'tasks/orch-alpha') return Response.json({ ...managed, chat });
    });
    browse('/tasks/orch-alpha');
    const field = await screen.findByLabelText('Instruction');
    await connect();
    fireEvent.change(field, { target: { value: 'draft' } });
    expect(screen.getByRole('button', { name: /Send/ })).toBeDisabled();
    fireEvent.click(screen.getByText('Retry launch'));
    await waitFor(() => expect(commands).toHaveLength(1));
    expect(commands[0]).toEqual(['tasks/orch-alpha/open', { operation_id: expect.any(String) }]);
    chat = ready;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    await waitFor(() => expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled());
    fireEvent.click(screen.getByLabelText('Rename chat'));
    fireEvent.change(screen.getByLabelText('Chat title'), { target: { value: 'New title' } });
    fireEvent.click(screen.getByText('Save title'));
    await waitFor(() =>
      expect(commands[1]).toEqual([
        'tasks/orch-alpha',
        { title: 'New title', operation_id: expect.any(String) },
      ]),
    );
    expect(field).toHaveValue('draft');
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
    fireEvent.change(input, { target: { value: 'first' } });
    fireEvent.keyDown(input, { key: 'Enter', isComposing: true });
    fireEvent.keyDown(input, { key: 'Enter', shiftKey: true });
    fireEvent.keyDown(input, { key: 'Enter' });
    await screen.findByText(/unconfirmed/i);
    expect(sent).toEqual([{ operation_id: expect.any(String), text: 'first' }]);
    act(() => StubEventSource.instances.at(-1)?.emitError());
    expect(screen.getByText('Reconnect')).toBeVisible();
    expect(screen.getByRole('button', { name: /Send/ })).toBeDisabled();
    fireEvent.change(input, { target: { value: 'second' } });
    first.unmount();
    found = true;
    browse('/tasks/orch-alpha');
    await screen.findByLabelText('Instruction');
    await connect();
    await waitFor(() => expect(screen.getByLabelText('Instruction')).toHaveValue('second'));
    await waitFor(() => expect(checks.at(-1)).toBe(`operations/${sent[0]?.operation_id}`));
    await waitFor(() => expect(screen.getByText('first')).toBeVisible());
    await waitFor(() => expect(screen.queryByText(/unconfirmed/i)).toBeNull());
    expect(sent).toHaveLength(1);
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
    fireEvent.change(field, { target: { value: 'important' } });
    await waitFor(() => expect(screen.getByRole('button', { name: /Send/ })).toBeEnabled());
    const storage = vi.spyOn(IDBObjectStore.prototype, 'put').mockImplementation(() => {
      throw new Error('disk full');
    });
    try {
      fireEvent.click(screen.getByRole('button', { name: /Send/ }));
      expect(await screen.findByText(/disk full/)).toBeVisible();
      expect(field).toHaveValue('important');
      expect(screen.queryByText(/unconfirmed/i)).toBeNull();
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
    fireEvent.change(field, { target: { value: 'lost' } });
    fireEvent.click(screen.getByRole('button', { name: /Send/ }));
    await waitFor(() => expect(sent).toHaveLength(1));
    act(() => StubEventSource.instances.at(-1)?.emitError());
    restored = true;
    fireEvent.click(screen.getByText('Reconnect'));
    await connect();
    await waitFor(() => expect(field).toHaveValue(''));
    expect(sent).toHaveLength(1);
  });

  it('recovers the exact original submission explicitly after a missing receipt, not a later draft', async () => {
    const sent: Record<string, string>[] = [];
    peer((path, body) => {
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
    fireEvent.change(field, { target: { value: 'original draft' } });
    fireEvent.click(screen.getByRole('button', { name: /Send/ }));
    const retry = await screen.findByText('Retry original request');
    fireEvent.change(field, { target: { value: 'new draft' } });
    expect(screen.getByText('original draft')).toBeInTheDocument();
    fireEvent.click(retry);
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]).toEqual(sent[0]);
    expect(field).toHaveValue('new draft');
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
    fireEvent.change(field, { target: { value: 'first draft' } });
    fireEvent.click(screen.getByRole('button', { name: /Send/ }));
    await screen.findByText(/awaiting outcome/);
    fireEvent.change(field, { target: { value: 'revised draft' } });
    act(() => StubEventSource.instances.at(-1)?.emitError());
    refused = true;
    await connect();
    expect(await screen.findByText(/not accepted/)).toBeVisible();
    expect(field).toHaveValue('revised draft');
    expect(screen.getByText('first draft')).toBeInTheDocument();
  });

  it('shows the recovered task in the launch dialog after losing a create reply', async () => {
    let operation: string | undefined;
    peer((path, body) => {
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
    fireEvent.click(screen.getByLabelText('New chat'));
    await screen.findByRole('option', { name: 'Plan' });
    fireEvent.change(screen.getByLabelText('Orchestrator'), { target: { value: 'Plan' } });
    fireEvent.change(screen.getByLabelText('Workspace'), { target: { value: '/alias' } });
    fireEvent.click(screen.getByText('Review workspace'));
    fireEvent.click(await screen.findByText('Start chat'));
    const dialog = within(screen.getByRole('dialog'));
    fireEvent.click(await dialog.findByRole('link', { name: 'Open new chat' }));
    expect(await screen.findByLabelText('Instruction')).toBeVisible();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('recovers the start of a message split across durable pages before copying it', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          has_more: true,
          timeline: [activity(7, 'text', 'ter', true), activity(9, 'text', 's', true)],
        });
      if (path === 'tasks/orch-alpha?before=7')
        return Response.json({
          ...managed,
          timeline: [
            activity(2, 'input_sent', 'start', false, 1, 'instruction'),
            activity(4, 'turn_accepted', '', false, 1, 'instruction'),
            activity(5, 'text', 'let', true),
          ],
        });
    });
    browse('/tasks/orch-alpha');
    const reply = await screen.findByText('letters');
    expect(screen.getAllByText('start')).toHaveLength(1);
    fireEvent.click(
      await within(reply.closest('article') ?? reply).findByRole('button', {
        name: 'Copy message',
      }),
    );
    expect(writeText).toHaveBeenCalledWith('letters');
  });

  it('merges task SSE by attempt and item, replaces deltas, copies Markdown and resets a cursor gap', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    let reset = false;
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          cursor: reset ? 21 : 9,
          timeline: reset
            ? [activity(21, 'turn_finished', 'Recovered')]
            : [activity(6, 'text', 'earlier', false, 1), activity(9, 'text', 'par', true, 2)],
        });
    });
    browse('/tasks/orch-alpha');
    await screen.findByText('earlier');
    await connect();
    const stream = StubEventSource.instances.at(-1);
    expect(stream?.url).toBe('/api/v1/web/stream?task=orch-alpha&after_seq=9');
    const delta = activity(12, 'text', 'tial', true, 2);
    act(() => {
      stream?.emitEvent('task_activity', delta);
      stream?.emitEvent('task_activity', delta);
    });
    await waitFor(() => expect(screen.getByText('partial')).toBeVisible());
    expect(screen.getAllByText(/partial/i).length).toBeGreaterThan(1);
    const markdown = '**final**\n\n    indented';
    act(() =>
      stream?.emitEvent('task_activity', activity(14, 'turn_finished', markdown, false, 2)),
    );
    const final = await screen.findByText('final');
    expect(screen.queryByText('partial')).toBeNull();
    expect(screen.getByText('earlier')).toBeVisible();
    fireEvent.click(
      within(final.closest('article') ?? final).getByRole('button', { name: 'Copy message' }),
    );
    expect(writeText).toHaveBeenCalledWith(markdown);
    act(() => {
      reset = true;
      stream?.emitEvent('task_reset', {});
    });
    expect(await screen.findByText('Recovered')).toBeVisible();
    await waitFor(() => expect(StubEventSource.instances.at(-1)?.url).toContain('after_seq=21'));
  });
});
