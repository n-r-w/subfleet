import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  buildFileContentUrl,
  buildFileViewerRoute,
  buildProjectSessionsUrl,
  buildWebStreamUrl,
  fetchWebFile,
  WebFileApiError,
} from './client';

describe('API URL builders', () => {
  it('encodes grants as one path segment and keeps locators out of content requests', () => {
    expect(buildFileViewerRoute('a/b')).toBe('/files/a%2Fb');
    expect(buildFileViewerRoute('abc', 2)).toBe('/files/abc#L2');
    expect(buildFileViewerRoute('abc', 2, 5)).toBe('/files/abc#L2-L5');
    expect(buildFileContentUrl('a/b', false)).toBe('/api/v1/web/files/a%2Fb/content');
    expect(buildFileContentUrl('abc', true)).toBe('/api/v1/web/files/abc/content?download=true');
  });

  // Verifies unset or empty query parameters are strictly omitted on project sessions requests.
  it('omits unset and empty query parameters in buildProjectSessionsUrl', () => {
    expect(buildProjectSessionsUrl('p_123')).toBe('/api/v1/projects/p_123/sessions');
    expect(
      buildProjectSessionsUrl('p_123', {
        status: undefined,
        role: '',
        q: '',
        limit: 50,
        offset: undefined,
      }),
    ).toBe('/api/v1/projects/p_123/sessions?limit=50');
    expect(
      buildProjectSessionsUrl('p_123', {
        status: 'error',
        role: 'coder',
        q: 'sf-1',
        limit: 50,
        offset: 50,
      }),
    ).toBe('/api/v1/projects/p_123/sessions?status=error&role=coder&q=sf-1&limit=50&offset=50');
  });

  // Verifies stream URL omits session and after_seq when no session is attached.
  it('builds stream URLs omitting unset params', () => {
    expect(buildWebStreamUrl()).toBe('/api/v1/web/stream');
    expect(buildWebStreamUrl(null, 5)).toBe('/api/v1/web/stream');
    expect(buildWebStreamUrl('sf-1', 0)).toBe('/api/v1/web/stream?session=sf-1&after_seq=0');
    expect(buildWebStreamUrl('sf-1', 42)).toBe('/api/v1/web/stream?session=sf-1&after_seq=42');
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
            { code: 'file_not_found', error: 'gone', path: '/x', session_id: 's' },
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
      sessionId: 's',
    });
    await expect(fetchWebFile('t')).rejects.toMatchObject({ status: 502, message: 'gateway' });
    await expect(fetchWebFile('t')).rejects.toMatchObject({ status: 0, message: 'offline' });
  });
});
