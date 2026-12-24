import 'fake-indexeddb/auto';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import {
  createMemoryRouter,
  Link,
  MemoryRouter,
  Route,
  RouterProvider,
  Routes,
} from 'react-router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { WebSessionSummary } from '../api/types';
import {
  browse,
  detail,
  PRIOR_DAY_ISO,
  page,
  StubEventSource,
  task,
  wheelEarlier,
} from '../test/shell';
import { transcriptHistory } from '../test/transcript';
import { MeasuredStream } from '../test/virtual';
import { formatFullDateTime } from '../utils/time';
import { MonitorShell } from './shell/MonitorShell';
import { FeedbackProvider } from './ui/FeedbackProvider';

const SAMPLE_SESSIONS: WebSessionSummary[] = [
  {
    id: 'sf-cached-1',
    transcript_cursor: 0,
    local_id: 'sf-cached-1',
    orchestrator_id: 'orch-alpha',
    root_orchestrator_id: 'orch-alpha',
    agent: 'coder',
    initiator: 'orchestrator',
    cwd: '/work/alpha-repo',
    physical_cwd: '/work/alpha-repo',
    status: 'running',
    description: 'Cached task description',
    waiting: false,
    has_write_fault: false,
    created_at: PRIOR_DAY_ISO,
    updated_at: PRIOR_DAY_ISO,
    latest_activity_at: PRIOR_DAY_ISO,
  },
];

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
    // Unmount mounted trees before restoring EventSource and fetch globals.
    cleanup();
    Object.defineProperty(globalThis, 'EventSource', {
      configurable: true,
      writable: true,
      value: originalEventSource,
    });
    globalThis.fetch = originalFetch;
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  // Closing Chats pauses its clock without unmounting the list.
  it('resamples a live chat immediately when the Chats panel reopens', async () => {
    // Arrange a live chat with a clock close to the next duration boundary.
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
    try {
      vi.setSystemTime(new Date(Date.parse(PRIOR_DAY_ISO) + 58000));
      const live = { ...task, waiting: true };
      globalThis.fetch = vi.fn(async (input) =>
        Response.json(
          String(input).endsWith('/outcomes')
            ? { outcomes: [] }
            : { ...page, tasks: [{ group_key: 'feed', task: live }] },
        ),
      );
      const { container } = browse('/');
      await screen.findByText('Plan migration');
      const timing = () => container.querySelector('.sf-card-time');
      const toggle = screen.getByRole('button', { name: 'Chats' });
      expect(timing()).toHaveTextContent('58s');
      // Act by hiding Chats and advancing the clock.
      fireEvent.click(toggle);
      act(() => vi.advanceTimersByTime(70000));
      expect(timing()).toHaveTextContent('58s');
      fireEvent.click(toggle);
      // Assert reopening updates the duration before any interval callback.
      expect(timing()).toHaveTextContent('2m');
    } finally {
      vi.useRealTimers();
    }
  });

  function availableResponse(url: string) {
    const tokens = new URL(url, location.origin).searchParams.getAll('token');
    return Response.json(tokens.filter((token) => token !== 'missing'));
  }

  function renderSession(path = '/sessions/sf-cached-1') {
    const fetch = globalThis.fetch;
    globalThis.fetch = async (input, init) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes: [] });
      if (url.includes('/web/tasks/'))
        return Response.json({ ...detail, sessions: SAMPLE_SESSIONS });
      if (url.includes('/web/tasks?')) return Response.json(page);
      return fetch(input, init);
    };
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, retryDelay: 0 } },
    });
    render(
      <QueryClientProvider client={client}>
        <FeedbackProvider>
          <MeasuredStream>
            <MemoryRouter initialEntries={[path]}>
              <Link to="/sessions/other">switch session</Link>
              <Link to="/sessions/sf-cached-1">return to session</Link>
              <Routes>
                <Route
                  path="/sessions/:sessionId"
                  element={<MonitorShell themeMode="dark" onToggleTheme={vi.fn()} />}
                />
              </Routes>
            </MemoryRouter>
          </MeasuredStream>
        </FeedbackProvider>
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
    cursor: detail.cursor,
    session: { ...SAMPLE_SESSIONS[0], last_event_seq: 1 },
    project_key: 'p_alpha',
    history: [],
    has_before: false,
    has_after: false,
    last_event_seq: 1,
    subagent_roles: {},
  };

  // Group membership is local to each session and discarded on confirmed deletion.
  it('restores a session group after a view switch but not after its session is deleted', async () => {
    // Arrange two session views with overlapping numeric member keys.
    const grouped = [
      { ...original, index: 1, kind: 'thinking', text: 'First fixture thought' },
      { ...original, index: 2, kind: 'thinking', text: 'Second fixture thought' },
    ];
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (!url.includes('/sessions/')) return Response.json(page);
      const id = url.includes('/sessions/other') ? 'other' : 'sf-cached-1';
      return Response.json({
        ...snapshot,
        session: { ...snapshot.session, id },
        history: transcriptHistory(grouped),
      });
    });
    renderSession();
    const group = () => screen.findByRole('button', { name: /2 thoughts/ });
    fireEvent.click(await group());
    expect(await group()).toHaveAttribute('aria-expanded', 'true');

    // Act by switching sessions and returning while the first is still present.
    fireEvent.click(screen.getByText('switch session'));
    await waitFor(async () => expect(await group()).toHaveAttribute('aria-expanded', 'false'));
    fireEvent.click(screen.getByText('return to session'));
    await waitFor(async () => expect(await group()).toHaveAttribute('aria-expanded', 'true'));

    // Act by deleting the first session from another view, then reopening its fixture key.
    fireEvent.click(screen.getByText('switch session'));
    await waitFor(async () => expect(await group()).toHaveAttribute('aria-expanded', 'false'));
    const stream = await taskStream();
    act(() => stream?.emitEvent('tasks_deleted', { task_ids: ['sf-cached-1'] }));
    fireEvent.click(screen.getByText('return to session'));
    // Assert a reused fixture identity does not resurrect the deleted session's group membership.
    expect(await group()).toHaveAttribute('aria-expanded', 'false');
  });

  async function taskStream() {
    await waitFor(() => expect(StubEventSource.instances.at(-1)?.url).toContain('task=orch-alpha'));
    return StubEventSource.instances.at(-1);
  }

  function advanceSession(cursor: number) {
    act(() =>
      StubEventSource.instances.at(-1)?.emitEvent('task_activity', {
        cursor,
        session_id: 'sf-cached-1',
        kind: 'turn_finished',
        created_at: PRIOR_DAY_ISO,
      }),
    );
  }

  it('shows text before availability arrives and checks only new tokens on live updates', async () => {
    // Arrange two references to the same file and an unavailable path.
    const { pending, resolveRefresh } = pendingRefresh();
    let cursor = snapshot.cursor;
    const batches: string[][] = [];
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/file-availability?')) {
        batches.push(new URL(url, location.origin).searchParams.getAll('token'));
        return batches.length === 1 ? pending : Response.json(batches.at(-1));
      }
      return Response.json({
        ...snapshot,
        cursor,
        history: transcriptHistory([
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
          ...(cursor >= 10 ? [{ ...entry('new'), index: 2 }] : []),
          ...(cursor >= 11
            ? [
                {
                  ...entry('missing'),
                  index: 3,
                  text: '[created](missing.md)',
                  file_links: [{ raw_target: 'missing.md', token: 'missing' }],
                },
              ]
            : []),
        ]),
      });
    });

    // Act before the host responds.
    renderSession();
    await screen.findByText('Prompt', { selector: '.sf-entry-tag' });
    const scroll = await screen.findByTestId('transcript-scroll-container');
    // Assert the prompt is readable, but no link is active.
    expect(scroll).toHaveTextContent('src.go#L2 src.go missing.md');
    expect(scroll.querySelector('a[href]')).toBeNull();

    // Act and assert both aliases activate together without activating the missing file.
    resolveRefresh(Response.json(['src']));
    await waitFor(() => expect(scroll.querySelectorAll('a[href]')).toHaveLength(2));
    expect(scroll).toHaveTextContent('missing.md');
    await taskStream();
    advanceSession(++cursor);
    await waitFor(() => expect(batches).toEqual([['src', 'missing'], ['new']]));

    // Act when an answer mentions the previously missing file after creating it.
    advanceSession(++cursor);
    // Assert the new rendered row detects the newly available file.
    expect(await screen.findByRole('link', { name: 'created' })).toHaveAttribute(
      'href',
      '/files/missing',
    );
    expect(batches.at(-1)).toEqual(['missing']);
  });

  it.each([503, 404])(
    'handles a %i detail refresh after the task stream reconnects',
    async (status) => {
      // Arrange a detail failure during reconnect, followed by new activity.
      let requests = 0;
      let recovered = false;
      globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.includes('/file-availability?')) return availableResponse(url);
        if (recovered)
          return Response.json({
            ...snapshot,
            cursor: 10,
            history: transcriptHistory([entry('live')]),
          });
        if (++requests === 1) return Response.json(snapshot);
        return Response.json({ error: 'refresh failed' }, { status });
      });
      const client = renderSession();
      const stream = await taskStream();

      // Act by reconnecting and letting detail retries finish.
      act(() => {
        stream?.emitError();
        stream?.emitOpen();
      });
      await waitFor(() =>
        expect(client.getQueryState(['sessionDetail', 'sf-cached-1'])?.status).toBe('error'),
      );

      // Assert a missing session stays unavailable; a transient failure can recover.
      if (status === 404) {
        expect(await screen.findByText('refresh failed')).toBeInTheDocument();
        expect(StubEventSource.instances.at(-1)?.url).not.toContain('session=');
        return;
      }
      expect(StubEventSource.instances.at(-1)).toBe(stream);
      recovered = true;
      advanceSession(10);
      await screen.findByText('Answer', { selector: '.sf-entry-tag' });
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

  it('renews an expired link on cached session re-entry with a targeted page', async () => {
    // Arrange two sessions; only the first has a link.
    let requests = 0;
    let expired = false;
    const { pending, resolveRefresh } = pendingRefresh();
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/file-availability?'))
        return expired && url.includes('token=old') ? Response.json([]) : availableResponse(url);
      if (url.endsWith('/other'))
        return Response.json({
          ...snapshot,
          session: { ...snapshot.session, id: 'other', description: 'Alternate session' },
        });
      if (++requests === 1)
        return Response.json({ ...snapshot, history: transcriptHistory([entry('old')]) });
      return pending;
    });
    renderSession();
    await screen.findByText('Answer', { selector: '.sf-entry-tag' });
    expect(await screen.findByRole('link', { name: 'src' })).toHaveAttribute(
      'href',
      '/files/old#L2',
    );
    expect(requests).toBe(1);

    // Act by switching away and back with a pending grant refresh.
    fireEvent.click(screen.getByText('switch session'));
    await screen.findByText('Alternate session');
    expired = true;
    fireEvent.click(screen.getByText('return to session'));
    await waitFor(() =>
      expect(screen.getByText('Answer', { selector: '.sf-entry-tag' })).toBeVisible(),
    );

    // Assert the cached answer stays visible and its native anchor is renewed in place.
    expect(screen.getByText('src')).not.toHaveAttribute('href');
    resolveRefresh(Response.json({ ...snapshot, history: transcriptHistory([entry('fresh')]) }));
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
      origin: { kind: 'session', id: 'sf-cached-1' },
      size: 12,
      preview_kind: 'markdown',
      media_type: 'text/markdown',
    };
    const snapshots: string[] = [];
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/file-availability?')) return availableResponse(url);
      if (url.includes('/api/v1/sessions/')) {
        snapshots.push(url);
        return Response.json({ ...snapshot, history: transcriptHistory([root]) });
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
    await screen.findByText('Answer', { selector: '.sf-entry-tag' });
    await screen.findByRole('link', { name: 'report' });
    expect(screen.getByText('absent')).not.toHaveAttribute('href');
    Object.defineProperties(scroll, { scrollHeight: { value: 900 }, clientHeight: { value: 300 } });
    scroll.scrollTop = 600;
    fireEvent.scroll(scroll);
    scroll.scrollTop = 15;
    fireEvent.scroll(scroll);
    const report = await screen.findByRole('link', { name: 'report' });
    fireEvent.click(report);
    const drawer = within(await screen.findByRole('dialog'));
    await drawer.findByRole('link', { name: 'next.md' });
    expect(await drawer.findByAltText('local')).toHaveAttribute(
      'src',
      '/api/v1/web/files/img/content',
    );
    expect(drawer.queryByRole('button', { name: 'Back' })).toBeNull();
    const viewer = () => document.querySelector('.sf-viewer-body') as HTMLElement;
    viewer().scrollTop = 320;
    fireEvent.click(drawer.getByText('next.md'));
    const gone = await drawer.findByRole('link', { name: 'gone' });
    expect(drawer.getByRole('button', { name: 'Close' })).toBeEnabled();
    expect(drawer.getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
      'href',
      '/files/next',
    );
    expect(viewer().scrollTop).toBe(0);
    viewer().scrollTop = 75;
    fireEvent.click(gone);
    expect(await drawer.findByRole('alert')).toHaveAttribute('data-code', 'grant_invalid');
    expect(snapshots.filter((url) => !url.includes('?'))).toHaveLength(1);
    expect(snapshots.slice(1).every((url) => url.endsWith('?before=2&limit=5'))).toBe(true);
    fireEvent.click(drawer.getByRole('button', { name: 'Back' }));
    expect(await drawer.findByRole('link', { name: 'gone' })).toBeInTheDocument();
    expect(viewer().scrollTop).toBe(75);
    fireEvent.click(drawer.getByRole('button', { name: 'Back' }));
    expect(await drawer.findByRole('link', { name: 'next.md' })).toBeInTheDocument();
    expect(viewer().scrollTop).toBe(320);
    expect(drawer.queryByRole('button', { name: 'Back' })).toBeNull();
    expect(scroll.scrollTop).toBe(15);
    expect(report).toBeInTheDocument();
  });

  // Back retraces a nested file, while Close also dismisses a directly opened base file.
  it('dismisses the entire nested Drawer from a cold file URL', async () => {
    // Arrange a direct file route with no file navigation state.
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.includes('/file-availability?')) return availableResponse(url);
      if (url.includes('/api/v1/sessions/'))
        return Response.json({
          ...snapshot,
          history: transcriptHistory([
            {
              ...original,
              text: '[report](report.md)',
              file_links: [{ raw_target: 'report.md', token: 'root' }],
            },
          ]),
        });
      const root = url.endsWith('/root');
      return Response.json({
        name: root ? 'report.md' : 'next.md',
        path: root ? '/report.md' : '/next.md',
        size: 12,
        preview_kind: 'markdown',
        media_type: 'text/markdown',
        text: root ? '[next](next.md)' : 'Nested content',
        file_links: root ? [{ raw_target: 'next.md', token: 'next' }] : [],
      });
    });
    renderSession('/sessions/sf-cached-1?source=1&file=report.md');
    const drawer = within(await screen.findByRole('dialog'));

    // Act by opening and backing out of the nested file; assert the original stays open.
    fireEvent.click(await drawer.findByRole('link', { name: 'next' }));
    await drawer.findByText('Nested content');
    fireEvent.click(drawer.getByRole('button', { name: 'Back' }));
    expect(await drawer.findByRole('link', { name: 'next' })).toBeVisible();

    // Act from the same nested URL again; assert Close dismisses both files.
    fireEvent.click(drawer.getByRole('link', { name: 'next' }));
    await drawer.findByText('Nested content');
    fireEvent.click(drawer.getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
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
      if (url.endsWith('/sessions/sf-cached-1') && !requests.length)
        return Response.json({ ...snapshot, history: transcriptHistory([entry('old')]) });
      requests.push(`${init?.method ?? 'GET'} ${url}`);
      if (init?.method === 'HEAD') return new Response(null, { status: 404 });
      if (url.endsWith('/sessions/sf-cached-1?before=2&limit=5'))
        return Response.json({ ...snapshot, history: transcriptHistory([entry('new')]) });
      if (url.endsWith('/new')) return Response.json({ ...file, token: 'new' });
      if (requests.length === 1) return Response.json({ ...file, token: 'old' });
      return Response.json({ code: 'grant_invalid', error: 'expired grant' }, { status: 404 });
    });
    renderSession();
    await screen.findByText('Answer', { selector: '.sf-entry-tag' });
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
      'GET /api/v1/sessions/sf-cached-1?before=2&limit=5',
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
        if (url.includes('/api/v1/sessions/')) {
          if (requests.length === 1) return Response.json(snapshot);
          if (requests.length === 2)
            return Response.json({
              ...snapshot,
              cursor: 10,
              history: transcriptHistory([entry('old')]),
            });
          return pending;
        }
        if (result === 'internal_error' && url.endsWith('/fresh'))
          return Response.json({ code: result, error: 'read failure' }, { status: 500 });
        if (success && url.endsWith('/fresh'))
          return Response.json({
            token: 'fresh',
            origin: { kind: 'session', id: 'sf-cached-1' },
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
      await taskStream();
      advanceSession(10);
      await screen.findByText('Answer', { selector: '.sf-entry-tag' });
      Object.defineProperties(scroll, {
        scrollHeight: { value: 1200 },
        clientHeight: { value: 300 },
      });
      scroll.scrollTop = 900;
      fireEvent.scroll(scroll);
      scroll.scrollTop = 15;
      fireEvent.scroll(scroll);
      // Availability may replace the Markdown DOM after the wait; click the current grant node.
      await waitFor(() =>
        expect(screen.getByRole('link', { name: 'src' })).toHaveAttribute('href', '/files/old#L2'),
      );
      fireEvent.click(screen.getByRole('link', { name: 'src' }));
      const dialog = await screen.findByRole('dialog');
      await waitFor(() =>
        expect(requests.filter((u) => u.includes('/sessions/sf-cached-1'))).toHaveLength(3),
      );
      expect(within(dialog).queryByRole('alert')).toBeNull();
      expect(dialog.querySelector('.ant-spin')).not.toBeNull();
      resolveRefresh(Response.json({ ...snapshot, history: transcriptHistory([entry('fresh')]) }));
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
      expect(requests.filter((u) => u.includes('/sessions/sf-cached-1'))).toHaveLength(3);
      expect(scroll.scrollTop).toBe(15);
      await waitFor(() =>
        expect(scroll.querySelector('a')).toHaveAttribute('href', '/files/fresh#L2'),
      );
      if (!success) fireEvent.click(screen.getByText('switch session'));
      await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    },
  );

  // Restores pause state, scroll position, and expanded panels after returning to a session.
  it('restores a paused, expanded transcript after switching sessions', async () => {
    // Arrange a session transcript with expandable content.
    globalThis.fetch = vi.fn(async (input) =>
      Response.json({
        ...snapshot,
        session: { ...snapshot.session, id: String(input).split('/').at(-1) },
        history: transcriptHistory([
          original,
          { ...original, index: 2, kind: 'thinking', text: 'analysis\nmore' },
        ]),
      }),
    );
    renderSession();
    // Act: expand entries, scroll up to pause follow, switch away, and return.
    fireEvent.click(await screen.findByRole('button', { name: /analysis/ }));
    const scroll = screen.getByTestId('transcript-scroll-container');
    Object.defineProperties(scroll, { scrollHeight: { value: 900 }, clientHeight: { value: 300 } });
    scroll.scrollTop = 600;
    fireEvent.scroll(scroll);
    scroll.scrollTop = 18;
    fireEvent.scroll(scroll);
    fireEvent.click(screen.getByText('switch session'));
    await screen.findByRole('button', { name: /analysis/ });
    fireEvent.click(screen.getByText('return to session'));
    // Assert the restored viewport stays paused and the same row stays expanded.
    expect(await screen.findByRole('button', { name: /analysis/ })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
    const restored = screen.getByTestId('transcript-scroll-container');
    expect(restored.scrollTop).toBe(18);
    Object.defineProperties(restored, {
      scrollHeight: { value: 900 },
      clientHeight: { value: 300 },
    });
    fireEvent.scroll(restored);
    expect(screen.getByRole('button', { name: 'Jump to latest' })).toBeVisible();
  });

  // Settled chat cards keep their creation time and duration even after a refresh fails.
  it('keeps cached cards and standalone workflow activity on failed refresh', async () => {
    // Arrange a settled chat whose last activity happened after creation.
    const latestActivityAt = new Date(Date.parse(PRIOR_DAY_ISO) + 300000).toISOString();
    let fail = false;
    globalThis.fetch = vi.fn(async (input) => {
      if (fail) throw new TypeError('Network unavailable');
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes: [] });
      const external = { ...task, initiator: 'orchestrator', latest_activity_at: latestActivityAt };
      return Response.json(
        url.includes('/tasks/')
          ? { ...detail, task: external }
          : { ...page, tasks: [{ group_key: 'feed', task: external }] },
      );
    });
    // Act by opening the workbench on the settled chat.
    browse('/tasks/orch-alpha');
    await waitFor(() => expect(screen.getByTitle('Check dependencies')).toBeVisible());
    // Assert the card shows creation time, with elapsed time to the last activity.
    const card = await screen.findByRole('button', { name: /^(?!Actions for).*Plan migration/ });
    const cardTiming = card.querySelector('.sf-card-time');
    expect(cardTiming).toHaveTextContent(/, \d{2}:\d{2}, 5m/);
    expect(cardTiming?.querySelector('time')).toHaveAttribute('datetime', PRIOR_DAY_ISO);
    expect(cardTiming?.querySelector('time')).toHaveAttribute(
      'title',
      formatFullDateTime(PRIOR_DAY_ISO),
    );
    expect(card.querySelector('.sf-row time')).toBeNull();
    expect(screen.queryByText(/view only/i)).toBeNull();
    expect(
      await screen.findByRole('button', { name: /^(?!Actions for).*Plan migration/ }),
    ).not.toHaveTextContent('orchestrator');
    expect(screen.queryByText(/orchestrator/i)).toBeNull();
    expect(screen.getAllByRole('img', { name: 'External session' })).toHaveLength(2);
    expect(screen.queryByText(/^external$/i)).toBeNull();
    expect(
      screen
        .getByRole('button', { name: /^(?!Actions for).*Plan migration/ })
        .querySelector('.sf-card-meta'),
    ).toBeNull();
    expect(screen.queryByRole('button', { name: /send|stop|steer/i })).toBeNull();
    fail = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    await waitFor(() =>
      expect(screen.getAllByText(/Network unavailable/).length).toBeGreaterThan(0),
    );
    expect(screen.getByTitle('Check dependencies')).toBeVisible();
    expect(screen.getByRole('button', { name: /^(?!Actions for).*Plan migration/ })).toBeVisible();
  });

  it('keeps the selected chat in capped projects and starts chats at the project path', async () => {
    localStorage.clear();
    const tasks = Array.from({ length: 8 }, (_, i) => ({
      group_key: 'a',
      task: {
        ...task,
        kind: 'managed',
        status: 'working',
        configuration: 'pi',
        title: i === 7 ? 'pi' : `Chat ${i}`,
        id: i === 7 ? task.id : String(i),
      },
    }));
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes: [] });
      if (url.endsWith('/orch-alpha')) return Response.json(detail);
      if (url.endsWith('/launch-options'))
        return Response.json({
          configurations: ['pi'],
          directories: ['/elsewhere'],
          workflows: [],
        });
      if (url.includes('/directories'))
        return Response.json({ path: task.project.path, entries: [] });
      return Response.json({
        ...page,
        tasks,
        groups: [{ key: 'a', count: 8 }],
        matching: 8,
        total: 8,
      });
    });
    const first = browse('/tasks/orch-alpha');
    const toggle = () => screen.getByRole('button', { name: /alpha-repo 8/ });
    const selected = await screen.findByRole('button', {
      name: /New chat.*working|working.*New chat/,
    });
    expect(selected).toHaveAttribute('aria-current', 'page');
    expect(within(selected).queryByText('pi')).toBeNull();
    expect(
      toggle().querySelector('svg[aria-hidden="true"][width="12"][height="12"]'),
    ).toBeVisible();
    expect(toggle().querySelector('[data-entity="project"]')).toBeVisible();
    expect(within(selected).getByRole('img', { name: 'working' })).toHaveAttribute(
      'data-state',
      'working',
    );
    const chatCards = () =>
      screen.getByRole('complementary', { name: 'Chats' }).querySelectorAll('button.sf-card');
    expect(chatCards()).toHaveLength(6);
    fireEvent.click(screen.getByText('Show more (2)'));
    expect(chatCards()).toHaveLength(8);
    fireEvent.click(screen.getByText('Show less'));
    fireEvent.click(toggle());
    expect(chatCards()).toHaveLength(0);
    first.unmount();
    browse('/tasks/orch-alpha');
    await screen.findByRole('button', { name: /alpha-repo 8/ });
    expect(toggle()).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(toggle());
    fireEvent.change(screen.getByLabelText('Search chats'), { target: { value: 'chat' } });
    await waitFor(() => expect(chatCards()).toHaveLength(8));
    act(() => StubEventSource.instances.at(-1)?.emitOpen());
    await screen.findByText('Live');
    fireEvent.click(screen.getByLabelText('New chat in alpha-repo'));
    expect(await screen.findByLabelText('Workspace path')).toHaveValue(task.project.path);
    await waitFor(() => expect(screen.getByText('Start chat').closest('button')).toBeEnabled());
  });

  // Verifies project headers surface compact active/failed indicators only when matching tasks are hidden.
  it('shows compact activity indicators on collapsed projects and hidden Show more items', async () => {
    // Arrange a project with 7 tasks: visible active/failed cards and one hidden active card under Show more.
    localStorage.clear();
    const items = [
      {
        group_key: 'a',
        task: { ...task, id: 't-1', active_count: 2, status: 'external' as const },
      },
      { group_key: 'a', task: { ...task, id: 't-2', active_count: 0, status: 'failed' as const } },
      ...Array.from({ length: 4 }, (_, i) => ({
        group_key: 'a',
        task: { ...task, id: `t-${i + 3}`, active_count: 0, status: 'finished' as const },
      })),
      { group_key: 'a', task: { ...task, id: 't-7', active_count: 0, status: 'working' as const } },
    ];
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.includes('/outcomes')) return Response.json({ outcomes: [{ id: 't-7', cursor: 5 }] });
      if (url.includes('/tasks/t-1')) return Response.json(detail);
      return Response.json({
        ...page,
        tasks: items,
        groups: [{ key: 'a', count: 7 }],
        matching: 7,
        total: 7,
      });
    });

    // Act by opening the project list while expanded with 1 hidden working+updated task under Show more.
    browse('/tasks/t-1');
    const toggle = await screen.findByRole('button', { name: /alpha-repo 7/ });

    // Assert only the hidden task's active count and Updated unread dot appear while expanded.
    expect(within(toggle).getByRole('img', { name: '1 active' })).toHaveTextContent('1');
    expect(within(toggle).getByRole('img', { name: 'Updated' })).toHaveAttribute(
      'data-state',
      'Updated',
    );
    expect(within(toggle).queryByTitle(/failed/i)).toBeNull();
    const cardCount = screen.getByTitle('2 active');
    expect(cardCount).toHaveTextContent(/^2$/);
    expect(cardCount).toHaveAttribute('aria-label', '2 active');
    expect(cardCount.querySelector('[data-entity="subagent"]')).not.toBeNull();

    // Act by expanding Show more so all 7 tasks are visible.
    fireEvent.click(screen.getByText('Show more (1)'));
    expect(within(toggle).queryByTitle(/active/i)).toBeNull();
    expect(within(toggle).queryByTitle(/failed/i)).toBeNull();
    expect(within(toggle).queryByRole('img', { name: 'Updated' })).toBeNull();

    // Act by collapsing the project so all 7 tasks are hidden.
    fireEvent.click(toggle);

    // Assert combined active (2 + 1 = 3), failed (1), and Updated unread indicators appear on the collapsed header.
    expect(within(toggle).getByRole('img', { name: '3 active' })).toHaveTextContent('3');
    expect(within(toggle).getByRole('img', { name: '1 failed' })).toHaveTextContent('1');
    expect(within(toggle).getByRole('img', { name: 'Updated' })).toHaveAttribute(
      'data-state',
      'Updated',
    );
  });

  // Active subagent count sits right-aligned on the timing row so cards avoid an extra metadata row.
  it('places the active subagent count on the timing row instead of the metadata row', async () => {
    // Arrange two project-grouped chat cards with active subagents: one without metadata and one with an active workflow.
    localStorage.clear();
    const items = [
      {
        group_key: 'a',
        task: {
          ...task,
          id: 't-no-meta',
          title: 'Active without workflow',
          active_count: 2,
          kind: 'managed' as const,
          status: 'working' as const,
          waiting: true,
          workflow: undefined,
        },
      },
      {
        group_key: 'a',
        task: {
          ...task,
          id: 't-with-workflow',
          title: 'Active with workflow',
          active_count: 3,
          status: 'external' as const,
          waiting: false,
          workflow: {
            run_id: 'run-1',
            workflow_id: 'coding',
            stage_id: 'implement',
            stage_summary: 'Implement change',
            description: 'Build feature',
            cwd: task.project.path,
            status: 'active' as const,
            revision: 1,
          },
        },
      },
    ];
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.includes('/outcomes')) return Response.json({ outcomes: [] });
      if (url.includes('/tasks/t-no-meta')) return Response.json(detail);
      return Response.json({
        ...page,
        tasks: items,
        groups: [{ key: 'a', count: 2 }],
        matching: 2,
        total: 2,
      });
    });

    // Act by opening the project-grouped chats list.
    browse('/tasks/t-no-meta');
    const plainCard = await screen.findByRole('button', {
      name: /^(?!Actions for).*Active without workflow/,
    });
    const workflowCard = await screen.findByRole('button', {
      name: /^(?!Actions for).*Active with workflow/,
    });

    // Assert a waiting card without workflow omits Waiting and .sf-card-meta, keeping the working chat icon on the title row and <time> plus active count on .sf-card-time.
    expect(plainCard.querySelector('.sf-card-meta')).toBeNull();
    expect(within(plainCard).queryByText('Waiting')).toBeNull();
    expect(plainCard.querySelector('svg[data-entity="chat"]')).toHaveAttribute(
      'data-call-state',
      'pending',
    );
    const plainTime = plainCard.querySelector('.sf-card-time') as HTMLElement;
    expect(plainTime).not.toBeNull();
    expect(plainTime.querySelector('time')).not.toBeNull();
    const plainActive = within(plainTime).getByRole('img', { name: '2 active' });
    expect(plainActive).toHaveTextContent(/^2$/);

    // Assert the card with an active workflow keeps the badge in .sf-card-meta without the count, and renders the count on .sf-card-time.
    const workflowMeta = workflowCard.querySelector('.sf-card-meta') as HTMLElement;
    expect(workflowMeta).not.toBeNull();
    expect(workflowMeta).toHaveTextContent('coding');
    expect(within(workflowMeta).queryByRole('img', { name: '3 active' })).toBeNull();
    const workflowTime = workflowCard.querySelector('.sf-card-time') as HTMLElement;
    expect(workflowTime).not.toBeNull();
    expect(workflowTime.querySelector('time')).not.toBeNull();
    const workflowActive = within(workflowTime).getByRole('img', { name: '3 active' });
    expect(workflowActive).toHaveTextContent(/^3$/);
  });

  it('keeps server group membership and totals across page overlap and refresh', async () => {
    localStorage.clear();
    let refreshed = false;
    const project = { ...task.project, name: 'Beta' };
    const first = Array.from({ length: 30 }, (_, i) => ({
      group_key: 'a',
      task: { ...task, id: String(i), title: `Card ${i}` },
    }));
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes')) return Response.json({ outcomes: [] });
      if (url.searchParams.get('grouping') !== 'project') return Response.json(page);
      const more = !url.searchParams.get('offset');
      return Response.json({
        ...page,
        groups: [
          { key: 'a', count: 31 },
          { key: 'b', count: refreshed ? 2 : 1 },
        ],
        tasks: more
          ? first
          : [
              first[29],
              { group_key: 'a', task: { ...task, id: '30', title: 'End of Alpha' } },
              { group_key: 'b', task: { ...task, project, id: '31', title: 'Start of Beta' } },
              ...(refreshed
                ? [{ group_key: 'b', task: { ...task, project, id: '32', title: 'Added' } }]
                : []),
            ],
        has_more: more,
        total: refreshed ? 33 : 32,
        matching: refreshed ? 33 : 32,
      });
    });
    browse();
    expect(screen.getByRole('combobox', { name: 'Grouping' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(screen.getByText('Project', { selector: '.ant-select-content' })).toBeVisible();
    expect(await screen.findByRole('button', { name: 'alpha-repo 31' })).toBeVisible();
    fireEvent.click(screen.getByText('Show more (24)'));
    fireEvent.click(screen.getByText('Load more'));
    expect(await screen.findByRole('button', { name: 'Beta' })).toBeVisible();
    expect(screen.getAllByText('Card 29')).toHaveLength(1);
    expect(
      screen.getByRole('button', { name: 'alpha-repo 31' }).closest('section'),
    ).toContainElement(screen.getByText('End of Alpha'));
    refreshed = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    expect(
      (await screen.findByRole('button', { name: 'Beta 2' })).closest('section'),
    ).toContainElement(screen.getByText('Added'));
    expect(screen.getAllByText('Card 29')).toHaveLength(1);
  });

  it('paginates by server offset, filters before paging and reveals hidden failures without changing filters', async () => {
    localStorage.clear();
    const other = { ...task, id: 'b', title: 'Review patch' };
    let failure = false;
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({
          outcomes: failure ? [{ id: 'b', cursor: 9, failure_cursor: 8 }] : [],
        });
      if (url.pathname.endsWith('/b')) return Response.json({ ...detail, task: other });
      if (url.searchParams.get('hide_external'))
        return Response.json({ ...page, matching: 0, tasks: [], groups: [] });
      const more = !url.searchParams.get('offset');
      return Response.json({
        ...page,
        tasks: more ? [{ group_key: 'feed', task }] : [{ group_key: 'feed', task: other }],
        has_more: more,
        total: 2,
        matching: 2,
      });
    });
    browse();
    fireEvent.click(await screen.findByText('Load more'));
    expect(await screen.findByText('Review patch')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Filters' }));
    fireEvent.click(screen.getByLabelText('Hide external'));
    expect(await screen.findByText('No matching chats')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Chats' }));
    failure = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('fleet_changed', {}));
    fireEvent.click(await screen.findByRole('button', { name: /Chats.*1.*failure/i }));
    expect(screen.queryByRole('button', { name: /failed outside filter/i })).toBeNull();
    expect(screen.getByLabelText('Hide external')).toBeChecked();
  });

  it('opens a delegated session from the flat list and returns to a paged timeline', async () => {
    localStorage.clear();
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes')) return Response.json({ outcomes: [] });
      if (url.pathname.endsWith('/sf-cached-1'))
        return Response.json({ ...snapshot, history: transcriptHistory([original]) });
      if (!url.pathname.endsWith('/orch-alpha')) return Response.json(page);
      const older = url.searchParams.get('before') === '7';
      return Response.json({
        ...detail,
        task: { ...task, title: 'Cached task description', active_count: 2 },
        sessions: [
          ...SAMPLE_SESSIONS.map((s) => ({ ...s, local_id: 'compact-ref' })),
          { ...SAMPLE_SESSIONS[0], id: 'sf-other', local_id: 'other', description: 'Second' },
        ],
        has_before: !older,
        timeline: older
          ? [
              {
                kind: 'session_created',
                cursor: 1,
                session_id: 'sf-cached-1',
                created_at: PRIOR_DAY_ISO,
              },
            ]
          : [
              ...detail.timeline,
              {
                kind: 'tool_call',
                created_at: PRIOR_DAY_ISO,
                cursor: 8,
                action: {
                  id: 's',
                  tool: 'subagent_start',
                  target_id: 'sf-cached-1',
                  targets: [],
                  invoked: 8,
                  invoked_at: PRIOR_DAY_ISO,
                  effect: 9,
                  returned: 10,
                },
              },
            ],
      });
    });
    browse('/tasks/orch-alpha');
    expect(screen.queryByText('Earlier activity')).toBeNull();
    const main = within(screen.getByRole('main'));
    expect(await main.findByText('External session', { selector: 'header strong' })).toBeVisible();
    const count = main.getByTitle('2 active');
    expect(count).toHaveTextContent(/^2$/);
    expect(count).toHaveAttribute('aria-label', '2 active');
    expect(main.queryByText(/Delegated sessions/)).toBeNull();
    expect(main.queryByText(/observed origin/)).toBeNull();
    const start = await main.findByRole('button', {
      name: 'coder · Cached task description',
    });
    expect(start).toHaveAttribute('title', 'coder · Cached task description');
    expect(start.closest('details')).toBeNull();
    expect(start.parentElement?.querySelector('svg[data-entity="subagent"]')).toHaveAttribute(
      'data-call-state',
      'succeeded',
    );
    expect(start.parentElement).not.toHaveTextContent('Started');
    fireEvent.click(start);
    await screen.findByLabelText('Session detail');
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    act(() => StubEventSource.instances.at(-1)?.emitOpen());
    wheelEarlier();
    await waitFor(() => expect(screen.getByTitle('Session created')).toBeVisible());
    const inspector = screen.getByRole('complementary', { name: 'Activity' });
    expect(within(inspector).getByLabelText('Search subagents')).toBeVisible();
    const list = within(inspector).getByRole('list', { name: 'Subagents' });
    expect(within(list).getAllByRole('button')).toHaveLength(2);
    fireEvent.click(within(list).getAllByRole('button')[0] as HTMLElement);
    await waitFor(() =>
      expect(screen.getByText('Answer', { selector: '.sf-entry-tag' })).toBeVisible(),
    );
    expect(screen.queryByRole('button', { name: /stop|send|steer/i })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    await waitFor(() => expect(screen.getByTitle('Session created')).toBeVisible());
    expect(screen.getByTitle('Check dependencies')).toBeVisible();
  });

  it('shows root activity, independent child settlements, and both external waits', async () => {
    const session = snapshot.session;
    // Arrange the strict wire shape: own activity plus a direct-child settlement.
    const step = detail.timeline[0];
    const action = (tool: string, cursor: number) => ({
      cursor,
      kind: 'tool_call',
      created_at: PRIOR_DAY_ISO,
      action: {
        tool,
        id: tool,
        caller_prompt: 1,
        target_prompt: 2,
        invoked: cursor,
        invoked_at: PRIOR_DAY_ISO,
        returned: cursor + 1,
        target_id: tool === 'subagent_wait' ? undefined : session.id,
        targets: [{ local_id: 'one', session_id: session.id, outcome: 'completed' }],
      },
    });
    const timeline = [
      step,
      {
        cursor: 8,
        created_at: PRIOR_DAY_ISO,
        kind: 'turn_finished',
        child_settlement: {
          session_id: session.id,
          agent: session.agent,
          description: session.description,
          prompt_number: 1,
          outcome: 'completed',
        },
      },
      action('subagent_wait', 9),
      {
        ...action('subagent_wait', 10),
        action: {
          ...action('subagent_wait', 10).action,
          id: 'timed-out-wait',
          timed_out: true,
        },
      },
      action('subagent_send', 11),
      {
        ...action('subagent_start', 12),
        action: { ...action('subagent_start', 12).action, returned: undefined },
      },
      {
        ...action('subagent_start', 13),
        action: {
          ...action('subagent_start', 13).action,
          id: 'failed',
          diagnostic: 'no resources',
        },
      },
    ];
    globalThis.fetch = vi.fn(async (input) =>
      Response.json(
        String(input).endsWith('/outcomes')
          ? { outcomes: [] }
          : String(input).endsWith('/orch-alpha')
            ? { ...detail, cursor: 14, sessions: [session], timeline }
            : page,
      ),
    );
    browse('/tasks/orch-alpha');
    const main = within(screen.getByRole('main'));
    // Assert own workflow rows and the child's completion retain their separate axes.
    const finished = (await main.findByText('Finished ·')).closest('article');
    if (!finished) throw Error('Missing result article');
    expect(
      await within(finished).findByRole('button', { name: 'coder · Cached task description' }),
    ).toBeVisible();
    expect(within(finished).getByRole('img', { name: 'Agent: succeeded' })).toBeVisible();
    expect(main.getByRole('img', { name: 'Workflow' })).toBeVisible();
    expect(main.getByRole('img', { name: 'Agent: running' })).toBeVisible();
    expect(main.getByRole('img', { name: 'Agent: failed' })).toBeVisible();
    // Act by opening the failed call and the timed-out wait after the routine wait.
    fireEvent.click(main.getByRole('button', { name: 'Start details' }));
    expect(main.getByText('no resources')).toBeVisible();
    const waitIcons = main.getAllByRole('img', { name: 'Wait: succeeded' });
    expect(waitIcons).toHaveLength(2);
    const waitIcon = waitIcons[1] as HTMLElement;
    fireEvent.click(waitIcon);
    const expanded = waitIcon.closest('details');
    if (!expanded) throw Error('Missing action details');
    // Assert the target description is not repeated on the collapsed row.
    expect(expanded).toHaveAttribute('open');
    expect(expanded).toHaveTextContent('Timed out');
    expect(expanded.querySelector('summary')).toHaveTextContent('Wait · coder');
    expect(expanded.querySelector('summary')).not.toHaveTextContent('Cached task description');
    expect(
      within(expanded).getByRole('button', { name: 'coder' }).closest('[title]'),
    ).toHaveAttribute('title', 'Cached task description');
  });

  it('opens root progress in the header and expands readable workflow changes without run identifiers', async () => {
    const run = {
      run_id: 'opaque',
      workflow_id: 'coding',
      stage_id: 'test',
      stage_summary: 'Exercise changes',
      description: 'Build feature',
      cwd: '/other',
      status: 'active',
      revision: 417,
    };
    const event = {
      ...run,
      kind: 'transition',
      from: { id: 'build', summary: 'Build the patch' },
      to: { id: 'test' },
      ground: 'user_requests_fix',
      basis: 'Patch built',
    };
    const timeline = [
      { ...detail.timeline[0], workflow: event },
      {
        ...detail.timeline[0],
        cursor: 8,
        workflow: {
          ...event,
          kind: 'replace',
          successor_id: 'opaque-next',
          successor_workflow_id: 'review',
          successor_stage: { id: 'inspect' },
        },
      },
    ];
    globalThis.fetch = vi.fn(async (input) =>
      Response.json(
        String(input).endsWith('/outcomes')
          ? { outcomes: [] }
          : String(input).endsWith('/orch-alpha')
            ? { ...detail, workflows: [run], timeline }
            : page,
      ),
    );
    browse('/tasks/orch-alpha');
    const pill = await screen.findByRole('button', { name: 'coding · test' });
    expect(pill.closest('header')).toHaveTextContent(task.title);
    expect(pill.querySelector('[data-entity="workflow"]')).toBeVisible();
    expect(document.body).not.toHaveTextContent('↗');
    expect(screen.getByText('No subagents yet')).toBeVisible();
    fireEvent.click(pill);
    await waitFor(() => expect(screen.getByText('Exercise changes')).toBeVisible());
    expect(screen.getByText('Build feature')).toBeVisible();
    expect(screen.getByText('/other')).toBeVisible();
    const step = await screen.findByTitle('coding · build → test');
    expect(step).toHaveTextContent('coding · build → test');
    expect(step.closest('summary')).toHaveTextContent('Patch built');
    expect(step.closest('summary')).toHaveTextContent('Fix requested');
    expect(step.closest('details')).not.toHaveAttribute('open');
    fireEvent.click(step);
    expect(step.closest('details')).toHaveTextContent('Build the patch');
    const replacement = screen.getByTitle('coding → review');
    expect(replacement).toHaveTextContent('coding → review');
    await waitFor(() => expect(replacement).toBeVisible());
    fireEvent.click(replacement);
    expect(replacement.closest('details')).toHaveTextContent('review · inspect');
    expect(document.body).not.toHaveTextContent(/Run ID|Revision|Successor run|opaque|417/);
  });

  it('uses the same saved runs in Activity and the Session badge even with incomplete history', async () => {
    // Arrange an assignment that failed before acceptance, without an exit event.
    localStorage.clear();
    const run = {
      session_id: 'sf-cached-1',
      run_id: 'run-1',
      workflow_id: 'audit',
      stage_id: 'plan',
      status: 'failed',
      revision: 2,
      cwd: '/work',
      physical_cwd: '/work',
    };
    let runs = [run];
    let rootOwner: string | undefined;
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes: [] });
      if (url.endsWith('/sf-cached-1'))
        return Response.json({
          ...snapshot,
          history: transcriptHistory([
            {
              ...original,
              kind: 'workflow',
              workflow: {
                run_id: run.run_id,
                workflow_id: run.workflow_id,
                revision: 1,
                kind: 'initial_workflow',
                to: { id: 'plan', summary: 'Plan the audit' },
                created_at: PRIOR_DAY_ISO,
              },
            },
          ]),
        });
      if (url.endsWith('/orch-alpha'))
        return Response.json({
          ...detail,
          sessions: [...SAMPLE_SESSIONS, { ...SAMPLE_SESSIONS[0], id: 'other' }],
          workflows: [
            {
              ...run,
              session_id: rootOwner,
              run_id: 'root',
              workflow_id: 'orchestrate',
              status: 'active',
            },
            {
              ...run,
              run_id: 'sibling',
              session_id: 'other',
              workflow_id: 'other',
              status: 'active',
            },
            // The API orders each owner's runs active first, then newest first.
            ...runs.toReversed(),
            { ...run, session_id: '', run_id: 'prior-root', workflow_id: 'legacy' },
          ],
        });
      return Response.json(page);
    });

    // Act by opening the session directly.
    browse('/tasks/orch-alpha/sessions/sf-cached-1');
    const session = within(await screen.findByRole('region', { name: 'Session detail' }));
    const activity = within(await screen.findByRole('complementary', { name: 'Activity' }));
    // Assert the original assignment remains in history, but is no longer active.
    const card = within(
      (await activity.findByRole('list'))
        .querySelector('button[aria-current="true"]')
        ?.closest('.sf-session-card') as HTMLElement,
    );
    expect(card.queryByTitle(/^audit · plan/m)).toBeNull();
    expect(card.queryByTitle(/^other · plan/m)).toBeNull();
    const sibling = within(
      activity
        .getByRole('list')
        .querySelector('button.sf-session-select:not([aria-current])')
        ?.closest('.sf-session-card') as HTMLElement,
    );
    expect(sibling.getByTitle(/^other · plan · active/m)).toHaveAttribute('data-state', 'active');
    expect(activity.queryByText(/orchestrate|legacy/)).toBeNull();
    expect(activity.getAllByTitle(/· plan · active/)).toHaveLength(1);
    await waitFor(() => expect(session.getByTitle('audit · plan')).toBeVisible());
    expect(session.queryByTitle(/^Workflow audit · stage plan/)).toBeNull();
    expect(session.queryByTitle(/^Workflow other · stage plan/)).toBeNull();

    // Act on fresh task snapshots while the historical entries stay unchanged.
    const refresh = () =>
      act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    const next = { ...run, run_id: 'run-2', workflow_id: 'coding', status: 'active', revision: 1 };
    rootOwner = '';
    runs = [run, next];
    refresh();
    // Assert activation and a stage transition come from the selected session's current run.
    expect(await session.findByTitle(/^Workflow coding · stage plan/)).toHaveTextContent(
      'coding · plan',
    );
    const advanced = { ...next, stage_id: 'build', revision: 2 };
    runs = [run, advanced];
    refresh();
    expect(await session.findByTitle(/^Workflow coding · stage build/)).toHaveTextContent(
      'coding · build',
    );
    expect(activity.queryByText(/orchestrate/)).toBeNull();
    expect(card.getByTitle(/^coding · build · active/m)).toHaveAttribute('data-state', 'active');
    expect(activity.queryByTitle(/^audit · plan/m)).toBeNull();

    // Act by replacing that run, then exiting the successor.
    const replaced = { ...advanced, status: 'replaced', revision: 3 };
    const successor = { ...next, run_id: 'run-3', workflow_id: 'review' };
    runs = [run, replaced, successor];
    refresh();
    // Assert the replacement is visible in both views and exit removes only the badge.
    expect(await session.findByTitle(/^Workflow review · stage plan/)).toHaveTextContent(
      'review · plan',
    );
    expect(activity.getByTitle(/^review · plan · active/m)).toHaveAttribute('data-state', 'active');
    runs = [run, replaced, { ...successor, status: 'exited', revision: 2 }];
    refresh();
    await waitFor(() => expect(card.queryByTitle(/^review · plan/m)).toBeNull());
    expect(activity.queryByTitle(/^coding · build/m)).toBeNull();
    expect(session.queryByTitle(/^Workflow review · stage plan/)).toBeNull();

    // Act by activating a new run after exit.
    runs = [...runs, { ...next, run_id: 'run-4', workflow_id: 'check' }];
    refresh();
    // Assert a prior exit cannot hide the new stage.
    expect(await session.findByTitle(/^Workflow check · stage plan/)).toHaveTextContent(
      'check · plan',
    );
  });

  it.each(['/sessions/sf-cached-1', '/tasks/orch-alpha/sessions/sf-cached-1'])(
    'reads ordered history, nested waits and live faults at unchanged event seq via %s',
    checkOrderedHistory,
  );

  async function checkOrderedHistory(path: string) {
    // Arrange a wait whose invocation is older than the loaded task page.
    localStorage.clear();
    let fault: string | undefined;
    let stale = false;
    let cursor = 9;
    let reads = 0;
    const selectedSession = (message = fault) => ({
      ...snapshot.session,
      transcript_cursor: stale ? 13 : cursor >= 14 ? 14 : cursor >= 12 ? cursor : 9,
      waiting: cursor < 12,
      has_write_fault: !!message,
      write_fault: message ? { code: 'storage', message, uncertain: false } : undefined,
      last_activity_at: cursor >= 14 ? '2026-12-10T14:22:30Z' : undefined,
    });
    const action = {
      id: 'w',
      caller_session_id: 'sf-cached-1',
      tool: 'subagent_wait',
      invoked: 8,
      invoked_at: PRIOR_DAY_ISO,
      targets: [{ local_id: 'a', session_id: 'child' }],
    };
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes: [] });
      if (new URL(url, location.origin).pathname.endsWith('/sf-cached-1')) {
        reads++;
        return Response.json({
          ...snapshot,
          cursor,
          session: selectedSession(),
          history: [
            ...transcriptHistory([{ ...original, index: 2, text: 'First answer' }]),
            {
              cursor: 3,
              prompt_number: 1,
              kind: 'turn_finished',
              outcome: 'completed',
              created_at: PRIOR_DAY_ISO,
            },
            ...transcriptHistory([
              { ...original, index: 6, turn_number: 2, kind: 'prompt', text: 'Second request' },
            ]),
            {
              cursor: 8,
              slot: 0,
              action: cursor < 12 ? action : { ...action, returned: 12, timed_out: true },
            },
            {
              ...transcriptHistory([
                {
                  ...original,
                  index: 9,
                  turn_number: 2,
                  text:
                    cursor >= 18
                      ? 'Reset answer'
                      : cursor >= 17
                        ? 'Recovered answer'
                        : 'Second answer',
                },
              ])[0],
              outcome: 'stopped',
              stopped_by: 'parent',
              created_at: PRIOR_DAY_ISO,
            },
          ],
        });
      }
      if (url.endsWith('/orch-alpha'))
        return Response.json({
          ...detail,
          cursor,
          task: { ...detail.task, title: cursor === 15 ? 'Updated name' : detail.task.title },
          sessions: [selectedSession(stale ? 'Already resolved' : fault)],
        });
      return Response.json(page);
    });
    // Act by entering the session directly or through its task.
    browse(path);
    const history = await screen.findByTestId('transcript-scroll-container');
    // Assert the same interleaving and subscription on both routes, omitting standalone completed rows.
    await waitFor(() =>
      expect(history).toHaveTextContent(/First answer.*Second request.*Subagent.*Second answer/),
    );
    expect(within(history).queryByText('completed')).toBeNull();
    expect(await within(history).findByRole('img', { name: 'Wait: running' })).toHaveAttribute(
      'data-call-state',
      'pending',
    );
    const answerPanel = within(history).getByText('Second answer').closest('.sf-entry-panel');
    expect(within(answerPanel as HTMLElement).getByText('Stopped')).toBeVisible();
    expect(history).not.toHaveTextContent(/\bstopped\s+by\b/i);
    const stream = await taskStream();
    expect(stream?.url).toBe('/api/v1/web/stream?task=orch-alpha&after_seq=9');
    expect(StubEventSource.instances.some(({ url }) => url.includes('session='))).toBe(false);
    // A sibling settlement and a root reply advance the task, not this transcript.
    cursor = 11;
    act(() => {
      stream?.emitEvent('task_activity', {
        cursor: 10,
        session_id: 'other',
        kind: 'turn_finished',
        created_at: PRIOR_DAY_ISO,
      });
      stream?.emitEvent('task_activity', {
        cursor: 11,
        kind: 'text',
        created_at: PRIOR_DAY_ISO,
        chat: { attempt_id: 1, item_id: 'reply', text: 'Root progress', delta: true },
      });
    });
    await screen.findByText('Root progress');
    expect(reads).toBe(1);

    // Act by receiving the nested wait's timed-out return.
    cursor = 12;
    act(() =>
      stream?.emitEvent('task_activity', {
        cursor,
        action: { ...action, returned: cursor, timed_out: true },
      }),
    );
    // Assert the wait header updates without disturbing the ordered history.
    expect(
      await within(history).findByRole('button', { name: /Subagent.*Timed out/ }),
    ).toBeVisible();
    expect(history).toHaveTextContent(/First answer.*Second request/);
    expect(reads).toBe(2);

    cursor = 13;
    act(() =>
      stream?.emitEvent('task_activity', {
        cursor,
        kind: 'turn_finished',
        session_id: 'sf-cached-1',
        created_at: PRIOR_DAY_ISO,
      }),
    );
    await waitFor(() => expect(reads).toBe(3));

    // Native output may change the session summary without a task timeline row.
    cursor = 14;
    act(() => stream?.emitEvent('task_changed', {}));
    await waitFor(() => expect(reads).toBe(4));

    // A snapshot can overtake a nested result whose invocation is outside the page.
    cursor = 15;
    act(() => stream?.emitEvent('task_changed', {}));
    await screen.findByText('Updated name');
    expect(reads).toBe(4);
    act(() =>
      stream?.emitEvent('task_activity', {
        cursor,
        action: { ...action, id: 'older', invoked: 3, returned: cursor },
      }),
    );
    expect(reads).toBe(4);

    // Act on fault changes independent of either history cursor.
    const pane = within(screen.getByRole('region', { name: 'Session detail' }));
    fault = 'Write failed';
    act(() => stream?.emitEvent('task_changed', {}));
    fireEvent.click(await pane.findByText('Technical details'));
    expect(await pane.findByText(fault)).toBeVisible();
    fault = 'Storage full';
    act(() => stream?.emitEvent('task_changed', {}));
    expect(await pane.findByText(fault)).toBeVisible();
    fault = undefined;
    act(() => stream?.emitEvent('task_changed', {}));
    // Assert recovery clears the original diagnostic without a new event.
    await waitFor(() => expect(pane.queryByText('Storage full')).toBeNull());
    expect(reads).toBe(4);

    // Act on an older transcript summary reporting a fault already cleared.
    stale = true;
    act(() => stream?.emitEvent('task_changed', {}));
    expect(reads).toBe(4);
    act(() =>
      stream?.emitEvent('task_activity', {
        cursor: 16,
        kind: 'text',
        created_at: PRIOR_DAY_ISO,
        chat: { attempt_id: 1, item_id: 'reply', text: 'Root finished' },
      }),
    );
    // Assert the stale summary neither wins nor triggers a refetch loop.
    await screen.findByText('Root finished');
    expect(pane.queryByText('Already resolved')).toBeNull();
    expect(reads).toBe(4);

    // Act by missing a change while disconnected, then resetting the stream.
    stale = false;
    cursor = 17;
    act(() => {
      stream?.emitError();
      stream?.emitOpen();
    });
    // Assert both reads retain ordered history without duplicating the wait.
    expect(await within(history).findByText('Recovered answer')).toBeVisible();
    cursor = 18;
    act(() => stream?.emitEvent('task_reset', {}));
    await waitFor(() => expect(StubEventSource.instances.at(-1)?.url).toContain('after_seq=18'));
    expect(await within(history).findByText('Reset answer')).toBeVisible();
    expect(within(history).getByRole('button', { name: /Subagent.*Timed out/ })).toBeVisible();
  }

  it('scopes changes and diff paging to the selected physical checkout and keeps review open independently', async () => {
    localStorage.clear();
    const root = '/other tree';
    let joined = false;
    let branch: string | undefined = 'fix/tax';
    const workspaces = [
      { physical_cwd: '/main', root: '/main', shared: true },
      { physical_cwd: '/main', session_id: 'sf-same', shared: true },
      {
        physical_cwd: '/gone',
        session_id: 'sf-old',
        problem: { code: 'missing_directory', error: 'Directory vanished' },
      },
      {
        physical_cwd: '/bad',
        session_id: 'sf-bad',
        problem: { code: 'read_error', error: 'Permission denied' },
      },
      { physical_cwd: '/main/sub', root: '/main', session_id: 'sf-shared', shared: true },
      { physical_cwd: root, root, session_id: 'sf-cached-1', shared: false },
    ];
    const files = ['src/a.ts', 'src/b.ts'].map((path) => ({
      path,
      index: { status: 'M', lines: { added: 1, removed: 2 } },
      worktree: { status: path.endsWith('a.ts') ? 'M' : '?', lines: { added: 2, removed: 0 } },
      preview: 'binary',
    }));
    const paths: string[] = [];
    let revoked = false;
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes')) return Response.json({ outcomes: [] });
      if (url.pathname.endsWith('/sf-cached-1')) return Response.json(snapshot);
      if (url.pathname.endsWith('/orch-alpha'))
        return Response.json({
          ...detail,
          task: { ...task, physical_cwd: '/main' },
          sessions: joined
            ? [
                ...SAMPLE_SESSIONS,
                { ...SAMPLE_SESSIONS[0], id: 'sf-shared', physical_cwd: '/main/sub' },
              ]
            : [],
        });
      if (url.pathname.endsWith('/changes') && revoked)
        return Response.json(
          { code: 'protected', error: 'Checkout unavailable', workspaces },
          { status: 403 },
        );
      if (url.pathname.endsWith('/changes'))
        return Response.json(
          url.searchParams.get('session_id') === 'sf-cached-1'
            ? { workspaces, root, branch, files }
            : {
                workspaces: joined ? workspaces : [],
                root: '/main',
                branch: 'trunk',
                restricted: true,
                files: [],
              },
        );
      if (url.pathname.endsWith('/diff')) {
        expect(url.searchParams.get('root')).toBe(root);
        expect(url.searchParams.get('session_id')).toBe('sf-cached-1');
        const path = url.searchParams.get('path') ?? '';
        paths.push(path);
        return Response.json({ file: files.find((f) => f.path === path), index: '', worktree: '' });
      }
      return Response.json({
        ...page,
        tasks: [
          { group_key: 'feed', task: { ...task, physical_cwd: '/main/sub' } },
          {
            group_key: 'feed',
            task: { ...task, id: 'other', title: 'Other checkout', physical_cwd: root },
          },
        ],
      });
    });
    browse('/tasks/orch-alpha');
    const mainCard = await screen.findByRole('button', {
      name: /^(?!Actions for).*Plan migration/,
    });
    const otherCard = screen.getByRole('button', { name: /^(?!Actions for).*Other checkout/ });
    fireEvent.click(await screen.findByRole('button', { name: 'Changes' }));
    expect(await screen.findByText(/restricted/i)).toBeVisible();
    expect(screen.queryByText(/clean|no local changes/i)).toBeNull();
    expect(screen.getAllByText('/main')).toHaveLength(1);
    expect(screen.queryByRole('button', { name: /other tree/ })).toBeNull();
    joined = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));
    expect(await screen.findByRole('button', { name: /^\/main\/sub$/ })).toBeVisible();
    expect(screen.queryByText(/sf-same/)).toBeNull();
    expect(screen.getByText('Other worktrees')).toBeVisible();
    expect(screen.getByText('Permission denied')).toBeVisible();
    const removed = screen.getByText('/gone');
    expect(removed).not.toBeVisible();
    const summary = screen.getByText('Removed worktrees');
    expect(summary.querySelector('svg[aria-hidden="true"][width="12"][height="12"]')).toBeVisible();
    fireEvent.click(summary);
    expect(removed).toBeVisible();
    expect(removed).toHaveTextContent(/^\/gone$/);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(mainCard).not.toHaveTextContent('trunk');
    expect(within(mainCard).getByTitle(/trunk/)).toBeVisible();
    expect(otherCard).not.toHaveTextContent('trunk');
    fireEvent.click(screen.getByRole('button', { name: /other tree/ }));
    const inspector = screen.getByRole('complementary', { name: 'Activity' });
    expect(screen.queryByLabelText('Session detail')).toBeNull();
    expect(within(inspector).queryByText(/view only/i)).toBeNull();
    await within(inspector).findByText(/fix\/tax/);
    expect(within(inspector).getByRole('button', { name: 'Main repo' })).toBeVisible();
    expect(otherCard).not.toHaveTextContent('fix/tax');
    expect(within(otherCard).getByTitle(/fix\/tax/)).toBeVisible();
    const file = within(within(inspector).getByRole('button', { name: /a\.ts/ }));
    expect(file.getByTitle('Staged · Modified')).toHaveTextContent('M');
    expect(file.getByTitle('Unstaged · Modified')).toHaveTextContent('M');
    expect(file.queryByText('−0')).toBeNull();
    expect(within(inspector).getByTitle('Untracked')).toHaveTextContent('U');
    expect(mainCard).not.toHaveTextContent('fix/tax');
    fireEvent.click(within(inspector).getByRole('button', { name: /a\.ts/ }));
    await waitFor(() => expect(paths).toEqual(['src/a.ts']));
    const diffPane = within(await screen.findByLabelText('Diff'));
    expect(diffPane.getByTitle('fix/tax')).toHaveTextContent('fix/tax');
    fireEvent.click(diffPane.getByLabelText('Next file'));
    await waitFor(() => expect(paths).toEqual(['src/a.ts', 'src/b.ts']));
    expect(within(inspector).getByRole('button', { name: /b\.ts/ })).toHaveAttribute(
      'aria-current',
      'true',
    );
    fireEvent.click(within(screen.getByLabelText('Diff')).getByRole('button', { name: 'Back' }));
    await waitFor(() => expect(screen.queryByLabelText('Diff')).toBeNull());
    expect(within(inspector).getByText(/fix\/tax/)).toBeVisible();
    branch = undefined;
    fireEvent.click(within(inspector).getByLabelText('Refresh changes'));
    await waitFor(() => expect(within(otherCard).queryByTitle(/fix\/tax/)).toBeNull());
    expect(mainCard).not.toHaveTextContent('trunk');
    expect(within(mainCard).getByTitle(/trunk/)).toBeVisible();
    fireEvent.click(within(inspector).getByRole('button', { name: /a\.ts/ }));
    const binaryDiff = within(await screen.findByLabelText('Diff'));
    await binaryDiff.findByText('Preview unavailable: binary');
    revoked = true;
    fireEvent.click(binaryDiff.getByLabelText('Refresh diff'));
    await waitFor(() => expect(binaryDiff.queryByText('Preview unavailable: binary')).toBeNull());
    expect(screen.getAllByText('Checkout unavailable').length).toBeGreaterThan(0);
    expect(within(inspector).queryByRole('button', { name: /a\.ts/ })).toBeNull();
    expect(binaryDiff.getByLabelText('Next file')).toBeDisabled();
  });

  it('only acknowledges a visible snapshot, keeping subsequent outcomes distinct from viewed failures', async () => {
    localStorage.clear();
    let cursor = 9;
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes'))
        return Response.json({ outcomes: [{ id: task.id, cursor, failure_cursor: 8 }] });
      return Response.json(url.includes('/tasks/') ? detail : page);
    });
    const first = browse('/tasks/orch-alpha');
    await screen.findByTitle('Check dependencies');
    expect(await screen.findByRole('button', { name: /Failed/ })).toBeVisible();
    const toggle = screen.getByRole('button', { name: 'Chats' });
    expect(toggle).not.toHaveTextContent('1');
    fireEvent.click(toggle);
    expect(toggle).toHaveTextContent('1');
    expect(toggle).toHaveAccessibleName(/Chats · 1 new/);
    fireEvent.click(toggle);
    visibility.mockReturnValue('visible');
    fireEvent(document, new Event('visibilitychange'));
    await waitFor(() => expect(screen.queryByRole('button', { name: /Failed/ })).toBeNull());
    first.unmount();
    cursor++;
    browse();
    const updatedCard = await screen.findByRole('button', { name: /Updated/ });
    expect(updatedCard).toBeVisible();
    expect(within(updatedCard).getByRole('img', { name: 'Updated' })).toHaveAttribute(
      'data-state',
      'Updated',
    );
    localStorage.clear();
  });

  function observeWidth() {
    let resize: (width: number) => void = () => {};
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(private callback: ResizeObserverCallback) {}
        observe(element: HTMLElement) {
          if (element.classList.contains('sf-work'))
            resize = (width) =>
              this.callback([{ contentRect: { width } } as ResizeObserverEntry], this);
        }
        unobserve() {}
        disconnect() {}
      },
    );
    return (width: number) => act(() => resize(width));
  }

  it('retraces inspector tabs but not explicit closure on Back and Forward', async () => {
    localStorage.clear();
    const resize = observeWidth();
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes: [] });
      if (url.endsWith('/changes'))
        return Response.json({ root: '/main', files: [], workspaces: [] });
      return Response.json(url.endsWith('/orch-alpha') ? detail : page);
    });
    const router = createMemoryRouter(
      [
        {
          path: '/tasks/:taskId',
          element: <MonitorShell themeMode="dark" onToggleTheme={vi.fn()} />,
        },
      ],
      { initialEntries: ['/tasks/orch-alpha'] },
    );
    render(
      <QueryClientProvider client={new QueryClient()}>
        <FeedbackProvider>
          <RouterProvider router={router} />
        </FeedbackProvider>
      </QueryClientProvider>,
    );
    resize(400);
    fireEvent.click(screen.getByRole('button', { name: 'Activity' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Changes' }));
    expect(await screen.findByText('/main')).toBeVisible();
    await act(() => router.navigate(-1));
    expect(screen.getByText('No subagents yet')).toBeVisible();
    await act(() => router.navigate(1));
    expect(await screen.findByText('/main')).toBeVisible();
    fireEvent.click(screen.getByLabelText('Close Activity'));
    await act(() => router.navigate(-1));
    expect(screen.getByRole('button', { name: 'Activity' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    resize(1200);
    expect(screen.getByRole('button', { name: 'Activity' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Activity' }));
    expect(screen.getByText('No subagents yet')).toBeVisible();
    expect(screen.queryByLabelText('Dismiss panel')).toBeNull();
    localStorage.clear();
  });

  // The modal has priority over the narrow Chats drawer, and dismissal restores toolbar focus.
  it('dismisses New chat before Chats and restores overlay Escape and focus after Cancel', async () => {
    // Arrange the workbench at a narrow width with a launchable session.
    localStorage.clear();
    const resize = observeWidth();
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/launch-options'))
        return Response.json({ configurations: [], workflows: [], directories: [] });
      if (url.includes('/directories')) return Response.json({ path: '/home', entries: [] });
      return Response.json(url.endsWith('/outcomes') ? { outcomes: [] } : page);
    });
    browse();
    resize(760);
    act(() => StubEventSource.instances.at(-1)?.emitOpen());
    await screen.findByText('Live');
    const chats = screen.getByRole('button', { name: 'Chats' });
    // Act: open Chats from the toolbar, then dismiss the launch modal twice.
    chats.focus();
    fireEvent.click(chats);
    const launch = screen.getByRole('button', { name: 'New chat' });
    fireEvent.click(launch);
    fireEvent.keyDown(await screen.findByRole('dialog'), { key: 'Escape', keyCode: 27 });
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(chats).toHaveAttribute('aria-expanded', 'true');
    fireEvent.click(launch);
    fireEvent.click(await screen.findByText('Cancel'));
    await waitFor(() => expect(screen.queryByRole('dialog', { hidden: true })).toBeNull());
    render(<div hidden role="dialog" />);
    fireEvent.keyDown(window, { key: 'Escape' });
    // Assert Escape dismisses the drawer and returns focus to its relocated button.
    expect(chats).toHaveAttribute('aria-expanded', 'false');
    expect(chats).toHaveFocus();

    // Act and assert the other drawer still closes from the backdrop.
    const activity = screen.getByRole('button', { name: 'Activity' });
    activity.focus();
    fireEvent.click(activity);
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss panel' }));
    expect(activity).toHaveAttribute('aria-expanded', 'false');
    expect(activity).toHaveFocus();
  });

  it('drags and persists docked widths, protects the timeline and resets on double-click', async () => {
    localStorage.clear();
    globalThis.fetch = vi.fn(async (input) =>
      Response.json(String(input).endsWith('/outcomes') ? { outcomes: [] } : page),
    );
    const resize = observeWidth();
    const first = browse();
    resize(1300);
    const handle = (side: string) =>
      screen.getByRole('separator', { name: `Resize ${side} panel` });
    for (const [side, dx] of [
      ['Chats', 70],
      ['Activity', -90],
    ] as const) {
      const target = handle(side);
      target.setPointerCapture = vi.fn();
      fireEvent.pointerDown(target, { clientX: 500, button: 0, pointerId: 1 });
      fireEvent.pointerMove(target, { clientX: 500 + dx, pointerId: 1 });
      fireEvent.pointerUp(target, { pointerId: 1 });
    }
    expect(localStorage.getItem('subfleet:chats-width')).toBe('330');
    expect(localStorage.getItem('subfleet:activity-width')).toBe('410');
    first.unmount();
    browse();
    resize(1300);
    expect(handle('Chats')).toHaveAttribute('aria-valuenow', '330');
    expect(handle('Activity')).toHaveAttribute('aria-valuenow', '410');
    resize(960);
    expect(screen.queryByRole('separator', { name: 'Resize Activity panel' })).toBeNull();
    const bar = within(screen.getByRole('banner')).getAllByRole('button');
    expect(bar.at(-2)).toHaveAccessibleName('Chats');
    expect(bar.at(-1)).toHaveAccessibleName('Activity');
    fireEvent.click(bar.at(-1) as HTMLElement);
    resize(920);
    const width = (side: string) => Number(handle(side).getAttribute('aria-valuenow'));
    expect(width('Chats') + width('Activity')).toBeLessThanOrEqual(560);
    resize(1300);
    fireEvent.doubleClick(handle('Chats'));
    fireEvent.doubleClick(handle('Activity'));
    expect(width('Chats')).toBe(260);
    expect(width('Activity')).toBe(320);
    resize(650);
    fireEvent.click(screen.getByRole('button', { name: 'Chats' }));
    expect(screen.queryByRole('separator')).toBeNull();
    await screen.findByText(task.title);
    localStorage.clear();
  });

  it('retains independent panel visibility across resize and reload without promoting a hidden side', async () => {
    localStorage.clear();
    globalThis.fetch = vi.fn(async (input) =>
      Response.json(String(input).endsWith('/outcomes') ? { outcomes: [] } : page),
    );
    const resize = observeWidth();
    const first = browse();
    const left = screen.getByRole('button', { name: 'Chats' });
    const right = screen.getByRole('button', { name: 'Activity' });
    expect(screen.queryByLabelText(/pin |Close (Chats|Activity)/i)).toBeNull();
    fireEvent.click(left);
    expect(right).toHaveAttribute('aria-expanded', 'true');
    fireEvent.click(left);
    resize(700);
    if (left.getAttribute('aria-expanded') === 'false') fireEvent.click(left);
    fireEvent.click(left);
    expect(right).toHaveAttribute('aria-expanded', 'false');
    for (const close of [
      () => fireEvent.click(screen.getByLabelText('Close Activity')),
      () => fireEvent.keyDown(window, { key: 'Escape' }),
      () => fireEvent.click(screen.getByLabelText('Dismiss panel')),
    ]) {
      resize(700);
      fireEvent.click(screen.getByRole('button', { name: 'Activity' }));
      close();
      resize(1200);
      expect(screen.getByRole('button', { name: 'Activity' })).toHaveAttribute(
        'aria-expanded',
        'false',
      );
    }
    expect(left).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(left);
    first.unmount();
    browse();
    expect(screen.getByRole('button', { name: 'Chats' })).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('button', { name: 'Activity' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    localStorage.clear();
  });

  // Reopening a review keeps navigation separate from the wrapped source lines.
  it('toggles detail and diff panes closed when re-clicking the selected sidebar item and places Back on the leading edge', async () => {
    // Arrange a task with one subagent and a long, indented change in each layer.
    const line = `  ${'x'.repeat(240)}  end`;
    const patch = `--- a/src/app.ts\n+++ b/src/app.ts\n@@ -1 +1 @@\n-old\n+${line}\n`;
    localStorage.clear();
    const file = {
      path: 'src/app.ts',
      index: {},
      worktree: { status: 'M', lines: { added: 2, removed: 0 } },
    };
    globalThis.fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/outcomes')) return Response.json({ outcomes: [] });
      if (url.endsWith('/tasks/orch-alpha/changes'))
        return Response.json({
          root: '/main',
          branch: 'main',
          files: [file],
          workspaces: [],
        });
      if (url.includes('/tasks/orch-alpha/diff'))
        return Response.json({
          file: { ...file, preview: 'text' },
          index: patch,
          worktree: patch,
        });
      if (url.includes('/sessions/sf-cached-1'))
        return Response.json({
          cursor: 1,
          session: SAMPLE_SESSIONS[0],
          transcript: [],
        });
      return Response.json(
        url.includes('/tasks/orch-alpha') ? { ...detail, sessions: SAMPLE_SESSIONS } : page,
      );
    });
    browse('/tasks/orch-alpha');

    // Act: open a subagent from Activity and confirm Back leads the header.
    const inspector = screen.getByRole('complementary', { name: 'Activity' });
    const subagentCard = (await within(inspector).findAllByRole('listitem'))[0]?.querySelector(
      'button',
    ) as HTMLElement;
    fireEvent.click(subagentCard);
    const sessionPane = await screen.findByLabelText('Session detail');
    expect(within(sessionPane).getAllByRole('button')[0]).toHaveAccessibleName('Back');
    expect(within(sessionPane).queryByRole('button', { name: 'Changes' })).toBeNull();
    expect(within(sessionPane).queryByRole('button', { name: 'Close session' })).toBeNull();
    fireEvent.click(subagentCard);
    await waitFor(() => expect(screen.queryByLabelText('Session detail')).toBeNull());

    // Act: switch to Changes and open a file diff.
    fireEvent.click(within(inspector).getByRole('button', { name: 'Changes' }));
    const fileBtn = await within(inspector).findByRole('button', { name: /app\.ts/ });
    fireEvent.click(fileBtn);
    const diffPane = await screen.findByLabelText('Diff');
    // Assert Back precedes the distinct file paging controls.
    expect(within(diffPane).getByRole('button', { name: 'Back' })).toAppearBefore(
      within(diffPane).getByRole('button', { name: 'Previous file' }),
    );
    // Assert both layers soft-wrap without splitting or changing the source line.
    await waitFor(() => {
      const patches = diffPane.querySelectorAll('diffs-container');
      expect(patches).toHaveLength(2);
      for (const host of patches) {
        const pre = host.shadowRoot?.querySelector('pre');
        expect(pre).toHaveAttribute('data-overflow', 'wrap');
        expect(pre?.textContent).toContain(line);
      }
    });
    fireEvent.click(fileBtn);
    await waitFor(() => expect(screen.queryByLabelText('Diff')).toBeNull());
  });

  // Verifies right-aligned icon-only New and Filters controls and all four open/filtered button states.
  it('renders icon-only right-aligned New and Filters controls with open and active filter state cues', async () => {
    // Arrange: render the chat sidebar with a loaded task list.
    localStorage.clear();
    globalThis.fetch = vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/outcomes')) return Response.json({ outcomes: [] });
      return Response.json(page);
    });
    browse();
    await screen.findByText(task.title);

    // Assert: Search precedes the neutral icon-only New button, and Grouping precedes the icon-only Filters button.
    const search = screen.getByRole('textbox', { name: 'Search chats' });
    const newBtn = screen.getByRole('button', { name: 'New chat' });
    const grouping = screen.getByRole('combobox', { name: 'Grouping' });
    const filterBtn = screen.getByRole('button', { name: 'Filters' });
    expect(newBtn).toHaveAttribute('title', 'New chat');
    expect(newBtn.textContent?.trim()).toBe('');
    expect(search.compareDocumentPosition(newBtn) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
    expect(filterBtn).toHaveAttribute('aria-expanded', 'false');
    expect(filterBtn).toHaveAttribute('title', 'Show filters');
    expect(filterBtn).not.toHaveAttribute('data-filtered');
    expect(grouping.compareDocumentPosition(filterBtn) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(
      0,
    );
    expect(document.querySelector('.sf-filter-badge')).toBeNull();

    // Act: expand the filter drawer without active filters.
    fireEvent.click(filterBtn);

    // Assert: button reflects expanded state while remaining unfiltered.
    expect(filterBtn).toHaveAttribute('aria-expanded', 'true');
    expect(filterBtn).toHaveAttribute('title', 'Hide filters');
    expect(filterBtn).not.toHaveAttribute('data-filtered');

    // Act: enable two filters and collapse the drawer.
    fireEvent.click(screen.getByLabelText('Hide external'));
    fireEvent.click(screen.getByLabelText('Active workflow only'));

    // Assert: button shows filtered state, accessible active count, and numeric badge both while open and after closing.
    expect(filterBtn).toHaveAttribute('data-filtered', 'true');
    expect(filterBtn).toHaveAttribute('aria-label', 'Filters (2 active)');
    expect(filterBtn).toHaveAttribute('title', 'Hide filters (2 active)');
    expect(document.querySelector('.sf-filter-badge')?.textContent).toBe('2');

    fireEvent.click(filterBtn);
    expect(filterBtn).toHaveAttribute('aria-expanded', 'false');
    expect(filterBtn).toHaveAttribute('data-filtered', 'true');
    expect(filterBtn).toHaveAttribute('title', 'Show filters (2 active)');
    expect(document.querySelector('.sf-filter-badge')?.textContent).toBe('2');

    // Act: reopen and clear filters.
    fireEvent.click(filterBtn);
    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));

    // Assert: filtered cues and badge clear while drawer stays open.
    expect(filterBtn).toHaveAttribute('aria-expanded', 'true');
    expect(filterBtn).not.toHaveAttribute('data-filtered');
    expect(filterBtn).toHaveAttribute('aria-label', 'Filters');
    expect(document.querySelector('.sf-filter-badge')).toBeNull();
  });
});
