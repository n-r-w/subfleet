import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { Link, MemoryRouter, Route, Routes } from 'react-router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ProjectSessionsResponse, ProjectsResponse } from '../api/types';
import { formatTimestamp } from '../utils/format';
import { MonitorShell } from './MonitorShell';

class StubEventSource {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  static instances: StubEventSource[] = [];

  readonly url: string;
  readyState = StubEventSource.CONNECTING;
  onopen: ((ev: Event) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;
  private listeners = new Map<string, Set<(ev: MessageEvent<string>) => void>>();

  constructor(url: string) {
    this.url = url;
    StubEventSource.instances.push(this);
  }

  addEventListener(type: string, listener: EventListenerOrEventListenerObject): void {
    const fn =
      typeof listener === 'function'
        ? (listener as (ev: MessageEvent<string>) => void)
        : (ev: MessageEvent<string>) => listener.handleEvent(ev);
    let set = this.listeners.get(type);
    if (!set) {
      set = new Set();
      this.listeners.set(type, set);
    }
    set.add(fn);
  }

  removeEventListener(type: string, listener: EventListenerOrEventListenerObject): void {
    const set = this.listeners.get(type);
    if (set && typeof listener === 'function') {
      set.delete(listener as (ev: MessageEvent<string>) => void);
    }
  }

  close(): void {
    this.readyState = StubEventSource.CLOSED;
  }

  emitOpen(): void {
    this.readyState = StubEventSource.OPEN;
    this.onopen?.(new Event('open'));
  }

  emitError(): void {
    this.readyState = StubEventSource.CONNECTING;
    this.onerror?.(new Event('error'));
  }

  emitEvent(name: string, payload: unknown): void {
    const event = new MessageEvent<string>(name, { data: JSON.stringify(payload) });
    for (const fn of this.listeners.get(name) ?? []) {
      fn(event);
    }
  }
}

const PRIOR_DAY_ISO = '2026-12-10T14:22:05Z';

const ALPHA_PROJECT = {
  key: 'p_alpha',
  name: 'alpha-repo',
  path: '/work/alpha-repo',
  kind: 'git' as const,
  total_count: 1,
  active_count: 1,
  error_count: 0,
  fault_count: 0,
  latest_activity_at: PRIOR_DAY_ISO,
};

const SAMPLE_PROJECTS: ProjectsResponse = {
  web_mode: 'local',
  web_addr: '127.0.0.1:7337',
  projects: [ALPHA_PROJECT],
};

const SAMPLE_SESSIONS: ProjectSessionsResponse = {
  project: ALPHA_PROJECT,
  summary: { total: 1, active: 1, errored: 0, faulted: 0 },
  available_roles: ['coder'],
  sessions: [
    {
      id: 'sf-cached-1',
      local_id: 'sf-cached-1',
      orchestrator_id: 'orch-alpha',
      root_orchestrator_id: 'orch-alpha',
      agent: 'coder',
      initiator: 'orchestrator',
      cwd: '/work/alpha-repo',
      physical_cwd: '/work/alpha-repo',
      status: 'running',
      description: 'Cached task description',
      has_write_fault: false,
      created_at: PRIOR_DAY_ISO,
      updated_at: PRIOR_DAY_ISO,
      latest_activity_at: PRIOR_DAY_ISO,
    },
  ],
  total_matching: 1,
  total_groups: 1,
  has_more: false,
};

describe('MonitorShell cached data preservation and timestamps', () => {
  const originalEventSource = globalThis.EventSource;
  const originalFetch = globalThis.fetch;

  beforeEach(() => {
    StubEventSource.instances = [];
    Object.defineProperty(globalThis, 'EventSource', {
      configurable: true,
      writable: true,
      value: StubEventSource,
    });
  });

  afterEach(() => {
    Object.defineProperty(globalThis, 'EventSource', {
      configurable: true,
      writable: true,
      value: originalEventSource,
    });
    globalThis.fetch = originalFetch;
    vi.restoreAllMocks();
  });

  function availableResponse(url: string) {
    const tokens = new URL(url, location.origin).searchParams.getAll('token');
    return Response.json(tokens.filter((token) => token !== 'missing'));
  }

  function renderSession() {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, retryDelay: 0 } },
    });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={['/projects/p_alpha/sessions/sf-cached-1']}>
          <Link to="/projects/p_alpha/sessions/other">switch session</Link>
          <Link to="/projects/p_alpha/sessions/sf-cached-1">return to session</Link>
          <Routes>
            <Route
              path="/projects/:projectKey/sessions/:sessionId"
              element={<MonitorShell themeMode="dark" onToggleTheme={vi.fn()} />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    return client;
  }

  const original = {
    index: 1,
    kind: 'answer',
    text: '[src](src.go#L2)',
    created_at: PRIOR_DAY_ISO,
    hidden: false,
    turn_number: 1,
    status: 'info',
  };
  const entry = (token: string) => ({
    ...original,
    file_links: [{ raw_target: 'src.go#L2', line_start: 2, token }],
  });
  const snapshot = {
    session: { ...SAMPLE_SESSIONS.sessions[0], last_event_seq: 1 },
    project_key: 'p_alpha',
    entries: [],
    last_event_seq: 1,
    subagent_roles: {},
  };

  it('shows text before availability arrives and checks only new tokens on live updates', async () => {
    // Arrange two references to the same file and an unavailable path.
    const { pending, resolveRefresh } = pendingRefresh();
    const batches: string[][] = [];
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/projects')) return Response.json(SAMPLE_PROJECTS);
      if (url.includes('/projects/p_alpha/sessions')) return Response.json(SAMPLE_SESSIONS);
      if (url.includes('/file-availability?')) {
        batches.push(new URL(url, location.origin).searchParams.getAll('token'));
        return batches.length === 1 ? pending : Response.json(batches.at(-1));
      }
      return Response.json({
        ...snapshot,
        entries: [
          {
            ...entry('src'),
            kind: 'prompt',
            text: 'src.go#L2 src.go missing.md',
            file_links: [
              ...entry('src').file_links,
              { raw_target: 'src.go', token: 'src' },
              { raw_target: 'missing.md', token: 'missing' },
            ],
          },
        ],
      });
    });

    // Act before the host responds.
    renderSession();
    fireEvent.click(await screen.findByRole('button', { name: /Expand all/ }));
    const scroll = await screen.findByTestId('transcript-scroll-container');
    // Assert the prompt is readable, but no link is active.
    expect(scroll).toHaveTextContent('src.go#L2 src.go missing.md');
    expect(scroll.querySelector('a[href]')).toBeNull();

    // Act and assert both aliases activate together without activating the missing file.
    resolveRefresh(Response.json(['src']));
    await waitFor(() => expect(scroll.querySelectorAll('a[href]')).toHaveLength(2));
    expect(scroll).toHaveTextContent('missing.md');
    act(() =>
      StubEventSource.instances.at(-1)?.emitEvent('transcript_patches', {
        seq: 2,
        patches: [{ op: 'append', entry: { ...entry('new'), index: 2 } }],
      }),
    );
    await waitFor(() => expect(batches).toEqual([['src', 'missing'], ['new']]));

    // Act when an answer mentions the previously missing file after creating it.
    act(() =>
      StubEventSource.instances.at(-1)?.emitEvent('transcript_patches', {
        seq: 3,
        patches: [
          {
            op: 'append',
            entry: {
              ...entry('missing'),
              index: 3,
              text: '[created](missing.md)',
              file_links: [{ raw_target: 'missing.md', token: 'missing' }],
            },
          },
        ],
      }),
    );
    // Assert the original prompt also gets a working link.
    expect(await screen.findByRole('link', { name: 'missing.md' })).toHaveAttribute(
      'href',
      '/files/missing',
    );
    expect(batches.at(-1)).toEqual(['missing']);
  });

  it.each([503, 404])(
    'handles a %i detail refresh after the session stream reconnects',
    async (status) => {
      // Arrange an initial snapshot and a failure on every subsequent detail request.
      let requests = 0;
      globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith('/projects')) return Response.json(SAMPLE_PROJECTS);
        if (url.includes('/projects/p_alpha/sessions')) return Response.json(SAMPLE_SESSIONS);
        if (url.includes('/file-availability?')) return availableResponse(url);
        if (++requests === 1) return Response.json(snapshot);
        return Response.json({ error: 'refresh failed' }, { status });
      });
      const client = renderSession();
      await waitFor(() =>
        expect(StubEventSource.instances.at(-1)?.url).toContain('session=sf-cached-1'),
      );

      // Act by reconnecting and letting detail retries finish.
      const stream = StubEventSource.instances.at(-1);
      act(() => {
        stream?.emitError();
        stream?.emitOpen();
      });
      await waitFor(() =>
        expect(client.getQueryState(['sessionDetail', 'sf-cached-1'])?.status).toBe('error'),
      );

      // Assert only a missing session detaches from its transcript stream.
      if (status === 404) {
        expect(await screen.findByText('refresh failed')).toBeInTheDocument();
        expect(StubEventSource.instances.at(-1)?.url).not.toContain('session=');
        return;
      }
      expect(StubEventSource.instances.at(-1)?.url).toContain('session=sf-cached-1');
      act(() =>
        stream?.emitEvent('transcript_patches', {
          seq: 2,
          patches: [{ op: 'append', entry: entry('live') }],
        }),
      );
      fireEvent.click(await screen.findByRole('button', { name: /Expand all/ }));
      expect(await screen.findByRole('link', { name: 'src' })).toHaveAttribute(
        'href',
        '/files/live#L2',
      );
    },
  );

  function pendingRefresh() {
    let resolveRefresh: (r: Response) => void = () => {};
    const pending = new Promise<Response>((resolve) => {
      resolveRefresh = resolve;
    });
    return { pending, resolveRefresh };
  }

  it('renews native file links on cached session re-entry without a disconnect or drawer click', async () => {
    // Arrange two sessions; only the first has a link.
    let requests = 0;
    const { pending, resolveRefresh } = pendingRefresh();
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/file-availability?')) return availableResponse(url);
      if (url.endsWith('/projects')) return Response.json(SAMPLE_PROJECTS);
      if (url.includes('/projects/p_alpha/sessions')) return Response.json(SAMPLE_SESSIONS);
      if (url.endsWith('/other'))
        return Response.json({ ...snapshot, session: { ...snapshot.session, id: 'other' } });
      if (++requests === 1) return Response.json({ ...snapshot, entries: [entry('old')] });
      return pending;
    });
    renderSession();
    fireEvent.click(await screen.findByRole('button', { name: /Expand all/ }));
    expect(await screen.findByRole('link', { name: 'src' })).toHaveAttribute(
      'href',
      '/files/old#L2',
    );
    expect(requests).toBe(1);

    // Act by switching away and back with a pending grant refresh.
    fireEvent.click(screen.getByText('switch session'));
    await waitFor(() => expect(StubEventSource.instances.at(-1)?.url).toContain('session=other'));
    fireEvent.click(screen.getByText('return to session'));
    fireEvent.click(await screen.findByRole('button', { name: /Expand all/ }));

    // Assert the cached answer stays visible and its native anchor is renewed in place.
    expect(await screen.findByRole('link', { name: 'src' })).toHaveAttribute(
      'href',
      '/files/old#L2',
    );
    resolveRefresh(Response.json({ ...snapshot, entries: [entry('fresh')] }));
    await waitFor(() =>
      expect(screen.getByRole('link', { name: 'src' })).toHaveAttribute('href', '/files/fresh#L2'),
    );
    expect(requests).toBe(2);
  });

  it('navigates within the Drawer and backs out of nested files and expired grants', async () => {
    const root = {
      ...original,
      text: '[report](report.md) [absent](/files/missing.md)',
      file_links: [
        { raw_target: 'report.md', token: 'root' },
        { raw_target: '/files/missing.md', token: 'missing' },
      ],
    };
    const file = {
      session_id: 'sf-cached-1',
      size: 12,
      preview_kind: 'markdown',
      media_type: 'text/markdown',
    };
    let snapshots = 0;
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/file-availability?')) return availableResponse(url);
      if (url.endsWith('/projects')) return Response.json(SAMPLE_PROJECTS);
      if (url.includes('/projects/p_alpha/sessions')) return Response.json(SAMPLE_SESSIONS);
      if (url.includes('/api/v1/sessions/')) {
        snapshots++;
        return Response.json({ ...snapshot, entries: [root] });
      }
      if (url.endsWith('/root'))
        return Response.json({
          ...file,
          token: 'root',
          name: 'report.md',
          path: '/report.md',
          text: '`next.md` <img src="a.png" alt="local">',
          file_links: [
            { raw_target: 'next.md', token: 'next' },
            { raw_target: 'a.png', token: 'img' },
          ],
        });
      if (url.endsWith('/next'))
        return Response.json({
          ...file,
          token: 'next',
          name: 'next.md',
          path: '/next.md',
          text: '[gone](gone.md)',
          file_links: [{ raw_target: 'gone.md', token: 'gone' }],
        });
      return Response.json({ code: 'grant_invalid', error: 'expired' }, { status: 404 });
    });
    renderSession();
    const scroll = await screen.findByTestId('transcript-scroll-container');
    fireEvent.click(await screen.findByRole('button', { name: /Expand all/ }));
    const report = await screen.findByRole('link', { name: 'report' });
    expect(screen.getByText('absent')).not.toHaveAttribute('href');
    scroll.scrollTop = 90;
    fireEvent.click(report);
    const drawer = within(await screen.findByRole('dialog'));
    await drawer.findByRole('link', { name: 'next.md' });
    expect(await drawer.findByAltText('local')).toHaveAttribute(
      'src',
      '/api/v1/web/files/img/content',
    );
    expect(drawer.queryByRole('button', { name: 'Back' })).toBeNull();
    fireEvent.click(drawer.getByText('next.md'));
    fireEvent.click(await drawer.findByRole('link', { name: 'gone' }));
    expect(await drawer.findByRole('alert')).toHaveAttribute('data-code', 'grant_invalid');
    expect(snapshots).toBe(1);
    fireEvent.click(drawer.getByRole('button', { name: 'Back' }));
    expect(await drawer.findByRole('link', { name: 'gone' })).toBeInTheDocument();
    fireEvent.click(drawer.getByRole('button', { name: 'Back' }));
    expect(await drawer.findByRole('link', { name: 'next.md' })).toBeInTheDocument();
    expect(drawer.queryByRole('button', { name: 'Back' })).toBeNull();
    expect(scroll.scrollTop).toBe(90);
    expect(report).toBeInTheDocument();
  });

  it('resumes a Drawer download once with the renewed grant after a failed probe', async () => {
    // Arrange a valid file whose grant expires while the Drawer is open.
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    const requests: string[] = [];
    const file = {
      name: 'src.go',
      path: '/src.go',
      size: 10,
      preview_kind: 'text',
      text: 'package main',
    };
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.includes('/file-availability?')) return availableResponse(url);
      if (url.endsWith('/projects')) return Response.json(SAMPLE_PROJECTS);
      if (url.includes('/projects/p_alpha/sessions')) return Response.json(SAMPLE_SESSIONS);
      if (url.endsWith('/sessions/sf-cached-1') && !requests.length)
        return Response.json({ ...snapshot, entries: [entry('old')] });
      requests.push(`${init?.method ?? 'GET'} ${url}`);
      if (init?.method === 'HEAD') return new Response(null, { status: 404 });
      if (url.endsWith('/sessions/sf-cached-1'))
        return Response.json({ ...snapshot, entries: [entry('new')] });
      if (url.endsWith('/new')) return Response.json({ ...file, token: 'new' });
      if (requests.length === 1) return Response.json({ ...file, token: 'old' });
      return Response.json({ code: 'grant_invalid', error: 'expired grant' }, { status: 404 });
    });
    renderSession();
    fireEvent.click(await screen.findByRole('button', { name: /Expand all/ }));
    fireEvent.click(await screen.findByRole('link', { name: 'src' }));
    const dialog = await screen.findByRole('dialog');

    // Act with a single Download click.
    fireEvent.click(await within(dialog).findByRole('link', { name: 'Download' }));

    // Assert one native handoff after reinspection, without another probe.
    const url = '/api/v1/web/files/new/content?download=true';
    await waitFor(() =>
      expect(within(dialog).getByRole('link', { name: 'Download' })).toHaveAttribute('href', url),
    );
    expect(requests).toEqual([
      'GET /api/v1/web/files/old',
      'HEAD /api/v1/web/files/old/content?download=true',
      'GET /api/v1/web/files/old',
      'GET /api/v1/sessions/sf-cached-1',
      'GET /api/v1/web/files/new',
    ]);
    expect(click).toHaveBeenCalledTimes(1);
    expect(click.mock.instances[0]).toHaveAttribute('href', url);
    expect(click.mock.instances[0]).toHaveAttribute('download');
  });

  it.each(['success', 'grant_invalid', 'internal_error'])(
    'recovers a live grant once without losing scroll or expansion (retry result: %s)',
    async (result) => {
      const success = result === 'success';
      const { pending, resolveRefresh } = pendingRefresh();
      const requests: string[] = [];
      globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.includes('/file-availability?')) return availableResponse(url);
        requests.push(url);
        if (url === '/api/v1/projects') return Response.json(SAMPLE_PROJECTS);
        if (url.includes('/projects/p_alpha/sessions')) return Response.json(SAMPLE_SESSIONS);
        if (url.includes('/api/v1/sessions/'))
          return requests.indexOf(url) === requests.length - 1 ? Response.json(snapshot) : pending;
        if (result === 'internal_error' && url.endsWith('/fresh'))
          return Response.json({ code: result, error: 'read failure' }, { status: 500 });
        if (success && url.endsWith('/fresh'))
          return Response.json({
            token: 'fresh',
            session_id: 'sf-cached-1',
            name: 'src.go',
            path: '/src.go',
            size: 10,
            preview_kind: 'text',
            language: 'go',
            text: 'package main\n// value',
          });
        return Response.json({ code: 'grant_invalid', error: 'expired grant' }, { status: 404 });
      });
      renderSession();
      const scroll = await screen.findByTestId('transcript-scroll-container');
      await waitFor(() =>
        expect(StubEventSource.instances.at(-1)?.url).toContain('session=sf-cached-1'),
      );
      act(() =>
        StubEventSource.instances.at(-1)?.emitEvent('transcript_patches', {
          seq: 2,
          patches: [{ op: 'append', entry: entry('old') }],
        }),
      );
      fireEvent.click(await screen.findByRole('button', { name: /Expand all/ }));
      Object.defineProperties(scroll, {
        scrollHeight: { value: 1200 },
        clientHeight: { value: 300 },
      });
      scroll.scrollTop = 115;
      fireEvent.scroll(scroll);
      fireEvent.click(await screen.findByRole('link', { name: 'src' }));
      const dialog = await screen.findByRole('dialog');
      await waitFor(() =>
        expect(requests.filter((u) => u.endsWith('/sessions/sf-cached-1'))).toHaveLength(2),
      );
      expect(within(dialog).queryByRole('alert')).toBeNull();
      expect(dialog.querySelector('.ant-spin')).not.toBeNull();
      resolveRefresh(Response.json({ ...snapshot, entries: [entry('fresh')] }));
      if (success) {
        const rows = await within(dialog).findAllByRole('row');
        expect(rows[1]).toHaveClass('sf-line-target');
        expect(within(dialog).getByRole('link', { name: 'Download' })).toHaveAttribute(
          'href',
          '/api/v1/web/files/fresh/content?download=true',
        );
        fireEvent.click(within(dialog).getByRole('button', { name: 'Close' }));
      } else {
        expect(await within(dialog).findByRole('alert')).toHaveAttribute('data-code', result);
      }
      expect(requests.filter((u) => u.includes('/web/files/'))).toEqual([
        '/api/v1/web/files/old',
        '/api/v1/web/files/fresh',
      ]);
      expect(requests.filter((u) => u.endsWith('/sessions/sf-cached-1'))).toHaveLength(2);
      expect(scroll.scrollTop).toBe(115);
      await waitFor(() =>
        expect(scroll.querySelector('a')).toHaveAttribute('href', '/files/fresh#L2'),
      );
      if (!success) fireEvent.click(screen.getByText('switch session'));
      await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    },
  );

  // Verifies Finding #5 and Finding #8: cached Projects and Sessions panes stay visible when background refreshes fail during disconnect, and timestamps include full-timestamp tooltips.
  it('retains cached Projects and Sessions lists when background refreshes fail and exposes full timestamp tooltips', async () => {
    let failRequests = false;
    globalThis.fetch = vi.fn((input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input.toString();
      if (failRequests) {
        return Promise.reject(new TypeError('Failed to fetch'));
      }
      if (url.endsWith('/api/v1/projects')) {
        return Promise.resolve(
          new Response(JSON.stringify(SAMPLE_PROJECTS), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.includes('/api/v1/projects/p_alpha/sessions')) {
        return Promise.resolve(
          new Response(JSON.stringify(SAMPLE_SESSIONS), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      return Promise.resolve(new Response('not found', { status: 404 }));
    }) as typeof fetch;

    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });

    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={['/projects/p_alpha']}>
          <Routes>
            <Route
              path="/projects/:projectKey"
              element={<MonitorShell themeMode="dark" onToggleTheme={vi.fn()} />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    // Arrange wait for initial Projects and Sessions lists to render.
    await waitFor(() => {
      expect(screen.getByText('alpha-repo')).toBeInTheDocument();
      expect(screen.getByText('orch-alpha')).toBeInTheDocument();
    });

    // Assert timestamp spans attach full formatted timestamp tooltips (Finding #8).
    const expectedTooltip = formatTimestamp(PRIOR_DAY_ISO);
    const timeNodes = screen.getAllByTitle(expectedTooltip);
    expect(timeNodes.length).toBeGreaterThanOrEqual(2);

    // Act simulate daemon disconnect followed by failed background refreshes on both lists.
    failRequests = true;
    act(() => {
      StubEventSource.instances[0]?.emitOpen();
      StubEventSource.instances[0]?.emitEvent('fleet_changed', { rev: 2 });
      StubEventSource.instances[0]?.emitError();
    });

    await waitFor(() => {
      expect(queryClient.getQueryState(['projects'])?.status).toBe('error');
    });

    // Assert cached project and session group rows remain rendered instead of being replaced by error alerts.
    expect(screen.getByText('alpha-repo')).toBeInTheDocument();
    expect(screen.getByText('orch-alpha')).toBeInTheDocument();
    expect(screen.queryByText('Failed to load projects')).not.toBeInTheDocument();
    expect(screen.queryByText('Failed to load sessions')).not.toBeInTheDocument();
  });
});
