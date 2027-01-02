import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import viewerStyles from '../components/fileviewer/FileViewer.module.css';
import { AVAILABILITY_TTL_MS } from '../state/fileAvailabilityStore';
import {
  advanceSession,
  availableResponse,
  entry,
  original,
  registerMonitorShellHooks,
  renderSession,
  snapshot,
  taskStream,
} from '../test/monitorShell';
import { transcriptHistory } from '../test/transcript';

// Deliver the current transcript's boot proof before interacting with its grants.
async function confirmTranscript() {
  const stream = await taskStream();
  act(() => stream?.emitOpen());
}

describe('MonitorShell cached data preservation and timestamps', () => {
  registerMonitorShellHooks();

  it('shows text before availability arrives and checks only new tokens on live updates', async () => {
    // Arrange two references to the same file and an unavailable path.
    const { pending, resolveRefresh } = pendingRefresh();
    let cursor = snapshot.cursor;
    const batches: string[][] = [];
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/file-availability?')) {
        const tokens = new URL(url, location.origin).searchParams.getAll('token');
        batches.push(tokens);
        return batches.length === 1 ? pending : Response.json({ available: tokens, expired: [] });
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
    await confirmTranscript();
    resolveRefresh(Response.json({ available: ['src'], expired: [] }));
    await waitFor(() => expect(scroll.querySelectorAll('a[href]')).toHaveLength(2));
    expect(scroll).toHaveTextContent('missing.md');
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

  // Hold a targeted refresh until the test completes it.
  function pendingRefresh() {
    let resolveRefresh: (r: Response) => void = () => {};
    const pending = new Promise<Response>((resolve) => {
      resolveRefresh = resolve;
    });
    return { pending, resolveRefresh };
  }

  // Re-entering a cached session after the freshness window can discover grant expiry.
  it('renews an expired link on stale cached session re-entry with a targeted page', async () => {
    // Arrange two sessions; only the first has a link.
    const realNow = Date.now;
    let offset = 0;
    vi.spyOn(Date, 'now').mockImplementation(() => realNow() + offset);
    let requests = 0;
    let expired = false;
    const { pending, resolveRefresh } = pendingRefresh();
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/memory/status')) return Response.json({ enabled: false });
      if (url.includes('/file-availability?'))
        return expired && url.includes('token=old')
          ? Response.json({ available: [], expired: ['old'] })
          : availableResponse(url);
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
    await confirmTranscript();
    await screen.findByText('Answer', { selector: '.sf-entry-tag' });
    expect(await screen.findByRole('link', { name: 'src' })).toHaveAttribute(
      'href',
      '/files/old#L2',
    );
    expect(requests).toBe(1);

    // Act by switching away and back with a pending grant refresh.
    fireEvent.click(screen.getByText('switch session'));
    await screen.findByText('Alternate session');
    offset = AVAILABILITY_TTL_MS;
    expired = true;
    fireEvent.click(screen.getByText('return to session'));
    await waitFor(() =>
      expect(screen.getByText('Answer', { selector: '.sf-entry-tag' })).toBeVisible(),
    );

    // Assert the cached answer stays visible and its native anchor is renewed in place.
    await confirmTranscript();
    expect(screen.getByText('src')).not.toHaveAttribute('href');
    resolveRefresh(Response.json({ ...snapshot, history: transcriptHistory([entry('fresh')]) }));
    await waitFor(() =>
      expect(screen.getByRole('link', { name: 'src' })).toHaveAttribute('href', '/files/fresh#L2'),
    );
    expect(requests).toBe(2);
  });

  it('navigates within the stage and backs out of nested files and expired grants', async () => {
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
    await confirmTranscript();
    const scroll = await screen.findByTestId('transcript-scroll-container');
    await screen.findByText('Answer', { selector: '.sf-entry-tag' });
    await screen.findByRole('link', { name: 'report' });
    expect(screen.getByText('absent')).not.toHaveAttribute('href');
    Object.defineProperties(scroll, { scrollHeight: { value: 900 }, clientHeight: { value: 300 } });
    // Act by deliberately moving away from live output before opening the file.
    scroll.scrollTop = 600;
    fireEvent.scroll(scroll);
    fireEvent.wheel(scroll, { deltaY: -585 });
    scroll.scrollTop = 15;
    fireEvent.scroll(scroll);
    const report = await screen.findByRole('link', { name: 'report' });
    fireEvent.click(report);
    const stage = within(await screen.findByRole('region', { name: 'Inspection' }));
    await stage.findByRole('link', { name: 'next.md' });
    expect(await stage.findByAltText('local')).toHaveAttribute(
      'src',
      '/api/v1/web/files/img/content',
    );
    expect(stage.getByRole('button', { name: 'Back' })).toBeVisible();
    expect(stage.getByRole('button', { name: 'Close' })).toBeVisible();
    const viewer = () => document.querySelector(`.${viewerStyles.body}`) as HTMLElement;
    viewer().scrollTop = 320;
    fireEvent.click(stage.getByText('next.md'));
    const gone = await stage.findByRole('link', { name: 'gone' });
    expect(stage.getByRole('button', { name: 'Close' })).toBeEnabled();
    expect(stage.getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
      'href',
      '/files/next',
    );
    expect(viewer().scrollTop).toBe(0);
    viewer().scrollTop = 75;
    fireEvent.click(gone);
    expect(await stage.findByRole('alert')).toHaveAttribute('data-code', 'grant_invalid');
    expect(snapshots.filter((url) => !url.includes('?'))).toHaveLength(1);
    expect(snapshots.slice(1).every((url) => url.endsWith('?before=2&limit=5'))).toBe(true);
    fireEvent.click(stage.getByRole('button', { name: 'Back' }));
    expect(await stage.findByRole('link', { name: 'gone' })).toBeInTheDocument();
    expect(viewer().scrollTop).toBe(75);
    fireEvent.click(stage.getByRole('button', { name: 'Back' }));
    expect(await stage.findByRole('link', { name: 'next.md' })).toBeInTheDocument();
    expect(viewer().scrollTop).toBe(320);
    expect(stage.getByRole('button', { name: 'Back' })).toBeVisible();
    expect(stage.getByRole('button', { name: 'Close' })).toBeVisible();
    expect(scroll.scrollTop).toBe(15);
    expect(report).toBeInTheDocument();
  });

  // Back retraces a nested file, while Close also dismisses a directly opened base file.
  it('dismisses the entire nested stage from a cold file URL', async () => {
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
    const stage = within(await screen.findByRole('region', { name: 'Inspection' }));

    // Act by opening and backing out of the nested file; assert the original stays open.
    fireEvent.click(await stage.findByRole('link', { name: 'next' }));
    await stage.findByText('Nested content');
    fireEvent.click(stage.getByRole('button', { name: 'Back' }));
    expect(await stage.findByRole('link', { name: 'next' })).toBeVisible();

    // Act from the same nested URL again; assert Close dismisses both files.
    fireEvent.click(stage.getByRole('link', { name: 'next' }));
    await stage.findByText('Nested content');
    fireEvent.click(stage.getByRole('button', { name: 'Close' }));
    await waitFor(() =>
      expect(screen.queryByRole('region', { name: 'Inspection' })).not.toBeInTheDocument(),
    );
  });

  it('resumes a stage download once with the renewed grant after a failed probe', async () => {
    // Arrange a valid file whose grant expires while the stage is open.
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
      if (url.includes('/memory/status')) return Response.json({ enabled: false });
      if (url.includes('/file-availability?')) return availableResponse(url);
      if (url.endsWith('/blame/status')) return Response.json({ status: 'not_in_repository' });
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
    await confirmTranscript();
    await screen.findByText('Answer', { selector: '.sf-entry-tag' });
    fireEvent.click(await screen.findByRole('link', { name: 'src' }));
    const dialog = await screen.findByRole('region', { name: 'Inspection' });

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
        if (url.includes('/memory/status')) return Response.json({ enabled: false });
        if (url.includes('/file-availability?')) return availableResponse(url);
        if (url.endsWith('/blame/status')) return Response.json({ status: 'not_in_repository' });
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
      await confirmTranscript();
      advanceSession(10);
      await screen.findByText('Answer', { selector: '.sf-entry-tag' });
      Object.defineProperties(scroll, {
        scrollHeight: { value: 1200 },
        clientHeight: { value: 300 },
      });
      // Act by deliberately moving away from live output before opening the expired grant.
      scroll.scrollTop = 900;
      fireEvent.scroll(scroll);
      fireEvent.wheel(scroll, { deltaY: -885 });
      scroll.scrollTop = 15;
      fireEvent.scroll(scroll);
      // Availability may replace the Markdown DOM after the wait; click the current grant node.
      await waitFor(() =>
        expect(screen.getByRole('link', { name: 'src' })).toHaveAttribute('href', '/files/old#L2'),
      );
      fireEvent.click(screen.getByRole('link', { name: 'src' }));
      const dialog = await screen.findByRole('region', { name: 'Inspection' });
      await waitFor(() =>
        expect(requests.filter((u) => u.includes('/sessions/sf-cached-1'))).toHaveLength(3),
      );
      expect(within(dialog).queryByRole('alert')).toBeNull();
      expect(dialog.querySelector('.ant-spin')).not.toBeNull();
      resolveRefresh(Response.json({ ...snapshot, history: transcriptHistory([entry('fresh')]) }));
      if (success) {
        expect(
          await within(dialog).findByRole('button', { name: 'Copy line reference' }),
        ).toBeVisible();
        expect(within(dialog).getByRole('link', { name: 'Download' })).toHaveAttribute(
          'href',
          '/api/v1/web/files/fresh/content?download=true',
        );
        fireEvent.click(within(dialog).getByRole('button', { name: 'Back' }));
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
      await waitFor(() =>
        expect(screen.queryByRole('region', { name: 'Inspection' })).not.toBeInTheDocument(),
      );
    },
  );
});
