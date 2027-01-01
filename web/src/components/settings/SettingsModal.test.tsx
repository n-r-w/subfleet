import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App as AntApp, ConfigProvider } from 'antd';
import { createMemoryRouter, Outlet, RouterProvider } from 'react-router';
import { afterEach, expect, it, vi } from 'vitest';
import type { SettingsSchemas } from '../../api/settings';
import { DirtyGuardProvider, useDirtyGuard } from '../../state/DirtyGuardContext';
import { NavigationHistoryProvider } from '../../state/NavigationHistoryContext';
import { NavigationRouter } from '../../test/NavigationRouter';
import { globalPreferences } from '../../test/projectSettings';
import type { SettingsTab } from './SettingsModal';

afterEach(() => vi.unstubAllGlobals());

/** Builds a string setting value payload. */
const stringVal = (string_value: string) => ({ kind: 'string' as const, string_value });
/** Builds a boolean setting value payload. */
const boolVal = (bool_value: boolean) => ({ kind: 'bool' as const, bool_value });

/** Builds a resolved setting field fixture for global settings tests. */
function makeField(
  key: string,
  value: SettingsSchemas['WebSettingValue'],
): SettingsSchemas['WebResolvedSettingField'] {
  return {
    key,
    kind: value.kind,
    value,
    source: 'default',
    explicit: false,
    inherited_value: value,
    default_value: value,
    allow_project_override: true,
    allow_empty: true,
  };
}

/** Builds a full global settings payload covering Git writing, Chat titles, and Prompt suggestions. */
function makeNamespaces(): SettingsSchemas['WebResolvedSettingsNamespace'][] {
  return [
    {
      namespace: 'git.commit',
      scope: 'global',
      fields: [
        makeField('backend', stringVal('')),
        makeField('model', stringVal('')),
        makeField('thinking', stringVal('')),
        makeField('instructions', stringVal('')),
      ],
    },
    {
      namespace: 'git.review',
      scope: 'global',
      fields: [
        makeField('backend', stringVal('')),
        makeField('model', stringVal('')),
        makeField('thinking', stringVal('')),
        makeField('instructions', stringVal('')),
      ],
    },
    {
      namespace: 'chat.title',
      scope: 'global',
      fields: [
        makeField('enabled', boolVal(false)),
        makeField('backend', stringVal('')),
        makeField('model', stringVal('')),
        makeField('thinking', stringVal('')),
        makeField('instructions', stringVal('')),
      ],
    },
    {
      namespace: 'chat.suggestion',
      scope: 'global',
      fields: [
        makeField('enabled', boolVal(false)),
        makeField('backend', stringVal('')),
        makeField('model', stringVal('')),
        makeField('thinking', stringVal('')),
        makeField('interval_seconds', stringVal('10')),
        makeField('prompt', stringVal('Default prompt')),
      ],
    },
  ];
}

/** Applies explicit value updates from a settings patch onto an in-memory namespace fixture. */
function applyPatch(
  namespace: SettingsSchemas['WebResolvedSettingsNamespace'],
  body: SettingsSchemas['WebSettingsPatchRequest'],
): SettingsSchemas['WebResolvedSettingsNamespace'] {
  const values = body.values ?? {};
  return {
    ...namespace,
    fields: namespace.fields.map((field) => {
      const next = values[field.key];
      return next ? { ...field, explicit: true, source: 'global', value: next } : field;
    }),
  };
}

/** Stubs global settings reads and stateful PATCH writes with optional per-test overrides. */
function stubSettingsFetch(options?: {
  /** Custom handler for PATCH requests; returns a Response or falls back to stateful in-memory update. */
  onPatch?: (
    url: string,
    body: SettingsSchemas['WebSettingsPatchRequest'],
    applyDefault: () => SettingsSchemas['WebResolvedSettingsNamespace'],
  ) => Response | Promise<Response> | undefined;
  /** Optional handler for non-PATCH endpoints such as project-group mutations. */
  onRequest?: (url: string, init?: RequestInit) => Response | Promise<Response> | undefined;
}) {
  let namespaces = makeNamespaces();
  const patches: Array<{ url: string; body: SettingsSchemas['WebSettingsPatchRequest'] }> = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input, init) => {
      const url = String(input);
      if (init?.method === 'PATCH') {
        const body = JSON.parse(String(init.body)) as SettingsSchemas['WebSettingsPatchRequest'];
        patches.push({ url, body });
        const applyDefault = () => {
          const nsName = url.split('/').pop();
          const current = namespaces.find((item) => item.namespace === nsName);
          if (!current) throw new Error(`Unknown settings namespace: ${nsName}`);
          const updated = applyPatch(current, body);
          namespaces = namespaces.map((item) => (item.namespace === nsName ? updated : item));
          return updated;
        };
        const custom = await options?.onPatch?.(url, body, applyDefault);
        return custom ?? Response.json(applyDefault());
      }
      const custom = await options?.onRequest?.(url, init);
      if (custom) return custom;
      if (url.endsWith('/writing-backends') || url.endsWith('/chat-titles/status')) {
        return Response.json({ backends: [] });
      }
      if (url.endsWith('/memory/status')) return Response.json({ enabled: false });
      return Response.json({ namespaces });
    }),
  );
  return { patches };
}

/** Renders SettingsModal via the shared globalPreferences host inside a fresh QueryClientProvider. */
function renderSettings(initialTab: SettingsTab = 'general', onClose = vi.fn()) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return {
    onClose,
    ...render(
      <QueryClientProvider client={client}>
        {globalPreferences(initialTab, onClose)}
      </QueryClientProvider>,
    ),
  };
}

/** Returns the open Unsaved changes confirmation dialog, or null when closed. */
function queryGuardDialog(): HTMLElement | null {
  return (
    screen
      .queryByRole('button', { name: 'Keep editing' })
      ?.closest<HTMLElement>('[role="dialog"]') ?? null
  );
}

/** Waits for the nested Unsaved changes confirmation dialog to open and returns its dialog element. */
async function findGuardDialog(): Promise<HTMLElement> {
  const button = await screen.findByRole('button', { name: 'Keep editing' });
  return button.closest('[role="dialog"]') as HTMLElement;
}

/** Exposes DirtyGuardContext.confirmNavigation as a button for route-guard tests. */
function RouteTrigger({
  onProceed,
  onCancel,
}: {
  /** Invoked if navigation proceeds. */ onProceed: () => void;
  /** Invoked if navigation is canceled. */ onCancel: () => void;
}) {
  const { confirmNavigation } = useDirtyGuard();
  return (
    <button type="button" onClick={() => confirmNavigation(onProceed, onCancel, true)}>
      Leave route
    </button>
  );
}

// Instant tabs explain immediate persistence, read-only Memory omits that copy, and clean form tabs show a neutral Save button.
it('renders unified footer states cleanly across instant, read-only, and form tabs', async () => {
  // Arrange
  stubSettingsFetch();

  // Act
  renderSettings('general');

  // Assert General shows instant-apply guidance and no Save/Discard buttons.
  await waitFor(() => expect(screen.getByText('Changes apply immediately')).toBeVisible());
  const footer = document.querySelector('.sf-settings-footer') as HTMLElement;
  expect(within(footer).getByRole('button', { name: 'Close' })).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Discard' })).toBeNull();

  // Act by switching to read-only Memory & Search.
  fireEvent.click(screen.getByRole('tab', { name: 'Memory & Search' }));
  await screen.findByRole('heading', { name: 'Memory & Search' });

  // Assert read-only status tab omits both instant-apply copy and Save.
  expect(screen.queryByText('Changes apply immediately')).toBeNull();
  expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();

  // Act by switching to a clean form tab.
  fireEvent.click(screen.getByRole('tab', { name: 'Chat titles' }));
  await screen.findByRole('switch', { name: 'Automatic chat titles' });

  // Assert a neutral stable-width disabled Save button appears without instant-apply copy.
  expect(screen.queryByText('Changes apply immediately')).toBeNull();
  const save = screen.getByRole('button', { name: 'Save' });
  expect(save).toBeDisabled();
  expect(save).toHaveClass('sf-stable-loading');
  expect(save).not.toHaveClass('ant-btn-primary');
});

// Unified drafts save Git Commit, Git MR/PR, and Prompt suggestions together with exact payloads and clear dirty state on revert.
it('coordinates shared drafts across Git sections and form tabs and updates baselines after save', async () => {
  // Arrange
  const { patches } = stubSettingsFetch();
  renderSettings('git');

  // Act by editing Commit model, then reverting it back to empty.
  const commitPanel = document.getElementById('sf-settings-git-panel') as HTMLElement;
  const commitModel = await within(commitPanel).findByRole('textbox', { name: 'Model' });
  fireEvent.change(commitModel, { target: { value: 'gpt-5' } });
  expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
  expect(screen.getByRole('tab', { name: 'Git writing' })).toHaveAttribute(
    'aria-description',
    'Unsaved changes',
  );
  fireEvent.change(commitModel, { target: { value: '' } });

  // Assert reverting back to the saved baseline clears the dirty state.
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  expect(screen.getByRole('tab', { name: 'Git writing' })).not.toHaveAttribute('aria-description');

  // Act by editing Commit, MR / PR, and Prompt suggestions (toggling switch ON/OFF first).
  fireEvent.change(commitModel, { target: { value: 'commit-model' } });
  fireEvent.click(within(commitPanel).getByRole('radio', { name: 'MR / PR' }));
  const visibleModel = within(commitPanel)
    .getAllByRole('textbox', { name: 'Model' })
    .find((node) => !node.closest('[hidden]')) as HTMLInputElement;
  fireEvent.change(visibleModel, { target: { value: 'pr-model' } });

  fireEvent.click(screen.getByRole('tab', { name: 'Prompt suggestions' }));
  const toggle = await screen.findByRole('switch', { name: 'Automatic prompt suggestions' });
  fireEvent.click(toggle);
  fireEvent.click(toggle);
  expect(screen.getByRole('tab', { name: 'Prompt suggestions' })).not.toHaveAttribute(
    'aria-description',
  );
  fireEvent.click(toggle);

  // Assert both dirty tabs carry indicators, Save stays labeled 'Save' even on General, and commits exact payloads.
  fireEvent.click(screen.getByRole('tab', { name: 'General' }));
  expect(screen.getByRole('tab', { name: 'Git writing' })).toHaveAttribute(
    'aria-description',
    'Unsaved changes',
  );
  expect(screen.getByRole('tab', { name: 'Prompt suggestions' })).toHaveAttribute(
    'aria-description',
    'Unsaved changes',
  );
  const save = screen.getByRole('button', { name: 'Save' });
  expect(save).toBeEnabled();
  expect(save).toHaveClass('ant-btn-primary', 'sf-stable-loading');
  expect(screen.getByRole('button', { name: 'Discard' })).toBeEnabled();

  fireEvent.click(save);
  await waitFor(() => expect(patches).toHaveLength(3));
  const byUrl = Object.fromEntries(patches.map((item) => [item.url, item.body]));
  expect(byUrl['/api/v1/web/settings/git.commit']).toEqual({
    values: { model: stringVal('commit-model') },
    reset: [],
  });
  expect(byUrl['/api/v1/web/settings/git.review']).toEqual({
    values: { model: stringVal('pr-model') },
    reset: [],
  });
  expect(byUrl['/api/v1/web/settings/chat.suggestion']).toEqual({
    values: { enabled: boolVal(true) },
    reset: [],
  });
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Save' })).toBeNull());

  // Assert post-save baseline reflects the persisted toggle value (toggling OFF then ON returns to clean).
  fireEvent.click(screen.getByRole('tab', { name: 'Prompt suggestions' }));
  fireEvent.click(toggle);
  expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
  fireEvent.click(toggle);
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
});

// Closing SettingsModal with unsaved edits prompts via Escape arbitration (ignoring IME composition) and Discard/Keep editing flows.
it('guards closing SettingsModal on Close and Escape when drafts are dirty', async () => {
  // Arrange
  const { patches } = stubSettingsFetch();
  const { onClose } = renderSettings('titles');

  // Act by making a change, verifying IME-composing Escape is ignored, then opening and dismissing the guard with Escape.
  const toggle = await screen.findByRole('switch', { name: 'Automatic chat titles' });
  fireEvent.click(toggle);
  fireEvent.keyDown(window, { key: 'Escape', isComposing: true });
  expect(queryGuardDialog()).toBeNull();
  expect(onClose).not.toHaveBeenCalled();

  fireEvent.keyDown(window, { key: 'Escape' });
  await findGuardDialog();
  expect(onClose).not.toHaveBeenCalled();

  fireEvent.keyDown(window, { key: 'Escape' });
  await waitFor(() => expect(queryGuardDialog()).toBeNull());
  expect(onClose).not.toHaveBeenCalled();
  expect(toggle).toHaveAttribute('aria-checked', 'true');

  // Act by clicking the footer Close button and choosing Discard.
  const footer = document.querySelector('.sf-settings-footer') as HTMLElement;
  fireEvent.click(within(footer).getByRole('button', { name: 'Close' }));
  const guard = await findGuardDialog();
  fireEvent.click(within(guard).getByRole('button', { name: 'Discard' }));

  // Assert edits are discarded and onClose is invoked.
  expect(patches).toHaveLength(0);
  expect(onClose).toHaveBeenCalledOnce();
});

// Choosing Save inside the unsaved-changes guard saves dirty tabs and closes, or reveals and focuses the failing tab on validation error.
it('saves from the unsaved-changes guard and focuses the failing tab on validation failure', async () => {
  // Arrange a Chat titles PATCH that fails validation once before succeeding.
  let shouldFail = true;
  const { patches } = stubSettingsFetch({
    onPatch: (_url, _body, applyDefault) => {
      if (shouldFail) {
        return Response.json(
          {
            error: 'Invalid settings',
            code: 'validation_failed',
            field_errors: [{ field: 'model', message: 'Unknown model' }],
          },
          { status: 400 },
        );
      }
      return Response.json(applyDefault());
    },
  });

  const { onClose } = renderSettings('titles');

  // Act by editing Model on Chat titles, switching to General, pressing Escape, and choosing Save.
  fireEvent.change(await screen.findByRole('textbox', { name: 'Model' }), {
    target: { value: 'bad-model' },
  });
  fireEvent.click(screen.getByRole('tab', { name: 'General' }));
  fireEvent.keyDown(window, { key: 'Escape' });
  const guard = await findGuardDialog();
  fireEvent.click(within(guard).getByRole('button', { name: 'Save' }));

  // Assert validation failure keeps Settings open, flags the invalid input, switches to Chat titles, and moves focus onto the failing tab.
  await waitFor(() => expect(screen.getByText('Unknown model')).toBeVisible());
  expect(onClose).not.toHaveBeenCalled();
  const modelInput = screen.getByRole('textbox', { name: 'Model' });
  expect(modelInput).toHaveAttribute('aria-invalid', 'true');
  expect(modelInput).toHaveClass('ant-input-status-error');
  const titlesTab = screen.getByRole('tab', { name: 'Chat titles' });
  expect(titlesTab).toHaveAttribute('aria-selected', 'true');
  await waitFor(() => expect(titlesTab).toHaveFocus());

  // Act by retrying Save from the close guard after validation passes.
  shouldFail = false;
  fireEvent.keyDown(window, { key: 'Escape' });
  const retryGuard = await findGuardDialog();
  fireEvent.click(within(retryGuard).getByRole('button', { name: 'Save' }));

  // Assert Settings closes after the coordinated save succeeds.
  await waitFor(() => expect(onClose).toHaveBeenCalledOnce());
  expect(patches).toHaveLength(2);
});

// Project groups keeps its inline actions non-competing with the dirty footer Save and never submits dirty form drafts.
it('defers Project groups primary emphasis while drafts are dirty and keeps group creation isolated', async () => {
  // Arrange
  const { patches } = stubSettingsFetch({
    onRequest: (url, init) => {
      if (url.endsWith('/project-groups') && init?.method === 'POST') {
        return Response.json({ id: 'grp_new', name: 'Infra', project_count: 0 }, { status: 201 });
      }
      if (url.endsWith('/project-groups')) {
        return Response.json({
          groups: [{ id: 'grp_work', name: 'Work', project_count: 1, project_names: ['api'] }],
        });
      }
      return undefined;
    },
  });

  renderSettings('titles');
  fireEvent.click(await screen.findByRole('switch', { name: 'Automatic chat titles' }));

  // Act by visiting Project groups, starting an inline rename, and submitting a new group name.
  fireEvent.click(screen.getByRole('tab', { name: 'Project groups' }));
  const groupInput = await screen.findByRole('textbox', { name: 'New group name' });
  const addButton = screen.getByRole('button', { name: 'Add group' });
  expect(addButton).not.toHaveClass('ant-btn-primary');

  fireEvent.click(await screen.findByRole('button', { name: 'Rename Work' }));
  const renameInput = screen.getByRole('textbox', { name: 'Rename Work' });
  const renameSubmit = screen.getByRole('button', { name: 'Rename' });
  expect(renameSubmit).not.toHaveClass('ant-btn-primary');
  expect(screen.getAllByRole('button', { name: 'Save' })).toHaveLength(1);

  // Act by pressing Escape inside inline rename and asserting only the rename closes, leaving Settings open.
  fireEvent.keyDown(renameInput, { key: 'Escape' });
  expect(screen.queryByRole('textbox', { name: 'Rename Work' })).toBeNull();
  expect(queryGuardDialog()).toBeNull();

  fireEvent.change(groupInput, { target: { value: 'Infra' } });
  fireEvent.submit(groupInput.closest('form') as HTMLFormElement);

  // Assert the group creation runs without saving the dirty Chat titles draft.
  await waitFor(() => expect(groupInput).toHaveValue(''));
  expect(patches).toHaveLength(0);
  expect(screen.getByRole('tab', { name: 'Chat titles' })).toHaveAttribute(
    'aria-description',
    'Unsaved changes',
  );
});

// Route navigation attempted while a coordinated Save is already in flight joins the pending write instead of offering Discard.
it('defers route guard navigation to an in-flight Save instead of exposing Discard', async () => {
  // Arrange a delayed PATCH response and a trigger exposing DirtyGuardContext.confirmNavigation.
  let resolvePatch!: () => void;
  stubSettingsFetch({
    onPatch: (_url, _body, applyDefault) =>
      new Promise<Response>((resolve) => {
        resolvePatch = () => resolve(Response.json(applyDefault()));
      }),
  });

  const proceed = vi.fn();
  const cancel = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <AntApp>
      <NavigationRouter>
        <DirtyGuardProvider>
          <QueryClientProvider client={client}>
            <RouteTrigger onProceed={proceed} onCancel={cancel} />
            {globalPreferences('titles')}
          </QueryClientProvider>
        </DirtyGuardProvider>
      </NavigationRouter>
    </AntApp>,
  );

  // Act by starting Save and triggering route confirmation while PATCH is still pending.
  fireEvent.click(await screen.findByRole('switch', { name: 'Automatic chat titles' }));
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  fireEvent.click(screen.getByRole('button', { name: 'Leave route' }));

  // Assert no Discard confirmation modal opens while the save is in flight.
  expect(proceed).not.toHaveBeenCalled();
  expect(cancel).not.toHaveBeenCalled();
  expect(screen.queryByText(/Save or discard your changes/)).toBeNull();

  // Act by resolving the in-flight PATCH and assert navigation proceeds cleanly.
  resolvePatch();
  await waitFor(() => expect(proceed).toHaveBeenCalledOnce());
  expect(cancel).not.toHaveBeenCalled();
});

// Dismisses the local Settings unsaved-changes dialog if router Discard clears the draft underneath.
it('dismisses the local unsaved-changes dialog when router Discard clears Settings drafts', async () => {
  // Arrange a shell-mounted SettingsModal with a real data router and DirtyGuardProvider.
  stubSettingsFetch();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter(
    [
      {
        element: (
          <NavigationHistoryProvider storage={null} getBrowserBounds={() => ({})}>
            <DirtyGuardProvider>
              <QueryClientProvider client={client}>
                {globalPreferences('titles')}
                <Outlet />
              </QueryClientProvider>
            </DirtyGuardProvider>
          </NavigationHistoryProvider>
        ),
        children: [
          { path: '/tasks/a', element: <div>Task A</div> },
          { path: '/tasks/b', element: <div>Task B</div> },
        ],
      },
    ],
    { initialEntries: ['/tasks/a', '/tasks/b'], initialIndex: 1 },
  );
  render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <AntApp>
        <RouterProvider router={router} />
      </AntApp>
    </ConfigProvider>,
  );

  // Act: dirty a global tab, press Escape to open the local Settings guard, then navigate Back and Discard via router guard.
  const toggle = await screen.findByRole('switch', { name: 'Automatic chat titles' });
  fireEvent.click(toggle);
  fireEvent.keyDown(window, { key: 'Escape' });
  const localGuard = await findGuardDialog();

  await act(async () => {
    await router.navigate(-1);
  });
  const routerDialog = await waitFor(() => {
    const dialog = screen
      .getAllByRole('dialog')
      .find(
        (el) =>
          el !== localGuard &&
          !el.classList.contains('sf-settings-dialog') &&
          el.textContent?.includes('Settings') &&
          Boolean(within(el).queryByRole('button', { name: 'Discard' })),
      );
    if (!dialog) throw Error('Router dirty-guard dialog not mounted');
    return dialog;
  });
  fireEvent.click(within(routerDialog).getByRole('button', { name: 'Discard' }));

  // Assert the route leaves, the draft resets, and no stale local unsaved prompt remains visible.
  await waitFor(() => expect(router.state.location.pathname).toBe('/tasks/a'));
  expect(toggle).toHaveAttribute('aria-checked', 'false');
  await waitFor(() => expect(queryGuardDialog()).toBeNull());
});
