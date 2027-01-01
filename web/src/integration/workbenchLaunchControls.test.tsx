import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { LaunchOptions, Project } from '../api/types';
import { emptyProjectPage } from '../test/fixtures';
import { browse, StubEventSource, task } from '../test/shell';
import { chooseOption, connect, peer } from '../test/workbench';

/** Plain folder project used to isolate orchestrator launch controls from Git ref fixtures. */
const plainProject: Project = {
  key: 'plain',
  name: 'Plain folder',
  root_path: '/plain',
  is_git: false,
  explicit: true,
  has_setup_script: false,
  memory_excluded: false,
  ready_worktrees_count: 0,
  active_chats_count: 0,
  archived_chats_count: 0,
};

/** Opens New chat for the plain project and returns its modal scope. */
async function openNewChat() {
  browse();
  await connect();
  fireEvent.click(await screen.findByRole('button', { name: `New chat in ${plainProject.name}` }));
  return within(await screen.findByRole('dialog'));
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('New chat launch controls and workflow descriptions', () => {
  // Verifies cached catalog pre-selection, orchestrator switching, thinking-free hiding, incompatible thinking prompt, and explicit launch payload.
  it('pre-selects cached defaults, switches orchestrators, prompts on incompatible thinking, and submits explicit model/thinking', async () => {
    // Arrange codex and antigravity orchestrators with cached catalogs and distinct thinking tiers.
    const submitted: Record<string, unknown>[] = [];
    const launchCatalog: LaunchOptions = {
      revision: 'rev-1',
      configurations: ['codex', 'antigravity'],
      directories: ['/plain'],
      workflows: ['coding', 'git-merge'],
      workflow_options: [
        { id: 'coding', description: 'Implement assigned software changes' },
        { id: 'git-merge', description: 'Merge branches and resolve conflicts' },
      ],
      orchestrators: [
        {
          name: 'codex',
          models: [
            { model: 'gpt-5.4', thinking: ['low', 'medium', 'high', 'xhigh'], images: true },
            { model: 'gpt-5.4-mini', thinking: ['low', 'medium', 'high'], images: true },
            { model: 'gpt-deep', thinking: ['max'], images: false },
          ],
          default_selection: { model: 'gpt-5.4', thinking: 'high' },
          can_refresh_models: true,
        },
        {
          name: 'antigravity',
          models: [
            { model: 'claude-opus-5-5', thinking: ['medium', 'high'], images: true },
            { model: 'gemini-pro-orchestrator', thinking: [], images: true },
          ],
          default_selection: { model: 'claude-opus-5-5', thinking: 'high' },
          can_refresh_models: true,
        },
      ],
    };
    peer((path, body) => {
      if (path === 'projects') return Response.json([plainProject]);
      if (path.startsWith('tasks?')) return Response.json(emptyProjectPage(plainProject));
      if (path === 'launch-options') return Response.json(launchCatalog);
      if (path === 'workspace-resolution')
        return Response.json({ ...body, physical_cwd: body.cwd });
      if (path === 'tasks') {
        submitted.push(body);
        return Response.json(
          {
            operation_id: body.operation_id,
            task_id: task.id,
            disposition: 'admitted',
            kind: 'create',
          },
          { status: 202 },
        );
      }
    });

    // Act by opening New chat and verifying codex pre-selection.
    const dialog = await openNewChat();
    await waitFor(() =>
      expect(dialog.getByText('gpt-5.4', { selector: '.ant-select-content' })).toBeInTheDocument(),
    );
    expect(dialog.getByText('high', { selector: '.ant-select-content' })).toBeInTheDocument();

    // Act by switching to antigravity and selecting a thinking-free model.
    fireEvent.click(dialog.getByRole('button', { name: 'antigravity' }));
    expect(
      dialog.getByText('claude-opus-5-5', { selector: '.ant-select-content' }),
    ).toBeInTheDocument();
    await chooseOption('Model', 'gemini-pro-orchestrator');
    expect(dialog.queryByRole('combobox', { name: 'Thinking' })).toBeNull();

    // Act by switching back to codex and picking a model whose thinking tier does not match current.
    fireEvent.click(dialog.getByRole('button', { name: 'codex' }));
    await chooseOption('Model', 'gpt-deep');

    // Assert Start chat is disabled and the routine thinking guidance uses calm hint styling rather than error alert styling.
    expect(dialog.getByText('Choose thinking')).toBeInTheDocument();
    const hint = dialog.getByRole('status');
    expect(hint).toHaveClass('sf-launch-model-hint');
    expect(hint).not.toHaveClass('sf-launch-model-alert');
    expect(dialog.queryByRole('alert')).toBeNull();
    expect(dialog.getByRole('button', { name: 'Start chat' })).toBeDisabled();

    // Act by choosing gpt-5.4-mini / medium and starting the chat.
    await chooseOption('Model', 'gpt-5.4-mini');
    await chooseOption('Thinking', 'medium');
    const start = dialog.getByRole('button', { name: 'Start chat' });
    expect(start).toBeEnabled();
    fireEvent.click(start);

    // Assert explicit model and thinking override are submitted in the creation body.
    await waitFor(() => expect(submitted).toHaveLength(1));
    expect(submitted[0]).toMatchObject({
      configuration: 'codex',
      model: 'gpt-5.4-mini',
      thinking: 'medium',
    });
  });

  // Verifies cold-start static bar + manual Refresh, omitted model bar for non-refreshable cold orchestrators, and omitted model/thinking on cold-start launch.
  it('renders cold-start static default with Refresh, omits model bar when unsupported, and omits model on cold-start submit', async () => {
    // Arrange pi (cold start with static default + refresh) and generic (cold start, no default, no refresh).
    const submitted: Record<string, unknown>[] = [];
    const refreshed: Record<string, unknown>[] = [];
    const launchCatalog: LaunchOptions = {
      revision: 'rev-cold',
      configurations: ['pi', 'generic'],
      directories: ['/plain'],
      workflows: [],
      orchestrators: [
        {
          name: 'pi',
          models: [],
          configured_selection: { model: 'anthropic/claude-sonnet-4', thinking: 'medium' },
          can_refresh_models: true,
        },
        {
          name: 'generic',
          models: [],
          can_refresh_models: false,
        },
      ],
    };
    peer((path, body) => {
      if (path === 'projects') return Response.json([plainProject]);
      if (path.startsWith('tasks?')) return Response.json(emptyProjectPage(plainProject));
      if (path === 'launch-options') return Response.json(launchCatalog);
      if (path === 'workspace-resolution')
        return Response.json({ ...body, physical_cwd: body.cwd });
      if (path === 'orchestrators/pi/models/refresh') {
        refreshed.push(body);
        return Response.json({
          name: 'pi',
          models: [
            {
              model: 'anthropic/claude-sonnet-4',
              thinking: ['low', 'medium', 'high'],
              images: true,
            },
          ],
          configured_selection: { model: 'anthropic/claude-sonnet-4', thinking: 'medium' },
          can_refresh_models: true,
        });
      }
      if (path === 'tasks') {
        submitted.push(body);
        return Response.json(
          {
            operation_id: body.operation_id,
            task_id: task.id,
            disposition: 'admitted',
            kind: 'create',
          },
          { status: 202 },
        );
      }
    });

    // Act by opening New chat on pi.
    const dialog = await openNewChat();

    // Assert cold-start pi shows static default and Refresh models without empty dropdowns.
    expect(await dialog.findByText('anthropic/claude-sonnet-4 · medium')).toBeInTheDocument();
    expect(dialog.queryByRole('combobox', { name: 'Model' })).toBeNull();
    expect(dialog.getByRole('button', { name: 'Refresh models' })).toBeEnabled();

    // Act by switching to generic (no catalog, no default, no refresh) and launching without catalog.
    fireEvent.click(dialog.getByRole('button', { name: 'generic' }));
    expect(dialog.queryByText('Default model')).toBeNull();
    expect(dialog.queryByRole('button', { name: 'Refresh models' })).toBeNull();
    expect(dialog.queryByRole('combobox', { name: 'Model' })).toBeNull();

    // Act by switching back to pi, refreshing models in place, then verifying populated selectors.
    fireEvent.click(dialog.getByRole('button', { name: 'pi' }));
    fireEvent.click(dialog.getByRole('button', { name: 'Refresh models' }));
    await waitFor(() => expect(refreshed).toEqual([{ revision: 'rev-cold' }]));
    expect(
      await dialog.findByText('anthropic/claude-sonnet-4', { selector: '.ant-select-content' }),
    ).toBeInTheDocument();

    // Act by switching back to cold generic and clicking Start chat.
    fireEvent.click(dialog.getByRole('button', { name: 'generic' }));
    fireEvent.click(dialog.getByRole('button', { name: 'Start chat' }));

    // Assert cold-start launch omits model and thinking completely.
    await waitFor(() => expect(submitted).toHaveLength(1));
    expect(submitted[0]).toMatchObject({ configuration: 'generic' });
    expect(submitted[0]).not.toHaveProperty('model');
    expect(submitted[0]).not.toHaveProperty('thinking');
  });

  // Verifies the open dialog snapshot stays frozen across background workspace_changed invalidations and updates only on reopen.
  it('freezes the per-open launch snapshot across background query invalidations until reopened', async () => {
    // Arrange a launch-options endpoint whose response gains a new model after the initial read.
    let reads = 0;
    peer((path) => {
      if (path === 'projects') return Response.json([plainProject]);
      if (path.startsWith('tasks?')) return Response.json(emptyProjectPage(plainProject));
      if (path === 'launch-options') {
        reads++;
        return Response.json({
          revision: `rev-${reads}`,
          configurations: ['antigravity'],
          directories: ['/plain'],
          workflows: [],
          orchestrators: [
            {
              name: 'antigravity',
              models:
                reads === 1
                  ? [{ model: 'gemini-4-neon', thinking: ['high'], images: true }]
                  : [
                      { model: 'gemini-4-neon', thinking: ['high'], images: true },
                      { model: 'gemini-4-carbon', thinking: ['high'], images: true },
                    ],
              default_selection: { model: 'gemini-4-neon', thinking: 'high' },
              can_refresh_models: true,
            },
          ],
        });
      }
    });

    // Act by opening New chat and emitting workspace_changed while open.
    const dialog = await openNewChat();
    await waitFor(() =>
      expect(
        dialog.getByText('gemini-4-neon', { selector: '.ant-select-content' }),
      ).toBeInTheDocument(),
    );
    act(() => StubEventSource.instances.at(-1)?.emitEvent('workspace_changed', { rev: 2 }));
    await waitFor(() => expect(reads).toBeGreaterThanOrEqual(2));

    // Assert the open model dropdown still shows only the initial frozen snapshot.
    fireEvent.mouseDown(dialog.getByRole('combobox', { name: 'Model' }));
    expect(await screen.findByRole('option', { name: 'gemini-4-neon' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'gemini-4-carbon' })).toBeNull();

    // Act by closing and reopening New chat.
    fireEvent.click(dialog.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    fireEvent.click(screen.getByRole('button', { name: `New chat in ${plainProject.name}` }));
    const reopened = within(await screen.findByRole('dialog'));
    await waitFor(() =>
      expect(
        reopened.getByText('gemini-4-neon', { selector: '.ant-select-content' }),
      ).toBeInTheDocument(),
    );
    fireEvent.mouseDown(reopened.getByRole('combobox', { name: 'Model' }));

    // Assert the reopened dialog reflects the newly cached model.
    expect(await screen.findByRole('option', { name: 'gemini-4-carbon' })).toBeInTheDocument();
  });

  // Verifies manual Refresh errors keep Start chat usable and removed models surface an inline warning and clear/fall back safely.
  it('handles manual Refresh errors and removed models without blocking Start chat', async () => {
    // Arrange a cached codex orchestrator where the first Refresh fails and the second removes the selected model.
    let refreshCalls = 0;
    peer((path) => {
      if (path === 'projects') return Response.json([plainProject]);
      if (path.startsWith('tasks?')) return Response.json(emptyProjectPage(plainProject));
      if (path === 'launch-options')
        return Response.json({
          revision: 'rev-1',
          configurations: ['codex'],
          directories: ['/plain'],
          workflows: [],
          orchestrators: [
            {
              name: 'codex',
              models: [
                { model: 'gpt-5.4', thinking: ['high'], images: true },
                { model: 'gpt-5.5', thinking: ['medium'], images: true },
              ],
              default_selection: { model: 'gpt-5.4', thinking: 'high' },
              can_refresh_models: true,
            },
          ],
        });
      if (path === 'orchestrators/codex/models/refresh') {
        refreshCalls++;
        if (refreshCalls === 1) {
          return Response.json({ error: 'CLI unreachable' }, { status: 502 });
        }
        return Response.json({
          name: 'codex',
          models: [{ model: 'gpt-5.5', thinking: ['medium'], images: true }],
          default_selection: { model: 'gpt-5.5', thinking: 'medium' },
          can_refresh_models: true,
        });
      }
    });

    // Act by triggering a failing Refresh.
    const dialog = await openNewChat();
    await waitFor(() =>
      expect(dialog.getByText('gpt-5.4', { selector: '.ant-select-content' })).toBeInTheDocument(),
    );
    fireEvent.click(dialog.getByRole('button', { name: 'Refresh models' }));

    // Assert inline error appears with alert styling while known selection and Start chat remain usable.
    const refreshAlert = await dialog.findByRole('alert');
    expect(refreshAlert).toHaveTextContent('CLI unreachable');
    expect(refreshAlert).toHaveClass('sf-launch-model-alert');
    expect(dialog.getByText('gpt-5.4', { selector: '.ant-select-content' })).toBeInTheDocument();
    expect(dialog.getByRole('button', { name: 'Start chat' })).toBeEnabled();

    // Act by refreshing again when gpt-5.4 has been removed from the catalog.
    fireEvent.click(dialog.getByRole('button', { name: 'Refresh models' }));

    // Assert an inline warning notes gpt-5.4 is unavailable and the picker falls back to gpt-5.5.
    await waitFor(() =>
      expect(dialog.getByText('gpt-5.5', { selector: '.ant-select-content' })).toBeInTheDocument(),
    );
    expect(dialog.getByRole('alert')).toHaveTextContent(/gpt-5\.4.*unavailable/i);
  });

  // Verifies the footer Workflow picker searches by both workflow ID and description and renders two-column rows.
  it('filters footer workflow options by description and submits the chosen workflow', async () => {
    // Arrange workflow options with distinct descriptions.
    const submitted: Record<string, unknown>[] = [];
    peer((path, body) => {
      if (path === 'projects') return Response.json([plainProject]);
      if (path.startsWith('tasks?')) return Response.json(emptyProjectPage(plainProject));
      if (path === 'launch-options')
        return Response.json({
          revision: 'rev-wf',
          configurations: ['codex'],
          directories: ['/plain'],
          workflows: ['coding', 'git-merge'],
          workflow_options: [
            { id: 'coding', description: 'Implement assigned software changes' },
            { id: 'git-merge', description: 'Resolve branch merges and conflicts' },
          ],
          orchestrators: [{ name: 'codex', models: [], can_refresh_models: false }],
        });
      if (path === 'workspace-resolution')
        return Response.json({ ...body, physical_cwd: body.cwd });
      if (path === 'tasks') {
        submitted.push(body);
        return Response.json(
          {
            operation_id: body.operation_id,
            task_id: task.id,
            disposition: 'admitted',
            kind: 'create',
          },
          { status: 202 },
        );
      }
    });

    // Act by opening the footer Workflow SearchSelect and filtering by description text.
    const dialog = await openNewChat();
    const wfCombo = await dialog.findByRole('combobox', { name: 'Workflow' });
    // Let the modal take initial focus before the portaled search takes it outside the dialog.
    await waitFor(() =>
      expect(screen.getByRole('dialog').contains(document.activeElement)).toBe(true),
    );
    fireEvent.mouseDown(wfCombo);
    const search = await screen.findByLabelText('Filter workflows');
    fireEvent.change(search, { target: { value: 'branch merges' } });

    // Assert only the matching two-column row with description tooltip remains and submits cleanly.
    const option = screen.getByRole('option', {
      name: /git-merge.*Resolve branch merges and conflicts/,
    });
    expect(within(option).getByTitle('Resolve branch merges and conflicts')).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: /coding/ })).toBeNull();
    fireEvent.click(option);
    fireEvent.click(dialog.getByRole('button', { name: 'Start chat' }));

    await waitFor(() => expect(submitted).toHaveLength(1));
    expect(submitted[0]).toMatchObject({ workflow: 'git-merge' });
  });

  // Verifies an untouched partial static model preset stays implicit on launch while an explicit tier edit submits both fields.
  it('keeps an untouched partial static preset implicit on launch and sends explicit fields once edited', async () => {
    // Arrange a tiered non-model-only orchestrator whose static configuration names only a model without a thinking tier.
    const submitted: Record<string, unknown>[] = [];
    const launchCatalog: LaunchOptions = {
      revision: 'rev-partial',
      configurations: ['codex'],
      directories: ['/plain'],
      workflows: [],
      orchestrators: [
        {
          name: 'codex',
          models: [{ model: 'gpt-5.4', thinking: ['low', 'high'], images: true }],
          default_selection: { model: 'gpt-5.4', thinking: '' },
          configured_selection: { model: 'gpt-5.4', thinking: '' },
          can_refresh_models: true,
        },
      ],
    };
    peer((path, body) => {
      if (path === 'projects') return Response.json([plainProject]);
      if (path.startsWith('tasks?')) return Response.json(emptyProjectPage(plainProject));
      if (path === 'launch-options') return Response.json(launchCatalog);
      if (path === 'workspace-resolution')
        return Response.json({ ...body, physical_cwd: body.cwd });
      if (path === 'tasks') {
        submitted.push(body);
        return Response.json(
          {
            operation_id: body.operation_id,
            task_id: task.id,
            disposition: 'admitted',
            kind: 'create',
          },
          { status: 202 },
        );
      }
    });

    // Act by opening New chat and starting without changing model or thinking.
    const dialog = await openNewChat();
    await waitFor(() =>
      expect(dialog.getByText('gpt-5.4', { selector: '.ant-select-content' })).toBeInTheDocument(),
    );
    expect(dialog.getByRole('button', { name: 'Start chat' })).toBeEnabled();
    expect(dialog.queryByRole('alert')).toBeNull();
    fireEvent.click(dialog.getByRole('button', { name: 'Start chat' }));

    // Assert untouched partial static launch omits model and thinking so static config applies natively.
    await waitFor(() => expect(submitted).toHaveLength(1));
    expect(submitted[0]).toMatchObject({ configuration: 'codex' });
    expect(submitted[0]).not.toHaveProperty('model');
    expect(submitted[0]).not.toHaveProperty('thinking');

    // Wait for the accepted arrival before opening a second launch.
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    // Act by reopening New chat, explicitly choosing a thinking tier, and starting again.
    fireEvent.click(
      await screen.findByRole('button', { name: `New chat in ${plainProject.name}` }),
    );
    const reopened = within(await screen.findByRole('dialog'));
    await waitFor(() =>
      expect(
        reopened.getByText('gpt-5.4', { selector: '.ant-select-content' }),
      ).toBeInTheDocument(),
    );
    await chooseOption('Thinking', 'high');
    fireEvent.click(reopened.getByRole('button', { name: 'Start chat' }));

    // Assert the explicit tier pick submits both model and thinking.
    await waitFor(() => expect(submitted).toHaveLength(2));
    expect(submitted[1]).toMatchObject({
      configuration: 'codex',
      model: 'gpt-5.4',
      thinking: 'high',
    });
  });

  // Verifies an intervening model and thinking edit made while Refresh is in flight survives reconciliation when supported.
  it('preserves a newer model and thinking choice made while manual Refresh is in flight', async () => {
    // Arrange a delayed Refresh endpoint that returns a catalog containing both the original and newly chosen models.
    const submitted: Record<string, unknown>[] = [];
    let resolveRefresh!: (response: Response) => void;
    const refreshResponse = new Promise<Response>((resolve) => {
      resolveRefresh = resolve;
    });
    peer((path, body) => {
      if (path === 'projects') return Response.json([plainProject]);
      if (path.startsWith('tasks?')) return Response.json(emptyProjectPage(plainProject));
      if (path === 'launch-options')
        return Response.json({
          revision: 'rev-race',
          configurations: ['codex'],
          directories: ['/plain'],
          workflows: [],
          orchestrators: [
            {
              name: 'codex',
              models: [
                { model: 'gpt-a', thinking: ['low', 'high'], images: true },
                { model: 'gpt-b', thinking: ['low', 'high'], images: true },
              ],
              default_selection: { model: 'gpt-a', thinking: 'low' },
              can_refresh_models: true,
            },
          ],
        });
      if (path === 'orchestrators/codex/models/refresh') return refreshResponse;
      if (path === 'workspace-resolution')
        return Response.json({ ...body, physical_cwd: body.cwd });
      if (path === 'tasks') {
        submitted.push(body);
        return Response.json(
          {
            operation_id: body.operation_id,
            task_id: task.id,
            disposition: 'admitted',
            kind: 'create',
          },
          { status: 202 },
        );
      }
    });

    // Act by clicking Refresh, editing to gpt-b / high before Refresh finishes, then resolving Refresh.
    const dialog = await openNewChat();
    await waitFor(() =>
      expect(dialog.getByText('gpt-a', { selector: '.ant-select-content' })).toBeInTheDocument(),
    );
    fireEvent.click(dialog.getByRole('button', { name: 'Refresh models' }));
    await chooseOption('Model', 'gpt-b');
    await chooseOption('Thinking', 'high');
    resolveRefresh(
      Response.json({
        name: 'codex',
        models: [
          { model: 'gpt-a', thinking: ['low', 'high'], images: true },
          { model: 'gpt-b', thinking: ['low', 'high'], images: true },
          { model: 'gpt-c', thinking: ['medium'], images: true },
        ],
        default_selection: { model: 'gpt-a', thinking: 'low' },
        can_refresh_models: true,
      }),
    );

    // Assert Refresh settles without reverting gpt-b / high, and Start chat submits gpt-b / high.
    await waitFor(() =>
      expect(dialog.getByRole('button', { name: 'Refresh models' })).toBeEnabled(),
    );
    expect(dialog.getByText('gpt-b', { selector: '.ant-select-content' })).toBeInTheDocument();
    expect(dialog.getByText('high', { selector: '.ant-select-content' })).toBeInTheDocument();
    fireEvent.click(dialog.getByRole('button', { name: 'Start chat' }));
    await waitFor(() => expect(submitted).toHaveLength(1));
    expect(submitted[0]).toMatchObject({
      configuration: 'codex',
      model: 'gpt-b',
      thinking: 'high',
    });
  });

  // Verifies Refresh blocks launch on removed static presets, clears removed tiers on model-only entries, and unblocks tierless models.
  it('blocks removed static models, clears removed tiers on model-only models, and unblocks when all tiers disappear', async () => {
    // Arrange three orchestrators covering removed static model, removed tier on model_only, and tier removal while choosing.
    const submitted: Record<string, unknown>[] = [];
    peer((path, body) => {
      if (path === 'projects') return Response.json([plainProject]);
      if (path.startsWith('tasks?')) return Response.json(emptyProjectPage(plainProject));
      if (path === 'launch-options')
        return Response.json({
          revision: 'rev-rem',
          configurations: ['codex', 'antigravity', 'pi'],
          directories: ['/plain'],
          workflows: [],
          orchestrators: [
            {
              name: 'codex',
              models: [],
              configured_selection: { model: 'retired-model', thinking: 'high' },
              default_selection: { model: 'retired-model', thinking: 'high' },
              can_refresh_models: true,
            },
            {
              name: 'antigravity',
              models: [
                { model: 'gemini-pro', thinking: ['low', 'high'], images: true, model_only: true },
              ],
              default_selection: { model: 'gemini-pro', thinking: 'high' },
              can_refresh_models: true,
            },
            {
              name: 'pi',
              models: [
                { model: 'claude-a', thinking: ['medium'], images: true },
                { model: 'claude-b', thinking: ['max'], images: true },
              ],
              default_selection: { model: 'claude-a', thinking: 'medium' },
              can_refresh_models: true,
            },
          ],
        });
      if (path === 'orchestrators/codex/models/refresh') {
        return Response.json({
          name: 'codex',
          models: [{ model: 'gpt-5.5', thinking: ['medium'], images: true }],
          configured_selection: { model: 'retired-model', thinking: 'high' },
          default_selection: { model: 'retired-model', thinking: 'high' },
          can_refresh_models: true,
        });
      }
      if (path === 'orchestrators/antigravity/models/refresh') {
        return Response.json({
          name: 'antigravity',
          models: [{ model: 'gemini-pro', thinking: ['low'], images: true, model_only: true }],
          default_selection: { model: 'gemini-pro', thinking: 'high' },
          can_refresh_models: true,
        });
      }
      if (path === 'orchestrators/pi/models/refresh') {
        return Response.json({
          name: 'pi',
          models: [
            { model: 'claude-a', thinking: ['medium'], images: true },
            { model: 'claude-b', thinking: [], images: true },
          ],
          default_selection: { model: 'claude-a', thinking: 'medium' },
          can_refresh_models: true,
        });
      }
      if (path === 'workspace-resolution')
        return Response.json({ ...body, physical_cwd: body.cwd });
      if (path === 'tasks') {
        submitted.push(body);
        return Response.json(
          {
            operation_id: body.operation_id,
            task_id: task.id,
            disposition: 'admitted',
            kind: 'create',
          },
          { status: 202 },
        );
      }
    });

    // Act 1: refresh cold codex where static configured model disappeared.
    const dialog = await openNewChat();
    expect(await dialog.findByText('retired-model · high')).toBeInTheDocument();
    fireEvent.click(dialog.getByRole('button', { name: 'Refresh models' }));

    // Assert Start chat is blocked with an alert naming retired-model until a valid model is chosen.
    expect(await dialog.findByRole('alert')).toHaveTextContent(/retired-model.*unavailable/i);
    expect(dialog.getByRole('button', { name: 'Start chat' })).toBeDisabled();
    await chooseOption('Model', 'gpt-5.5');
    await chooseOption('Thinking', 'medium');
    expect(dialog.getByRole('button', { name: 'Start chat' })).toBeEnabled();

    // Act 2: switch to antigravity (model_only: true) and refresh after tier high is removed.
    fireEvent.click(dialog.getByRole('button', { name: 'antigravity' }));
    expect(dialog.getByText('gemini-pro', { selector: '.ant-select-content' })).toBeInTheDocument();
    fireEvent.click(dialog.getByRole('button', { name: 'Refresh models' }));

    // Assert removed tier high is cleared and prompts Choose thinking even though model_only is true.
    expect(await dialog.findByRole('alert')).toHaveTextContent(/gemini-pro · high.*unavailable/i);
    expect(dialog.getByRole('button', { name: 'Start chat' })).toBeDisabled();
    expect(dialog.getByText('Choose thinking')).toBeInTheDocument();

    // Act 3: switch to pi, pick claude-b (entering choosing state), then refresh after claude-b loses all tiers.
    fireEvent.click(dialog.getByRole('button', { name: 'pi' }));
    await chooseOption('Model', 'claude-b');
    expect(dialog.getByRole('button', { name: 'Start chat' })).toBeDisabled();
    fireEvent.click(dialog.getByRole('button', { name: 'Refresh models' }));

    // Assert choosing clears, Start chat becomes enabled, and submitting sends tierless claude-b.
    await waitFor(() => expect(dialog.getByRole('button', { name: 'Start chat' })).toBeEnabled());
    expect(dialog.queryByRole('combobox', { name: 'Thinking' })).toBeNull();
    fireEvent.click(dialog.getByRole('button', { name: 'Start chat' }));
    await waitFor(() => expect(submitted).toHaveLength(1));
    expect(submitted[0]).toMatchObject({ configuration: 'pi', model: 'claude-b' });
    expect(submitted[0]).not.toHaveProperty('thinking');
  });

  // Verifies switching away from an in-flight orchestrator Refresh and back resets Refresh to enabled and ignores the aborted result.
  it('re-enables manual Refresh immediately after switching orchestrators A to B and back to A', async () => {
    // Arrange orchestrators A and B where A's first Refresh stays pending until aborted and its second resolves cleanly.
    let refreshCalls = 0;
    let firstAborted = false;
    let resolveFirst!: (response: Response) => void;
    peer((path, _body, init) => {
      if (path === 'projects') return Response.json([plainProject]);
      if (path.startsWith('tasks?')) return Response.json(emptyProjectPage(plainProject));
      if (path === 'launch-options')
        return Response.json({
          revision: 'rev-switch',
          configurations: ['orch-a', 'orch-b'],
          directories: ['/plain'],
          workflows: [],
          orchestrators: [
            {
              name: 'orch-a',
              models: [{ model: 'a-old', thinking: ['high'], images: true }],
              default_selection: { model: 'a-old', thinking: 'high' },
              can_refresh_models: true,
            },
            {
              name: 'orch-b',
              models: [{ model: 'b-one', thinking: ['low'], images: true }],
              default_selection: { model: 'b-one', thinking: 'low' },
              can_refresh_models: true,
            },
          ],
        });
      if (path === 'orchestrators/orch-a/models/refresh') {
        refreshCalls++;
        if (refreshCalls === 1) {
          init?.signal?.addEventListener('abort', () => {
            firstAborted = true;
          });
          return new Promise<Response>((resolve) => {
            resolveFirst = resolve;
          });
        }
        return Response.json({
          name: 'orch-a',
          models: [{ model: 'a-fresh', thinking: ['high'], images: true }],
          default_selection: { model: 'a-fresh', thinking: 'high' },
          can_refresh_models: true,
        });
      }
    });

    // Act by starting Refresh on orch-a, switching to orch-b, then switching back to orch-a.
    const dialog = await openNewChat();
    await waitFor(() =>
      expect(dialog.getByText('a-old', { selector: '.ant-select-content' })).toBeInTheDocument(),
    );
    fireEvent.click(dialog.getByRole('button', { name: 'Refresh models' }));
    expect(dialog.getByRole('button', { name: 'Refresh models' })).toBeDisabled();
    fireEvent.click(dialog.getByRole('button', { name: 'orch-b' }));
    expect(firstAborted).toBe(true);
    fireEvent.click(dialog.getByRole('button', { name: 'orch-a' }));

    // Assert Refresh is immediately interactive on returning to orch-a and ignores the aborted first response.
    const refreshBtn = dialog.getByRole('button', { name: 'Refresh models' });
    expect(refreshBtn).toBeEnabled();
    resolveFirst(
      Response.json({
        name: 'orch-a',
        models: [{ model: 'a-stale', thinking: ['high'], images: true }],
        default_selection: { model: 'a-stale', thinking: 'high' },
        can_refresh_models: true,
      }),
    );
    fireEvent.click(refreshBtn);
    await waitFor(() =>
      expect(dialog.getByText('a-fresh', { selector: '.ant-select-content' })).toBeInTheDocument(),
    );
  });
});
