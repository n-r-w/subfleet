import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  buildFileContentUrl,
  buildFileViewerRoute,
  buildWebStreamUrl,
  fetchTasks,
  fetchWebFile,
  fileUrl,
  listDirectories,
  WebFileApiError,
} from './client';

describe('API URL builders', () => {
  // File endpoints and viewer routes encode the same opaque grant.
  it('encodes grants as one path segment and keeps locators out of content requests', () => {
    // Arrange a grant containing a path separator.
    const token = 'a/b';

    // Act by constructing the reusable endpoint base for the grant.
    const base = fileUrl(token);

    // Assert the grant stays in one segment and the endpoint has no viewer locator.
    expect(base).toBe('/api/v1/web/files/a%2Fb');
    expect(buildFileViewerRoute(token)).toBe('/files/a%2Fb');
    expect(buildFileViewerRoute('abc', 2)).toBe('/files/abc#L2');
    expect(buildFileViewerRoute('abc', 2, 5)).toBe('/files/abc#L2-L5');
    expect(buildFileContentUrl('a/b', false)).toBe('/api/v1/web/files/a%2Fb/content');
    expect(buildFileContentUrl('abc', true)).toBe('/api/v1/web/files/abc/content?download=true');
  });

  it('sends only applied task filters with the page offset', async () => {
    const signal = new AbortController().signal;
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(Response.json({}));
    await fetchTasks(
      { q: 'a & b', hide_external: false, active_workflow: true, project: '', offset: 20 },
      signal,
    );
    expect(fetch).toHaveBeenCalledWith(
      '/api/v1/web/tasks?q=a+%26+b&active_workflow=true&offset=20',
      expect.objectContaining({ signal }),
    );
    fetch.mockRestore();
  });

  // Verifies stream URL omits session and after_seq when no session is attached.
  it('builds stream URLs omitting unset params', () => {
    expect(buildWebStreamUrl()).toBe('/api/v1/web/stream');
    expect(buildWebStreamUrl(null, 5)).toBe('/api/v1/web/stream');
    expect(buildWebStreamUrl('sf-1', 0)).toBe('/api/v1/web/stream?session=sf-1&after_seq=0');
    expect(buildWebStreamUrl('sf-1', 42)).toBe('/api/v1/web/stream?session=sf-1&after_seq=42');
  });
});

describe('JSON API errors', () => {
  // The client presents diagnostics and optional recovery as separate sentences.
  it.each([
    [' Device fault ', '', 'Device fault'],
    ['Device fault', '   ', 'Device fault'],
    [' Device fault ', ' Choose another path. ', 'Device fault. Choose another path.'],
    ['Device fault. ', 'Choose another path.', 'Device fault. Choose another path.'],
    ['Device fault!', 'Choose another path.', 'Device fault! Choose another path.'],
    ['Device fault?', 'Choose another path.', 'Device fault? Choose another path.'],
  ])('formats error %j with recovery %j', async (error, recovery, message) => {
    // Arrange a structured API failure returned through fetch.
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(Response.json({ error, recovery }, { status: 400 }));
    try {
      // Act by requesting a directory listing.
      const request = listDirectories('/', false, new AbortController().signal);
      // Assert the original status and the human-readable error message.
      await expect(request).rejects.toMatchObject({ status: 400, message });
    } finally {
      fetch.mockRestore();
    }
  });
});

describe('fetchWebFile', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });
  it('passes cancellation through and preserves empty text', async () => {
    const fetcher = vi.fn().mockResolvedValue(Response.json({ text: '' }));
    vi.stubGlobal('fetch', fetcher);
    const signal = new AbortController().signal;
    expect(await fetchWebFile('a/b', signal)).toEqual({ text: '' });
    expect(fetcher).toHaveBeenCalledWith(
      '/api/v1/web/files/a%2Fb',
      expect.objectContaining({ signal }),
    );
  });
  it('separates interrupted response bodies from malformed JSON and cancellation', async () => {
    // Arrange a transport failure after headers, a complete invalid payload and an abort.
    const broken = new ReadableStream({
      start(controller) {
        controller.error(new TypeError('terminated'));
      },
    });
    const abort = new AbortController();
    abort.abort();
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(new Response(broken))
        .mockResolvedValueOnce(new Response('{'))
        .mockRejectedValueOnce(abort.signal.reason),
    );

    // Act and assert only the dropped body is a daemon connectivity error.
    const error = await fetchWebFile('t').catch((e) => e);
    expect(error).toBeInstanceOf(WebFileApiError);
    expect(error).toMatchObject({ status: 0, message: 'terminated' });
    await expect(fetchWebFile('t')).rejects.toBeInstanceOf(SyntaxError);
    await expect(fetchWebFile('t', abort.signal)).rejects.toBe(abort.signal.reason);
  });

  it('distinguishes structured and plain HTTP errors from network failures', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          Response.json(
            {
              code: 'file_not_found',
              error: 'gone',
              path: '/x',
              origin: { kind: 'session', id: 's' },
            },
            { status: 404 },
          ),
        )
        .mockResolvedValueOnce(new Response('gateway', { status: 502 }))
        .mockRejectedValueOnce(new TypeError('offline')),
    );
    const error = await fetchWebFile('t').catch((e) => e);
    expect(error).toBeInstanceOf(WebFileApiError);
    expect(error).toMatchObject({
      status: 404,
      code: 'file_not_found',
      message: 'gone',
      path: '/x',
      origin: { kind: 'session', id: 's' },
    });
    await expect(fetchWebFile('t')).rejects.toMatchObject({ status: 502, message: 'gateway' });
    await expect(fetchWebFile('t')).rejects.toMatchObject({ status: 0, message: 'offline' });
  });
});
