import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { afterEach, expect, it, vi } from 'vitest';
import type { ChatTitleSchemas } from '../../api/chatTitles';
import type { SettingsSchemas } from '../../api/settings';
import { globalPreferences, projectPreferences } from '../../test/projectSettings';
import { formatFullDateTime, formatRelativeAgo } from '../../utils/time';
import { ChatTitlesForm } from './ChatTitlesForm';

// Both scopes write suggestion preferences independently of chat titles.
it.each([undefined, 'alpha'])('saves prompt suggestions for scope %s', async (project) => {
  // Arrange
  const namespace = makeNamespace({ project, instructionsExplicit: true });
  namespace.namespace = 'chat.suggestion';
  const prompt = namespace.fields.find((field) => field.key === 'instructions');
  if (!prompt) throw new Error('Missing prompt fixture');
  prompt.key = 'prompt';
  namespace.fields.push({
    ...prompt,
    key: 'interval_seconds',
    inherited_value: stringVal('10'),
    default_value: stringVal('10'),
    allow_project_override: false,
    value: stringVal('10'),
  });
  const patch = vi.fn();
  const catalog = vi.fn(() => Response.json({ backends: [] }));
  vi.stubGlobal('fetch', async (input: string, init?: RequestInit) => {
    if (init?.method === 'PATCH') {
      patch(input, JSON.parse(String(init.body)));
      return Response.json(namespace);
    }
    if (String(input).endsWith('/chat-titles/status')) return catalog();
    return Response.json({ namespaces: [namespace] });
  });
  renderForm(
    project ? projectPreferences(project, 'suggestions') : globalPreferences('suggestions'),
  );

  // Act
  const field = await screen.findByRole('textbox', { name: 'System prompt' });
  fireEvent.change(field, { target: { value: '' } });
  expect(field).toHaveAttribute('placeholder', expect.stringMatching(/required.*reset/i));
  if (project) {
    expect(catalog).not.toHaveBeenCalled();
    expect(screen.queryByRole('switch')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /Reset to inherited/ }));
  } else {
    expect(catalog).toHaveBeenCalled();
    const interval = screen.getByRole('spinbutton');
    fireEvent.change(interval, { target: { value: '' } });
    fireEvent.blur(interval);
    expect(interval).toHaveValue(10);
    fireEvent.change(interval, { target: { value: '17' } });
    fireEvent.click(screen.getByRole('switch'));
    fireEvent.change(field, { target: { value: 'Next step' } });
  }
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));

  // Assert
  await waitFor(() =>
    expect(patch).toHaveBeenCalledWith(
      project
        ? '/api/v1/web/projects/alpha/settings/chat.suggestion'
        : '/api/v1/web/settings/chat.suggestion',
      project
        ? { values: {}, reset: ['prompt'] }
        : {
            values: {
              enabled: boolVal(true),
              interval_seconds: stringVal('17'),
              prompt: stringVal('Next step'),
            },
            reset: [],
          },
    ),
  );
});

/** Shared sample prompt template mirroring the daemon single-source framing contract. */
const samplePromptTemplate: ChatTitleSchemas['WebChatTitlePromptTemplate'] = {
  before_instructions:
    'Summarize the user prompt.\nNever include the project name ("<project name>").\n\n',
  after_instructions: '\n\n---\nReturn only the single-line plain-text title.',
  empty_instructions_prompt:
    'Summarize the user prompt.\nNever include the project name ("<project name>").\n\nReturn only the single-line plain-text title.',
  project_placeholder: '<project name>',
};

/** Default built-in instructions string returned by fixtures. */
const defaultInstructions = 'Write a concise title in the prompt language.';

/** Helper building a typed string shared-setting field value. */
const stringVal = (string_value: string): SettingsSchemas['WebSettingValue'] => ({
  kind: 'string',
  string_value,
});

/** Helper building a typed boolean shared-setting field value. */
const boolVal = (bool_value: boolean): SettingsSchemas['WebSettingValue'] => ({
  kind: 'bool',
  bool_value,
});

/** Builds a complete resolved chat.title namespace fixture for global or project scope. */
function makeNamespace(options?: {
  project?: string;
  enabled?: boolean;
  backend?: string;
  backendExplicit?: boolean;
  model?: string;
  modelExplicit?: boolean;
  thinking?: string;
  thinkingExplicit?: boolean;
  instructions?: string;
  instructionsSource?: SettingsSchemas['WebSettingSource'];
  instructionsExplicit?: boolean;
  instructionsInherited?: string;
}): SettingsSchemas['WebResolvedSettingsNamespace'] {
  const project = options?.project;
  const enabled = options?.enabled ?? false;
  const backend = options?.backend ?? '';
  const model = options?.model ?? '';
  const thinking = options?.thinking ?? '';
  const instructions = options?.instructions ?? defaultInstructions;
  const instructionsInherited = options?.instructionsInherited ?? defaultInstructions;
  const instructionsSource = options?.instructionsSource ?? (project ? 'default' : 'default');
  const instructionsExplicit = options?.instructionsExplicit ?? false;
  return {
    namespace: 'chat.title',
    scope: project ? 'project' : 'global',
    project_key: project,
    fields: [
      {
        key: 'enabled',
        kind: 'bool',
        value: boolVal(enabled),
        source: enabled ? 'global' : 'default',
        explicit: !project && enabled,
        inherited_value: boolVal(project ? enabled : false),
        default_value: boolVal(false),
        allow_project_override: false,
        allow_empty: false,
      },
      {
        key: 'backend',
        kind: 'string',
        value: stringVal(backend),
        source: options?.backendExplicit ? 'global' : 'default',
        explicit: !project && Boolean(options?.backendExplicit),
        inherited_value: stringVal(project ? backend : ''),
        default_value: stringVal(''),
        allow_project_override: false,
        allow_empty: true,
      },
      {
        key: 'model',
        kind: 'string',
        value: stringVal(model),
        source: options?.modelExplicit ? 'global' : 'default',
        explicit: !project && Boolean(options?.modelExplicit),
        inherited_value: stringVal(project ? model : ''),
        default_value: stringVal(''),
        allow_project_override: false,
        allow_empty: true,
      },
      {
        key: 'thinking',
        kind: 'string',
        value: stringVal(thinking),
        source: options?.thinkingExplicit ? 'global' : 'default',
        explicit: !project && Boolean(options?.thinkingExplicit),
        inherited_value: stringVal(project ? thinking : ''),
        default_value: stringVal(''),
        allow_project_override: false,
        allow_empty: true,
      },
      {
        key: 'instructions',
        kind: 'string',
        value: stringVal(instructions),
        source: instructionsSource,
        explicit: instructionsExplicit,
        inherited_value: stringVal(instructionsInherited),
        default_value: stringVal(defaultInstructions),
        allow_project_override: true,
        allow_empty: true,
      },
    ],
  };
}

/** Creates a QueryClient with retries disabled for deterministic test assertions. */
function testQueryClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } });
}

/** Renders the form inside QueryClientProvider with AntD motion disabled for deterministic JSDOM assertions. */
function renderForm(ui: React.ReactElement, client = testQueryClient()) {
  return {
    client,
    ...render(
      <QueryClientProvider client={client}>
        <ConfigProvider theme={{ token: { motion: false } }}>{ui}</ConfigProvider>
      </QueryClientProvider>,
    ),
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

// Default global state starts disabled while keeping backend, model, thinking, and instructions editable.
it('renders global default-off state with editable fields, no failure banner, and no custom badge on toggle', async () => {
  // Arrange default disabled settings and eligible backends without any failure.
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      if (String(input).endsWith('/chat-titles/status')) {
        return Response.json({
          backends: [
            { name: 'pi', available: true },
            {
              name: 'missing-codex',
              available: false,
              diagnostic: 'Executable not found: /opt/missing/codex',
            },
            {
              name: 'denied-codex',
              available: false,
              diagnostic: 'Executable not permitted: /opt/noexec/codex',
            },
            { name: 'broken-acp', available: false, diagnostic: 'unsupported CLI version 0.1.0' },
          ],
          prompt_template: samplePromptTemplate,
        });
      }
      return Response.json({ namespaces: [makeNamespace()] });
    }),
  );

  // Act by rendering the global chat title form.
  renderForm(globalPreferences('titles'));

  // Assert toggle is off without a redundant Custom badge, fields stay editable, and banners stay absent.
  const toggle = await screen.findByRole('switch', { name: 'Automatic chat titles' });
  expect(toggle).toHaveAttribute('aria-checked', 'false');
  expect(screen.queryByText('Last generation failed')).toBeNull();
  expect(screen.queryByText('No eligible text-generation backend is configured.')).toBeNull();
  expect(screen.queryByText('Custom')).toBeNull();
  expect(screen.getByRole('combobox', { name: 'Backend' })).toBeEnabled();
  expect(screen.getByRole('textbox', { name: 'Model' })).toBeEnabled();
  expect(screen.getByRole('combobox', { name: 'Thinking' })).toBeEnabled();
  expect(screen.getByRole('textbox', { name: 'Instructions' })).toBeEnabled();
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();

  // Act by opening Backend options to inspect unavailable backend diagnostics displayed directly from the daemon.
  fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Backend' }));
  const missingOption = await screen.findByTitle('Executable not found: /opt/missing/codex');
  const deniedOption = screen.getByTitle('Executable not permitted: /opt/noexec/codex');
  const verbatimOption = screen.getByTitle('unsupported CLI version 0.1.0');
  expect(missingOption).toHaveAttribute('aria-disabled', 'true');
  expect(within(missingOption).getByText('missing-codex')).toBeInTheDocument();
  expect(
    within(missingOption).getByText('Executable not found: /opt/missing/codex'),
  ).toBeInTheDocument();
  expect(deniedOption).toHaveAttribute('aria-disabled', 'true');
  expect(within(deniedOption).getByText('denied-codex')).toBeInTheDocument();
  expect(
    within(deniedOption).getByText('Executable not permitted: /opt/noexec/codex'),
  ).toBeInTheDocument();
  expect(verbatimOption).toHaveAttribute('aria-disabled', 'true');
  expect(within(verbatimOption).getByText('broken-acp')).toBeInTheDocument();
  expect(within(verbatimOption).getByText('unsupported CLI version 0.1.0')).toBeInTheDocument();
  // Act by selecting an available backend and asserting Save activates for the chosen backend.
  fireEvent.click(screen.getByTitle('pi'));
  expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
  expect(screen.getAllByText('pi').length).toBeGreaterThanOrEqual(1);
});

// Global saves send sparse bool and string patches and refresh status to clear prior failure banners.
it('saves sparse bool and string edits and invalidates status diagnostics after save', async () => {
  // Arrange a global form showing a recent generation failure and available backends.
  const nowMs = Date.UTC(2026, 11, 31, 12, 0, 0);
  vi.spyOn(Date, 'now').mockReturnValue(nowMs);
  const occurredAtMs = nowMs - 2 * 60_000;
  let current = makeNamespace();
  let lastFailure: ChatTitleSchemas['WebChatTitleFailure'] | undefined = {
    backend: 'codex',
    error: 'Chat title generation failed: model "gpt-5-mini-typo" was not found',
    occurred_at_ms: occurredAtMs,
  };
  let statusCalls = 0;
  const patch = vi.fn();

  vi.stubGlobal(
    'fetch',
    vi.fn(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/chat-titles/status')) {
        statusCalls += 1;
        return Response.json({
          backends: [
            { name: 'pi', available: true },
            { name: 'codex', available: true },
          ],
          prompt_template: samplePromptTemplate,
          last_failure: lastFailure,
        });
      }
      if (init?.method === 'PATCH') {
        const body = JSON.parse(String(init.body));
        patch(url, body);
        lastFailure = undefined;
        current = makeNamespace({
          enabled: true,
          backend: 'pi',
          backendExplicit: true,
          model: 'claude-haiku',
          modelExplicit: true,
          thinking: 'low',
          thinkingExplicit: true,
        });
        return Response.json(current);
      }
      return Response.json({ namespaces: [current] });
    }),
  );

  renderForm(globalPreferences('titles'));

  // Assert the failure banner displays backend, relative time tooltip, and verbatim diagnostic.
  await waitFor(() => expect(screen.getByText('Last generation failed')).toBeVisible());
  expect(screen.getByText(/codex/)).toBeVisible();
  const timeEl = screen.getByText(formatRelativeAgo(occurredAtMs, nowMs));
  expect(timeEl).toHaveAttribute('title', formatFullDateTime(new Date(occurredAtMs).toISOString()));
  expect(
    screen.getByText('Chat title generation failed: model "gpt-5-mini-typo" was not found'),
  ).toBeVisible();

  // Act by enabling the switch, picking a backend, typing a model, selecting a thinking preset, and saving.
  fireEvent.click(screen.getByRole('switch', { name: 'Automatic chat titles' }));
  fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Backend' }));
  fireEvent.click(await screen.findByTitle('pi'));
  fireEvent.change(screen.getByRole('textbox', { name: 'Model' }), {
    target: { value: 'claude-haiku' },
  });
  fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Thinking' }));
  fireEvent.click(await screen.findByTitle('low'));
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));

  // Assert sparse PATCH payload and status refetch clearing the stale failure banner.
  await waitFor(() =>
    expect(patch).toHaveBeenCalledWith('/api/v1/web/settings/chat.title', {
      values: {
        enabled: boolVal(true),
        backend: stringVal('pi'),
        model: stringVal('claude-haiku'),
        thinking: stringVal('low'),
      },
      reset: [],
    }),
  );
  await waitFor(() => expect(statusCalls).toBeGreaterThanOrEqual(2));
  await waitFor(() => expect(screen.queryByText('Last generation failed')).toBeNull());
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled());
});

// Explicit empty Clear differs from Reset, validation failures retain edits inline, and read errors show ReadIssue.
it('distinguishes Clear from Reset, retains edits on validation errors, and reports status read failures', async () => {
  // Arrange settings and a failing status endpoint initially.
  let statusFails = true;
  let current = makeNamespace();
  let rejectNext = false;
  const patch = vi.fn();

  vi.stubGlobal(
    'fetch',
    vi.fn(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/chat-titles/status')) {
        if (statusFails) {
          return Response.json({ error: 'Daemon status unavailable' }, { status: 503 });
        }
        return Response.json({
          backends: [],
          prompt_template: samplePromptTemplate,
        });
      }
      if (init?.method === 'PATCH') {
        const body = JSON.parse(String(init.body));
        patch(url, body);
        if (rejectNext) {
          return Response.json(
            {
              error: 'Invalid settings',
              code: 'validation_failed',
              field_errors: [{ field: 'instructions', message: 'Instructions too long' }],
            },
            { status: 400 },
          );
        }
        current = makeNamespace({
          instructions: '',
          instructionsSource: 'global',
          instructionsExplicit: true,
        });
        return Response.json(current);
      }
      return Response.json({ namespaces: [current] });
    }),
  );

  renderForm(globalPreferences('titles'));

  // Assert ReadIssue surfaces the unavailable status without falsely claiming zero backends.
  await waitFor(() => expect(screen.getByText('Data unavailable')).toBeVisible());
  expect(screen.queryByText('No eligible text-generation backend is configured.')).toBeNull();

  // Act by retrying after status recovers with zero configured backends.
  statusFails = false;
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
  expect(
    await screen.findByText('No eligible text-generation backend is configured.'),
  ).toBeVisible();

  // Act by clearing instructions explicitly and saving.
  fireEvent.click(screen.getByRole('button', { name: 'Clear: Instructions' }));
  const textarea = screen.getByRole('textbox', { name: 'Instructions' });
  expect(textarea).toHaveValue('');
  expect(textarea).toHaveAttribute('placeholder', 'No extra instructions (built-in framing only)');
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));

  // Assert explicit empty string is saved, not a reset, and the cleared placeholder persists.
  await waitFor(() =>
    expect(patch).toHaveBeenCalledWith('/api/v1/web/settings/chat.title', {
      values: { instructions: stringVal('') },
      reset: [],
    }),
  );

  // Act by triggering Reset and receiving a field validation error.
  rejectNext = true;
  const resetBtn = await screen.findByRole('button', { name: 'Reset: Instructions' });
  await waitFor(() => expect(resetBtn).toBeEnabled());
  expect(textarea).toHaveAttribute('placeholder', 'No extra instructions (built-in framing only)');
  fireEvent.click(resetBtn);
  expect(textarea).toHaveValue(defaultInstructions);
  expect(textarea).toHaveAttribute('placeholder', 'Optional title instructions');
  fireEvent.click(screen.getByRole('button', { name: 'View full prompt' }));
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));

  // Assert inline alert appears, control reflects error state, edits remain dirty, and reset list carried instructions.
  expect(await screen.findByRole('alert')).toHaveTextContent('Instructions too long');
  expect(screen.getByRole('button', { name: 'View full prompt' })).toBeVisible();
  expect(textarea).toHaveAttribute('aria-invalid', 'true');
  expect(textarea).toHaveClass('ant-input-status-error');
  expect(patch).toHaveBeenLastCalledWith('/api/v1/web/settings/chat.title', {
    values: {},
    reset: ['instructions'],
  });
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled());

  // Act by editing the field again and assert the error state clears.
  fireEvent.change(textarea, { target: { value: 'Shorter instructions.' } });
  expect(textarea).not.toHaveAttribute('aria-invalid');
  expect(textarea).not.toHaveClass('ant-input-status-error');
});

// Single-source prompt preview updates live for non-empty, blank, global placeholder, and project display names.
it('renders live single-source prompt previews in global and project modes', async () => {
  // Arrange settings and prompt template responses.
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      if (String(input).endsWith('/chat-titles/status')) {
        return Response.json({
          backends: [{ name: 'pi', available: true }],
          prompt_template: samplePromptTemplate,
        });
      }
      return Response.json({
        namespaces: [
          makeNamespace({
            project: 'proj/subfleet',
            enabled: true,
            instructions: defaultInstructions,
            instructionsSource: 'default',
            instructionsExplicit: false,
          }),
        ],
      });
    }),
  );

  const { unmount } = render(
    <QueryClientProvider client={testQueryClient()}>
      <ChatTitlesForm project="proj/subfleet" projectName="subfleet-go" />
    </QueryClientProvider>,
  );

  // Act by editing instructions with the project preview already open.
  const summary = await screen.findByText('View full prompt');
  const details = summary.closest('details') as HTMLDetailsElement;
  expect(details.open).toBe(true);
  const textarea = screen.getByRole('textbox', { name: 'Instructions' });
  fireEvent.change(textarea, { target: { value: '  Prefix with ticket key.\n' } });

  // Assert projectName replaces the placeholder in the rendered prompt preview.
  const pre = summary.closest('details')?.querySelector('pre') as HTMLElement;
  expect(pre.textContent).toBe(
    'Summarize the user prompt.\nNever include the project name ("subfleet-go").\n\nPrefix with ticket key.\n\n---\nReturn only the single-line plain-text title.',
  );

  // Act by clearing instructions to whitespace only.
  fireEvent.change(textarea, { target: { value: '   \n ' } });

  // Assert empty_instructions_prompt is rendered with project substitution and no divider.
  expect(pre.textContent).toBe(
    'Summarize the user prompt.\nNever include the project name ("subfleet-go").\n\nReturn only the single-line plain-text title.',
  );
  unmount();

  // Act by rendering a project name containing quotes, backslashes, repeated whitespace, and literal dollar patterns.
  const { unmount: unmountEscaped } = render(
    <QueryClientProvider client={testQueryClient()}>
      <ChatTitlesForm project="proj/demo" projectName={'Demo   "API" \\ $& $$ core'} />
    </QueryClientProvider>,
  );
  const escapedSummary = await screen.findByText('View full prompt');
  const escapedPre = escapedSummary.closest('details')?.querySelector('pre') as HTMLElement;
  expect(escapedPre.textContent).toContain(
    'Never include the project name ("Demo \\"API\\" \\\\ $& $$ core").',
  );
  // Assert empty instructions prompt also substitutes literal dollar sequences without replacement-pattern expansion.
  fireEvent.change(screen.getByRole('textbox', { name: 'Instructions' }), {
    target: { value: '' },
  });
  expect(escapedPre.textContent).toContain(
    'Never include the project name ("Demo \\"API\\" \\\\ $& $$ core").',
  );
  unmountEscaped();

  // Act by mounting global mode and verifying placeholder preservation.
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      if (String(input).endsWith('/chat-titles/status')) {
        return Response.json({
          backends: [{ name: 'pi', available: true }],
          prompt_template: samplePromptTemplate,
        });
      }
      return Response.json({ namespaces: [makeNamespace()] });
    }),
  );
  renderForm(globalPreferences('titles'));
  const editor = await screen.findByRole('textbox', { name: 'Instructions' });
  fireEvent.change(editor, { target: { value: 'Keep titles short' } });
  fireEvent.click(screen.getByRole('button', { name: 'View full prompt' }));

  // Assert the preview retains the placeholder and reads the unsaved draft.
  const preview = screen.getByRole('region', { name: 'Full prompt' });
  expect(preview.textContent).toContain('<project name>');
  expect(preview.textContent).toContain('Keep titles short');
  fireEvent.click(screen.getByRole('button', { name: /Hide preview/ }));
  expect(editor).toHaveValue('Keep titles short');
});

// Project mode surfaces only instructions with resolved provenance badges, inline Reset, and global-off notice.
it('renders project mode with resolved source badges, inline reset, and conditional global-off note', async () => {
  // Arrange a project override whose text happens to equal defaultInstructions to prove badges use provenance metadata.
  const patch = vi.fn();
  let current = makeNamespace({
    project: 'proj/alpha',
    enabled: false,
    instructions: defaultInstructions,
    instructionsSource: 'project',
    instructionsExplicit: true,
    instructionsInherited: 'Global custom guidance',
  });

  vi.stubGlobal(
    'fetch',
    vi.fn(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/chat-titles/status')) {
        return Response.json({
          backends: [{ name: 'pi', available: true }],
          prompt_template: samplePromptTemplate,
        });
      }
      if (init?.method === 'PATCH') {
        const body = JSON.parse(String(init.body));
        patch(url, body);
        current = makeNamespace({
          project: 'proj/alpha',
          enabled: false,
          instructions: 'Global custom guidance',
          instructionsSource: 'global',
          instructionsExplicit: false,
          instructionsInherited: 'Global custom guidance',
        });
        return Response.json(current);
      }
      return Response.json({ namespaces: [current] });
    }),
  );

  render(
    <QueryClientProvider client={testQueryClient()}>
      {projectPreferences('proj/alpha', 'titles')}
    </QueryClientProvider>,
  );

  // Assert global-only controls and duplicate footer Reset button are omitted while Project badge and global-off note render.
  const fieldRegion = await screen.findByRole('textbox', { name: 'Instructions' });
  expect(fieldRegion).toHaveValue(defaultInstructions);
  expect(screen.queryByRole('switch', { name: 'Automatic chat titles' })).toBeNull();
  expect(screen.queryByRole('combobox', { name: 'Backend' })).toBeNull();
  expect(screen.queryByRole('button', { name: /Reset all overrides|Reset override/ })).toBeNull();
  expect(
    screen.getByText(
      'Automatic chat titles are currently off in global Settings. Backend, model, and toggle are inherited globally.',
    ),
  ).toBeVisible();
  expect(screen.getByText('Project')).toBeVisible();

  // Restoring an explicit saved value clears the draft.
  fireEvent.change(fieldRegion, { target: { value: 'Temporary' } });
  fireEvent.change(fieldRegion, { target: { value: defaultInstructions } });
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  // Act by clicking inline Reset, inspecting pending Inherited badge, and saving.
  fireEvent.click(screen.getByRole('button', { name: 'Reset to inherited: Instructions' }));
  expect(fieldRegion).toHaveValue('Global custom guidance');
  expect(screen.getByText('Inherited')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));

  // Assert PATCH resets instructions on the project endpoint and restored badge shows Global.
  await waitFor(() =>
    expect(patch).toHaveBeenCalledWith('/api/v1/web/projects/proj%2Falpha/settings/chat.title', {
      values: {},
      reset: ['instructions'],
    }),
  );
  await waitFor(() => expect(screen.getByText('Global')).toBeVisible());
});

// Reactivating a kept-mounted tab refetches status diagnostics without discarding unsaved form edits.
it('refetches chatTitleStatus when reactivated while preserving unsaved edits', async () => {
  // Arrange a status endpoint whose failure changes between visits.
  let statusFetches = 0;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      if (String(input).endsWith('/chat-titles/status')) {
        statusFetches += 1;
        return Response.json({
          backends: [{ name: 'pi', available: true }],
          prompt_template: samplePromptTemplate,
          last_failure:
            statusFetches >= 2
              ? {
                  backend: 'pi',
                  error: 'Chat title generation timed out after 45s',
                  occurred_at_ms: Date.now() - 30_000,
                }
              : undefined,
        });
      }
      return Response.json({ namespaces: [makeNamespace()] });
    }),
  );

  const client = testQueryClient();
  const { rerender } = render(
    <QueryClientProvider client={client}>
      <ChatTitlesForm active />
    </QueryClientProvider>,
  );

  // Act by typing an unsaved model edit, hiding the tab, then reactivating it.
  const modelInput = await screen.findByRole('textbox', { name: 'Model' });
  fireEvent.change(modelInput, { target: { value: 'haiku-draft' } });
  expect(statusFetches).toBe(1);

  rerender(
    <QueryClientProvider client={client}>
      <ChatTitlesForm active={false} />
    </QueryClientProvider>,
  );
  rerender(
    <QueryClientProvider client={client}>
      <ChatTitlesForm active />
    </QueryClientProvider>,
  );

  // Assert status refetched and surfaced the new failure while keeping the unsaved model edit.
  expect(await screen.findByText('Chat title generation timed out after 45s')).toBeVisible();
  expect(statusFetches).toBe(2);
  expect(within(document.body).getByRole('textbox', { name: 'Model' })).toHaveValue('haiku-draft');
});

// Project mode surfaces validation errors for unrendered global fields once at form level while keeping the draft editable.
it('renders unrendered backend validation errors once at form level in project mode and preserves the draft', async () => {
  // Arrange a project instructions PATCH that fails validation on the inherited global backend field.
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/chat-titles/status')) {
        return Response.json({
          backends: [{ name: 'pi', available: true }],
          prompt_template: samplePromptTemplate,
        });
      }
      if (init?.method === 'PATCH') {
        return Response.json(
          {
            error: 'Invalid settings',
            code: 'validation_failed',
            field_errors: [
              { field: 'backend', message: 'Backend "removed-cli" is not configured' },
            ],
          },
          { status: 400 },
        );
      }
      return Response.json({
        namespaces: [
          makeNamespace({
            project: 'proj/alpha',
            enabled: true,
            backend: 'removed-cli',
            instructions: defaultInstructions,
            instructionsSource: 'default',
            instructionsExplicit: false,
          }),
        ],
      });
    }),
  );

  renderForm(projectPreferences('proj/alpha', 'titles'));

  // Act by editing project instructions and clicking Save.
  const textarea = await screen.findByRole('textbox', { name: 'Instructions' });
  fireEvent.change(textarea, { target: { value: 'Prefer imperative verbs.' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));

  // Assert the backend validation reason renders once at form level pointing to global Settings while keeping the draft editable.
  const alerts = await screen.findAllByRole('alert');
  expect(alerts).toHaveLength(1);
  expect(alerts[0]).toHaveTextContent('global Settings');
  expect(alerts[0]).toHaveTextContent('Backend "removed-cli" is not configured');
  expect(textarea).toHaveValue('Prefer imperative verbs.');
  expect(textarea).toBeEnabled();
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled());
});
