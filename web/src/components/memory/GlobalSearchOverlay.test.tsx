import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import { MemoryRouter } from 'react-router';
import { expect, it, vi } from 'vitest';
import type { WebMemorySearchHit } from '../../api/types';
import { memoryStatusOptions } from '../../state/memoryQueries';
import { NavigationHistoryProvider } from '../../state/NavigationHistoryContext';
import { retryRead } from '../../state/readFeedback';
import { formatDateTime, formatFullDateTime } from '../../utils/time';
import GlobalSearchOverlay from './GlobalSearchOverlay';

/** A result with a UTF-16 surrogate pair before the literal range. */
const hit: WebMemorySearchHit = {
  memory_ref: 'mref_czpzZi0x',
  id: 'hit-1',
  task_id: 'orch-1',
  session_id: 'sf-1',
  project_key: 'p',
  project_name: 'Repo',
  title: 'Search findings',
  role: 'investigator',
  archived: true,
  block_kind: 'tool_output',
  semantic_only: false,
  anchor_cursor: 224,
  anchor_slot: 1,
  turn_ordinal: 8,
  created_at: '2026-12-10T14:22:05Z',
  snippet: '🔎 trace in history',
  match_ranges: [{ start: 3, end: 8 }],
};

// Search scopes and recovery actions change only the requested filters, not the query.
it('widens an empty query scope and turns off Exact without modifying what was typed', async () => {
  // Arrange an empty result in every scope.
  const fetch = vi
    .spyOn(globalThis, 'fetch')
    .mockResolvedValue(Response.json({ hits: [], mode: 'exact' }));
  fetch.mockImplementation(async () => Response.json({ hits: [], mode: 'exact' }));
  try {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <NavigationHistoryProvider storage={null}>
            <ConfigProvider theme={{ token: { motion: false } }}>
              <GlobalSearchOverlay
                taskId="orch-1"
                sessionId="sf-1"
                currentProject={{ key: 'p', name: 'Repo', path: '/work/repo' }}
                onClose={vi.fn()}
                onDiagnostics={vi.fn()}
                onSelect={vi.fn()}
              />
            </ConfigProvider>
          </NavigationHistoryProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    const query = screen.getByRole('textbox', { name: 'Search query' });
    // Act by selecting the delegated conversation and entering an exact query.
    expect(screen.getByRole('button', { name: 'Project' })).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(screen.getByRole('button', { name: 'Current chat' }));
    fireEvent.click(screen.getByRole('button', { name: 'Exact' }));
    fireEvent.change(query, { target: { value: 'trace' } });
    // Assert the current scope uses the selected session.
    await screen.findByRole('button', { name: 'Turn off Exact' });
    const current = new URL(String(fetch.mock.calls.at(-1)?.[0]), location.origin);
    expect(current.searchParams.get('session_id')).toBe('sf-1');
    expect(current.searchParams.get('exact')).toBe('true');
    // Act to broaden across projects and then turn Exact off.
    fireEvent.click(screen.getByRole('button', { name: 'Search all projects' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Turn off Exact' }));
    // Assert all-project searches omit widening and preserve the original query.
    expect(query).toHaveValue('trace');
    expect(screen.queryByRole('button', { name: 'Search all projects' })).toBeNull();
    await waitFor(() => {
      const widened = new URL(String(fetch.mock.calls.at(-1)?.[0]), location.origin);
      expect(widened.searchParams.get('scope')).toBe('all');
      expect(widened.searchParams.get('exact')).toBe('false');
      expect(widened.searchParams.get('q')).toBe('trace');
    });
  } finally {
    fetch.mockRestore();
  }
});

// Search rows preserve provenance and timestamps without inventing literal highlights.
it('renders exact UTF-16 spans, copies alongside the date, and exposes diagnostics and selection', async () => {
  // Arrange one tool_output literal result, one semantic-only result, one regular assistant result, and a main-chat outcome.
  const second: WebMemorySearchHit = {
    ...hit,
    id: 'hit-2',
    title: 'Semantic finding',
    semantic_only: true,
    match_ranges: [],
  };
  const plain: WebMemorySearchHit = {
    ...hit,
    id: 'hit-3',
    session_id: undefined,
    title: 'Plain reply',
    role: undefined,
    archived: false,
    block_kind: 'assistant',
    semantic_only: false,
    turn_ordinal: 4,
    snippet: 'Normal trace reply',
    match_ranges: [{ start: 7, end: 12 }],
  };
  const mainOutcome: WebMemorySearchHit = {
    ...hit,
    id: 'hit-4',
    session_id: undefined,
    title: 'Stopped main chat',
    role: undefined,
    archived: false,
    block_kind: 'outcome',
    semantic_only: false,
    turn_ordinal: 5,
    snippet: 'Turn stopped during trace',
    match_ranges: [{ start: 20, end: 25 }],
  };
  const client = new QueryClient();
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
    if (String(input).includes('/memory/status')) {
      return Response.json({ enabled: true, interactive_mode: 'hybrid' });
    }
    return Response.json({
      hits: [hit, second, plain, mainOutcome],
      mode: 'full_text_fallback',
      degraded_reason: 'Provider unavailable',
    });
  });
  const clipboard = vi.fn(async (_text: string) => {});
  vi.stubGlobal(
    'navigator',
    Object.create(navigator, { clipboard: { value: { writeText: clipboard } } }),
  );
  const onHit = vi.fn();
  const diagnostics = vi.fn();
  try {
    // Prime the cached Settings status entry so any fallback-driven invalidation would refetch it.
    await client.fetchQuery(memoryStatusOptions());
    fetch.mockClear();
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <NavigationHistoryProvider storage={null}>
            <ConfigProvider theme={{ token: { motion: false } }}>
              <App>
                <GlobalSearchOverlay
                  onClose={vi.fn()}
                  onDiagnostics={diagnostics}
                  onSelect={onHit}
                />
              </App>
            </ConfigProvider>
          </NavigationHistoryProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    const query = screen.getByRole('textbox', { name: 'Search query' });
    // Act by editing the initial query.
    fireEvent.change(query, {
      target: { value: 'trace' },
    });
    const literal = (await screen.findByText(hit.title)).closest('article');
    const semantic = screen.getByText(second.title).closest('article');
    const conversation = screen.getByText(plain.title).closest('article');
    const outcome = screen.getByText(mainOutcome.title).closest('article');
    if (!literal || !semantic || !conversation || !outcome)
      throw new Error('Expected four search result rows');
    // Assert selection semantics, clean provenance (no Turn N or Conversation badge), and badge tooltips.
    const list = screen.getByRole('listbox', { name: 'Search results' });
    expect(within(list).getByRole('option', { selected: true })).toHaveTextContent(hit.title);
    expect(within(list).getAllByRole('option', { selected: false })).toHaveLength(3);
    expect(literal.querySelector('mark')).toHaveTextContent('trace');
    expect(semantic.querySelector('mark')).toBeNull();
    expect(within(literal).queryByText(/Turn \d+/)).toBeNull();
    expect(within(conversation).queryByText('Conversation')).toBeNull();
    expect(within(conversation).queryByText(/Turn \d+/)).toBeNull();
    const projectBadge = within(literal).getByTitle('Project: Repo');
    expect(projectBadge).toHaveTextContent('Repo');
    expect(projectBadge.querySelector('[data-entity="project"]')).not.toBeNull();
    const roleBadge = within(literal).getByText('investigator');
    expect(
      Boolean(projectBadge.compareDocumentPosition(roleBadge) & Node.DOCUMENT_POSITION_FOLLOWING),
    ).toBe(true);
    expect(roleBadge.getAttribute('title')).toBeTruthy();
    expect(within(literal).getByText('Archived').getAttribute('title')).toBeTruthy();
    expect(within(literal).getByText('Tool output').getAttribute('title')).toBeTruthy();
    expect(within(outcome).getByText('Outcome')).toHaveAttribute(
      'title',
      'Matched in a turn outcome',
    );
    await waitFor(() =>
      expect(within(semantic).getByText('Semantic').getAttribute('title')).toBeTruthy(),
    );
    const date = within(literal).getByText(formatDateTime(hit.created_at));
    expect(date).toHaveAttribute('title', formatFullDateTime(hit.created_at));
    const last = within(outcome).getByRole('button', { name: /Copy reference/ });
    // Act by tabbing across both ends of the dialog.
    last.focus();
    fireEvent.keyDown(last, { key: 'Tab' });
    // Assert focus stays in Search in both directions.
    expect(query).toHaveFocus();
    fireEvent.keyDown(query, { key: 'Tab', shiftKey: true });
    expect(last).toHaveFocus();
    // Act using the reference, diagnostics and navigation controls independently.
    fireEvent.click(
      within(literal).getByRole('button', { name: 'Copy reference for Search findings' }),
    );
    expect(await screen.findByText('Reference copied')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'View diagnostics' }));
    fireEvent.click(within(literal).getByRole('option', { name: /Search findings.*Tool output/ }));
    // Assert copied citation includes title, project, date, and excerpt without Turn numbers.
    await waitFor(() => expect(clipboard).toHaveBeenCalledOnce());
    const copiedText = clipboard.mock.calls[0]?.[0] ?? '';
    expect(copiedText.startsWith(`${hit.memory_ref} · `)).toBe(true);
    expect(copiedText).toContain(hit.title);
    expect(copiedText).toContain(hit.project_name);
    expect(copiedText).toContain(formatDateTime(hit.created_at));
    expect(copiedText).toContain(hit.snippet);
    expect(copiedText).not.toContain('Turn ');
    expect(date).toBeVisible();
    expect(diagnostics).toHaveBeenCalledOnce();
    expect(onHit).toHaveBeenCalledOnce();
    expect(fetch.mock.calls.every(([url]) => !String(url).includes('/memory/status'))).toBe(true);
  } finally {
    vi.unstubAllGlobals();
    fetch.mockRestore();
  }
});

// Slow searches show delayed loading feedback without flashing, stale clicks, or cleared-hit resurrection.
it('shows delayed searching feedback while waiting and keeps prior results visible during refinement', async () => {
  // Arrange controlled search responses so fast, slow initial, refinement, and clear states are observable.
  vi.useFakeTimers();
  let resolveSearch: ((response: Response) => void) | undefined;
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(
    () =>
      new Promise<Response>((resolve) => {
        resolveSearch = resolve;
      }),
  );
  const onSelect = vi.fn();
  try {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <NavigationHistoryProvider storage={null}>
            <ConfigProvider theme={{ token: { motion: false } }}>
              <GlobalSearchOverlay onClose={vi.fn()} onDiagnostics={vi.fn()} onSelect={onSelect} />
            </ConfigProvider>
          </NavigationHistoryProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    const query = screen.getByRole('textbox', { name: 'Search query' });

    // Act by typing 1 and 2 characters and asserting no request fires while guidance updates.
    fireEvent.change(query, { target: { value: 't' } });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(fetch).not.toHaveBeenCalled();
    expect(screen.getByRole('status')).toHaveTextContent('Type 2 more characters to search.');
    fireEvent.change(query, { target: { value: 'tr' } });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(fetch).not.toHaveBeenCalled();
    expect(screen.getByRole('status')).toHaveTextContent('Type 1 more character to search.');

    // Act by typing a 3+ character query and advancing just past debounce (fetch starts, delay not elapsed).
    fireEvent.change(query, { target: { value: 'trace' } });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(190);
    });
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId('search-spinner')).toBeNull();
    expect(screen.queryByText('Searching…')).toBeNull();

    // Act by waiting past the 200ms real-fetch delay while the initial search stays in flight.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(210);
    });
    expect(screen.getByTestId('search-spinner')).toBeVisible();
    expect(screen.getByRole('status')).toHaveTextContent('Searching…');
    expect(screen.getByRole('region', { name: 'Search results' })).toHaveAttribute(
      'aria-busy',
      'true',
    );

    // Act by resolving the initial search and asserting hits appear immediately while spinner honors hold.
    await act(async () => {
      resolveSearch?.(Response.json({ hits: [hit], mode: 'hybrid' }));
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByText(hit.title)).toBeVisible();
    expect(screen.queryByText('Searching…')).toBeNull();
    expect(screen.getByTestId('search-spinner')).toBeVisible();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(320);
    });
    expect(screen.queryByTestId('search-spinner')).toBeNull();

    // Act by refining the query while the follow-up request stays pending, and try clicking the stale hit.
    fireEvent.change(query, { target: { value: 'trace history' } });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(190);
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(210);
    });
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(screen.getByText(hit.title)).toBeVisible();
    const staleOption = screen.getByRole('option', { name: /Search findings/ });
    expect(staleOption).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(staleOption);
    expect(onSelect).not.toHaveBeenCalled();
    expect(screen.getByRole('listbox', { name: 'Search results' })).toHaveAttribute(
      'data-updating',
      'true',
    );
    expect(screen.getByText(/Searching…/)).toBeVisible();

    // Act by clearing below 3 characters and typing an unrelated query; prior hits must not reappear.
    fireEvent.change(query, { target: { value: '' } });
    fireEvent.change(query, { target: { value: 'fresh' } });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(190);
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(210);
    });
    expect(screen.queryByText(hit.title)).toBeNull();
    expect(screen.getByRole('status')).toHaveTextContent('Searching…');

    // Act by resolving the fresh query as empty.
    await act(async () => {
      resolveSearch?.(Response.json({ hits: [], mode: 'hybrid' }));
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByText(/No matching passages/)).toBeVisible();
  } finally {
    vi.useRealTimers();
    fetch.mockRestore();
  }
});

// Operators can choose or switch any searchable project directly inside Search, even with no open chat.
it('selects and switches projects inside Search from no-chat state while omitting excluded projects', async () => {
  // Arrange a no-chat Search launch with two searchable projects and one excluded project.
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/projects')) {
      return Response.json([
        { key: 'alpha', name: 'Alpha repo', root_path: '/work/alpha', memory_excluded: false },
        { key: 'beta', name: 'Beta service', root_path: '/work/beta', memory_excluded: false },
        { key: 'secret', name: 'Secret repo', root_path: '/work/secret', memory_excluded: true },
      ]);
    }
    return Response.json({ hits: [], mode: 'hybrid' });
  });
  const latestSearchUrl = () => {
    const call = fetch.mock.calls
      .filter(([input]) => String(input).includes('/memory/search'))
      .at(-1);
    return call ? new URL(String(call[0]), location.origin) : undefined;
  };
  try {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <NavigationHistoryProvider storage={null}>
            <ConfigProvider theme={{ token: { motion: false } }}>
              <GlobalSearchOverlay
                projects={[
                  { key: 'alpha', name: 'Alpha repo', path: '/work/alpha' },
                  { key: 'beta', name: 'Beta service', path: '/work/beta' },
                  {
                    key: 'secret',
                    name: 'Secret repo',
                    path: '/work/secret',
                    memoryExcluded: true,
                  },
                ]}
                onClose={vi.fn()}
                onDiagnostics={vi.fn()}
                onSelect={vi.fn()}
              />
            </ConfigProvider>
          </NavigationHistoryProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    // Assert All projects is active initially, Current chat is disabled, Project is available, and picker is hidden.
    expect(screen.getByRole('button', { name: 'All projects' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(screen.getByRole('button', { name: 'Current chat' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Project' })).toBeEnabled();
    expect(screen.queryByRole('combobox', { name: 'Project scope' })).toBeNull();

    // Act by clicking Project to reveal the picker directly beside it, then selecting Beta service.
    fireEvent.click(screen.getByRole('button', { name: 'Project' }));
    const picker = screen.getByRole('combobox', { name: 'Project scope' });
    fireEvent.mouseDown(picker);
    expect(await screen.findByRole('option', { name: /Alpha repo/ })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: /Secret repo/ })).toBeNull();
    fireEvent.click(screen.getByRole('option', { name: /Beta service/ }));

    // Assert choosing a project keeps Project active.
    expect(screen.getByRole('button', { name: 'Project' })).toHaveAttribute('aria-pressed', 'true');

    // Act by entering a search query for the chosen project.
    fireEvent.change(screen.getByRole('textbox', { name: 'Search query' }), {
      target: { value: 'trace' },
    });

    // Assert the request queries that project with Messages selected by default.
    await waitFor(() => {
      const url = latestSearchUrl();
      expect(url?.searchParams.get('scope')).toBe('project');
      expect(url?.searchParams.get('project_key')).toBe('beta');
      expect(url?.searchParams.getAll('block_kind')).toEqual(['conversation']);
    });

    // Act by switching to All projects.
    fireEvent.click(screen.getByRole('button', { name: 'All projects' }));

    // Assert the project picker hides and the request switches to all scope.
    expect(screen.queryByRole('combobox', { name: 'Project scope' })).toBeNull();
    await waitFor(() => {
      expect(latestSearchUrl()?.searchParams.get('scope')).toBe('all');
    });

    // Act by switching back to Project.
    fireEvent.click(screen.getByRole('button', { name: 'Project' }));

    // Assert the picker reappears with the prior project preserved.
    expect(screen.getByRole('combobox', { name: 'Project scope' })).toBeInTheDocument();
    await waitFor(() => {
      const url = latestSearchUrl();
      expect(url?.searchParams.get('scope')).toBe('project');
      expect(url?.searchParams.get('project_key')).toBe('beta');
    });
  } finally {
    fetch.mockRestore();
  }
});

// Content category chips default to Messages, allow multi-select combinations, protect the last chip, and support 24h filtering.
it('supports multi-select content chips, Last 24h period, and Search all content / Any time empty recovery', async () => {
  // Arrange empty results so recovery actions appear alongside filter chips.
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/projects')) {
      return Response.json([
        { key: 'p', name: 'Repo', root_path: '/work/repo', memory_excluded: false },
      ]);
    }
    return Response.json({ hits: [], mode: 'hybrid' });
  });
  const latestSearchUrl = () => {
    const call = fetch.mock.calls
      .filter(([input]) => String(input).includes('/memory/search'))
      .at(-1);
    return call ? new URL(String(call[0]), location.origin) : undefined;
  };
  try {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <NavigationHistoryProvider storage={null}>
            <ConfigProvider theme={{ token: { motion: false } }}>
              <GlobalSearchOverlay
                taskId="orch-1"
                currentProject={{ key: 'p', name: 'Repo', path: '/work/repo' }}
                projects={[{ key: 'p', name: 'Repo', path: '/work/repo' }]}
                onClose={vi.fn()}
                onDiagnostics={vi.fn()}
                onSelect={vi.fn()}
              />
            </ConfigProvider>
          </NavigationHistoryProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    // Assert Messages is the sole active default chip.
    const messagesChip = screen.getByRole('button', { name: 'Messages' });
    const thinkingChip = screen.getByRole('button', { name: 'Thinking' });
    const toolCallsChip = screen.getByRole('button', { name: 'Tool calls' });
    const toolOutputChip = screen.getByRole('button', { name: 'Tool output' });
    expect(messagesChip).toHaveAttribute('aria-pressed', 'true');
    expect(thinkingChip).toHaveAttribute('aria-pressed', 'false');
    expect(toolCallsChip).toHaveAttribute('aria-pressed', 'false');
    expect(toolOutputChip).toHaveAttribute('aria-pressed', 'false');

    // Act by attempting to deselect the sole active Messages chip.
    fireEvent.click(messagesChip);

    // Assert the sole active chip remains selected.
    expect(messagesChip).toHaveAttribute('aria-pressed', 'true');

    // Act by enabling Tool output, selecting Last 24h, and running a query.
    fireEvent.click(toolOutputChip);
    fireEvent.change(screen.getByRole('combobox', { name: 'Time range' }), {
      target: { value: '1d' },
    });
    fireEvent.change(screen.getByRole('textbox', { name: 'Search query' }), {
      target: { value: 'trace' },
    });

    // Assert repeated block_kind values, 1d period, and both widening recovery buttons appear.
    await screen.findByRole('button', { name: 'Search all content' });
    expect(screen.getByRole('button', { name: 'Any time' })).toBeInTheDocument();
    const mixed = latestSearchUrl();
    expect(mixed?.searchParams.getAll('block_kind')).toEqual(['conversation', 'tool_output']);
    expect(mixed?.searchParams.get('period')).toBe('1d');

    // Act by clicking Search all content, waiting for the widened empty state, then clicking Any time.
    fireEvent.click(screen.getByRole('button', { name: 'Search all content' }));
    const anyTimeRecovery = await screen.findByRole('button', { name: 'Any time' });
    expect(screen.queryByRole('button', { name: 'Search all content' })).toBeNull();
    fireEvent.click(anyTimeRecovery);

    // Assert all four categories activate, period resets to all, and both recovery buttons disappear.
    await waitFor(() => {
      const widened = latestSearchUrl();
      expect(widened?.searchParams.getAll('block_kind')).toEqual([
        'conversation',
        'thinking',
        'tool_call',
        'tool_output',
      ]);
      expect(widened?.searchParams.get('period')).toBe('all');
    });
    expect(screen.queryByRole('button', { name: 'Search all content' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Any time' })).toBeNull();
  } finally {
    fetch.mockRestore();
  }
});

// Current task project metadata stays visible with disjoint sidebar rows, live exclusions override stale rows, and registry errors retry cleanly.
it('preserves current project label, honors live exclusion updates, and retries failed project registry loads', async () => {
  // Arrange a current project absent from sidebar rows, a first failing /projects load, and a second load excluding that project.
  let projectCalls = 0;
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/projects')) {
      projectCalls++;
      if (projectCalls === 1) {
        return Response.json({ error: 'registry unavailable' }, { status: 403 });
      }
      return Response.json([
        {
          key: 'active-repo',
          name: 'Active repo',
          root_path: '/work/active',
          memory_excluded: true,
        },
        { key: 'other-repo', name: 'Other repo', root_path: '/work/other', memory_excluded: false },
      ]);
    }
    return Response.json({ hits: [], mode: 'hybrid' });
  });
  try {
    render(
      <QueryClientProvider
        client={new QueryClient({ defaultOptions: { queries: { retry: retryRead } } })}
      >
        <MemoryRouter>
          <NavigationHistoryProvider storage={null}>
            <ConfigProvider theme={{ token: { motion: false } }}>
              <GlobalSearchOverlay
                taskId="orch-1"
                currentProject={{ key: 'active-repo', name: 'Active repo', path: '/work/active' }}
                projects={[{ key: 'other-repo', name: 'Other repo', path: '/work/other' }]}
                onClose={vi.fn()}
                onDiagnostics={vi.fn()}
                onSelect={vi.fn()}
              />
            </ConfigProvider>
          </NavigationHistoryProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    // Assert the current project's label renders immediately even though it is absent from sidebar projects.
    expect(screen.getByText('Active repo')).toBeInTheDocument();

    // Act by opening the picker when /projects fails.
    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Project scope' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('registry unavailable');

    // Act by clicking Retry so the updated registry excludes active-repo.
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());

    // Assert the newly excluded project is removed from choices and cleared from active selection.
    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Project scope' }));
    expect(await screen.findByRole('option', { name: /Other repo/ })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: /Active repo/ })).toBeNull();
  } finally {
    fetch.mockRestore();
  }
});

// Active global project groups default global search to Groups scope, support local All override, and fall back safely when pruned.
it('defaults global search to active Groups scope, preserves Project menu default, and falls back when groups clear', async () => {
  // Arrange a stub search transport that records scope and group query parameters.
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/memory/search')) {
      const scope = url.searchParams.get('scope');
      const groups = url.searchParams.getAll('group');
      if (scope === 'groups' && groups.includes('grp_work')) {
        return Response.json({
          mode: 'full_text',
          hits: [
            {
              id: 'hit-work',
              task_id: 'orch-work',
              project_key: 'proj-work',
              project_name: 'Work API',
              title: 'Auth rollout',
              block_kind: 'assistant_answer',
              created_at: '2026-04-12T08:00:00Z',
              archived: false,
              cursor: 5,
              snippet: 'Rollout plan for auth tokens',
              match_ranges: [{ start: 16, end: 20 }],
              memory_ref: 'mref_work1',
            },
          ],
          excluded_projects_omitted: false,
        });
      }
      return Response.json({ mode: 'full_text', hits: [], excluded_projects_omitted: false });
    }
    return Response.json([]);
  });
  try {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const renderOverlay = (
      activeGroups: string[],
      groupScopeLabel: string,
      fullGroupScopeLabel: string,
      initialProject?: { key: string; name: string },
    ) => (
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <NavigationHistoryProvider storage={null}>
            <ConfigProvider theme={{ token: { motion: false } }}>
              <App>
                <GlobalSearchOverlay
                  taskId="orch-1"
                  currentProject={{ key: 'proj-work', name: 'Work API' }}
                  initialProject={initialProject}
                  activeGroups={activeGroups}
                  groupScopeLabel={groupScopeLabel}
                  fullGroupScopeLabel={fullGroupScopeLabel}
                  onClose={vi.fn()}
                  onDiagnostics={vi.fn()}
                  onSelect={vi.fn()}
                />
              </App>
            </ConfigProvider>
          </NavigationHistoryProvider>
        </MemoryRouter>
      </QueryClientProvider>
    );

    // Act: mount global search with an active TopBar group scope and execute a query.
    const { rerender, unmount } = render(renderOverlay(['grp_work'], 'Work', 'Work'));
    const groupsChip = screen.getByRole('button', { name: 'Groups: Work' });
    expect(groupsChip).toHaveAttribute('aria-pressed', 'true');
    const searchInput = screen.getByRole('textbox', { name: 'Search query' });
    fireEvent.change(searchInput, { target: { value: 'auth' } });
    fireEvent.keyDown(searchInput, { key: 'Enter' });

    // Assert the request targets scope=groups with the active group token and renders the project badge.
    expect(await screen.findByText('Auth rollout')).toBeInTheDocument();
    expect(screen.getByText('Work API')).toBeInTheDocument();
    expect(
      fetch.mock.calls.some(([input]) => {
        const url = new URL(String(input), location.origin);
        return (
          url.pathname.endsWith('/memory/search') &&
          url.searchParams.get('scope') === 'groups' &&
          url.searchParams.getAll('group').join(',') === 'grp_work'
        );
      }),
    ).toBe(true);

    // Act: prune activeGroups to empty while still on Groups scope.
    rerender(renderOverlay([], 'All groups', 'All groups'));

    // Assert the Groups chip disappears and effectiveScope falls back to All projects without sending scope=groups.
    expect(screen.queryByRole('button', { name: /^Groups:/ })).toBeNull();
    expect(screen.getByRole('button', { name: 'All projects' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    await waitFor(() =>
      expect(
        fetch.mock.calls.some(([input]) => {
          const url = new URL(String(input), location.origin);
          return (
            url.pathname.endsWith('/memory/search') &&
            url.searchParams.get('scope') === 'all' &&
            url.searchParams.getAll('group').length === 0
          );
        }),
      ).toBe(true),
    );
    unmount();

    // Act: open from a specific project menu while global groups are active.
    render(renderOverlay(['grp_work'], 'Work', 'Work', { key: 'proj-work', name: 'Work API' }));

    // Assert Project scope remains the default when an explicit initialProject is supplied.
    expect(screen.getByRole('button', { name: 'Project' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: 'Groups: Work' })).toHaveAttribute(
      'aria-pressed',
      'false',
    );
  } finally {
    fetch.mockRestore();
  }
});
