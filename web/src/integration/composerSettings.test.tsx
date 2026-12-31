import { EditorView } from '@codemirror/view';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { Controls } from '../api/types';
import { changed, chooseMode, controls, pasteScreenshot, working } from '../test/composer';
import { stubElementWidth } from '../test/layout';
import { browse, task } from '../test/shell';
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
    await pasteScreenshot(field);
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

  // Narrow composer bars compact the primary submit button to an icon-only control to protect Model and Thinking space.
  it('compacts the primary submit button to an icon-only control below 420px while preserving submit actions', async () => {
    // Arrange a narrow 340px composer toolbar on a working steerable chat.
    stubElementWidth('sf-toolbar', 340, 34);
    const sent: [string, Record<string, unknown>][] = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: {
            ...working,
            attempt_id: 'att-1',
            controls: { ...controls, can_queue: true, steer: true, can_steer: true },
          },
        });
      if (body.operation_id) {
        sent.push([path, body]);
        return Response.json({
          task_id: task.id,
          disposition: 'accepted',
          operation_id: body.operation_id,
        });
      }
    });
    localStorage.setItem('subfleet:sending', 'steer');
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');

    // Assert the submit button renders as an icon-only compact control with accessible Steer label.
    const steerButton = screen.getByRole('button', { name: 'Steer' });
    expect(steerButton).toHaveClass('sf-submit-compact');
    expect(steerButton).toHaveTextContent('');
    expect(screen.getByLabelText('Model')).toBeVisible();
    expect(screen.getByLabelText('Thinking')).toBeVisible();

    // Act by entering a correction and activating the compact icon button.
    typeText(field, 'Focus on bottom bar');
    await waitFor(() => expect(steerButton).toBeEnabled());
    fireEvent.click(steerButton);

    // Assert the steer request submits cleanly from the compact icon control.
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]?.[0]).toBe('tasks/orch-alpha/messages');
    expect(sent[0]?.[1]).toMatchObject({ text: 'Focus on bottom bar', steer_attempt: 'att-1' });
  });
});
