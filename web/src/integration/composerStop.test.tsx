import { EditorView } from '@codemirror/view';
import { fireEvent, screen, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { changed, controls, pasteScreenshot, starting, working } from '../test/composer';
import { browse, task } from '../test/shell';
import { connect, managed, peer, typeText } from '../test/workbench';

describe('Managed composer', () => {
  // Stop addresses reserved work, not an empty launch.
  it('exposes Stop once a starting Send reserves an attempt', async () => {
    // Arrange a Starting task with a deliberately delayed first instruction.
    let attempt = 0;
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: { ...starting, attempt_id: attempt, delivery: attempt ? 'preparing' : undefined },
        });
      if (path.endsWith('/stop-scope'))
        return Response.json({
          available: true,
          descendants: 0,
          scope_token: `attempt-${attempt}`,
          name: 'Chat',
          stopping: false,
          operations: [],
        });
    });
    browse('/tasks/orch-alpha');
    await connect();
    await screen.findByLabelText('Instruction');
    // Assert a Starting launch without input has no visible Stop.
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull();
    // Act once the first instruction has been reserved.
    attempt = 1;
    changed();
    // Assert the reserved input can be stopped during preparation.
    await waitFor(() => expect(screen.getByRole('button', { name: 'Stop' })).toBeEnabled());
  });

  // Verifies a held Stop gesture cannot retarget a successor attempt.
  it('never retargets a held Stop to a successor', async () => {
    // Arrange a leaf whose first attempt will be replaced during the gesture.
    let token = 'first';
    let successorObserved = false;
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
      if (path === 'operations/previous') {
        successorObserved = true;
        return Response.json({
          task_id: task.id,
          disposition: 'completed',
          members: [{ id: task.id, name: 'Previous attempt', disposition: 'stopped' }],
        });
      }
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

    // Act: finish the gesture once the successor preview triggers its receipt request.
    fireEvent.pointerDown(button());
    token = 'successor';
    changed();
    await waitFor(() => expect(successorObserved).toBe(true));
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
    await pasteScreenshot(field);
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
});
