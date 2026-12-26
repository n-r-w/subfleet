import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { expect, it } from 'vitest';
import { changed, chooseMode, controls, pasteScreenshot, working } from '../test/composer';
import { browse } from '../test/shell';
import { connect, managed, peer, ready, typeText } from '../test/workbench';

// A compaction-capable backend without any advertised slash commands.
const capable = { ...controls, compact: true, can_compact: true, queue: [], commands: [] };
// Record only mutation paths; task refreshes and receipt polls are reads.
const taskPath = 'tasks/orch-alpha';

// Lists the command on both chat states, independently of backend commands.
it.each(['idle', 'busy'])('offers and submits /compact while %s', async (state) => {
  // Arrange a capable chat and a peer that admits and then completes compaction.
  const mutations: string[] = [];
  const chat = state === 'busy' ? working : ready;
  const usage = { used_tokens: 164000, limit_tokens: 200000 };
  peer((path, body) => {
    if (path === taskPath)
      return Response.json({
        ...managed,
        chat: {
          ...chat,
          controls: { ...capable, can_queue: state === 'busy' },
          context_usage: usage,
        },
      });
    if (body.operation_id || path.startsWith('operations/')) {
      if (body.operation_id) mutations.push(path);
      return Response.json(
        {
          task_id: managed.task.id,
          disposition: body.operation_id ? 'admitted' : 'completed',
          operation_id: body.operation_id,
        },
        { status: body.operation_id ? 202 : 200 },
      );
    }
  });
  browse('/tasks/orch-alpha');
  await connect();
  const field = await screen.findByLabelText('Instruction');

  // Act: open Commands from the toolbar when idle, and type the trigger when busy.
  if (state === 'idle') {
    fireEvent.click(screen.getByRole('button', { name: 'Add' }));
    fireEvent.click(await screen.findByText('Commands'));
  } else {
    typeText(field, '/');
  }
  await screen.findByRole('option', { name: /\/compact/ });
  const meter = screen.getByRole('meter', { name: 'Context window' });

  // Act: publish a new usage reading without changing the command catalog.
  usage.used_tokens = 82000;
  changed();
  await waitFor(() => expect(meter).toHaveProperty('value', 41));
  // Assert that the refreshed usage does not dismiss the command menu.
  expect(screen.getByRole('option', { name: /\/compact/ })).toBeVisible();
  expect(screen.queryByText('Context window')).not.toBeInTheDocument();

  // Act: first Enter picks the option, second Enter submits without confirmation.
  fireEvent.keyDown(field, { key: 'Enter' });
  await waitFor(() => expect(field.textContent).toBe('/compact '));
  fireEvent.keyDown(field, { key: 'Enter' });
  // Assert the only mutation is compaction, and admission consumes the draft.
  await waitFor(() => expect(mutations).toEqual([`${taskPath}/compact`]));
  await waitFor(() => expect(field).not.toHaveTextContent(/\/compact/i));
  expect(screen.queryByText('Context window')).not.toBeInTheDocument();
  expect(screen.queryByText('Compact context?')).not.toBeInTheDocument();
});

// Non-capable chats omit the menu option and block reserved text of either spelling.
it('never sends reserved commands as ordinary prompts on an unsupported chat', async () => {
  // Arrange a backend with other commands but no compaction.
  const mutations: string[] = [];
  peer((path, body) => {
    if (path === taskPath) return Response.json({ ...managed, chat: { ...ready, controls } });
    if (body.operation_id) mutations.push(path);
  });
  browse('/tasks/orch-alpha');
  await connect();
  const field = await screen.findByLabelText('Instruction');

  // Act and assert: typing a slash exposes backend commands but not compact.
  typeText(field, '/');
  await screen.findByRole('option', { name: /\/explain/ });
  expect(screen.queryByRole('option', { name: /\/compact/ })).not.toBeInTheDocument();
  for (const text of [' /compact', '/COMPACT']) {
    typeText(field, text);
    expect(screen.getByText('This chat does not support context compaction.')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Compact ↵' })).toBeDisabled();
    fireEvent.keyDown(field, { key: 'Enter' });
    expect(mutations).toEqual([]);
  }
});

// Only arguments and images invalidate a bare token on a capable backend.
it.each([' /compact', '/COMPACT'])('accepts %s but rejects arguments and images', async (text) => {
  // Arrange a capable chat and record all outgoing mutations.
  const mutations: string[] = [];
  peer((path, body) => {
    if (path === taskPath)
      return Response.json({ ...managed, chat: { ...ready, controls: capable } });
    if (body.operation_id) {
      mutations.push(path);
      return Response.json({ task_id: managed.task.id, disposition: 'completed' });
    }
  });
  browse('/tasks/orch-alpha');
  await connect();
  const field = await screen.findByLabelText('Instruction');

  // Act and assert: arguments, then an attached image, prevent all submission routes.
  typeText(field, `${text} extra`);
  expect(screen.getByText('/compact does not take arguments.')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Compact ↵' })).toBeDisabled();
  fireEvent.keyDown(field, { key: 'Enter' });
  typeText(field, text);
  await pasteScreenshot(field);
  expect(screen.getByText('Remove images to compact context.')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Compact ↵' })).toBeDisabled();
  fireEvent.keyDown(field, { key: 'Enter' });
  expect(mutations).toEqual([]);

  // Act: submit the bare command after removing the image.
  fireEvent.click(screen.getByRole('button', { name: 'Remove image 1' }));
  fireEvent.click(screen.getByRole('button', { name: 'Compact ↵' }));
  // Assert compaction runs and consumes the submitted draft.
  await waitFor(() => expect(mutations).toEqual([`${taskPath}/compact`]));
  await waitFor(() => expect(field).not.toHaveTextContent(/\/compact/i));
});

// Admission frees the composer, and a later backend refusal appears via receipt polling.
it('queues during compaction after a failed reply and reports a polled refusal', async () => {
  // Arrange a chat with a prior recoverable failure and Steer selected.
  const prior = 'Previous reply diagnostic';
  const refusal = 'Already compacted';
  let compacting = false;
  let operation = '';
  let polled = false;
  const mutations: string[] = [];
  let settle = () => {};
  const settled = new Promise<void>((resolve) => {
    settle = resolve;
  });
  peer((path, body) => {
    if (path === taskPath)
      return Response.json({
        ...managed,
        chat: {
          ...ready,
          outcome: 'failed',
          delivery: 'acknowledged',
          error: prior,
          can_send: !compacting,
          controls: { ...capable, compacting, can_compact: !compacting, can_queue: compacting },
        },
      });
    if (path.startsWith('operations/')) {
      polled = true;
      expect(path).toBe(`operations/${operation}`);
      return settled.then(() =>
        Response.json({
          task_id: managed.task.id,
          operation_id: operation,
          disposition: 'failed',
          error: refusal,
        }),
      );
    }
    if (body.operation_id) {
      mutations.push(path);
      if (path.endsWith('/compact')) {
        operation = body.operation_id;
        compacting = true;
        return Response.json(
          { task_id: managed.task.id, operation_id: operation, disposition: 'admitted' },
          { status: 202 },
        );
      }
      return Response.json({ task_id: managed.task.id, disposition: 'completed' });
    }
  });
  browse('/tasks/orch-alpha');
  await connect();
  await chooseMode('Steer');
  const field = await screen.findByLabelText('Instruction');

  // Act: submit compaction and type a follow-up before the operation settles.
  typeText(field, '/compact');
  fireEvent.click(screen.getByRole('button', { name: 'Compact ↵' }));
  await screen.findByText('Compacting context…');
  typeText(field, 'Follow-up');
  // Assert the historical diagnostic remains, but the live chat offers Queue rather than Steer.
  expect(screen.getByText(prior)).toBeInTheDocument();
  expect(screen.queryByText(/Start a new chat to continue/)).not.toBeInTheDocument();
  const header = within(document.querySelector('.sf-task-head') as HTMLElement);
  expect(header.getByRole('img', { name: 'Chat: working' })).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Steer ↵' })).not.toBeInTheDocument();
  const queue = screen.getByRole('button', { name: 'Queue ↵' });
  expect(queue).toBeEnabled();
  fireEvent.click(queue);
  await waitFor(() => expect(mutations).toEqual([`${taskPath}/compact`, `${taskPath}/queue`]));

  // Act: fail compaction after the journal polls the admitted receipt.
  await waitFor(() => expect(polled).toBe(true), { timeout: 4000 });
  compacting = false;
  settle();
  // Assert the failure is actionable and retains the backend diagnostic.
  const diagnostic = await screen.findByText(refusal, { exact: true }, { timeout: 4000 });
  const failure = diagnostic.closest<HTMLElement>('[role="alert"]') as HTMLElement;
  expect(failure).toBeVisible();
  fireEvent.click(within(failure).getByText('Technical details'));
  expect(diagnostic).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
  expect(failure).not.toBeInTheDocument();
}, 10000);
