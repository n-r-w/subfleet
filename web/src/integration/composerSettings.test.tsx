import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Controls } from '../api/types';
import composerStyles from '../components/composer/Composer.module.css';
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

// Start a visible idle interval on a controlled clock after the shell has mounted.
function startIdleClock() {
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
  fireEvent(document, new Event('visibilitychange'));
  vi.useFakeTimers();
  visibility.mockReturnValue('visible');
  fireEvent(document, new Event('visibilitychange'));
}

// Flush both the delay and React Query's asynchronous notifications.
async function advance(ms: number) {
  await act(() => vi.advanceTimersByTimeAsync(ms));
  await act(() => vi.advanceTimersByTimeAsync(10));
}

describe('Managed composer', () => {
  // A mounted editor behind the board must not spend a generation slot.
  it('pauses prompt demand while the board covers the chat', async () => {
    // Arrange
    const request = vi.fn();
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: { ...ready, attempt_id: 1, outcome: 'completed' },
        });
      if (path.endsWith('/prompt-suggestion')) {
        request();
        return Response.json({ pending: false });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    await screen.findByLabelText('Instruction');
    startIdleClock();
    // Act
    fireEvent.click(screen.getByRole('button', { name: 'Workspace board', pressed: false }));
    await advance(3200);
    expect(screen.getByRole('region', { name: 'Workspace board' })).toBeVisible();
    // Assert
    expect(request).not.toHaveBeenCalled();
    // Act: return to the same editor.
    fireEvent.click(screen.getByRole('button', { name: 'Close workspace board' }));
    await advance(3000);
    // Assert
    expect(request).toHaveBeenCalledOnce();
  });

  // Pending generation must not take ownership of an edited draft.
  it.each(['Tab', 'Escape'])('handles %s only on an empty suggested draft', async (key) => {
    // Arrange
    const suggestion = 'Check the logs';
    let polls = 0;
    const sent = vi.fn();
    peer((path, body, init) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: { ...ready, attempt_id: 1, outcome: 'completed' },
        });
      if (path.endsWith('/prompt-suggestion') && init?.method === 'POST' && !init.body) {
        const pending = key === 'Tab' && ++polls === 1;
        return Response.json({ pending, turnId: '1', suggestion: pending ? '' : suggestion });
      }
      if (body.operation_id) sent();
    });
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    const view = EditorView.findFromDOM(field);
    startIdleClock();
    await advance(3000);
    if (key === 'Tab') {
      // Act: start typing while waiting for the next poll.
      expect(polls).toBe(1);
      typeText(field, 'My draft');
      await advance(900);
      expect(polls).toBe(1);
      // Assert the draft survives until explicitly cleared.
      expect(field).not.toHaveTextContent(suggestion);
      expect(view?.state.doc.toString()).toBe('My draft');
      typeText(field, '');
      await advance(3000);
    }
    // Act: accept or dismiss the visible suggestion.
    expect(within(field).getByText(suggestion)).toBeVisible();
    expect(within(field).getByText('Tab')).toBeVisible();
    expect(view?.state.doc.length).toBe(0);
    fireEvent.keyDown(field, { key });
    // Assert
    expect(view?.state.doc.toString()).toBe(key === 'Tab' ? suggestion : '');
    if (key === 'Escape') expect(field).not.toHaveTextContent(suggestion);
    expect(within(field).queryByText('Tab')).toBeNull();
    expect(sent).not.toHaveBeenCalled();
  });

  // A new turn supersedes the pending suggestion before another settled result is shown.
  it('only offers the latest settled turn after work resumes', async () => {
    // Arrange
    let finish!: (response: Response) => void;
    const first = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    let chat = { ...ready, attempt_id: 10, outcome: 'completed' };
    let requests = 0;
    peer((path) => {
      if (path === 'tasks/orch-alpha') return Response.json({ ...managed, chat });
      if (path.endsWith('/prompt-suggestion')) {
        if (++requests === 1) return first;
        return Response.json({ pending: false, turnId: '11', suggestion: 'New prompt' });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();
    await screen.findByLabelText('Instruction');
    startIdleClock();
    await advance(3000);
    expect(requests).toBe(1);

    // Act
    chat = { ...working, revision: 2, outcome: '' };
    changed();
    await advance(100);
    expect(screen.getByRole('button', { name: 'Queue ↵' })).toBeVisible();
    finish(Response.json({ pending: false, turnId: '10', suggestion: 'Old prompt' }));
    chat = { ...ready, revision: 3, attempt_id: 11, outcome: 'stopped' };
    changed();

    // Assert
    const field = screen.getByLabelText('Instruction');
    await advance(100);
    await advance(3000);
    expect(within(field).getByText('New prompt')).toBeVisible();
    expect(requests).toBe(2);
  });

  // A chat can advance on the daemon before the local task snapshot refreshes.
  it('does not present a suggestion for an unseen turn', async () => {
    // Arrange
    const reply = vi.fn(() => Response.json({ pending: false, turnId: '4', suggestion: 'Unseen' }));
    peer((path) => {
      if (path === 'tasks/orch-alpha')
        return Response.json({
          ...managed,
          chat: { ...ready, attempt_id: 3, outcome: 'completed' },
        });
      if (path.endsWith('/prompt-suggestion')) return reply();
    });
    // Act
    browse('/tasks/orch-alpha');
    await connect();
    const field = await screen.findByLabelText('Instruction');
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    fireEvent(document, new Event('visibilitychange'));
    vi.useFakeTimers();
    try {
      // Act: hidden time does not contribute to the visible idle interval.
      await act(() => vi.advanceTimersByTimeAsync(3000));
      visibility.mockReturnValue('visible');
      fireEvent(document, new Event('visibilitychange'));
      await act(() => vi.advanceTimersByTimeAsync(2999));
      // Assert
      expect(reply).not.toHaveBeenCalled();
      await act(() => vi.advanceTimersByTimeAsync(1));
      await act(() => vi.advanceTimersByTimeAsync(10));
      expect(reply).toHaveBeenCalledOnce();
      expect(field).not.toHaveTextContent('Unseen');
    } finally {
      vi.useRealTimers();
    }
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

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
                {
                  model: 'gemini-helium',
                  thinking: ['low', 'medium', 'high'],
                  images: true,
                  model_only: true,
                },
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
              can_edit_settings: !busy,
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
                can_edit_settings: false,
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
    stubElementWidth(composerStyles.toolbar as string, 340, 34);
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
    expect(steerButton).toBeVisible();
    expect(steerButton).toHaveTextContent(/^$/);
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

  // Starting chats seeded from a cached catalog allow editing model and thinking immediately before live readiness.
  it('enables cached model and thinking editing during Starting and refreshes cold-start catalogs in place', async () => {
    // Arrange a cold-start Starting chat with no cached models that gains a catalog upon manual Refresh.
    let currentControls: Controls = {
      ...controls,
      can_queue: false,
      can_edit_settings: true,
      can_refresh_models: true,
      provisional: true,
      capability_revision: 0,
      settings_revision: 0,
      models: [],
      effective: undefined,
      desired: undefined,
      pending: false,
      commands: [],
    };
    const refreshes: string[] = [];
    const sent: Array<[string, Record<string, unknown>]> = [];
    peer((path, body) => {
      if (path === 'tasks/orch-alpha') {
        return Response.json({
          ...managed,
          chat: { ...ready, status: 'starting', can_send: true, controls: currentControls },
        });
      }
      if (path === 'tasks/orch-alpha/models/refresh') {
        refreshes.push(path);
        currentControls = {
          ...currentControls,
          models: [
            { model: 'gemini-4-neon', thinking: ['low', 'high'], images: true },
            { model: 'claude-opus-5-5', thinking: ['medium', 'high'], images: true },
          ],
          configured_selection: { model: 'claude-opus-5-5', thinking: 'medium' },
        };
        return Response.json({
          ...ready,
          status: 'starting',
          can_send: true,
          controls: currentControls,
        });
      }
      if (path === 'tasks/orch-alpha/settings' && body.operation_id) {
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

    // Assert cold-start Starting renders Default model alongside Refresh models without empty dropdowns.
    expect(await screen.findByText('Default model')).toBeVisible();
    expect(screen.queryByLabelText('Model')).toBeNull();
    const refreshBtn = screen.getByRole('button', { name: 'Refresh models' });
    expect(refreshBtn).toBeEnabled();

    // Act by clicking Refresh models, then switching model during Starting.
    fireEvent.click(refreshBtn);
    await waitFor(() => expect(refreshes).toEqual(['tasks/orch-alpha/models/refresh']));
    await waitFor(() => expect(screen.getByLabelText('Model')).toBeEnabled());
    expect(screen.getByText('claude-opus-5-5', { selector: '.ant-select-content' })).toBeVisible();
    await chooseOption('Model', 'gemini-4-neon');
    await chooseOption('Thinking', 'high');

    // Assert settings edit submits against the Starting provisional capability revision.
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toEqual([
      'tasks/orch-alpha/settings',
      expect.objectContaining({
        model: 'gemini-4-neon',
        thinking: 'high',
        capability_revision: 0,
      }),
    ]);
  });

  // Verifies Refresh button visibility and disabled state across Ready, Working, unsupported assistants, and refresh errors.
  it('gates Refresh models by capability and status, and shows non-blocking inline errors on refresh failure', async () => {
    // Arrange a Working chat with refresh support that transitions to Ready and fails a manual refresh.
    let status: 'working' | 'ready' = 'working';
    let canRefresh = true;
    peer((path) => {
      if (path === 'tasks/orch-alpha') {
        return Response.json({
          ...managed,
          chat: {
            ...(status === 'working' ? working : ready),
            status,
            controls: {
              ...controls,
              can_queue: status === 'working',
              can_edit_settings: true,
              can_refresh_models: canRefresh,
            },
          },
        });
      }
      if (path === 'tasks/orch-alpha/models/refresh') {
        return Response.json({ error: 'Provider auth failed' }, { status: 502 });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();

    // Assert Refresh models is disabled while Working.
    const refreshBtn = await screen.findByRole('button', { name: 'Refresh models' });
    expect(refreshBtn).toBeDisabled();

    // Act by settling to Ready and clicking Refresh models (which returns an error).
    status = 'ready';
    changed();
    await waitFor(() => expect(refreshBtn).toBeEnabled());
    fireEvent.click(refreshBtn);

    // Assert inline refresh error appears while known models and Send remain usable.
    expect(await screen.findByRole('alert')).toHaveTextContent('Provider auth failed');
    expect(screen.getByText('Vision', { selector: '.ant-select-content' })).toBeVisible();
    const field = screen.getByLabelText('Instruction');
    typeText(field, 'Still sendable');
    expect(screen.getByRole('button', { name: 'Send ↵' })).toBeEnabled();

    // Act by disabling refresh capability and assert the button is omitted cleanly.
    canRefresh = false;
    changed();
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'Refresh models' })).toBeNull(),
    );
  });

  // Verifies inline notices for fixed-model unavailability, removed effective models, and selection/image-limit queue holds.
  it('displays contextual inline alerts for fixed-model unavailability, removed effective model, and queue holds', async () => {
    // Arrange controllable controls state transitioning through each alert condition.
    let currentControls: Controls = {
      ...controls,
      provisional: false,
      capability_revision: 2,
      models: [],
      effective: { model: 'fixed-a', thinking: 'medium' },
      desired: { model: 'retired-b', thinking: 'high' },
      pending: true,
      paused: true,
      hold: {
        kind: 'selection',
        reason: 'retired-b is no longer supported by this session.',
        selection: { model: 'retired-b', thinking: 'high' },
        item_id: 5,
      },
    };
    peer((path) => {
      if (path === 'tasks/orch-alpha') {
        return Response.json({
          ...managed,
          chat: { ...ready, can_send: false, controls: currentControls },
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();

    // Assert fixed-model unavailable desired + selection hold renders a single clear alert above the toolbar with platform-neutral resume guidance.
    const alerts = await screen.findAllByRole('alert');
    expect(alerts).toHaveLength(1);
    expect(alerts[0]).toHaveTextContent(/retired-b.*unavailable/i);
    expect(alerts[0]).toHaveTextContent(/press ▶ to resume the queue/i);
    expect(alerts[0]).not.toHaveTextContent(/click Resume queue/i);
    const toolbar = document.querySelector(`.${composerStyles.toolbar}`) as HTMLElement;
    expect(toolbar.querySelector('.sf-settings-missing')).toBeNull();
    expect(alerts[0]?.closest(`.${composerStyles.settingsAlerts}`)).not.toBeNull();

    // Act by switching to a populated catalog where effective model disappeared and an image-limit hold is active.
    currentControls = {
      ...controls,
      provisional: false,
      capability_revision: 3,
      models: [{ model: 'gpt-5.4', thinking: ['high'], images: false }],
      effective: { model: 'old-vision', thinking: 'low' },
      desired: undefined,
      pending: false,
      paused: true,
      hold: {
        kind: 'image_limit',
        reason: 'Model does not accept image attachments.',
        item_id: 5,
      },
    };
    changed();

    // Assert both removed effective model notice and image_limit hold notice render outside the toolbar with platform-neutral copy.
    await waitFor(() => expect(screen.getByText(/old-vision.*no longer available/i)).toBeVisible());
    expect(screen.getByText(/Model does not accept image attachments\./)).toBeVisible();
    expect(screen.getByText(/press ▶ to resume the queue/i)).toBeVisible();
    expect(screen.queryByText(/click Resume queue/i)).toBeNull();
    expect(toolbar.querySelector('.sf-settings-missing')).toBeNull();
  });

  // Verifies composer selection validation rejects omitted thinking on non-model-only tiered models and unknown non-empty tiers on model-only models.
  it('flags omitted thinking on tiered models and unsupported tiers on model-only models as unavailable', async () => {
    // Arrange a chat whose pending desired selection omits thinking on a tiered non-model-only model.
    let currentControls: Controls = {
      ...controls,
      models: [
        { model: 'gpt-5.4', thinking: ['low', 'high'], images: true },
        { model: 'gemini-pro', thinking: ['low', 'high'], images: true, model_only: true },
      ],
      effective: { model: 'gpt-5.4', thinking: 'high' },
      desired: { model: 'gpt-5.4', thinking: '' },
      pending: true,
    };
    peer((path) => {
      if (path === 'tasks/orch-alpha') {
        return Response.json({
          ...managed,
          chat: { ...ready, can_send: false, controls: currentControls },
        });
      }
    });
    browse('/tasks/orch-alpha');
    await connect();

    // Assert omitted thinking on a non-model-only tiered model surfaces an unavailable alert.
    expect(await screen.findByRole('alert')).toHaveTextContent(/gpt-5\.4 is unavailable/i);

    // Act by switching to a model-only model with an unsupported non-empty tier while effective is a different model.
    currentControls = {
      ...currentControls,
      desired: { model: 'gemini-pro', thinking: 'xhigh' },
    };
    changed();

    // Assert model_only does not authorize a non-empty tier missing from the model's advertised thinking list.
    await waitFor(() =>
      expect(screen.getByRole('alert')).toHaveTextContent(/gemini-pro · xhigh is unavailable/i),
    );
  });
});
