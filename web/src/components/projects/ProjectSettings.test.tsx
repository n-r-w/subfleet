import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import { createMemoryRouter, Outlet, RouterProvider } from 'react-router';
import { expect, it, vi } from 'vitest';
import type { WorktreeGitStatus } from '../../api/types';
import { DirtyGuardProvider } from '../../state/DirtyGuardContext';
import { NavigationHistoryProvider } from '../../state/NavigationHistoryContext';
import { NavigationRouter } from '../../test/NavigationRouter';
import { ProjectSettingsView as ProjectSettings } from '../../test/projectSettings';

// A same-project panel switch retains drafts; browser Back offers to save them.
it('saves project drafts on departure but not during panel navigation', async () => {
  // Arrange
  const client = new QueryClient();
  const fetch = vi
    .spyOn(globalThis, 'fetch')
    .mockImplementation(async () => Response.json({ key: 'p', name: 'Updated', group_ids: [] }));
  const router = createMemoryRouter(
    [
      {
        element: (
          <NavigationHistoryProvider storage={null} getBrowserBounds={() => ({})}>
            <DirtyGuardProvider>
              <Outlet />
            </DirtyGuardProvider>
          </NavigationHistoryProvider>
        ),
        children: [
          {
            path: '/projects/p',
            element: (
              <ProjectSettings
                project={{
                  key: 'p',
                  name: 'Project',
                  registered: true,
                  is_git: false,
                  memory_excluded: false,
                  path: '/folder',
                }}
                count={1}
                onSelectCheckout={vi.fn()}
              />
            ),
          },
          { path: '/other', element: <div>Destination</div> },
        ],
      },
    ],
    { initialEntries: ['/other', '/projects/p'] },
  );
  const view = render(
    <App>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </App>,
  );
  try {
    // Act
    fireEvent.change(await screen.findByLabelText('Project name'), {
      target: { value: 'Updated' },
    });
    await act(() => router.navigate('/projects/p?tab=general&panel=files', { replace: true }));
    expect(screen.queryByRole('dialog')).toBeNull();
    await act(() => router.navigate(-1));
    fireEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Save' }),
    );
    // Assert
    expect(await screen.findByText('Destination')).toBeVisible();
    expect(fetch).toHaveBeenCalledWith(
      expect.stringMatching(/general$/),
      expect.objectContaining({ method: 'PATCH' }),
    );
  } finally {
    view.unmount();
    fetch.mockRestore();
  }
});

/** A verified merged checkout reported by Git status. */
const clean: WorktreeGitStatus = {
  modified_count: 0,
  untracked_count: 0,
  dirty_submodules: false,
  ignored_present: true,
  unpushed_count: 0,
  detached_unreferenced_commits: false,
  locked: false,
  head_oid: 'abc',
  merged: true,
  can_delete_branch: true,
};

/** Request handlers keep status and count sampling independently observable. */
function mount(
  handler: (url: URL, init?: RequestInit) => Response | Promise<Response>,
  mainOid = 'def',
  isGit = true,
  options?: {
    onManageGroups?: () => void;

    projectDetail?: { explicit: boolean; group_ids: string[] };
    groupsCatalog?: {
      groups: Array<{ id: string; name: string; project_count: number; project_names?: string[] }>;
      ungrouped_count: number;
      total_project_count: number;
    };
  },
) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/git-refs'))
      return Response.json({
        local_branches: [{ ref: 'refs/heads/main', name: 'main', oid: mainOid, has_local: true }],
        remote_branches: [],
        default_ref: 'refs/heads/main',
        has_remote: false,
        occupancy: {},
      });
    if (url.pathname.endsWith('/project-groups') && (!init?.method || init.method === 'GET')) {
      return Response.json(
        options?.groupsCatalog ?? {
          groups: [
            { id: 'grp_infra', name: 'Infra', project_count: 1, project_names: ['My repo'] },
            { id: 'grp_work', name: 'Work', project_count: 2, project_names: ['My repo', 'web'] },
          ],
          ungrouped_count: 0,
          total_project_count: 2,
        },
      );
    }
    if (
      options?.projectDetail &&
      url.pathname.endsWith('/projects/p') &&
      (!init?.method || init.method === 'GET')
    ) {
      return Response.json({
        key: 'p',
        name: 'My repo',
        root_path: '/dev/demo',
        is_git: isGit,
        explicit: options.projectDetail.explicit,
        group_ids: options.projectDetail.group_ids,
      });
    }
    return handler(url, init);
  });
  const view = render(
    <QueryClientProvider client={client}>
      <ConfigProvider theme={{ token: { motion: false } }}>
        <NavigationRouter initialEntries={[isGit ? '/projects/p?tab=general' : '/projects/p']}>
          <ProjectSettings
            project={{
              key: 'p',
              name: 'My repo',
              path: '/dev/demo',
              is_git: isGit,
              registered: true,
              memory_excluded: false,
            }}
            count={1}
            onSelectCheckout={vi.fn()}
            onManageGroups={options?.onManageGroups}
            onWorkspaceChanged={() => {
              void client.invalidateQueries({ queryKey: ['worktrees'] });
              void client.invalidateQueries({ queryKey: ['worktreeCounts'] });
            }}
          />
        </NavigationRouter>
      </ConfigProvider>
    </QueryClientProvider>,
  );
  return {
    client,
    fetch,

    close: () => {
      view.unmount();
      fetch.mockRestore();
    },
  };
}

/** Open the worktree list for checkout-specific scenarios. */
function mountWorktrees(...args: Parameters<typeof mount>) {
  const view = mount(...args);
  fireEvent.click(screen.getByRole('tab', { name: 'Worktrees' }));
  return view;
}

it('saves dirty tabs together and keeps failed edits available for discard', async () => {
  // Arrange
  const view = mount((_url, init) =>
    init?.method === 'PUT'
      ? Response.json({ error: 'Script rejected' }, { status: 400 })
      : Response.json({
          key: 'p',
          name: 'My repo',
          group_ids: [],
          explicit: true,
          setup_script: 'original',
        }),
  );
  try {
    // Act
    fireEvent.change(screen.getByLabelText('Project name'), { target: { value: 'Rename' } });
    fireEvent.click(screen.getByRole('tab', { name: 'Setup script' }));
    const input = await screen.findByDisplayValue('original');
    fireEvent.change(input, { target: { value: 'pending' } });
    const saveButton = screen.getByRole('button', { name: 'Save' });
    expect(saveButton).toHaveClass('sf-stable-loading');
    fireEvent.click(saveButton);
    // Assert
    await screen.findByRole('alert');
    expect(input).toHaveValue('pending');
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(input).toHaveValue('original');
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  } finally {
    view.close();
  }
});

// General settings allow a label to be restored to the folder name via atomic PATCH /general.
it('clears the project display name without sending a path change', async () => {
  // Arrange a project with an override.
  const view = mount(() =>
    Response.json({
      key: 'p',
      name: 'demo',
      root_path: '/dev/demo',
      is_git: true,
      explicit: true,
      group_ids: [],
    }),
  );
  try {
    const field = screen.getByRole('textbox', { name: 'Project name' });
    expect(field).toHaveValue('My repo');
    const save = screen.getByRole('button', { name: 'Save' });
    expect(save).toBeDisabled();
    // Act by clearing the name and saving.
    fireEvent.change(field, { target: { value: '' } });
    expect(field).toHaveAttribute('placeholder', 'demo');
    fireEvent.click(save);
    // Assert a reset is sent atomically to /general with only the dirty display_name field.
    await waitFor(() =>
      expect(view.fetch).toHaveBeenCalledWith(
        expect.stringMatching(/projects\/p\/general$/),
        expect.objectContaining({ method: 'PATCH', body: JSON.stringify({ display_name: '' }) }),
      ),
    );
  } finally {
    view.close();
  }
});

// Explicit projects edit display name and groups together in one atomic PATCH /general request.
it('edits project groups atomically with display name and links to Settings > Project groups', async () => {
  // Arrange an explicit project initially assigned to Infra.
  const onManageGroups = vi.fn();
  const view = mount(
    () =>
      Response.json({
        key: 'p',
        name: 'Platform',
        root_path: '/dev/demo',
        is_git: true,
        explicit: true,
        group_ids: ['grp_infra', 'grp_work'],
      }),
    'def',
    true,
    {
      onManageGroups,
      projectDetail: { explicit: true, group_ids: ['grp_infra'] },
    },
  );
  try {
    // Assert group picker renders with Infra selected and Save stays disabled while clean.
    const panel = screen.getByRole('tabpanel');
    const picker = await within(panel).findByRole('button', { name: 'Project groups' });
    await waitFor(() =>
      expect(within(panel).getByRole('button', { name: 'Remove Infra' })).toBeVisible(),
    );
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();

    // Act by adding Work via the picker and renaming the project.
    fireEvent.click(picker);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Work' }));
    fireEvent.change(screen.getByRole('textbox', { name: 'Project name' }), {
      target: { value: 'Platform' },
    });

    // Assert Discard is available and Save submits both fields in one PATCH /general request.
    expect(screen.getByRole('button', { name: 'Discard' })).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(view.fetch).toHaveBeenCalledWith(
        expect.stringMatching(/projects\/p\/general$/),
        expect.objectContaining({
          method: 'PATCH',
          body: JSON.stringify({ display_name: 'Platform', group_ids: ['grp_infra', 'grp_work'] }),
        }),
      ),
    );
  } finally {
    view.close();
  }

  // Arrange a second view to verify delegation to global group management.

  const onManageGroups2 = vi.fn();
  const view2 = mount(() => Response.json({}), 'def', true, {
    onManageGroups: onManageGroups2,
    projectDetail: { explicit: true, group_ids: [] },
  });
  try {
    const picker2 = await screen.findByRole('button', { name: 'Project groups' });
    fireEvent.click(picker2);
    fireEvent.click(await screen.findByRole('button', { name: 'Manage groups in Settings…' }));

    expect(onManageGroups2).toHaveBeenCalledOnce();
  } finally {
    view2.close();
  }
});

// Registered plain directory projects expose General, Memory, and Chat titles without Git-only tabs.
it('opens General first and exposes Chat titles for a registered non-Git directory', async () => {
  // Arrange and act by opening settings for a registered non-Git directory.
  const view = mount(
    (url) =>
      url.pathname.endsWith('/chat-titles/status')
        ? Response.json({
            backends: [],
            prompt_template: {
              before_instructions: 'Before <project name>\n\n',
              after_instructions: '\n\n---\nAfter',
              empty_instructions_prompt: 'Before <project name>\n\nAfter',
              project_placeholder: '<project name>',
            },
          })
        : url.pathname.endsWith('/settings')
          ? Response.json({ namespaces: [] })
          : Response.json({ enabled: false }),
    'def',
    false,
  );
  try {
    // Assert Git-only tabs remain absent while Chat titles is available and opens its lazy tab.
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual([
      'General',
      'Memory',
      'Chat titles',
      'Prompt suggestions',
    ]);
    expect(screen.getByRole('tab', { selected: true })).toHaveTextContent('General');
    fireEvent.click(screen.getByRole('tab', { name: 'Chat titles' }));
    await waitFor(() =>
      expect(screen.getByRole('region', { name: 'Chat title preferences' })).toBeVisible(),
    );
  } finally {
    view.close();
  }
});

// Registered Git project navigation reaches Chat titles, Git writing, and Memory by keyboard.
it('moves among project settings tabs with the keyboard', async () => {
  // Arrange settings for a registered Git repository.
  const view = mount((url) =>
    url.pathname.includes('/memory/status')
      ? Response.json({ enabled: false })
      : url.pathname.endsWith('/chat-titles/status')
        ? Response.json({
            backends: [],
            prompt_template: {
              before_instructions: 'Before <project name>\n\n',
              after_instructions: '\n\n---\nAfter',
              empty_instructions_prompt: 'Before <project name>\n\nAfter',
              project_placeholder: '<project name>',
            },
          })
        : url.pathname.endsWith('/settings')
          ? Response.json({ namespaces: [] })
          : url.pathname.endsWith('/writing-backends')
            ? Response.json({ backends: [] })
            : Response.json(worktrees()),
  );
  try {
    const generalTab = screen.getByRole('tab', { name: 'General', selected: true });
    // Act by wrapping left to prompt suggestions.
    fireEvent.keyDown(generalTab, { key: 'End' });
    const suggestions = screen.getByRole('tab', { name: 'Prompt suggestions', selected: true });
    // Assert the project preferences mount before moving on to Chat titles.
    await waitFor(() =>
      expect(screen.getByRole('region', { name: 'Prompt suggestion preferences' })).toBeVisible(),
    );
    fireEvent.keyDown(suggestions, { key: 'ArrowLeft' });
    const chatTitles = screen.getByRole('tab', { name: 'Chat titles', selected: true });
    // Assert Chat titles is focused and mounts its deferred panel.
    expect(chatTitles).toHaveFocus();
    await waitFor(() =>
      expect(screen.getByRole('region', { name: 'Chat title preferences' })).toBeVisible(),
    );
    // Act by moving left to Git writing.
    fireEvent.keyDown(chatTitles, { key: 'ArrowLeft' });
    const gitWriting = screen.getByRole('tab', { name: 'Git writing', selected: true });
    // Assert Git writing is focused and mounts its deferred panel.
    expect(gitWriting).toHaveFocus();
    expect(await screen.findByRole('region', { name: 'Git writing preferences' })).toBeVisible();
    // Act by moving left again to Memory.
    fireEvent.keyDown(gitWriting, { key: 'ArrowLeft' });
    const memory = screen.getByRole('tab', { name: 'Memory', selected: true });
    // Assert the adjacent tab still mounts its panel.
    expect(memory).toHaveFocus();
    await waitFor(() => expect(screen.getByText('Disabled in config')).toBeVisible());
    // Act with Home and assert General is selected.
    fireEvent.keyDown(memory, { key: 'Home' });
    expect(screen.getByRole('tab', { name: 'Worktrees', selected: true })).toHaveFocus();
  } finally {
    view.close();
  }
});

// Switching away from Chat titles during an in-flight project save preserves the failed draft and reuses cached status.
it('preserves project Chat titles draft and error across tab switches without refetching global status', async () => {
  // Arrange a deferred project PATCH for chat.title and countable status fetches.
  let resolvePatch: ((response: Response) => void) | undefined;
  let statusFetches = 0;
  const projectNamespace = {
    namespace: 'chat.title',
    scope: 'project',
    project_key: 'p',
    fields: [
      {
        key: 'enabled',
        kind: 'bool',
        value: { kind: 'bool', bool_value: true },
        source: 'global',
        explicit: false,
        inherited_value: { kind: 'bool', bool_value: true },
        default_value: { kind: 'bool', bool_value: false },
        allow_project_override: false,
        allow_empty: false,
      },
      {
        key: 'instructions',
        kind: 'string',
        value: { kind: 'string', string_value: 'Default guidance' },
        source: 'default',
        explicit: false,
        inherited_value: { kind: 'string', string_value: 'Default guidance' },
        default_value: { kind: 'string', string_value: 'Default guidance' },
        allow_project_override: true,
        allow_empty: true,
      },
    ],
  };

  const view = mount(
    (url, init) => {
      if (url.pathname.endsWith('/chat-titles/status')) {
        statusFetches += 1;
        return Response.json({
          backends: [{ name: 'pi', available: true }],
          prompt_template: {
            before_instructions: 'Before <project name>\n\n',
            after_instructions: '\n\n---\nAfter',
            empty_instructions_prompt: 'Before <project name>\n\nAfter',
            project_placeholder: '<project name>',
          },
        });
      }
      if (url.pathname.endsWith('/settings/chat.title') && init?.method === 'PATCH') {
        return new Promise<Response>((resolve) => {
          resolvePatch = resolve;
        });
      }
      if (url.pathname.endsWith('/settings')) {
        return Response.json({ namespaces: [projectNamespace] });
      }
      return Response.json({ enabled: false });
    },
    'def',
    false,
  );

  try {
    // Act by opening Chat titles, typing a draft, starting Save, and switching to General while pending.
    fireEvent.click(screen.getByRole('tab', { name: 'Chat titles' }));
    const textarea = await screen.findByRole('textbox', { name: 'Instructions' });
    expect(statusFetches).toBe(1);
    fireEvent.change(textarea, { target: { value: 'Draft override kept on error' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(resolvePatch).toBeDefined());

    fireEvent.click(screen.getByRole('tab', { name: 'General' }));
    const resolve = resolvePatch;
    await act(async () => {
      resolve?.(
        Response.json(
          {
            error: 'Invalid settings',
            code: 'validation_failed',
            field_errors: [{ field: 'instructions', message: 'Instructions too long' }],
          },
          { status: 400 },
        ),
      );
    });

    expect(screen.getByRole('tab', { name: 'Chat titles', selected: true })).toBeVisible();

    // Assert the draft, validation alert, and retry button survived while reusing the initial status read.
    expect(await screen.findByRole('alert')).toHaveTextContent('Instructions too long');
    expect(screen.getByRole('textbox', { name: 'Instructions' })).toHaveValue(
      'Draft override kept on error',
    );
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled());
    expect(statusFetches).toBe(1);
  } finally {
    view.close();
  }
});

// Exclusion and re-inclusion change the index policy, never the saved chats.
it('confirms purge, restores the switch on cancel, and discloses providers before inclusion', async () => {
  // Arrange memory status and a project-scoped mutation with an observable queue receipt.
  let excluded = false;
  let queued = false;
  let model: string | undefined;
  let failStatus = false;
  const mutations: boolean[] = [];
  const view = mount(
    (url, init) => {
      if (init?.method === 'PUT') {
        excluded = JSON.parse(String(init.body)).excluded;
        queued = !excluded;
        mutations.push(excluded);
        return Response.json({ project_key: 'p', excluded, indexing_queued: queued });
      }
      expect(url.searchParams.get('project_key')).toBe('p');
      if (failStatus) return Response.json({ error: 'Status unavailable' }, { status: 503 });
      return Response.json({
        enabled: true,
        embeddings: model && { status: 'healthy', model },
        project: {
          excluded,
          indexing_queued: queued,
          chunks_count: excluded || queued ? 0 : 42,
          chats_count: 7,
          archived_chats_count: 2,
        },
      });
    },
    'def',
    false,
  );
  try {
    fireEvent.click(screen.getByRole('tab', { name: 'Memory' }));
    const control = await screen.findByRole('switch', {
      name: 'Include this project in session memory',
    });
    // Act by canceling one exclusion and then confirming a new one.
    fireEvent.click(control);
    await waitFor(() => expect(screen.getByText(/Saved chats remain intact/)).toBeVisible());
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    // Assert no mutation occurred and keyboard focus returned to the switch.
    await waitFor(() => expect(control).toHaveFocus());
    expect(mutations).toEqual([]);
    fireEvent.click(control);
    fireEvent.click(screen.getByRole('button', { name: 'Exclude & purge index' }));
    // Assert the committed receipt updates policy and count.
    await waitFor(() => expect(control).toHaveAttribute('aria-checked', 'false'));
    expect(screen.getByText('0 indexed chunks')).toBeVisible();
    // Act by attempting inclusion while the status read fails.
    failStatus = true;
    fireEvent.click(control);
    // Assert a failed read blocks inclusion.
    expect(await screen.findByText(/Status unavailable/)).toBeVisible();
    expect(mutations).toEqual([true]);
    // Act after an external reload has configured a provider absent from the cached status.
    failStatus = false;
    model = 'bge-model';
    fireEvent.click(control);
    // Assert disclosure precedes the write.
    expect(await screen.findByText(/external providers \(bge-model\)/)).toBeVisible();
    expect(mutations).toEqual([true]);
    fireEvent.click(screen.getByRole('button', { name: 'Include project' }));
    // Assert progress replaces the old indexed total.
    expect(await screen.findByText(/Indexing queued/)).toBeVisible();
    expect(mutations).toEqual([true, false]);
  } finally {
    view.close();
  }
});

// Project Memory renders a reserved loading placeholder instead of a blank panel while status loads.
it('shows a loading placeholder in Project Memory until diagnostics arrive', async () => {
  // Arrange a Memory status read held open until released by the test.
  const gate = responseGate();
  const view = mount(
    (url) =>
      url.pathname.includes('/memory/status') ? gate.promise : Response.json({ enabled: false }),
    'def',
    false,
  );
  try {
    // Act by opening the Memory tab while status is still pending.
    fireEvent.click(screen.getByRole('tab', { name: 'Memory' }));

    // Assert the panel renders a busy placeholder and withholds the switch until status resolves.
    const panel = screen.getByRole('tabpanel', { name: 'Memory' });
    expect(panel.querySelector('[aria-busy="true"]')).not.toBeNull();
    await waitFor(() =>
      expect(screen.getByText('Include this project in session memory')).toBeVisible(),
    );
    expect(
      screen.queryByRole('switch', { name: 'Include this project in session memory' }),
    ).toBeNull();

    // Act by resolving the pending status response.
    gate.resolve(
      Response.json({
        enabled: true,
        interactive_mode: 'full_text',
        index: { chunks_total: 12, embeddings_pending: 0, rebuilding: false },
        project: {
          excluded: false,
          indexing_queued: false,
          chunks_count: 12,
          chats_count: 2,
          archived_chats_count: 1,
        },
      }),
    );

    // Assert the interactive switch and counts replace the placeholder.
    expect(
      await screen.findByRole('switch', { name: 'Include this project in session memory' }),
    ).toBeVisible();
    expect(screen.getByText(/12 indexed chunks/)).toBeVisible();
    expect(panel.querySelector('[aria-busy="true"]')).toBeNull();
  } finally {
    view.close();
  }
});

/** Holds a single status response until the test releases it. */
function responseGate() {
  let resolve!: (response: Response) => void;
  const promise = new Promise<Response>((complete) => {
    resolve = complete;
  });
  return { promise, resolve };
}

/** Locates the confirmation by title; Ant Design's test environment reuses dialog title IDs. */
async function removalDialog(title = 'Remove worktree?') {
  const heading = await screen.findByText(title);
  const dialog = heading.closest<HTMLElement>('[role="dialog"]');
  if (!dialog) throw new Error('Expected a worktree confirmation dialog');
  return dialog;
}

/** The fixture covers enough checkouts to exercise use at real scale. */
function worktrees(status?: WorktreeGitStatus, running = 0) {
  return {
    main_checkout: {
      branch: 'main',
      path: '/repo',
      chat_count: 1,
      active_chat_count: 1,
      running_count: 0,
    },
    worktrees: Array.from({ length: 28 }, (_, i) => ({
      id: `w${i}`,
      branch: `feat/${i}`,
      path: `/trees/${i}`,
      ownership: i === 27 ? 'external' : 'managed',
      chat_count: i === 26 ? running + 2 : 0,
      active_chat_count: i === 26 ? running + 2 : 0,
      running_count: i === 26 ? running : 0,
      status: i === 26 ? status : undefined,
    })),
  };
}

// Both populated membership caches must be usable while post-import discovery is pending.
it.each([true, false])(
  'reconciles an inline import with registration cache present: %s',
  async (cached) => {
    // Arrange
    const created = {
      id: 'imported',
      project_key: 'p',
      path: '/tmp/live',
      branch: 'outside',
      ownership: 'external',
    };
    const gate = responseGate();
    let imported = false;
    const settings = mountWorktrees((url) => {
      if (url.pathname.endsWith('/import')) {
        imported = true;
        return Response.json(created);
      }
      if (imported) return gate.promise;
      return Response.json({
        ...worktrees(),
        unregistered_worktrees: [
          { path: created.path, branch: created.branch, importable: true, detached: false },
        ],
      });
    });
    const key = ['worktreeCounts', 'p', 'registered'];
    if (cached) settings.client.setQueryData(key, worktrees());
    try {
      // Act
      fireEvent.click(await screen.findByRole('button', { name: 'Import outside' }));
      // Assert
      expect(await screen.findByRole('button', { name: 'Forget outside' })).toBeVisible();
      expect(settings.client.getQueryData(['worktreeCounts', 'p', 'all'])).toMatchObject({
        unregistered_worktrees: [],
        worktrees: expect.arrayContaining([created]),
      });
      if (cached)
        expect(settings.client.getQueryData(key)).toMatchObject({
          worktrees: expect.arrayContaining([created]),
        });
      else expect(settings.client.getQueryData(key)).toBeUndefined();
    } finally {
      gate.resolve(Response.json(worktrees()));
      settings.close();
    }
  },
);

// A failed discovery is not evidence that a dirty linked checkout is clean or gone.
it('retains the last scanned path status during partial failure and clears on empty retry', async () => {
  // Arrange
  let phase = 'ready';
  const settings = mountWorktrees((url) => {
    const full = url.searchParams.get('include_status') === 'true';
    const tree = {
      project_key: 'p',
      path: '/tmp/live',
      branch: 'outside',
      active_chat_count: 0,
      running_count: 0,
      importable: true,
      detached: false,
      status: full ? { ...clean, modified_count: 4 } : undefined,
    };
    return Response.json({
      ...worktrees(),
      unregistered_worktrees: phase === 'ready' || (phase === 'partial' && !full) ? [tree] : [],
      unregistered_error:
        phase === 'failed' && !full
          ? 'Counts failed'
          : full && phase !== 'ready'
            ? 'Discovery failed'
            : undefined,
    });
  });
  try {
    await screen.findByText('4 modified');
    // Act
    phase = 'partial';
    fireEvent.click(screen.getByRole('button', { name: 'Refresh worktrees' }));
    // Assert the full scan alone can mark retained status stale.
    await screen.findByText(/Discovery failed/);
    expect(screen.getByText('4 modified')).toBeVisible();
    // Act and assert recovery without membership changes.
    phase = 'ready';
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(screen.queryByText(/Discovery failed/)).toBeNull());
    phase = 'failed';
    fireEvent.click(screen.getByRole('button', { name: 'Refresh worktrees' }));
    // Assert
    await screen.findByText(/Discovery failed/);
    expect(screen.getByText(/Counts failed/)).toBeVisible();
    expect(screen.getByText(/Out of date/)).toBeVisible();
    expect(screen.getByText('4 modified')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Copy path for main' })).toBeVisible();
    // Act
    phase = 'empty';
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    // Assert
    await waitFor(() => expect(screen.queryByText('outside')).toBeNull());
    expect(screen.queryByText(/Discovery failed/)).toBeNull();
  } finally {
    settings.close();
  }
});

// Identical commits are not evidence of a merge, and paths copy without abbreviation.
it('shows matching branch tips and copies full checkout paths', async () => {
  // Arrange a local main branch at the same commit as the linked checkout.
  const writeText = vi.fn().mockResolvedValue(undefined);
  const original = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
  const settings = mountWorktrees(() => Response.json(worktrees(clean)), 'abc');
  try {
    // Act: match the main checkout alone, then a linked branch.
    const search = await screen.findByRole('textbox', { name: 'Search worktrees' });
    fireEvent.change(search, { target: { value: '/repo' } });
    expect(screen.queryByText('No matching worktrees')).toBeNull();
    fireEvent.click(await screen.findByRole('button', { name: 'Copy path for main' }));
    fireEvent.change(await screen.findByRole('textbox', { name: 'Search worktrees' }), {
      target: { value: 'feat/26' },
    });
    // Assert the matching tip is identified by branch.
    await waitFor(() => expect(screen.getByText('Same as main')).toBeVisible());
    // Act: copy each path from its own row.
    fireEvent.click(screen.getByRole('button', { name: 'Copy path for feat/26' }));
    // Assert both operations use the absolute path.
    expect(writeText.mock.calls).toEqual([['/repo'], ['/trees/26']]);
  } finally {
    settings.close();
    if (original) Object.defineProperty(navigator, 'clipboard', original);
    else Reflect.deleteProperty(navigator, 'clipboard');
  }
});

// Status failure leaves live lightweight rows, import, and lifecycle actions usable.
it('keeps the lightweight list on status failure and retries without losing the filtered checkout', async () => {
  // Arrange a failing status probe and live counts for 28 registered checkouts.
  let fail = true;
  let running = 0;
  let statusReads = 0;
  const settings = mountWorktrees((url) => {
    if (url.searchParams.get('include_status') === 'true') {
      statusReads++;
      if (fail)
        return Response.json(
          { code: 'worktree_status_restricted', error: 'Status restricted by policy' },
          { status: 409 },
        );
      return Response.json(worktrees(clean));
    }
    return Response.json(worktrees(undefined, running));
  });
  try {
    // Assert the main checkout is first before filtering.
    const main = await screen.findByText('Main');
    expect(await screen.findByText('Git status unavailable')).toBeVisible();
    expect(screen.queryByText('Status restricted by policy')).toBeNull();
    expect(
      main.compareDocumentPosition(screen.getByText('feat/0')) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    fireEvent.change(screen.getByRole('textbox', { name: 'Search worktrees' }), {
      target: { value: '/trees/26' },
    });
    expect(screen.queryByText('Main')).toBeNull();
    expect(screen.queryByText('feat/25')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Remove feat/26' })).toBeVisible();

    // Act: update counts without running Git status, then retry the heavy preview manually.
    running = 2;
    await act(() => settings.client.invalidateQueries({ queryKey: ['worktreeCounts'] }));
    expect(await screen.findByText('2 running')).toBeVisible();
    expect(statusReads).toBe(1);
    fail = false;
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    // Assert the recovered status does not overwrite the live running count.
    expect(await screen.findByText('In base history')).toBeVisible();
    expect(screen.getByText('2 running')).toBeVisible();
  } finally {
    settings.close();
  }
});

// Disk confirmation waits for the current status read, but a failed preview has a retry.
it.each(['http error', 'missing per-row status'] as const)(
  'warns about unverified risks after %s and reviews a successful retry',
  async (failure) => {
    // Arrange lightweight registration data and an outstanding Git preview.
    const gate = responseGate();
    let reads = 0;
    let removals = 0;
    const settings = mountWorktrees((url, init) => {
      if (init?.method === 'DELETE') {
        removals++;
        return Response.json({ removed: true, affected_task_ids: [] });
      }
      if (url.searchParams.get('include_status') === 'true') {
        reads++;
        return reads === 1
          ? gate.promise
          : Response.json(
              worktrees({
                ...clean,
                detached_unreferenced_commits: true,
                unpushed_count: 1,
              }),
            );
      }
      return Response.json(worktrees());
    });
    try {
      // Act by opening confirmation before the status preview arrives.
      fireEvent.click(await screen.findByRole('button', { name: 'Remove feat/26' }));
      const dialog = within(await removalDialog());
      const remove = dialog.getByRole('button', { name: 'Remove worktree' });
      // Assert a click cannot bypass the pending status check.
      expect(remove).toBeDisabled();
      fireEvent.click(remove);
      expect(removals).toBe(0);

      // Act by returning a failed preview and retrying it inside confirmation.
      gate.resolve(
        failure === 'http error'
          ? Response.json({ error: 'Git unavailable' }, { status: 503 })
          : Response.json(worktrees()),
      );
      await dialog.findByText(/could not verify.*ignored files/i);
      expect(remove).toBeEnabled();
      fireEvent.click(dialog.getByRole('button', { name: 'Retry' }));

      // Assert warnings from the recovered preview and singular grammar.
      await dialog.findByText(/ignored files will also be removed/i);
      expect(dialog.getByText(/unreferenced commits/i)).toBeInTheDocument();
      expect(dialog.getByText(/1 unpushed commit\./)).toBeInTheDocument();
      expect(remove).toBeEnabled();
    } finally {
      settings.close();
    }
  },
);

// The lightweight view can reconcile a missing directory without waiting for Git.
it('allows removal of a checkout already missing from disk while Git status loads', async () => {
  // Arrange a pending status request and a registered checkout missing from disk.
  const gate = responseGate();
  const removed = vi.fn();
  const settings = mountWorktrees((url, init) => {
    if (init?.method === 'DELETE') {
      removed();
      return Response.json({ removed: true, affected_task_ids: [] });
    }
    if (url.searchParams.get('include_status') === 'true') return gate.promise;
    const data = worktrees();
    return Response.json({
      ...data,
      worktrees: data.worktrees.map((tree) =>
        tree.id === 'w26' ? { ...tree, missing_on_disk: true } : tree,
      ),
    });
  });
  try {
    // Act by confirming the missing checkout.
    fireEvent.click(await screen.findByRole('button', { name: 'Remove feat/26' }));
    fireEvent.click(within(await removalDialog()).getByRole('button', { name: 'Remove worktree' }));
    // Assert the reconciliation request reaches the daemon before status returns.
    await waitFor(() => expect(removed).toHaveBeenCalledOnce());
  } finally {
    settings.close();
    gate.resolve(Response.json(worktrees()));
  }
});

// Ending live work allows retrying against the daemon guard within the same confirmation.
it('retries removal after an active-work conflict without reopening the dialog', async () => {
  // Arrange a checkout with no visible running chats but an active delegated user.
  let running = 0;
  let attempts = 0;
  const settings = mountWorktrees((url, init) => {
    if (init?.method === 'DELETE') {
      attempts++;
      return Response.json(
        {
          error: 'Checkout in use',
          code: 'worktree_active_work',
          running_chats: 0,
          active_subagents: 1,
          external_active_sessions: 0,
        },
        { status: 409 },
      );
    }
    return Response.json(
      worktrees(url.searchParams.get('include_status') === 'true' ? clean : undefined, running),
    );
  });
  try {
    // Act by confirming once and applying live counts as work starts then stops.
    fireEvent.click(await screen.findByRole('button', { name: 'Remove feat/26' }));
    const dialog = within(await removalDialog());
    const remove = dialog.getByRole('button', { name: 'Remove worktree' });
    await waitFor(() => expect(remove).toBeEnabled());
    fireEvent.click(remove);
    await dialog.findByText('Checkout in use');
    running = 1;
    await act(() => settings.client.invalidateQueries({ queryKey: ['worktreeCounts'] }));
    expect(await dialog.findByText(/1 running chat/)).toBeVisible();
    expect(remove).toBeDisabled();

    // Act once the live count reaches zero: reset and confirm against the server again.
    running = 0;
    await act(() => settings.client.invalidateQueries({ queryKey: ['worktreeCounts'] }));
    fireEvent.click(await dialog.findByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(remove).toBeEnabled());
    fireEvent.click(remove);
    // Assert the guard still controls the result and leaves the original dialog open.
    await waitFor(() => expect(attempts).toBe(2));
    await dialog.findByText('Checkout in use');
    expect(remove).toBeDisabled();
  } finally {
    settings.close();
  }
});

// A deletion diagnostic does not determine whether the branch ref was deleted.
it.each([
  { deleted: false, diagnostic: 'Branch tip no longer matches', outcome: /branch was kept/i },
  { deleted: true, diagnostic: 'Could not clean tracking config', outcome: /branch was deleted/i },
])(
  'preserves discard consent and reports the branch outcome (deleted=$deleted)',
  async ({ deleted, diagnostic, outcome }) => {
    // Arrange a merged checkout with ignored files, then simulate dirt appearing before removal.
    let running = 1;
    const removals: URL[] = [];
    const settings = mountWorktrees((url, init) => {
      if (init?.method === 'DELETE') {
        removals.push(url);
        if (removals.length === 1)
          return Response.json(
            {
              code: 'worktree_dirty',
              error: 'Recently modified',
              modified_count: 1,
              untracked_count: 2,
              dirty_submodules: true,
            },
            { status: 409 },
          );
        return Response.json({
          removed: true,
          branch_deleted: deleted,
          branch_delete_error: diagnostic,
          affected_task_ids: [],
        });
      }
      return Response.json(
        worktrees(url.searchParams.get('include_status') === 'true' ? clean : undefined, running),
      );
    });
    try {
      // Act on an active checkout and verify stop-first guidance.
      fireEvent.click(await screen.findByRole('button', { name: 'Remove feat/26' }));
      let dialog = await removalDialog();
      expect(within(dialog).getByRole('button', { name: 'Remove worktree' })).toBeDisabled();
      await waitFor(() => expect(within(dialog).getByText(/\b1 running chat\b/)).toBeVisible());
      fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
      // Act after activity ends, and confirm ignored files don't demand discard consent.
      running = 0;
      await act(() => settings.client.invalidateQueries({ queryKey: ['worktreeCounts'] }));
      fireEvent.click(screen.getByRole('button', { name: 'Remove feat/26' }));
      dialog = await removalDialog();
      await waitFor(() => expect(within(dialog).getByText(/ignored files/i)).toBeVisible());
      expect(
        within(dialog).queryByRole('checkbox', { name: 'Discard uncommitted files' }),
      ).toBeNull();
      expect(
        within(dialog).getByRole('checkbox', { name: 'Delete local branch feat/26' }),
      ).not.toBeChecked();
      fireEvent.click(within(dialog).getByRole('button', { name: 'Remove worktree' }));
      // Assert the new dirty preview requires consent, then choose optional branch deletion.
      expect(await within(dialog).findByText('Recently modified')).toBeVisible();
      expect(within(dialog).getByRole('button', { name: 'Remove worktree' })).toBeDisabled();
      fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Discard uncommitted files' }));
      fireEvent.click(
        within(dialog).getByRole('checkbox', { name: 'Delete local branch feat/26' }),
      );
      fireEvent.click(within(dialog).getByRole('button', { name: 'Remove worktree' }));
      // Assert consent reaches the server and partial success preserves the disk outcome.
      expect(await within(dialog).findByText(diagnostic)).toBeVisible();
      expect(within(dialog).getByText(outcome)).toBeVisible();
      expect(removals[0]?.searchParams.has('delete_branch_name')).toBe(false);
      expect(Object.fromEntries(removals[1]?.searchParams ?? [])).toEqual({
        force_discard_uncommitted: 'true',
        delete_branch_name: 'feat/26',
        expected_branch_oid: 'abc',
      });
    } finally {
      settings.close();
    }
  },
);

// Forget remains available during a Git status failure.
it('forgets an external worktree while Git status is unavailable', async () => {
  // Arrange a registered external checkout.
  const calls: string[] = [];
  let imported = true;
  const candidate = {
    id: 'outside',
    path: '/external/feature',
    branch: 'external-feature',
    ownership: 'external',
    chat_count: 0,
    active_chat_count: 0,
    running_count: 0,
  };
  const settings = mountWorktrees((url, init) => {
    calls.push(`${init?.method ?? 'GET'} ${url.pathname}`);
    if (url.pathname.endsWith('/forget')) {
      imported = false;
      return Response.json({ worktree_id: candidate.id, forgotten: true });
    }
    if (url.searchParams.get('include_status') === 'true')
      return Response.json(
        { error: 'Status unavailable', code: 'worktree_status_restricted' },
        { status: 409 },
      );
    const data = worktrees();
    return Response.json({
      ...data,
      worktrees: imported ? [...data.worktrees, candidate] : data.worktrees,
    });
  });
  try {
    // Act on the imported worktree and confirm the registry-only operation.
    fireEvent.click(await screen.findByRole('button', { name: 'Forget external-feature' }));
    const dialog = await removalDialog('Forget worktree?');
    expect(within(dialog).getByText(/files and Git branch stay on disk/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole('button', { name: 'Forget worktree' }));

    // Assert the worktree vanishes from the registry but no disk removal request was sent.
    await waitFor(() =>
      expect(
        screen.queryByRole('button', { name: 'Forget external-feature' }),
      ).not.toBeInTheDocument(),
    );
    expect(calls).toContain('POST /api/v1/web/projects/p/worktrees/outside/forget');
    expect(calls.some((call) => call.startsWith('DELETE'))).toBe(false);
  } finally {
    settings.close();
  }
});

// Setup edits are based on the saved version at the start of editing, not background responses.
it('preserves unsaved setup text after a project refresh and saves explicitly', async () => {
  // Arrange a project whose setup script can change externally.
  let script = 'echo original';
  const settings = mountWorktrees((url, init) => {
    if (init?.method === 'PUT') script = JSON.parse(String(init.body)).setup_script;
    if (url.pathname.endsWith('/p') || init?.method === 'PUT')
      return Response.json({ key: 'p', name: 'Repo', setup_script: script });
    return Response.json(worktrees());
  });
  try {
    // Act by editing and refreshing the project query with a remote change.
    fireEvent.click(screen.getByRole('tab', { name: 'Setup script' }));
    const field = await screen.findByRole('textbox', { name: 'Default setup script' });
    await waitFor(() => expect(field).toHaveValue('echo original'));
    fireEvent.change(field, { target: { value: 'echo local\necho draft' } });
    script = 'echo remote';
    await act(() => settings.client.invalidateQueries({ queryKey: ['project', 'p'] }));
    // Assert the draft and explanation stay visible.
    expect(field).toHaveValue('echo local\necho draft');
    await waitFor(() => expect(screen.getByText(/saved script changed/i)).toBeVisible());
    // Act and assert: explicit save persists the draft, clearing the dirty state.
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled());
    expect(script).toBe('echo local\necho draft');
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  } finally {
    settings.close();
  }
});
